# 22 · delivery 领域（投递窗口 / 信封 / 通知合并）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/delivery`（信封渲染/批内消息 id）、`internal/app/delivery.go`（内存 coalescing 队列 + flush）、`internal/app/rooms.go:deliverToRoomAgents`（入队入口）、`internal/app/app.go`（`DeliveryWindow` 装配、inflight 标记）、`internal/infra/sqlite/todos_delivery.go`（deliveries/notices SQL）、`internal/hub/sse.go`（`delivery.failed` 出口）、`internal/runtime/port.go:Port.Send`（边界）。
- 相关表：deliveries、notices、cursors（推进）；subscriptions 未使用（见第 9 节）。

## 1. 职责与边界

做什么：
- 将房间新消息按 agent 合并成一个“投递批次”（窗口 ~1000ms，窗口从最后一条消息重新计时）。
- 每个批次渲染成统一信封文本（房间、latest_seq、消息行、待办、pending notices、回复契约提醒），通过 `runtime.Port.Send(agentID, text, followup)` 推给 agent。
- 记录投递行（deliveries）与失败 SSE（`delivery.failed`）；成功后将 agent 的房游标推进到批内最大 seq，并把合并进信封的 notices 标 `delivered`。
- 通知（agent inbox）合并：`notices` 中 `pending` 的记录在任意一次 flush 时合入信封，成功后批量标记 delivered。

不做什么：
- 不写房间消息、不决定通知对象（由 rooms 的 `deliverToRoomAgents` 决定“房间内除作者外的 agent 成员”）。
- 不做真实运行时通信（只依赖 `runtime.Port`；进程模型/协议 driver 见 D2 v0.3，不在本域范围）。
- 不做订阅状态机（D4 的 `subscriptions` 表、catchingUp/pushing、active room、steer/followup 按状态选择，均未实现）。
- 不做持久化队列/重试（队列在内存；失败只记 status + SSE，等下一次消息触发新批次）。
- 不做 SSE 推送本身（由 platform/events + hub 完成）。

与其他 domain 的交互：
- rooms：消息落库/关房后由 `internal/app/rooms.go:deliverToRoomAgents` 调用 `dispatcher.enqueue`。
- todos：信封携带 `pending_todo`（`store.PendingTodo`），提醒 agent 有未决待办。
- agents：`runtime.Port.Send` 边界；agent 状态事件来自 `internal/app/runtime_events.go`，**未**用于选择 steer/followup。
- knowledge/whiteboard：无直接交互。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据表 | 对外接口 |
|---|---|---|---|
| 入队/合并/窗口重置 | `internal/app/delivery.go:enqueue`/`scheduleLocked` | —（内存 map） | — |
| 通知入队（idle flush 触发） | `internal/app/delivery.go:enqueueNotices`；由 `internal/app/rooms.go:decide` 调用 | notices(读) | — |
| 到期 flush | `internal/app/delivery.go:flush`/`deliverBatch` | deliveries、notices、cursors | 调 `runtime.Port.Send` |
| 信封渲染 | `internal/domain/delivery/delivery.go:RenderEnvelope`/`RenderNoticesOnly`/`AuthorLabel`/`CoalesceMessageIDs` | — | agent 输入文本（非 HTTP） |
| 投递记录 | `internal/infra/sqlite/todos_delivery.go:InsertDelivery`/`UpdateDelivery` | deliveries | — |
| 失败事件 | `internal/app/delivery.go:deliverBatch` 内 `publish("delivery.failed")` | — | SSE `delivery.failed{agentId,roomId,messages,error}` |
| 游标推进 | `internal/app/delivery.go:deliverBatch` 内 `CursorSet` | cursors | 影响 rooms 的 `NOT_CAUGHT_UP` 闸门 |
| 通知标记已读 | `internal/app/delivery.go:deliverBatch` 内 `MarkNoticesDelivered` | notices | — |
| 启动/停止 | `internal/app/app.go:Start`/`Shutdown` → `deliveryDispatcher.start/stop` | — | 生命周期 |

## 3. 代码结构

