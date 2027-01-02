# 协作指引：角色层、Skills 与术语

Agent Groups 把“能力”放在 Hub，把“怎么协作”放在可编辑的指引里。当前实现以 **PromptVersion `prompt-v10`** 为准。

## 1. 共同提示词 → 角色提示词 → 可编辑 Persona → Skills → hardRules

组装顺序（`internal/domain/agents`，`prompt-v10`）：

1. **CommonPrompt**（共同提示词，固定：平台能力边界、协作约定与六个词术语表；合并了旧 PlatformIntro 与 CollaborationWorkflow）
2. **RolePrompt**（角色提示词，固定；按 `agent.Role` 注入 CoS / Leader / Niuma 各自职责与停止前检查）
3. **Persona**（可编辑人格风格：leader 模板 / cos / niuma prompt；只写说话与做事风格，职责已挪到角色提示词）
4. **Skills**（prompt 模式折入；DSH native skill 不折入 prompt）
5. **hardRules**（工具/安全边界，固定，最后注入）

固定层（共同、角色、hardRules）始终注入，人格不能删除或覆盖。旧 `RoleCommon`、`[prompts].role_*` 全局覆盖已移除：旧 config 的 role 字段仍可解析但会被忽略并告警；Settings 不再展示这些输入。`prompt-preview` 返回 5 层（`commonPrompt`、`rolePrompt`、`persona`、`skills`、`hardRules`）与完整最终文本。

## 2. 角色

| 角色 | 定位 | 要点 |
|---|---|---|
| **Boss** | 人，定方向、做最终决定 | 裁决请求（批准或拒绝）、验收结果、取消/重开 issue；在 UI 或房间中参与 |
| **CoS** | 全局唯一；**替 Boss 管所有项目的负责人** | 可看代码、跑检查但不改项目里的东西（再小的改动也建 issue 派下去）；先答 Boss，首次开工等 Boss 说「开工」；`final_rollup` 就是 issue 验收请求，验收通过且项目侧合入成功后才 accepted；停下前看 `notice_list` 和 `work_overview`；用 `cos-default` 风格人格 |
| **Leader** | 手上的 issue 从 Frame 到 PR 准备 | 活交给 Niuma 做，自己检查并看 Handback；Frame 等 CoS 说可以再派活；完成后准备 PR 与证据并发 Final Rollup（= issue 验收请求，PR 保持未合并、不自行合入 main）；不自己新增 issue，值得做的发 Proposal；停下前说清每个 issue 的下一步/在等谁；默认人格 `leader-design-veteran` |
| **Niuma** | 把分到的 task 做完整 | 按 Brief 做、不改范围；Brief 不清楚或和看到的不符先问 Leader；停下前必发 Handback、说卡在哪或说在等谁；**不继承 leader 人格或 skills**；空人格回退 `niuma-default` |

Leader 和 Niuma 的共同/角色提示词与人格只出现 CoS，不出现 Boss（团队只认得 CoS）；Boss 只出现在 CoS 角色提示词与 Boss 侧语义中。

### 交付与验收

- **Leader 不自行合入 main**：Leader 从 Frame 到 PR 准备端到端负责，准备 PR 与证据（PR 保持未合并），发 `final_rollup` 请求卡；具体分支/PR/合并流程按项目约定。
- **`final_rollup` = issue 验收请求**（沿用现有 request 卡，不新增 kind）：CoS 验收通过并**项目侧合入成功后才**批准 `final_rollup`，让 issue accepted/关闭；拒绝、证据不足或合入失败保持 `in_progress`、退回 Leader；未被接受的 PR 不进 main。

### Office 房间与 Handback 投递

- 每个 leader 的 office 房间就是该 leader 的共享团队房间：成员仅该 leader 与其 niuma；boss / cos 不是 office 成员，但 Boss 可查看团队房间并发言，CoS 可只读团队房间并收到其未读 notice。
- niuma 在 office 中发出的消息（包括 `mentions=[]` 的 Handback）必须投递给该 office 的 leader 并唤醒其空闲 runtime；即使 leader 当前 site 不在该 office（如在 Leader 房间），也不改变 leader 的 site、不新增成员、不通知无关成员或其他房间。
- 若 leader 已在该 office，同一消息仍只投递一次；niuma 连发多条消息沿用现有合批、去重、per-agent `seq`、ACK、重试与重连重放语义（同一合批窗口内按房间形成投递行，不按原始消息逐条唤醒）。
- 合批窗口尚未 flush 时 leader 切换 site（如 `room_enter`、boss 在 Leader 房间发消息强制召回）也不丢消息：仅丢弃旧 site 房间的未投递消息以及该批次的 `system`/notice 标记（沿用旧 `dropAgent` 语义；pending notices 仍由投递刷新时从 DB 重新加载），已排队的 niuma office 消息保留并与目标房间 backlog 合并去重/保持顺序，不重复投递、不撤销新 site。
- 合批窗口尚未 flush 时 Hub 优雅关闭，或站点/路由查询遇到瞬态存储错误，未投递消息不会静默丢弃：按批次落为 pending delivery 行，重启或节点重连后经 replay/auto-drain 补投，不重复投递；永久性「无当前站点/站点不匹配」仍按原语义丢弃并由 backlog 在回到该 site 时补投。站点切换/节点吊销取消旧 site 的 pending/dispatched 行时，终态（`failed` 与 `applied`）由条件写裁决且不可反向覆盖：在途发送的迟到成功结果不会把已取消行改成 `applied`，也不会推进旧 site 游标或补记 turn/notice；已 `applied` 的行也不会被之后的取消改写。
- 该保证按结构判定（office 房间 + niuma 成员作者 + 该 office 的 leader 成员接收者），不依赖 `@mention` 或文本前缀；非 office 房间、非 niuma 作者不适用。
- **Boss 以 CoS 名义在团队房间说话**：Boss 在 `leader` / `office` 房间发言以 CoS 身份落库（`AuthorID`/`AuthorKind` 为 CoS，顶层 durable `bossAuthored` 标记）；无显式 @ 默认 @Leader（只送 Leader，不广播给全部 Niuma），显式 @ 只送被 @ 成员，thread 回复按 thread 参与规则。Boss 与 CoS 的视图/notice/投递可识别「Boss 说的」；Leader 与 Niuma 看到的就是 CoS 说的——其消息视图、请求/裁决投影、冲突错误、notice 和投递信封不出现 `bossAuthored` / `Boss 说的` / Boss 身份（Boss 的 `decidedBy` 改写为实际 CoS 身份）。CoS 未创建时沿用 legacy Boss 成员校验与路由语义，office 非成员仍被拒，不把 Boss 消息投给 office 里的 Niuma。
- **Boss 页面上下文**：Boss 消息可带 `viewId`/`viewUrl`（Lead/Team 等所有消息入口先校验，非法上下文 `BAD_ARG` 不落库）。`viewId` 仅内部保存不序列化；`viewUrl` 只保留在 Boss 侧消息视图（列表/POST 响应/SSE）供页面展示 site 变化记录，不随消息送达任何 agent；所有 agent（含 CoS）的消息视图、投递信封与重放一律剥离/不带 `viewUrl`（连同 `viewId`），Leader/Niuma 另剥离 `bossAuthored`，团队与 CoS 都看不到聊天记录里的 site 变化。CoS 只能通过 `page_router action=current` 看 Boss 当前 site，需要知道 Boss 当前页时（如 Boss 说「这个」「当前页」）先调 `action=current` 确认再按需 `push`/`replace`；跨项目先确认/解析项目或 issue 再行动。
- **CoS 首次设置 kickoff**：Boss 首次将 `onboarding.completed` 从 false 设为 true 且 CoS 已存在、设置保存成功后，Hub 用持久 `meta` 标记只向 CoS 投递一次 system 提醒，让 CoS 先开口向 Boss 打招呼并了解想做什么（Hub 只发「首次设置完成」事件；开聊、已有项目先自己了解并提 Track 分法和 Playbook 初稿等流程写在 CoS 的 `chat-requirements` / `kickoff-project` skill，不硬编码在 Go 代码里）；不写假 Boss/CoS 消息行；重复/并发/重启不重复，投递失败或 CoS 未启动不影响设置保存。

**项目类权限（代码 as-built；固定提示词/skill 文案见下文）**：

