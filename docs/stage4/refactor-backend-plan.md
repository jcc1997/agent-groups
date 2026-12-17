# Stage 4 后端重构计划：M7 SECRETARY + CR-004 卡片即消息 + 原型真实 API

- 状态：**主体已落地并验证（2026-12-16）**——本文是重构前只读审计基线为 HEAD `ee2069d` 的施工计划，已按 B1–B5 执行；验证结果：`make check`/Go tests 绿、E2E 29/29 passed、distributed 最终 F1–F11 本地/远程 ALL PASS + F12 Claude PASS + 跨机 C1–C5 ALL PASS；**M7 与 M6 已随 Stage 4 于 2026-12-17 验收通过，Stage 4 已关闭、Stage 5 进行中**（见 [acceptance.md](acceptance.md)）；当前实现状态见 [stage4/README.md](README.md)、[M7-secretary.md](M7-secretary.md) 与 [ROADMAP.md](../../ROADMAP.md)。
- 依据：M7-secretary、D1/D3 §13/D4 §9/D5 §14/D6 §15、CR-003/CR-004、ADR-0012/0013、prototype-vue、`docs/stage4/refactor-frontend-plan.md`。
- 口径：Stage 4 未发布；**旧业务数据不保留、不做兼容迁移**（dev/E2E 旧 dataDir 重建；仅迁移测试/升级路径保留机械处理）。认证保持现状：boss token 仅 HTTP，agent（含 secretary）各自 agent token 仅 MCP。Node/WSS/broker/executor 协议与 M6.3 不改；M6.4–M6.7 继续后置。仓库无 audio 相关代码/API，不安排改动。

## 1. 现状基线（已核对代码）

| 面 | as-built（HEAD ee2069d） | 与目标差距 |
|---|---|---|
| schema | v6，`internal/infra/sqlite/schema_v1..v6.sql` + `db.go` 事务式 append-only、`.bak` 快照、`user_version` 过新拒绝；27 普通表 + `kb_fts` | 无 `agent_sites`/`meeting_participants`；有 `todos`/`boss_memories`/`subscriptions`；`meetings.leader_id` 单 leader；audit 无 delegated/source 列；无 boss/secretary partial unique |
| 角色/房间 | `leader|niuma`；房间 `direct|meeting|acceptance|work`；`subscriptions.activeRoomId` + `room_enter` 改活跃房；每 niuma 一个 work 房 | 无 secretary、boss room；五类 `boss|leader|office|meeting|acceptance`；无 site；leader 房=direct；office 每 leader 一房（多 niuma 共处）；office 对 boss/secretary 不可见 |
| 消息/卡片 | `text|notice|approval_request|acceptance|decision`；审批/验收产生 `todos`，限制“一 leader 一 pending”；SSE 有 `todo.created/updated`、无 `message.updated`；消息无 `card` 投影 | 无 `meeting_request`、无 secretary author/decision；CR-004 未清理；多张未决卡被 `TODO_EXISTS` 阻止；`message.created` 后卡片状态只能靠前端拼 |
| 会议 | `meeting_request` 立即建 room + todo，leader 可 `meeting_close`；`meetings.leader_id`；无 confirm/create/全局 list HTTP | 需 request（卡片+行，不建房/不切 site）→confirm（建房/全员入场/记 preSite）→close；多 leader；无纪要硬闸门；无 summarizer |
| 秘书/onboarding | 无 `/secretary`、`/sites`、`/meetings*`、`restart`、`reset-session`、`DELETE /agents/{id}`；`PATCH /settings {onboarding.completed}` 不校验秘书；`/meta` onboarding 只读 config | 8 步 06 必选；`SECRETARY_*` 错误码；单例/不可删/启停重启/重置会话；既有实例一次性创建与回填 |
| 知识/白板/记忆 | `kb_*` 项目知识+FTS；`memory_capture`/`boss_memory_*` + `boss_memories`；白板 `data/boards/<reqId>/*.md`；autogit `.gitignore` 写未锚定 `agents/` | 删 4 个记忆工具与表；加 `knowledge_*` 自由文档（`knowledge/agents/<id>/`、`knowledge/boss/`）；白板移到 `projects/<pid>/requirements/<rid>/board/`；gitignore 改 `/agents/` |
| 工具/测试 | 52 生产工具（+测试专用 `test_sleep`）；Go 241 test/56 文件；E2E 21；`test/distributed` F1–F4；M6.3 已落（nodes/node_id/broker/executor） | 工具面按 §4 变为 65；旧测试/E2E 大量依赖 todos/direct/work/旧会议 |

## 2. 目标数据模型：单个 schema v7（不拆 v7/v8）

**决策**：一次 `schema_v7.sql`（append-only、事务、`.bak`、失败回滚；冻结后若再漏列再开 v8）。`LatestVersion=7`；fresh DB 仍跑 v1→v7。迁移后 **26 普通表 + `kb_fts` = 27 个对象**（v6 27+1 → 去 3 加 2）。

