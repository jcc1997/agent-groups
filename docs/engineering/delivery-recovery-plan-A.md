# A 方案：存量投递对账恢复（最小设计，一图看懂）

- 需求：`req_20261220T034101_2ece041d`（长回合 TURN_TIMEOUT 后 room_say 被 NOT_CAUGHT_UP 卡住）
- 前置：C 已合入（`0e81f16`）——可重试超时不再第一次就打成 `error`。
- 性质：**只设计，不实现**。所有动作都需 Boss 授权（见末尾）。

## 一图看懂

```mermaid
sequenceDiagram
  autonumber
  participant Q as 存量问题
  participant L as 守护逻辑
  participant H as Hub 存储
  participant N as 节点

  Q->>L: error agent · failed 行 · 卡住的 cursor
  N-->>L: 正向证据：turn.finished / status=idle
  L->>L: 窄口判断：可重试 TURN_TIMEOUT · 节点 active · 无在途 · 未超配额
  alt 不满足
    L-->>Q: 保持现状（不写数据，只记日志）
  else 满足
    L->>H: A1 error→idle（原子守卫）
    L->>H: 写审计 agent.reconcile_recovered
    L->>H: A2 failed 行→pending（原 id/seq，每行 1 次）
    L->>N: 重投（既有自动排水，按 seq）
    N-->>L: applied / failed
    alt 送达
      L->>H: cursor 前进
      L-->>Q: room_say 解闸
    else 未送达且配额/次数用完
      L-->>Q: 保持现状，报 Leader/人工
    else 未送达且仍有配额
      L->>N: 再重投（不超过上限）
    end
  end
```

## 三句话

1. **A1**：只对「有正向证据、最后错误是可重试超时、节点确实活着、没有在途、且没超配额」的 agent，允许一次 `error→idle`；不是全局放开。
2. **A2**：只对这类失败的投递行原地重投，保留原 id/seq，靠已有的 Node 去重与 `lastAppliedSeq` 结算保证不重复副作用；每行 1 次、每 agent 每小时有上限。
3. **必须成对**：只做 A1，cursor 不前进，`room_say` 仍被挡住；A2 才能让消息真正送达并解闸。read-ack（A3）只治「说不出」，不做。

## 为什么需要 A

C 只切断**新事件**的源头。存量还有三类：已经 `error` 的 agent、已经被终态化为 `failed` 的投递行、因此停在旧 `cursor` 的房间。`room_say` 只认 `latest > cursor`，而 `room_read` 不推进 cursor，于是「收不到」被放大成「说不出」，目前只能人工 `agent_start` + 换站两步恢复。

详细证据见 [delivery-deadlock-investigation.md](delivery-deadlock-investigation.md)；投递保证（at-least-once、Node 检查点去重）见 [delivery-semantics.md](delivery-semantics.md)。

## 关键决策

| 决策 | 结论 | 理由 |
|---|---|---|
| A1 + A2 | **必须成对** | 只恢复状态不重投，旧消息仍丢、cursor 仍不动 |
| A3 read-ack | **不做** | 只让 agent 能说话，不解决漏收，且削弱「先赶上再发言」 |
| 重投方式 | **原行原地**（同 id/seq） | 复用 Node requestId 去重，不新建重复行 |
| 全局状态机 | **不改** `CanTransition` | 只在审计窄口里做一次条件迁移 |
| 默认配额 | 每小时 3 次对账 / 3 行重投 / 每行 1 次 | 有上限，避免无限复活 |
| C 的阈值 | **不削弱** | 连续 3 次超时才 error，A 的配额不许把它变成无限重试 |
| 上线方式 | 开关默认关，先 A1 后 A2 | 可观察、可回退 |

## A1：窄口条件

触发只认两种正向证据：该 agent 的 `turn.finished` 或 `status=idle`。全部满足才执行：

1. agent 当前是 `error`；
2. 最后错误可判为可重试 TURN_TIMEOUT（优先内存，Hub 重启后从失败行的 `last_error` 解析）；
3. Node 模式下进程快照为 `active`（进程在、spec 在）；快照缺失则拒绝；
4. 没有在途投递，且能拿到该 agent 的投递锁；
5. 最近 1 小时对账次数未超上限。

执行：`UpdateAgentStatusFrom(idle, from=[error])` 原子更新 → 清 `lastError` → 发 `agent.status` → 写审计 → 进 A2。若更新返回 false（并发 stop/archive），静默放弃。

## A2：失败行怎么重投