| 能力 | CoS | Leader | Niuma | Boss（HTTP） |
|---|---|---|---|---|
| 项目 | `project_create`/`project_update`；`project_read`/`project_list` | 只读 | 只读 | `POST/PATCH /api/v1/projects...`、`GET` 读 |
| Playbook / Track | 读；`playbook_update` | 读 | 读 | `GET/PUT /api/v1/projects/{id}/playbook`；Track 由 `## Track` 解析 |
| issue | `issue_create`（默认 draft；可设 draft/discussing/ready/cancelled）；`issue_update` 可改全部字段（含 owner/status/archived） | `issue_update` **仅自己负责 issue 的 `frame`**；带其他已知字段或别名整单拒绝 | 不可改 | `POST /api/v1/projects/{id}/issues`（可设 draft/discussing/ready/cancelled）、`PATCH /api/v1/issues/{id}`、`cancel`、`reopen`（→ ready） |
| issue owner | `issue_owner`（`claim`/`transfer`/`release`，可改任意 issue，不受 in-flight 限制）；也可经 `issue_update` 改 owner | 不可改 | 不可改 | `POST /api/v1/issues/{id}/owner` 显式覆盖：必填 `reason`/`scope`，写审计，不发放绕过 token |
| task | 任意 issue 下的任务创建/更新/指派/状态/备注；不受旧 in-flight 守卫 | 仅自己负责 issue 下的任务；非 owner 直接拒绝（in-flight 时受守卫拦截） | 仅自己负责任务的 `status`/`branch`/`mrUrl`，以及 `task_status`/`task_note`（不能把 status 设 `done`/`cancelled`；`done` 走 Handback 请求卡等 Leader 批准，取消由 Leader/CoS 做）；不可创建/指派 | 查询、stale、对账路由 |
| 项目白板 `.board.jsonl` | `board_read`/`board_edit` | `board_read`/`board_edit` | 只读（不可 `board_edit`） | `GET /api/v1/projects/{id}/board`、`POST /api/v1/projects/{id}/board/ops` |
| 项目知识 | `kb_*`（读/写/删/索引）、`knowledge_*` | `kb_*`（写/删/索引）、`knowledge_*`（project/boss 根） | 项目知识可读；boss 根不可读写；agent 根仅自己的；任何知识工具不可写/删 `*.board.jsonl`；project 根写/append 仅 `.md`/`.markdown` | `GET .../knowledge/tree`、`GET .../knowledge/file`、`PUT .../knowledge/file`（仅 `.md`/`.markdown` ≤256KB，拒绝 `.board.jsonl`） |
| Agent 私有知识 | `knowledge_*` 仅自己的 agent 根（不能读他人） | 同 CoS | 同 CoS | `GET /api/v1/agents/{id}/knowledge/tree`、`GET .../file?path=`、`GET .../search?q=`（Boss-only、只读、可看任意 Agent）；UI 入口：设置页 → 数据与关于 → 私有知识 |
| Agent runtime 管理 | `agent_list`/`agent_get` 查看（默认排除 cos；`agent_get` 可看 cos），`agent_update`、`agent_start`/`agent_stop`、`agent_delete`（归档），新增 `agent_restart`/`agent_continue`/`agent_reset_session`（均仅 CoS；新工具不能操作 cos；对 Niuma 仅作全局兜底） | 只能操作自己名下 Niuma：`worker_list`/`worker_spawn`/`worker_config`（含 `provider`/`projectId`/`inherit`）/`worker_stop`，新增 `worker_start`/`worker_restart`/`worker_continue`/`worker_reset_session`/`worker_archive` | 不可调用（`worker_*` 为 leader 专用；`agent_*` 仅 cos，均拒绝） | `POST /api/v1/agents/{id}/start|stop|restart|retry|reset-session`（`restart` 可选 body `{"when":"now"|"idle"}`；`when=idle` 为“等它空下来再重启”，仅 Boss HTTP）、`PATCH /api/v1/agents/{id}/config`、`DELETE /api/v1/agents/{id}`（归档；不能删 cos）；可管理包括 cos 在内的全部 agent |
| Watchdog（定时/超时/回调提醒） | `watchdog_create`/`watchdog_list`/`watchdog_update`/`watchdog_cancel`（任意目标、任意 watchdog） | 可给自己或名下 Niuma 建；`watchdog_update`/`watchdog_cancel` 仅自己创建的；`watchdog_list` 看自己创建或指向自己的 | 不可写；`watchdog_list` 只看指向自己的 | `GET/POST /api/v1/watchdogs`、`PATCH/DELETE /api/v1/watchdogs/{id}`、`POST /api/v1/watchdogs/{id}/callback`（secret） |
| Token 用量 | `token_usage`（任意 agent；省略 `agentId` 返回所有有记录 agent，含名称） | `token_usage`（自己或名下 Niuma；省略=自己；其他人 `FORBIDDEN`） | `token_usage`（只能查自己；省略=自己；其他人 `FORBIDDEN`） | — |