| 变更 | DDL / 约束 |
|---|---|
| 新建 `agent_sites` | `agent_id PK`（`'boss'` 或 agents.id）、`current_room_id NOT NULL REFERENCES rooms(id)`、`updated_at`；索引 `idx_agent_sites_room`。每 principal 恰好一行；site 只由服务端写 |
| 新建 `meeting_participants` | `(meeting_id, member_id) PK`、`role`（boss/secretary/leader/niuma）、`pre_meeting_site_id`、`joined_at` |
| 重建 `meetings` | 去 `leader_id`；`id, room_id UNIQUE(NULL until confirm), title, agenda, created_by, project_id, requirement_id, status(requested|open|closed|cancelled), created_at, confirmed_at/by, closed_at/by, minutes, decisions, unresolved`（后三仅为可选存储，**不做 close 校验**） |
| 删表 | `DROP TABLE todos`、`boss_memories`、`subscriptions`（无代码路径、不再需要 reserved） |
| 索引/约束 | `CREATE UNIQUE INDEX idx_rooms_boss_singleton ON rooms(kind) WHERE kind='boss'`；`idx_agents_singleton_secretary ON agents(role) WHERE role='secretary'`（并发单例兜底） |
| 列/枚举 | `messages.author_kind` 增 `secretary`、`kind` 增 `meeting_request`（无 CHECK，代码校验）；既有 `idx_messages_decision_ref` 保留防重复裁决；`audit_log` 加 `delegated_by`、`source_room_id`、`source_message_id`；`rooms.kind` 枚举代码改 5 类 |
| seed | `skills` 增 `secretary-duty`（platform、enabled、`default_selected=0`；仅创建 secretary 时默认选中）；平台 skill 8→9，默认选中仍 5 |

**v7 升级与测试口径**：
- `direct→leader`、`work→office` 机械映射；`agent_sites` 做 best-effort 机械回填（leader→其 leader 房、niuma→其 office 房、boss→boss 房否则最早所在房；无 secretary 不自动创建），旧 room/messages/acceptance/projects/tokens 保留；旧 `meetings`、`todos`、`boss_memories`、`subscriptions` 数据直接丢弃（不转换）。
- **不做**旧白板文件移动、旧 memory markdown 转换；新代码只认新路径，旧文件随 dataDir 丢弃。`knowledge/` 目录惰性创建。`autogit` 的 `.gitignore` 改为 anchored `/agents/`，并在已存在旧 `.gitignore` 时把裸 `agents/` 行修复为 `/agents/`。
- migration **不创建 secretary、不创建 boss room**；既有实例无 secretary 走 `POST /api/v1/secretary` 一次性补建（建 boss room、把 secretary 加入全部既有 leader/acceptance/open meeting 房、boss+secretary site=boss room）。migration 不依赖 file 系统/Go 逻辑，仍为纯 SQL。
- dev/E2E：`.dev/data` 合并后手动清空重建（**不是** `~/.agent-groups`）；`make e2e` 每次新临时目录；`test/e2e/tests/11-migration-upgrade.spec.mjs` 改为：v1 fixture（仅 token+project）启动 → `user_version=7`、旧表不存在、project 仍可读；`migrations_test.go` 覆寫：fresh v7 表数/列/index/9 skills、v6 fixture 行→v7（kind 映射/drop/回填/meeting 空表）、`.bak`、失败回滚、`user_version>7` 拒绝。
- 迁移与数据边界：白板仍 markdown 页/块/`^id`（不变），路径由 `BoardStore` 签名加 `projectID`；`knowledge_agents`/`knowledge_boss` 进 autogit，`/agents/`、`workspaces/`、`logs/`、`obs/`、`tmp/`、`*.db*` 不进。

## 3. 后端 API / SSE 契约（新增/变更）

**通用**：保持 `{ok,data}|{ok:false,error}` envelope；boss token 只走 HTTP，agent token 只走 MCP（`/mcp` 绑定 agentId）。所有 site 变更服务端决定，客户端不能直接 PATCH site。

