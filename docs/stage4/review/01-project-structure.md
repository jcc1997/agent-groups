# 01 项目结构

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：仓库目录、Go 包分层、前端/插件/测试结构、构建与生成物、数据目录、入口；附录 A 文件覆盖索引、附录 B 模块→review 文档映射

## 1. 仓库定位与形态

- 单仓库（当前根目录即产品代码目录），单一 Go 二进制 `agent-groups`：hub + 内嵌 Vue SPA；
- 运行时**只有两类进程**：hub 进程、agent 进程（dsh / codex / claude / pi 本体）；协议 driver 在 hub 进程内（每 agent 一个 goroutine），没有 adapter 进程（ADR-0003 修订 / D2 v0.3）；
- 数据目录（默认 `~/.agent-groups` 或 `--data-dir`）保存 SQLite、config.toml、agent 工作目录、知识库/白板文件、自动 git。

## 2. 顶层目录

| 目录 | 职责 |
|---|---|
| `cmd/agent-groups/` | 唯一入口：`hub`（默认）/`version`；启动顺序见 flows/30 |
| `internal/app/` | 应用层：用例编排、工具注册与执行、投递调度、事件消费、admin/settings |
| `internal/domain/` | 业务域逻辑与共享类型：agents/rooms/delivery/todos/work/knowledge/whiteboard + ports（端口）+ shared（类型/错误） |
| `internal/infra/` | 端口实现：sqlite（store/迁移）、files（知识库）、boards（白板）、autogit、docker、detect |
| `internal/platform/` | 共享底座：config、events（SSE bus）、id、token、names（agent slug 生成） |
| `internal/runtime/` | agents 域的运行时实现：manager/supervisor/driverproc/dsh socket/4 个 driver/检测/fake |
| `internal/hub/` | 入站层：HTTP API、SSE、MCP endpoint、静态 SPA、auth middleware |
| `web/` | Vue 3 + TS + Vite 前端（开发时 Vite，构建产物嵌入二进制） |
| `plugins/dsh/` | DSH Host Node 插件（控制面：hello/ready/deliver/event/cancel/resume） |
| `test/e2e/` | Playwright E2E（E1–E10）+ hub 启停 harness |
| `scripts/` | 开发期脚本：`dev.sh`（Vite HMR + hub 热重载；数据在 `.dev/`） |
| `docs/` | 产品/设计/交付文档（guide、stage1–4、review） |
| `mvp/` | 冻结的 MVP（只读参考，不参与构建） |

## 3. Go 包分层与职责

