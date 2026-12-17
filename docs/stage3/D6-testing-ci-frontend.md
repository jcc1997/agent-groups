# D6 测试、CI 与前端工程方案


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录。

> **Stage 5 M9 更新（2026-12-17，M9 已通过 boss 审阅）**：内置 skills 已改为 **6 个**（platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；默认 leader 5、secretary `managing-up`；`secretary-duty` / `boss-alignment` / `team-roles` / `git-workflow` / `requirement-design` 退役；`task-framing` 替代 `requirement-design`）；`RoleCommon` / 旧 `role_*` 注入已移除；`knowledge/boss/` 为 leader+secretary 可读/写/删。**M9 当前 E2E 32/32（24 spec 文件）**、Go tests 全绿；下文 §15 是 M7 计划历史记录（旧 `secretary-duty` 等），M9 审核/验证见 [m9-review.md](../stage5/m9-review.md)。
> **M10（2026-12-17，进行中）**：新增内置 skill `project-playbook` 为第 7 个；当前内置 **7** / leader 默认 **6**（除 `review-practice`）、secretary 仍仅 `managing-up`、niuma 无默认、退役 **6**（含旧别名 `boss-communication`）；M9 通过时快照为 6/5（末尾计数为上条 M9 快照）。**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。评测进行中，尚无结果；见 [Stage 5 README](../stage5/README.md) §0.1。
>
> **CR-003 / M7 测试与前端增量（2026-12-15，计划；2026-12-16 随 Stage 3 验收通过；Stage 4 重构 + M6 收口已落地并验证）**：见 §15——onboarding 8 步（06 秘书必选）、秘书 tab/boss room、site 显示与切换、会议 request→confirm→auto-jump→multi-leader→close、@secretary、Settings → Secretary、knowledge 目录、acceptance 回归。**2026-12-16 最终验证：E2E 29/29 passed（23 个 spec 文件 / 29 tests，单 runner，1.2m）；旧 21 条已按新 IA/契约重写/扩展为 29 条**；`make check` 绿、`go test ./... -count=1` 全绿；`test/distributed` **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude Code sleep→wake 同 session PASS**（仅 Claude）；M6 已收口、M7 主体已落；**M6+M7 已随 Stage 4 于 2026-12-17 验收通过；Stage 4 已关闭，Stage 5 进行中（2026-12-17 启动）**。


- 版本：v0.8（CR-003 / M7 测试计划 2026-12-15；2026-12-16 验收通过；D8 flow 测试 2026-12-14；不改原 Stage4 UI 门禁）
- 日期：2026-12-09
- 输入：D1–D5；Stage 1 页面/交互规范；Stage 2 S2 真机矩阵
- 范围：Stage 4（内部开发、不对外）的测试与 CI 门禁、前端工程（构建/嵌入/API client/路由/状态/测试）、错误码与配置规范
- 不在本篇：完整用例集（随功能补）、CI yaml 细节、性能测试目标
- v0.3 修订：暂不对外，先不做 nightly / release 两阶段。
- v0.5 修订：前端不做单测；main 的完成标准是端到端测试（E2E）通过 = ready to use。
- v0.6 修订（boss）：**项目内没有"集成测试"这个概念**——一个 feature 的改动由同一个 MR 改完整条链路，不存在"多个团队分别开发再对接"的场景。**我们只有两类测试：单元测试 + E2E**。原"集成/契约"里的内容分别并入这两类（见 §3.2）。
- **v0.8 修订（CR-003，2026-12-15，计划）**：onboarding 8 步（06 秘书必选）；E1 与 E10 按 M7 目标重写；新增 M7 用例清单（§15）；前端路由加秘书 tab/boss room、全局会议、Settings → Secretary、site 展示，移除 leader 房间会议 tab；E2E 基线/as-built 差异与“未运行”标注。

## 1. 当前阶段的边界

Stage 4 是**内部开发、不发布**：没有外部用户、不需要发版节奏。测试只保留两段：

```
本地开发（写代码时） → PR 合入（质量门禁） → main（E2E 通过 = ready to use）
```

- **不做的**：nightly 定时任务、release gate、签名/公证、升级演练、真机 smoke 自动化——都等对外前再加（§9 列清单，设计上不丢）；
- **真机**：Stage 4 用每里程碑手工跑一次 S2 的 smoke 脚本验证 4 runtime，不进 CI、不算门禁；
- **前端**：不写单测；PR 只做 `typecheck`/`build`；交互靠 E2E + 人工视觉走查；
- **完成标准（DoD）**：PR 门禁全绿 + main 合入后 **端到端测试全绿 = ready to use**（历史基线 2026-12-15 为 21 用例；2026-12-16 Stage 4 重构后为 **23 spec 文件 / 29 tests，29/29 passed**）。

## 2. 开发周期与测试

| 阶段 | 触发 | 跑什么 | 门禁 |
|---|---|---|---|
| **本地开发** | 保存/提交前 | 改动模块的单元测试；`gofmt`/`go vet`；前端 `typecheck` | 开发者自觉（秒级反馈） |
| **PR 合入前** | push / MR | 单元测试全量 + lint + `go build`（含 web embed）+ 前端 `typecheck`/`build` | **必须绿；<10 分钟；无外部凭据** |
| **main（合入后）** | 每次合入 | **端到端测试 E1–E10**（Playwright + 真实 hub/SQLite/git + fake runtime） | **E1–E10 全绿 = ready to use** |