- **Agent runtime 管理（manager runtime）语义**：管理链为 Niuma→Leader→CoS→Boss；runtime 只负责瞬时重试，管理者动作显式、写审计、不自动重放旧消息。CoS 的 `agent_*` 保留全局管理兜底，新增的 `agent_restart`/`agent_continue`/`agent_reset_session` 不能操作 cos；Leader 的 `worker_*` 严格只能操作自己名下 Niuma（跨 Leader 目标 `FORBIDDEN`，非 Niuma 目标 `NOT_FOUND`）。状态语义：`start` 对 idle/running 幂等返回，`created`/`stopped`/`starting`/`stalled` 走启动（`stalled` 用同一 session 重新拉起），`error` 先 stop 再按最新配置恢复；`restart` 停止后按最新配置/模型重启，runtime 不变时保留同一 session、runtime 改变后用新 session；`reset_session` 运行中 stop→清 session→start，未运行只清 session（不删知识/历史）；`continue` 对 `error`/`stopped`/`created` 先按最新配置恢复运行、对 `idle` 直接发送系统继续提示（可带 ≤1000 字 `note`），`running`/`starting`/`stalled` 返回 `CONFLICT`（需等待或先 stop/restart），恢复失败不发送提示；continue 始终不重放旧消息；`start`/`restart`/`continue`/`reset_session` 对 `archived` 一律 `CONFLICT`。`max_niuma` 只统计占运行槽的 Niuma（`starting`/`idle`/`running`/`stalled`；`created`/`stopped`/`error`/`archived` 不占槽），创建/启动的名额校验与状态变更在同一 immediate 事务内原子完成（并发 `worker_spawn`/启动不会超限），超额返回 `CONFLICT` 且不残留 agent/文件；创建后 `writeAgentFile` 或启动前校验失败会回滚已建的 agent/config/token/站点/房间成员（含本次新建的办公室）与 token 文件，`worker.spawn` 只在启动成功后记成功审计（失败记 `result:"failed"`）。显式 stop 失败（节点离线/ack 超时等）返回错误且保持原状态、不写 `stopped`（已停止/未运行的幂等错误按成功处理）；归档为 best-effort stop + 撤销 token + 条件归档，`archived` 为终态；隐式 auto-wake 与显式生命周期动作共用 per-agent 锁，`stalled` 只在收到运行时确认后收敛 `idle`。`worker_list`/`agent_get` 的 agent 视图带 `lastError`/`lastErrorKind`/`lastErrorCode`/`lastErrorAt`（compact 视图 `lastError` 截断到前 100 rune + `…`，保留 kind/code/at 以维持 1KB 内联）。新工具严格解码参数（未知字段 `BAD_ARG`）；`room_say` 同样严格解码（未知顶层/消息字段 `BAD_ARG`+hint，`room` 兼容 `roomId`、`replyTo` 兼容 `reply_to`，content 类型错误给出数组示例且不泄漏 Go 类型名）；`worker_config`/`agent_update`/`PATCH /api/v1/agents/{id}/config` 的配置补丁同样严格解码（未知配置键/权限开关 `BAD_ARG`，`permissions` 为 camelCase 键对象且按开关深合并/缺失开关保留/`null` 删除单个开关/UI 别名写入时归一化，`worker_config` 支持扁平 `permissions`，`config` 嵌套对象按 merge patch 合并；工具参数 `projectId`/`inherit` 写入配置 `defaultProjectId`/`inheritLeaderConfig`，与 `worker_spawn`/`agent_create` 一致；`worker_spawn.prompt` 可选（空则回退 `niuma-default` 人格）；`language`（zh|en）仅写入 `AG_AGENT_LANGUAGE` 环境变量作为提示，不翻译内置提示词/skill/工具描述（均为中文）；旧持久化配置中的别名读取时兼容归一化、未知旧字段保留不丢）；同一 agent 的显式生命周期动作按 agent 串行，状态写回条件化（archived/stopped 不被迟到的 start 完成或失败覆盖）。`worker_config` / `agent_update` / 配置回滚 `BossConfigRollback` 切 runtime（按继承后的有效 runtime 判断）时事务内清空 session 并 ForgetSession；配置回滚快照 model 为空时保留当前 `agents.model`；open error episode 下有效 runtime/model 改动（含回滚）记录 `switch_model` attempt。每次显式 `continue` 都发送一条新的继续提示并写一条审计（不做隐式去重），且始终不重放旧消息。**等它空下来再重启（deferred restart）**：Boss `POST /api/v1/agents/{id}/restart` 可带 `{"when":"idle"}`（无 body/`{}`/`{"when":"now"}` 仍为立即重启，非法值 `BAD_ARG`）。agent 在 `starting`/`running`/`stalled` 时只持久化 pending（`agents.restart_pending`，响应 `agent.restartPending:true`，重复请求幂等，写 `agent.restart_scheduled` 审计），不打断当前回合；`idle`/`stopped`/`error`/`created` 无在途回合时立即 stop→start；archived 返回 `CONFLICT`。pending 在进入 `idle` 时自动执行一次 stop→start（最新配置；`agent.restart` 审计 actor=`system`、`trigger:when_idle`），重复 `turn.finished`/idle 事件不会重复触发；随 Hub 重启保留（idle 在启动或节点 hello 收敛后执行，运行中待下次 idle）。手动 `stop`/归档/节点 revoke、`restart`/`reset_session`/进入 Spawn 的显式 start 清除 pending；自动执行前先消费 pending，失败记 `agent.restart` result=failed 与 `lastError`/error，不自动重试。审计 action：`agent.start`、`agent.restart`、`agent.restart_scheduled`、`agent.continue`（含成功/失败 `result`）、`agent.reset_session`、`agent.delete`（`worker_archive`/`agent_delete` 归档）；CoS 调用自动带 `delegated_by=boss`。错误 episode 记录恢复动作 `continue`（成功写 `recovered_at`）。
- **Token 用量观测（只统计 token，不统计金额/cost）**：`token_usage` 只读返回 `{agents:[{agentId,name,input,output,reasoning,cacheRead,cacheWrite,updatedAt}]}`（按 agent 累计所有回合，不按 turn/时间拆分；单查与全量同形，都是 agents 数组；无记录返回 0 值且 `updatedAt` 为空，零值只表示尚未记录到用量）。CoS 省略 `agentId` 列出所有有记录 agent，传任意存在 agent 可查；Leader 可查自己或名下 Niuma；Niuma 只能查自己；其他人 `FORBIDDEN`。Hub 在 `turn.finished` 时把每回合 token 用量写入 turn end record 的 `usage` 并累计到 SQLite `agent_token_usage`（重启保留）；OpenCode 由 session 累计 tokens 换算每回合 delta；Claude 直接取 stream-json `result.usage`（`cache_read_input_tokens`/`cache_creation_input_tokens` 映射为 cacheRead/cacheWrite，忽略 `total_cost_usd`）；Codex 由 app-server `thread/tokenUsage/updated` 的 thread 累计 tokens 按持久化基线换算每回合 delta（`inputTokens` 扣除 `cachedInputTokens` 作为 input，cached 映射为 cacheRead）；Pi 汇总回合内各 `turn_end` 的 message/toolResults `usage`；DSH 汇总回合内各 `assistant/message` 的 step `usage`；无 usage 的回合不计数（不伪造）。**不统计、不展示任何金额/cost。**
- **页面路由**：MCP `page_router` 仅 CoS 可调用（其他角色 `TOOL_FORBIDDEN`），与 [architecture.md](architecture.md) 的 Boss 当前窗口说明一致；Boss 页面上下文不随消息送达，CoS 先 `action=current` 确认 Boss 当前页再 `push`/`replace`（跨项目先确认/解析项目或 issue）。
- **读与校验**：`project_*` 读、`playbook_read`、`issue_list`/`issue_read`、`task_read`/`task_list`/`task_search`（跨 issue 任务查询）、`board_read`、`hub_search`（聊天记录、知识文档、issue 与 task）任意角色可读（`work_overview` 仅 CoS）。所有项目引用必须存在：issue 的 `waitingOnIssueId` 必须是同项目已有 issue 且不能是自己；issue `track` 必须为空或 Playbook `## Track` 中已有的 Track；task `dependsOn` 必须是同项目已有任务 id、不可重复，更新时不可依赖自己；显式 issue owner 必须是存在、在职且未归档的 Leader；显式 task owner 必须是可运行的 Niuma（`starting`/`idle`/`running`/`stalled`）或（`task_assign`/`task_update` 时）调用者自己：非 Niuma 角色（Leader/CoS）直接 `FORBIDDEN`；不存在/不可运行则拒绝并审计 `task.assign.rejected`，不自动启动/改派。工作类 MCP 工具严格解码参数，未知字段/别名整单 `BAD_ARG`。`task_read` 默认只返回 Playbook 元信息（`playbookInfo`，`playbook` 为空串），整篇用 `playbook_read` 读取或显式传 `includePlaybook=true`；使用 8KB/100 行内联预算，保证 Brief 等任务内容直接可读。
- **issue 状态与流转**：生命周期 `draft（草稿）→ discussing（需求讨论/定稿中）→ ready（定稿待做）→ in_progress（真的在做）→ accepted（已完成）/ cancelled（已取消）`；`archived` 是横切标记（只有 `accepted`/`cancelled` 可归档），不是生命周期状态。**流转由人 / CoS / Leader 明确确认**（`issue_update`）；系统只建议、不自动翻（有 task 开工只提示 `in_progress`，task 全部完成只提示发 Final Rollup）。进入/退出：`draft` = issue_create 默认或退回重聊；`discussing` = 需求 / Frame 还在讨论；`ready` = Frame 定稿可排期；`in_progress` = 已开工（有 `in_progress`/`done` task 或已开分支 / MR）；`accepted` 只能经 Final Rollup `issue.complete` 裁决；`cancelled` 由 `issue_update` 取消。**谁能改**：CoS 可改全部字段（含 status）；Leader 只能改自己负责 issue 的 `frame`（不能改 status）；Niuma 不可改；Boss HTTP 可显式取消 / 重开。`issue_create` 默认 `draft`（Boss HTTP 可设 `draft`/`discussing`/`ready`/`cancelled`；MCP `issue_create` 恒为 draft）；`issue_update` 的 status 枚举 = `draft`/`discussing`/`ready`/`in_progress`/`cancelled`；允许 `draft`/`discussing`/`ready`/`in_progress` 之间前进或退回，任一活跃态 → `cancelled`，`accepted`/`cancelled` 可重开（Boss 重开 → `ready`；从 `accepted`/`closed` 重开递增 `acceptanceRound`）；`accepted` 不能直接设。Proposal 批准后新建的 issue 进 `draft`。`issue_list` 的 status 过滤枚举 = `draft`/`discussing`/`ready`/`in_progress`/`accepted`/`cancelled`；`work_overview` 计数：`draft`/`discussing`/`ready` → Todo，`in_progress` → InProgress，`accepted` → Done，`cancelled` → Cancelled。
- **旧状态迁移与兼容**：`Store.MigrateIssueStatuses` 在启动路径跑一次（幂等；有行移动时写 `issue.status.migrate` 审计并打日志报告）：`draft` 不变；`open` 有 `in_progress`/`done` task 或 task branch/mrUrl → `in_progress`，有 Frame 未开工 → `ready`，无 Frame → `discussing`；legacy `accepting`/`rejected` → `in_progress`；`closed` → `accepted`。读边界 `DisplayIssueStatus` 保留旧映射：`accepting`/`rejected` → `in_progress`、`closed` → `accepted`、`open` → `discussing`。
- **项目位置、Playbook 与知识路径**：项目位置可为空（仅元数据）、repo（`repoUrl`/`defaultBranch`）或机器目录（`nodeId`+`directory` 必须成对，node 必须存在），repo 与机器目录互斥；新建项目自动写入六节起步 Playbook（Track/Frame/Brief/Handback/Rollup/Proposal），旧空 Playbook 读取回退起步稿但不落库。白板与知识路径必须相对、不得绝对路径/`..`/反斜杠/NUL/符号链接；知识路径入口统一规范化（`./x`、`dir//x` 折叠为规范相对路径）并作为磁盘/审计/FTS/返回的唯一 key；项目知识根固定为 `<data>/projects/<projectId>/knowledge`，校验 canonical 项目段与真实目录 containment。项目知识写入口（`kb_write`、root=project 的 `knowledge_write`/`knowledge_append`）只允许 `.md`/`.markdown`（其他扩展名 `BAD_ARG`），写与 append 原子落盘、append 按文件串行读改写（并发不丢更新），工具返回不含 `absPath`。`*.board.jsonl` 只能经 `board_edit` 或 Boss 白板 API 修改：`kb_write`/`kb_delete`/`knowledge_write`/`knowledge_append`/`knowledge_delete` 与 Boss `PUT .../knowledge/file` 都显式拒绝（`BAD_ARG` 提示 `board_edit`，Boss PUT 另提示 `/projects/{id}/board/ops`），且无文件/FTS/审计副作用。
- **通知**：Boss 的项目或 Playbook 写入通知 CoS `work.changed`；Boss 创建/更新/取消/重开/覆盖 owner 的 issue 通知 CoS 与当前负责人（带 `issueId`/`number`/`title`/`status`/`url` 等）；Boss 白板写入通知 CoS；Boss 普通知识 PUT 不发 CoS notice。CoS/Leader 的工具写入及被拒绝/无变化的调用不产生 `work.changed` 通知。`agent.error` 通知收件人不变（Niuma 错误→Leader+CoS，Leader 错误→CoS），hint 按收件人角色只保留事件事实 + 简短引用（按管理链确认归属——Leader 负责 / 已通知其 Leader / 按管理链；并按自己可用的 role prompt/skill 处理），不再展开工具名和恢复步骤（原「Niuma→Leader 用 worker_*、Niuma→CoS 通知其 Leader、Leader→CoS 用 agent_*」等步骤收口到 role prompt/skill）。`delivery.failed` hint 只保留「消息未丢弃、平台不自动重启/改派/重放」等事件事实 + 简短引用（按管理链和对应 skill）。完整恢复步骤（权限、工具名、不越级规则）在 role prompt/skill：Leader 看 `prompts/leader.md` + `skills/lead-niuma.md`，CoS 看 `prompts/cos.md` + `skills/talk-to-leaders.md`，共同规则见 `prompts/common.md`。`reminderText`/`unrepliedRetryText`（`turns.go`）与 `agentContinueReminderText`（`manager_runtime.go`）保留为 runtime 层机械提醒，不是恢复流程，不改写。notice 的 payload hint 与结构化字段对 Agent 可见：`notice_list` 的 `system` 展示行并入 hint 与 `issueId`/`url`/`projectId`/`deliveryId`/`agentId` 标识，同顺序的 `systemNotices` 返回结构化项（`kind`/`message`/`hint` 及 payload 实际字段，`agent.error` 的 payload `kind` 保留为 `errorKind`）；idle push 文本使用同一展示行。审计写长度/预览（Frame/Brief/Playbook），不存全文；`board.updated`/`knowledge.updated`/`issue.updated`/`task.updated`/`playbook.updated` 事件见 [architecture.md](architecture.md)。watchdog 触发写 Notice kind `watchdog.fired` 并走 `enqueueNotices` 唤醒目标（见「Watchdog / 定时提醒」段）。
- **请求、裁决与角色边界**：`handback` 由 Niuma 在 office 房间发给负责 Leader，`final_rollup`/`proposal` 由 Leader 在 Leader 房间发给 CoS；请求卡在发送时（`room_say`）即按批准/投影同一套规则校验目标字段、归属与状态（`handback` 的 `taskId` 须归作者且 task 为 `in_progress`/`blocked`、issue 未取消/归档；`final_rollup` 的 `issueIds` 须非空、同项目、归作者且未取消/归档/已完成、消息内无重叠目标；`proposal` 的 `title`/`background`/`desiredResult` 必填限长且 `projectId` 显式存在或可从作者 issue 推断），不通过返回 `BAD_ARG`/`CONFLICT`/`NOT_FOUND` 与可执行 hint，整批拒绝且不写消息/事件/投递/通知；裁决只能由请求接收方或 Boss 做出，拒绝须在同一条消息带文字理由，同一请求只接受第一次裁决（重复 `CONFLICT`）。请求可撤回（`withdrawn`，卡片显示「不用批了」）：issue 取消/归档时自动撤回指向它的 `final_rollup` 和其 task 的 `handback`，task 取消时自动撤回指向它的 `handback`；`proposal` 不受影响，已批准/已拒绝不覆盖，重复取消幂等，撤回后发 `message.updated`；提交者也可在裁决前用 `request_withdraw` 工具撤回自己的 pending handback（替换 = 重发一张同 task 的 handback 卡）。同 task 出现新 handback、task 置 done 或改派 owner 时，同 task 其余未裁决 handback 自动 `superseded`（卡片显示「已关闭」），不再遗留多张 pending 卡。`work_overview` 仅 CoS 可读，汇总所有有效待裁 `final_rollup`/`proposal`、无 owner 的 `draft` issue，以及 `pendingHandbacks`（按 task/issue 归组，含提交者、`ageSeconds`/`age`、`stale`>24h）；`task_read`/`issue_read` 的任务带 `pendingHandback` 显示待审批。CoS 可用 `pending_requests` 工具（或 Boss HTTP `GET /api/v1/pending-requests`，与 Dashboard「当前待审批」同源）统一查三类未裁决请求（handback/final_rollup/proposal：kind、目标、发起人、createdAt+age+stale、status、link），可按 kind/issueId/projectId/authorId/staleOnly/limit 过滤（最旧在前）；只返回可执行卡（目标 task done/cancelled 或 issue accepted/cancelled 的不返回）。另有统一 `attention` 工具 / `GET /api/v1/attention`（仅 CoS / Boss，只读）：class=approval 直接用上面同一 `PendingRequests` 读源（同字段），class=anomaly 用 work_overview 的异常 kinds（agent_error/agent_stalled/task_stale/idle_in_progress/stale_issue/stale_task）；可按 class/kind/projectId 过滤。`worker_*` 仅 Leader；`agent_*` 管理面仍仅 CoS；旧会议/旧验收工具、路由、页面与验收卡已删除。

