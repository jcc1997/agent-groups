# 34 · 流程：验收（submit → boss 裁决 → 需求关闭 / 打回）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：M3 验收闭环。leader 通过 MCP `acceptance_submit` 提交验收（建验收房 + 首条验收卡 + 验收记录 + 待办 + 需求转 accepting）→ boss 在验收房用 `decision` 消息裁决 → approved：关需求/停 niuma/写验收知识记忆/关验收房/关待办；rejected：需求打回（rejected）/关验收房/关待办。代码入口：`internal/hub/mcp.go:handleMCP`（submit）、`internal/hub/handlers.go:handlePostMessage`（decision）、核心 `internal/app/tools_work.go:toolAcceptanceSubmit` 与 `internal/app/rooms.go:decide`。
- 阅读约定：R=读、W=写、E=事件/投递；`文件:函数` 为仓库相对路径。

## 1. 触发 / 入口

| 触发 | 入口 | 鉴权 | 说明 |
|---|---|---|---|
| leader 提交验收 | `POST /mcp` `tools/call{name:"acceptance_submit"}` | agent token（绑定 agentId） | leader-only；需求需属于该 leader 且非终态；leader 不能已有 pending 待办 |
| boss 裁决 | `POST /api/v1/rooms/{id}/messages` `kind=decision`（验收房） | boss token | 校验卡片存在/未裁决/boss 是房间成员；`data.refMessageId`=验收卡消息 id |
| boss 关闭验收房（安全出口） | `POST /api/v1/rooms/{id}/close` | boss token | 通用关房（只写 rooms，不同步验收记录，见偏差） |
| 平台投递 | 投递窗口 flush（`internal/app/delivery.go:deliverBatch`） | 内部 | 裁决 decision 消息 + acceptance.resolved notice 合并推给 leader |
| 后续查看 | `GET /api/v1/rooms/{id}`、`GET /api/v1/todos?status=all`、`GET /requirements/{id}`、MCP `requirement_read` | boss/agent token | 房间/members/meeting、待办、需求状态 |

## 2. 时序图

```mermaid
sequenceDiagram
  autonumber
  participant RT as leader runtime
  participant MCP as hub handleMCP
  participant APP as app.CallTool
  participant SUB as toolAcceptanceSubmit
  participant DB as SQLite store
  participant BUS as events.Bus
  participant UI as boss 前端
  participant HTTP as hub handlePostMessage
  participant DEC as app.decide
  participant AG as app.stopNiuma
  participant KB as files.KnowledgeWriter
  participant GIT as autogit.Committer
  participant DL as deliveryDispatcher

  RT->>MCP: tools/call acceptance_submit{requirementId,summary,...}
  MCP->>APP: CallTool(agentId,...)
  APP->>SUB: handler
  SUB->>DB: loadAgent / GetRequirement / GetProject / PendingTodo（R）
  SUB->>DB: WithTx: CreateRoom+members(W)→InsertMessage(验收卡,W)→InsertAcceptance(W)→InsertTodo(W)→UpdateRequirement(accepting,round+1)(W)→InsertAudit(W)
  SUB->>BUS: publish room.updated / message.created / todo.created（E）
  BUS-->>UI: SSE（房间+验收卡+待办）
  UI->>HTTP: POST /rooms/{验收房}/messages kind=decision
  HTTP->>DEC: BossSendMessage → decide
  DEC->>DB: WithTx: GetMessage(卡,R)→DecisionForRef(R)→TodoByRef(R)→GetAcceptance(R)→GetRequirement(R)→GetProject(R)→InsertMessage(decision,W)→CursorSet(W)→CloseTodoByRef(W)→SetAcceptanceStatus(W)→SetRequirementStatus(W)→CloseRoom(W)→InsertAudit(W)
  DEC->>BUS: publish message.created/todo.updated/notice/room.closed（E）
  DEC->>GIT: gitTrigger("acceptance",reqId+decision)（E，debounce）
  alt approved
    DEC->>AG: stopNiuma(leader)
    AG->>DB: AgentsByLeader(R)→UpdateAgentStatus(child,stopped,W)
    AG->>BUS: publish agent.status（E）
    DEC->>KB: WriteKnowledge(acceptance/<req>.md)（W 文件）
    DEC->>DB: InsertAudit("knowledge.write")（W）
  end
  DEC->>DL: enqueueNotices(leader)+deliver decision（E/投递）
```

