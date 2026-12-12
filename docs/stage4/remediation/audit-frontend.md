# 前端规格审计（audit-frontend）
> 历史基线说明：本文是 2026-12-10 整改审计快照；2026-12-12 Skills v2 已实现统一仓库/选择/热更，当前行为见 `docs/stage4/review/domains/24-domain-agents.md` §11 与 `flows/38-flow-prompt-skill.md`。

- 对应提交：`2b98148`（2026-12-10 工作区；Stage 4 remediation 起点）
- 范围：`web/src/**`（Vue 3 + TS 前端）与 `test/e2e` 既有覆盖；只审计、不改代码
- 契约来源：D1（架构/领域/生命周期/数据流/版本）、Stage1 screens（产品交互，团队/leader-config/leaders）、D3 §3 Boss API + §2.1 工具面 + §2.7 角色权限、D6 §7（前端工程/路由/状态/组件/测试）
- 状态图例：✅ implemented ｜ 🟡 partial ｜ ❌ missing ｜ ⚠️ deviation；`待核对` = 契约或后端形状未定
- 方法：逐条读契约 → 在 `web/src` 定位实现 → 用 grep testid/路由/API 调用核对 E2E 可断言性；不确定处标 `待核对`，不臆造

## 0. 结论摘要

- **M1–M5 的直聊/卡片/验收/项目/知识库/白板/会议/设置主链路已实现**，D6 路由全部存在、`pnpm typecheck`/`build` 可用、65 个 testid 已被 E2E 使用（部分）。
- **Stage 4 未通过的关键缺口集中在 P0 产品能力**：① 团队 / niuma 管理与配置 UI 完全缺失（D1 §3.2 团队域 + Stage1 `team.md`/`leader-config.md`）；② 房间切换不完整（仅 meeting/acceptance 跳转 tab，direct 硬编码；`room_enter`、多房间/工作房间不可达）；③ workspace/worktree 无展示（agent.workspace 字段已归一化但仅被当作列表兜底文案）；④ D2 §8.1「未回复」状态与重试无 UI；⑤ D6 组件边界与 E2E 断言有偏差。
- 审计项：D1/Stage1 10 项（✅3 / 🟡4 / ❌3）、D3 API 8 组（✅6 / 🟡2）、D6 17 项（✅8 / 🟡6 / ⚠️3）、专项 6 项（🟡4 / ❌2）。

## 1. D1 / Stage1 UI 要求审计

> 说明：D1 没有独立「UI 契约」章节；D1 §7 是版本与兼容策略，其 UI 落点仅为设置页版本展示。UI 契约以 Stage1 screens（产品交互）+ D3 §3（数据/接口）+ D6 §7（前端工程）为准。D1 的 UI 可观察面主要来自 §3.2 领域边界、§3.4 领域关系、§5.2 生命周期、§6.1–§6.4 数据流。