**issue 归属与 in-flight 保护（代码 as-built）**：`inFlight` **仅**当 issue 至少有一个 `in_progress` 任务时为 true；`ownerRunning`（owner 运行状态）只作展示/审计信息，不参与 in-flight 判定、不触发守卫、不锁归属。`issue_owner` 仅 CoS 可调用（Leader/Niuma `TOOL_FORBIDDEN`）：`claim`/`transfer` 目标必须是存在、在职且未归档的 Leader，`release` 目标为空；目标是当前 owner 时幂等 no-op（不改 `updatedAt`、不写审计）；成功写归属审计（`issue.claim`/`issue.transfer`/`issue.release`）。CoS 也可用 `issue_update` 改 owner。Boss 仅通过 `POST /api/v1/issues/{id}/owner` 显式覆盖（必填 `reason`/`scope`，写 `issue.owner.override` 审计，SSE `issue.updated action:"owner"`，不发放绕过 token）；`GET /api/v1/issues/{id}/owner/audits` 可读归属审计。**in-flight 守卫**只拦非 owner Leader：当 owner 是另一位 `active` Leader 且 `inFlight=true` 时，非 owner Leader 对 `task_create`/`task_assign`/`task_update`/`task_status`/`task_note` 及该 issue 的修改会被 `FORBIDDEN`（错误给出 owner/负责人状态与可执行提示），CoS 不受限；owner 本人及其 task-owning Niuma 仍可工作；无主或旧 owner（`left`/`archived`）不触发守卫；项目白板写入不属于该守卫，按白板权限单独判定（白板写入也不会因 in-flight 被拦）。

固定 L0 的协作词汇（[glossary.md](glossary.md)）：**Frame / Brief / Swarm / Handback / Rollup / Playbook**。其中 `Swarm` 是 leader 的并行打法（不是平台工具/对象），`Rollup` 默认是**按任务逐项状态**的持续汇报（验收 Rollup 是冻结快照的另一件产物），`Handback` 是 niuma 交付回复（替代旧称 Report）。术语表固定嵌入 L0，不是 skill。

### Issue 关联文档

- **模型**：`IssueRelatedDoc` JSON `{issueId, path, title, addedBy, addedAt, sortOrder, available, missing?}`；`path` 是 issue 所在项目知识库的相对路径；`available` / `missing` 是读路径派生（不持久化）。`GET /api/v1/issues/{id}` 的 `IssueDetail.relatedDocs` 非 nil。
- **存储**：sqlite 表 `issue_related_docs`（PK `(issue_id, path)` 去重，索引 `(issue_id, sort_order, added_at)`，FK `issues(id)`），migration **v104**。同 issue + 同 path 幂等：add/remove 重复调用不报错、不改已有行。
- **MCP 工具**：
  - `issue_docs_list {issueId}`（任意角色可读）→ `{issueId, docs:[IssueRelatedDoc]}`（按 `sort_order, added_at, path` 排序）；按查看者读权限过滤（无权限条目不返回、不泄露标题）；原文档已删 → `missing:true, available:false` 且 `title` 置空只留 path。
  - `issue_docs_add {issueId, path, title?, sortOrder?}` → `{issueId, doc, added}`：CoS 任意 issue；Leader 仅自己负责的 issue；Boss（HTTP）可；Niuma 只读（`FORBIDDEN`）。`path` 必须是该 issue 所在项目知识库存在且调用者可读的相对路径；URL/外链、绝对路径、`..` 拒绝为 `BAD_ARG`；`title` 默认文件名（≤300 runes）。同 `(issueId, path)` 幂等（`added:false`、不改旧行、不写审计）；成功写审计 `issue.doc.add`。
  - `issue_docs_remove {issueId, path}` → `{issueId, path, removed}`：同写权限；幂等（`removed:false` 不写审计）；成功写审计 `issue.doc.remove`。
