# M7：SECRETARY（CR-003 全局秘书 / 幕僚长）

- 状态：**已随 Stage 4 验收通过并关闭（2026-12-17；Stage 5 进行中，2026-12-17 启动）**——W1–W11 主体已实现，E2E 29/29（schema v8 适配后）、`test/distributed` F1–F11 本地/远程 ALL PASS + F12 真实 Claude PASS + 跨机 C1–C5 ALL PASS、`make check`/Go tests 绿，见下方「As-built 注记」；CR-003 A–G 已关闭、Stage 1–3 已验收关闭（2026-12-16）；见 [acceptance.md](acceptance.md)
- 日期：2026-12-15
- 上游：[CR-003](../changes/CR-003-secretary-role.md)、[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[Stage1 角色/房间/交互](../stage1/README.md)（CR-003 增量见 Stage1 对应文档）
- 设计：[D1](../stage3/D1-architecture-overview.md)（领域/关系）、[D2 §15](../stage3/D2-runtime-adapters.md)（secretary 普通 agent）、[D3 §13](../stage3/D3-tools-api-contracts.md)（工具/API/权限/知识目录）、[D4 §9](../stage3/D4-storage-autogit.md)（schema/迁移）、[D5 §14](../stage3/D5-observability-security-packaging.md)（审计/安全）、[D6 §15](../stage3/D6-testing-ci-frontend.md)（测试/E2E）、[D7 §14](../stage3/D7-review-summary.md)（评审入口）、[D8 §17](../stage3/D8-hub-node-execution.md)（Node 边界）
- 目标：在 v1 中交付全局唯一的 **SECRETARY**——替 boss 管 leader 的沟通、节奏、记录与汇报；同时把“当前在哪（site）”、多 leader 全局会议、自由文档记忆、审计身份作为一等能力落地。
- 非目标：不做 v1.1/后置；不做排期/周期会议/录像/逐字稿；不做 away/followBoss 状态；不做额外 per-tool 权限硬闸门；不做一次性会议总结 LLM；不做 DB 记忆表/自动 curator；不做独立 secretary 服务；不做 Stage4 旧结构兼容读取（仅一次性创建 secretary 的回填）。

## As-built 注记（2026-12-16，主体已落；E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）

> 以下只记录本轮实际落地事实与验证口径；设计/验收目标仍是本文 §1–§8（§4 验收大纲为设计清单）。**2026-12-17 boss 验收通过 Stage 4（M7 在验收范围内）；Stage 4 已关闭，Stage 5 进行中**；见 [acceptance.md](acceptance.md)。

- **W1 数据 / schema**：M7 落地 `schema_v7.sql`（设计目标 v7；单 append-only；当时 `LatestVersion=7`）——删 `todos` / `boss_memories` / `subscriptions`，新增 `agent_sites`、`meeting_participants`，重建 `meetings`（去 `leader_id`）；`audit_log` 加 `delegated_by/source_room_id/source_message_id`；boss room / secretary 单例 partial unique；seed 9 个平台 skill（默认 5，含 `secretary-duty`）；消息 `author_kind` 支持 `secretary`、消息 kind 支持 `meeting_request`；旧数据不保留（旧 meeting/todo/memory/subscription 丢弃）。**当前 schema 为 v8**（2026-12-16 M6.5 追加 `schema_v8.sql`：`deliveries.seq` 回填 + `UNIQUE(agent_id, seq)`；`LatestVersion=8`，fresh DB v1→v8；E2E 29/29 按 v8 适配；M7 的 v7 是当时最新，与 M6.5 兼容）。
- **W2/W7 site 与 delivery**：每个 principal 恒有 site（`agent_sites`）；`GET /api/v1/sites`；打开/查看/Cmd+K/`room_read`/`acceptance_submit` 不切 site，发送/强制召回/会议出入场/显式 `room_enter` 才切；secretary 恒随 boss；`room_enter` 仅成员且 secretary no-op；delivery 仅 `site == room` 实时，否则 backlog，site 变更重算并过滤旧 site pending；SSE `site.changed`；成员关系仍限读写（secretary 不读 office/别的 agent 目录）。
- **W3/W5 secretary 与 boss room**：`GET/POST /api/v1/secretary`（无→404 `SECRETARY_NOT_CREATED`；重复/并发→409 `SECRETARY_EXISTS`；默认名 `Old Humpy`、默认 skills `["secretary-duty"]`；**只建不自动 start**；boss room 唯一、回填既有 leader/acceptance/open meeting 房并加 secretary 成员；boss/secretary site=boss room）；`POST /agents/{id}/restart`、`/reset-session`、`DELETE /agents/{id}`（secretary→403 `SECRETARY_UNDELETABLE`）；`GET /agents` 默认排除 secretary（`?role=secretary` 可取）；secretary 消息 `authorKind=secretary`、独立视图；`roleSecretary` prompt 默认与 Settings → Secretary 节。
- **W4 onboarding 门禁**：8 步（01–04 介绍→05 节点→06 必选 secretary→07 可选 leader→08 可选 project）；`PATCH /settings {onboarding.completed:true}` 缺 secretary→409 `SECRETARY_REQUIRED` 且不落盘；`/meta` 增 `needsSecretary`，`onboardingCompleted` 由 config + secretary 存在派生。
- **W6 会议**：`GET /api/v1/meetings`、`GET /meetings/{id}`、`POST /meetings/{id}/confirm`、`POST /meetings/{id}/close`、`POST /meetings`；`meeting_request` 仅 leader 在自己 leader 房发起（写卡+meeting requested，不建房不改 site）；confirm/create 同事务建 meeting room+participants+记 `pre_meeting_site_id`+全员入场；close：requested→cancelled、open→closed，仅仍在 meeting 者回 pre（pre 已关闭回 home）、已召回保留；幂等/状态冲突 `MEETING_STATE_CONFLICT`；纪要非闸门、无 summarizer；leader 房移除会议 tab；全局列表/导航与自动跳转已接。
- **W8 记忆 / 知识**：自由目录 `knowledge/agents/<agentId>/`、`knowledge/boss/`（+ 项目 `projects/<id>/knowledge/`，白板 `projects/<pid>/requirements/<rid>/board/<pageId>.md`）；`knowledge_list/read/write/append/delete/search` 6 工具（权限/路径穿越/符号链接/大小/大输出 tmp/autogit 覆盖）；`memory_capture` 与 `boss_memory_*` 及 `boss_memories` 表删除；项目 `kb_*`/FTS 不变；旧 `boards/` 不迁移。
- **W9 审计 / 权限**：secretary 服务端生成 `actor=secretary`、`delegated_by=boss`、`source_room_id/source_message_id`（客户端不可伪造）；消息 `authorKind=secretary`；`decision` 允许 boss/secretary（leader/niuma 禁止）；无额外 per-tool workflow 硬闸门（保留身份/成员/状态机/数据完整性硬约束）。
- **工具面**：生产 MCP 工具 **65**（52 + `knowledge_*` 6 + `agent_*` 7 + `settings_*` 2 + `meeting_confirm`/`meeting_create` 2 − memory 4；+ 测试专用 `test_sleep` 不计入生产面）。
- **W10 UI（前端还原）**：`web/` 整体换为 Stage 1 原型 IA/视觉（13 CSS + tokens 不动）：17 条路由（`/leaders`、`/leaders/:id/direct|acceptance|config`、`/secretary`、`/meetings`、`/meetings/:id(+/chat)`、`/projects*`、`/settings/:section?` 等）；Leader 列表+Secretary tab、Boss room、Leader 房/验收/Config/Team、全局 Meetings/会议房（board/chat/mobile）、Settings 11 节（含 Secretary）、Projects/Requirements/Knowledge/Board、Search/Cmd+K、SitePanel、`@`/`/skill` composer、cards-as-messages；保留技能仓库、LeaderConfig 全字段、team/nodes/projects/knowledge/board/acceptance 真实能力；旧页面/旧壳/todos web 代码删除。
- **路径/环境事实**：Hub agent token 文件 `agents/<id>.json`（不再是 `<id>/agent.json`）；tmp 输出 `<hubData>/tmp/<id>/.agent-groups/tmp`；自动启动的本地 node 数据目录 `<hubDataDir>-node`；旧白板 `boards/` 不迁。
- **验证结果（2026-12-16，含 M6 收口）**：`make check` 绿（`247d5f7`）；`go test ./... -count=1` 全绿；`gofmt`/`go vet` 干净；`go build ./...` 通过；`make build` 可用；`tokens.css` 与原型 diff 为空；`pnpm audit:spacing` 通过。**E2E 全量 29/29 passed**（23 个 spec 文件 / 29 tests，1.2m，exit 0；schema v8 适配后单 runner）：覆盖 8 步 onboarding + 06 必选 secretary、Leader 房/审批/验收、meeting request→confirm 自动跳→多 leader/site→close 回位、Secretary tab/boss room/site/SitePanel、@Secretary 冷召回+/skill、Settings Secretary、autogit/restart/embedded/migration v1→v8/team/office/OBS/ADMIN/skills/names/project/prompts/nodes。M6 收口后 distributed 不再只到 F4：**F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude Code sleep→wake 同 session PASS**（仅 Claude）；schema v8 持久 seq/replay 覆盖 F6–F8。证据：[evidence/README.md](evidence/README.md)、[M6-distributed-execution.md](M6-distributed-execution.md)。非阻塞观察：并发两个 E2E runner 时 SQLite 偶发 busy（建议单 runner）；MCP 1KB 截断需读 tmp；M6.4–M6.7 已收口（M6.6 的 Hub 重启 pending/replay 缺口已由 F8 补齐）；Cmd+K 知识全文、图片/富文本 token 后置。**自动化已验证；2026-12-17 已随 Stage 4 验收通过（Stage 4 关闭，Stage 5 进行中）**。
- **已知边界（随 Stage 4 验收接受，后续由 Stage 5 自举/发布处理）**：M6.4–M6.7 已随 M6 收口完成（不再列为后置）；仍后置：项目/知识 boss 全文搜索（Cmd+K 知识全文）、图片/消息富文本 token 后端契约；远程 tmp 跨机传输留 Stage 5；F12 只测 Claude（Codex/DSH/Pi 未跑，Pi 外部阻塞）；远程 Linux 验收为同机单 runner + fake runtime（非跨机 Hub↔Node、未跑远程真实 claude）；TLS 反代/守护进程为文档示例，真实证书/安装器/token 轮换留 Stage 5；并发 E2E 建议单 runner；CR-003 原设计中的 `MobileSecretary` 等已按原型落地，视觉走查与最终验收由 boss 确认。

## 0. 依赖与阶段门

```text
M6 分布式执行（已随 Stage 4 验收通过，2026-12-17：Node/WSS/Broker/placement/sleep/replay/revoke；范围不变）
  → M7 SECRETARY（CR-003，本文件）
  → Stage 5 v1 发布（文档/部署/验收必须包含 secretary）
```

- **M6 必须先完成（已满足：M6 2026-12-16 实现+验证完成）**：secretary 复用 Node runtime、placement、sleep/resume、delivery seq/replay（D8/D2）；M7 不重复做分布式执行，也不把 secretary 混进 M6.3–M6.7。
- **Stage 4 在 M7 完成前不关闭**；Stage 5 不开始。
- **CR-003 重新打开 Stage 1–4**：Stage1 角色/房间/交互文档、Stage2 ADR-0012、Stage3 D1/D2/D3/D4/D5/D6/D7/D8 增量、Stage4 本 M7 一起评审。Stage1 的 screens 更新由原型/Stage1 侧负责（本文件不复制）。
- 触发条件：M6 完成；文档与原型调整收尾；[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md) 与 Stage3 CR-003 增量设计已收敛（A–G 已关闭）。M6 完成后进入实现，A–G 结论不再重新发散。

## 1. 范围（本里程碑要交付什么）

1. **role=secretary**：一等、全局唯一、可配置的 agent；自己的 token/runtime/session；不是 leader/niuma；不进入 Agents 普通列表；不可删除；可启停/重启/重置会话。
2. **site=currentRoomId**：每个角色（含 boss）始终一个 site；只决定实时投递；membership 决定读写；强制召回/会议出入场/显式 `room_enter` 规则。
3. **room kinds**：`boss | leader | office | meeting | acceptance`（direct→leader、work→office；acceptance 保留）。
4. **onboarding 8 步**：01–04 介绍 → 05 节点 → **06 创建秘书（必选）** → 07 leader（可选）→ 08 项目（可选）；既有实例一次性创建秘书。
5. **boss room + 秘书 tab**：Leader 列表顶部固定秘书入口 → boss room；未读；打开不切 site；消息 authorKind=secretary；`@secretary` 仅 boss 触发；Cmd+K 仍搜索。
6. **全局会议 + 多 leader**：leader room 内 `meeting_request` → boss confirm → 全员入场/preMeetingSiteId → boss 前端自动跳转；多 leader/可选 niuma；仅 boss/secretary close；回位/保留；closed 历史可读；全局列表/导航；leader 房间无会议 tab；纪要 workflow 非闸门、无 summarizer。
7. **recall semantics**：boss 在 leader room 任意消息 → leader 召回；boss/secretary 找 leader → 召回；boss 找 secretary（恒随）；meeting @ 仅 boss/secretary + 当前会议成员；不拉非成员；niuma 无额外召回。
8. **memory free directories**：`knowledge/agents/<agentId>/`、`knowledge/boss/`、项目知识、白板目标归项目下；**删除 `boss_memories`**；无 open_items/leader_briefs/记忆表；`memory_capture`/`boss_memory_*` 移除；`knowledge_*` 工具；无 curator。
9. **permissions/audit**：secretary 与 boss 同级能力、无额外硬闸门；自己的 token；audit `actor=secretary/delegatedBy=boss/source`；消息 authorKind=secretary；`decision` 对 secretary 开放；Settings → Secretary。
10. **UI**：秘书 tab、boss room、site 展示、全局会议页、自动跳转、@secretary、Settings section、onboarding 8 步、knowledge 只读/周边（具体视觉由原型阶段定）。
11. **tests/acceptance**：单测、E2E 目标改写（E1/E10）+ M7 新用例、迁移/升级验证、验收矩阵、文档回写。

## 2. 工作流（Workstreams）

### W1 数据 / schema（D4 §9）

- 新增 `agent_sites`（含 `boss` 行）；room kinds 重映射与五类 room；`room_members.role=secretary`；`meeting_participants` + `pre_meeting_site_id`；`meetings` 重建（creator/participants/status/agenda/room_id；去掉 `leader_id`）；`messages.author_kind=secretary`、`kind=meeting_request`；`audit_log.delegated_by/source_room_id/source_message_id`；`agents.role=secretary` 单例 partial unique index。
- **DROP `boss_memories`**；不新建 open_items/leader_briefs/memory 表；`subscriptions` 退役（drop 或 reserved）；`kb_fts` 仍只项目 knowledge。
- 知识目录（`knowledge/agents/<id>/`、`knowledge/boss/`）与白板目标路径（`projects/<projectId>/requirements/<reqId>/board/<pageId>.md`，markdown 页）；`skills` seed `secretary-duty`；`config.toml [prompts] role_secretary`。
- Migration v7（append-only、事务、`.bak`、失败回滚）：kind 映射、`agent_sites` 回填、meetings 重建、drop `boss_memories`、audit 列、白板移动（若实施）、`.gitignore` anchored `/agents/` 确保 `knowledge/agents/**` 入 git；无 secretary 实例的一次性创建回填。
- 精确表数不预设；迁移后回写 D4/D7。

**验收**：迁移单测：fresh DB、旧库 fixture 升级、失败回滚、无 secretary 回填、`boss_memories` 不存在、`knowledge/agents` 在自动 git 中。

### W2 site / currentRoom 与 delivery（D1/D3 §13.1–13.3、D4 §9.2）

- `agent_sites` 读写服务；`whoami` 返回 `currentRoomId/currentRoom/homeRoomId/rooms`；`GET /sites`、agent detail `currentRoomId`；废弃 `activeRoomId`。
- 默认/允许集合（boss→boss room；leader→leader room；niuma→office；secretary 恒随 boss）；打开/查看/Cmd+K 不切 site；`room_enter` 显式且仅成员（secretary 无效）。
- `room_say` / boss 发消息：发送者 site=room（secretary 例外）；membership 校验；追平闸门；backlog 可读；非成员拒绝。
- delivery 选批：仅 `currentRoomId == message.room_id` 实时投递；其他 room 进 backlog；site 变化重算；与 M6.5 seq/ack/replay 对齐；旧 site pending 不误投。
- `site.changed` SSE；site 切换审计；secretary 跟随 boss 同事务。
- `acceptance_submit` 语义：建验收房/首卡**不切 site**；之后 boss/leader 在验收房发消息（含 decision）才切各自 site；关闭回该 leader 的 leader room；验收流程不改。

**验收**：site 真相表单测 + delivery/backlog 单测；E2E M7-E3；`GET /sites` 展示。

### W3 secretary 角色 / Settings / 生命周期（D2 §15、D3 §13.5、D5 §14）

- `role=secretary` 全局唯一；**有 name 展示名，默认 `Old Humpy`**（onboarding/Settings 可改/refresh，不改 role/id/site/审计）；agent 配置/审计；独立 token；不进 Agents 普通列表；无 niuma、无 leader todo/验收。
- `GET/POST /api/v1/secretary`（未创建 404；重复 409 `SECRETARY_EXISTS`）；一次性创建；不可删除（`SECRETARY_UNDELETABLE`）；`POST /agents/{id}/restart`、`reset-session`。
- Settings → Secretary：runtime/model/provider/system prompt/skills（默认 `secretary-duty`）/status/start/stop/restart/reset/site；改配置下次运行生效；切换 runtime 新 session 提示；重置会话保留文件知识；配置审计。
- `role_secretary` 提示词层 + `secretary-duty` 平台 skill seed；`promptDefaults.roleSecretary`。
- Node 放置按 M6：默认本地/自动；启动后锁定；secretary 在 Node 上普通执行。

**验收**：单例/并发/不可删/生命周期/配置审计单测；名称默认 Old Humpy + 可改/refresh；E2E M7-E6。

### W4 onboarding 8 步（D3 §13.7、D6 §15）

- 01–04 介绍 → 05 节点 → **06 创建秘书（必选，不能跳过）** → 07 首个 leader（可选）→ 08 首个项目（可选）。
- 06：选择名称（默认 **`Old Humpy`**，可编辑 / refresh，统一名称生成器）、已就绪 Node/runtime 的 runtime/model（预选默认）、system prompt 默认、skills 含 `secretary-duty`；成功完成态再继续；失败停留报错。
- 同一创建用例：建 secretary + boss room（boss+secretary）+ 加入所有既有 leader room / acceptance room / open meeting room。
- onboarding 完成时服务端要求 secretary 存在（缺失 → `SECRETARY_REQUIRED`）；既有已 onboarding 但无 secretary 实例：秘书 tab/Settings 一次性创建（走同一用例），不重跑 onboarding。
- 07/08 仍可跳过；06 不可跳过。

**验收**：单测 + E2E M7-E1/M7-E11；不能通过未创建 secretary 的 onboarding。

### W5 boss room + 秘书 tab（D1/D3 §13.7、D6 §15）

- boss room：持久、成员 boss + secretary、唯一；secretary 主入口/交付收件箱；未读标记；历史持久。
- Leader 列表最前固定秘书 tab（不是 leader row、不参与排序、不需搜索）；移动端同样顶部入口；打开的是 boss room；Cmd+K 仍全局搜索（非秘书入口）。
- 打开 tab/查看历史不切 site；boss 在 boss room 实际**发消息**才把 boss site 切 boss room，secretary 跟随；关闭页面不切。
- leader room 成员 = boss + leader + secretary；secretary 自动加入全部既有/新建 leader room；secretary 消息独立样式（“Secretary / 代表 boss”）；composer 支持 `@secretary`（仅 boss @ 触发召唤）。
- secretary 不在 Agents 普通列表；Settings → Secretary 独立 section；无“新建/删除 secretary”。

**验收**：E2E M7-E2/M7-E5；单测成员/未读/site 不切。

### W6 全局会议 + 多 leader（D3 §13.4、D4 §9.4、D6 §15）

- 全局会议入口/导航与列表（标题、参与人、状态、创建时间、可选项目；含 requested/open/closed）；leader 页面移除会议 tab；验收页面不变；closed 会议成员可打开读历史。
- `meeting_request`：仅 leader，仅 leader room；写 `meeting_request` 卡片 + leader meeting 待办；列 participants/主题/agenda/可选项目需求；**不建 room、不改 site**；leader 不能直接开/关；boss 可 confirm 或拒绝（拒绝/取消走 `meeting_close` requested→cancelled）。
- `meeting_confirm`（boss HTTP / secretary MCP）：建 meeting room + members（boss+secretary+多 leader+可选 niuma）；记录每个成员 `preMeetingSiteId`；全员入场；todo done；幂等；返回 roomId；**boss 前端自动跳转**（失败不跳）。
- `meeting_create`（boss/secretary 直接发起）：同创建/入场语义。
- `meeting_close`（仅 boss/secretary）：open→closed：仅 site 仍在 meeting 的成员回 pre；已召回/切走者保留 site；pre 已关闭回 home；room 只读、历史可查、全局列表保留；requested→cancelled；不校验纪要。
- 多 leader 同会；v1 所有会议含 boss+secretary；无嵌套会议（meeting room 里不能再发起/创建另一个会议）；纪要/结论 = secretary 按 skill 产出（room 消息 + 关联项目知识 markdown）；**不新增一次性总结 LLM/summarizer/表/接口**；`minutes/decisions/unresolved` 可选且非 close 前置。
- `POST /rooms/{id}/close`：meeting 用会议 close；acceptance 沿原流程；其它 kind 拒绝。

**验收**：状态机单测 + E2E M7-E4/M7-E8；会议列表/自动跳转/回位/多 leader。

### W7 召回语义（D3 §13.3、D6 §15）

- boss 在 leader room 发任何消息 → 该 leader 强制召回（site=leader room）。
- boss/secretary mention 共享 room 中的成员 → 被 mention 的成员 site=room（目标须是成员；meeting 仅当前会议成员；非成员不被拉入）。
- meeting room @：只有 boss/secretary 触发，可召回任何当前会议成员（leader/niuma）。
- boss 找 secretary：secretary site 恒随 boss，@ 是唤醒/交付；leader 的 @secretary 不算召唤。
- niuma 无额外强制召回（office/meeting 之间仅会议或显式 room_enter）。
- 召回不改 membership；不能把非成员拉进 room；审计 + `site.changed`；被召回者原 room 留 backlog。

**验收**：单测（每触发/边界/非成员/权限）+ E2E M7-E3/M7-E5。

### W8 自由文档记忆（D3 §13.6、D4 §9.5）

- 目录：`knowledge/agents/<agentId>/`、`knowledge/boss/`、`projects/<projectId>/knowledge/`、白板目标 `projects/<projectId>/requirements/<reqId>/board/<pageId>.md`；无 `knowledge/secretary/`。
- 权限：agent 目录 owner rw、boss r、其他不可读；boss 目录 secretary w、boss+leader r（secretary 为写/维护需读）；项目/白板沿用项目权限（secretary boss 级）。
- 通用 `knowledge_list/read/write/append/delete/search`；移除 `memory_capture`/`boss_memory_read|add|update`；`kb_*` 项目知识不变；路径校验、防穿越；大输出 tmp 规则；写入触发 autogit。
- **DROP `boss_memories`**；无 open_items/leader_briefs/记忆表；无 curator/自动注入；对话上下文仍 runtime session；重置会话不清文档。
- open items / leader briefs 在 `knowledge/agents/<secretaryId>/` 由 `secretary-duty` 约定（不做 DB schema）。
- secretary 写 `knowledge/boss/`（偏好）；boss 可读 secretary 的 briefs/open items；leader 可读 boss 偏好。
- 白板保持 markdown 页/块/`^id`，不改成 JSON；目标归项目下（M7 迁移）。

**验收**：权限/路径/迁移/autogit 单测 + E2E M7-E7；确认无 memory 表/无 curator。

### W9 权限 / 审计（D3 §13.5、D5 §14）

- secretary 能力 ≈ boss：agent/项目/需求/任务/房间/会议/知识/白板/skills/设置；**不额外做 per-tool 硬闸门**；规则在 prompt/`secretary-duty`/hard rules。
- 自己的 token（不持有/不冒用 boss）；消息 authorKind=secretary；`decision` 允许 secretary（leader/niuma 仍禁止）；`meeting_*` 角色约束；membership 仍限读取；`knowledge_*` 权限。
- 审计：`actor=secretary`、`delegated_by=boss`、来源 room/message；高风险（删 agent、验收/审批、改 prompt/skills、关会）保留 boss 原指令引用；`source_*` 服务端生成不可伪造；Settings/config 变更走 `agent_config_audits`。
- 不加“删除前必须确认”“无纪要不能关会”等 hard gate；不做新审批弹窗；不新增 secret 字段暴露。
- 排障路径/日志字段（D5 §14.3）；无新进程/打包。

**验收**：单测审计/身份/越权；E2E M7-E9；日志/审计字段核对。

### W10 UI（D6 §7）

- 秘书 tab（Leader 列表最前、未读、移动端）；boss room；site 展示（每角色；`SiteBadge`/`SitePanel` 或原型定）；全局会议页（列表/详情/确认/关闭/自动跳转）；`MeetingRequestCard`；`SecretarySettingsSection`；`@secretary` composer；secretary 消息样式；`KnowledgeDocsPanel`（可选）；onboarding 8 步。
- leader 页面移除会议 tab；acceptance 页面不变；Cmd+K 仍搜索；`RoomTabs` 不再聚合 meeting。
- site store：打开 room 只改选中；发送才写 site；SSE `site.changed`/`meeting.updated`；会议 confirm 成功用返回 roomId 导航，失败不跳；不要用 `room_enter` 做页面切换。
- 具体视觉/布局（tab 样式、site 位置、会议列表筛选、移动端细节）由原型阶段定；本里程碑只要求交互语义与 E2E 可测。

**验收**：E2E M7-E1/E2/E4/E6 + 人工视觉走查。

### W11 测试 / 验收（D6 §15）

- 单测：见 D6 §15.1（secretary 生命周期、onboarding、site 状态机、site×delivery、rooms、meeting、强制召回、知识/记忆、审计/身份、迁移 v7、既有回归）。
- E2E：E1 重写为 8 步；E10 替换为全局多 leader 会议；新增 M7 用例（D6 §15.2 为设计清单）——**2026-12-16 最终落地 23 个 spec 文件 / 29 tests，29/29 passed**（旧 21 条重写/扩展 + M7 用例）；详见 [stage4/README.md](README.md) 与 D6 §15。
- 迁移/升级：旧库 fixture（无 secretary）→ 一次性创建 → 回填；`boss_memories` 删除；白板路径迁移（若实施）。
- 回归：既有 21 E2E 基线在适配 setup/room kind 后全绿；acceptance 流程（含 secretary 成员、niuma 不可）回归。
- 手工走查：onboarding 06、秘书 tab/boss room、site、会议请求→确认→自动跳→多 leader→close、Settings、知识目录；4 runtime 真机 smoke 仍按既有里程碑（secretary 可任选已有 runtime 做最小 smoke）。
- 分布 flow：复用 M6 harness；如 M6 placement 已支持，补 secretary 在 Node 上 start/deliver/sleep/resume 最小 flow。
- 文档：D1–D8/D4/D3/D6/D7 回写 as-built；Stage4 README/ROADMAP 状态（ROADMAP 由 root 维护）；`docs/stage1` 由 Stage1 侧同步。

## 3. Flow 验收矩阵（M7，目标；不跑 UI 的用单测/headless/手工）

| ID | Flow | 通过标准 |
|---|---|---|
| M7-F1 | onboarding 8 步 + 秘书单例 | 06 必选不可跳过；失败停留；成功后唯一 secretary、boss room、leader room 三人；已有实例一次性创建只成功一次 |
| M7-F2 | Settings → Secretary | runtime/model/provider/prompt/skills 可改并审计；默认 secretary-duty；start/stop/restart/reset；切 runtime 新 session；不可删；无多实例入口 |
| M7-F3 | secretary tab / boss room / site | 顶部 tab、未读、打开 boss room；打开不切 site、发消息才切；secretary 跟随 boss；Cmd+K 仍搜索 |
| M7-F4 | site 状态机 | 默认/允许集合正确；打开/读/`room_read` 不切；发送/召回/会议/`room_enter` 切；secretary 恒随 boss；niuma 不可 acceptance |
| M7-F5 | site×delivery | 仅 site room 实时投递；其他 backlog 可读；site 变化重算；不丢不重；旧 site pending 不误投 |
| M7-F6 | meeting request→confirm→auto-jump | request 卡+待办；confirm 建 room；全员入场+preMeetingSite；boss UI 自动跳；失败不跳；幂等 |
| M7-F7 | 多 leader meeting + close | 多 leader/可选 niuma；仅 boss/secretary close；仅仍在 meeting 者回 pre；已召回保留；closed 只读历史；全局列表 |
| M7-F8 | recall / @secretary | boss leader room 任意消息；boss/secretary mention 召回；meeting @ 仅 boss/secretary 当前成员；不拉非成员；@secretary 仅 boss 触发 |
| M7-F9 | memory 自由目录 | 目录/权限正确；`boss_memories` 不存在；无 memory/open-item 表；knowledge_* 可用；autogit 覆盖；无 curator |
| M7-F10 | 无 summarizer / 纪要非闸门 | 无纪要可 close；没有一次性总结 LLM/job/表/接口；纪要只来自 room 消息/项目知识 |
| M7-F11 | 审计 / 安全 | 自己的 token；authorKind=secretary；audit actor=secretary/delegatedBy=boss/source；`decision` 身份正确；无额外 hard gate |
| M7-F12 | acceptance 回归 | boss/leader/secretary 可处 acceptance；niuma 不可；通过/打回/关闭/回退沿用原流程 |
| M7-F13 | 旧数据 → M7 一次性创建 | 旧数据（无 secretary）升级；秘书 tab 一次性创建；leader/acceptance/open meeting 回填；boss/secretary site=boss room；不产生第二个 |

## 4. 验收大纲（CR-003 G.6 + 实现细化）

- [ ] onboarding 第 06 步必须创建 secretary；不能跳过；失败停留；完成后唯一 secretary、boss room、leader room 三人成员；既有 leader room 也加入 secretary；后续新建 leader room 自动包含；
- [ ] Settings → Secretary 可改 runtime/model/provider/system prompt/skills（默认 secretary-duty）/状态；可启动停止重启、重置会话；切换 runtime 新 session 提示；无新建/删除；不可删除 API 拒绝；
- [ ] Leader 列表顶部秘书 tab；进入即 boss room；未读；移动端；Cmd+K 仍搜索；secretary 不在 Agents 普通列表；
- [ ] site：boss/leader/niuma/secretary 每个角色显示当前 room；打开/查看/Cmd+K 不切；发消息/召回/会议出入场/room_enter 才切；boss 非房间页面保留上一 site；boss 进入 leader room 不切 leader；secretary 恒随 boss；
- [ ] leader room、meeting room、acceptance room 有 secretary；acceptance 房 niuma 不可；secretary 消息 authorKind/样式；只有 boss @ 触发 secretary；leader @ 不算召唤；
- [ ] 会议：leader request → boss 确认 → 自动跳转 → 全员入场 → 多 leader → close → preMeetingSite 回位/已召回保留 → 历史可查；leader 不能开/关；closed 只读；全局列表；leader 房间无会议 tab；无一次性总结 LLM；
- [ ] 会议纪要为 prompt/skill workflow；无纪要仍可 close（无 hard gate）；纪要落 room/项目知识（如关联）；
- [ ] 强制召回：boss leader room 任意消息 → leader；boss/secretary 找 leader → 召回；boss 找 secretary；meeting @ 仅 boss/secretary 当前成员；不拉非成员；niuma 无额外召回；
- [ ] secretary 可在 boss room/leader room 工作；去别处办事不改 site；读/发言不改 site（secretary 例外说明）；backlog 可读；
- [ ] 记忆：`knowledge/agents/<agentId>/`、`knowledge/boss/`、项目知识目录正确；无 `knowledge/secretary/`；无 `boss_memories`；无 open_items/leader_briefs 表；`memory_capture`/`boss_memory_*` 移除；无自动 curator；`knowledge_*` 权限正确；白板目标归项目下且 markdown 页；autogit 覆盖；
- [ ] 审计：actor=secretary、delegatedBy=boss、来源 room/message；高风险原指令引用；消息 authorKind=secretary；secretary 自己的 token（无 boss token）；
- [ ] 权限：secretary 与 boss 同级、无额外硬闸门；`decision` 可代表 boss 但 author 仍 secretary；leader/niuma 不能 decision；不额外弹确认窗；
- [ ] acceptance：既有验收流程（submit/decision/close/rollback）回归；membership 含 secretary；niuma 不可；
- [ ] 迁移/升级：drop `boss_memories`；kind 映射；agent_sites 回填；旧实例一次性创建；`knowledge/agents` 进 git；无旧结构兼容承诺（Stage4 未发布）；
- [ ] 质量：`make check` 绿；M7 新增/改写 E2E（21 基线 + M7）全绿并回写数量；无 flaky；D8/M6 flow 回归；文档 as-built 回写；
- [ ] 文档：D1/D2/D3/D4/D5/D6/D7/D8、Stage3 README/plan、Stage4 README/M7、Stage1 角色/交互（由 Stage1 侧）同步；ROADMAP 由 root 更新；
- [ ] boss 手工走查通过后，Stage 4 才可重新标记完成。

## 5. 退出标准与 Stage 门

- **Enter**：M6 完成；CR-003 经 boss 批准；ADR-0012 与 Stage3 CR-003 增量设计经评审；Stage1 角色/房间/交互增量同步；无 A–G 未决项。
- **Exit**：
  1. W1–W11 全部落地并有证据（单测/迁移/E2E/手工走查）；
  2. `make check` 绿；M6 分布式 flow 回归绿；E2E 目标（21 基线适配 + M7 新增）全绿（实际数量以实施后为准并回写）；
  3. M7-F1–F13 有自动化或明确人工证据；
  4. 验收大纲逐项有证据；`boss_memories` 已删除；无 summarizer；无 DB 记忆；
  5. review 材料完成、boss 确认；
  6. 文档 as-built 回写完成。
- **Stage 门**：M7 完成后 Stage 4 才关闭；Stage 5 v1 的文档/部署/验收必须包含 secretary（08 创建、秘书 tab/boss room、site、会议、知识目录、审计）；Stage 5 不得把 secretary 标为 v1.1/后置。
- **不通过条件**：onboarding 可跳过 06；存在第二个 secretary；site 仍由打开房间切换；预约/纪要成为 close 硬闸门；`boss_memories` 仍作为目标表存在；出现一次性总结 LLM；acceptance 流程退化。

## 6. 风险与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| site×delivery 与 M6.5 replay 交叉 | 丢/重投、旧 site pending 泄漏 | M6 先完成；delivery 以 site+seq 重算；专项单测/E2E；旧 site 不投 |
| secretary site 与 boss 不一致 | presence/召回错 | 同事务写 `agent_sites`；不变式测试；`site.changed` |
| 会议 preMeetingSite 回退边界（召回/验收关闭/重叠） | site 指向已关闭 room | 只回仍在 meeting 者；pre 已关闭回 home；测试覆盖 |
| 多 leader 会议并发/重复确认/重复关闭 | 重复建 room、双 close | 幂等 + 状态机 + `MEETING_STATE_CONFLICT`；事务 |
| prompt-only 规则被违反（越权删除/改配置/裁决） | 高风险操作 | 按 CR 不设硬闸门；secretary-duty + 审计 actor/delegatedBy/source/原指令；接受 residual risk |
| 自由文档权限/路径穿越 | 数据泄漏 | root+path 校验、符号链接防逃逸；权限矩阵单测；`knowledge/agents` 隔离 |
| 无 DB 索引/无 curator | 搜索慢/文档乱 | 文件遍历；skill 约定；M7 压测；项目知识仍 FTS |
| 迁移 v7 / gitignore | 数据/知识丢失 | 迁移测试；anchored `/agents/`；备份 `.bak`；一次性创建回填 |
| acceptance 与 site 交互 | 既有 E5 退化 | acceptance 保留合法 site、membership 与关闭/回退原流程；M7-E10 回归 |
| UI 打开/发送语义混淆 | 误切 site | 前端只用发送/服务端事件写 site；打开仅选中；E2E 明确“打开不切、发送才切” |
| 移动端秘书入口/未读 | 可发现性 | 列表顶部固定；未读；原型走查 |
| 旧数据/旧测试依赖 | 回归噪声 | Stage4 未发布；按 M7 适配 setup/room kind；明确无旧结构兼容 |

## 7. 交付物

- 代码：migration v7、`agent_sites`、room kinds、meeting 状态机/API/工具、secretary singleton/onboarding/settings、`knowledge_*`、audit 列、`secretary-duty` seed、UI（秘书 tab/boss room/site/会议/Settings/onboarding/knowledge）。
- 测试：单测（D6 §15.1）、E2E 改写/新增（D6 §15.2）、迁移 fixture、M6 flow 回归；验收记录。
- 文档：D1–D8 增量回写 as-built、Stage3 README/plan、Stage4 README、ROADMAP（root）、Stage1 同步（Stage1 侧）、Stage5 引用。
- review：M7 代码 review 材料（按 Stage4 既有 review 体系补充 domains/flows），boss 确认。

## 8. 实施顺序建议（M6 完成后）

1. 评审冻结 CR-003 增量（ADR-0012 / D3 §13 / D4 §9）；确认 M7 入口。
2. W1 schema v7 + W2 site 核心（含 delivery 过滤/backlog）先落；建立 site 真相表单测。
3. W3 secretary 单例/生命周期 + W4 onboarding 06 + W5 boss room/秘书 tab（先打通“能建、能进、能发”）。
4. W6 会议（request/confirm/close/preMeetingSite/全局列表/自动跳转）+ W7 召回。
5. W8 memory 目录 + W9 审计/权限（与 W3 同步）；W10 UI 收尾。
6. W11 测试/迁移/回归 + 文档回写 + boss 走查 → Stage 4 关闭 → Stage 5。