## 3. 调用链（按层，含读/写/事件）

### A. 提交验收（`acceptance_submit`）

1. `internal/hub/server.go:requireKind` R（access_tokens）→ `internal/hub/mcp.go:handleMCP` → `internal/app/tools.go:CallTool` → `toolAcceptanceSubmit`。
2. `internal/app/tools_work.go:toolAcceptanceSubmit`：
   - 参数校验：`requirementId`/`summary` 必填（`BAD_ARG`）。
   - `loadAgent` R（agents）→ 非 leader `FORBIDDEN`。
   - `GetRequirement` R → `NOT_FOUND`；`work.RequirementClosed`（accepted/closed/cancelled）→ `CONFLICT`；owner 非空且非本人 → `FORBIDDEN`。
   - `GetProject` R → `NOT_FOUND`。
   - `PendingTodo(agentId)` R → 已存在 → `TODO_EXISTS`（不建任何数据）。
   - 构造：`roomID`、`cardID`、`round=requirement.acceptance_round+1`；房间 `kind=acceptance`、`title="验收："+req.Title`、members=boss+leader；验收卡 `kind=acceptance`、`seq=1`、`data={requirementId,summary,howVerified,evidence[],knownLimits,branch,round}`；验收行 `id=cardID`、`status=submitted`、`evidence` 为 JSON 字符串；待办 `kind=acceptance`、`ref_id=cardID`、context 含 roomId/cardMessageId/requirementId/branch。
   - `store.WithTx`（W）：`CreateRoom`+members → `InsertMessage` → `InsertAcceptance` → `InsertTodo` → `UpdateRequirement`（`status=accepting`、`acceptance_round=round`、`updated_at`）→ `InsertAudit("acceptance.submit")`。
   - 提交后：`publish room.updated` / `message.created` / `todo.created` E；返回 `{acceptanceId:cardID,roomId,messageId:cardID,round}`（`acceptanceId == messageId`，符合 D3 示例）。
3. 投递：验收卡作者是 leader 本人，`deliverToRoomAgents` 不排除 boss（非 agent）；验收房内无其他 agent → 不产生投递（boss 靠 SSE/REST）。

### B. boss 裁决（approved / rejected）

1. `internal/hub/handlers.go:handlePostMessage` → `internal/app/rooms.go:BossSendMessage` → `ValidateBossMessage` → `ParseDecision` → `decide`。
2. `internal/app/rooms.go:decide` 前置（R）：`GetRoom`（存在/未关闭）、`IsBossMember`（房间成员）、`clientRequestId` 幂等（messages）。
3. `store.WithTx`（W）：
   - `GetMessage(refMessageId)` R → 不存在 `NOT_FOUND`；卡片不属于该房 → `BAD_ARG`；`rooms.Decisionable` 仅 approval_request/acceptance → 否则 `BAD_ARG`；
   - `DecisionForRef` R 已裁决 → `CONFLICT`；
   - `TodoByRef` R 无待办 → `CONFLICT`；非 pending → `CONFLICT`；
   - 验收分支：`GetAcceptance(card.ID)` R（缺失→`CONFLICT`）→ `GetRequirement` R（`NOT_FOUND`）→ `GetProject` R（仅用于知识记忆，缺失不阻塞）；
   - `LatestSeq` R → `InsertMessage(decision)` W（`reference=cardID`、`text=note||decision`、`data=原 decision data`）→ `CursorSet(boss)` W；
   - `CloseTodoByRef(cardID)` W（status=done、resolved_at）；
   - `SetAcceptanceStatus(cardID, accepted|rejected, now)` W；
   - `SetRequirementStatus(requirementId, accepted|rejected, closedAt)` W：approved→`accepted` + `closed_at=now`；rejected→`rejected` + `closed_at=""`；
   - `CloseRoom(验收房, now)` W；
   - `InsertAudit("decision")` W。