| 包 | 关键内容 | 职责 |
|---|---|---|
| `cmd/agent-groups` | `main.go`：`run`/`runHub`/`resolveDataDir`/`resolveWebDir`/`ensureBossToken`/`setupLogging` | 装配与生命周期 |
| `internal/app` | `app.go`（App/Deps/New/Start/Shutdown/Meta）、`agents.go`、`skills.go`（仓库/校验/hydrate/热更）、`rooms.go`、`delivery.go`、`runtime_events.go`、`tools*.go`、`team.go`、`admin.go`、`containers.go`、`knowledge_tools.go`、`whiteboard_tools.go`、`meetings.go` | 跨域编排 + 工具面 + 投递 |
| `internal/domain/agents` | `agents.go`（状态机/校验）、`config.go`（继承/四层提示词/legacy custom）、`skills/*.md`（embed，仅作为 v4 seed 来源） | agents 域规则 |
| `internal/domain/rooms` | `rooms.go`（房间/消息/挂号规则） | rooms 域规则 |
| `internal/domain/delivery` | `delivery.go`（窗口/模式常量） | delivery 域规则 |
| `internal/domain/todos` | `todos.go`（待办/卡片上下文） | todos 域规则 |
| `internal/domain/work` | `work.go`（项目/需求/任务） | work 域规则 |
| `internal/domain/knowledge` | `knowledge.go`（路径/文档规则） | knowledge 域规则 |
| `internal/domain/whiteboard` | `whiteboard.go`（markdown 块解析/引用） | whiteboard 域规则 |
| `internal/domain/ports` | `ports.go`（Queries/Store/RuntimeDetector/GitCommitter/BoardStore/DockerRunner/Knowledge） | 端口定义 |
| `internal/domain/shared` | `types.go`（共享 DTO/状态常量/枚举）、`errors.go`（错误码） | 最小共享内核 |
| `internal/infra/sqlite` | `db.go`（open/迁移/seed）、`store.go`（Store 实现入口）、`agents_rooms.go`/`todos_delivery.go`/`work_acceptance.go`/`m4.go`/`skills.go`（分域 queries）、`schema_v1.sql`–`schema_v4.sql` | 持久化 |
| `internal/infra/files` | `files.go`（知识库文件读写） | knowledge 端口实现 |
| `internal/infra/boards` | `boards.go`（白板 markdown 读写/加锁） | whiteboard 端口实现 |
| `internal/infra/autogit` | `autogit.go`（防抖提交/ignore/状态/checkpoint） | 自动 git |
| `internal/infra/docker` | `docker.go`（真实 CLI）、`fake.go`（E2E） | container 端口实现 |
| `internal/infra/detect` | `detect.go`（4 runtime 检测，PATH+常见路径，30s 缓存） | RuntimeDetector 实现 |
| `internal/platform/config` | `config.go`（config.toml 默认/加载/校验） | 配置 |
| `internal/platform/events` | `bus.go`（进程内 SSE 事件广播，ring buffer） | 事件总线 |
| `internal/platform/id` / `token` / `names` | `id.go`（一般实体 id）；`token.go`（生成/哈希）；`names/`（compadre 词表 + `brave-otter` slug/`Brave Otter` 展示名） | id/token/命名 |
| `internal/runtime` | `port.go`、`manager.go`、`manager_internal.go`、`supervisor.go`、`driverproc.go`、`dsh.go`、`detect.go`、`fakeruntime.go`、`errors.go`、`adapters/*` | RuntimePort 实现 |
| `internal/hub` | `server.go`（路由/启动）、`handlers.go`（boss API 处理）、`sse.go`、`mcp.go`、`static.go`、`webdist` | 入站适配 |

## 4. 依赖方向与规则

```mermaid
graph TD
  CMD["cmd/agent-groups<br/>入口 / 装配 / 生命周期"]
  HUB["internal/hub<br/>HTTP API · SSE · MCP · 静态 SPA"]
  APP["internal/app<br/>用例编排 · 工具注册/执行 · 投递调度"]
  DOM["internal/domain/*<br/>业务规则（agents/rooms/delivery/todos/work/knowledge/whiteboard）"]
  PORTS["internal/domain/ports<br/>端口接口（Store/RuntimeDetector/…）"]
  SHARED["internal/domain/shared<br/>共享类型 / 错误码"]
  INFRA["internal/infra/*<br/>端口实现（sqlite/files/boards/autogit/docker/detect）"]
  RT["internal/runtime<br/>RuntimePort 实现（manager/supervisor/driver/DSH）"]
  PLAT["internal/platform<br/>config · events · id · token"]

  CMD --> HUB
  HUB --> APP
  APP --> DOM
  APP --> PORTS
  APP --> RT
  APP --> PLAT
  DOM --> SHARED
  DOM --> PORTS
  DOM --> PLAT
  INFRA --> PORTS
  INFRA --> PLAT
  RT --> PLAT
  HUB --> PLAT

  HUB -. "禁止：直接访问 infra" .-> INFRA
  DOM -. "禁止：反向依赖 app/hub/infra/runtime" .-> APP
  INFRA -. "禁止：依赖 hub" .-> HUB
```

- 允许：`app → domain/ports/shared/platform/runtime`；`hub → app/events/static`；`infra → ports/domain/shared/platform`；`runtime → adapterproto/adapters/platform`；
- 禁止：`domain/*` 反向依赖 `app/infra/hub/runtime`；`internal/app` 直接 import `internal/hub`；跨 domain 包互相 import（共享类型放 `domain/shared`）。
- 校验命令（review 时可跑）：
  - `go list -deps ./internal/domain/... | grep -E 'internal/(infra|hub|app|runtime)'` → 应为空；
  - `go list -deps ./internal/infra/... | grep internal/hub` → 应为空；
  - `go list -deps ./internal/hub | grep internal/infra` → 应为空（hub 经 app 端口访问）。