| # | 要求（来源） | 实现位置 | testid / E2E | 状态 | 缺口 |
|---|---|---|---|---|---|
| D1-1 | boss → leader → niuma 团队层级在 UI 可见（D1 §3.2/§3.4；Stage1 `team.md`） | `pages/LeaderPage.vue`、`components/leader/LeaderIndex.vue`、`stores/agents.ts` | `leader-row`（E1/E2/E4/E10） | ❌ | 列表把 `GET /agents` 全量平铺，未按 `role` 过滤/分组；niuma 一旦返回会被当成 leader 行；无团队面板 |
| D1-2 | leader 配置：基础/提示词/Skills/工具与权限/团队（Stage1 `leader-config.md`） | 无 | 无 | ❌ | 无配置页/入口；`PATCH /api/v1/agents/{id}/config` 已在 `api/agents.ts:patchAgentConfig` 定义但零调用 |
| D1-3 | niuma 列表/状态/当前任务/启停/配置（Stage1 `team.md`） | 无 | 无 | ❌ | 依赖 hub-backend 的 boss 侧团队 API（`待核对`，见 §6）；当前仅有 `GET /agents` 可读出 niuma 基本字段 |
| D1-4 | agent 生命周期状态展示（D1 §5.2：created→starting→idle/running/stalled/stopped/error/archived） | `lib/agent.ts:statusLabel/agentStatusDot`、`components/ui/StatusDot.vue` | 无专测 | 🟡 | 状态映射齐全，但 `stalled` 仅显示「无响应」，无重试动作；`created/starting` 无进度感；缺 `AgentStatus` 组件 |
| D1-5 | 直聊消息/审批/知会/裁决卡（D1 §6.1/§6.2） | `pages/LeaderPage.vue`、`components/room/{MessageItem,ApprovalCard,NoticeCard,DecisionCard,AcceptanceCard}.vue`、`lib/cards.ts` | `message-item`/`approval-card`/`decision-card`/`notice-card`/`decide-*`（E2/E4） | ✅ | 裁决后卡片状态派生、todo 关闭、SSE 实时都可用 |
| D1-6 | 待办唯一 + 需要你处理入口（D1 §6.2、Stage1 `leaders.md`） | `LeaderPage.pendingRoom`、`components/leader/LeaderIndex.vue:todoFor` | `pending-room-banner`/`pending-room-link`（E10） | 🟡 | meeting/acceptance 有直达入口；审批仍在直聊（符合设计），但无「处理完自动切下一个」；room_enter/工作房间待办不展示 |
| D1-7 | 房间模型：direct/meeting/acceptance/work 可见与切换（D1 §3.2 rooms；Stage1 `leaders.md` 房间 tab） | `components/room/DirectRoom.vue:tabs/selectTab`、`pages/{MeetingRoomPage,AcceptanceRoomPage}.vue` | `chat-panel`/`meeting-page`/`acceptance-page`（E5/E10） | 🟡 | tab 只按 kind 取第一个房间（多会议被折叠）；direct 用 `model-value="direct"` 硬编码；点击非 direct 即离开 leader 页（非原页切换）；`kind=work` 无入口；无「活跃房间/room_enter」概念 |
| D1-8 | 版本/兼容信息展示（D1 §7）：产品版本、API/schema 版本 | `pages/SettingsPage.vue` §关于 | `settings-panel` | ✅ | 展示 `meta.version/apiVersion/db_schema_version`；无「检查更新」能力（D1 也未要求） |
| D1-9 | 自动 git 状态可观察（D1 §6.4、D4） | `pages/SettingsPage.vue` 数据区、`api/autogit.ts` | `settings-autogit-status` | ✅ | 显示 initialized/最近 commit/lastError；无 commit 历史列表（可接受） |
| D1-10 | 验收闭环（D1 §3.2 acceptance；Stage1 `acceptance-room.md`） | `pages/AcceptanceRoomPage.vue`、`components/room/AcceptanceCard.vue` | `acceptance-card`/`acceptance-accept`/`acceptance-closed`（E5） | ✅ | 证据/怎么验证/已知限制渲染；打回必填原因；通过后房间只读 |

## 2. D3 §3 Boss API / §2.1 工具使用审计

| API/工具组 | UI 使用位置 | 状态 | 说明 |
|---|---|---|---|
| `/health` | 无 | ✅ | 前端不需要调用（SSE/请求即可探测）；无浪费 |
| `/meta` | `stores/meta.ts`、`SetupPage`、`SettingsPage`、`GlobalNav` | ✅ | runtime 检测/数据目录/log 路径/版本均已消费；`logs.*` 仅设置页展示 |
| `/agents` CRUD + start/stop | `stores/agents.ts`、`CreateLeaderDialog`、`SetupPage` | 🟡 | 创建 leader/启停可用；`GET /agents/{id}`、`PATCH config` 未用；无 niuma 创建（无 boss 端点，`待核对`） |
| `/rooms`（list/detail/messages/post/close/events） | `stores/rooms.ts`、`DirectRoom`、`MeetingRoomPage` | 🟡 | direct/meeting/acceptance 消费完整；`kind=work` 未消费；房列表按 agent 过滤后未渲染成「房间切换」 |
| `/todos` | `stores/todos.ts`、`LeaderIndex`、`LeaderPage` | ✅ | pending/all 状态、kind 映射、`context.roomId` 直达已用 |
| `/projects`、`/requirements`、`/tasks` | `stores/projects.ts`、`ProjectsPage`、`ProjectPage` | ✅ | 需求树/任务 branch/MR/依赖/负责人已展示（MR 是纯文本，非链接） |
| `/knowledge/tree|file`、`/boards/{reqId}` | `KnowledgePage`、`BoardPage` | ✅ | 文件树+阅读、白板页/块/跨页引用/warnings 只读渲染 |
| `/settings`、`/token/rotate`、`/autogit/status` | `stores/settings.ts`、`SettingsPage` | ✅ | PATCH 显式保存、restartRequired、token 轮换先停 SSE 再换 token |
| MCP 工具面（UI 间接依赖） | 卡片/验收/会议/知识库/白板/容器产物 | 🟡 | UI 不直调 MCP；`worker_*`、`room_enter`、`task_assign/status/note` 后端未实现（task-13），对应 UI 无法接线；`system.notice` 无发布点，前端仅防御性处理 |