| 方法/路径 | 状态 | 语义/字段 |
|---|---|---|
| `GET /api/v1/secretary` | 新增 | 无→404 `SECRETARY_NOT_CREATED`。data：`{agent, config, effectiveConfig, prompt, skills[], currentRoomId, currentRoom{id,kind,title}, roomId(=boss room), unreadCount}`（不含 token/密钥） |
| `POST /api/v1/secretary` | 新增 | 一次性创建；body `{runtime, model?, provider?, name?, systemPrompt?/prompt?, skills?, nodeId?}`；默认名 `Old Humpy`、默认 skills `["secretary-duty"]`；已存在/并发→409 `SECRETARY_EXISTS`；返回 `{agent, token(仅一次), roomId, config, currentRoomId}`；**只建不自动 start**（06 随后 `POST /agents/{id}/start`，失败停留可重试）；同事务建 boss room（boss+secretary）+设置 boss/secretary site=boss room+回填既有 leader/acceptance/open meeting 房+审计 |
| `PATCH /api/v1/agents/{id}/config` | 复用 | secretary 的 runtime/model/provider/prompt/skills/name；写 `agent_config_audits`；切 runtime 清 session（新 session） |
| `POST /api/v1/agents/{id}/restart` | 新增 | stop→start（仅 boss token；审计 `agent.restart`）；secretary 与普通 agent 通用 |
| `POST /api/v1/agents/{id}/reset-session` | 新增 | 运行中先 stop→清 `agents.session_id`→原为运行态则重新 start（新 session）；原 stopped/created 保持停止；**不清任何知识文件**；审计 `agent.reset_session` |
| `DELETE /api/v1/agents/{id}` | 新增 | secretary→403 `SECRETARY_UNDELETABLE`；其他 agent 软归档（stop+吊销 token+`status=archived`+审计） |
| `GET /api/v1/agents`、`/agents/{id}` | 变更 | 列表默认排除 secretary（`?role=secretary` 可取）；`GET /agents/{id}` 增 `currentRoomId/currentRoom{id,kind,title}`，移除 `activeRoomId`；`Agent` 增 `lastMessageKind`、`lastCard` 派生预览（卡标签+标题）；其余字段保持（id=slug/name/runtime/model/status/nodeId/lastMessage/unreadCount/acceptance 预览由最新卡派生） |
| `GET /api/v1/sites` | 新增 | 全部 principal：`[{agentId, role, displayName, currentRoomId, room{id,kind,title}, updatedAt}]`；含 `agentId:"boss"`、secretary、leader、niuma；SitePanel 只展示 secretary+leader |
| `POST /api/v1/rooms/{id}/messages` | 变更 | body 增 `mentions?: string[]`（agentId 数组，须为当前房成员；故 `/rooms/{id}` 现有 `members` 供 @ 候选）；boss 在 leader 房任意消息强制召回 leader；boss/secretary mention 命中成员强制召回；保存 `messages.mentions`；返回消息带 `card` 投影 |
| `POST /api/v1/rooms/{id}/messages` `kind=decision` | 变更 | 仍仅 boss/secretary 可裁决（secretary 经 MCP `room_say kind=decision`）；移除 todo 依赖；写 decision 消息、更新验收/关闭验收房/回退 site/通知；无 todo 事件 |
| `POST /api/v1/rooms/{id}/close` | 变更 | meeting→同 `meeting_close`（仅 boss HTTP）；acceptance→既有 reject/关闭流程（含 secretary membership/site 回退）；boss/leader/office→拒绝 |
| `GET /api/v1/meetings?status=&projectId=` | 新增 | 全局列表；默认 `requested|open|closed`（`cancelled` 仅在显式 status 查）；字段 `{id, roomId?, title, agenda, status, createdBy, projectId?, requirementId?, createdAt, confirmedAt?, closedAt?, participants:[{agentId, role, name}]}` |
| `GET /api/v1/meetings/{id}` | 新增 | 详情：同上+`requirementId`；`participants` 含 role/name；供会议房/纪要/看板关联 |
| `POST /api/v1/meetings/{id}/confirm` | 新增 | 仅 boss/secretary；requested→open 幂等（已 open 重放返回同 `roomId` 不重复建/入场）；非 requested→409 `MEETING_STATE_CONFLICT`；返回 `{meetingId, roomId, status:"open", participants, entered:true}`；前端成功且拿到 roomId 才跳 `/meetings/:id` |
| `POST /api/v1/meetings/{id}/close` | 新增 | 仅 boss/secretary；requested→cancelled（卡片 declined，不建房不改 site）；open→closed（room 只读、仍在 meeting 的成员回 `preMeetingSiteId`，已召回者保留，pre 已关闭回 home；secretary 随 boss；无纪要校验） |
| `POST /api/v1/meetings` | 新增 | boss 直接发起（= `meeting_create`）：建 open meeting+room+participants+入场；返回同 confirm 形状 |
| `GET /api/v1/todos` | **删除** | 连 handler/route/错误码 `TODO_EXISTS`/domain `todos`/表/SSE `todo.*` 全删；不做 `/attention` 端点（派生由前端从消息算） |
| `GET /api/v1/settings`、`PATCH /api/v1/settings` | 变更 | `prompts` 增 `roleSecretary`（`config.toml [prompts] role_secretary`）；`PATCH {onboarding.completed:true}` 时 secretary 不存在→409 `SECRETARY_REQUIRED`（不落盘）；`/meta.promptDefaults` 增 `roleSecretary`；`/meta.onboardingCompleted = config.completed && secretary 存在`；无新 config section |
| `GET /api/v1/rooms/{id}`、`GET /api/v1/rooms` | 变更 | kind 五类；`/rooms` 对 boss 隐藏 office（`RoomVisibleToBoss` 同）；`/rooms/{id}` 保持 `members`（供 @ 候选/skill 选择，另有 `/skills`）；closed meeting 仍可读 |

