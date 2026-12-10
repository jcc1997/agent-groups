# 33 · 流程：审批 / 知会（直聊卡片 → 裁决 → 通知 inbox）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：M2 直聊卡片闭环。leader 通过 MCP `room_say` 发 `notice` / `approval_request` 卡 → 平台落消息 + 待办 → SSE 推 boss → boss 通过 `POST /api/v1/rooms/{id}/messages` 的 `decision` 消息裁决 → 关待办 + 写通知 + 投递给 agent → agent 新回合 / 用 `notice_list`/`notice_read` 查看。代码入口：`internal/hub/mcp.go:handleMCP`（agent 侧）、`internal/hub/handlers.go:handlePostMessage`（boss 裁决）；不含验收卡（见 `34-flow-acceptance.md`）与会议（见 `23-domain-todos.md`）。
- 阅读约定：R=读、W=写、E=事件/投递；所有 `文件:函数` 为仓库相对路径。

## 1. 触发 / 入口

| 触发 | 入口 | 鉴权 | 说明 |
|---|---|---|---|
| leader 发知会/审批卡 | `POST /mcp` `tools/call{name:"room_say"}` | agent token（`requireAgent`，绑定 agentId） | 一次可多条消息；card kind=notice/approval_request；仅 leader + direct 房 |
| leader 查自己通知 | `POST /mcp` `notice_list` / `notice_read` | agent token | 只能读自己的（SQL 按 agent_id 过滤） |
| boss 看卡片 | `GET /api/v1/rooms/{id}/messages`、`GET /api/v1/todos?status=pending`、SSE `GET /api/v1/events` | boss token | 卡片消息 + pending 待办（投影自卡片） |
| boss 裁决 | `POST /api/v1/rooms/{id}/messages` `{kind:"decision",data:{refMessageId,decision,note?}}` | boss token | 卡片必须 approval_request/acceptance，未裁决，boss 是房间成员 |
| 平台投递 | agent 的投递窗口 flush（`internal/app/delivery.go:flush`） | 内部 | 决策消息 + 合并 pending notices 经 `runtime.Port.Send` 推给 agent |

## 2. 时序图

```mermaid
sequenceDiagram
  autonumber
  participant RT as leader runtime
  participant MCP as hub MCP endpoint<br/>handleMCP
  participant APP as app.CallTool
  participant SAY as toolRoomSay
  participant DB as SQLite store
  participant BUS as events.Bus
  participant HSSE as hub SSE handleEvents
  participant UI as boss 前端
  participant HTTP as hub handlePostMessage
  participant DEC as app.decide
  participant DL as deliveryDispatcher
  participant RT2 as runtime.Port

  RT->>MCP: tools/call room_say {messages:[{kind:"approval_request",text,data:{action,summary}}]}
  MCP->>APP: CallTool(agentId,"room_say",args)
  APP->>SAY: handler
  SAY->>DB: loadAgent / GetRoom / GetRoomMemberByAgent（R）
  SAY->>SAY: rooms.ValidateSayBatch（角色/房间/批量/卡片 data）
  SAY->>DB: LatestSeq + CursorGet 闸门（R）；幂等回查（R）
  SAY->>DB: WithTx: InsertMessage(W)→PendingTodo(R)→InsertTodo(W)→CursorSet(W)→InsertAudit(W)
  SAY->>BUS: publish message.created / todo.created（E）
  BUS-->>HSSE: 事件流（id 递增）
  HSSE-->>UI: event: message {type,ts,data}
  UI->>HTTP: GET /rooms/{id}/messages、GET /todos（R）
  UI->>HTTP: POST /rooms/{id}/messages kind=decision
  HTTP->>DEC: BossSendMessage → decide
  DEC->>DB: WithTx: GetMessage(卡,R)→DecisionForRef(R)→TodoByRef(R)→InsertMessage(decision,W)→CursorSet(W)→CloseTodoByRef(W)→InsertAudit(W)
  DEC->>BUS: publish message.created(decision) / todo.updated(done)（E）
  DEC->>DB: InsertNotice(approval.resolved)（W，事务外）
  DEC->>DL: enqueueNotices(leader) + deliverToRoomAgents(decision)（E/入队）
  DL->>DB: 窗口到期: PendingNotices(R)+PendingTodo(R) → InsertDelivery(queued,W)
  DL->>RT2: Send(agentId, envelope, followup)
  DL->>DB: UpdateDelivery(applied,W)+CursorSet(W)+MarkNoticesDelivered(W)
  RT->>MCP: 下一回合 tools/call notice_list / room_read
```

