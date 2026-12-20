# A 方案：存量投递对账恢复的最小设计

- 需求：`req_20261220T034101_2ece041d`（长回合投递 TURN_TIMEOUT 后 room_say 被 NOT_CAUGHT_UP 卡住）
- 前置：C 方案已实现并复核（`0e81f16`，可重试 TURN_TIMEOUT 源头归类为 `stalled`，连续 3 次才升级 `error`；见 [delivery-deadlock-investigation.md](delivery-deadlock-investigation.md)）
- 本文性质：**只设计，不实现**。所有改动都需 Boss 授权（§10），本文不改变任何生产行为。
- 关联基线：[delivery-semantics.md](delivery-semantics.md)（at-least-once、Node `lastAppliedSeq` 去重）、[runtime.md](../runtime.md)

## 0. 结论先行

C 只切断**新事件**的源头。已经处于 `error` 的 agent、已经被终态化为 `failed` 的投递行、以及因此停在旧 `cursor` 的房间，仍然没有自愈路径。A 的最小可用子集是两件事，必须成对：

1. **A1（窄口状态对账）**：在收到节点 `turn.finished` 或 `status=idle` 正向证据时，仅当 agent 处于 `error`、最后错误属于「可重试 TURN_TIMEOUT」、节点进程确为 `active`、且没有在途投递时，允许一次带审计的 `error → idle`。
2. **A2（失败行有限重投）**：只对 `last_error` 命中「agent is error: TURN_TIMEOUT…」的 `failed` 行，按原 `id`/原 `seq` 改回 `pending`，交给既有自动排水；每行最多一次、每 agent 每小时有上限。

A1 单独实施不够：失败行不会自己变回 pending，房间 `cursor` 仍然落后，`room_say` 仍被 `NOT_CAUGHT_UP` 挡住；只有 A2 把漏掉的消息真正送达并推进 cursor，死锁才闭环解除。A3（显式 read-ack）只治「说不出」，不治「收不到」，不建议进入最小集。

## 1. 现状与证据

### 1.1 C 之后仍然存在的三类存量

| 存量 | 为什么 C 不修 | 现状证据 |
|---|---|---|
| agent 状态停在 `error` | C 只改变新事件分类；已持久化的 `error` 是终态，`error` 只能去 `starting/stopped/archived` | `internal/domain/agents/agents.go:80-81`；`internal/app/runtime_events.go:74-79` |
| 投递行停在 `failed` | 行被终态化后没有任何路径把它置回 `pending` | `internal/app/delivery_replay.go:356-362`（agent error 时直接 `failDeliveryRow`）；`internal/app/delivery_replay.go:224-242` |
| 房间 cursor 停在旧值 | cursor 只在投递成功时前进，失败行不推进（这是正确的账实语义）；`room_read` 不写 cursor | `internal/app/delivery_replay.go:144-162`、`:178-203`；`internal/app/tools.go:384-421` |

`room_say` 的闸门只认 `latest > cursor && !inflight`（`internal/app/tools.go:485-499`），所以上述三者叠加就是生产死锁：收不到 → 说不出 → 也不会再有新消息来推动 cursor。

### 1.2 关键事实：哪些证据是持久的

- **持久**：`deliveries.last_error`（如 `agent is error: TURN_TIMEOUT: opencode turn did not finish within 10m0s`）、`deliveries.status/seq/message_ids`、`cursors.last_seq`、`notices.payload`、`audit_log`。表结构见 `internal/infra/sqlite/schema_v1.sql:126-174`、`:326-335`。
- **非持久**：agent 的 `lastError` 投影只在内存（`internal/app/last_error.go:8-46`），Hub 重启即丢；Node 进程快照（`ProcessState`、`LastAppliedSeq`）也只在 Hub 内存（`internal/app/node_broker.go:54-62`、`:856-865`）。
- **Node 侧持久**：`state.json` 的 `sessionId/processState/lastAppliedSeq/lastAppliedMode`，经 `node.hello`/`node.agent.snapshot` 上报（`internal/nodewire/nodewire.go:96-115`；语义与实测见 [delivery-semantics.md](delivery-semantics.md) §2）。

因此 A 的错误分类不能只依赖内存 `lastError`：Hub 重启后必须能从失败行的 `last_error` 复原同一判断。

### 1.3 现有手动恢复路径