- **HTTP（Boss token）**：`GET /api/v1/issues/{id}/docs` → `{issueId, docs}`；`POST /api/v1/issues/{id}/docs` body `{path, title?, sortOrder?}` → `{issueId, doc, added}`；`DELETE /api/v1/issues/{id}/docs?path=<urlencoded>` → `{issueId, path, removed}`（缺 path `BAD_ARG`）；`GET /api/v1/issues/{id}` 的 `IssueDetail` 带 `relatedDocs`。
- **权限与审计**：读任意角色（按项目知识库读权限过滤）；写 CoS / 负责 Leader / Boss；审计 target=issueId，detail 含 `issueId`/`path`（add 另带 `title`/`sortOrder`）。

### Task 派工锚点

- **字段**：`shared.Task` 有可空锚点 `threadRootId` / `dispatchMessageId` / `dispatchRoomId`（旧 task 为空/`null`；DB 迁移 v103 给 `tasks` 加这三列，旧行 NULL）。读路径另派生 `handbackReplyHint`（有锚点时 = `room_say reply_to=<threadRootId>`，无锚点为空）与 `anchorNote`（`task_read` 返回：有锚点写明回复入口；无锚点明确写「无派工锚点（旧 task）…不阻塞」）。
- **自动建锚点**：`task_create` 带 `ownerAgentId`（直接指派给可运行的 Niuma）时，在该 Niuma 的 office 房间（该 leader 的共享团队房间）插一条派工消息作 **thread 根**并写回三字段：作者是发起方（Leader/CoS），`mentions` 含 owner，内容含 taskId、标题、issue 编号与标题、负责人、`task_read` 指针与 `reply_to=<threadRootId>`；无 owner（backlog）不发消息、锚点留空。
- **task_assign**：无锚点的 task 指派给 Niuma → 发「派工」消息并写回锚点；改派给另一位 Niuma → 在**新 owner 的 office 房间**发「改派」消息（含原负责人）并更新锚点（新 thread 根：改派可能跨 Leader/房间）；同一 owner 且已有锚点 → 幂等不重发；置空 owner 或非 Niuma owner → 不发消息、保留原锚点。
- **Niuma 怎么回**：回复、讨论与 Handback 用 `room_say` 的 `reply_to=<threadRootId>`（`task_read` 的 `handbackReplyHint` 就是这一串）；`task_read` / `task_list` 都返回锚点字段。旧 task 无锚点不阻塞：照常读、照常在可见 thread/office 房间交 Handback。
- **消息管线**：派工/改派消息在 task 写入事务内 `InsertMessage` + `UpdateTask`，提交后发布 `message.created` 并走既有 office 路由/投递/通知管线 fanout；它是自动副作用，不走 `room_say` 的成员/追平 gate（CoS 不是 office 成员也能建锚点）。

### Watchdog / 定时提醒

Hub 通用的定时 / 超时 / 回调提醒（`shared.Watchdog`，schema v105 表 `watchdogs`）。它只负责**提醒并唤醒**目标 Agent（写 `Notice` kind `watchdog.fired` + 走 delivery），不做自动 continue / retry / 改派；Hub 不认识 GitHub / git，不存 GitHub token、不调 GitHub API——CI / 发布等外部系统只是普通的 callback 调用方。

- **触发源**（每个 watchdog 一种 `trigger`；省略时按字段推断：有 `afterSeconds`→`deadline`；有 `cron`/`at`→`schedule`；否则 `callback`）：
  - `schedule`：5 字段 UTC cron（`minute hour day-of-month month day-of-week`；支持 `*`、数字、`a-b`、`*/k`、`a-b/k`、逗号列表；dow 0–6，7 视为周日；dom 与 dow 同时受限时按标准 crontab「或」语义），或一次性 `at`（RFC3339）。
  - `deadline`：创建后 `afterSeconds` 秒（或 `at`）到点触发一次后停用；到点前取消 / 改期 / 暂停则不触发。
  - `callback`：外部系统 `POST /api/v1/watchdogs/{id}/callback`，用 per-watchdog secret（header `X-Watchdog-Secret` 或 `?secret=`；secret 只在创建响应返回一次，库里只存 hash）；body ≤4KB 文本/JSON。未知 id / 非 callback → 404；错 secret → 401；body 超 4KB → 413；watchdog 非 active → 409；每 watchdog 60 次/分钟限流 → 429（带 `Retry-After`）；带 `Idempotency-Key` 10 分钟内重复请求返回 `{watchdogId, fired:false}` 不重复触发。触发后仍保持 active（可多次回调）。
- **状态**：`active` / `paused` / `expired` / `cancelled`；只有 `active` 才 fire，过期（`expiresAt`）或终态不 fire；同一到期点只 fire 一次（store 用条件 UPDATE 原子 claim，并发 / 重启下不重复）。
- **fire 动作**：写 `Notice`（kind `watchdog.fired`，payload `watchdogId`/`name`/`trigger`/`message`/`fireCount`/`targetId`/`at`，callback 触发可带截断的 `summary`），调用 `dispatcher.enqueueNotices(targetAgentId)` 走既有 delivery／通知管线（idle 的目标 Agent 会被唤醒）；写审计 `watchdog.fire`（actor=system）。**不**自动 continue / retry / 改派。
- **调度**：`App.Start` 起 `watchdogLoop`（ticker，默认 5s），只在 Hub 进程内跑；单测用确定性的 `runWatchdogTick(ctx, now)`。
- **工具**：`watchdog_create` / `watchdog_list` / `watchdog_update` / `watchdog_cancel`（严格解码，未知字段 `BAD_ARG`）。`watchdog_create` 返回 `{watchdog, callbackUrl?, secret?}`（callback 类才带 secret，仅此一次）；`watchdog_update` 可改 `name`/`message`/`cron`/`at`/`afterSeconds`/`expiresAt` 或 `paused`（true 暂停、false 恢复），改 schedule/at/afterSeconds 会重算 `nextFireAt`；`watchdog_cancel` 幂等。
- **权限**：CoS（与 Boss）可管任意 watchdog；Leader 可给自己或自己名下 Niuma 建，`watchdog_update`/`watchdog_cancel` 仅限自己创建的；Niuma 不可写。列表：CoS 看全部；Leader 看自己创建或指向自己的；Niuma 只看指向自己的；任何列表都不返回 secret / hash。写操作写审计 `watchdog.create`/`watchdog.update`/`watchdog.cancel`（cancel 幂等重复不再写）。
- **Boss HTTP**：`GET /api/v1/watchdogs`（可选 `?targetAgentId=`）、`POST /api/v1/watchdogs`、`PATCH /api/v1/watchdogs/{id}`、`DELETE /api/v1/watchdogs/{id}`（均 `requireBoss`，语义同工具）；回调端点 `POST /api/v1/watchdogs/{id}/callback` 不走 boss token，只走 per-watchdog secret。
- **字段**：`id`、`name`、`createdBy`、`targetAgentId`、`trigger`、`schedule`、`at`、`afterSeconds`、`message`（≤2000 runes）、`status`、`expiresAt`、`nextFireAt`、`lastFiredAt`、`fireCount`、`callbackSecretHash`（只读路径不序列化）、读路径派生 `callbackUrl`、`createdAt`、`updatedAt`。

### Patrol / 自动巡检

Hub 内建的**自动巡检**（默认开启）：`App.Start` 起 `patrolLoop`，每 `patrol.interval_seconds`（默认 300s）跑一次 tick，**每 tick 重读 `config.toml`**（`settings_update` 或 `PATCH /api/v1/settings` 改完下一 tick 生效，不需重启）。它检查 Hub 已有状态（issue / task / agent / pending request / notice / release run），**只在命中规则时**按管理链给目标写 1 条 `Notice`（kind **`patrol.reminder`**）唤醒目标并写审计 **`patrol.remind`**（target 为去重 key，detail 含 `rule`/`targetAgentId`/`notifyCount`/`message`）；无命中时完全安静（不写 notice / 审计 / state）。**不**自动 continue / retry / 改派 / 重启，**不**写房间消息，**不**提醒 Boss，**不**读 GitHub / git。

**默认规则**（阈值全部可配）：

