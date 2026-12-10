# 21 · rooms 领域（房间 / 成员 / 消息 / 游标）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/rooms`（消息/卡片校验）、`internal/app/rooms.go`（boss 消息、决策、房间查询/关闭）、`internal/app/tools.go`（agent 侧 room 工具）、`internal/app/agents.go:CreateLeader`（直聊房间自动创建）、`internal/app/meetings.go` 与 `internal/app/tools_work.go:toolAcceptanceSubmit`（meeting/acceptance 房间创建）、`internal/infra/sqlite/agents_rooms.go` + `todos_delivery.go`（消息/游标/成员 SQL）、`internal/hub/handlers.go` + `internal/hub/sse.go`（HTTP/SSE 出口）。
- 相关表：rooms、room_members、messages、cursors；threads/thread_followers 与 subscriptions 未使用（见第 9 节）。

## 1. 职责与边界

做什么：
- 房间生命周期：direct（leader 直聊）/meeting/acceptance 的创建、查询、关闭；work 类型仅枚举保留。
- 成员关系（boss/leader 两种 role 实际使用；niuma role 枚举保留）。
- 消息落库与 seq 分配（房间层/线程层）、消息分页读取、线程（`thread_root_id`）支持。
- 卡片消息 kind 与载荷校验：`notice`/`approval_request` 仅 leader + direct 房；`decision` 仅 boss HTTP；`acceptance` 仅平台验收用例。
- 发言闸门（cursor 追平）、幂等键 `client_msg_id`（按 actor 加命名空间）、决策唯一性（引用卡片只允许一条 decision）。
- 游标（cursors）读写：`scope=room:<roomId>`；boss 使用固定 `member_id=boss`，agent 使用 agentId。

不做什么：
- 不创建待办（卡片→todo 的投影在 app 层，规则属 todos 域，见 `23-domain-todos.md`）。
- 不做投递/唤醒（生成 `MessagePosted` 语义后在 app 层入队，见 `22-domain-delivery.md`）。
- 不关闭需求、不写验收记录、不关 niuma（验收用例编排，见 `flows/34-flow-acceptance.md`）。
- 不实现线程 followers/未读/订阅（threads、thread_followers、subscriptions 表存在但无代码路径）。

与其他 domain 的交互：
- delivery：每条新消息由 `internal/app/rooms.go:deliverToRoomAgents` 找到房间内 agent 成员并入队。
- todos：`internal/domain/rooms/rooms.go:CardTodoKind` 决定 card→todo 类型；app 在写入事务内创建 todo。
- work：acceptance 房间带 `requirement_id`；meeting 房间可带 `requirement_id`。
- agents：`CreateLeader` 在同一事务创建 direct 房 + boss/leader 成员；`stopNiuma` 与房间无关。
- SSE：新消息/关房经 `internal/app/app.go:publish` → `internal/platform/events` → `internal/hub/sse.go:handleEvents`。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据表 | 对外接口 |
|---|---|---|---|
| 自动创建直聊房 | `internal/app/agents.go:CreateLeader` | rooms、room_members | POST /api/v1/agents 的副作用 |
| 房间列表/详情 | `internal/app/rooms.go:ListRooms`/`GetRoom` | rooms、room_members、messages(+meeting) | GET /api/v1/rooms、/api/v1/rooms/{id} |
| 消息分页 | `internal/app/rooms.go:ListMessagesPage` | messages | GET /api/v1/rooms/{id}/messages |
| boss 发言 | `internal/app/rooms.go:bossText` | messages、cursors、audit_log | POST /api/v1/rooms/{id}/messages（kind=text） |
| 决策消息 | `internal/app/rooms.go:decide` | messages、todos、cursors、acceptances、requirements、audit_log | POST /api/v1/rooms/{id}/messages（kind=decision） |
| agent 发言（批量/卡片） | `internal/app/tools.go:toolRoomSay` | messages、todos、cursors、audit_log | MCP `room_say` |
| 读消息 | `internal/app/tools.go:toolRoomRead` | messages、cursors(读) | MCP `room_read` |
| 身份/当前房间 | `internal/app/tools.go:toolWhoAmI` | rooms、room_members | MCP `whoami` |
| 关闭房间 | `internal/app/rooms.go:CloseRoom`、`internal/app/meetings.go:closeMeetingRoom` | rooms、meetings、todos | POST /api/v1/rooms/{id}/close |
| 发言闸门 | `internal/app/tools.go:toolRoomSay` 内 `CursorGet`/`LatestSeq`/`isInflight` | cursors、messages | MCP 错误 `NOT_CAUGHT_UP` |
| 消息校验 | `internal/domain/rooms/rooms.go:ValidateSayBatch`/`ValidateBossMessage`/`ParseDecision`/`ValidateApprovalData` | — | 工具/HTTP 入口共用 |