**SSE**：保留 `message.created`、`room.updated`、`room.closed`、`agent.status`、`delivery.failed`；**删除** `todo.created`/`todo.updated`；新增：
- `site.changed {agentId, role, previousRoomId, currentRoomId, reason, actor?, sourceMessageId?}`，reason=`send|force_recall|meeting_enter|meeting_leave|room_enter`；secretary 随 boss 变更也发事件（沿用触发 reason）。
- `meeting.updated {meeting}`：requested/confirmed/open/closed/cancelled 均发（覆盖列表刷新与卡片状态）。
- `message.updated {roomId, message}`：卡片状态变化时发（审批/验收被裁决、meeting_request 被确认/拒绝/取消后重算 `card`；**不原地改 messages 行**，由 decision/acceptances/meetings 派生）。
- 既有 `Last-Event-ID` 重放/ring resync 机制不变。

**卡片即消息（CR-004）**：
- 消息 canonical `kind` 仍为 `approval_request|acceptance|notice|meeting_request|decision|text`；所有读取入口（`GET /rooms/{id}/messages`、`POST /rooms/{id}/messages` 响应、MCP `room_read`、SSE `message.created`/`message.updated`）为卡片消息附带只读 `card`：`{kind:"approval|notice|acceptance|meeting_request", id:<messageId>, status, title, ...}`；`card.id`=消息 id（decision `refMessageId` 仍用该 id），`meeting_request.card.meetingId` 用于 `POST/meetings/{id}/confirm`。
- 状态派生：approval：无 decision→`pending`，有→`approved|rejected`；acceptance：submitted→`pending`，accepted→`approved`，rejected→`rejected`；meeting_request：meeting requested→`pending`，open→`confirmed`，cancelled→`declined`（closed 仍 `confirmed`）；notice 无 status。原 `data` 字段保留并补卡面字段（approval：`title=data.action||data.summary||text`、`why=data.summary||text`、`risk`、`options`；meeting_request：`meetingId/title/agenda/participantIds/projectId/requirementId`；acceptance：`requirementId/summary/howVerified/evidence/knownLimits/branch/round`+`title` 取 requirement/摘要）。
- 同一 leader/房间可并存多张未决卡（删除 one-pending 规则）；decide 只影响目标卡；room 时间线不筛卡；Leader 列表 `lastCard` 取最新消息的卡摘要。
- delivery envelope 的 `pendingTodo` 改为 `pending_cards`（派生：该 agent 作为作者的未决 approval/acceptance/meeting_request 卡摘要；不落库；`pendingCards` 查询）；通知/审计基于 message/card。
- 无 `todos` 表/domain/端口/store 方法/`GET /todos`/SSE；`notices` 保留（审批/验收结果通知、notice cards 不变）。