| rule | 命中条件 | 默认阈值 | 提醒对象 |
|---|---|---|---|
| `ready_unclaimed` | issue 状态 `ready`（未归档）且没有任何 task，`updatedAt` 超阈值 | 30m | 无 owner → CoS；有 owner → 该 Leader |
| `task_idle` | task `in_progress`、owner 是 `idle`，`updatedAt` 超阈值 | 15m | owner 是 Niuma → 它的 Leader；owner 是 Leader → CoS |
| `task_stale` | task `in_progress`/`blocked`，`updatedAt` 超阈值 | 2h | 同上 |
| `pending_overdue` | 未裁决 handback / final_rollup / proposal，`createdAt` 超阈值 | 30m | handback → issue owner Leader；final_rollup / proposal → CoS |
| `agent_unrecovered` | agent `error`/`stalled`，自 `lastErrorAt`（无则 `updatedAt`）超阈值 | 10m | Niuma → 它的 Leader；Leader → CoS |
| `notice_backlog` | 该 agent 的 pending 系统 notice ≥ N 条且最旧一条超阈值（**不含 `patrol.reminder`**） | 5 条 / 30m | 该 agent 自己 |
| `release_stalled` | `patrol_runs` 里 run `running` 超阈值；或 run `failed`（failed 只提醒一次） | 30m | CoS |

- **管理链兜底**：要提醒的 Leader 自身不可用（不是 starting/idle/running，或已归档/缺失）→ 改提醒 CoS；CoS 自身不被提醒；找不到目标就不发。
- **合并**：同一 tick 同一目标的多条 finding 合并成 **1 条** notice（message 列前 3 条 + `count` 总数）。
- **去重 / 冷却**：key = `<rule>:<subjectId>`；同一 key 在 `cooldown_seconds`（默认 3600s）内不重复提醒；finding 消失（问题解决）→ 对应 state 删掉，复发可再提醒。
- **静默窗口**：`quiet_window = "HH:MM-HH:MM"`（本地时间，支持跨午夜如 `23:00-08:00`，空字符串 = 关闭）；窗口内不发提醒，state 不动。
- **同一 task 只出一条 finding**：能命中 `task_idle` 就出 `task_idle`，否则 `task_stale`。
- **存储**（schema v109）：`patrol_state`（去重/冷却状态，一行一个活跃 finding：`key` PK、`rule`、`subject_id`、`target_agent_id`、`first_seen_at`、`last_notified_at`、`notify_count`、`updated_at`，索引 `(target_agent_id)`）与 `patrol_runs`（release/verify 运行登记：`id` PK、`kind`、`name`、`status` `running`/`passed`/`failed`、`note`、`url`、`started_at`、`updated_at`、`finished_at`，索引 `(status, started_at)`）。

**配置 `[patrol]` 与怎么关**（`config.toml`，默认值）：

```toml
[patrol]
enabled = true
interval_seconds = 300
cooldown_seconds = 3600
quiet_window = ""
ready_after_seconds = 1800
task_idle_after_seconds = 900
task_stale_after_seconds = 7200
pending_after_seconds = 1800
agent_after_seconds = 600
notice_backlog_count = 5
notice_backlog_after_seconds = 1800
release_after_seconds = 1800
```

- **怎么关**：`config.toml` 里 `[patrol] enabled = false`（或 `settings_update` / `PATCH /api/v1/settings` 传 `{"patrol":{"enabled":false}}`）→ 下一 tick 起不再巡检；改回 `true` 恢复。阈值 / 间隔 / 冷却 / 静默窗口同法调整；`Validate` 要求 interval 与各 `*_after_seconds` ≥ 1、`cooldown_seconds` ≥ 0、`notice_backlog_count` ≥ 1、`quiet_window` 为空或合法 `HH:MM-HH:MM`（起止不同）。
- **工具（仅 CoS）**：`patrol_status`（enabled / intervalSeconds / cooldownSeconds / quietWindow / inQuietWindow / thresholds / lastTickAt / nextTickAt / findings（含 cooldownUntil）/ runs（最近 20）/ watchdogs 概要）；`patrol_run_start`（`kind` 默认 `release`、`name` 必填、`url`/`note` 可选）登记一条 `running` run；`patrol_run_end`（`runId`、`status` = `passed`|`failed`、`note`/`url` 可选）结束 run。Leader / Niuma 调用返回 `TOOL_FORBIDDEN`。
- **Boss HTTP**：`GET /api/v1/patrol/status`（`requireBoss`，与 `patrol_status` 同源）。
- **与 Watchdog 的关系**：patrol 复用 watchdog 同一套 notice / 唤醒 / 审计通道；watchdog 仍是用户或外部系统手动注册的定时 / 超时 / 回调提醒，patrol 是内建的条件巡检（没有命中就不叫醒，所以不需要 cron watchdog）；`patrol_status` 顺带列出 watchdog 概要（total / active / paused / recent 5）。

> **历史提示词条文（prompt-v6 / v7 / v8，已过时）**：以下小节只记录旧版本文案，不代表现行行为；现行规则见上文 §1–§2 与下方 prompt-v10。历史条文中的 Boss 字样也仅反映当时文本，现行 Leader/Niuma 提示词只出现 CoS（见 §2）。

### prompt-v6（历史，prompt-v7/v8 沿用）

在 prompt-v5 术语表之上追加两条 leader 协作规范：

- **Brief 后信任 niuma**：给出 Brief 后让 niuma 自己负责，不反复 check-in、不替它重做；等 **Handback**，再对着 Brief 和证据 review。
- **跨模型家族校验/审查**：结果需要 review 或验证时，尽量用与作者**不同模型家族**的模型（独立性比模型大小/价格重要；不要求 free/小）；没有别的家族可用时如实说明，并依赖独立证据。

### prompt-v7（历史，prompt-v8 沿用）

在 prompt-v6 之上，固定 L0 `CollaborationWorkflow` 追加三条所有角色共享的规则（leader / cos / niuma 都会收到）：

- **先回复，再干活（Reply first, then work）**：新请求、改派、纠正或启动指令到达后，**先**在房间发一条简短 `room_say`——收到 + 用自己的话复述目标与问题（own-words understanding），必要时附 Frame / 下一步——**再**创建/启动任务或开工；不得用 `no_reply` 跳过应有回执；`no_reply` 只用于确实无需对外回复的回合。
- **同房成员可见 + 直接协作**：协调、handoff 或催办前，先 `room_members`（或 `whoami` 的 `currentRoomMembers`）看当前房间有谁、是什么角色与状态；用 `room_say` 点名相关成员的 `agentId` 直接沟通/handoff（在角色权限和 boss 指示范围内），不依赖 Boss 逐个 @ 转达。涉及自己角色/工作/handoff 的消息即使没有 `@` 也应回复；无关消息可 `no_reply`。
- **issue 归属只走正确入口（历史，已过时）**：改 owner 只能用 `issue_owner`（`claim|transfer|release`）或 Boss 显式覆盖；`issue_update` 不能改 owner（已过时：现行 as-built 见上文“issue 归属与 in-flight 保护”，CoS 可用 `issue_update` 改 owner，`issue_owner` 仅 CoS 可调用，Leader/Niuma 均不可改）；不得为绕过归属/in-flight 规则新建重复替换 issue 或 cancel 原单；被 in-flight 挡住时找 owner 或 Boss（权限/guard 细节以代码及后续政策变更为准）。

`managing-up` 同时补入两份源 skill 的原文与触发（不替代固定层规则）：

- **Decision first**：`When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.`
- **In your own words**：`Restate in your own words what you think the user's goals are and what problem they're trying to solve.`（用于 `/in-your-own-words`，以及新请求/纠正后动手前）。

### prompt-v8（历史）

在 prompt-v7 之上，固定 L0 `CollaborationWorkflow` 与相关 skills 对齐 H3（接消息先回执 + 干活中 working/thinking 可见）：

- **先回执，再干活——leader 与 niuma 同样适用**：收到需其行动/回应的消息（新请求、Brief/任务、改派、纠正、评审/验收反馈、直接提问）后，尽快先在当前房间 `room_say` 回一条回执 = 收到 + 用自己的话复述理解（own-words / in-your-own-words）+ 下一步（必要时 Frame），然后再创建/启动任务或开工。不得静默开工或滥用 `no_reply`；`no_reply` 只用于纯通知/无关消息，也不为这类消息刷无意义回执。
- **working/thinking 指示与回执的关系**：agent 开始干活时 Hub 在其当前房间投影其 working/thinking 指示（仅状态，不写 messages/DB 历史）。它只是状态，不是聊天消息，也不能替代回执；回执仍由 prompt 行为保证（Hub 不自动替 agent 发回执）。
- **Rollup 定义对齐**：固定 L0 与 glossary 的 Rollup 改为与 `managing-up` / `team-delivery` / Playbook 一致——**默认按任务逐项状态**（一行一个 task/issue：名称或短 ID — 状态 — 变化或下一步；再列阻塞与需 Boss 决策），**验收 Rollup** 是冻结快照的另一件产物（按 brief 的 ready / not ready / blocked / cancelled + where/what + commit/preview），不用于日常状态。
- **Skills 同步**：`managing-up`、`task-framing`、`team-delivery`、`platform-model` 补 leader/niuma 的 ack-first + own-words + next-step 提醒、`no_reply` 边界与 working/thinking 说明；`review-practice` 补 review/验收反馈先回执；`task-execution`、`project-playbook` 检查后无需改动。

