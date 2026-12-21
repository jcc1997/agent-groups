# A 方案：从补丁到不变式（F1 vs F2）

- 需求 `req_20261220T034101_2ece041d`；前置 C 已合入（`0e81f16`，可重试超时不再第一次就 `error`）。
- 性质：设计文档；I1+I4（`ff10713`）、I2（resolved watermark）与 I3（error 有限恢复）均已实现。关联 [delivery-deadlock-investigation.md](delivery-deadlock-investigation.md)、[delivery-semantics.md](delivery-semantics.md)。

## 结论先行

**推荐 F2 作为目标契约，分两期落地（I3 随后）；F1 保留为 F2 的一个子集，不作为最终答案。**
F1 只修「可重试超时」这一类；任何其他终局失败（site changed、messages missing、runtime 配置错、agent stopped）仍会让 `cursor` 永久落后、`room_say` 永久被挡。F2 把「每条消息最终 applied 或显式 dead-letter」「已解决位置不被终局失败卡住」「error 有限恢复」「重试有界」变成不变式，死锁在定义上无法长期存在。

## 一图看懂

```mermaid
sequenceDiagram
  autonumber
  participant Q as 问题现场
  participant N as 节点
  participant H as Hub 投递/状态
  participant G as 发送闸
  participant P as 人（Leader/Secretary）

  Q->>H: error agent · failed 行 · 落后 cursor
  N-->>H: 正向证据：turn.finished / idle / active
  H->>H: error 有限恢复（可重试超时 + 配额）并审计
  H->>N: 重试投递（有上限 + 退避）
  alt applied
    N-->>H: applied（lastAppliedSeq）
    H->>G: cursor 前进
    G-->>Q: room_say 解闸
  else 重试耗尽
    H->>H: 显式 dead-letter（原因 + 审计）
    H->>P: 可见通知（可手动 requeue）
    H->>H: resolved watermark 前进（仅连续已解决前缀）
    H->>G: watermark 覆盖 latest
    G-->>Q: room_say 解闸（消息仍可 room_read）
  end
```

## F1 与 F2

| | F1（A1/A2 补丁） | F2（不变式） |
|---|---|---|
| 范围 | 只处理可重试超时造成的 error/failed | 所有终局失败 |
| 核心动作 | 条件 `error→idle` + 有限重投 + 配额 | applied 或显式 dead-letter；已解决位置前进；error 有限恢复；重试有界 |
| 可逆性 | 高（关开关即可） | 高，**前提是保留 cursor、另加 watermark**；直接重定义 cursor 则前向不可逆 |
| 语义变化 | 小，仅超时类恢复 | 「caught up」从「已读」变为「已解决」 |
| 风险/工作量 | 中 / 小 | 中高 / 中 |
| 能否彻底 | 否（只修一类） | 是（I2 落地后定义上不会长期死锁） |

F2 的四个不变式：**I1** 每行最终 applied 或显式 dead-letter；**I2** 已解决位置不因终局失败永久落后；**I3** agent error 只在正向存活证据下有限恢复并审计；**I4** 重试有上限与退避，dead-letter 人工可见可处理。

## F2 怎么落地

### I1 + I4：显式结局，不再永久悬置

- 物理上可继续用 `failed`，但必须有分类：`abandoned`（放弃：超时耗尽、消息缺失）与 `deferred`（可等：site changed、agent stopped、runtime unavailable）。只有 `abandoned` 算 dead-letter。
- 每条 `abandoned` 都必须有：原因、尝试次数、发送者 notice、SSE、审计、以及 **Secretary/Boss 的手动 requeue**（复用原行 id/seq）。
- 重试预算：按 attempts + 最大存活时间 + 既有指数退避（500ms→30s）收敛；耗尽后 dead-letter，不再无限 pending。传输类（节点离线）预算应明显长于回压类。**已实现默认值（I1+I4）**：回压 20 次/10m，传输 60 次/24h，未知错误按传输；手动 requeue 重置该行预算（当前没有每小时重投上限）。
- 现状依据：终局行 `internal/app/delivery_replay.go:356-362`；重试与退避 `internal/app/delivery_auto_drain.go:37-41`。