## 3. D6 §7 前端工程 / 测试审计

| # | D6 要求 | 实现位置 | 状态 | 差异 |
|---|---|---|---|---|
| D6-1 | 技术栈 Vue3+TS+Vite+Pinia+Router，无 SSR | `web/{package.json,vite.config.ts}`、`src/main.ts` | ✅ | 符合 |
| D6-2 | 构建到 `web/dist` → `go:embed`，SPA fallback，hash 资源 | `Makefile`、`internal/hub/static.go`、`web/vite.config.ts` | ✅ | 前端侧 base=`/`、history 模式，与 `newSPAHandler` fallback 匹配；E2E 未走内嵌产物（lead task-16） |
| D6-3 | API client 边界：token、clientRequestId、统一错误码、超时 | `src/api/{client,auth}.ts`、领域 `api/*.ts` | ✅ | 手写 union 与 Go 常量对齐；无 CI 比对（D6 要求，lead 负责） |
| D6-4 | SSE：fetch+ReadableStream、Authorization、Last-Event-ID、指数退避 | `src/api/sse.ts`、`stores/events.ts` | ✅ | 未用 EventSource；心跳/重连/after+Last-Event-ID 均实现 |
| D6-5 | 路由与页面（8 条） | `src/router.ts`、`src/pages/*` | 🟡 | 8 条全有；但 leader 页无「未回复状态」，房间切换为跨页跳转，board 只读（D6 写「渲染与编辑」→ 与 D3/hub M4 只读冲突，`待核对` 以哪份为准） |
| D6-6 | 状态：SSE 增量 + REST 补拉、seq 去重、卡片派生、乐观+重试 | `stores/{rooms,events}.ts` | 🟡 | 去重/派生/乐观重试 ✓；REST 补拉只在 3 个房间页的 live 转换时做，无 gap/resync 信号；项目/知识/白板不参与 SSE（合理） |
| D6-7 | 断线指数退避 + Last-Event-ID 补拉；未回复/失败状态按 D2 §8.1 | `api/sse.ts`、`lib/agent.ts` | 🟡 | 断线重连 ✓；失败消息可重试 ✓；**「未回复（deliveredNoReply）」无 UI**，后端也未实现提醒流程 |
| D6-8 | 组件边界：LeaderRow/RoomTabs/MessageCard/AcceptanceCard/DecisionBlock/Composer/AgentStatus/RuntimeBadge/EmptyState/ErrorBanner | `components/**` | ⚠️ | 自有拆分：LeaderRow=LeaderIndex 内联行；RoomTabs 缺失（`ui/Tabs` 内联）；MessageCard 拆成 Approval/Notice/Decision 三件；AgentStatus/RuntimeBadge 缺失（StatusDot+文本内联）；其余 EmptyState/ErrorBanner/Composer/AcceptanceCard ✓ |
| D6-9 | 前端不写单测；PR 只 typecheck+build | `web/package.json` | ✅ | `pnpm typecheck`、`pnpm build` 绿；无 test script（符合） |
| D6-10 | E1–E10 覆盖：E1/E2/E4/E5/E10 UI 化；E6/E7/E8/E9 API/FS | `test/e2e/tests/*` | 🟡 | 均存在并通过；断言与 D6 表格有差异（见 §4.6） |
| D6-11 | E2E 用「真实 web 构建产物」 | `playwright.config.ts:webServer` | ⚠️ | 实际为 `pnpm dev`（Vite 5273），非 `web/dist`/hub 内嵌；lead task-16 负责 |
| D6-12 | 视觉/响应式按 Stage1 里程碑人工走查 | `src/styles/*`、`mobile.css` | 🟡 | 桌面/手机主要页面可用（此前人工截图核对过）；团队/配置页不存在；无自动化视觉基线 |
| D6-13 | 错误文案不出现内部码/堆栈；失败不丢输入；危险操作二次确认 | `api/client.ts:errorMessage`、`ConfirmHost.vue`、`drafts.ts` | ✅ | 草稿按 leader+房间持久化；token/验收/会议有二次确认 |
| D6-14 | 深链/刷新/手机返回可用（Stage1 leaders.md 深链） | `router.ts` | 🟡 | `/rooms/meeting|acceptance/:id` 深链 OK；leader 房间深链为 `/ + ?leader=`（Stage1 的 `#/leaders/<id>/<room>` 未采用）；无统一「leader+room」路由 |
| D6-15 | 无障碍：键盘、label、焦点、对比度 | 各页面 | 🟡 | 表单 label/键盘 Enter/Esc/焦点基本可用；未系统验证 WCAG；tab 语义已有 |
| D6-16 | 主题/暗色（Stage1 19） | `stores/ui.ts`、`styles/app-extra.css` | ✅ | html[data-theme] 切换、localStorage 持久化 |
| D6-17 | 浏览器通知（Stage1 19；D6 未强制） | 无 | 🟡 | 未实现（Stage1 要求）；Stage4 未列入 M1–M5，属产品定义遗漏，登记 gap |