- `internal/domain/delivery/delivery.go`：纯渲染。`RenderEnvelope(messages, notices, pendingTodo)` 输出固定结构：`[agent-groups delivery]`、`pending_todo: <kind> (cardMessageId=…, since=…)`、按房间分组 `room: … latest_seq=… unread=N` + `#seq [kind] author: text data=…`、`pending_notices: N 条` + 每条 notice、结尾回复契约（room_say/no_reply）。
- `internal/app/delivery.go`：
  - `deliveryDispatcher{app, mu, batches map[agentID]*deliveryBatch, ctx, stopped}`；
  - `deliveryBatch{agentID, roomID, messages []shared.Message, hasNotices, timer *time.Timer}`；
  - `enqueue`：追加消息、`b.roomID=roomID`、`scheduleLocked`（首次 `time.AfterFunc`，后续 `Reset`）；
  - `flush`：从 map 摘除批次（不持锁执行网络 I/O）、取 `ctx`、调用 `app.deliverBatch`；
  - `deliverBatch`：取 pending notices/pending todo → `RenderEnvelope` → 插 deliveries(queued) → `setInflight` → `runtime.Send` → `clearInflight` → 失败标 failed + SSE；成功标 applied + 按房间推进游标 + notices delivered。
- `internal/app/app.go`：`window` 由 `Deps.DeliveryWindow` 提供，`<=0` 时回落 `delivery.WindowMs(1000)`；`inflight map[agentID]map[roomID]bool` 及 `setInflight/clearInflight/isInflight`（供 rooms 闸门使用）。
- `internal/infra/sqlite/todos_delivery.go`：deliveries/notices 的插入、查询、状态更新与 `MarkNoticesDelivered`（`UPDATE notices SET status,delivered_at WHERE id IN`）。
- `internal/platform/events`：SSE 总线（与投递域的关联只有 `delivery.failed` 事件）。

## 4. 数据模型

- `deliveries`：id、agent_id、room_id、thread_root_id(未用)、message_ids(JSON 数组字符串)、requested_mode(`followup`)、applied_mode、degraded(0/1)、status(queued|applied|failed)、attempts、last_error、created_at。实现中 `attempts` 仅由 `UpdateDelivery` 自增一次。
- `notices`：id、agent_id、kind、payload(JSON)、priority、status(pending|delivered)、created_at、delivered_at。实现仅产生 `approval.resolved` / `acceptance.resolved` 两类。
- `cursors`：`(member_id, scope)` 主键；delivery 成功写 `scope=room:<id>`、`member_id=agentId`。
- `subscriptions`：schema 存在，无代码写入/读取（偏差）。
- Go 结构：`shared.Delivery`、`shared.Notice`、`shared.Envelope`（后者定义但未被 HTTP/工具直接序列化，信封当前是纯文本）。

## 5. 对外接口

- 无独立 HTTP API；对外行为是：
  1) 向 agent 投递一条系统上下文文本（经 `runtime.Port.Send`，模式固定 `followup`）；
  2) SSE `delivery.failed`：`{agentId,roomId,messages,error}`（`internal/app/delivery.go:deliverBatch`）；
  3) DB 状态：`deliveries.status`、`notices.status` 可经 `/api/v1/agents/{id}`/DB/运行记录间接排查（无专门查询 API）。
- 模式：`runtime.ModeFollowup` 固定；`runtime.Port.Send` 返回 applied mode，写入 `deliveries.applied_mode`，但未对 degrade 做业务处理。
- 错误码：投递失败不是工具错误，只走 SSE + deliveries.last_error；agent 侧感知为“没有新投递”。

## 6. 状态机与不变量