**工作流要点**：
- onboarding：01–04 前端介绍 → 05 `GET /nodes`（本地节点自动上线）→ 06 `POST /secretary` + `POST /agents/{id}/start`（必选，失败停留）→ 07 `POST /agents`（可选，可带 nodeId）→ 08 `POST /projects`（可选）→ `PATCH /settings {onboarding.completed:true}`（缺 secretary 409）。既有实例补建走同一 `POST /secretary`；`POST /agents` 拒绝 `role=secretary`。
- Sites/召回：每个 principal 恒有 site；leader 默认 leader 房、niuma 默认 office、secretary 恒等 boss、boss 优先 boss room（无 secretary 时为最早所在 leader 房）。发送/强制召回/会议出入场/显式 `room_enter` 才切；打开/查看/Cmd+K/room_read/`acceptance_submit` 不切。`room_enter` 仅成员且房间 open；secretary 调用不改 site，返回 boss 当前 site/room；UI 打开页面不得调用。boss 在 leader 房发任意消息→召回 leader；boss/secretary 的 mentions 命中当前房成员→召回（meeting 仅当前成员）；leader/niuma 的 mention 不触发；niuma 无额外召回。acceptance_submit 建验收房不切 site；验收关闭时仍在验收房的 boss/leader 回 leader 房，secretary 随 boss；niuma 永不入验收房。
- Delivery/backlog：仅 `agent_sites.current_room_id == message.room_id` 的成员实时入队；否则为 backlog（`cursors` 未追平，`room_read` 可读）。site 变更后按新 site 重算并投递该房 `seq > cursor` 的 backlog；flush 时再校验当前 site，过滤旧 site 的 queued/pending 消息（不误投、不推进旧房游标）；保留 1s 合并窗口/批量上限/重试/幂等/重启 recovery。secretary 跟 boss 变更后同事务重算投递。Node 侧无感知（AgentSpec 不变）。
- 会议：`meeting_request`（仅 leader，仅自己 leader 房）：校验 participantIds（leader/niuma；boss+secretary+发起者自动；非法→400 `MEETING_PARTICIPANT_INVALID`；可空数组），写 `meetings(status=requested, room_id=NULL)` + leader 房 `meeting_request` 消息卡（data 含 meetingId/title/agenda/participantIds/projectId?/requirementId?），**不建 room、不改 site、无 todo**；不阻止同一 leader 再请求。confirm/create 同事务建 meeting room+members+participants（记每个成员 `pre_meeting_site_id`=当前 site）+全员 site=room（boss 与 secretary 同步）+meeting open+审计；幂等/状态冲突。close 规则见上；`minutes/decisions/unresolved` 不参与校验；无 summarizer/LLM/新表/接口。全局会议从 leader 房 tabs 移出。
- 知识/白板/审计：`knowledge_list/read/write/append/delete/search`（root=agent 仅调用者自己 `knowledge/agents/<actorId>/`；root=boss 读=boss/leader/secretary、写/删=仅 secretary、niuma 不可；root=project 读写沿用 kb 权限，secretary boss 级）；路径相对、拒绝 `..`/绝对/符号链接逃逸、≤256KB、大读走 tmp；agent/boss 根用文件遍历匹配（不建 FTS），project 优先 `kb_*`/FTS；写触发 autogit。`memory_capture`/`boss_memory_*` 与表删除。白板新路径 `projects/<projectId>/requirements/<reqId>/board/<pageId>.md`，pageId 与 `^id` 引用语义不变。Boss 对自由文档的 HTTP 只读入口不在本期（P2，可选 `GET /api/v1/knowledge/file`；D6 用工具+文件断言）。
- 审计：`audit_log` 写 `actor_id`（secretary 为 secretary id）、`delegated_by='boss'`（仅 secretary 写操作，服务端由角色生成）、`source_room_id/source_message_id`（来自服务端可验证触发消息/最近投递上下文，客户端不可传；无法定位则空，不阻断）。覆盖 send/decision/site.change/room_enter/meeting.*/agent.create|update|start|stop|restart|reset_session|delete/secretary.create/knowledge.*/kb.write|delete/board.*/skill.*/settings.update；高风险动作 detail 保留 boss 指令引用。消息 `author_kind=secretary`，不得冒用 boss；`agent_config_audits` 继续记录 secretary 配置 before/after。不设 workflow 硬闸门（删除先确认、纪要先写等仅 prompt/skill）。
- 权限：membership 仍限读写（secretary 不是全局可读，不读 office、不读别的 agent 知识目录）；`decision` 仅 boss/secretary；`meeting_request` 仅 leader；meeting confirm/create/close 仅 boss/secretary；`acceptance_submit` 仅 leader；`worker_*` 仍仅 leader（管自己 niuma）；`skill_*` secretary=boss 级全部、leader=自己创建、niuma=无；`kb_write/kb_delete` secretary+leader；`room_enter` 成员内；不加额外 per-tool 硬闸门。

**原型 mock → 真实接口缺口（前端对接清单）**：
| 原型 mock/动作 | 后端缺口/来源 |
|---|---|
| `secretary`（id/name/runtime/model/prompt/skills/status/messages） | `GET/POST /secretary`、`PATCH /agents/{id}/config`、restart/reset-session、`GET /rooms/{bossRoom}`、SSE；mock `secretary.messages`→boss room 消息，`unread`→`unreadCount`；`status`→agent status（sleeping≈stopped） |
| `bossSite`/`leaderSites`/`preMeetingSites`/`SiteEntry` | `GET /sites` + `site.changed`；`SiteEntry.online` 由 agent.status/node 派生、`seed`=agentId/`'boss'`、`roleLabel` 前端映射；`preMeetingSites` 不对外（回位服务端做） |
| 8 步 onboarding 节点/runtime/model、创建秘书/leader/project | `GET /nodes`（capabilities.runtimes；**models 目前为空**：用 `/meta.dshDefaults`+允许自由输入，节点模型目录列 P2）；`POST /secretary`+`POST /agents/{id}/start`；`POST /agents`(nodeId)/`POST /projects`；`PATCH /settings` 门禁；`/meta.onboardingCompleted` |
| `meetings[]`（title/status/participants/createdAt/projectId/requirementId/preMeetingSites/minutes/sourceRequestId/state） | `GET /meetings`、`GET /meetings/{id}`、confirm/close/create；`state.messages`→`GET/POST /rooms/{roomId}/messages`；`sourceRequestId`=meetingId；`minutes` 可选派生/不要求；`preMeetingSites` 内部回位 |
| 卡片 `MessageCard`（approval/notice/meeting_request/acceptance 的 status/title/why/risk/participantIds/agenda） | 消息 `card` 投影（§3）；决定→`POST /rooms/{id}/messages kind=decision`；confirm 用 `card.meetingId`；无 todos |
| `@` 候选 / `/skill` 候选 | `GET /rooms/{id}` 的 `members`（agentId/displayName/role）+ `GET /skills`；无需新 API；mention 传 agentId 数组 |
| `unread`、Leader 行最新消息/卡标签、验收预览 | `agent.unreadCount`、`agent.lastMessage/lastMessageKind/lastCard`；`GET /secretary.unreadCount`；验收预览取最新 acceptance 卡/requirement；不新增表 |
| Cmd+K 搜索 | 复用 `GET /agents`、`/projects`、`/requirements` 前端过滤；跨知识全文搜索 P2（现仅 `/knowledge/tree|file`） |
| Settings/技能/团队/节点/项目/知识/白板/通知 | 既有 API 保留；settings 增 `prompts.roleSecretary`；`GET /nodes` 缺 `agentCount/workspaceRoot/idleTimeout/host`（前端由 agents/默认节点推导或隐藏）；`GET /secretary` 承载 Secretary section |

