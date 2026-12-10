# 32 Flow：一条消息回合（boss → agent → 回复 → SSE）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 入口：`POST /api/v1/rooms/{id}/messages`（boss text）
- 结果：消息落库并分配 seq；投递窗口合并后发给 agent runtime；agent 通过 MCP 工具 `room_say` 回复；boss 经 SSE 收到

## 1. 触发

前端直聊 `rooms.sendText`（`web/src/stores/rooms.ts`）→ boss API；agent 回合结束后通过 MCP `room_say` 写回。

## 2. 时序图

```mermaid
sequenceDiagram
  participant B as boss UI
  participant H as hub.Server
  participant APP as app.App
  participant DB as sqlite.Store
  participant D as deliveryDispatcher
  participant RT as runtime.Manager
  participant AG as agent 进程（driver/DSH）
  participant MCP as hub /mcp
  B->>H: POST /rooms/{id}/messages {kind:text,text}
  H->>APP: BossSendMessage → bossText
  APP->>DB: WithTx(LatestSeq, InsertMessage, CursorSet(boss), InsertAudit)
  APP-->>B: publish message.created（SSE）
  APP->>D: deliverToRoomAgents → enqueue(msgs, roomId)
  D->>D: schedule 1s 窗口（合并同 agent 批次）
  D->>APP: flush → deliverBatch
  APP->>DB: PendingNotices/PendingTodo → RenderEnvelope
  APP->>DB: InsertDelivery(queued)
  APP->>RT: Send(agentID, envelope, followup)
  RT->>AG: deliver（DSH）或 driver 写 stdin
  AG->>MCP: tools/call room_read / room_say / ...
  MCP->>APP: CallTool(agentID, room_say, args)
  APP->>DB: WithTx(seq 分配, InsertMessage(s), todo 更新, InsertAudit)
  APP-->>B: publish message.created（SSE）
  APP->>DB: UpdateDelivery(applied) / CursorSet(agent, room seq)
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 入口 | `hub.handlePostMessage` → `app.BossSendMessage` → `bossText` | 房间存在+未关闭+boss 是成员；`clientRequestId` 幂等（`messagesByClientIDs`） |
| 落消息 | `bossText` → `store.WithTx`（`LatestSeq`/`InsertMessage`/`CursorSet`/`InsertAudit`） | seq = 房间/线程 latest+1；boss 游标推进 |
| 事件 | `bossText` → `publish("message.created")` → `deliverToRoomAgents` | 先广播，再投递 |
| 投递入队 | `app.deliverToRoomAgents` → `deliveryDispatcher.enqueue` | 房间内所有 agent 成员（排除发送者）；按 agent 合并批次 |
| 窗口 | `deliveryDispatcher.scheduleLocked`（`time.AfterFunc(window)`，默认 1s，可被新消息 reset） | 同一 agent 1s 内多条消息合并一次投递 |
| flush | `deliveryDispatcher.flush` → `app.deliverBatch` | 若 1s 内有新消息则重新排期 |
| 渲染 | `deliverBatch` → `store.PendingNotices/PendingTodo` → `delivery.RenderEnvelope` | 信封含 room/最新 seq/未读消息摘要/pending todo/notice；不含正文（正文即消息摘要） |
| 记录 | `deliverBatch` → `InsertDelivery(queued)` → `setInflight(agent, rooms...)` | 记录投递行；标记"该 agent 正在被投递"，用于 room_say 的 NOT_CAUGHT_UP 豁免 |
| 发送 | `deliverBatch` → `runtime.Manager.Send(agentID, text, followup)` | manager 按 supervisor 状态发送；失败→`UpdateDelivery(failed)` + `delivery.failed` 事件 |
| 成功 | `deliverBatch` → `UpdateDelivery(applied)` → `clearInflight` → `CursorSet(agent, room, maxSeq)` → notices 标记 delivered | **cursor 只在 runtime 接受投递后推进**，room_say 闸门依赖它 |
| agent 回合 | runtime 进程内 driver/DSH → agent 调 MCP 工具 | agent 先 `room_read`（可选），再 `room_say`；可能产生卡片/验收/待办 |
| room_say | `hub.handleMCP` → `app.CallTool` → `toolRoomSay` | 参数校验 `rooms.ValidateSayBatch`；成员校验；**NOT_CAUGHT_UP 闸门**（latest>cursor 且非 inflight → 409）；clientRequestId 幂等；事务内分配 seq/写消息/建 todo；publish `message.created`/`todo.created` |
| SSE 推送 | `hub.handleEvents` ← `events.Bus` | boss 浏览器收到 `message.created`（含完整 Message） |

## 4. 数据变更

- DB：`messages`（seq 递增）、`cursors`（boss/agent 水位）、`deliveries`（queued→applied/failed）、`notices`（delivered）、`todos`（agent 发卡时）、`audit_log`；
- 事件：`message.created`、`delivery.failed`、`todo.created` 等；
- 文件：无（正文在 DB）。

## 5. 错误与边界

| 情况 | 行为 |
|---|---|
| 房间不存在/已关闭/非成员 | 404 / `ROOM_CLOSED` / `FORBIDDEN` |
| 重复 `clientRequestId` | 返回已存消息（幂等），不重复落库 |
| 窗口内多条消息 | 合并为一个 envelope；`delivery.RenderEnvelope` 负责摘要 |
| agent 未启动/运行失败 | `runtime.Send` 返回错误 → delivery failed + `delivery.failed` 事件（boss UI 可提示） |
| 投递后 agent 没回复 | 回合结束检查（D2 §8.1）：无 outbound 且无 `no_reply` → 提醒一次，之后标"未回复"（属 runtime/UI 行为，代码在 `internal/app/runtime_events.go` 与前端状态） |
| agent 在投递到达前发言 | `NOT_CAUGHT_UP`（409）；inflight 期间豁免（同一投递窗口内） |
| SSE 断线 | 前端 `events.ts` 用 Last-Event-ID 重连+补拉 |

## 6. 并发/事务/锁

- 同房间 seq：由 `store.WithTx` + `LatestSeq` 保证（SQLite 单写者）；
- `deliveryDispatcher` 单 goroutine 通过 mutex 管理 batches；`flush` 与 enqueue 并发安全；
- 同一 agent 同一时刻只应有一个 active turn（supervisor 保证）；followup 排队在 runtime manager；
- inflight 标记是 `map[string]map[string]bool`，由 app.mu 保护。

## 7. 测试

- 单测：`internal/app/tools_test.go`（room_say 批量/闸门/幂等）、`internal/domain/delivery`、`internal/app/app`（投递窗口）；
- E2E：`E1/E2`（UI 发消息→fake runtime 回复→SSE 渲染）。

## 8. 设计偏差 / review 疑点

- 投递始终用 `followup`（未实现 idle→steer 的区分；D2 允许 runtime 内部判定）——`RequestedMode` 固定 followup，实际 mode 由 runtime 返回；
- 通知合并（notices）与投递窗口共用 batch，无独立 flush 定时（设计有"会议中攒着"更复杂策略，实现简化）；
- 疑点：窗口 reset 是否可能无限推迟（持续发消息）、`deliverBatch` 中 cursor 推进失败只 warn（会导致后续 room_say 一直 NOT_CAUGHT_UP）、inflight 清理是否覆盖所有失败路径。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- 投递：窗口/批次从 `config.toml [delivery]` 生效（默认 1000ms/20 条）；批次按 batchLimit 拆分；投递用稳定 requestId + 退避重试（`Manager.SendWithRequestID`），记录 attempts；queued 记录在 hub 重启后恢复（at-least-once）；最终失败发 `delivery.failed`；
- 回合：app 记录 `agent.turn` span + `logs/turns/<agentId>/<date>.jsonl` start/end（outcome completed/no_reply/deliveredNoReply/failed，toolCalls 摘要，不含正文）；D2 §8.1 未回复：无可见消息且无 no_reply → 系统提醒一次（非房间、冷却 10min）→ 仍无则 `lastTurn=deliveredNoReply` + SSE agent.status；
- 工具调用带 trace（http.request→tool.call span）；MCP 入口按 token/session 校验、30s 超时/10 QPS；
- 团队房间消息仅 leader↔niuma，boss 不可读（rooms/messages 403）。