## 3. 代码结构

- `internal/domain/rooms/rooms.go`：纯规则（kind 限制、批量上限 10、单条文本上限 16384 字节、approval data 必填 `action`、decision data `refMessageId/decision`、分页边界、scope 字符串）。无存储依赖。
- `internal/app/rooms.go`：boss 用例（`BossSendMessage` 分派 text/decision、`bossText`、`decide`、房间查询/关闭、`deliverToRoomAgents`、幂等回放 `messagesByClientIDs`）。
- `internal/app/tools.go`：agent 侧 `whoami`/`room_read`/`room_say`/`no_reply`；`CallTool` 统一执行并套用 tmp 输出上限。
- `internal/infra/sqlite/agents_rooms.go`：room/member/message/cursor 的 SQL；`internal/infra/sqlite/todos_delivery.go`：todo/notice/delivery SQL（rooms 用例通过事务调用）。
- `internal/hub/handlers.go`：`handleListRooms`、`handleGetRoom`、`handleListMessages`、`handlePostMessage`、`handleCloseRoom`；鉴权 `requireBoss`。
- `internal/hub/sse.go`：`handleEvents`（Last-Event-ID/`?after=` 回放 + 15s 心跳）。

## 4. 数据模型

- `rooms`：id、kind(direct|meeting|acceptance|work)、title、requirement_id(可空)、status(open|closing|closed)、created_at、closed_at。实现只写 `open`/`closed`。
- `room_members`：id、room_id、agent_id(可空，boss 为空)、role(boss|leader|niuma)、display_name、joined_at。
- `messages`：id、room_id、thread_root_id(可空)、seq、author_id、author_kind(boss|leader|niuma|system)、text、kind(text|notice|approval_request|acceptance|decision)、data(JSON)、mentions(JSON)、reference(decision→卡片消息 id)、client_msg_id、created_at；约束 `UNIQUE(room_id,thread_root_id,seq)`、`UNIQUE(client_msg_id)`、`idx_messages_decision_ref` 唯一部分索引（`reference` 上 `kind='decision'`）。
- `cursors`：member_id、scope(`room:<id>`|`thread:<id>`)、last_seq、updated_at；实现只用 room scope。
- Go DTO：`shared.Room`/`RoomMember`/`Message`/`RoomSummary`/`RoomDetail`/`MessagePage`；`Message.Data` 用 `json.RawMessage` 原样透传，SSE 与 HTTP 都以对象返回。
- 未使用表：`threads`、`thread_followers`、`subscriptions`（schema v1 保留）。

## 5. 对外接口

Boss HTTP（boss token）：
- `GET /api/v1/rooms?agentId=` → `{rooms:[{room,latestSeq}]}`；`GET /api/v1/rooms/{id}` → `{room,latestSeq,members,meeting?}`（meeting kind 时附带 `meeting`）。
- `GET /api/v1/rooms/{id}/messages?afterSeq=&limit=&threadRootId=` → `{messages,latestSeq}`；limit 缺省 50、上限 200（`internal/domain/rooms/rooms.go:PageBounds`）。
- `POST /api/v1/rooms/{id}/messages`：text `{kind:"text",text,threadRootId?,clientRequestId?}`；decision `{kind:"decision",data:{refMessageId,decision:"approved"|"rejected",note?},clientRequestId?}` → `{message}`。
- `POST /api/v1/rooms/{id}/close` → `{room}`；direct 房返回 400 `BAD_ARG`（不可关闭）；meeting 房同时关会议与待办（`internal/app/meetings.go:closeMeetingRoom`）。
- agent token 不可访问上述 boss API（`requireBoss` 返回 403）。