## 5. 前端结构（web/）

| 路径 | 内容 |
|---|---|
| `web/src/main.ts` / `App.vue` / `router.ts` | 入口、鉴权门、路由（`/`、`/setup`、`/rooms/acceptance/:id`、`/rooms/meeting/:id`、`/projects*`、`/settings`） |
| `web/src/api/` | API client：`client.ts`（fetch/token/错误映射）、`auth.ts`、`sse.ts`（fetch 流+重连）、按域 `agents/rooms/todos/projects/knowledge/boards/meta/settings/autogit/normalize/types` |
| `web/src/stores/` | Pinia：`session`、`agents`、`rooms`、`todos`、`projects`、`events`、`settings`、`meta`、`ui` |
| `web/src/pages/` | `SetupPage`、`LeaderPage`、`AcceptanceRoomPage`、`MeetingRoomPage`、`ProjectsPage`、`ProjectPage`、`KnowledgePage`、`BoardPage`、`SettingsPage`、`PlaceholderPage` |
| `web/src/components/` | `ui/*`（按钮/弹层/布局等）、`room/*`（消息/卡片/输入框）、`leader/*`、`shell/*`、`AccessGate` |
| `web/src/lib/` | `agent.ts`、`cards.ts`（卡片状态派生）、`drafts.ts`、`format.ts`、`status.ts`、`useViewport.ts` |
| `web/src/styles/` | `tokens.css`、`app.css`、`ui-kit.css`、`pages.css`、`composer.css`、`mobile.css`、`settings.css`、`app-extra.css` |
| 构建 | Vite → `web/dist` → `make web` 复制到 `internal/hub/webdist/files` → `go:embed` |

## 6. 插件结构与测试

- `plugins/dsh/`：`index.js`（Cordis 插件入口）、`lib/{host-bridge,hub-socket,frames,settings,log}.js`、`cordis.patch.yml`、`test/{protocol.test.mjs,fake-hub.mjs,fake-host.mjs,dsh-load.mjs}`；
- `test/e2e/`：`playwright.config.ts`、`global-setup.mjs`（起 hub + 取 token）、`global-teardown.mjs`、`helpers.mjs`、`tests/01–09`（E1–E10）。

## 7. 构建物 / 生成物 / 数据目录

- 构建：`make web`（pnpm install + vite build + 复制 webdist）；`make build`（web → go build → `bin/agent-groups`）；
- 生成物（不提交/或仅占位）：`bin/`、`web/dist/`、`internal/hub/webdist/files/*`（`.gitkeep` 除外）、`web/node_modules`；
- 运行时数据目录：`config.toml`、`hub.db`(+wal/shm)、`.git/`、`hub.sock`、`agents/<id>/`、`projects/<id>/knowledge/`、`boards/<requirementId>/`、`logs/`（异步构建/exec）。

## 8. 启动入口清单

| 入口 | 说明 |
|---|---|
| `agent-groups` / `agent-groups hub` | hub 主进程（详情 flows/30） |
| `agent-groups version` | 版本 |
| `GET /` | 内嵌 SPA |
| `POST /mcp` | agent token 的 MCP 工具面（flows/35） |
| `GET /api/v1/events` | boss SSE |

## 附录 A：文件覆盖索引（按目录）

> 覆盖 `cmd/ internal/ web/src plugins/dsh test/` 全部手写源文件；由目录行统一说明职责，文件逐项列出以证明无遗漏。生成/依赖产物（`web/dist`、`webdist/files`、`node_modules`、testdata 二进制）在目录说明中注明。

