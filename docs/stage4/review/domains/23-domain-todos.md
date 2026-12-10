# 23 · todos 领域（待办 / 会议 / 验收）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/todos`（待办规则）、`internal/app/tools.go:toolRoomSay`（审批卡→待办）、`internal/app/tools_work.go:toolAcceptanceSubmit`（验收→待办/验收记录）、`internal/app/meetings.go`（会议→待办/会议记录）、`internal/app/rooms.go:decide`/`CloseRoom`（裁决/关房→待办关闭）、`internal/infra/sqlite/todos_delivery.go`（todos SQL）、`internal/infra/sqlite/work_acceptance.go`（acceptances SQL）、`internal/infra/sqlite/m4.go`（meetings SQL）、`internal/hub/handlers.go:handleListTodos`（boss 待办列表）。
- 相关表：todos、meetings、acceptances。

## 1. 职责与边界

做什么：
- 待办（todos）状态与投影：每个 leader 最多一条 pending；待办由卡片消息/验收提交/会议请求产生，由 boss 裁决或关会关闭。
- 会议（meetings）记录：`meeting_request` 创建 meeting 房 + 会议行 + 会议待办；`meeting_close`/boss 关房 结束会议。
- 验收记录（acceptances）：`acceptance_submit` 创建验收行（id=验收卡消息 id）、轮次、证据；boss 裁决推进 accepted/rejected。
- boss 待办列表 API（`GET /api/v1/todos?status=pending|done|all&leaderId=`）。

不做什么：
- 不写房间消息（验收卡/审批卡由 rooms/app 写入，见 21）。
- 不决定需求关闭细节（由 app 编排，见 `flows/34-flow-acceptance.md`）；本域只提供表与规则函数。
- 不做提醒/通知（notice 由 app 在裁决后写入；无“待办创建→notice”路径）。
- 不做会议房间的消息/成员维护（rooms 域）。
- 不实现 worker/niuma 管理（D3 `worker_*` 未实现，影响验收后停 niuma 的触发面，见第 9 节）。

与其他 domain 的交互：
- rooms：卡片消息是待办来源；决策消息/关房是关闭来源；`todos.ref_id` = 卡片消息 id（approval/acceptance）或 room id（meeting）。
- work：验收记录关联 requirement；裁决时 app 更新 requirement 状态（`acceptances.requirement_id`）。
- agents：验收通过时 app 调用 `stopNiuma` 停 leader 名下 niuma（`internal/app/agents.go:stopNiuma`）。
- knowledge：验收通过时 app 写验收记忆文件（`internal/app/rooms.go:writeAcceptanceKnowledge`）。
- delivery：裁决后 notice 入 agent inbox 并合入投递（见 22）。
- SSE：todo.created/todo.updated 由 app 发布（`internal/app/app.go:publish`）。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据表 | 对外接口 |
|---|---|---|---|
| 审批卡→审批待办 | `internal/app/tools.go:toolRoomSay`（`rooms.CardTodoKind` 判定后 `PendingTodo` + `InsertTodo`） | todos | 无独立工具（room_say 副作用） |
| 验收提交→验收房/卡/验收行/待办 | `internal/app/tools_work.go:toolAcceptanceSubmit` | rooms、messages、acceptances、todos、requirements | MCP `acceptance_submit` |
| 会议请求→会议房/会议行/待办 | `internal/app/meetings.go:toolMeetingRequest` | rooms、meetings、todos | MCP `meeting_request` |
| 会议结束 | `internal/app/meetings.go:toolMeetingClose`/`closeMeetingRoom`；boss `CloseRoom` 分支 | meetings、rooms、todos | MCP `meeting_close`；POST /rooms/{id}/close |
| 裁决关闭待办 | `internal/app/rooms.go:decide`（`CloseTodoByRef`） | todos、acceptances、requirements、messages | POST /rooms/{id}/messages（kind=decision） |
| boss 待办列表 | `internal/app/rooms.go:ListTodos` + `internal/hub/handlers.go:handleListTodos` | todos | GET /api/v1/todos |
| 待办规则 | `internal/domain/todos/todos.go:ValidateNew`/`TitleForCard`/`BuildContext` | — | — |
| 待办/通知/投递 SQL | `internal/infra/sqlite/todos_delivery.go` | todos、notices、deliveries | — |
| 验收记录 SQL | `internal/infra/sqlite/work_acceptance.go`（`InsertAcceptance`/`GetAcceptance`/`SetAcceptanceStatus`） | acceptances | — |
| 会议 SQL | `internal/infra/sqlite/m4.go`（`CreateMeeting`/`GetMeeting`/`GetMeetingByRoom`/`CloseMeetingByRoom`） | meetings | — |