`agent_start`（仅 Secretary/Boss，`internal/app/agent_tools_m7.go:65`）把 `error` 推到 `starting`，再换站/重入触发 `enqueueBacklog`，为 `seq > cursor` 的消息新建投递行（`internal/app/sites.go:459-505`）。这正是 2026-12-20 生产现场的恢复方式，需要人手两步，且旧失败行仍是 `failed`。

## 2. 目标与非目标

**目标**

- 在无人操作的情况下，让「可重试超时造成的 error + failed 行 + 卡住 cursor」恢复为可投递、可发言。
- 不丢消息、不乱序、不重复应用；所有自动动作可审计、有上限、可关闭。
- 拒绝路径**零副作用**（不改状态、不改行、不改 cursor、不发通知）。

**非目标（本方案明确不做）**

- 不改投递重放保证，不改 cursor 规则，不改 room_say 闸的常规语义。
- 不自动重启 runtime、不自动改派任务、不改 agent 配置。
- 不追求 exactly-once；沿用 [delivery-semantics.md](delivery-semantics.md) 的 at-least-once + Node `lastAppliedSeq` 去重。
- 不对非超时类失败做重投（stopped/archived/site changed/messages missing/runtime config 等仍是终态）。
- 最小集不做 schema 迁移。

## 3. 候选与取舍

### A1. `error → idle` 的条件迁移

**触发（正向证据）**：只在该 agent 的 `turn.finished` 或 `status=idle` 运行时事件到达时尝试。事件本身证明「节点侧这一轮已经结束」，比任何推断都强。

**必要条件（全部满足）**：

1. `agents.status == error`。
2. 最后错误可判定为可重试 TURN_TIMEOUT：优先内存 `lastErrorFor`，为空时从最近一条该 agent 的 `failed` 行 `last_error` 解析（Hub 重启后的持久证据）。
3. Node 模式下 `broker.agentProjection(agentID).ProcessState == active`（进程在、spec 在）。快照缺失或无 broker（in-process runtime 测试）时按「未知」处理：建议拒绝，只有显式 `nodeExecution=false` 的进程内 runtime 才跳过此条。
4. 没有在途投递：`isInflight` 为假且能拿到 per-agent 投递锁（`internal/app/delivery_replay.go:47-61`）。拿不到锁就放弃本次，不阻塞事件循环。
5. 对账配额未耗尽：同一 agent 最近 1 小时最多 N 次（建议 3），用 `audit_log` 计数（见 §8），不新增列。

**实现落点（两个变体）**：

- **A1a（推荐）**：在 `applyRuntimeStatus` 被状态机拒绝的分支里，加一个显式的 `reconcileAgentFromError(...)` 窄函数；它直接调用 `UpdateAgentStatusFrom(agentID, idle, sessionID, now, []string{error})`（store 只按 `from` 列表做原子守卫，`internal/infra/sqlite/agents_rooms.go:138-154`），不修改全局 `CanTransition`。这样只有这一条经过审计的路径能越过终态，其他任何迟到事件仍被拒绝。
- **A1b**：修改 `CanTransition`/`AllowedFrom` 让 `error → idle` 恒真。改动更小但影响面大：任何迟到的 `turn.finished`/`idle` 都能复活真死的 agent，不推荐。

成功后的动作：清内存 `lastError`、`publish("agent.status")`、写审计、触发 A2、`kickPendingDrain`。若 `UpdateAgentStatusFrom` 返回 `updated=false`（并发 stop/archive 赢了），静默放弃。

**为什么需要授权**：`error` 是文档化的终态（D1 §5.2）。即使不改 `CanTransition`，一个受控的越权迁移仍然改变了终态语义的合同。

### A2. `failed` 行的有限重投

**只重投这样的行**：

- `status = failed`；
- `last_error` 命中 `agent is error: TURN_TIMEOUT…`（或后续新增的明确标记，见 §9 的 C/A 交互）；
- `seq > 0`（旧路径行没有 seq，重放顺序不可证）；
- 该 agent 刚完成 A1 对账；
- 行的房间仍是该 agent 的当前 site，或命中既有 office-leader 例外（复用 `processReplayRowLocked` 的站点门禁语义，避免重投后立刻再次 `site changed`）。

**重投方式（推荐：原行原地）**：

```sql
UPDATE deliveries
SET status = 'pending', last_error = 'reconciled: ' || COALESCE(last_error, '')
WHERE id = ? AND status = 'failed'
```