## 3. 调用链（按层，含读/写/事件）

### A. agent 发卡（approval_request / notice）

1. `internal/hub/server.go:Handler` → `requireAgent`（`internal/hub/server.go:requireKind`）：`store.LookupToken(token.Hash)` R（access_tokens），身份注入 ctx（`identity{Kind:"agent",AgentID}`）。
2. `internal/hub/mcp.go:handleMCP`：JSON-RPC `tools/call` → `s.app.CallTool(ctx, agentId, name, arguments)`。
3. `internal/app/tools.go:CallTool` → `toolRoomSay` → 返回值套 `limitToolResult`（超 1KB/100 行→tmp 目录，见 `36-flow-storage-autogit.md`）。
4. `internal/app/tools.go:toolRoomSay`：
   - `loadAgent` R（agents）；`decodeArgs`；`resolveRoom`（`roomId` 缺省→直接房）R（rooms）；`requireMember` R（room_members）。
   - `internal/domain/rooms/rooms.go:ValidateSayBatch`：房间关闭→`ROOM_CLOSED`；批量 1–10；kind 白名单；notice/approval_request 仅 leader+direct；approval data 必填 `action`；单条文本 ≤16384 字节。
   - 闸门：`LatestSeq` R（messages）+ `CursorGet` R（cursors）；`latest > cursor && !isInflight` → `NOT_CAUGHT_UP`。
   - 幂等：`clientRequestId` → `scopedClientID(agentId, req, i)` → `messagesByClientIDs` R（messages）；全命中→原样返回（`stripClientScope`）。
   - `store.WithTx`（W，单事务）：逐条 `LatestSeq`（线程/房间）→ `InsertMessage`（W）→ 若 `rooms.CardTodoKind` 命中：
     `PendingTodo(agentId)` R → 已存在返回 `TODO_EXISTS`（**整批回滚**）→ `todos.TitleForCard`/`BuildContext` → `todos.ValidateNew` → `InsertTodo`（W）；
     末尾推进作者游标 `CursorSet(agentId, room:<id>, 最后房间层 seq)` W；`InsertAudit("room.say")` W。
   - 提交后（事务外）：`a.publish("message.created", …)` E、`a.publish("todo.created", …)` E；`deliverToRoomAgents`（房间内除作者外 agent 成员入队 E/投递）；`stripClientScope` 后返回 `{messages}`。
   - 注意：direct 房内只有 boss（非 agent）与 leader，因此卡片本身**不会**触发向该 leader 的投递；boss 通过 SSE/REST 获知。

### B. boss 观察

- SSE：`internal/hub/sse.go:handleEvents` → `app.Bus().Subscribe(after)`（`internal/platform/events/bus.go:Subscribe`，after 来自 `Last-Event-ID`/`?after=`；先回放 ring 内事件再订阅，避免丢/重）；`writeSSE` 输出 `id/event: message/data:{type,ts,data}`；每 15s `: ping`。
- REST：`internal/hub/handlers.go:handleListMessages` → `internal/app/rooms.go:ListMessagesPage` R（messages），`handleListTodos` → `internal/app/rooms.go:ListTodos` R（todos）。

### C. boss 裁决（approval_request）

