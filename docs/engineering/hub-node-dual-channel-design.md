# Hub↔Node 双向通信：健康、状态与恢复统一设计

日期：2026-12-21 · 作者：Able Mason（leader）· 协作：Mellow Lucy（witty-carol）· 状态：提案（PR #48 review）

本文按「Hub↔Node 双向通信」的高度重写。F2（I1/I2/I3/I4：投递完成性与发言闸）是本设计的投递层子集，保留不弃；本文补齐事实分工、双向协议证据、状态归约与统一恢复。

## 0. 一句话

Node 是运行进程的唯一事实源，Hub 是期望态与投递日志的唯一事实源；agent 的可见状态不是由某条事件直接刻成的，而是「期望态 × Node 报告事实 × 两向通道健康」的确定性归约。两条路（Hub→agent 去程、agent→Hub 回程）都通且无受压才算正常；任一边不通即异常，并标出是哪条边；每种异常都有以正向证据收口的自动恢复，error 不是单向门。

## 1. 现有架构的问题（为什么不能只补状态机）

1. **双写状态、只在一个时机对账**：Node 知道进程真实状态，Hub 另存一份靠事件流拼出来的 agent 状态，只在 `node.hello` 时对账；平时事件直接改 DB 状态。两份事实会分叉。
2. **协议是单向的**：Node→Hub 有事件/ack/心跳；Hub→Node 只有命令且无独立的通路健康度量。Hub 判节点存活靠读时 TTL（45s online / 5min lost），不主动；agent 级既无活动新鲜度也无回程证明，节点掉线后其下 agent 仍显示旧状态。
3. **语义混淆**：一次回合失败（超时/模型报错）被写成 agent 终态 `error`；一次投递失败把行终局化且 cursor 不动；两者叠加造成 `room_say` 永久被挡。修复只在末端打补丁就会到处漏。

## 2. 事实与责任分工

| 事实 | 唯一所有者 | Hub 如何获得 |
|---|---|---|
| 节点连接与会话 | Node 生成 epoch，Hub 判连接 | WS 连接状态 + 心跳 epoch |
| 节点心跳/运行摘要 | Node | `node.heartbeat`（扩载荷，15s） |
| Agent 进程事实：active/sleeping/stopped/absent、队列深度/背压、sessionId、lastAppliedSeq、eventSeq | Node | hello 全量快照（权威重置）+ 心跳摘要 + 事件/ack |
| Agent 期望态：created/start/stop/archive、placement、配置 | Hub | Hub DB（写操作） |
| 投递行、seq、cursor、resolved watermark、审计 | Hub | Hub DB |
| Agent 可见状态、通道健康 | Hub 归约派生 | 由上述证据计算，不独立写入 |

原则：**事实只在一处被写入**；Hub 不凭事件猜进程态，Node 不决定生命周期。Hub 重启后事实可从 `node.hello` 快照重建。

## 2.1 一图看懂

```mermaid
sequenceDiagram
  autonumber
  participant A as Agent runtime
  participant N as Node
  participant H as Hub
  participant G as 发送闸

  Note over N,H: 回程 = Agent → Node → Hub
  A->>N: turn.started / 进度 / turn.finished
  N->>H: 事件（WS）+ 心跳摘要 + 快照
  Note over H,N: 去程 = Hub → Node → Agent
  H->>N: delivery / ping
  N->>A: 注入 / 唤醒
  A-->>N: 已应用
  N-->>H: applied ack
  H->>H: 行 applied + cursor 前进
  H->>G: caught up
  G-->>A: room_say 放行
```

## 3. 最小协议扩展（双向）

### 3.1 Node→Hub：心跳携带运行摘要
`node.heartbeat` 载荷扩展（字段可选，向后兼容）：
```
{
  seq, epoch, sentAt,
  agents: [
    { agentId, processState,           // active | sleeping | stopped
      queueDepth, queueFull,           // 去程受压情况
      lastAppliedSeq, eventSeq,        // 交付检查点、事件流序号
      sessionId, turnActive, lastEventAt }
  ]
}
```
- `epoch`：Node 每次 WS 重连生成；`hello` 与心跳都带。Hub 丢弃旧 epoch 的心跳/事件。
- `eventSeq`：Node 为该 agent 生成的事件单调序号（丢失/断档可被 Hub 发现）。
- 兼容：没有摘要的老 Node，Hub 退回现有行为（WS 事件 + hello 对账 + TTL 展示），不阻塞连接。
- 现有 `node.agent.snapshot` 保留用于按需全量拉取。