## 4. 专项检查（lead 指定）

### 4.1 团队 / niuma 管理 UI —— ❌ missing（P0）

- 现状：`stores/agents.ts` 已能拿到全部 agent（含 `role`、`leaderId`），`LeaderIndex` 未区分角色；无 niuma 面板/配置/启停/创建入口。
- 契约：Stage1 `team.md`（列表/状态/当前任务/启停/配置/创建）+ `leader-config.md`（配置页左目录：基础/提示词/Skills/工具权限/团队）；D1 §3.2 团队域、D3 §2.7 worker_* 仅 leader 工具。
- 阻塞：D3 只定义 agent 侧 `worker_*`，**没有 boss-token 的团队 HTTP API**（创建/停止/配置/列子 agent）；`待核对` hub-backend 是否随 task-13 增加 boss 端点。计划见 §5（组件与数据适配层先行，形状发布后接线）。

### 4.2 room_enter / 房间切换 —— 🟡 partial

- 后端：`room_enter` 工具未实现（task-13 范围）；D3 §2.7 定义为 agent 切换活跃房间/订阅，**不是 boss HTTP API**；boss 端「切换房间」只能靠房间列表 + 进入对应房间页。
- 前端：`DirectRoom:tabs` 只列 meeting/acceptance 各一个（`Map<kind,room>` 折叠同 kind 多房间），direct 硬编码 active；work 房间无路由/入口；没有「当前活跃房间」指示。
- 结论：需要「房间选择器」UI（列全部 rooms：direct/meeting/acceptance/work，点非 direct 进入对应页面），`room_enter` 若最终是 agent-only，则 boss UI 不直接调用（`待核对` lead 意图）。

### 4.3 workspace / worktree 展示 —— 🟡 partial / ❌ missing