MCP tools（agent token）：
- `whoami` → `{agentId,role,displayName,roomId,bossRoomId,runtime,model,status}`。
- `room_read{roomId?,threadRootId?,afterSeq?,limit?}` → `{messages,latestSeq}`（limit 缺省 10、上限 100；非成员 `FORBIDDEN`）。
- `room_say{roomId?,threadRootId?,messages:[{kind,text,data?,threadRootId?}],clientRequestId?}` → `{messages}`；批量 1–10 条、事务原子、seq 连续、幂等回放；`clientRequestId` 基础键为 `<actorId>:<reqId>#<i>`。
- `no_reply{reason?}` → `{turnId,marked:"no_reply"}`（仅写 audit_log）。
- 错误码：`BAD_ARG`、`FORBIDDEN`（非成员/角色不允许/decision 由 agent 发）、`NOT_FOUND`（房间/消息不存在）、`ROOM_CLOSED`、`NOT_CAUGHT_UP`、`TODO_EXISTS`、`CONFLICT`、`UNAUTHORIZED`。

SSE 事件（`internal/platform/events`，`event: message` + JSON `{type,ts,data}`）：
- `message.created{roomId,message}`、`room.updated{room}`、`room.closed{room}`、`todo.created{todo}`、`todo.updated{todo}`；另有 `agent.status`、`delivery.failed`（非本域产生）。`system.notice` 在 D3 枚举中存在，当前无发布方。

## 6. 状态机与不变量

- 房间：创建 `open` → 关闭 `closed`；`closing` 未使用；direct 房不允许通过 API 关闭。
- 消息 kind × 角色：text 任意成员；notice/approval_request 仅 leader 且 direct 房；decision 仅 boss HTTP；acceptance 仅验收用例。
- seq 不变量：同一 `(room_id, thread_root_id)` 内 `seq` 连续递增，由 app 在 `store.WithTx`（SQLite `_txlock=immediate`）中 `LatestSeq+1` 分配后插入；`UNIQUE(room_id,thread_root_id,seq)` 对 `thread_root_id IS NULL` 不生效（SQLite 唯一索引对 NULL 不去重），房间层 seq 的唯一性实际依赖单写者事务。
- 决策唯一：同一卡片最多一条 decision（唯一部分索引 + 事务内 `DecisionForRef` 预查，重复返回 `CONFLICT`）。
- 发言闸门：`latest(room-level seq) > cursor(agent, room:<id>)` 时 `room_say` 返回 `NOT_CAUGHT_UP`；例外：该 agent 的 delivery 正在 `runtime.Send` 期间（`isInflight`）放行（为同步/伪 runtime 的工具调用时序；见第 9 节）。
- 幂等：同一 actor 的 `clientRequestId` 批次重放返回同一批消息（唯一 `client_msg_id` 冲突时回查）；`messagesByClientIDs` 只在“请求的全部 id 都命中”时视为回放，部分命中返回 `CONFLICT`。
- 关闭不变量：meeting 房关闭会同时关 `meetings` 记录与 `todos.ref_id=roomId` 的待办；验收房关闭发生在 `decide` 事务内（同时写 requirement/acceptance/todo）；boss 手动关闭 acceptance 房（若允许）只关房间，不同步验收记录（见第 10 节）。

## 7. 相关流程

- `flows/33-flow-approval-notice.md`：审批卡/知会卡、决策、通知与投递的完整时序。
- `flows/34-flow-acceptance.md`：验收房创建、验收卡、boss 裁决、房间关闭。
- 会议：`meeting_request`/`meeting_close` 属 todos/会议语义，房间创建/关闭复用本域表（见 `23-domain-todos.md`）。

## 8. 测试