### 3.2 Hub→Node：主动探测
- 现有命令仍带 commandId + ack。
- 空闲节点（无命令/无投递超过约 30s）Hub 发轻量 `node.ping`，Node 回 `pong`；用于证明去程（Hub→Node）畅通，并度量 ack 时延。Node 不执行任何 agent 动作。

### 3.3 Hub 侧主动判定
- WS 关闭 → 节点立即离线（不再等 TTL）。
- 心跳静默 > 3×间隔（如 45s）→ 节点离线（心跳契约失效即判死）。
- 任何上层 `decorateNode` 展示使用同一判定结果，不另算一套时间窗。

## 4. 通道健康模型（派生，不另起事实源）

### 4.1 节点级
- **回程（Node→Hub）**：WS 在线 + 心跳/摘要新鲜 + epoch 匹配。
- **去程（Hub→Node）**：最近 ping/命令 ack 在窗口内，失败计数未越线。
- 节点健康 = 两者皆通；任一不通 → 节点异常（原因：连接断 / 心跳静默 / 去程无响应）。

### 4.2 Agent 级
- **回程（agent→Hub）**：
  - 节点回程必须通（传输前提）；
  - 在跑时：`eventSeq` 持续前进或有活动事件，且最近活动在阈值内；超过阈值 = 挂死（回程断）。
  - 空闲时：心跳摘要中该 agent 的 `processState` 新鲜（active/sleeping/stopped）即算证明；摘要里缺失且 DB 期望在跑 = 回程异常（进程事实丢失）。
- **去程（Hub→agent）**：
  - 正向：`applied ack`、唤醒/探测 ack、或摘要显示进程 active / sleeping(可唤醒) 且队列未满；
  - `queueFull`/QUEUE_FULL = 通但拥塞（降级，**仍属异常一侧**，可自愈）；
  - ack 超时 / 唤醒失败 / 进程不可用且唤醒失败 / 节点离线 = 去程断。
- 正常 = 回程通且去程通且无拥塞；异常必须能说出是哪条边 + 原因 + 自何时起 + 最近一次各方向正向证据时间。

### 4.3 存放
- Hub 内存维护证据时间戳与派生健康，随证据即时更新；持久化只保留最小重启兜底位，重启后以 hello 重建，不是第二份事实源。
- 低频 reconciler（如 5s）负责超时判定、触发探测/恢复，不单独存状态表。

## 5. 可见状态归约（替换事件直写终态）

输入：期望态（Hub）× 报告事实（Node 摘要/快照/事件）× 通道健康 × 显式动作。

- 回合结果（超时、模型报错、非重试错误）只写 `lastError` / 最近回合结果，**不直接改生命周期状态**。
- 显式 stop/archive → stopped/archived，不自动唤醒（唯一人工恢复态）；site changed 是路由不是故障。
- 期望在跑 且 报告 active 且 双向健康 → running/idle（按 turn 状态）；starting 由正向证据（摘要 active / ready）收口为 idle，超时转 stalled 自动重试。
- 任一通道异常 → `stalled`（带健康原因）；自动恢复预算耗尽 → `error`（需关注），但**任一正向证据回来即自动恢复**（审计 + 次数上限），不是单向门。
- 状态迁移表保留给显式动作与安全护栏；健康驱动的迁移统一由 reconciler 执行（compare-and-set + 审计），不再为每种事件各开口子。
- 错误分类收口到 supervisor：所有适配器（opencode/claude/codex/pi/dsh）统一标「可重试/可恢复 vs 不可重试」，不再按 code 特判。

## 6. 投递层（F2，与本文合并为一个方案）