## 3. 只有两类测试

### 3.1 单元测试（PR）

- 一个函数 / 一个领域对象 / 一个适配器，不经过浏览器；外部依赖用 fake（DB 用临时 SQLite、runtime 用 fake 进程、git 用临时仓库、docker 用 fake runner）；
- 覆盖：业务规则、状态机、卡片/权限规则、driver 协议行为（hub 内 4 个 driver 用同一套 fake agent 进程用例驱动）、DB repository、工具执行、autogit、迁移、错误映射；
- 目的：**在一个 MR 内把"接缝"测掉**——一个 feature 改完整条链路，模块间的接口/事务/顺序由单元测试直接覆盖，不需要单独的"集成测试阶段"。

### 3.2 为什么没有"集成测试 / 契约测试"

- 传统集成测试解决的是"多个团队/多次交付分别开发，合到一起才发现对不上"；**我们一个 feature 一个 MR 改完整条链路**，不存在这个场景；
- 4 个 driver 的协议一致性，用**同一套单元测试用例**分别驱动 4 个实现即可（fake agent 进程），不需要单列"契约测试"；
- 组件真的接起来能不能走通，由 E2E 覆盖（真实前端 + 真实 hub/DB/git）。

### 3.3 端到端测试（main）

- 真实前端构建 + 真实 hub（真实 SQLite、真实 git）+ fake runtime，从 boss 视角走完整闭环；
- 目的：**用户能不能完成一件事**；通过 = ready to use；
- 真机差异（4 种 runtime 原生行为）不在这里，靠里程碑手工 smoke。

### 3.4 里程碑手工走查

- 真机跑 S2 smoke 脚本（4 runtime × 最便宜模型，一条最小真实回合）；
- 按 Stage 1 规范做视觉/响应式人工验收；
- 不算 CI 门禁，但算里程碑退出标准。

## 4. 关键场景 → 在哪覆盖

| 场景 | 覆盖 |
|---|---|
| seq 单调、闸门 `NOT_CAUGHT_UP`、关闭房间只读 | 单元 |
| `room_say` 批量原子；卡片 kind 校验；一个卡片一个 decision；`TODO_EXISTS` | 单元 |
| 验收：submit → 房间+卡+待办；decision → 关需求+停 niuma+写验收知识 | 单元（编排逻辑）+ E2E（E5） |
| **CR-003** site：默认/允许集合、切换触发集（发送/召回/会议/room_enter）、secretary 恒随 boss、打开/Cmd+K 不切、membership ≠ delivery、backlog 可读、acceptance site | 单元（状态机/事务）+ E2E（M7-E3/M7-E10） |
| **CR-003** onboarding 8 步、06 秘书必选/失败停留、secretary 单例/不可删、Settings → Secretary | 单元 + E2E（M7-E1/M7-E6） |
| **CR-003** 会议 request→confirm→auto-jump→多 leader→close 回位/历史；leader 不能开/关；@ 仅 boss/secretary 强制召回 | 单元（状态机/preMeetingSite/权限）+ E2E（M7-E4/M7-E5） |
| **CR-003** 知识目录权限、`boss_memories` 删除、`knowledge_*`、无 DB 记忆、无 summarizer | 单元（权限/迁移）+ E2E（M7-E7/M7-E8） |
| **CR-003** 审计 actor=secretary/delegatedBy=boss、消息 authorKind、自己的 token、无额外硬闸门 | 单元 + E2E（M7-E9） |
| **CR-003** acceptance room 仍为合法 site（boss/leader/secretary；niuma 不可）；关闭/回退沿用原流程 | 单元 + E2E 回归（M7-E10） |
| 工具内联阈值 → tmp 目录；async `image_build`/`container_exec` 状态机 | 单元 + E2E（E6/E7） |
| notices 合并推送、不占房间 seq、标已读 | 单元 + E2E（E3） |
| autogit 触发/防抖/ignore/失败不阻塞/迁移前 commit | 单元 + E2E（E8） |
| 迁移 append-only、事务回滚、`user_version` 过新拒绝、`.bak` | 单元 + E2E（E9） |
| driver 协议（4 实现 + DSH 插件） | 单元（fake agent 进程） |
| token 401/撤销、Origin/Host、SSE 带 Header、目录权限 | 单元 + E2E（E1） |
| 前端页面/交互 | E2E + 里程碑人工视觉走查 |
| 4 runtime 真机最小回合 | 里程碑手工（S2 脚本），不进 CI |

## 5. CI（只保留两段）

### 5.1 PR 门禁（<10 分钟）

- `gofmt` + `go vet` + `golangci-lint`；
- `go test ./...`（单元测试全量）；
- 前端：`pnpm typecheck` + `pnpm build`（**不跑单测**）；
- `go build`（含 `web/dist` embed 与插件 bundle）——防"本地能跑、打包坏"。

### 5.2 main：端到端测试 E1–E10（v1 目标；CR-003 后见 §15 与 as-built 说明）

> 下表为 **M7 目标**（E1/E10 已按 CR-003 重写）。2026-12-16 Stage 4 重构：E2E 套件已按新 IA 重写/扩展并验证 **29/29 passed（23 spec 文件 / 29 tests）**；§12–§14 为历史记录，旧 E1/E10 用例已删除，不并存两套。