## 3. 代码结构

- `internal/domain/todos/todos.go`：纯规则。kind 仅 `meeting|approval|acceptance`；标题非空且 ≤300；`BuildContext` 输出 `CardContext{RoomID,RoomKind,CardID,Kind,Summary,Action,Branch,RequirementID,Options}` 的 JSON；`TitleForCard` 依次取 action→summary→roomTitle。
- `internal/app/meetings.go`：`registerMeetingTools`、`toolMeetingRequest`、`toolMeetingClose`、`closeMeetingRoom`（事务：关房+关会议+关 todo+audit）、`MeetingByRoom`（查询辅助）。
- `internal/app/tools_work.go:toolAcceptanceSubmit`：验收用例（事务：建验收房+首条验收卡+验收行+待办+需求 accepting/轮次）。
- `internal/app/rooms.go`：`decide`（事务：决策消息/游标/关 todo/验收与需求状态/关房）、`CloseRoom`（meeting 走 `closeMeetingRoom`）、`ListTodos`。
- `internal/hub/handlers.go:handleListTodos`：status 归一化（`""`→pending，`all`→无过滤，非法→400）。
- `internal/infra/sqlite/todos_delivery.go`：`InsertTodo`、`PendingTodo`（按 leader+status 取最早一条）、`TodoByRef`、`CloseTodoByRef`、`ListTodos`。
- `internal/domain/shared/types.go`：`Todo`/`Acceptance`/`Meeting` DTO 与 kind/status 常量。

## 4. 数据模型

- `todos`：id、leader_id、kind(meeting|approval|acceptance)、title、ref_id(卡片消息 id 或会议 room id)、context(JSON)、status(pending|done)、created_at、resolved_at。无外键、无 `(leader_id,status)` 唯一约束。
- `meetings`：id、room_id、leader_id、requirement_id(可空)、title、status(open|closed)、created_at、closed_at。无 FK。
- `acceptances`：id(=验收卡消息 id)、requirement_id、leader_id、room_id、summary、branch、evidence(JSON 数组字符串)、round、status(submitted|accepted|rejected)、created_at、resolved_at。无 FK。
- Go DTO：
  - `shared.Todo{ID,LeaderID,Kind,Title,RefID,Context json.RawMessage,Status,ResolvedAt,CreatedAt}`；
  - `shared.Acceptance{ID,RequirementID,LeaderID,RoomID,Summary,Branch,Evidence string,Round,Status,ResolvedAt,CreatedAt}`（`Evidence` 为 JSON 字符串，接口原样返回）；
  - `shared.Meeting{ID,RoomID,LeaderID,RequirementID,Title,Status,CreatedAt,ClosedAt}`。
- 状态常量：`TodoPending/TodoDone`、`MeetingOpen/MeetingClosed`、`AcceptanceSubmitted/Accepted/Rejected`。

## 5. 对外接口

- MCP tools：
  - `acceptance_submit{requirementId,branch?,summary,howVerified?,evidence[]?,knownLimits?}` → `{acceptanceId,roomId,messageId,round}`；leader-only；`TODO_EXISTS`/`FORBIDDEN`/`CONFLICT`(需求已关闭)/`NOT_FOUND`。
  - `meeting_request{title?,requirementId?}` → `{meetingId,roomId,todoId}`；leader-only；`TODO_EXISTS`。
  - `meeting_close{meetingId?|roomId?}` → `{roomId,closed:true}`；leader-only。
- Boss HTTP：
  - `GET /api/v1/todos?status=pending|done|all&leaderId=` → `{todos:[Todo]}`；非法 status 返回 400 `BAD_ARG`。
  - `POST /api/v1/rooms/{id}/close`（meeting 房）→ 关房+关会议+关 todo，响应 `{room}`（复用 rooms 接口）。
  - 裁决走 `POST /api/v1/rooms/{id}/messages`（kind=decision），由 rooms 接口承接（见 21）。
- SSE：`todo.created{todo}`（审批卡/验收提交/会议请求）、`todo.updated{todo}`（裁决/关会；status=done + resolvedAt）。
- 错误：`TODO_EXISTS`（已有 pending 待办）、`FORBIDDEN`（非 leader / 非 owner）、`NOT_FOUND`（需求/会议/房间）、`CONFLICT`（需求已关闭/会议重复关闭由幂等处理）。

## 6. 状态机与不变量