- 保留原 `id`、原 `seq`、原 `message_ids`。`(agent_id, seq)` 有唯一索引（`internal/infra/sqlite/schema_v8.sql:24`），不会产生重复 seq。
- 原 `id` 就是 Node 侧的 `requestId`：若该行其实已被 runtime 接收过但 ACK 丢失，Node 的内存去重或持久化 `lastAppliedSeq` 会回同一个成功结果，不会重复起一轮。
- 重投前先看 `lastAppliedSeqFor(agentID)`（`internal/app/delivery_replay.go:88-95`）：`row.seq <= lastApplied` 时不改行，直接走既有 `settleAppliedDelivery`（置 applied、按 `message_ids` 修复 cursor、不重发）。
- 重投后 `notePendingDelivery` + `kickPendingDrain`，由既有自动排水按 seq 顺序发送（`internal/app/delivery_auto_drain.go:255-281`）。

**备选：不碰失败行，改走 `enqueueBacklog`**（`internal/app/sites.go:459-505`）。实现更简单、完全不改 failed 行的语义，但会生成新 delivery id：一旦旧行其实已应用而 ACK 丢失，新行无法命中 Node 去重，存在重复起一轮的风险。因此不作为首选，只在 Boss 明确拒绝改 failed 行时采用。

**上限**：每行最多重投一次；每 agent 每小时最多 M 行（建议 3）。上限用 `audit_log` 的 `delivery.requeued` 计数实现，不需要新列。行再次失败后保持 `failed`，不再自动重投。

### A3. 显式 read-ack（兜底）

在 `room_read` 增加 `ack=true`（或新工具 `room_ack`）写 `CursorSet`，让 agent 在确认读过后能发言，即使消息未被投递。

- 优点：不改投递/重放语义，能立刻解除「说不出」。
- 缺点：不解决「收不到」；直接削弱 D3 §2.5「先赶上时间线再发言」的顺序保证；`room_read` 的只读合同被破坏；需要新的权限/审计语义。
- 结论：**不进入最小 A**。只在 A2 未获授权、又需要临时止血时，作为带审计和明确豁免范围的应急工具，由 Boss 单独决定。

## 4. 推荐的最小算法

```text
on event E for agent G:
  if E not in {turn.finished, status=idle}: return
  if store.status(G) != error: return
  if !isRetryableTurnTimeout(lastError(G) or latestFailedRowError(G)): return
  if nodeMode && snapshot(G).ProcessState != active: return
  if inflight(G) || !tryLockDelivery(G): return
  if reconcileCount(G, last 1h) >= 3: return

  if !UpdateAgentStatusFrom(G, idle, session, now, [error]): return
  clearLastError(G); audit(agent.reconcile_recovered, G, evidence)
  publish(agent.status)

  for row in failedRows(G, timeoutMarker) ordered by seq, capped at 3/h:
      if row.seq <= lastAppliedSeq(G):
          settleAppliedDelivery(row)            # no send
      else if !siteAllows(row):
          skip                                   # keep failed
      else:
          requeue(row)                           # same id + seq
          audit(delivery.requeued, row)
  notePendingDelivery(G); kickPendingDrain(G)
```

顺序注意：`handleRuntimeEvent` 对 `turn.finished` 用 `defer` 调 `turnFinished`（`internal/app/runtime_events.go:41-47`），而对账发生在 `applyRuntimeStatus`。若先对账成 `idle`，`turnFinished` 会按回复合同给该 agent 排队一条 system reminder（`internal/app/turns.go:86-139`）。建议在 A 实现时对 `reason=timeout` 的 `turn.finished` 跳过回复合同提醒，或把对账放到 `turnFinished` 之后，并在测试里钉住。

## 5. 兼容窗口

- **纯 Hub 侧改动**：不新增 wire 字段、不改 `nodewire`、不改 Node。新 Hub + 旧 Node、旧 Hub + 新 Node（含 C）都可运行；旧 Hub 不认识新审计 action，只是不展示。
- **无 schema 迁移**（最小集）：重投是 `UPDATE`，配额用现有 `audit_log`。
- **默认开关**：建议配置项 `delivery.reconcile_enabled`（默认 **false**）与 `delivery.reconcile_requeue_enabled`（默认 false），先只开 A1 观察，再开 A2。配置走既有实例设置，不改表。
- **数据兼容**：C 上线前产生的失败行与之后产生的行格式相同，A 不依赖写入时间。与 C 的交互见 §9。

## 6. 失败影响