- `internal/domain/rooms/rooms_test.go`：`TestValidateSayBatchKindsAndLimits`（角色/房间 kind/批量上限/关闭房）、`TestValidateApprovalData`、`TestParseDecision`、`TestCardTodoKindAndDecisionable`。
- `internal/app/tools_test.go`：`TestRoomSayBatchSeqContiguousAndIdempotent`、`TestRoomSayBatchRollsBackOnTodoExists`、`TestRoomSayGateRequiresCaughtUp`、`TestThreadMessages`（线程 seq/读写隔离）、`TestDecisionValidationAndDuplicate`、`TestClientRequestIDScopedPerActor`（跨 actor 幂等隔离）、`TestToolResultOverflowPolicy`（room_read 大结果 tmp 化）。
- `internal/hub/server_test.go`：`TestBossMessagePersistsAndDelivers`、`TestSSEStreamsEventWithLastEventID`、`TestMCPWhoAmIAndRoomSayAndNoReply`、`TestApprovalCardAndBossDecision`、`TestRoomClosedRejectsMessages`、`TestAcceptanceFlowClosesRequirementAndRoom`。
- 未覆盖：并发 `room_say` 同房间 seq 竞争（依赖事务串行）、manual close acceptance 房的副作用、超大线程分页。

## 9. 设计 vs 实现偏差

1. **threads/thread_followers 未使用**：D4 建了线程表，D3 欢迎 `threadRootId`+`thread_say` 合并；实现只用 `messages.thread_root_id` 表达线程，无 followers/未读/线程订阅，`ThreadScope` 常量定义但无使用方。
2. **subscriptions / catchingUp 状态机未实现**：D4 的 `subscriptions` 表与 D1「一个 agent 同一时刻只有一个活跃投递时间线」未落地；delivery 使用内存队列 + cursors（见 22）。
3. **`rooms.status=closing` 未使用**，`rooms.kind=work` 未使用，`author_kind=system` 未使用（枚举保留）。
4. **SSE `message.created` 的 `clientMsgId` 是内部带 actor 前缀的值**：`internal/app/tools.go:toolRoomSay` 先 `publish` 再 `stripClientScope`，agent 消息的 SSE 载荷里 `clientMsgId` 为 `ag_x:req#0`，而 MCP 响应是 `req`；boss 消息的 SSE 与响应一致。前端若用 SSE `clientMsgId` 去重需注意（待核对前端是否依赖；实测前端乐观消息 dedupe 走响应/本地 id）。
5. **发言闸门的 inflight 例外**：D3 语义是“游标已追平才允许发言”；实现在 delivery 的 `runtime.Send` 期间放宽（`internal/app/app.go:isInflight`），否则 fake runtime 在 Send 内同步调 MCP 的 room_say 会永远 409；真实 runtime 下等价于“正在投递的那批消息视为已读”。
6. **卡片 kind 约束**：`decision` 由 agent 通过 room_say 发送返回 `FORBIDDEN`（符合 D3 §2.5）；`acceptance` 同样禁止（由 `acceptance_submit` 创建）。
7. **手动关闭 acceptance 房不同步验收**：`CloseRoom` 对 meeting 有专门处理，对 acceptance 走通用关房（仅 `rooms` 表），可能留下 pending acceptance todo/未裁决记录（UI 未提供该入口，属防御性缺口）。
8. **`GET /todos` 等跨域查询与 rooms 同文件**：`internal/app/rooms.go:ListTodos` 在 rooms 文件里，职责边界按域拆分不彻底（本 review 关注点）。

## 10. review 关注点 / 风险