| 目录 | 文件（← 该目录职责见 §3/§5/§6） |
|---|---|
| `cmd/agent-groups` | main.go |
| `internal/app` | admin.go, agents.go, app.go, containers.go, delivery.go, knowledge_tools.go, meetings.go, rooms.go, runtime_events.go, skills.go, team.go, tools.go, tools_work.go, whiteboard_tools.go（+ 测试：admin_test.go, skills_test.go, team_test.go, testenv_test.go, tools_test.go） |
| `internal/domain/agents` | agents.go, config.go, config_test.go, skills/*.md（8 个内置 skill） |
| `internal/domain/delivery` | delivery.go, delivery_test.go |
| `internal/domain/knowledge` | knowledge.go |
| `internal/domain/ports` | ports.go |
| `internal/domain/rooms` | rooms.go, rooms_test.go |
| `internal/domain/shared` | errors.go, types.go |
| `internal/domain/todos` | todos.go |
| `internal/domain/whiteboard` | whiteboard.go, whiteboard_test.go |
| `internal/domain/work` | work.go |
| `internal/hub` | handlers.go, mcp.go, server.go, sse.go, static.go（+ 测试：server_test.go, static_test.go, testenv_test.go） |
| `internal/hub/webdist` | embed.go, `files/`（由 make web 生成，仅 .gitkeep 提交） |
| `internal/infra/autogit` | autogit.go, autogit_test.go |
| `internal/infra/boards` | boards.go |
| `internal/infra/detect` | detect.go |
| `internal/infra/docker` | docker.go, fake.go |
| `internal/infra/files` | files.go |
| `internal/infra/sqlite` | db.go, store.go, agents_rooms.go, todos_delivery.go, work_acceptance.go, m4.go, skills.go, schema_v1.sql–schema_v4.sql, migrations_test.go |
| `internal/platform/config` | config.go, config_test.go |
| `internal/platform/events` | bus.go, bus_test.go |
| `internal/platform/id` | id.go |
| `internal/platform/token` | token.go, token_test.go |
| `internal/runtime` | port.go, manager.go, manager_internal.go, supervisor.go, driverproc.go, dsh.go, detect.go, fakeruntime.go, errors.go（+ 测试：manager_test.go, driver_integration_test.go, dsh_integration_test.go） |
| `internal/runtime/adapterproto` | adapterproto.go |
| `internal/runtime/adapters` | adapters.go, adapters_test.go |
| `internal/runtime/adapters/adapterutil` | adapterutil.go |
| `internal/runtime/adapters/claude` | claude.go, claude_test.go（testdata：fake CLI） |
| `internal/runtime/adapters/codex` | codex.go, codex_test.go（testdata：fake CLI） |
| `internal/runtime/adapters/pi` | pi.go, pi_test.go（testdata：fake CLI） |
| `internal/runtime/adapters/testutil` | testutil.go |
| `internal/runtime/testdata` | fake Host / fake plugin 等测试数据（非产品代码） |
| `web/src`（根） | App.vue, main.ts, router.ts, env.d.ts |
| `web/src/api` | agents.ts, auth.ts, autogit.ts, boards.ts, client.ts, index.ts, knowledge.ts, meta.ts, normalize.ts, projects.ts, rooms.ts, settings.ts, sse.ts, todos.ts, types.ts, skills.ts, projects.ts |
| `web/src/stores` | agents.ts, events.ts, meta.ts, projects.ts, rooms.ts, session.ts, settings.ts, todos.ts, ui.ts, skills.ts |
| `web/src/components` | AccessGate.vue；`projects/`：CreateProjectDialog；`ui/`：Avatar, Button, Checkbox, ConfirmHost, EmptyState, ErrorBanner, Field, Icon, IconButton, PageHeader, SectionHeader, SelectInput, SplitLayout, StatusDot, Switch, Tabs, Tag, Textarea, TextInput, ToastHost, SkillChecklist；`room/`：…；`leader/`：CreateLeaderDialog, CreateWorkerDialog, LeaderConfigPanel, LeaderIndex, TeamPanel；`settings/`：SkillsRepoSection；`shell/`：… |
| `web/src/pages` | AcceptanceRoomPage.vue, BoardPage.vue, KnowledgePage.vue, LeaderPage.vue, MeetingRoomPage.vue, PlaceholderPage.vue, ProjectPage.vue, ProjectsPage.vue, SettingsPage.vue, SetupPage.vue |
| `web/src/lib` | agent.ts, cards.ts, drafts.ts, format.ts, markdown.ts, status.ts, useViewport.ts |
| `web/src/styles` | app.css, app-extra.css, composer.css, mobile.css, pages.css, settings.css, tokens.css, ui-kit.css |
| `web/src/assets` | avatars/*.svg（静态头像） |
| `plugins/dsh` | index.js, package.json, cordis.patch.yml, README.md, `lib/`：frames.js, host-bridge.js, hub-socket.js, log.js, settings.js, `test/`：protocol.test.mjs, fake-hub.mjs, fake-host.mjs, dsh-load.mjs |
| `test/e2e` | playwright.config.ts, package.json, global-setup.mjs, global-teardown.mjs, helpers.mjs, `tests/`：01-setup-and-chat, …, 15-admin-requirements, 16-skills |

## 附录 B：模块 → review 文档映射

| 模块 | review 文档 |
|---|---|
| `cmd/agent-groups` | 12-shared-platform? 不，见 [flows/30](flows/30-flow-boot.md) + [10](10-engineering-architecture.md) |
| `internal/app`（agents/rooms/delivery/todos/work/tools/containers） | domains/* + flows/* |
| `internal/domain/*` | domains/*（每篇按能力映射） |
| `internal/infra/sqlite` | [12-shared-platform.md](12-shared-platform.md)、flows/36 |
| `internal/infra/files`/`boards` | domains/26-knowledge、domains/27-whiteboard |
| `internal/infra/autogit`/`detect`/`docker` | domains/28-system、domains/25-workspace、flows/36 |
| `internal/platform/*` | [12-shared-platform.md](12-shared-platform.md) |
| `internal/runtime/*` | domains/24-agents、flows/37、flows/38 |
| `internal/hub/*` | [12-shared-platform.md](12-shared-platform.md)（传输）、flows/32/35 |
| `web/**` | [40-docs-and-tests.md](40-docs-and-tests.md)（测试）+ 前端 reviewer 可对照 D3 §3/D6 §7；页面/交互在 boss-usage |
| `plugins/dsh` | domains/24-agents（runtime 部分）+ flows/37 |
| `test/e2e` | [40-docs-and-tests.md](40-docs-and-tests.md) |
| `docs/**`、Makefile、.gitignore | [40-docs-and-tests.md](40-docs-and-tests.md)、[11-build-and-delivery.md](11-build-and-delivery.md) |

## 整改更新（2026-12-10，HEAD `1ffed9a`）

新增/变更的包与文件（覆盖索引附录 A 未列出的均在此）：

- `internal/app/team.go`：niuma 团队（worker_* 工具/创建/停止/继承/团队房间）；`agent_view.go`：agent 读模型（effectiveConfig/inherited/lastTurn/workspace）；
- `internal/app/workspace.go`、`internal/infra/workspace/workspace.go`：项目 repo init/clone、worktree 生命周期；`internal/app/maintenance.go`：tmp/日志清理；
- `internal/platform/lock/`：数据目录单实例锁；`internal/platform/obs/`：OTel tracer/exporter、turn 记录、metrics；
- `internal/app/metrics.go`：span 包装与 metrics 写者；`internal/app/hardening.go`（MCP 超时/QPS/session、Origin 等）；
- `internal/infra/sqlite/schema_v4.sql` + `skills.go`：`skills` 仓库表（种子/CRUD）；`internal/app/skills.go`：仓库权限/校验/hydrate/热更；`internal/domain/agents/skills/*.md` 仅作为 v4 seed 来源；工具面 61（新增 `skill_*` 5 个）；
- 新测试：`team_test.go`、`workspace_test.go`、`hardening_test.go`、`obs_records_test.go`、`b7_smoke_test.go`、`driver_integration_test.go` 等；
- E2E：`test/e2e/tests/{10-embedded-spa,11-migration-upgrade,12-team,13-team-ui,14-obs,15-admin-requirements,16-skills,17-agent-names}.spec.mjs`；Makefile 增加 `check/e2e/lint/fmt-check/web-check`。
- 开发环（2026-12-11）：`scripts/dev.sh` + Makefile `dev`/`dev-hub`；hub 新增 `--web-dir`（磁盘直出 SPA，dev-only）与 `cmd/agent-groups/main_test.go`；`internal/hub/static.go` 的 `distFS()` 在嵌入产物与磁盘目录间切换。

模块映射补充：`internal/platform/obs`、`internal/platform/lock` → `12-shared-platform.md`；`internal/infra/workspace`、`internal/app/workspace.go` → `domains/25-domain-workspace.md`；`internal/app/team.go`、`agent_view.go` → `domains/24-domain-agents.md` + flows/31。