| 风险 | 后果 | 对冲 |
|---|---|---|
| 把真故障误判为可重试 | agent 被复活一次，投递失败后再次进入终态；不丢消息 | 只认 TURN_TIMEOUT + 节点 active + 无在途 + 每小时上限 + 审计 |
| Node 快照陈旧/进程僵尸 | 发送失败，行走既有 transport 路径保持 pending 或再次 failed | 不改变投递失败语义；上限停止循环 |
| 重复执行一轮 | 最多一次额外 turn 副作用 | 原 delivery id 复用 Node requestId 去重 + `lastAppliedSeq` 结算 |
| 乱序 | 高 seq 先于低 seq | 只重投原行、按 seq 排水；既有 `replayDeferred` 保证低 seq 未完成前不发高 seq |
| 与 stop/archive 竞争 | 复活已停止 agent | `UpdateAgentStatusFrom` 的 `from=[error]` 原子守卫；锁内检查 |
| 配额计数被审计清理影响 | 上限失效 | 进程内计数兜底 + 审计保留期远大于 1 小时窗 |

最坏情况是「多跑一轮 + 再失败一次」，不会出现消息丢失或 cursor 回退。

## 7. 回退

- 关闭配置开关即回到今天的行为；不需要数据迁移。
- 已重投的行就是普通 pending 行，走既有排水/重放；已 applied 的行和已前进的 cursor 是正确的账实结果，不需要回滚。
- 审计行保留（append-only）。
- 若采用 A2 备选（backlog 新建行），回退同样只是关开关；已建行仍是普通投递行。

## 8. 审计

复用 `audit_log`（`internal/infra/sqlite/schema_v1.sql:326-335`），actor 统一为 `system`：

| action | target | detail（建议字段） |
|---|---|---|
| `agent.reconcile_recovered` | agentId | previousStatus, newStatus, errorClass, lastError, evidenceEvent, nodeProcessState, reconcileCountInWindow |
| `delivery.requeued` | agentId | deliveryId, seq, roomId, messageIds, previousLastError, lastAppliedSeq, requeueCountInWindow |
| `delivery.reconciled_settled` | agentId | deliveryId, seq, lastAppliedSeq（走 settle、不重发时） |

- 配额查询：`SELECT ... FROM audit_log WHERE actor_id='system' AND action=? AND created_at > ?`，命中 `idx_audit_actor(actor_id, created_at)`，再在内存按 target 过滤，避免加索引。
- **拒绝路径不写审计**：分类不符、进程非 active、有在途、超配额、站点不符都只记结构化日志（`reconcile rejected reason=...`），不改任何表。这样「拒绝」可以用数据库快照逐字段断言无副作用。

## 9. 测试计划

**A1 单测/集成（`internal/app`）**

1. error + 可重试 TURN_TIMEOUT + `turn.finished` + Node active → 状态变 idle，`lastError` 清空，审计 1 条。
2. 同上但 `status=idle` 事件 → 同样恢复。
3. 非可重试错误（如 RUNTIME_EXIT）→ 保持 error。
4. `ProcessState=stopped/sleeping` 或快照缺失 → 保持 error。
5. 在途投递 / 投递锁被占 → 保持 error，且不排队任何新动作。
6. 1 小时配额耗尽 → 保持 error，最后一条审计时间不变。
7. 并发 stop/archive → `updated=false`，状态不被复活。
8. Hub 重启模拟（清空内存 lastError，只留 failed 行的 last_error）→ 仍能分类并恢复。

**A2 单测/集成**

9. failed 行（TURN_TIMEOUT 标记）→ pending → 自动排水 → applied、cursor 前进、room_say 成功（把现有 characterization 的期望行为版变成回归）。
10. `row.seq <= lastAppliedSeq` → 直接 settle applied，Node 收到 0 条新 payload。
11. 同一行重投失败 → 再次 failed，不进入无限循环。
12. 非标记行（site changed / messages missing / agent stopped）→ 不被重投。
13. 站点不符 → 跳过，行仍 failed，cursor 不变。
14. 多行（seq 1,2,3）→ 严格按 seq 送达；一行 deferred 时后面的不发。
15. 重复行/ACK 丢失：Node 返回去重 ACK → 只应用一次。

**拒绝路径无副作用断言**：对每个拒绝用例，比较操作前后的 `agents.status/session_id/updated_at`、`deliveries` 全字段、`cursors.last_seq`、`notices` 行数、审计行数；全部相等，只允许日志变化。