- **房间层 seq 唯一性依赖事务模式**：`UNIQUE(room_id,thread_root_id,seq)` 对 NULL 不生效；若未来换成 deferred 事务或多写进程，可能出现重复 seq。建议改用 `thread_root_id IS NULL` 的表达式唯一索引或显式 `thread_key`。
- **消息即触发器**：message 落库后在事务外发布 SSE/入队投递；进程在两步之间崩溃会丢 SSE（可补拉）但不会丢消息；投递入队丢失见 22。
- **大消息/大房间**：单条 16KB、无房间消息总量限制；`room_read` 依赖 tmp 溢出策略。
- **决策窗口竞态**：`DecisionForRef` 预查与插入间由唯一索引兜底；两个并发决策在同一事务串行下返回 CONFLICT，行为正确但依赖 SQLite 单写者。
- **manual close 与验收/会议状态不一致**：见第 9 节第 7 条；建议对 kind=acceptance 的 `CloseRoom` 也走完整验收关闭（或禁止 boss 手动关闭验收房）。
- **SSE clientMsgId 语义**：见第 9 节第 4 条，需与前端确认去重键（建议统一为响应值“原始 clientRequestId”）。
- **直聊房不可关闭**：实现限制，D3 只规定“关闭会议/验收房间”；若产品需要重置直聊需另设语义。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文相对 `beedc49` 的过时表述（尤其是「work 类型仅枚举保留」「subscriptions 未使用」「niuma role 保留」）。

- **work 房正式启用（B1 niuma 团队）**：`internal/app/team.go:CreateNiuma` 为每个 leader↔niuma 创建 `kind=work` 团队房，成员仅 leader+niuma（boss 绝不加入）；`internal/app/tools.go:room_say` 在团队房双向投递（leader→niuma、niuma→leader）。niuma role 现为真实角色（`role=niuma`、`leader_id`、团队房）。
- **boss 不可见 work 房（lead Q3）**：`internal/app/admin.go:BossRooms` 过滤 kind=work、`RoomVisibleToBoss` 判定；`internal/hub/handlers.go:bossRoomAllowed` 对 `GET /rooms/{id}`、`/messages`、`POST /messages`、`/close` 返回 403 `FORBIDDEN`；`internal/hub/sse.go` 对 `message.created`/`delivery.*` 等按 `BossEventVisible` 过滤 work 房事件；boss 只经 agents API 查看 niuma 团队与状态。
- **room_enter + subscriptions 激活（B3/Q6）**：`internal/app/room_enter.go:RoomEnter` 写 `subscriptions`（active room 指针、state="pushing"、epoch+1、previous_room_id）；`internal/app/tools.go:currentRoom` 优先使用 subscription，再到 leader 直聊/团队房兜底；`whoami` 返回 `activeRoomId`、`rooms[]`、`leaderId`；进已关闭房返回 `ROOM_CLOSED`。`subscriptions` 表不再是未用表（X6 保留表清单相应更新：threads/thread_followers 仍 reserved）。
- **关房语义（Q11）**：验收房 boss 手动关闭改为委托 `internal/app/rooms.go:CloseRoom` → `decide`（equivalent reject，note="closed by boss"），同时关需求房/待办并保持需求 open；meeting 房关闭逻辑不变。
- **成员显示名同步**：agent 改名/配置更新时同步 `room_members.display_name`（`ports.UpdateRoomMemberDisplayName`、`internal/app/team.go:WorkerConfigPatch`、`internal/app/agents.go:UpdateAgentConfig`）。
- **延迟投递与 SSE 硬化（B4/B5，跨域引用）**：投递窗口/批次/重试见 22 域；SSE 增加 Last-Event-ID 越界 resync（`internal/hub/sse.go:writeSSEResync` 发无 id 的 `system.notice{reason:"resync"}`）与 Origin 校验（`internal/hub/server.go:originAllowed`）；`room_say` 先剥客户端 scope 再发 `message.created`（SSE clientMsgId 为原始 clientRequestId，X3）。
- **错误码**：角色/策略拒绝使用 `TOOL_FORBIDDEN`（`shared.ForbiddenTool`），业务权限用 `FORBIDDEN`，撤销 token 用 `TOKEN_REVOKED`（`internal/hub/server.go:requireKind`/`LookupTokenAny`）。
- **测试证据**：`internal/app/team_test.go`（团队房成员/boss 不可见/room_enter/whoami/双向投递）、`internal/hub/team_test.go`（work 房 403、boss 房间列表排除）、`TestSSEFiltersWorkRoomMessages`；E2E `12-team.spec.mjs`、`13-team-ui.spec.mjs`。