### prompt-v10（当前）

把旧 `PlatformIntro`、`CollaborationWorkflow` 与硬规则里的协作约定合并成一份固定的**共同提示词**（`prompts/common.md`），并新增三份按角色注入的**角色提示词**（`prompts/cos.md`、`leader.md`、`niuma.md`）：

固定层正文（含 L1 硬规则 `prompts/hard_rules.md`）与 9 个内置 skill 全部是嵌入 markdown 模板；新项目 Playbook 起步稿同样来自嵌入模板 `internal/domain/work/templates/starter.md`。

- **共同提示词**：平台能力边界（Hub 提供能力、不规定流程；平台对象；自托管、不依赖云端、不泄露密钥）；上下级（Niuma→Leader→CoS 不越级，Leader 之间不直接商量）；只有 `room_say` 说的话别人看得见，接活先用自己话复述再动手，有新内容才说、没有就 `no_reply`；团队房间双方的事进 thread、主对话派 task/说全员的事；Leader 房间同一件事回复原消息、新事另发；合并/发布/删除/花钱先问上一级（Playbook 许可除外）；「做完了」附打得开的证据，没验证直说；六个词（Track/Frame/Brief/Handback/Rollup/Proposal）与 Swarm 是并行打法、验收 Rollup 是冻结快照。
- **角色提示词**：CoS 替 Boss 管所有项目、只看不改、先答 Boss、需要时先 `page_router action=current` 确认 Boss 当前页（页面上下文不随消息送达）、等「开工」、停下前看 `notice_list`/`work_overview`、先结论说人话、记 Boss 习惯与各线进展；Leader 对 issue 从 Frame 到验收负责、Frame 等 CoS 批准、不自己新增 issue（发 Proposal）、停下前说清下一步；Niuma 把一个 task 按 Brief 做完整、不清楚先问 Leader、停下前必有 Handback/卡点/在等谁。
- **人格只写风格**：5 个内置人格（3 leader + `cos-default` + `niuma-default`）去掉职责与协作规则，只保留说话/做事风格；`cos-default` 换成新 CoS 风格，不再是助理/文书；Leader/Niuma 人格不出现 Boss。
- **API 兼容**：`/meta.promptDefaults` 新增 `commonPrompt`、`cosPrompt`、`leaderPrompt`、`niumaPrompt`，旧 `platformIntro`/`collaborationWorkflow` 保留为共同提示词别名；prompt-preview 顶层新增 `commonPrompt`/`rolePrompt`，分层 key 改为 `commonPrompt`/`rolePrompt`/`persona`/`skills`/`hardRules`。
- **Skill 列表**：9 个新内置（CoS 5 / Leader 3 / Niuma 1），角色默认选择与旧内置退役见 §4。

**房间成员可见性（`room_members` / `whoami.currentRoomMembers`）**：只读、仅房间成员可查；可选 `roomId`，默认调用方当前房间；未知房间 `NOT_FOUND`、非成员 `FORBIDDEN`；不写审计、不移动 site/cursor。成员含 `role`/`displayName`/`joinedAt`，agent 成员另含 `agentId` 与 `status`（如 `idle`/`running`/`stopped`/`error`/`archived`）；归档成员的成员行保留并标 `archived`，缺失 agent 记录的遗留行标 `left`；boss 行无 `agentId`/`status`。排序确定：`joinedAt` → 角色（boss/leader/cos/niuma）→ `agentId` → `displayName` → `status`。两视图共用 **4KB/100 行**内联预算（见 [architecture.md](architecture.md) §4），不暴露 token/session/config。

## 3. Persona 模板（5 内置）

- leader：`leader-design-veteran`（默认）、`leader-eng-pragmatic`、`leader-product-delivery`
- cos：`cos-default`
- niuma：`niuma-default`
- 人格只写风格，不含职责/协作规则（这些在固定的共同/角色提示词里）；`cos-default` 是新 CoS 风格，不再是助理/文书；Leader/Niuma 人格不出现 Boss。
- 内置模板只读；boss 可新建/编辑/删除自定义模板；创建 leader 时可选模板并 **copy-on-create**（存 `personaTemplateId` 作为来源，不随模板更新联动；已有 prompt 保留副本）。
- `"none"` 是无人物基线（仅 API/评测使用；默认创建仍用内置默认模板）。
- UI：`/rooms` 创建/模板选择与另存、`/agents/:agent`（提示词/人格 + Prompt Preview）、`/settings/prompts`（固定层预览：共同提示词、CoS/Leader/Niuma 角色提示词、硬规则）、`/settings/cos`（CoS 人格）。人格修改在下一轮对话（下一次真实投递）附带最新有效指令时生效，不 Stop/Start、不打断当前回合（见 §4 下一轮刷新）。

## 4. Skills（当前 9 内置 / CoS 默认 5 / Leader 默认 3 / Niuma 默认 1）

内置 **9**（按 UI 顺序：CoS 5 → Leader 3 → Niuma 1；`internal/domain/agents/skills/*.md`，`BuiltinSkills` 固定顺序）。**逐条的 id / 中文名 / 角色 / 什么时候用 / 职责与关键工具 / 源文件 / 默认选中看 [skills.md](skills.md)**；本节保留默认选择、seed / 升级 / resync、权限与发布刷新等机制。

- **角色默认选择（单一来源 `internal/domain/agents` 的 `DefaultCoSSkillIDs` / `DefaultLeaderSkillIDs` / `DefaultNiumaSkillIDs`）**：
  - 新建 **CoS 默认 5**（`chat-requirements`、`kickoff-project`、`talk-to-leaders`、`review-frame`、`show-boss-page`）；空/未传 skills 时从仓库中仍存在且启用的项里取（被禁用/删除的默认项跳过，全部不可用时得到 0 个 skill；app `DefaultCoSSkills` 同步为这 5 个）。
  - 新建 **Leader 默认 3**（`write-frame`、`advance-issue`、`lead-niuma`）：未传 skills 时取共享仓库中 `defaultSelected=true` 的启用项；种子按 `DefaultLeaderSkillIDs` 标记这 3 项。
  - 新建 **Niuma 默认 1**（`do-task`）：未传 skills 时从仓库中仍存在且启用的项里取（禁用/删除时 0 个）；**不继承 Leader 的人格或 skills**（`DefaultNiumaConfig` 既有约束保持）。
  - 显式传 skills 仍逐个校验存在且启用；Leader 显式传空数组表示不选任何 skill（`SkillsProvided` 语义）；CoS/Niuma 空数组或仅空白按未传使用角色默认。
  - **`defaultSelected` API/DB 兼容**：字段保留，boss-only 可设；语义是「新 Leader 默认集合」（不是 CoS/Niuma 默认，也不让 Leader 默认拿到全部 9 个）。boss 改它只影响之后创建的 Leader，不改现有 agent、不触发发布；CoS/Niuma 的角色默认由域常量决定。