- 位置：`test/e2e/`，`pnpm exec playwright test`；
- 环境：真实 web 构建产物 + 真实 hub（临时数据目录、真实 SQLite、真实 git）+ **fake runtime**（hub 内假 agent，脚本化）；浏览器 Chromium（容器已移出 v1，无 docker）；
- 组织：一个顺序 story（首次启动 → 建 leader → 业务闭环），子测试 E1–E10 顺序执行；
- **E1–E10 全部绿 = 端到端测试通过 = ready to use**；红了当天修（不允许长期红）。

| # | 场景 | 走法 | 关键断言 |
|---|---|---|---|
| E1 | 首次启动 + 认证 + onboarding 8 步 | 打开 `/setup` → 01–04 介绍 → 05 接入节点 → **06 创建秘书（不可跳过；失败停留）** → 07 创建首个 leader（可选）→ 08 首个项目（可选）→ 进入秘书 tab/boss room | `config.toml` 生成；DB 迁移到最新；无 token 401；06 必选且只创建一个 secretary；boss room（boss+secretary）存在；leader room 含 secretary；`onboardingCompleted` 仅在 secretary 存在后可为 true |
| E2 | 直聊闭环 | boss 发消息 → fake runtime 收到 → 调 `room_say` → 页面实时显示 | SSE 收到 `message.created`；seq 单调；投递实际 mode 回传 |
| E3 | 通知 inbox | fake runtime 触发通知（task.assigned）→ delivery 合并推送 | notice 不占房间 seq/水位；合并推送只发一次；`notice_list/read` 标已读 |
| E4 | 审批卡 | leader `room_say(approval_request)` → 页面出现卡片 → boss 点同意 | 卡片 kind 正确；todo pending→done；decision 唯一；下回合 fake runtime 收到 decision |
| E5 | 验收 | `acceptance_submit` → 验收房间出现 → boss 通过 | requirement closed；leader 停 niuma；knowledge 写验收知识；房间关闭；todo done |
| E6 | 工具大输出 | API/工具触发 `room_read` 大结果 | 返回 tmp 目录 path + bytes/lines；文件真实存在可读 |
| E7 | async 容器（fake docker） | `image_build` → `image_list`；`container_exec` → `container_logs` | image building→ready；exec running→succeeded + exitCode |
| E8 | 自动 git | kb_write、需求/验收事件 | 文件落盘；git log 有 `auto: ...` commit；DB/日志/workspace 被 ignore |
| E9 | 迁移 | 用 fixture 旧数据目录启动 → 打开页面 | `user_version` 升到最新；旧数据可读；迁移前先自动 commit |
| E10 | 全局会议（多 leader） | leader `meeting_request` → boss 确认→自动跳转→全员入场（含多 leader）→ boss/secretary `meeting_close` | 仅 boss/secretary 可 close；preMeetingSite 回位/已召回保留；closed 历史可读；待办 done；全局会议列表保留 |

约定：E1 先跑（初始化全局状态）；E2→E10 顺序；E2/E4/E5/E10 走浏览器 UI，其他子测试用 API/FS 断言（同一套真实栈）。**E10 旧版（leader 发起并 `meeting_close`）在 M7 被替换，不保留。**

## 6. 与 Stage 4 里程碑

- 随功能提测：功能合入时带上对应单元测试，PR 门禁检查，不在里程碑末尾补测试；
- 里程碑退出标准：功能单元测试绿（PR）+ E2E 相关子测试绿 + boss 手工走查（真机 4 runtime 跑一次 S2 smoke + 视觉检查）；
- 里程碑顺序：M1 引导/设置 → M2 直聊+卡片 → M3 验收 → M4 项目/知识库/白板 → M5 会议/细节。
- CR-003 后追加 **M7 SECRETARY**（M6 完成后）：验收与用例见 §15 与 [M7](../stage4/M7-secretary.md)；Stage 4 在 M7 前不关闭。

## 7. 前端工程方案（设计到可施工，不实现）

### 7.1 技术栈

- Vue 3 + TypeScript + Vite（沿用 Stage 1 原型）；Pinia + Vue Router；
- 无 SSR；浏览器访问 `http://127.0.0.1:<port>`；组件/样式沿用 Stage 1 交互规范。

### 7.2 构建与嵌入

- `web/` 构建到 `web/dist` → `go:embed` 进单二进制（D1/D5）；
- SPA fallback（非 `/api/v1/*` 回 `index.html`）；静态资源 hash；
- 开发模式：`pnpm dev` + Vite 代理 `/api/v1`、`/events` 到本地 hub。

### 7.3 API client 边界

- `web/src/api/`：`client.ts`（token、`clientRequestId`、统一错误码、超时）+ 按领域分文件（`agents/rooms/todos/settings/meta`）；
- 类型按 D3 手写维护；错误码 union 与 Go 常量对齐（CI 比对）；
- SSE：`fetch` + ReadableStream（Authorization header，不用 EventSource）；断线指数退避 + `Last-Event-ID` 补拉。

### 7.4 路由与页面（v1 最小闭环）

