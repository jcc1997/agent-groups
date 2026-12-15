# D6 测试、CI 与前端工程方案


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录，待 Stage4 清理。


- 版本：v0.7（D8 分布式 flow 测试补充，2026-12-14；不改原 Stage4 UI 门禁）
- 日期：2026-12-09
- 输入：D1–D5；Stage 1 页面/交互规范；Stage 2 S2 真机矩阵
- 范围：Stage 4（内部开发、不对外）的测试与 CI 门禁、前端工程（构建/嵌入/API client/路由/状态/测试）、错误码与配置规范
- 不在本篇：完整用例集（随功能补）、CI yaml 细节、性能测试目标
- v0.3 修订：暂不对外，先不做 nightly / release 两阶段。
- v0.5 修订：前端不做单测；main 的完成标准是端到端测试（E2E）通过 = ready to use。
- v0.6 修订（boss）：**项目内没有"集成测试"这个概念**——一个 feature 的改动由同一个 MR 改完整条链路，不存在"多个团队分别开发再对接"的场景。**我们只有两类测试：单元测试 + E2E**。原"集成/契约"里的内容分别并入这两类（见 §3.2）。

## 1. 当前阶段的边界

Stage 4 是**内部开发、不发布**：没有外部用户、不需要发版节奏。测试只保留两段：

```
本地开发（写代码时） → PR 合入（质量门禁） → main（E2E 通过 = ready to use）
```

- **不做的**：nightly 定时任务、release gate、签名/公证、升级演练、真机 smoke 自动化——都等对外前再加（§9 列清单，设计上不丢）；
- **真机**：Stage 4 用每里程碑手工跑一次 S2 的 smoke 脚本验证 4 runtime，不进 CI、不算门禁；
- **前端**：不写单测；PR 只做 `typecheck`/`build`；交互靠 E2E + 人工视觉走查；
- **完成标准（DoD）**：PR 门禁全绿 + main 合入后 **端到端测试（E1–E10）全绿 = ready to use**。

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
| 验收：submit → 房间+卡+待办；decision → 关需求+停 niuma+写记忆 | 单元（编排逻辑）+ E2E（E5） |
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

### 5.2 main：端到端测试 E1–E10（通过 = ready to use）

- 位置：`test/e2e/`，`pnpm exec playwright test`；
- 环境：真实 web 构建产物 + 真实 hub（临时数据目录、真实 SQLite、真实 git）+ **fake runtime**（hub 内假 agent，脚本化）+ fake docker runner；浏览器 Chromium；
- 组织：一个顺序 story（首次启动 → 建 leader → 业务闭环），子测试 E1–E10 顺序执行；
- **E1–E10 全部绿 = 端到端测试通过 = ready to use**；红了当天修（不允许长期红）。

| # | 场景 | 走法 | 关键断言 |
|---|---|---|---|
| E1 | 首次启动 + 认证 | 打开 `/setup` → 看 runtime 检测 → 创建 leader → 进入直聊 | `config.toml` 生成；DB 迁移到最新；无 token 401；带 token 可读 `/meta` |
| E2 | 直聊闭环 | boss 发消息 → fake runtime 收到 → 调 `room_say` → 页面实时显示 | SSE 收到 `message.created`；seq 单调；投递实际 mode 回传 |
| E3 | 通知 inbox | fake runtime 触发通知（task.assigned）→ delivery 合并推送 | notice 不占房间 seq/水位；合并推送只发一次；`notice_list/read` 标已读 |
| E4 | 审批卡 | leader `room_say(approval_request)` → 页面出现卡片 → boss 点同意 | 卡片 kind 正确；todo pending→done；decision 唯一；下回合 fake runtime 收到 decision |
| E5 | 验收 | `acceptance_submit` → 验收房间出现 → boss 通过 | requirement closed；leader 停 niuma；knowledge 写记忆；房间关闭；todo done |
| E6 | 工具大输出 | API/工具触发 `room_read` 大结果 | 返回 tmp 目录 path + bytes/lines；文件真实存在可读 |
| E7 | async 容器（fake docker） | `image_build` → `image_list`；`container_exec` → `container_logs` | image building→ready；exec running→succeeded + exitCode |
| E8 | 自动 git | kb_write、需求/验收事件 | 文件落盘；git log 有 `auto: ...` commit；DB/日志/workspace 被 ignore |
| E9 | 迁移 | 用 fixture 旧数据目录启动 → 打开页面 | `user_version` 升到最新；旧数据可读；迁移前先自动 commit |
| E10 | 会议 | `meeting_request` → 会议房间 → boss 消息 → `meeting_close` | 房间关闭；待办 done；时间线完整 |