- **旧内置退役**：旧 8 个内置（`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`project-playbook`、`review-practice`、`run-a-track`）与更早退役的 `boss-alignment`、`team-roles`、`cos-duty`、`git-workflow`、`issue-design`、`boss-communication` 不再嵌入（`SkillContent` 返回空）。旧→新去处：`run-a-track`→「推进 issue」，`task-framing`→「写 Frame」，`team-delivery`+`review-practice`→「带 Niuma」，`task-execution`→「做 task」，`managing-up`→先说结论/说人话并入 CoS 角色提示词、汇报并入「推进 issue」，`project-playbook`→「立项开工」，`platform-model` 去掉（工具说明自己承担），`platform-intro`/`collaboration-workflow`/硬规则合并进共同提示词。
- **种子/升级与用户自建**：空库种子只写入 9 个新 platform skill（`default_selected` 标 3 个 Leader 默认）；已有 pre-prompt-v10 数据库首次打开时按 `meta.platform_skills_seed_version` 升级：只清理 `created_by_kind='platform'` 的旧内置行，插入缺失的 9 个新内置，保留同 id 的用户/Leader/CoS 自建行；并把现有 `agent_configs.config.skills` 里仍引用退役平台 id 的配置一次性迁移——全是旧默认的按角色换成新默认（CoS 5 / Leader 3 / Niuma 1），混合自定义项的只去掉旧 id、保留其余，其他字段不变并 `version+1`。升级后再次打开不重插被删除的内置（旧 platform 行不复活），也不重复迁移配置。内置 persona 同理按 `meta.platform_personas_seed_version` 一次性更新旧平台内置行正文，用户自建同 id 行与标记后的行不动。`platform_skills_resync` 对 9 个新内置做 body 漂移重同步。

主要内置内容见 [skills.md](skills.md)（以 skill 源文件与本页为准）；新 skill 正文不重复共同/角色提示词里的通用规则。

**权限**：boss 可覆盖一切；**cos 可改任何技能**：非 platform 行可改/删（leader/cos/boss 自建项）；内置 platform 行是**可编辑初始模板**，cos 可改其 `name`/`description`/`body`，但 `id`（slug）/`enabled`/`defaultSelected` 仍归管理面，且不能删除/重命名 platform 行；**leader 可改/删 leader-created**；niuma 不可读写 skill 仓库；`skill_list/get` 对 leader/cos 可读 enabled 项。UI：`/settings/skills` 与 Leader 配置页 Skills 分区。

**内置 skill 是可编辑初始模板（覆盖标记 / 默认值 / 恢复默认）**：内置 platform 行不是永久不可改。cos `skill_update` 改 platform 行的 `name`/`description`/`body` 且内容有变化时，该行置 `platform_overridden`（`skills.platform_overridden`，schema v102），`skill.update` 审计 `detail` 记 `changedBy`（及 `actorKind`）/`overridden`；非 platform 行不受影响。`skill_get` 对 platform 行额外返回内嵌 canonical 的 `defaultName`/`defaultDescription`/`defaultBody` 与 `overridden`（`skill_list` 也带 `overridden`）。cos 可用 MCP `skill_reset`（仅 cos、仅 platform 行）把 `name`/`description`/`body` 恢复为内嵌 canonical（`agents.SkillContent` + 现有平台名称/描述来源），清覆盖标记、写 `skill.reset` 审计，并按既有 `skill.publish` 路径刷新选中 agent；非 platform 行返回 `BAD_ARG`。

**平台技能更新自动发布（发布到现有选中 agent）**：boss 或 cos 更新 `createdByKind=platform` 的技能成功后，若对现有选中 agent 有**生效变化**（`body`、`name`、`description`、`enabled` 或 slug rename；仅 `defaultSelected` 变化不算），Hub 自动发布给现有**非 archived** 且原始 `config.skills` 选中该 id（rename 时旧/新 id）的 agent（leader / cos / niuma 均适用），**不逐个改写 agent config**：

- **下一轮生效：不再 Stop/Start 或重载常驻 runtime，不打断当前回合。** 影响有效指令的变更（platform 或自建 skill 的 `body`/`name`/`description`/`enabled`/rename/删除、`config.skills` 选择、prompt/人格，以及 platform resync）都不 Stop→Start 任何 agent，也不改运行中状态/会话/spec；正在运行的 agent 在**下一次真实投递**（普通房间消息 envelope，或 system/notice 文本）收到最新有效指令与 skill，当前回合保持不变。
  - 每个 agent 的「有效指令刷新文本」= 固定 CommonPrompt + RolePrompt + 人格 + 全部已解析 skill 的完整正文（native skill 模式也包含正文与说明）+ 稳定格式 skill 元数据（id/name/description）+ HardRules；版本指纹是这段文本的 sha256（纯 runtime/model 变化不改变指纹）。
  - 真实投递时若该 agent 已送达版本落后（或 Hub 重启后本进程尚无记录），在投递文本末尾追加带版本标记的刷新块（说明本轮起以最新有效指令/skill 为准；不要因此单独回复或额外发消息）；已是当前版本则不追加，不重复灌注。发送成功后立即记录版本；传输/终态失败、未发送、或按 `NoticeSnapshot` 跳过发送都不记录。Start 成功时以本次 Spawn 实际注入的指令版本作为初始已送达版本（Start 失败不记录），刚启动后的第一条消息不重复附带。
  - **重试/重放/重启幂等**：普通消息重试或 hello replay 按当前版本重建 envelope；system/notice 的 `NoticeSnapshot` 持久化含刷新块的文本，重放时剥离旧刷新块并按当前版本重算（期间已送达则不重复，版本再变则带最新），`NotifiedSeq`/`NoticeIDs` 与 `noticeSnapshotSatisfied` 跳过语义不变且跳过时不记录版本。ack 丢失结算（`settleAppliedDelivery`）不凭空记录当前版本，下一次投递至多安全重发一次；Hub 重启后内存版本表为空，同样至多安全重发一次。
  - **范围与隔离**：live 选中 agent（`idle`/`running`/`starting`/`stalled`）列入 `nextTurnRefresh`；`stopped`/`error`/`created` 不自动启动、不列入（下一次显式 Start 自然用新内容）；`archived` 仍跳过。未选中该技能的 agent 不受影响。刷新块只发给该 agent 本人，不写 messages 表、不发 room 消息、不影响未读/游标/needsReply；按角色解析的有效配置生成，Leader/Niuma 刷新文本不出现 Boss（CoS 正常）。除 `skill.publish` 审计外不新增 DB 表/列。
- `enabled true→false` 后下一轮刷新移除该项，`false→true` 后加回；rename 先按既有逻辑把已有 config 引用 old→new，再按新 id/内容刷新。技能禁用期间的 `body`/`name`/`description` 修改只入库（对现有 agent 无生效变化），重新启用后随下一次投递生效。
- **不追溯**：`defaultSelected` 变化、新建与删除平台技能都不改现有 agent 的 `config.skills`（只影响之后创建的 agent 或显式选择）；删除按既有行为由解析跳过，下一次投递刷新即移除。非平台技能（leader/cos/boss 创建）不写自动 `skill.publish` 审计，但其正文/选择/人格修改同样由下一轮投递刷新覆盖；rename 引用改写与权限矩阵不变。
- **可观测**：每次有效 platform 发布写一条 `skill.publish` 审计（actor=更新者，target=新 id；detail 保留 `skillId`、rename 时的 `oldId`、`changed`、`eligibleAgents`、`hotReloaded`、`deferred`、`skippedArchived`、`failed`、`warnings` 键，并新增 `nextTurnRefresh`）：`hotReloaded` 恒为空数组（不再热更重启），`deferred` 恒为空数组（不再等 restart），`nextTurnRefresh` 按 id 排序列出将被下一轮刷新覆盖的 live 选中非归档 agent；配置读取/解码/刷新扫描错误仍记入 `warnings`/`failed`，**不使技能保存失败**。`UpdateAgentConfig` / `worker_config` 保存 skill 选择后不再 Stop→Start，`hotReloaded` 不再为 true、不再有热更失败 warning；下一轮投递生效。

**平台内重同步**：platform skills 的 canonical body 内嵌在二进制（`internal/domain/agents/skills/*.md`）。CoS 可调用 MCP `platform_skills_resync`（可选 `dryRun`）把 live body 与内嵌版本比较，只对**未被覆盖**的漂移项走上面的发布路径（不再 Stop/Start）；被用户覆盖过的内置 skill（`platform_overridden=true`）跳过并在返回的 `skippedOverridden`（按 id 排序）+ `warnings` 里报告（`dryRun` 同样报告且不写库），只有显式 `skill_reset` 才恢复 canonical。返回 `{checked,updated,unchanged,skippedOverridden,deferred,nextTurnRefresh,failed,warnings}`（`deferred` 保留恒为空数组，`nextTurnRefresh` 汇总 live 选中 agent），幂等；无漂移时零写入。审计保留每项 `skill.update`/`skill.publish`，并在有 `updated`/`failed` 时写汇总 `skill.resync`（detail 含 `nextTurnRefresh` 与 `skippedOverridden`；仅跳过覆盖项时只在结果里报告）。这取代了原先需要 boss token 的外部 PATCH 步骤。

## 5. Boss memory（`knowledge/boss/`）

- 旧 `boss_memories` 表与 memory 工具已删除；boss 的长期偏好/知识放自由文档 `knowledge/boss/`。
- **leader + cos 可读 / 写 / 删**；niuma 不可；boss 可读。
- Boss 的长期偏好/知识放 `knowledge/boss/`，CoS/Leader 写 Boss 会看的内容前先查；新增长期信息用带日期 append，避免把内部术语/过程日志直接抛给 Boss。

## 6. Playbook、术语与评测

- **Playbook** = 这个项目怎么运转（workflow）：从想法到完成/验收的路径、阶段、分工、交接与决策、检查、工具与质量线；由 `kickoff-project` 从起步稿建立，并在做过几个 issue 后按真实工作生长、试用、写进项目知识/skills 并修订。
- 术语定义与关系见 [glossary.md](glossary.md)（`Terms we use`，`prompt-v10` 共同提示词；Rollup 默认口径已对齐）。
- **Frame v0** 是内部评测方法（Eval Frame），不进入 agent prompt；它与术语 **Frame**（leader 定框产物）不同名，留档为可选方法，后续以真实使用反馈为准。

## 7. 相关文档

- [glossary.md](glossary.md)：Frame / Brief / Swarm / Handback / Rollup / Playbook 的完整定义
- [architecture.md](architecture.md)：room、knowledge、task、request/裁决与 MCP 工具
- [history.md](history.md)：已移出工作树的旧文档（git 历史可查）