| 路由 | 页面 | 能力 | 里程碑 |
|---|---|---|---|
| `/setup` | 首次启动/引导（**CR-003 8 步**） | 01–04 介绍 → 05 节点 → **06 创建秘书（必选）** → 07 leader（可选）→ 08 项目（可选） | M1/M7 |
| `/` | leader 列表 + 直聊 | 顶部固定**秘书 tab** → boss room；消息、审批/知会卡、裁决、未回复状态；site 展示 | M2/M7 |
| `/rooms/acceptance/:id` | 验收房间 | 验收卡、追问、通过/打回 | M3 |
| `/projects` / `/projects/:id` | 项目/需求/任务 | 需求树、任务列表（branch/MR） | M4 |
| `/projects/:id/knowledge` | 知识库 | 文件树/阅读/检索 | M4 |
| `/projects/:id/board/:reqId` | 需求白板 | 页/块渲染与编辑 | M4 |
| `/settings` | 设置 | runtime 状态、token、自动 git、日志路径；**Secretary section**（runtime/model/provider/system prompt/skills/status/start-stop-restart/reset/site） | M1/M7 |
| `/meetings` | 全局会议列表/导航 | 标题、参与人、状态、创建时间、可选项目；含 requested/open/closed；点击进 meeting room | M7 |
| `/rooms/meeting/:id` | 会议房间（全局入口） | 会议消息；请求确认后 boss 自动跳转；closed 只读历史 | M5/M7 |

### 7.5 状态与数据层

- SSE 增量 + REST 补拉；消息按 seq 去重合并；
- 卡片状态前端派生（pending/decided），裁决后原地更新；
- boss 发送乐观更新 + 失败重试；
- 断线指数退避 + `Last-Event-ID` 补拉；
- 未回复/失败状态按 D2 §8.1 展示，不伪造内容。
- **CR-003**：`site` store（`GET /sites` + `site.changed` SSE）；打开 room 只改 UI 选中，不写 site；只有发送/强制召回/会议出入场/显式 `room_enter` 改 site；secretary 的 `currentRoomId` 恒等于 boss；会议 confirm 成功后用返回 `roomId` 导航（失败不跳）；`meeting.updated` 刷新全局会议列表；leader 页面不再取 meeting tab。

### 7.6 组件边界（沿用 Stage 1 组件规范）

`LeaderRow`、`RoomTabs`、`MessageCard`、`AcceptanceCard`、`DecisionBlock`、`Composer`、`AgentStatus`、`RuntimeBadge`、`EmptyState`、`ErrorBanner`；**CR-003 新增**：`SecretaryTab`（Leader 列表顶部固定入口，含未读）、`BossRoom`、`SiteBadge`/`SitePanel`、`MeetingListPage`、`MeetingRequestCard`、`SecretarySettingsSection`、`KnowledgeDocsPanel`（可选只读浏览）。`RoomTabs` 在 leader 页面移除会议项；acceptance 保留。

### 7.7 前端测试策略

- **不写单测**；
- PR 只做 `typecheck` + `build`（防类型/构建坏）；
- 交互正确性由 main 的 E2E（E1–E10）覆盖；
- 视觉/响应式按 Stage 1 规范在里程碑人工走查。

## 8. 错误码 / 日志字段 / 配置项规范

- **错误码**：Go `internal/platform/errcode` 单一来源；API 返回 `code` 字符串；前端 union 手写、CI 比对（D3 §4）；
- **日志字段**：按 D5 §4 固定字段；`turn`/`tool.call`/`delivery`/`autogit` 必须有 `trace_id`、`agent_id`；测试断言字段；
- **配置**：`config.toml` 为准（D4）；解析失败启动即报错；未知字段忽略+警告；明确热加载/需重启边界；
- **版本 fail-fast**：driver `protocol`、MCP `apiVersion`、DB `user_version` 不匹配启动即报错，不静默降级。

## 9. 延后到对外前（设计保留，不在 Stage 4 做）

- nightly 定时任务（4 runtime 真机 smoke 自动化、`-race`、崩溃恢复）；
- release gate（四平台交叉编译、`checksums.txt`、签名/公证 checklist）；
- 升级/迁移演练（用上一版本真实数据目录升级一次）；
- 版本号/CHANGELOG/发布说明；
- 触发条件：准备对外发布（Stage 5 真实使用/发布）时再补，实现上不新增设计。

## 10. 风险 / 评审记录

1. **真机只在里程碑手工验证**：Stage 4 期间 4 runtime 差异靠手动跑 S2 脚本，可能漏问题；对外前必须补自动化；
2. **E2E 稳定性**：Playwright + 真实 hub + fake runtime 会有 flaky 风险（端口/时序），用随机端口、等待条件、固定测试数据控制；
3. **E2E 只覆盖 fake runtime**：测的是产品链路，不覆盖 4 种 runtime 原生行为（靠里程碑手工补）；
4. **无前端单测**：组件逻辑回归只能靠 E2E 与人工走查，接受；
5. **单元测试边界**：driver 协议用 fake agent 进程覆盖，fake 与真机行为不一致时只能靠手工 smoke 发现；
6. **测试隔离**：端口/socket/数据目录并行冲突，用随机端口 + `t.TempDir()` + Playwright 串行。

## 11. ADR / D 映射