### I2：已解决位置（推荐 watermark，不先改 cursor）

- **已实现**：保留 `cursor` 原义（成功投递位置），在既有 `cursors` 表加一个派生 scope `room:<id>:resolved`（`scope` 是 TEXT，无需 schema 迁移）。`room_say` 闸用 `max(cursor, resolved)`。
- `resolved` 只在 dead-letter 时前进，且**只走连续已解决前缀**：从当前值逐条看房间消息，每条都必须被该 agent 的 applied 或 dead-letter 行覆盖，遇到第一条未解决就停。
- `deferred` 原因**不推进**，保留 cursor，让换站/重启后的 backlog 再次提供该消息。
- 可逆：回退时忽略/删除该 scope，行为立刻回到今天；`cursor` 从未被改写。
- 备选（不推荐先行）：直接把 cursor 定义为「已处理位置」。`CursorSet` 是 MAX 单调，跳错不能回退，且会影响 `enqueueBacklog`（`internal/app/sites.go:459-505`）。

### I3：error 有限恢复

只在 `turn.finished` / `status=idle` 等正向证据、Node `ProcessState=active`、无在途投递、错误分类为可重试超时时，允许一次带审计的 `error→idle`；不改全局状态机，用 `UpdateAgentStatusFrom(from=[error])` 窄口。每 agent 每小时最多 3 次（默认值），耗尽后保持 `error` 只由人工处理。C 升级后的 `TURN_TIMEOUT_ESCALATED` 明确不恢复，因此 I3 不削弱 C 的阈值。

## 三个必答问题

### 1) F2 是否改变 at-least-once / 去重 / 顺序？

- **at-least-once：不改变**。已送达消息仍是至少一次；dead-letter 是新增的**显式放弃**终局，不是静默丢失，且可手动 requeue（之后仍按至少一次）。
- **去重与顺序：不改变**。requeue 保留原 delivery id/seq，Node 的 `lastAppliedSeq` 与 requestId 去重继续生效；每 agent 仍按 seq 升序发送，dead-letter 只是把较低 seq 解决掉（[delivery-semantics.md](delivery-semantics.md)）。
- 唯一语义变化：`caught up` 从「所有消息都读过」变成「所有消息都解决（applied 或显式放弃）」。这是 I2 的代价，必须由 Boss 明确接受。

### 2) dead-letter 后消息是否仍可读？

**是。** 房间消息行不动；`room_read` 按 room/seq 读，与 cursor 无关（`internal/app/tools.go:384-421`）；notice/audit 记录“谁没收到、为什么”。可选给 agent 一条 dead-letter 摘要通知。手动 requeue 用原行 id/seq，内容可再次投递。
注意：一旦 watermark 前进，`enqueueBacklog` 不会自动再提供这些消息，必须显式 requeue。

### 3) cursor 跳过是否安全？

- **直接跳到 dead-letter 行的最大 seq：不安全。** 可能跨过从未入队的 backlog（agent 当时在别的房间），而 cursor 是 MAX 单调，跳错不能回退。
- **安全版本**：只推进「连续已解决前缀」，只在投递锁/事务内推进，绝不跨过 pending/dispatched；只对 `abandoned` 推进，`deferred` 保持原位。
- 因此推荐先加独立 `resolved` watermark（可回退、不影响 backlog）；确认稳定后再讨论是否重定义 cursor。

## 兼容窗口

- 纯 Hub 侧：不改 wire、不改 Node、不加表/列；`resolved` 用现有 cursors scope，旧 Hub 忽略它，缺失即旧行为。`failed` 的物理状态与 API 枚举先保持不变，新增分类放 `last_error` + 审计；若 UI 要显示 `dead_letter`，需同步所有读方。
- 分批：只读统计 → dead-letter 可见性与手动 requeue → resolved watermark 接闸 → error 有限恢复。每步独立开关。