- 每消息每 agent 一行：`pending → applied | dead-letter(abandoned) | deferred`。重试有预算（按失败分类的 attempts + 最大存活时间 + 退避 500ms→30s），传输类/拥塞类预算更长。
- 行不再因可恢复的 agent `error` 被终局化；只有显式 stop/archive 或预算耗尽才终局。
- 预算耗尽 → 显式 dead-letter：原因、次数、通知发送者、审计、Secretary/Boss 可手动重投（复用原行 id/seq）。
- `cursor` 保持「成功投递位置」原义；另用连续已解决前缀 `room:<id>:resolved`（`max(cursor, resolved)` 接 `room_say` 闸）；`deferred` 不推进。
- at-least-once、seq 顺序、Node `lastAppliedSeq`/requestId 去重不变；不静默丢消息。

## 7. Reconciler：统一恢复路径

每个 tick + 事件驱动；按 agent 限额（默认每小时 3 次，退避 500ms→30s）+ 审计。

| 异常 | 判定依据 | 自动恢复 | 收口证据 |
|---|---|---|---|
| 节点离线（双向断） | WS 关闭或心跳静默 > 3×间隔 | Node 自动重连（退避）→ hello 权威快照对账 → pending 行按 lastAppliedSeq 重放 | 快照 active + 首次 applied |
| 去程无响应（Node 在线） | ping/命令 ack 超时 | 重试 ping/命令；仍无响应则标节点去程异常、暂停投递退避重试 | ack 恢复 |
| 回程沉默/挂死（Node 在线） | 运行中 eventSeq 停滞或无活动超阈值 | 向 Node 要新鲜快照确认 → 挂死则取消当前轮（interrupt）→ 按存储 spec+session 自动唤醒 | ready / active 摘要 / turn 事件 |
| 进程事实丢失（摘要 absent/stopped 而期望在跑） | 摘要与期望不符 | 按存储 spec+session 自动唤醒（配额） | 摘要 active/ready |
| 去程拥塞 | queueFull/QUEUE_FULL | 行保持 pending 退避重试；容量事件（turn.finished/idle/ready）立即重试 | 首次 applied |
| 投递 ack 超时/丢失 | 无 ack | 原 seq 重试，Node 检查点去重 | ack applied |
| 回合失败（超时/模型错） | runtime 事件 | 仅记 lastError；投递不阻断、状态不终态化 | 下次成功回合或 ack |
| 重试耗尽 | 预算用完 | 显式 dead-letter + 通知 + 审计 + 可手动重投；resolved watermark 解闸 | 人工重投后 applied |
| 显式 stop/archive | 用户动作 | 不自动唤醒；deferred 行不推进水位 | 人工 start |

## 8. 分期落地（同一目标模型，不依赖临时止血）

1. **协议与探测**：心跳摘要 + epoch + eventSeq；Hub 心跳超时判定；node.ping/pong；老节点兼容回退。
2. **证据与归约**：Hub 内存健康投影；状态归约函数（先只读展示两条通道，再接管健康驱动的迁移）；回合结果只写 lastError；适配器错误分类统一。
3. **Reconciler 恢复**：节点/回程/去程各路径 + 配额/退避/审计；替换零散恢复（只靠 hello + 人工 start）。
4. **投递完成性（F2）**：I1/I4（终局分类/重试预算/dead-letter/手动重投）+ I2（resolved watermark 接闸）+ I3 并入归约。
5. **可观测**：Agent 视图/API 展示 回程 / 去程 / 原因 / 自动恢复次数；SSE 与审计事件（health.degraded / health.recovered / delivery.dead_lettered / agent.recovered）。

每一步可独立开关、可回退；全部落地后旧路径（TTL 判定、error 单向门、可恢复 error 终局化 failed）被替换，不保留双轨。

## 9. 兼容与回退

- 不改 wire 必填字段：摘要为可选扩展；老 Node/新 Hub、新 Node/老 Hub 均按能力降级（老 Hub 忽略新字段）。
- 不加表/列：resolved 用现有 cursors scope；健康投影内存派生 + 重启由 hello 重建。
- 回退：协议字段可停用退回现有 hello 对账；归约函数/开关关闭退回旧状态机；watermark 忽略即旧闸行为；cursor 从未被改写。
- 不做：exactly-once、自动重启显式 stop/archive、跨 Hub 多活、无限复活 error、按高 seq 先发。