1. `internal/hub/handlers.go:handlePostMessage` → `decodeJSON(shared.BossMessageInput)` → `internal/app/rooms.go:BossSendMessage`。
2. `internal/domain/rooms/rooms.go:ValidateBossMessage`：只允许 `text`/`decision`；decision 走 `ParseDecision`（`refMessageId` 必填、`decision ∈ approved|rejected`）。
3. `internal/app/rooms.go:decide`：
   - 前置：`GetRoom` R（房间存在/未关闭）、`IsBossMember` R（room_members）；`clientRequestId` 幂等回查 R（messages）。
   - `store.WithTx`（W）：`GetMessage(refMessageId)` R → 卡片归属房间（`BAD_ARG`）→ `Decisionable`（仅 approval/acceptance）→ `DecisionForRef`（已裁决→`CONFLICT`）→ `TodoByRef`（无待办/已解决→`CONFLICT`）→ `LatestSeq` → `InsertMessage(kind=decision, reference=cardID, author=boss)` W → `CursorSet(boss, room:<id>)` W → `CloseTodoByRef` W（status=done/resolved_at）→ `InsertAudit("decision")` W。（approval 分支不涉及 acceptance/requirement/room 状态。）
   - 提交后（事务外）：`publish message.created{decision}` E、`publish todo.updated{todo(done)}` E；`InsertNotice{agentId=卡片作者, kind:"approval.resolved", payload:{roomId,cardMessageId,decision,note}}` W（失败仅 Warn）；`dispatcher.enqueueNotices(作者)` E；`deliverToRoomAgents` 把 decision 消息入队 E。
   - `roomClosed=false`（approval 不关房）；`gitTrigger` 不触发（无文件变更）。

### D. 投递与 notice 合并

1. `internal/app/delivery.go:enqueue`/`enqueueNotices` 同 agent 批次合并；`scheduleLocked` 用 `time.AfterFunc`/`Reset` 实现 1s 窗口。
2. `flush` → `internal/app/delivery.go:deliverBatch`：`PendingNotices` R + `PendingTodo` R（此时已 done→nil）→ `internal/domain/delivery/delivery.go:RenderEnvelope` 渲染（含 `pending_notices: N 条` 与 tip）→ `InsertDelivery(queued)` W → `setInflight` → `runtime.Port.Send(agentId, text, followup)` E → `clearInflight`。
3. 成功：`UpdateDelivery(applied)` W；按房间 `CursorSet` W（批内最大 seq）；`MarkNoticesDelivered` W（status=delivered、delivered_at）。
4. 失败：`UpdateDelivery(failed)` W + `publish delivery.failed` E；游标不前进、notices 保持 pending（下一次消息批次再合并重试）。

### E. notice 读取

- `internal/app/tools.go:toolNoticeList` → `store.ListNotices(agentId,status,limit)` R（只返回本人的）。
- `internal/app/tools.go:toolNoticeRead` → `ListNotices(agentId,"",200)` R 后线性查找 → `MarkNoticesDelivered` W → 返回 notice（status=delivered）；不存在→`NOT_FOUND`。
- 若通知已在投递中标记 delivered，`notice_read` 仍可读到（不会重复标记错误）。

## 4. 数据变更

| 阶段 | 表 | 文件 | 事件 | 投递 |
|---|---|---|---|---|
| 发卡 | messages(+1..N)、todos(+1 仅 approval_request)、cursors(作者)、audit_log | — | message.created、todo.created | 无（direct 房除作者外无 agent 成员） |
| 裁决 | messages(decision)、todos(done)、cursors(boss)、audit_log；notices(+1) | — | message.created、todo.updated | decision 消息 + notice → agent 批次 |
| 投递 | deliveries(queued→applied/failed)、cursors(agent)、notices(delivered) | — | delivery.failed（仅失败） | `runtime.Port.Send` 信封文本 |

## 5. 错误与边界分支