- 数据：`Agent.workspace` 已在 `api/agents.ts:normalizeAgent` 归一化；`Task.branch/mrUrl/dependsOn` 已在项目页任务详情展示（`ProjectPage.vue`）；`AcceptanceCard` 展示分支/commit 引用。
- UI：agent workspace 仅在 `LeaderIndex:summaryFor` 作为「无待办」兜底文案出现（不当用途）；设置页 Agents 行省略 workspace；无 worktree/branch 视图、无 workspace 路径复制/打开。
- 后端字段：D1 §3.2 workspace 域只在 infra 层管理 clone/worktree，无 boss 读 API 暴露 worktree/branch；`待核对` hub-backend 是否会补 `workspace` 相关字段（task-13 runtime 侧也只是 AgentSpec cwd）。

### 4.4 SSE resync —— 🟡 partial

- 已实现：`fetch+ReadableStream`、`?after=&token=`、`Last-Event-ID` header、15s 心跳忽略、指数退避+抖动、`online/offline` 事件触发重试。
- 缺口：无「事件缺口/重放不足」信号（服务端 ring 1024 超限无提示，D6/D5 known limit #8）；重连仅 Leader/Acceptance/Meeting 三页做 `syncMessages`，projects/knowledge/board/settings 不订阅 SSE（合理）；无全局「正在补拉」状态；`liveCount` 仅用于页面自判，没有统一的 resync 完成事件。
- 建议：events store 暴露 `resyncEpoch`/`connectedAt`，页面用统一 hook 补拉 + 轻提示；后端若加 resync 事件则接入。

### 4.5 内嵌 SPA 场景下的路由/构建适配 —— ✅ 前端侧 OK，E2E 待补

- `router.ts`：`createWebHistory()`（base `/`），无 hash；`internal/hub/static.go:newSPAHandler` 对非文件路径 fallback `index.html`（`static_test.go` 覆盖 root/深路径/no-store/非 GET）；`vite.config.ts` 构建 base `/`、`web/dist` 由 Makefile 复制进 `webdist/files`（gitignore、`.gitkeep` 保留）。
- 风险：前端深链目前仅 `/rooms/*`、`/projects/*` 等根路径，均可用；若 hub 将来挂在子路径需改 `createWebHistory(base)`（`待核对` 无此需求）；E2E 仍走 Vite dev（§4.6）。
- 前端可测点：内嵌产物下 `/rooms/acceptance/:id` 刷新、`/projects/:id` 刷新应 200 + SPA 渲染。

### 4.6 D6 断言差异（前端/E2E 视角）

| 用例 | D6 设计断言 | 现状 | 差异 |
|---|---|---|---|
| E1 | config.toml 生成、DB 迁移、无 token 401 | 只断言 setup→leader 行 | 后端/单元覆盖，E2E 未断言 |
| E2 | SSE `message.created`、seq 单调、投递 mode | 断言 2 条消息+「收到:」 | 未断言事件类型/seq/mode |
| E3 | notice 合并推送/不占 seq/标已读 | 装置通知用 `approval.resolved`（D6 例 `task.assigned`） | 通知类型措辞差异；合并推送未 E2E |
| E4 | decision 唯一、下回合 leader 收到 | 断言 card+todo done | 未断言下回合/重复 decision |
| E5 | 停 niuma、写 knowledge、房间关闭、todo done | 断言 requirement accepted + 房间关闭 UI | 停 niuma/knowledge/todo 未在 E2E 断言 |
| E9 | 旧 fixture 迁移 + 迁移前 commit | 同数据目录重启、schema≥2 | 未测旧版本 fixture |
| E10 | meeting_close 工具 | boss 关闭房间，UI 断言 | agent 侧 meeting_close 仅单元 |
| 通用 | E2E 真实 web 构建产物 | Vite dev | lead task-16 修 |

## 5. 整改清单（供 gap-register 合并）

**P0（团队/房间/配置，product capability）**