待办：`pending → done`（仅 `CloseTodoByRef` 在裁决/关会事务中调用）；无重新打开。
- 不变量：每个 leader 同时最多 1 条 pending。**该约束不是 DB 唯一索引**，由三条创建路径在各自事务内 `PendingTodo` 预查实现：`toolRoomSay`（审批卡）、`toolAcceptanceSubmit`、`toolMeetingRequest`；`TODO_EXISTS` 由 app 返回。
- `ref_id` 语义：approval/acceptance = 卡片消息 id（decision 的 `reference` 即它）；meeting = 房间 id（decision 不适用，走关房）。
验收：`submitted → accepted` 或 `submitted → rejected`（`internal/app/rooms.go:decide`；`SetAcceptanceStatus`）；`round` 由 `requirement.acceptance_round+1` 生成；一需求可有多轮（每轮新房间/新验收行）。
会议：`open → closed`（`closeMeetingRoom`/boss closeRoom）；关闭同时把 `todos.ref_id=roomId` 的 pending 待办置 done 并发布 `todo.updated`。
需求联动（app 编排，不属本域表）：approved→`requirements.status=accepted`+`closed_at`；rejected→`status=rejected`（可重新提交）；同时关验收房。

## 7. 相关流程

- `flows/33-flow-approval-notice.md`：审批卡→审批待办→boss decision→todo done→notice/投递。
- `flows/34-flow-acceptance.md`：验收提交→验收待办→boss 裁决→accepted/rejected、需求状态、停 niuma、知识记忆、关房。
- 会议：`meeting_request`→会议待办→（leader `meeting_close` 或 boss 关房）→todo done；会议页/SSE 见 rooms 域。

## 8. 测试

- `internal/app/tools_test.go`：
  - `TestRoomSayBatchRollsBackOnTodoExists`：已有 pending 时批量回滚（消息不落库）证明 TODO_EXISTS 在事务内生效。
  - `TestDecisionValidationAndDuplicate`：decision 目标校验、重复裁决 CONFLICT、todo 关闭。
  - `TestAcceptanceSubmitFlowAndLeaderOnly`：leader-only、验收房/验收行/待办创建、`acceptance_round` 推进、accepted/rejected 后需求状态、TODO_EXISTS。
  - `TestMeetingFlow`：meeting_request→todo(meeting)→boss close→room/meeting/todo 全部关闭、done 查询、meeting_close、niuma FORBIDDEN。
  - `TestTodosStatusAllFilter`：pending/done/all 过滤与非法 status。
  - `TestApprovalCardAndBossDecision`（hub 层）：审批 todo 创建/关闭与 notice。
- `internal/domain/todos` 无独立测试：规则（kind/title/context）经 app 用例覆盖（review 建议补纯规则测试）。

## 9. 设计 vs 实现偏差

1. **`todo.maxPendingPerLeader` 配置未接线**：D3 §5 配置项；实现恒定“最多 1 条”，由多条用例硬编码同一规则（若未来放开为 N，需要集中到 todos 用例）。
2. **待办互斥无 DB 约束**：D4 建了 `idx_todos_leader(leader_id,status)`，无唯一索引；应用事务内预查依赖 SQLite 单写者（换驱动/多写进程会失效）。
3. **会议房成员只有 boss + leader**：D1/D3 会议语义允许 niuma 参与，`toolMeetingRequest` 只写两个成员（`internal/app/meetings.go`）；待核对会议是否需要 niuma 成员/邀请工具（`worker_*` 未实现）。
4. **验收 approved 的“关闭需求”写 `accepted` 而非 `closed`**：`SetRequirementStatus(..., RequirementAccepted, closedAt=now)`；`RequirementClosed()` 统一视为关闭（与 D4 枚举兼容，但与 D1 字面“close”不同）。
5. **验收 rejected 语义**：实现置 `requirements.status=rejected` 并关验收房；D1 描述“打回→需求返工”，未定义 rejected 是否关闭房间；当前实现允许再次 submit（新轮次/新房），旧房已关闭（待核对是否符合产品预期）。
6. **`memory_capture`/验收记忆落在知识库文件而非 todos 表**（见 26），验收记忆由 `writeAcceptanceKnowledge`（app）生成 `knowledge/acceptance/<req>.md`；D3 §2.1 把 memory 归 knowledge 域，此处界限正确。
7. **meeting_close 与 boss close 的 todo 关闭都由 app 完成**；`todos` 域只提供 SQL/规则，边界符合 D1，但 `CloseTodoByRef` 同时被 approval/acceptance/meeting 三种 ref 复用，缺少 ref 类型校验。
8. **无 `todo.*` MCP 工具**：D3 工具表没有 todo 工具（待办是 boss 侧投影），符合设计；agent 仅通过卡片/验收/会议间接触发。
9. **`worker_*`（团队）工具未实现**：验收通过后的 `stopNiuma` 只能对 DB 中已存在的 niuma 生效；niuma 创建/配置/停止工具属 M4 计划外（待核对是否 Stage 5）。