| 来源 | D6 落点 |
|---|---|
| ADR-0001 单二进制 | §7.2 前端 embed |
| ADR-0002 driver 契约 | §3.1 driver 单元测试（fake agent 进程） |
| ADR-0003 分层传输 | §3.1 / §3.4 手工 smoke |
| ADR-0004 SQLite / ADR-0010 自动 git | §4 单元覆盖、§5.2 E8/E9 |
| ADR-0005 可观测 | §8 日志字段 |
| ADR-0007 安装脚本 | §9 延后（对外前） |
| D1 领域划分 | §4 场景清单 |
| D3 工具/API 契约 | §3.1 单元、§7.3 API client |
| D4 存储/迁移 | §5.2 E9 |
| D5 排障 | §8 日志字段 |


## 12. As-built 增补（Stage 4 整改，2026-12-10）

- **E2E 规模**：15 个 spec 文件 / 16 个用例（E1–E10 + E9 重启；T1 内嵌 SPA、T2 团队 API、T2-UI 团队 UI、T3 v1→v3 迁移、T4-OBS 观测、T4-ADMIN 需求管理/配置回滚/FTS）；主门禁改为"16 用例全绿"。
- **单测**：37 个 Go `*_test.go` + 165 个测试函数 + 1 TestMain（含 team/workspace/hardening/maintenance/obs/B7）；`-race` 覆盖 `internal/runtime/...`。
- **CI 现状**：无远端 runner；提供 `make check`（gofmt/vet/`go test ./...`/前端 typecheck）与 `make e2e`（`make build` + Playwright）两段本地门禁；§5.1 的 golangci-lint/前端 build/go build 目前不在 `make check`（`make build` 覆盖构建验证）。
- **真机验证**：Claude/Codex 真实回合 PASS，Docker mount/clone PASS；DSH 需 model/provider 与凭据、Pi 无 CLI/凭据（外部阻塞，见 `docs/stage4/remediation/real-smoke.md`）。真机集成测试仍默认 skip（`AG_RUN_*`），不进 CI。
- **错误码位置**：§8 写的 `internal/platform/errcode` 实际为 `internal/domain/shared/errors.go`（`shared.Code*`），以代码为准。
- **前端**：仍无前端单测（D6 §7.7），E2E 覆盖页面；测试门禁不引入前端单测。
- **开发模式落地**（2026-12-11）：§7.2 的 "`pnpm dev` + Vite 代理" 之外补了后端热重载——`make dev`（`scripts/dev.sh`）并行起 Vite 5180 与 hub 4517，轮询 `cmd/`、`internal/*.go` 自动重建重启；`make dev-hub` 只起后端；hub 支持 `--web-dir` 从磁盘直出 `web/dist`（dev-only，默认仍 embed）。

## 13. Skills v2 As-built（2026-12-12）

- E2E：18 个 spec 文件 / **20 个用例**；新增 `16-skills.spec.mjs`、`17-agent-names.spec.mjs`、`18-project-create.spec.mjs`；E1 覆盖 6 步 setup（CR-003 前 as-built；M7 改为 8 步）：
  - E1：01–04 next → 05 创建 leader → 06 创建项目 → Leader 页；
  - `S1` API：仓库 seed/CRUD、两个 leader 选择互不影响、leader 创建 niuma 选 skills、`worker_config` 热更后 prompt artifacts 刷新、删除被引用 skill 后 effective 跳过；
  - `S1-UI`：设置 → Skills 仓库（搜索/新建/Markdown 预览/保存）、Leader 配置勾选并保存；
- `T6`：agent id=slug（`^[a-z]+-[a-z]+$`）、展示名 title-case、显式名称保留、改名不改 slug；
- `T7`：setup 跳过后在项目页手动创建项目（名称/描述/列表/API）。
- 前端实现：`web/src/api/skills.ts`、`stores/skills.ts`、`components/settings/SkillsRepoSection.vue`、`components/ui/SkillChecklist.vue`、`lib/markdown.ts`；Leader 配置/创建 leader/创建 niuma/niuma 配置均从共享仓库选择；
- 无前端单测（沿用 D6 §7.7），UI 由 E2E 覆盖；`pnpm typecheck`/`build` 在 `make check`/`make e2e` 中执行。


## 14. D8 增量：分布式 flow 测试（2026-12-15）

D8 新增第三类测试：**分布式 flow 测试（headless，多进程/多机器）**，因为浏览器 E2E 无法覆盖 Node 重启、ack 丢失、WSS 重连、session resume。

- 不把分布式 UI E2E 当门禁；UI 仍沿用现有 Playwright 回归；
- 分布式 flow 跑 Hub + Node 两进程，默认 fake runtime，真实 runtime 作为 nightly/手工 smoke；
- 当前已有：Node API 单测/集成、`TestNodeWebSocketHelloAndHeartbeat`、E2E N1；`test/distributed` harness 覆盖 **M6-F1–F11**（2026-12-16 最终：本地 64.7s / 远程 Linux 49.7s **ALL PASS，`--strict`**，含 sleep/wake、seq/replay/离线排队、reconcile/revoke；M6.3 第一片时为 F1–F4，后续已扩展）；F12 真实 Claude Code 由本机 smoke 覆盖 PASS；E2E 历史基线 2026-12-15 为 21 用例，2026-12-16 Stage 4 后为 **29/29 passed**（schema v8 适配后）；
- 已落地（2026-12-16）：headless flow harness `test/distributed/run.mjs`（F1–F11：start/deliver/stop、sleep/wake、离线排队、Node/Hub 重启 replay、revoke、reconcile；本地/远程 ALL PASS）+ F12 真实 Claude Code smoke PASS（仅 Claude）；
- 远程 Linux Node 通过 `ssh cloud`（43.153.79.19），使用临时目录/端口，不碰现有 Multica；
- 覆盖：Node join/心跳/能力/撤销、放置/default/locked、start/deliver/stop、idle sleep/resume、Node 重启 backlog/ack 丢失、Hub 重启、离线排队、Hub-only 协作、代码边界；
- 详细矩阵与命令：[D8](D8-hub-node-execution.md)、[Stage4 M6](../stage4/M6-distributed-execution.md)。