## 4. MCP / 工具 / 权限面变化（52 → 65）

| 变化 | 工具 | 说明 |
|---|---|---|
| 删除（4） | `memory_capture`、`boss_memory_read`、`boss_memory_add`、`boss_memory_update` | 连同 `boss_memories` 表/store；不保留兼容别名 |
| 新增（6） | `knowledge_list`、`knowledge_read`、`knowledge_write`、`knowledge_append`、`knowledge_delete`、`knowledge_search` | 参数/权限见 §3；大输出沿用 1KB/100 行 tmp 规则 |
| 会议（+2，改 2） | +`meeting_confirm`、`meeting_create`；改 `meeting_request`、`meeting_close` | 见 §3 会议；`meeting_list` 非必需（可后续） |
| 改语义（既有） | `whoami`、`room_read`、`room_say`、`room_enter`、`acceptance_submit`、`kb_write`、`kb_delete`、`skill_*` | whoami 返回 `currentRoomId/currentRoom/homeRoomId/rooms/secretaryId?`（leader 的 `bossRoomId` 退役）；room_say 增 `mentions`、允许 secretary `kind=decision`；room_enter 走 site（secretary no-op）；acceptance_submit 增 secretary 成员、无 todo；kb_write/delete 加 secretary；skill_* 对 secretary boss 级 |
| 新增管理面（9，P2 但 M7 关闭前补齐） | `agent_list/get/create/update/start/stop/delete`、`settings_get/update` | 仅 secretary（`agent_*` 走 boss 级、`agent_create` 拒 `role=secretary`、删除 secretary 拒；`settings_*` 非密钥）；复用 app 方法+审计；不改 boss HTTP。排期紧可拆最后交付，工具数测试最后定 |
| 不变 | `no_reply`、`notice_list/read`、9 个 `block_*/board_*/page_*`、`project_*`、`requirement_*`、`task_*`、`worker_*`、`meeting_request`(保留名) | 技能仓库、团队、nodes、项目/需求/白板、验收、审批核心能力全部保留；MCP 协议/鉴权/限流/trace/rate limit 不改 |

- 无 `todo_*` MCP 工具（今天也没有）；删除的是卡片产生 todo 的副作用、`GET /todos`、事件与表。
- secretary 工具硬约束只在身份/成员/状态机/数据完整性（单例、不可删、meeting 角色、decision 角色、membership、知识根权限），workflow（只对接 leader、删前确认、纪要先写）只在 `role_secretary` + `secretary-duty` + prompt/hard rules。

## 5. 文件级并行切片与顺序（写集不重叠）

> 顺序：**B1 先冻结契约**（`ports.go`/`shared/types.go`/`errors.go`/工具清单/路由方法名），随后 B2/B3/B4 并行；B5 自契约冻结后即并行改旧测试；合并后由 lead 集成并跑门禁。B2–B4 同属 `internal/app`/`internal/hub` 包，分别只写下列文件（新增文件用 `_m7`/领域名）；任何跨片签名以 B1 冻结的接口为准。