- 只挑：`status=failed`、`last_error` 含 `agent is error: TURN_TIMEOUT`、`seq>0`、房间仍是当前 site（或命中既有 office 例外）。
- 先看 Node 的 `lastAppliedSeq`：`seq<=lastApplied` 直接走既有 settle（置 applied、修 cursor、不重发）。
- 否则原地改回 `pending`，保留 id/seq/message_ids，然后 `kickPendingDrain`，由既有自动排水按 seq 顺序发送。
- 每行最多 1 次、每 agent 每小时最多 3 行；再次失败就保持 `failed`，不再自动重试。
- 备选「用 backlog 新建行」只在 Boss 拒绝改 failed 行时考虑；它会产生新的 requestId，存在重复起一轮的风险。

## 兼容窗口

- 纯 Hub 侧改动：不改 wire、不改 Node、不加表/列；新旧节点可混跑。
- 默认开关关闭；配置项建议 `delivery.reconcile_enabled` 与 `delivery.reconcile_requeue_enabled`。
- 数据无迁移：重投只是把现有行改回 pending；已 applied 的行和已前进的 cursor 本来就是正确账实。

## 失败影响与回退

| 风险 | 后果 | 对冲 |
|---|---|---|
| 误判可重试 | 多跑一轮，再失败一次；不丢消息 | 只认超时 + 节点 active + 在途检查 + 配额 + 审计 |
| 快照陈旧/僵尸进程 | 发送失败，行走既有 pending 或再次 failed | 不改投递失败语义，配额止损 |
| 重复执行 | 最多一次额外 turn | 原 requestId 去重 + `lastAppliedSeq` 结算 |
| 与 stop/archive 竞争 | 复活已停止 agent | `from=[error]` 原子守卫 + 锁内检查 |

**回退**：关开关即恢复今天的行为，无需数据迁移；已重投的行就是普通 pending 行，已 applied 的行和 cursor 不回滚。

## 审计

actor 统一为 `system`，写既有 `audit_log`：

| action | target | 关键 detail |
|---|---|---|
| `agent.reconcile_recovered` | agentId | 旧/新状态、错误分类、证据事件、节点进程状态、窗口内次数 |
| `delivery.requeued` | agentId | deliveryId、seq、roomId、原 last_error、lastAppliedSeq、窗口内次数 |
| `delivery.reconciled_settled` | agentId | 走 settle 不重发的 deliveryId/seq |

配额用 `audit_log` 计数实现，不加列。**拒绝路径零副作用**：分类不符、进程非 active、有在途、超配额、站点不符都只记日志，不改任何表。

## 测试计划

- **A1 恢复**：turn.finished / status=idle 两条触发；Hub 重启后（内存清空、只剩失败行）仍能分类。
- **A1 拒绝**：非可重试错误、进程 stopped/sleeping/缺失、在途、锁被占、超配额、并发 stop/archive。
- **A2 成功**：失败行 → pending → applied → cursor 前进 → room_say 成功。
- **A2 边界**：`seq<=lastApplied` 只 settle 不重发；再次失败不循环；非标记行不重投；站点不符跳过；多行严格按 seq；ACK 丢失只应用一次。
- **拒绝断言**：对比前后 agent 行、deliveries、cursors、notices、audit 计数全部不变。
- 命令：`go test ./internal/app ./internal/runtime ./internal/node ./internal/infra/sqlite -count=1`，关键用例加 `-race`。

## 需 Boss 授权

1. A1：允许一次带条件的 `error→idle`（审计窄口，不改全局状态机）。
2. A2：允许把指定标记的 `failed` 行原地改回 `pending` 并重发（触及投递/重放语义）。
3. 配额默认值：每小时 3 次对账 / 3 行重投 / 每行 1 次。
4. 开关默认关闭，先 A1 观察、再 A2。
5. 是否保留 A3 read-ack 作为应急兜底（建议不保留）。
6. C/A 交互：A 是否可对 C 升级后的 error 也做有限对账，或先给升级错误加独立标记（否则会削弱 C 的阈值）。

## 明确不做

- 不改 cursor 推进规则，不把未投递消息标记已读，不长期放宽 `room_say` 闸。
- 不对非超时失败重投，不自动重启 runtime、不自动改派。
- 不宣称 exactly-once，不改 Node 投递窗口协议。
- 最小集不加表/列/索引，不做数据回填。

## 证据索引（只列关键）

| 主题 | 位置 |
|---|---|
| 状态机终态 | `internal/domain/agents/agents.go:62-100` |
| 事件→状态与拒绝 | `internal/app/runtime_events.go:34-102` |
| 失败行终态化 | `internal/app/delivery_replay.go:326-425` |
| 成功结算/游标 | `internal/app/delivery_replay.go:144-222` |
| 自动排水 | `internal/app/delivery_auto_drain.go:230-281` |
| 发送闸 / room_read | `internal/app/tools.go:384-499` |
| 投递行/游标存储 | `internal/infra/sqlite/notices_delivery.go:263-314`、`internal/infra/sqlite/agents_rooms.go:138-154` |