## 10. review 关注点 / 风险

- **终态与待办一致性**：`acceptance_submit` 只检查 requirement 非终态与 owner；若需求被 `requirement_update` 直接置 accepted（见 20 域风险），仍可能无验收记录但已有 pending 待办，状态机出现旁路。
- **`ref_id` 无类型/无外键**：approval/acceptance/meeting 复用同一列，`CloseTodoByRef` 不校验 ref 类型；卡片消息/验收行删除（当前无删除 API）后会留下悬空 todo。
- **TODO_EXISTS 的体验**：审批/验收/会议三路互斥，leader 被单个待办卡住；D3 已提示需要 hint（实现给了 hint），但长期等待会阻塞 agent 产出。
- **裁决与待办关闭同事务**：decision 消息、todo done、验收/需求状态、房间关闭在一个 app 事务内（SQLite 单写者），任一失败整体回滚；notice 与 git/stopNiuma/知识写入在事务外（不在同一事务），失败只日志——本域数据一致，但跨域副作用可能缺失。
- **meeting 关房的事务**：`closeMeetingRoom` 在同一事务关房/会议/待办/审计，正确；`CloseRoom` 通用路径（acceptance 手动关房）只关 rooms，不同步 todos/acceptances（见 21 第 9 节）。
- **轮次与并发**：两次并发 `acceptance_submit` 由事务串行 + pending todo 预查收敛为一次成功；`acceptance_round` 只在该事务里 +1（`UpdateRequirement`），但若需求更新与验收提交交错，轮次可能落后于实际验收行（当前 API 场景下低风险）。
- **缺少删除/取消**：无取消待办/会议/验收的 API；需求 cancelled 状态仅可经 `requirement_update`，不会清理 pending 待办（可能导致“已取消需求仍有 pending todo”）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文验收 rejected 语义与「work 房不产生待办」等表述。

- **验收裁决语义（lead Q11，34 流程同源）**：approved → acceptance accepted、requirement accepted+closed_at、关验收房、todo done、`internal/app/rooms.go:stopNiuma` 停 leader 名下 niuma 团队（状态 stopped，runtime.Stop，不 archive）、写验收知识记忆（`writeAcceptanceKnowledge`）；**rejected → requirement 回到 open（closed_at 空，不再是 rejected 终态）**、acceptance rejected、关验收房、todo done，下一轮可重新提交。boss 手动关闭验收房 = equivalent reject（note "closed by boss"，`CloseRoom` 委托 `decide`）。
- **需求取消/重开（N14）**：`internal/app/admin.go:BossCancelRequirement`（cancelled+closed_at+audit+autogit）、`BossReopenRequirement`（仅 accepted/closed，acceptance_round+1）；`requirement_update` 不得直接置 accepted/closed（X1，CONFLICT）；meeting 关闭语义不变。
- **任务 notes（B3）**：`internal/app/tools_work.go:toolTaskStatus`（blocked 必填 reason）与 `task_note` 写 `task_notes` 表并返回 noteId；任务 owner/status 变更影响 worker 投影 `currentTaskId/currentTaskTitle`（`internal/app/team.go:ListWorkers`），不改变 todos 状态机。
- **no_reply 提醒**：D2 §8.1 未回复提醒是系统投递（`deliverSystem`），不是 todo 行；`lastTurn{status:replied|no_reply|deliveredNoReply}` + SSE `agent.status` reason 对外，手动重试=boss 重发消息（`internal/app/turns.go`）。
- **待办/会议/验收写入与关闭路径**：其余沿用前文 `internal/app/tools.go:toolRoomSay`（审批卡）、`meetings.go`、`toolAcceptanceSubmit`、`decide`/`CloseRoom`；`todos` 仍「每 leader 至多一条 pending」。
- **测试证据**：`internal/app/tools_test.go`（rejected→open、approved 关闭、手动关验收房）、`internal/app/team_test.go:TestAcceptanceApprovedStopsRealTeam`、`internal/hub/team_test.go:TestBossRequirementCancelReopenEndpoints`；E2E `03-acceptance.spec.mjs`、`15-admin-requirements.spec.mjs`。