## 10. 验证矩阵

- 协议：心跳摘要解析/老节点无摘要回退/epoch 不匹配丢弃/eventSeq 断档触发快照。
- 节点：WS 断开即离线；心跳静默 45s 判离线；重连 hello 对账并重放；Hub 重启后由 hello 重建健康。
- 回程：运行中静默 → 回程断 → interrupt+唤醒 → 恢复；摘要缺进程 → 自动唤醒；唤醒失败配额耗尽 → error → 正向证据回来恢复。
- 去程：QUEUE_FULL 降级并自愈；ack 丢失重试去重；回合超时（opencode/claude/codex/pi）只记 lastError、投递继续；死信 + watermark 解闸 + 手动重投。
- 兼容/回归：delivery-windows、e2e F1–F11、拒绝路径零副作用、关键用例 `-race`。
- 验收：任一单边异常在阈值内被判为异常并自动恢复，无需人工；不再出现 NOT_CAUGHT_UP 死锁；at-least-once/seq 顺序/cursor 语义不回退。

## 11. 实施现状（F2 + P1，本 PR，2026-12-21）

### 11.1 F2 投递完成性（已完成并复核，`lead/deadlock-fix`，PR #48）

| 交付 | SHA | 内容 |
|---|---|---|
| C 源头分类 | `0e81f16` | 可重试 `TURN_TIMEOUT` → `stalled`；连续 3 次才 `error`（带 `TURN_TIMEOUT_ESCALATED`）；不可重试仍 `error` |
| I1 + I4 | `ff10713` | `failure_class`（abandoned/deferred）、按类重试预算（回压 20 次/10m，传输 60 次/24h）、dead-letter notice + 审计、Secretary 专用 `delivery_requeue`（原行 id/seq） |
| I2 | `ac18fc0` | `room:<id>:resolved` 连续已解决前缀；`room_say` 闸取 `max(cursor, resolved)`；不跨 pending/dispatched；审计 `cursor.resolved_advanced` |
| I3 | `9704e5c` | 窄口 `error→idle`：正向证据 + Node active + 无在途 + 可重试超时 + 每小时 3 次（从审计计数，重启有效）；不改全局状态机 |

### 11.2 P1 双向协议、健康投影与恢复（已完成并复核，PR #48）

| 交付 | SHA | 内容 |
|---|---|---|
| P1-A 协议与证据采集 | `c30b7cc` | `internal/nodewire/nodewire.go`：可选 `Frame/Hello.Epoch`、`Heartbeat{Epoch,SentAt,Agents[]AgentDigest}`、`node.ping`/`node.pong`（`NodePing`/`NodePong`）；`internal/node/ws.go`、`internal/node/executor.go`：每 WS 连接随机 hex epoch + writer 给所有 Node→Hub 帧盖 epoch（不回显入站）、心跳带 epoch+sentAt+`HealthDigest()`、`node.ping`→立即 `node.pong`；`internal/hub/nodews.go`：记录 hello epoch、后续入站帧 epoch fence（不匹配丢弃、旧 Node 空 epoch 放行）；`internal/app/node_evidence.go`：纯内存记录 Connection/Epoch/心跳摘要/pong 证据（`RecordNodeConnected/Disconnected/Heartbeat/Pong`、`NodeEvidence`、`NodeEpoch`） |
| P1-B 适配器超时分类 | `dbb10bf`、`f9a76ad` | claude/codex/pi 的 `TURN_TIMEOUT` error 事件标 `retryable:true`（`adapterutil.RetryableErrorEvent`，opencode 原有已带）；codex 加 per-turn guard，一个超时回合只发一次 `TURN_TIMEOUT`（新回合可再次触发），避免 supervisor 连续阈值被重复计时 |
| P1-C 只读健康投影 | `48fb7e0` | `internal/domain/shared/types.go`：`shared.ChannelHealth` + `Agent.Health`（仅投影不落库）；`internal/app/channel_health.go`：节点在线/断连/心跳超时、旧 Node 无摘要 unknown、agent 摘要缺失/静默、queueFull、sleeping/stopped 规则与 `Since` 内存记录；`decorateRuntimeProjection` 填充，list/detail API 均带出 `health` |
| P1-D Reconciler | `2c818e1` | `internal/app/node_reconciler.go`：5s tick（仅 nodeExecution）；主动节点判定并接线 `decorateNode`（有本进程证据时 Connected+心跳/frame 新鲜→online，!Connected 或超时→offline，无证据回退原 TTL），状态切换写 `node.channel_degraded`/`node.channel_recovered` 审计并 publish `node.health`；能力节点超 `nodePingInterval=30s` 发 `node.ping` 并记录 `RecordNodePingSent`，ping 超时 `ping_timeout=10s` 使 health `outbound=down`；自动恢复仅对 Connected+digest 新鲜节点：`process_missing`/digest 或投影 stopped/sleeping → `autoWakeAgent("reconciler_<reason>")`，`agent_silent` → `runtime.Cancel`，每 agent 每小时最多 3 次（按 `agent.auto_recover` 审计计数，重启有效）+ 内存退避 500ms→30s，成功 publish `agent.recovered`；健康 overall/reason 变化写 `agent.health_degraded`/`agent.health_recovered` 并 publish `agent.health`；不写 status、不转 error |