| 片 | 建议 owner | 写集（文件/包） | 依赖 | 可独立验收点 |
|---|---|---|---|---|
| **B1 基座**（首要；单人关键路径） | 后端 A | `internal/infra/sqlite/{schema_v7.sql,db.go,migrations_test.go,agents_rooms.go,todos_delivery.go,m4.go,新增 m7_*.go}`；`internal/infra/{autogit,boards,files}/**`；`internal/domain/**`（ports/shared/rooms/delivery/agents + `skills/secretary-duty.md`；删 `domain/todos`）；`internal/app/{app.go,sites.go*,cards.go*,delivery.go,rooms.go,room_enter.go,tools.go,agent_view.go,tools_work.go}`；新 `app/{sites,cards,delivery_site}_test.go`；`domain/*_test.go`、`delivery_test.go` | 无（首片） | `go test ./internal/infra/sqlite ./internal/domain/...`；v7 fresh/v6 fixture/rollback/.bak；卡片投影、多未决卡、site×delivery/backlog、acceptance 无 todo；`go build ./internal/...`（B2/B3 合并后恢复整包） |
| **B2 控制面**：Secretary/Agent/Room kind/Office/Hub HTTP+SSE | 后端 B | `internal/app/{secretary.go*,agents.go,team.go,skills.go}`；`internal/hub/{server.go,handlers.go}` + 新增 `hub/secretary_handlers.go`/`hub/m7_agent_handlers.go`；新 `app/secretary_test.go`、`hub/secretary_test.go`；`app/skills_test.go`（如需） | B1（契约冻结后） | `/secretary` 单例/并发/不可删/启停重启/重置会话；POST /agents 拒 secretary；leader/office 房+自动 secretary/回填；GET /sites；`/rooms` 隐藏 office；SSE `site.changed`；路由含 B3 会议注册与 B4 现有 handler 无改 |
| **B3 会议 + 工具面**：meetings 全流程 + MCP 工具权限增量 | 后端 C | `internal/app/meetings.go`（重写）；新增 `internal/hub/meetings.go`（`handleListMeetings/GetMeeting/CreateMeeting/ConfirmMeeting/CloseMeeting`）；新 `app/meetings_m7_test.go`、`hub/meetings_test.go`；新 `app/agent_tools_m7.go`/`app/settings_tools_m7.go`（若做管理面 9 个放本片；B1 在 `tools.go` 预留 `registerAgentAdminTools()/registerSettingsTools()` 调用名） | B1；依赖 B1 `sites.go/cards.go` 接口；B2 `server.go` 注册其 handler | 会议状态机/幂等/并发 confirm/request 不建房不切 site/confirm 全员入场/close 回位与已召回保留/cancelled/无纪要 close；决策路径不回归；`-run Meeting` |
| **B4 知识/白板/审计/onboarding+settings 门禁** | 后端 D | `internal/app/{admin.go,setup.go,knowledge_tools.go,whiteboard_tools.go}`；新 `app/knowledge_docs_test.go`、`app/admin_m7_test.go` | B1（Knowledge/Board store 接口与实现由 B1 提供） | `knowledge_*` 权限矩阵/路径穿越/大小/无 FTS 自由根/autogit；白板新路径读写+引用；`roleSecretary` settings/`promptDefaults`（`app.go` 的 `/meta` 由 B1 同契约）；onboarding 缺 secretary 409；`BossRooms/RoomVisibleToBoss` 去 office；`/todos` 路由由 B2 在 `server.go` 删除（B4 不碰 hub） |
| **B5 测试/夹具/E2E/分布式** | 后端 E/QA | 既有 `internal/app/{tools_test.go,testenv_test.go,team_test.go,delivery_test.go,remediation_test.go}`、`internal/hub/{testenv_test.go,server_test.go,setup_test.go}`、`internal/platform/events/bus_test.go`；`test/e2e/**`；`test/distributed/**` | 契约冻结后开始改 fixtures；运行需 B1–B4 完成 | `make check`、`make e2e`（目标 ~32 条）、`node test/distributed/run.mjs`（F1–F4）；见 §6 |

**首要实现片**：先 **B1**（不先动 schema/store 就会反复返工；其中 `cards.go/sites.go/delivery.go` 与 schema v7 同片冻结）。第一个给前端联调的垂直里程碑 = **B1+B2（+B4 的 onboarding/settings 子集）**：解锁 8 步 06、秘书 tab/boss room、`GET/POST /secretary`、`GET /sites`、cards `card` 投影、删 todos、消息 `mentions`；**B3 会议**随后接入 confirm 自动跳转；B5 持续跟跑。B2/B3 启动前先对齐 §3 路由/handler 名与 §2 表列；B4 不碰 `server.go`，避免 hub 冲突。

## 6. 测试影响 / 验收门禁

**现有 Go 测试（B1–B5 分工；B5 重写旧测试，B1–B4 新测试放新文件）**
- 必然改：`internal/infra/sqlite/migrations_test.go`（v7 表数 27、9 skills/5 默认、v6→v7、删表/约束/迁移快照回滚）；`internal/app/tools_test.go`（删 todo/one-pending/`TODO_EXISTS`/`/todos` 断言；改 approval/acceptance 为 card 状态；重写 `TestMeetingFlow` 为 request→confirm→close；知识测试改 `knowledge_*` 并删 memory；白板路径）；`internal/app/testenv_test.go`（删 `pendingTodos`，加 site/secretary fixtures）；`team_test.go`（work→office、共享 office、acceptance 成员、无 todo）；`delivery_test.go`（envelope `pending_cards`/site 过滤）；`domain/rooms_test.go`（删 `CardTodoKind`、新 kind/validate）、`domain/delivery_test.go`（pending cards）；`hub/server_test.go`（room kind direct→leader、todos→card 断言、新增 /secretary /sites /meetings/restart/reset）；`hub/setup_test.go`（onboarding 需先建 secretary，否则 409）；`hub/skills_test.go`、`app/skills_test.go`（工具数 52→65，或抽常量）；`platform/events/bus_test.go`（todo 事件→site/meeting）；`remediation_test.go`（白板/验收路径）。`hub/team_test.go`、`hub/nodes_test.go`、`app/node_broker_test.go`/`placement_test.go` 目标不改（若受 kind/setup 影响仅适配 fixture）。
- 新增单测：secretary 单例/并发/不可删/restart/reset/runtime 切换清 session；onboarding 门禁/一次性回填；site 状态机+允许集合+secretary 跟随；site×delivery（仅 site 实时、backlog、旧 pending 不误投、site 变更重算、不丢不重）；room kinds/成员/office 隔离/closed 只读；meeting 状态机/幂等/并发/回位（pre 已关闭→home）/已召回保留/cancelled/纪要非闸门；recall/@ 各触发与边界；knowledge root 权限/穿越/符号链接/大小/无 FTS/autogit；audit 字段与服务端来源；migration v7。
- 工具数量断言：最终目标 **65**（52−4+6+2+7+2）；若管理面 9 个后置，则核心为 56，实现前把测试常量与清单一次定稿，不写两份数字。