**命令**：`go test ./internal/app ./internal/runtime ./internal/node ./internal/infra/sqlite -count=1`；关键用例再跑 `-race`。分布式投递窗口回归见 [delivery-semantics.md](delivery-semantics.md) §6。

## 10. 需 Boss 授权的具体点

1. **A1**：允许一次带条件的 `error → idle`（不修改全局状态机，仅审计窄口）。
2. **A2**：允许把指定标记的 `failed` 投递行原地改回 `pending` 并重发（触及投递/重放语义）。
3. **配额**：每 agent 每小时 3 次对账、3 行重投、每行 1 次；是否采用这些默认值。
4. **默认开关与分批**：A1 先开、观察后再开 A2；是否允许在生产先默认 false、由 Secretary 打开。
5. **A3**：是否保留 read-ack 作为应急兜底（本方案建议不保留）。
6. **C/A 交互**：是否允许 A 对 C 的「连续 3 次超时升级 error」也做有限对账（见 §12），或给升级错误加独立标记后 A 只处理旧存量。

## 11. 风险估算与分批

- **A1 风险：中**。改动点在状态机终态语义，但可做成局部窄口 + 原子守卫 + 审计 + 开关。
- **A2 风险：中高**。触及 failed 行的重放语义；靠原行原 seq、Node 去重、`lastAppliedSeq` 结算和硬上限收敛。
- **建议分批**：Phase 1 只做 A1 +「seq ≤ lastApplied 的结算」；观察一轮。Phase 2 再开 A2 的原地重投。Phase 3 视数据决定是否还需要 A3。
- **不建议**一次性把 A1/A2/A3 全开。

## 12. 与 C 的交互（必须显式处理）

C 之后，可重试 TURN_TIMEOUT 只有在**连续第 3 次**时才以 `error` 出现（`internal/runtime/supervisor.go:900-921`）。A 若按 `TURN_TIMEOUT` 字符串无差别对账，会削弱 C 的升级阈值。处理方式三选一，需 Boss 定：

1. A 的配额作为硬上限（推荐最小做法）：每 agent 每小时最多 3 次，升级后最多再试一轮。
2. C 的升级事件改用独立 code（如 `TURN_TIMEOUT_ESCALATED`）或在 `Error` 里带 `retryableTimeouts=3`，A 只对账未升级的存量（需要一次小的 C 后续改动）。
3. A 只对 C 上线前创建的失败行生效（依赖时间戳，脆弱，不推荐）。

## 13. 明确不做

- 不改 cursor 的推进规则，不把未投递的消息标记为已读。
- 不长期放宽 `room_say` 闸，不改变消息顺序语义。
- 不对非超时失败重投，不自动重启 runtime，不自动改派。
- 不宣称 exactly-once，不修改 Node 的投递窗口协议。
- 最小集不加表/列/索引，不做数据回填。

## 附录：证据索引（file:line）

| 主题 | 位置 |
|---|---|
| C 的源头分类 | `internal/runtime/supervisor.go:900-921`（阈值 `:85-92`，streak `:77-82`，turn.finished 清零 `:862-873`） |
| 状态机/终态 | `internal/domain/agents/agents.go:62-100` |
| 运行时事件 → 状态 | `internal/app/runtime_events.go:34-102` |
| 终态投递失败 | `internal/app/delivery_replay.go:326-425`（agent 终态检查 `:356-362`，发送失败分类 `:411-424`） |
| 成功结算与 cursor | `internal/app/delivery_replay.go:144-162`、`:178-222` |
| 自动排水 | `internal/app/delivery_auto_drain.go:11-35`、`:230-281` |
| room_say 闸 / room_read | `internal/app/tools.go:384-421`、`:485-499` |
| 站点切换与 backlog | `internal/app/sites.go:440-505` |
| 内存 lastError | `internal/app/last_error.go:8-46` |
| Node 快照投影 | `internal/app/node_broker.go:54-62`、`:856-865` |
| 投递行/游标存储 | `internal/infra/sqlite/notices_delivery.go:263-314`；`internal/infra/sqlite/agents_rooms.go:138-154`、`:598-625` |
| 表结构 | `internal/infra/sqlite/schema_v1.sql:126-174`、`:216-229`、`:326-335`；唯一 seq 索引 `schema_v8.sql:24` |
| 投递语义基线 | [delivery-semantics.md](delivery-semantics.md) |
| 死锁调查 | [delivery-deadlock-investigation.md](delivery-deadlock-investigation.md) |