批次（内存）：`accumulating`（timer 运行）→ `flushing`（从 map 摘除）→ 丢弃；窗口从**最后一条**入队消息重新计时，因此连续消息合并为一批。
投递行：`queued` → `applied`（Send 成功）或 `failed`（Send 失败）。
notice：`pending` → `delivered`（合并进成功投递，或 `notice_read` 标记）。
不变量：
- 游标只在 Send 成功后推进（批内各房间最大 seq）；Send 失败不推进 → rooms 的 `NOT_CAUGHT_UP` 闸门保持，agent 不会“跳读”；
- 一个 agent 同时只存在一个内存批次（跨房间消息合并进同一信封，`roomID` 记最后入队房间）；
- notices 只在投递成功时标记 delivered（失败保持 pending，下一次 flush 重试合并）；
- 队列是单进程内存态，hub 重启后未 flush 的批次丢失（DB 中消息/游标保留，见第 9 节）。

## 7. 相关流程

- `flows/33-flow-approval-notice.md`：决策消息投递 + notice 合并；审批卡/知会不触发投递（只有 boss 消息/decision 触发）。
- `flows/34-flow-acceptance.md`：验收裁决 decision 的投递与 `approval/acceptance.resolved` notice。
- 聊天主流程：boss 消息落库 → enqueue → 窗口 flush → agent 回合（`whoami`/`room_read`/`room_say`）→ 回复落库。

## 8. 测试

- `internal/domain/delivery/delivery_test.go`：`TestRenderEnvelope`（房间/seq/消息行/data/契约提醒）、`TestRenderEnvelopeNoticesAndTodo`、`TestAuthorLabel`。
- `internal/app/tools_test.go`：`TestDeliveryCoalescesWindow`（3 条消息一个 Send、信封含三条与 1s 窗口内不重复）、`TestRoomSayGateRequiresCaughtUp`（Send 前 409→Send 后可发）、`TestNoticeInboxAndDeliveredMerge`（decision 后信封含 pending_notices、notice 标 delivered、notice_read）、`TestApprovalCardAndBossDecision`（hub 层，决策投递）。
- `internal/hub/server_test.go`：`TestBossMessagePersistsAndDelivers`（信封内容/模式/游标生效）。
- 未覆盖：Send 失败路径（`delivery.failed`）、多房间合并、hub 重启丢批次、notices 合并失败重试。

## 9. 设计 vs 实现偏差

1. **单批上限 20 未实现**：D3 §5 `delivery.batchLimit=20`；`flush` 不拆分批次，信封大小无上限（大房间/长消息可能一次塞入大量文本）。
2. **窗口配置未接线**：D3 §5 `delivery.windowMs=1000` 应来自配置；实现只有 `app.Deps.DeliveryWindow`（main 传 0 → 常量回落），config.toml 无 delivery 段。
3. **始终 followup，无 steer**：D1/D2 期望按 agent 状态（running→steer、idle→followup）选择投递模式；实现固定 `followup`，`applied_mode`/`degraded` 只记录不决策。
4. **subscriptions / catchingUp / active room 状态机未实现**：无“一个 agent 只有一个活跃投递时间线”、无 previous room/epoch、无 `markCaughtUp`；所有 agent 成员都直接入队。
5. **队列仅内存、无重试**：D4 `deliveries` 表被写入但不作为可恢复队列；hub 重启会丢 pending 批次；Send 失败后不自动重试，需等下一次消息触发。文档 D2 §5 的“hub 重启后未完成投递标失败”未实现（重启后无标记动作）。
6. **notice 种类受限**：D4 枚举 `room.invited|room.mentioned|task.assigned|approval.request|approval.resolved…`；实现只发 `approval.resolved`/`acceptance.resolved`（M2 范围）。
7. **无 events 回传 assistant text / 回合状态与投递状态联动**：`runtime.Events()` 只更新 agent 状态（`internal/app/runtime_events.go`），投递成功不等待回合结束（D3 语义是 Send 被接受即可，符合设计）。
8. **`degraded`/`applied_mode` 语义未闭环**：Send 返回 applied 直接落库，没有“请求 followup 却被降级”的告警路径。

## 10. review 关注点 / 风险