门禁：

- PR：原单元 + 前端 typecheck + 分布式 L1/L2 flow（fake）；
- nightly：故障注入 + 真实 Claude/DSH resume；
- release：远程 Hub + Mac Node flow 验收。

## 15. CR-003 / M7 测试与验收增量（2026-12-15 计划；2026-12-16 验收通过；Stage 4 重构已落地并验证）

> **状态：E2E 29/29 passed（2026-12-16，23 个 spec 文件 / 29 tests，1.2m，exit 0，qa-e2e-2 最终；`make build` 后单 runner `E2E_HUB_PORT=45995 E2E_WEB_PORT=5273 npx playwright test`）**。本章用例是 M7 的验收输入；旧 21 条已按新 IA/契约重写/扩展为 29 条（E1=8 步 onboarding、E10 替换为全局多 leader 会议；新增 secretary/site、mentions、Settings Secretary 等 M7 用例）；覆盖 8 步 onboarding + 06 必选 secretary、Leader 房/审批/验收、meeting request→confirm 自动跳→多 leader/site→close 回位、Secretary tab/boss room/site/SitePanel、@Secretary 冷召回+/skill、Settings Secretary、autogit/restart/embedded/migration v1→v8/team/office/OBS/ADMIN/skills/names/project/prompts/nodes。**M6 已收口、M7 主体已落；M6+M7 已随 Stage 4 于 2026-12-17 验收通过；Stage 4 已关闭，Stage 5 进行中**。M6 最终：`test/distributed` **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude Code sleep→wake 同 session PASS**（仅 Claude；Codex/DSH/Pi 未跑，Pi 外部阻塞）；远程验收为同机单 runner + fake runtime；**2026-12-17 跨机 Hub↔Node 补验 C1–C5 ALL PASS（Mac Hub ↔ `ssh cloud` Linux Node，SSH 反向隧道，112.2s，fake runtime 仅远程）**。测试口径：需单 runner（并发两个 runner 时 SQLite 偶发 busy；最终验收中 `08-autogit` 曾 1 次 `database is locked (517)`，立即复跑 29/29 passed，记为后续硬化项）；09 重启用 isolated hub（旧 hub 重启后不自动 resume 的缺口曾属 M6.6，已由 M6.6/F8 replay 收口）；MCP 1KB 截断需读 tmp；Cmd+K 知识全文、图片/富文本 token 后置。

### 15.1 单元测试（PR，新增/扩展；计划）

| 面 | 必须覆盖 |
|---|---|
| secretary 生命周期 | 全局单例（重复创建 → `SECRETARY_EXISTS`；并发创建只成功一个）；`role=secretary`；不得删除（`SECRETARY_UNDELETABLE`）；启停/重启/重置会话；切换 runtime 开新 session 且保留知识；重置会话不清知识；非 leader/niuma 归属；不创建 leader todo/验收 |
| onboarding | 8 步；06 必选（未创建 secretary 不能完成 onboarding → `SECRETARY_REQUIRED`）；06 失败停留；07/08 可跳过；创建 secretary 同时建 boss room、加入既有 leader room/acceptance/open meeting room、后续新 leader room 自动含 secretary；已有实例一次性创建只成功一次 |
| site 核心 | 每个 principal 恒有且仅有一个 site；默认（boss→boss room、leader→leader room、niuma→office、secretary→boss）；允许集合（niuma 不可 acceptance）；打开/读/`room_read`/`no_reply` 不切；`room_say` 切发送者；secretary `room_say` 不切（恒随 boss）；boss 在 leader room 任意消息强制召回 leader；mention 仅 boss/secretary 触发；meeting @ 仅当前成员；非成员不被拉入/不可读写；`room_enter` 仅成员且 secretary 无效；`acceptance_submit` 不切 site，验收房发消息才切；验收关闭回 leader room |
| site×delivery | 仅 site 房间实时投递；非 site 进 backlog，可 `room_read`；site 变化后 backlog 重算；旧 site pending 不误投；不丢不重；secretary 跟随 boss 的投递；Node 无关（Hub 状态） |
| rooms | 5 类 kind/成员/生命周期；boss room 唯一持久；leader room 三人；office 隔离 boss/secretary；acceptance 三人、niuma 不可；closed meeting 只读历史；无嵌套会议；direct/work 退役映射 |
| meeting | request→confirm→open→close 状态机；leader 只能 request（不能 confirm/close/create）；boss/secretary 可 confirm/close/create；request 不建房/不改 site；confirm 建房、全员入场、记录 preMeetingSiteId、幂等；close 仅 site 仍在 meeting 的成员回 pre；已召回保留；pre 已关闭回 home；cancel requested；多 leader/可选 niuma；全局列表含 closed；分钟字段非闸门；无 summarizer 调用 |
| 强制召回 | boss leader room 任意消息；boss/secretary mention；@secretary 仅 boss 召唤；leader/niuma @ 不触发；niuma 无额外召回；不改 membership；审计/site.changed |
| 知识/记忆 | `knowledge_*` root 权限（agents owner/boss read；boss dir secretary write + boss/leader read；project 权限）；路径穿越/越界/符号链接拒绝；secretary 不可读别的 agent 目录；无 `boss_memories` / 无 memory 表；无 curator/自动注入；`memory_capture`/`boss_memory_*` 已移除；白板路径 target；autogit 覆盖 knowledge 且忽略运行时 `/agents/` |
| 审计/身份 | secretary 自己 token（非 boss token）；authorKind=secretary；audit actor=secretary/delegatedBy=boss/source；`decision` 由 secretary 发 author 仍 secretary；leader/niuma decision FORBIDDEN；伪造 delegatedBy 被忽略；高风险原指令引用 |
| 迁移 v7 | kind 映射 direct→leader、work→office；agent_sites 回填；meetings 重建；drop boss_memories；audit 列；旧库升级/失败回滚；无 secretary 实例的一次性创建回填；白板移动（若实施） |
| 回归 | 既有 acceptance 全流程/关闭/回退（含 secretary membership）；既有审批/知会/验收卡；既有 E2E 21 用例不因 site 规则退化 |