- `UNAUTHORIZED`：无/无效 token；agent token 未绑定 agent（401）。
- `FORBIDDEN`：agent token 调 boss API；非房间成员；非 leader 发 notice/approval_request；agent 用 room_say 发 decision/acceptance；boss 非房间成员裁决。
- `BAD_ARG`：批量 0/超 10；空文本/超长；approval 缺 `action`；decision data 非法；decision 指向非卡片消息/跨房间卡片；request body 非法。
- `ROOM_CLOSED`：房间已关闭（发卡/裁决）。
- `NOT_CAUGHT_UP`：agent 游标落后房间时间线（且非 inflight 投递期）。
- `TODO_EXISTS`：leader 已有 pending 待办（发卡批次整体回滚，不留半批）。
- `CONFLICT`：卡片已裁决/待办已解决/待办缺失/幂等部分命中。
- `NOT_FOUND`：房间/卡片消息/notice 不存在。
- 非阻塞失败：Notice 写入失败仅 Warn（裁决本身成功，agent 可能收不到 notice，但 decision 消息仍投递）；投递失败 → `delivery.failed`（agent 游标不前，可能持续 `NOT_CAUGHT_UP` 直到下次消息触发）。

## 6. 并发 / 事务 / 锁

- SQLite 连接 `_txlock=immediate`（`internal/infra/sqlite/db.go:Open`），`store.WithTx` 单写者事务：卡片批量/待办/游标原子；裁决消息/关待办/游标原子；`UNIQUE(client_msg_id)` 兜底幂等、`idx_messages_decision_ref` 唯一部分索引兜底“一卡一裁决”。
- 幂等键按 actor 加命名空间（`internal/app/tools.go:scopedClientID`），agent A/B 复用同一 clientRequestId 不串（回归测试 `TestClientRequestIDScopedPerActor`）。
- notice 写入不在裁决事务内（唯一裸操作）：裁决成功但 notice 失败时，UI 待办已关闭，通知缺一条（可接受，见 review 疑点）。
- delivery：`deliveryDispatcher.mu` 保护批次 map；网络 `Send` 在锁外执行；同一 agent 一个批次。
- SSE：`events.Bus` 全局锁保护 ring/subscribers；慢消费者丢弃事件（前端需补拉）。

## 7. 对应测试

- `internal/domain/rooms/rooms_test.go`：`TestValidateSayBatchKindsAndLimits`、`TestValidateApprovalData`、`TestParseDecision`、`TestCardTodoKindAndDecisionable`。
- `internal/app/tools_test.go`：`TestRoomSayBatchSeqContiguousAndIdempotent`、`TestRoomSayBatchRollsBackOnTodoExists`、`TestRoomSayGateRequiresCaughtUp`、`TestNoticeCardCreatesNoTodo`（notice 不产生待办）、`TestDecisionValidationAndDuplicate`、`TestNoticeInboxAndDeliveredMerge`（决策→notice→信封合并→notice_read）、`TestClientRequestIDScopedPerActor`。
- `internal/hub/server_test.go`：`TestMCPWhoAmIAndRoomSayAndNoReply`、`TestApprovalCardAndBossDecision`（HTTP 全链路：卡片→todos→decision→duplicate 409→mock runtime 投递→notice）、`TestSSEStreamsEventWithLastEventID`、`TestBossMessagePersistsAndDelivers`。
- `internal/domain/delivery/delivery_test.go`：`TestRenderEnvelope`/`TestRenderEnvelopeNoticesAndTodo`。

## 8. 设计偏差 + review 疑点