- **可靠性**：内存队列 + 无重试 = 本地单用户可接受，但 hub 崩溃/重启会丢待投递窗口；agent 若在投递期间异常，游标不前进，后续 `room_say` 持续 `NOT_CAUGHT_UP` 直到新消息再次入队（可恢复但用户体验差）。建议：投递行作为 outbox、启动恢复 or flush 时先入队 pending messages。
- **信封无上限**：无 batchLimit/文本截断，长消息可能造成巨大 `runtime.Send` 输入；建议按 20 条拆批并复用 tmp 输出策略（agent 侧）。
- **steer/followup 缺失**：运行中 agent 收到 followup 是否排到下一回合依赖 runtime 实现；D2 契约要求 followup 排队，平台侧不区分。
- **inflight 标记的边界**：`setInflight` 在 Send 前、`clearInflight` 在 Send 后；若 Send 卡住时间长，rooms 闸门在此期间对该 agent 放宽（安全影响低，仅一致性）。
- **notices 合并语义**：`PendingNotices` 每次取最多 50 条；超过 50 的 pending notice 会在后续批次继续推送（符合“合并推送”），但 notice 只按创建顺序、priority 排序，无 per-agent 上限策略。
- **多房间合并**：信封按 room 分组但 `deliveries.room_id` 只记最后一个房间；统计/审计（`idx_deliveries_agent`）会失真。
- **no_reply 与投递的关系**：`no_reply` 只写 audit_log，不参与投递/提醒流程；D2 §8.1 的“无可见消息提醒”流程未实现（M1–M5 范围外，Stage 5 候选）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文「内存 coalescing 队列 + flush」的简化描述；现实现已持久化/可重试。

- **窗口与批次可配置（D3 §2.6）**：`config.toml` 新增 `[delivery] window_ms=1000 / batch_limit=20 / retry_max=3 / retry_backoff_ms=200`（`internal/platform/config/config.go`），main 映射到 `app.Deps.{DeliveryWindow,DeliveryBatchLimit,DeliveryRetryMax,DeliveryRetryBackoff}`（`cmd/agent-groups/main.go:runHub`）；`App.New` 缺省 batchLimit=20。
- **batchLimit=20 拆批**：`internal/app/delivery.go:deliverBatch` 将超限批次按 20 条消息拆成多个信封依次投递；首块携带 pending notices/system，其余只含消息；每块独立 deliveries 行。
- **重试与幂等**：`internal/app/delivery.go:deliverChunk`→`sendWithRetry`：优先 `Manager.SendWithRequestID(ctx,agent,text,mode,deliveryID)`（同一 requestId 重试不产生重复回合），失败按 retry_max/退避重试；每次失败 `UpdateDelivery(queued,last_error)` 累加 attempts，成功/最终失败 `FinalizeDelivery`（不重复累加）；最终失败发 `delivery.failed` SSE。
- **重启恢复（H5）**：`internal/app/app.go:Start` → `internal/app/delivery.go:recoverQueuedDeliveries`：`ports.ListDeliveriesByStatus("queued")` + `MessagesByIDs` 按原顺序重建批次，旧行标 failed("recovered after hub restart: requeued") 后立即重投（at-least-once）；deliveries 表因此是真实 outbox，不是纯审计。
- **系统投递**：`no_reply` 提醒走 `deliverBatch`→`deliverSystem`（`roomId="system"`，非房间消息，boss 不可见），同样带重试/requestId；stopped/error/archived agent 在窗口/系统两条路径都快速失败并发 `delivery.failed`，不再静默排队。
- **状态门与游标**：agent 状态门保留；只有 runtime 接受批次后才推进 `cursors` 到批内最大 seq（`room_say` 的 NOT_CAUGHT_UP 依赖）；notices 成功后才标 delivered。
- **可观测（B5）**：`deliverChunk` 记录 `delivery.flush` span（agent/room/batchSize/outcome/duration），成功后写 turn 记录 start 行并启动 `agent.turn` span（回合结束结束），失败不再写 start；`logs/turns/<agentId>/<date>.jsonl` 见 36 流程。
- **测试证据**：`internal/app/delivery_test.go`（batchLimit 拆批/重试 attempts/failed 行/重启恢复）、`internal/app/team_test.go`（stopped 不投递/team 双向）、`internal/app/obs_records_test.go`（delivery.flush/agent.turn span）；E2E `01-setup-and-chat.spec.mjs` 等。