1. 团队 UI：Leader 页新增「团队」面板/配置页（左目录同 settings）：niuma 列表（头像/名字/角色/runtime/model/状态/当前任务/继承说明）、创建入口、启动/停止、单 agent 配置（runtime/model/角色/补充说明）；testid 计划：`leader-team-panel`、`niuma-row[data-agent-id]`、`niuma-create`、`niuma-start|stop`、`niuma-config`、`team-empty`；E2E 期望：创建 niuma → 列表出现 → 停止 → 状态 stopped。
2. Leader 列表按角色过滤：`leader-row` 只渲染 `role=leader`；niuma 不再混入。
3. 房间切换：Leader 详情常驻「房间选择器」（全部 rooms：direct/meeting/acceptance/work；同 kind 多房间可区分），direct 留在 leader 页；非 direct 进对应页面；testid：`room-switcher`、`room-option[data-room-id]`。
4. Workspace 展示：leader/niuma 配置与 Settings Agents 行展示 `workspace`（可复制）；任务详情 MR 变可点击链接、展示 branch/worktree（字段待后端）；testid：`agent-workspace`。
5. 未回复/重试（D2 §8.1）：直聊头部/消息状态展示「未回复」+「重试」按钮（依赖后端 `deliveredNoReply` 状态/重试接口；`待核对`）。
6. Leader 基础配置：接入已存在的 `PATCH /agents/{id}/config`（runtime/model/个人说明），复用 `settings-save` 风格；团队不在同一批（依赖 API）。

**P1（工程/测试门禁）**

7. 组件边界补齐：`AgentStatus`、`RuntimeBadge`、`RoomTabs` 抽组件（不改视觉）；`MessageCard` 命名归一到 D6 术语（可保留内部拆分）。
8. SSE resync：全局 `resync` 事件/hook + 连接状态条（已有 error-banner）覆盖所有房间页；补「重连补拉完成」提示。
9. E2E：新增团队场景与房间切换场景；内嵌产物 E2E（lead task-16）；D6 断言差异按 §4.6 补齐（lead 主责，前端提供 testid）。
10. 深链：leader+room 统一路由（可选，若 Stage1 `#/leaders/<id>/<room>` 被判定为必须）。

## 6. 开放问题（需 lead / hub-backend 定，前端不猜）

1. **boss 侧团队 API 形状**（task-13）：创建/列表/启停/配置 niuma 是新增 boss HTTP 端点（如 `GET/POST /api/v1/leaders/{id}/workers`、`POST /api/v1/workers/{id}/start|stop`、`PATCH .../config`），还是复用 `POST /api/v1/agents` + role 字段？UI 需要：列表字段（id/name/role/runtime/model/status/当前任务/继承）、创建入参、启停/配置返回。
2. **`room_enter` 的 UI 语义**：它是 agent 工具（D3 §2.7），boss UI 是否需要展示/切换「agent 当前活跃房间」？若需要，boss 侧读接口是什么（`GET /agents/{id}` 是否新增 `activeRoomId`）？
3. **workspace/worktree 数据面**：boss 可读字段（agent workspace 路径、项目/任务 worktree/branch、clone 状态）由哪个 API 返回？当前 `Task.branch` 有；worktree/clone 无。
4. `meeting` 多房间/工作房间（`kind=work`）是否 boss 可见？D3 有 `RoomWork` 常量但无任何创建/读取路径。
5. D6「board 渲染与编辑」与 D3/hub M4「boss 只读」冲突，以哪份为准（当前只读）。
6. D2 §8.1 未回复链路（提醒→`deliveredNoReply`→重试）是否在本次 remediation 后端范围（task-13/14 未列）？前端 UI 可先做占位但需状态字段。

## 7. 结论

- 前端主链路 M1–M5 可用且绿色构建；但按「D1–D6 是契约、缺项=Stage 4 未通过」口径，团队/niuma、房间切换、workspace、未回复、组件边界为**未通过项**。
- 本审计已把每项落到文件与 testid/缺口，可直接并入 gap-register；Part 2 先做不依赖新后端的 P0-1/P0-2/P0-4 与 P1 组件/ssync，团队写操作等形状发布后接线。

---

## 附录：Part 2 实现状态（2026-12-10 晚，工作区改动；审计基线仍为 `2b98148`）

依据 lead 对 6 个开放问题的裁定（Q1–Q6）实现，`pnpm typecheck` / `pnpm build` 绿；用 mock hub（按裁定形状）跑通 UI 冒烟。