**已验证的实现偏差**
1. **SSE 没有 notice 专属事件**：D3 §3.3 事件清单含 `system.notice`，实现只在 message.created/todo.* 里体现；notice 进入 agent inbox 仅通过投递信封（agent 侧）+ `notice_list`，boss 侧无“通知”事件。
2. **notice kind 受限**：实现只产生 `approval.resolved`/`acceptance.resolved`；D4 枚举的 `room.invited`/`room.mentioned`/`task.assigned`/`approval.request` 等没有生产方（M2 范围）。
3. **notice 写入在裁决事务外**：见并发/事务节；同一事务只覆盖 messages/todos/cursors/audit。
4. **SSE `message.created` 的 `clientMsgId` 带 actor 前缀**：`toolRoomSay` 先 publish 后 `stripClientScope`；agent 消息的 SSE 载荷为 `ag_x:req#0`，而 MCP 响应/本地乐观消息是 `req`；boss 消息两者一致（前端已按响应去重，风险低，但语义不一致）。
5. **发言闸门 inflight 豁免**：投递 `Send` 期间放宽 `NOT_CAUGHT_UP`（`internal/app/app.go:isInflight`），否则 fake/同步 runtime 的“Send 内调 MCP”顺序会死锁；真实 runtime 等价于“正在投递的消息视为已读”。
6. **approval 卡片不投递 boss**：平台只把它作为 boss 侧 SSE/REST 数据；D3 §2.5 的“boss 在直聊卡片上点同意/拒绝”由前端渲染实现，平台无推送保证（SSE 断线需补拉）。
7. **通知合并不区分 agent 状态**：D1 描述“会议中攒着，空闲/离开会议时合并推送”；实现只要发生任一投递窗口就合并 pending notices，没有 idle/会议态检测（当前 runtime 无活跃房间概念）。
8. **todo 互斥无 DB 唯一约束**（见 `23-domain-todos.md`）：并发防护依赖单写者事务 + `PendingTodo` 预查。

**review 疑点（待核对 / 建议）**
- 待核对：前端是否从未使用 SSE 的 `clientMsgId`（若使用，agent 消息会不匹配）。
- 裁决后 notice 写失败不重试：是否需要补偿任务（扫描“已裁决但无 notice”）。
- `notice_list` 未默认过滤 `pending`（返回全部，含 delivered）；D3 描述“列 pending/delivered，可按 kind/limit”，实现支持 status/limit 参数（kind 未支持，待核对是否需要）。
- approval 卡片的 `data.options/risk/expiresAt` 仅透传给前端，平台不校验/不生效（D3 设计如此：无 approvalId/状态机）。
- 平台不做 fail-closed（D3 §2.5 明确审批是协作约定）；review 需确认弱模型下“先发卡再等裁决”的遵循度（E2E 用 fake runtime 覆盖）。
- 知会（notice 卡）不产生待办已由测试覆盖；但 notice 卡是否有独立“已读/未读”语义（boss 侧）未实现（当前 notice 只是普通消息，无 boss 已读状态）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

审批/知会业务路径未变，以下为跨域实现变化对本流程的影响。

- **投递硬化（22 域）**：审批裁决后的 `notice`/决定卡投递现走 `deliverBatch`（窗口/批次可配、retry_max/backoff、请求 id 幂等、deliveries 持久化与重启恢复）；agent 已 stopped/error/archived 时快速失败并发 `delivery.failed`，不再排队。
- **SSE 客户端契约（B4）**：`internal/hub/sse.go` 在 Last-Event-ID 超出 ring 时先发无 id 的 `system.notice{reason:"resync",...}` 提示前端通过 REST 重取；`internal/hub/server.go:originAllowed` 校验浏览器 Origin；客户端断线重连语义变化需前端按 resync 处理（E2E 已覆盖）。
- **团队/work 房隔离（21 域）**：`room_say` 审批卡仍仅 leader+direct 房可发（niuma 发卡 → `TOOL_FORBIDDEN`）；团队 work 房消息不进 boss SSE/API，因此审批/知会通道不受 niuma 团队流量污染。
- **错误码**：角色/策略拒绝统一 `TOOL_FORBIDDEN`；撤销 token → `TOKEN_REVOKED`（401）；业务权限（非房间成员等）→ `FORBIDDEN`。
- **测试证据**：`internal/app/tools_test.go`（审批卡→待办→裁决→notice）、`internal/hub/server_test.go`（decision/notice inbox）、`internal/app/delivery_test.go`（投递重试/拆批）；E2E `02-approval.spec.mjs`、`04-notice-inbox.spec.mjs`、`14-obs.spec.mjs`（SSE/trace）。