**验证摘要**：
- F2：`go test ./internal/app ./internal/runtime ./internal/infra/sqlite ./internal/hub ./internal/node -count=1` 全 PASS；关键路径 `-race -count=3` PASS；死锁复现用例从红转绿（`room_say` 成功、行已解决、状态可恢复）。
- P1-A：`go test ./internal/nodewire ./internal/node ./internal/hub ./internal/app -count=1` 全 PASS（nodewire 0.286s / node 15.713s / hub 15.589s / app 50.557s）；新增 nodewire roundtrip、node epoch+heartbeat+ping/pong 与 HealthDigest、hub epoch fence/legacy/no-digest/disconnect、app evidence/pong 用例 `-race` PASS。
- P1-B：`go test ./internal/runtime/... -count=1` 全绿（runtime 44.654s、adapters 0.887s、adapterutil 14.924s、claude 25.564s、codex 23.810s、opencode 124.491s、pi 18.947s）；`TestClaudeTurnTimeoutErrorIsRetryable` / `TestCodexTurnTimeoutEmitsOncePerTurn` / `TestPiTurnTimeoutErrorIsRetryable` 及 `go test ./internal/runtime -run 'TURN_TIMEOUT|TurnTimeout' -count=1` 全 PASS。
- P1-C：`go test ./internal/app -run 'ChannelHealth|Health|Decorate' -count=1` PASS（ok 1.780s）；`go test ./internal/app ./internal/domain/shared -count=1` 全绿（app 50.384s / shared 0.857s）；`go test -race ./internal/app -run 'TestChannelHealth' -count=1` PASS。
- P1-D：`go test ./internal/app -run 'Reconcil|ChannelHealth|Health|Decorate' -count=1` PASS（ok 13.351s）；`go test ./internal/app ./internal/domain/shared -count=1` 全绿（app 59.346s / shared 0.274s）；`go test -race ./internal/app -run 'TestReconciler|TestChannelHealthPingTimeout' -count=1` PASS。
- 合并树（`2c818e1`）：`go test ./internal/app ./internal/nodewire ./internal/node ./internal/hub -count=1` 全 PASS（app 57.728s / nodewire 1.985s / node 17.526s / hub 17.820s）。app 全量在多次运行中一次出现过已知时序 flake `TestM66RevokeNodeReconcile`（`cursor advanced by cancelled delivery: 0 → 1`），基线 `1c50323` 同样可复现（约 2–3/20 次），重跑通过，不属 P1 改动引入。