**E2E 21 条（`make e2e`）**
- 改写：E1（01）= 8 步 onboarding+06 必选；E10（07）= 会议 request→confirm→自动跳转→close（无 todo 断言）；E4（02）、E5（03）= card 状态/验收结果取代 `/todos`；E2（01）、T2/T2-UI（12/13）= direct→leader、work→office（boss 不可见/不可读）。
- 基本保留（适配 helper 即可）：E3（04 notice）、E6（05 tmp）、E8（08 autogit，加 knowledge/agents 进 git 断言更佳）、E9（09 重启同库升 v7）、T1（10 embedded SPA）、T4-OBS（14）、T4-ADMIN（15 注意白板路径/FTS）、S1（16 技能）、T6（17 名称）、T7（18 项目）、T8（19 prompt 增 roleSecretary 可选）、N1（20 节点）。
- T3（11 v1 fixture 升级）：改为 v1→v7，断言 `user_version=7`、旧表不存在、project 可读；不再断言旧业务结构。旧 E1/E10 用例直接由新流程替换，不保留旧断言。
- 新增 M7 E2E（目标，最终条数以实施为准）：M7-E1 onboarding 8 步+06 必选；M7-E2 秘书 tab/boss room/未读/打开不切 site；M7-E3 site 展示/切换/投递边界；M7-E4 meeting request→confirm→自动跳→多 leader→中途召回→close 回位/历史；M7-E5 @secretary/meeting @/authorKind/审计；M7-E6 Settings Secretary 全字段/启停重启/reset/切 runtime/不可删；M7-E7 knowledge 目录/权限/git；M7-E8 无纪要 close/无 summarizer/无 DB 记忆；M7-E9 审计/越权；M7-E10 acceptance 回归（secretary 成员、niuma 不可、site 回退）；M7-E11 既有 v7 实例（先建 leader/acceptance、无 secretary）一次性创建与回填。基线 21 条改写+新增后预计 ~32 条（2026-12-16 最终：23 spec 文件 / 29 tests，29/29 passed）。

**分布式 flow**：`test/distributed` F1–F4 预期保持通过（不改 Node/WSS/placement；leader 默认 local node、niuma 默认 leader node、node_id 锁定均不动）；F2/F3/F4 用 `data.roomId`，不检查旧 kind/todo/setup；仍须在最终二进制上实跑 `node test/distributed/run.mjs --build` 回归，若 F3 因 office 共享 roomId 出现时序/回声问题，仅修 harness 断言（不改生产语义）。F1 节点/心跳/错误 token 不受影响。

**阶段门禁（每片/合并）**
- 每片：`gofmt -l cmd internal`、`go vet ./...`、相关包 `go test`（B1：domain/sqlite；B2/B3/B4 合并后 `go test ./internal/app/... ./internal/hub/... -run <组>`；B5：全量）。
- 合并门禁：`make check` 全绿（gofmt+vet+Go 单测+web typecheck）→ `make e2e` 全绿（先用 `rm -rf .dev/data` 重置测试库，不碰 `~/.agent-groups`；E2E 用新临时目录）→ `node test/distributed/run.mjs` F1–F4 绿 → 手工冒烟验证前端关键路径（onboarding/秘书/site/会议 confirm 自动跳转/settings）。
- 风险与兜底：① todos 删除波及面广（delivery/决定/验收/会议/SSE/测试），B1 一次删净，全局 `grep` `Todo|todo.` 零残留（除提示文案/知识正文）作为退出条件；② site×delivery 与 coalescing/重试竞争：flush 时校验 site+cursor、旧房不推进游标、专项并发单测；③ 会议 confirm 幂等/并发与 close 回位（pre 已关闭/已召回/secretary 随 boss）：单事务+状态机+专项测试；④ office 改为每 leader 一房（多 niuma 共处）：团队/回声/E2E/分布式 F3 回归，boss/secretary 不可见；⑤ secretary 单例并发靠 partial unique+应用错误映射，onboarding 06 创建/启动分离避免“建了但 start 失败无法重试”；⑥ 迁移只保证机械升 v7，旧数据/旧白板文件丢弃；T3 fixture 与 `.gitignore` 兼容旧库需测试；⑦ 审计 source 只取服务端上下文，客户端伪造字段忽略；⑧ 不碰 Node/runtime 协议、不新增依赖、认证沿用 boss/agent token 分离。