## 失败影响

| 风险 | 后果 | 对冲 |
|---|---|---|
| watermark 前进过多 | agent 没读就发言 | 连续前缀 + 只对 abandoned + 审计 + 消息仍可读 |
| dead-letter 误判 | 消息不自动送达 | 可见通知 + 手动 requeue + 原行重投 |
| 重试预算过低 | dead-letter 噪声变多 | 分类预算 + 观察指标 + 可调 |
| error 误恢复 | 多跑一轮坏 turn | 正向证据 + 每小时上限 + 审计 |
| requeue 重复 | 重复应用 | 原 id/seq + Node 检查点去重 |

## 回退

- 推荐路径（watermark）：关开关或删除 `room:<id>:resolved` scope 即恢复旧行为；cursor 未被改写，dead-letter 行可手动 requeue。
- 若采用 cursor 重定义：前向不可逆，回退只能“重新入队 skip 掉的消息”，不能回退 cursor。这是不建议先改 cursor 的主要原因。
- 推荐路径无 schema 迁移，无数据回填。

## 审计

| action | target | 关键 detail |
|---|---|---|
| `delivery.dead_lettered` | agentId | deliveryId、seq、roomId、原因分类、attempts、messageIds、通知对象 |
| `delivery.requeued_manual` | agentId | deliveryId、seq、actor、原因、原 last_error |
| `cursor.resolved_advanced` | agentId | roomId、旧/新 watermark、覆盖的 deliveryIds、连续前缀证明 |
| `agent.reconcile_recovered` | agentId | 旧/新状态、错误分类、证据事件、节点进程状态、窗口内次数 |

拒绝路径（分类不符、进程非 active、有在途、超配额、非连续前缀）**不写任何表**，只记结构化日志。

## 测试

- **不变式/属性**：排水静止后没有超过预算的 pending；每个终局行都是 applied 或 dead-letter；watermark 永不超过连续已解决前缀；`latest > max(cursor, watermark)` 时一定存在未解决消息（不误放行），全部解决时闸一定放行。
- **场景**：超时 → dead-letter → 闸解 → room_say 成功；发送者收到 notice；手动 requeue 用原 id/seq 送达；site changed/stopped 不推进 watermark 且重入后 backlog 再提供；非可重试 error 保持 error 直到人工；并发 enqueue 与 dead-letter；Hub/Node 重启后 watermark 与 dead-letter 持久。
- **回归**：现有投递窗口/回压/M6.5/M6.6/room gate 用例；`test/distributed/delivery-windows.mjs`。
- **拒绝路径**：逐字段对比 agents/deliveries/cursors/notices/audit 前后不变。
- 命令：`go test ./internal/app ./internal/runtime ./internal/node ./internal/infra/sqlite -count=1`，关键用例加 `-race`。

## 推荐与分期

1. **期 1（低风险、可逆）**：I1+I4 分类、重试预算、可见 dead-letter、手动 requeue（复用 A2 的原行方式）。
2. **期 2（真正消灭死锁，已实现）**：`resolved` watermark 接 `room_say` 闸；I3 的 A1 有限恢复已随后实现。

## 需 Boss 授权

1. dead-letter 作为显式终局，并允许 Secretary/Boss 手动 requeue（触及投递/重放语义）。
2. `resolved` watermark 参与 `room_say` 闸：即接受「已解决」而非「已读」作为可发言条件（触及 D3 §2.5 顺序语义）。
3. 重试预算与退避默认值（按错误分类）。
4. error 有限恢复的条件、每小时上限。
5. 分期与开关默认值。
6. 是否最终重定义 cursor（前向不可逆），还是长期保留 watermark。

## 明确不做

- 不把 at-least-once 宣称成 exactly-once；不静默丢弃消息；不无限复活 error agent。
- 不自动重启 runtime、不自动改派；最小路径不加表/列/索引或做数据回填；不让高 seq 先于低 seq 发送。