| 审计项 | 实现位置 | 状态更新 | 测试钩子 |
|---|---|---|---|
| D1-1 角色分离 | `pages/LeaderPage.vue:leaderAgents`、`lib/agent.ts:leadersOf` | ✅ 关闭：leader 列表只渲染 leader，niuma 不再混入 | `leader-row`（数量=leader 数） |
| D1-2 Leader 配置页（N13） | `components/leader/LeaderConfigPanel.vue` | ✅ 新实现：基础/提示词/Skills/工具与权限/团队 5 分区，`PATCH /agents/{id}/config` 保存；workspace/worktree/branch/currentRoomId 只读展示 | `leader-config`、`leader-config-open`、`leader-config-panel`、`config-back`、`config-tab-{basic,prompt,skills,tools,team}`、`config-save`、`config-runtime-select`、`config-model-input`、`config-prompt-input`、`config-allow-*`、`config-max-niuma` |
| D1-3 团队 / niuma（N12） | `components/leader/TeamPanel.vue`、`CreateWorkerDialog.vue`、`stores/team.ts`、`api/team.ts` | ✅ 新实现（按 Q1 通用 agents API）：列表/状态/角色模板/runtime/当前任务/workspace/currentRoomId/启停/配置/创建；`lastTurn=deliveredNoReply` 行内标「未回复」 | `team-panel`、`niuma-row[data-agent-id][data-status]`、`niuma-create`、`niuma-start`、`niuma-stop`、`niuma-config`、`niuma-config-panel`、`niuma-config-save`、`niuma-task`、`niuma-workspace`、`team-empty`、`team-error`、`worker-dialog`、`worker-name-input`、`worker-runtime-select`、`worker-role-select`、`worker-prompt-input`、`worker-inherit`、`worker-submit` |
| D1-7 房间切换 | `components/room/RoomTabs.vue`、`DirectRoom.vue` | ✅ 关闭（boss 可见范围）：直聊/会议/验收统一选择器，多同 kind 房间不折叠；`kind=work` 全部隐藏（Q4）；无 boss 侧活跃房间写入口（Q2），`currentRoomId` 只读展示 | `room-tabs`、`room-option[data-room-id][data-room-kind]`、`room-switcher-open-count`、`leader-config-open` |
| workspace/worktree | `LeaderConfigPanel` 只读区、`TeamPanel` 行、`SettingsPage` `agent-workspace`、`ProjectPage` task branch/MR/worktree | 🟡 展示层完成；数据来自 `GET /agents/{id}`（Q3，待后端 B2 返回；未返回时显示占位提示） | `agent-workspace`、`niuma-workspace`、`.task-link` |
| D2 §8.1 未回复 | `api/agents.ts:lastTurn`、`lib/agent.ts:displayStatus`、`AgentStatus.vue`、`LeaderPage.retryUnreplied` | ✅ 关闭：列表/房间显示「未回复」+ 重试；重试 = 重发最后一条 boss 消息（Q6）；同时兼容 `agent.status=unreplied` 与 `lastTurn.status=deliveredNoReply` | `agent-status[data-status=unreplied]`、`unreplied-retry`、`message-retry` |
| D6 组件边界 | `ui/AgentStatus.vue`、`ui/RuntimeBadge.vue`、`room/RoomTabs.vue` | ✅ AgentStatus/RuntimeBadge/RoomTabs 已抽组件并接入（MessageCard 仍保留 4 个卡片子组件，未合并） | 同各组件 testid |
| D6 SSE resync | `stores/events.ts:resyncEpoch`、Leader/Acceptance/Meeting 页面 watcher | ✅ 统一 resync hook：重连恢复后递增 `resyncEpoch` + toast，三处房间页 REST 补拉；项目/知识/白板不订阅 SSE | `error-banner`（断线）、toast |
| 内嵌 SPA 路由 | `router.ts:createWebHistory(import.meta.env.BASE_URL)` | ✅ 前端侧适配（hub `static.go` fallback 已由单测覆盖）；内嵌产物 E2E 由 lead task-16 负责 | 深链刷新断言（E2E 待补） |
| D6 board 只读 | `BoardPage.vue` | ✅ 按 Q5 保持只读（D6「渲染」不含编辑） | `board-page[data-read-only=true]` |