### 15.2 E2E 计划（main；M7；已落地，29/29 passed）

> ID 为暂定；最终编号/数量 M7 定稿。每条都走真实 hub/SQLite/git/fake runtime；涉及秘书 runtime 时用 fake runtime 脚本模拟 secretary 发言/decision（不接真实 LLM）。

| ID | 场景 | 走法 | 关键断言 |
|---|---|---|---|
| M7-E1 | onboarding 8 步 + 06 秘书必选 | `/setup` 01–04 → 05 节点 → **06 选 runtime/model 创建 secretary** → 07 leader → 08 项目 → 首页 | 06 无跳过/必须有 secretary；创建失败停本步；成功后有唯一 secretary、boss room、已有/新建 leader room 含 secretary；`GET /sites` 有 boss/secretary；`onboardingCompleted` 仅在 secretary 后 |
| M7-E2 | 秘书 tab / boss room / 未读 | Leader 列表最前秘书 tab（有未读）；点击打开 boss room；boss 发消息；leader 列表不出现 secretary 行；Cmd+K 仍搜索 | 打开 tab/历史不切 site；boss 在 boss room 发消息 → boss site=boss room、secretary 跟随；消息 authorKind 正常；Cmd+K 不是秘书入口；移动端入口存在 |
| M7-E3 | site 展示与切换 / 投递边界 | 设 leader site=office（或初始 leader room 后切）；boss 在 leader room 发消息（不 @）；在另一 room 发消息；打开 page/Cmd+K；查 `GET /sites`、`room_read`、turn 记录 | 页面展示每角色 site；打开不切、发消息才切；boss 在 leader room 任意消息 → leader 强制召回；非 site room 不实时投递（backlog 可 `room_read`）；`room_enter` 仅显式；secretary 始终=boss；`site.changed` 事件 |
| M7-E4 | 会议：request→confirm→auto-jump→multi-leader→close | leader A 在 leader room `meeting_request`（含 leader B）→ boss UI 确认 → 自动跳转 meeting room → 多 leader 发言 → 关闭；中途召回一个成员；再查历史 | request 卡片/待办、不建房/不改 site；确认后 room=meeting、全员（boss/secretary/A/B）入场、preMeetingSite 记录、boss 自动跳 `/rooms/meeting/:id`；leader 不能 confirm/close；close 仅仍在 meeting 的成员回 pre，被召回者保留；closed 历史可读、全局列表保留；无纪要字段也 close 成功；无 summary LLM 调用 |
| M7-E5 | @secretary / meeting @ / 消息身份 | 在 leader room `@secretary`（boss 发）触发；leader 发 `@secretary` 观察；meeting room boss/secretary @ 某成员；查看消息/审计 | 仅 boss 的 @ 触发 secretary；leader 的 @ 不算召唤；meeting @ 仅 boss/secretary 且只召回当前成员；secretary 消息 authorKind=secretary、UI 样式 “Secretary（代表 boss）”；audit actor=secretary/delegatedBy=boss；非成员不被拉入会议 |
| M7-E6 | Settings → Secretary | 打开 Settings；改 runtime/model/provider/system prompt/skills（默认 secretary-duty）；停止/启动/重启；重置会话；切换 runtime；查看 site | 唯一 secretary，无新建/删除入口；默认选中 secretary-duty；保存写入 config/agent config + 审计；切换 runtime 提示新 session 且旧 session 不 resume；重置会话清空上下文但保留 knowledge 文档；状态/site 正确；不能删除（API 403） |
| M7-E7 | 记忆/知识目录 | 用 secretary 通过 knowledge_* 写 `agents/<secretaryId>/open-items.md`、`boss/preferences.md`、项目知识；leader 读 boss/；leader 读别的 agent 目录；检查文件系统/DB/自动 git | 目录正确（无 knowledge/secretary）；权限矩阵生效；`boss_memories` 表不存在；无 open_items/leader_briefs 表；无 memory_capture/boss_memory_* 工具；文件进自动 git；白板目标路径（若 M7 迁移）且仍 markdown 页 |
| M7-E8 | 无一次性总结 / 无 DB 记忆 | 会议中不写任何纪要就 close；全程检查日志/DB/SSE；用 secretary 写 room 纪要 + 项目知识 | close 成功（无 hard gate）；无 summary LLM/job/表/接口调用；纪要只来自 secretary 的 room 消息/知识 markdown；DB 无 memory 表；静态/运行时确认无 summarizer |
| M7-E9 | 审计/安全 | 用 secretary token 调 MCP；检查消息/审计；尝试用 leader/niuma 发 decision；确认 secretary 不能读非成员 room/其他 agent 目录 | actor=secretary、delegatedBy=boss、source room/message；消息 authorKind=secretary；secretary 不是用 boss token；无额外权限弹窗；越权被 membership/role 正常拒绝；高风险 action 留 boss 指令引用 |
| M7-E10 | acceptance room 回归（CR-003 修正） | 既有 E5：submit→验收房→boss 通过；检查 membership/site；尝试把 niuma 放入 acceptance；验收关闭/回退 | acceptance 仍是合法 site：boss/leader/secretary 可处；niuma 不可（非成员/拒绝）；`acceptance_submit` 不切 site，验收房发消息才切；秘书可代表 boss decision（authorKind=secretary）；通过/打回/关闭后仍在该房的 boss/leader 回 leader room；既有验收待办/关闭/通知不退化 |
| M7-E11 | 既有数据升级 + 一次性创建秘书 | 用无 secretary 的旧数据目录启动 → 秘书 tab/Settings 显示一次性创建 → 创建 → 检查既有 leader/acceptance/open meeting 回填、boss room、site | 只创建一次；不出现第二个/删除入口；旧 leader room 含 secretary；acceptance 房含 secretary；旧 kind 已映射（direct→leader、work→office）；boss/secretary site=boss room；迁移失败回滚 |