**偏差与未完成（诚实记录）**：
- F2：schema v10 同一迁移新增可空列 `deliveries.failure_class` 与 `deliveries.requeued_at`（部署时自动迁移，迁移前有本地 `.bak` 快照）；旧 `failed` 行 `failure_class` 为 NULL，不能直接 requeue，旧行 `requeued_at` 为 NULL 时年龄预算回退 `created_at`；重投按原始 `max(created_at, requeued_at)` 计算有界预算，且重投前校验 Node 检查点（projection 缺失/seq≤lastApplied 拒绝），replay 仅对 attempts>0 或 dispatched 行按 lastAppliedSeq 结算。重试预算目前是代码默认 + Deps 注入，未进 `config.toml`。Boss 的 HTTP 入口未加；目前 Secretary 可通过 MCP `delivery_requeue`。
- P1 Web UI：Agent 视图/API 已带 `health`（回程/去程/overall/reason/since/最近证据时间），但 **Web UI 健康标签未做**，仅 API JSON 字段。
- P1 Reconciler 限次：每 agent 每小时 3 次恢复动作 + 退避；配额耗尽时只停止动作并记录日志/审计，**不写 `status=error`**（避免把“暂时没恢复”误报成终态，留待后续）。
- P1 可观测：`eventSeq` 已随心跳摘要上报并记录，但**断档尚未触发按需 `node.agent.snapshot`**（仅记录/可观测，留待后续）。
- P1 ping：`node.ping` 的 `Seq` 按连接单调（新连接 `RecordNodeConnected` 清空 evidence 后从 1 开始），非跨重连全局单调；Hub 侧 `LastAckedAt` 取 broker 各 agent projection 的最近成功 ack 时间。
- P1 端到端：真实 Node↔Hub WebSocket 的 ping→pong 端到端未跑（`internal/node` 与 `internal/hub` 各有协议单测；app reconciler 用 fakeNodeConn 捕获 ping + 注入 pong）；真实 Claude/Codex/Pi CLI 超时后可恢复性未做真实进程端到端验证（fake CLI / conformance 路径已验证适配器事件与运行时分类）。

## 12. 讨论收敛与后续项

**已收敛（Mellow Lucy + Able Mason）**：
- P1（协议扩展 + 健康投影）是目标模型的一部分，不是可推迟的附加项：只靠 `hello`/按需快照测不到空闲 agent 的回程、运行中挂死与事件断档。
- 协议扩展保持最小：心跳载荷**可选**字段（`epoch` / `processState` / `queueDepth` / `lastAppliedSeq` / `eventSeq`）+ 现有命令 ack 度量去程 + 低频 ping；旧 Node 无摘要时退回现有行为，不阻塞连接。
- 健康是**派生**：事实只用 Node 摘要/快照 + 投递 ack；Hub 内存派生，只持久最小重启兜底位；低频 sweep 只做超时判定与触发恢复。
- 状态迁移由**一个 reconciler** 统一执行（compare-and-set + 审计），不为每种事件各开口子。
- 投递层（F2，I1–I4）是本方案的子集，已在 PR #48 全部落地。

**已裁决并已落地**：
1. P1 优先级：Boss 已裁决本期实施；P1-A–P1-D 已实现并合入 PR #48（`c30b7cc` / `dbb10bf`+`f9a76ad` / `48fb7e0` / `2c818e1`），现状、验证与偏差见 §11.2。
2. 已裁决：`resolved` 参与发言闸（接受「已解决」语义）· 自动恢复默认每小时 3 次、500ms→30s · dead-letter 终局可手动重投。

**review 要求 / 后续项**：
- **Web UI 健康标签**：在现成 Agent 状态展示处只读呈现 `health`（回程/去程/原因/自动恢复次数）留待后续 UI 任务；当前以 API 字段为准。
- **发布说明**：`CHANGELOG.md` 顶部已新增「未发布（PR #48，待 review）」汇总 F2 + P1 与发布注意（schema v10 迁移、工具面 69→70、重试预算为代码默认、协议可选字段与旧 Node 回退、不改 cursor 语义），发布前按 Mellow Lucy review 要求复核。
- **待补端到端/后续**：真实 Node↔Hub WS ping→pong 端到端、真实 Claude/Codex/Pi CLI 超时恢复验证、`eventSeq` 断档触发按需快照、reconciler 配额耗尽后的终态策略（当前仅停动作+日志，不写 error）。