**仍需后端形状/待核对（不阻塞 UI 冒烟）**

1. task-13 boss 侧团队形状上线顺序：`POST /agents {role:"niuma", leaderId,...}`、`GET /agents?leaderId=&role=`、`GET /agents/{id}` 的 effective config（含 inherited flags）、`currentTaskId/currentTaskTitle`、`currentRoomId`、`lastTurn`。旧 hub 会忽略 role 并创建 leader —— 前端已加 rollout guard，返回非 niuma 时提示「task-13 落地中」而不会污染列表。
2. Skills 分区当前只读（effective skills/custom skills 形状未定）；工具与权限分区读取/写 `permissions` 对象（后端 config merge）。
3. workspace/worktree 字段待 B2（task-17）；届时 `GET /agents/{id}` 返回后配置页/团队行自动显示，无需再改组件。
4. 真实 hub 的团队 E2E 尚未跑（需 task-13 形状 + fake runtime；lead 拥有 test/e2e）；本文档列出的 testid 可直接用。
5. mock 冒烟中发现两个 404 来自 mock 未实现 `/api/v1/projects`（配置页预取项目列表），非产品问题；真实 hub 已有该 API。

### Part 3：真实 hub（B1/B3/B6 形状）联调结果（2026-12-10）

环境：`bin/agent-groups` 当前工作树构建，临时数据目录 + `AG_E2E_FAKE_RUNTIME=1 AG_FAKE_DOCKER=1`，Vite dev；Playwright 驱动 UI。
播种：leader `POST /agents(runtime=fake)` + start → leader MCP token 调 `project_create` / `requirement_create` / `meeting_request`（关闭腾出待办位）/ `worker_spawn(roleTemplate=dev, prompt, skills, customSkills)` / `acceptance_submit`。

验证通过：

- leader 列表不混入 niuma；TeamPanel 显示 MCP 创建的 niuma（角色「开发」、runtime、状态、当前任务/「暂无任务」、workspace 占位；`data-niuma-id` 可断言）。
- `RoomTabs`：直聊 / 会议 / 验收 三类出现，`kind=work` 不可见；Boss `GET /rooms?agentId=<niuma>` 返回空（团队房间不泄漏）。
- Leader 配置页：8 个内置 skill 渲染；保存 prompt + skill + 自定义 skill + 权限（networkAccess=false）→ `GET /agents/{id}` 的 `config`/`effectiveConfig` 更新；团队与 leader 配置均带 save/restart 提示。
- 未回复（D2 §8.1）：撤销 leader agent token 使 fake runtime 回合静默 → SSE `agent.status reason=deliveredNoReply` 驱动 UI 显示「未回复」+ 重试（无需刷新）；REST `lastTurn` 投影 `deliveredNoReply`；点重试 = 重发最后一条 boss 消息并成功落消息。
- 无 failed requests、无 console/page error；`pnpm typecheck`/`pnpm build` 绿。

真实 hub 形状偏差（已反馈 hub-backend，前端已做兼容/降级）：

1. `GET /agents/{id}`（leader）顶层只有 `{agent, config, roomId, effectiveConfig}`，消息约定的顶层 `inherited/currentRoomId/activeRoomId` 未出现（niuma 详情顶层有 `inherited`；`currentRoomId/activeRoomId` 为空时省略）；前端对 leader 用 `props.leader.inherited` 兜底。
2. leader 自身 `effectiveConfig.customSkills = null`，但同一响应 `config.customSkills` 有值（niuma 的 effectiveConfig 会合并 leader 的自定义 skills）；配置页用 raw config 兜底，避免已存自定义 skill 不显示。
3. niuma `GET /agents?leaderId&role` 列表项未含 `roleTemplate` 顶层字段（`effectiveConfig.roleTemplate=dev` 可用）；前端已从 effectiveConfig 兜底。
4. 前端 bug（已修）：worker 配置保存曾把 display runtime（`Fake (dev/E2E)`）当 runtime id 发出导致 400；改为从 `effectiveConfig.runtime` 归一化为 `fake` 后 PATCH 成功。