- **执行顺序与结果**：E1（新 8 步）→ 既有 E2–E9 回归 → M7 用例。2026-12-16 最终：旧 21 条已按新 IA 改写/扩展（E1/E10 由新流程替换，旧文件删除），新增 M7 用例，**全量 23 spec 文件 / 29 tests，29/29 passed（1.2m，exit 0）**。本轮同步修复：fake 回声风暴、boss 被当 agent 投递、boss/secretary site 标签、fake whoami 1KB spill、09 跨 worker 重启、16-skills 加载时序、共享 office 多 niuma 等。**2026-12-17 随 Stage 4 验收通过；Stage 4 已关闭，Stage 5 进行中。**
- 里程碑退出：`make check` 绿；M6/M7 单测；E2E **29/29 通过**（旧 21 基线已按新 IA 重写/扩展 + M7 新增用例）；distributed **F1–F11 本地/远程 ALL PASS + F12 真实 Claude PASS**；验收清单（[M7](../stage4/M7-secretary.md)）逐项证据；boss 手工走查 onboarding/秘书 tab/boss room/site/会议/设置/知识目录与最终验收。

### 15.3 分布式 flow（D8 关联）

- secretary 是 Node 上的普通 agent：M7 不新增独立分布式 harness；复用 M6 flow 覆盖 secretary 在 Node 上的 start/deliver/sleep/resume（若 M6 placement 已支持，M7 补一条 secretary 最小 flow 回归）。
- site/meeting/preMeetingSite 是 Hub 控制面逻辑，不需要新的远程 Node 测试类型；M6-F1–F12 回归不因 M7 改变。
- 手工走查：4 runtime 真机 smoke 仍按里程碑；secretary 可任选已有 runtime 做最小回合 smoke（不要求 4 个都配 secretary）。

### 15.4 验收 checklist（与 M7 文档对应）

- [ ] onboarding 8 步（06 必选）与既有实例一次性创建；
- [ ] 秘书 tab → boss room；打开不切 site；Cmd+K 仍搜索；秘书不入 Agents 列表；
- [ ] site 展示/切换/强制召回/backlog 语义；secretary 恒随 boss；
- [ ] 会议 request→confirm→auto-jump→多 leader→close 回位/历史；leader 不能开/关；@ 规则；
- [ ] @secretary 仅 boss 触发；消息身份/审计；
- [ ] Settings → Secretary 全字段/启停重启/重置/切 runtime；
- [ ] 知识目录/权限/无 boss_memories/无 DB 记忆/无 summarizer；
- [ ] acceptance 仍为合法 site（boss/leader/secretary；niuma 不可）与原流程回归；
- [ ] `make check` 绿；E2E 计划用例全绿并回写数量；文档 as-built 回写；
- **M7 验收结论（2026-12-17）**：以上验收目标已随 Stage 4 验收通过（见 [acceptance.md](../stage4/acceptance.md)）；E2E 29/29、distributed F1–F11 本地/远程、F12 Claude、跨机 C1–C5 均通过；Stage 4 已关闭，Stage 5 进行中。