4. 提交后（事务外）：`publish message.created{decision}` E、`todo.updated{done}` E；`InsertNotice{kind:"acceptance.resolved", payload:{roomId,cardMessageId,decision,note,requirementId,acceptanceId}}` W（失败仅 Warn）；`enqueueNotices(leader)` E；`deliverToRoomAgents(decision)` E；`publish room.closed` E；`gitTrigger("acceptance", requirementID+" "+decision)` E。
5. approved 专属副作用（事务外，失败只日志）：
   - `internal/app/agents.go:stopNiuma(leaderID)`：`AgentsByLeader` R → 对 `role=niuma` 且状态为 `idle/running/starting/stalled` 的子 agent：`runtime.Port.Stop` E → `UpdateAgentStatus(stopped)` W → `publish agent.status` E。
   - `internal/app/rooms.go:writeAcceptanceKnowledge`：`files.KnowledgeWriter.WriteKnowledge(projectId, "acceptance/<safeReqId>.md", content)` W 文件；`InsertAudit("knowledge.write")` W。内容来自 `internal/domain/knowledge/knowledge.go:RenderAcceptanceMemory`（标题/requirement/project/accepted_at/round/branch/摘要/证据/验收口径/boss 结论）。
   - 自动 git：`gitTrigger("acceptance")` 已在裁决时安排；debounce（默认 5s）晚于文件写入，故验收记忆文件会并入同一 auto commit（`auto: acceptance <reqId> approved`），见 `36-flow-storage-autogit.md`。
6. rejected：不做 stopNiuma/knowledge；需求 `rejected`、验收房关闭、待办 done；可再次 `acceptance_submit`（`RequirementClosed` 不含 rejected → 新轮次/新房间）。

### C. 投递与通知

- `decision` 消息 + `acceptance.resolved` notice 合并进 leader 投递信封（`pending_notices`）；`runtime.Port.Send` 成功后推进 leader 游标并标记 notice delivered（详见 `22-domain-delivery.md`、`33-flow-approval-notice.md` 的 D/E 节）。

## 4. 数据变更

| 阶段 | 表 | 文件 | 事件 | 投递 |
|---|---|---|---|---|
| submit | rooms(+1)、room_members(+2)、messages(+验收卡)、acceptances(+1)、todos(+1)、requirements(accepting/round+1)、audit_log | — | room.updated、message.created、todo.created | 无（房内无其他 agent） |
| approved | messages(+decision)、todos(done)、acceptances(accepted)、requirements(accepted+closed_at)、rooms(closed)、notices(+1)、cursors(boss)、audit_log；agents(niuma→stopped) | `projects/<projectId>/knowledge/acceptance/<req>.md`；data 目录 git 仓库（auto commit） | message.created、todo.updated、room.closed、agent.status、notice（投递信封） | decision + notice → leader |
| rejected | 同上但 acceptances(rejected)、requirements(rejected, closed_at 空)、无 niuma/knowledge | —（git 仍触发 acceptance commit，可能无文件变更→空提交被跳过） | message.created、todo.updated、room.closed | decision + notice → leader |

## 5. 错误与边界分支

- `BAD_ARG`：缺 requirementId/summary；decision 载荷非法；decision 指向非验收卡/跨房卡片。
- `FORBIDDEN`：非 leader 提交；需求 owner 非本人；boss 非验收房成员（`decide` 前置）。
- `NOT_FOUND`：需求/项目/卡片消息不存在。
- `CONFLICT`：需求已终态（accepted/closed/cancelled）；卡片已被裁决；验收记录缺失；待办缺失/已解决；验收房已关闭时 decision 返回 `ROOM_CLOSED`。
- `TODO_EXISTS`：leader 已有 pending 待办（不建任何数据）。
- `ROOM_CLOSED`：验收房已关闭（submit 不受影响；decision 被拒）。
- 非阻塞失败：notice 写入失败仅 Warn；knowledge 文件写入失败仅 Warn（裁决仍成功、需求已关闭，记忆缺失可人工补）；stopNiuma 的 runtime.Stop 失败仅 Warn 并继续标 stopped（可能出现“DB 已停、进程仍在”的短暂时窗，runtime manager 会清理）。
- 幂等：decision 同 `clientRequestId` 重放返回既有 decision 消息；不同 requestId 重复裁决 → `CONFLICT`。
- 手工关验收房（boss `POST /rooms/{id}/close`）：只关 `rooms`，不同步 acceptances/todos/requirements（遗留 pending 验收待办与 submitted 验收行，见偏差）。