约定：E1 先跑（初始化全局状态）；E2→E10 顺序；E2/E4/E5/E10 走浏览器 UI，其他子测试用 API/FS 断言（同一套真实栈）。

## 6. 与 Stage 4 里程碑

- 随功能提测：功能合入时带上对应单元测试，PR 门禁检查，不在里程碑末尾补测试；
- 里程碑退出标准：功能单元测试绿（PR）+ E2E 相关子测试绿 + boss 手工走查（真机 4 runtime 跑一次 S2 smoke + 视觉检查）；
- 里程碑顺序：M1 引导/设置 → M2 直聊+卡片 → M3 验收 → M4 项目/知识库/白板 → M5 会议/细节。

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
| `/setup` | 首次启动/引导 | runtime 检测、创建 leader | M1 |
| `/` | leader 列表 + 直聊 | 消息、审批/知会卡、裁决、未回复状态 | M2 |
| `/rooms/acceptance/:id` | 验收房间 | 验收卡、追问、通过/打回 | M3 |
| `/projects` / `/projects/:id` | 项目/需求/任务 | 需求树、任务列表（branch/MR） | M4 |
| `/projects/:id/knowledge` | 知识库 | 文件树/阅读/检索 | M4 |
| `/projects/:id/board/:reqId` | 需求白板 | 页/块渲染与编辑 | M4 |
| `/settings` | 设置 | runtime 状态、token、自动 git、日志路径 | M1 |
| `/rooms/meeting/:id` | 会议房间 | 会议消息 | M5 |

### 7.5 状态与数据层

- SSE 增量 + REST 补拉；消息按 seq 去重合并；
- 卡片状态前端派生（pending/decided），裁决后原地更新；
- boss 发送乐观更新 + 失败重试；
- 断线指数退避 + `Last-Event-ID` 补拉；
- 未回复/失败状态按 D2 §8.1 展示，不伪造内容。

### 7.6 组件边界（沿用 Stage 1 组件规范）

`LeaderRow`、`RoomTabs`、`MessageCard`、`AcceptanceCard`、`DecisionBlock`、`Composer`、`AgentStatus`、`RuntimeBadge`、`EmptyState`、`ErrorBanner`。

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

## 10. 风险 / 待评审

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

- E2E：18 个 spec 文件 / **20 个用例**；新增 `16-skills.spec.mjs`、`17-agent-names.spec.mjs`、`18-project-create.spec.mjs`；E1 覆盖 6 步 setup：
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
- 当前已有：Node API 单测/集成、`TestNodeWebSocketHelloAndHeartbeat`、E2E N1；`make e2e` 22/22；
- 待补：headless flow harness（start/deliver/stop、sleep/resume、restart replay）；
- 远程 Linux Node 通过 `ssh cloud`（43.153.79.19），使用临时目录/端口，不碰现有 Multica；
- 覆盖：Node join/心跳/能力/撤销、放置/default/locked、start/deliver/stop、idle sleep/resume、Node 重启 backlog/ack 丢失、Hub 重启、离线排队、Hub-only 协作、代码边界；
- 详细矩阵与命令：[D8](D8-hub-node-execution.md)、[Stage4 M6](../stage4/M6-distributed-execution.md)。

门禁：

- PR：原单元 + 前端 typecheck + 分布式 L1/L2 flow（fake）；
- nightly：故障注入 + 真实 Claude/DSH resume；
- release：远程 Hub + Mac Node flow 验收。