## 6. 并发 / 事务 / 锁

- submit 事务：房/卡/验收行/待办/需求状态+轮次/审计原子（SQLite 单写者 `_txlock=immediate`）；`TODO_EXISTS` 预查在同一事务内 → 并发两次 submit 只会成功一次（另一路看到 pending）。
- decision 事务：decision 消息/游标/待办/验收行/需求状态/关房/审计原子；`idx_messages_decision_ref` 唯一部分索引兜底“一卡一裁决”；并发裁决 → 唯一冲突映射 `CONFLICT`。
- 事务外副作用：notice、投递、stopNiuma、knowledge 文件、git 触发都不在裁决事务内（事务边界只到 DB 主数据）；任一失败不影响裁决结果，只日志/缺件。
- 幂等：decision 的 `clientRequestId` 按 boss actor 命名空间（`internal/app/tools.go:scopedClientID` 同规则用于 boss）。submit 无 clientRequestId（验收提交本身靠 `TODO_EXISTS` + 需求状态去重；重复提交在无待办时会产生新轮次/新房间 → 见 review）。
- 文件写入：`files.WriteKnowledge` 直接覆盖（非 tmp+rename），同一需求历史轮次会覆盖同一路径。

## 7. 对应测试

- `internal/app/tools_test.go:TestAcceptanceSubmitFlowAndLeaderOnly`：niuma 提交 `FORBIDDEN`；leader 提交创建验收房（kind/requirement_id）、卡片、验收行、待办（kind=acceptance、ref=card）；第二次提交 `TODO_EXISTS`；approved 后 `requirements.status=accepted` + closed_at、验收房 closed、待办清空；rejected 分支后 `requirements.status=rejected` 且可重新提交。
- `internal/app/tools_test.go:TestAcceptanceApprovedStopsNiuma`：approved 后 niuma（DB 播种）状态 stopped，`runtime.Stop` 调用 1 次。
- `internal/hub/server_test.go:TestAcceptanceFlowClosesRequirementAndRoom`：HTTP/MCP 全链路；approved 后房 closed、`requirement_read` 返回 accepted、`/todos?status=pending` 为 0、`projects/<id>/knowledge/acceptance/*.md` 内容含需求标题。
- `internal/hub/server_test.go:TestApprovalCardAndBossDecision`：decision 通用校验（重复裁决 409、目标不存在 404）对验收同样适用。
- `internal/app/admin_test.go:TestBossReadAPIsAndKnowledgeFiles`（知识树读取验收记忆）、`internal/infra/autogit/autogit_test.go:TestAutoGitCommitsFileDataAndIgnoresRuntimeFiles`（文件进入自动 git 的机制验证，非验收全链路）。
- 未覆盖：approved 时 knowledge 写入失败的告警路径、stopNiuma 部分失败、手工关验收房的一致性缺口、多轮验收连续 approved/rejected 的轮次与房间数量。

## 8. 设计偏差 + review 疑点

**已验证的实现偏差**
1. **approved 的“关闭需求”写 `requirements.status=accepted` + `closed_at`，不是 `closed`**：`RequirementClosed()` 把 accepted 当关闭；D4 枚举同时存在 accepted/closed，语义上“验收通过=accepted（终态）”，但 D1 字面“close requirement”。
2. **rejected 也关闭验收房**：任务/设计只明确 approved 关房；实现 rejected 也 `CloseRoom`（该轮结束），保留 pending 验收待办→done；待核对产品预期（bosse 打回后是否还要在房内讨论）。
3. **事务外副作用**：notice/投递/stopNiuma/knowledge/autogit 不在裁决事务内（“一个 app-level 编排，事务化能事务化的部分”是计划写法；当前 DB 主数据强一致，跨域最终一致）。
4. **验收卡字段落库不完整**：`howVerified`/`knownLimits` 只存在于验收卡 `messages.data` 与待办 context，`acceptances` 表没有对应列（只有 summary/branch/evidence/round）；查询验收记录读不到这两项（需读卡片消息）。
5. **`acceptance_round` 与验收行 `round` 的同步**：只有 submit 事务里 `UpdateRequirement` 递增 + 行 round 同值；手工关房/异常不会回滚轮次（无“轮次取消”语义）。
6. **停 niuma 的触发面有限**：只对 `leader_id` 名下、状态在 idle/running/starting/stalled 的 `role=niuma` agent；而 niuma 的创建/配置（D3 `worker_*`）未实现 → 只有 DB 播种的 niuma 会走到该路径（E2E 用播种验证，待核对 Stage 5 计划）。
7. **验收记忆覆盖写**：路径 `acceptance/<req>.md` 不按轮次区分；多轮验收（rejected→重提交→approved）只保留最后一轮文件（历史靠 autogit）。
8. **手工关验收房不同步**：见第 5 节末条（`internal/app/rooms.go:CloseRoom` 对 acceptance 走通用分支）。
9. **boss decision 与验收的 notice**：`notice.Kind="acceptance.resolved"`（实现），D4 枚举有 `approval.resolved`，无 acceptance 专用 kind（沿用了 approval 语义，待核对）。

**review 疑点 / 建议**
- rejected 后需求状态用 `rejected` 而非回到 `open`；若产品期望“返工中”，UI 语义需对齐（当前可重新提交，靠 `RequirementClosed` 不含 rejected 实现）。
- 验收通过后是否应把 `requirement.status` 与 `acceptances.status` 一并写 `closed`（终态一致性）。
- 重复 submit 在“无 pending 待办且需求非终态”时会创建新轮次/新验收房（无“撤销上一轮验收房”的语义）——需确认是否允许一个需求同时有多轮未关闭的验收房（实现只允许一个 pending 待办，因此不会并发两轮 pending；旧房在裁决时关闭）。
- 事务外失败的可观测性：stopNiuma/knowledge 失败只写 slog，E2E 断言可覆盖但生产排障需 `/meta`/日志；建议把这些副作用写 audit/运行记录。
- approval/acceptance decision 的 notice 插入失败不重试：agent 可能只看到 decision 消息（信封含 decision 文本）而没有 inbox 条目；语义可接受，但需在 UI/文档说明。
- `acceptance_submit` 无幂等键：agent 重试（网络/超时）可能创建第二个验收房，但会被 `TODO_EXISTS` 挡住（若首个已建），风险低；若首请求失败在半路（事务回滚）则无残留。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节修正前文相对 `beedc49` 的验收语义（lead Q11 最终裁定）。

- **approved（不变 + 明确团队）**：acceptance accepted、requirement accepted+closed_at、验收房 closed、todo done、写验收知识记忆；`internal/app/rooms.go:stopNiuma` 停该 leader 的全部 niuma（status=stopped，调用 runtime.Stop；**不是 archived**，worker_list 仍可见 stopped 成员）。
- **rejected（变更）**：acceptance rejected、验收房 closed、todo done，**requirement 保持/回到 `open`（closed_at 为空，不再写 rejected 状态）**；下一轮可直接重新 `acceptance_submit`（acceptance_round 不变，重开才 +1）。
- **boss 手动关验收房（等效 reject）**：`internal/app/rooms.go:CloseRoom` 的 acceptance 分支委托 `decide`，decision=rejected、note="closed by boss"，数据变更同 rejected（需求 open/关房/关 todo）。
- **需求关闭唯一路径（X1）**：`internal/app/tools_work.go:toolRequirementUpdate` 禁止直接 accepted/closed（CONFLICT）；boss 运维 `POST /api/v1/requirements/{id}/cancel`（cancelled+closed_at）与 `/reopen`（仅 accepted/closed，acceptance_round+1，closed_at 清空），`internal/app/admin.go:BossCancelRequirement/BossReopenRequirement`。
- **投递/审计**：裁决后 agent 收到 hardened delivery（重试/持久化，22 域）；每次 decide 写 audit 行并触发 autogit（36 流程）；approved 停团队后向被停 niuma 的投递快速失败。
- **测试证据**：`internal/app/tools_test.go`（rejected→open、approved 闭环）、`internal/app/team_test.go:TestAcceptanceApprovedStopsRealTeam`、`internal/app/remediation_test.go`、`internal/hub/team_test.go:TestBossRequirementCancelReopenEndpoints`；E2E `03-acceptance.spec.mjs`、`12-team.spec.mjs`、`15-admin-requirements.spec.mjs`（16/16 通过）。
