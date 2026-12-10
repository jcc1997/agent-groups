# 40 文档与测试

- 对应提交：`beedc49`（2026-12-10 工作区；代码状态 = Stage 4 交付）
- 范围：docs 文档体系与维护规则、文档 ↔ 代码一致性检查点、测试体系（单元 / DB / E2E E1–E10 断言覆盖）、测试缺口、CI 现状与建议
- 方法：只读核对 `docs/` 全树、`README.md`、`ROADMAP.md`、`Makefile`、`cmd/`、`internal/**/*_test.go`、`web/package.json`、`test/e2e/**`；引用格式遵循本目录约定（代码用 `文件:函数`，文档用路径，不写行号）；不确定处标 `待核对`

## 1. 文档体系

### 1.1 目录地图

| 目录 | 内容 | 规模 |
|---|---|---|
| `README.md` / `ROADMAP.md` | 产品入口事实（是什么/依赖/命令/限制）+ 阶段状态与 handoff | 2 篇 |
| `docs/README.md` | 文档总索引（guide + stage1–4） | 1 篇 |
| `docs/guide/` | boss 使用、安装运维、排障（面向使用与运维） | 3 篇 |
| `docs/stage1/` | 产品定义 v1.6、交互规范、Vue 原型、验收（冻结） | 23 篇 + `screens/`、`ui-design/`、`review/` |
| `docs/stage2/` | 计划、ADR-0001–0010、spike 证据 | `decisions/` 11 篇、`spikes/` 3 篇、`spike/`（s1/s2 证据） |
| `docs/stage3/` | D1–D7 设计、`plan.md`、README | 9 篇 |
| `docs/stage4/` | Stage 4 交付记录 + 本 review 目录 | README、M0 记录、`review/`（并行产出） |
| `mvp/` | 冻结的 MVP 代码与文档 | 不属于当前产品文档 |

### 1.2 分类、读者与权威性

| 文档类 | 读者 | 权威性 | 维护规则 |
|---|---|---|---|
| `README.md` | 首次接触者/使用者 | **入口事实**：命令、依赖、数据与 token 行为、已知限制 | 交付变化时同步；与 guide 冲突时以 README + guide 合并修正 |
| `ROADMAP.md` | 协作方/boss | **阶段状态与 handoff 权威** | 每 stage 收尾更新状态、决策日志、目录块（现状见 §2.3） |
| `docs/guide/` | boss / operator / 排障者 | **使用与运维事实** | 行为变化同步；建议补「版本 + 日期 + 对应提交」头（当前无） |
| `docs/stage1/` | 产品/设计 | **产品行为权威（已冻结）**，不随后续代码更新 | 只读；交互变更须新开决策，不直接改冻结文档 |
| `docs/stage2/decisions/` | 全员 | **架构决策权威（ADR）** | 不重开；修订需在 ADR 内追加 amendment（v0.3 已按此处理） |
| `docs/stage2/spikes/` | 全员 | 选型证据（历史） | 只读；`spike/`（证据）与 `spikes/`（摘要）双目录并存，注意区分 |
| `docs/stage3/` | 实现者/reviewer | **设计权威（D1–D7 已确认）** | 追加不重写；设计与实现偏差集中登记在 review 目录 |
| `docs/stage4/README.md` + `M0-*.md` | 交付评审 | Stage 4 状态/已知限制；M0 记录是**当时快照** | 里程碑记录按快照维护，不随现状回改；已知限制随 hardening 收敛 |
| `docs/stage4/review/` | boss / reviewer | 当前实现 + 设计偏差 + 测试覆盖（review 材料，非产品文档） | 每篇标对应提交；引用不写行号；不确定标 `待核对` |

## 2. 文档 ↔ 代码一致性检查点

### 2.1 事实来源对照

| 事实 | 文档来源 | 代码/实现来源 | 核对方式 |
|---|---|---|---|
| 构建/运行/测试命令 | `README.md`、`Makefile` | `Makefile` 目标 build/web/test/fmt/run/clean、`cmd/agent-groups/main.go:run` | 逐目标比对 |
| 数据目录与权限 | `docs/guide/operator.md` §3、`README.md` 数据与配置 | `cmd/agent-groups/main.go:runHub`（umask 077）、`internal/runtime/manager.go`（hub.sock/agent 目录）、`internal/infra/autogit` | 目录名/文件权限抽查 |
| config.toml 键 | guide §5 | `internal/platform/config/config.go:Default`、`config.toml` 模板 | 5 个块/键比对 |
| runtime 准备与 fake | guide §6、README 快速开始 | `internal/runtime/detect.go`、`internal/app/app.go:e2eFakeRuntime`、`internal/infra/docker/fake.go` | 环境变量与检测分支比对 |
| API / SSE / 错误码 | `docs/stage3/D3-tools-api-contracts.md` §3/§4 | `internal/hub/server.go:Handler`、`internal/platform/events/bus.go`、`internal/domain/shared/errors.go` | 路由/事件类型/错误码集合比对 |
| 工具清单 | D3 §2.1（v1 共 51） | `internal/app/*.go:registerTool`（48 个唯一名） | 名称集合 diff（§2.3-1） |
| DB 表与迁移 | D4、`docs/stage4/M0-*.md` | `internal/infra/sqlite/schema_v1.sql`（27 普通表 + kb_fts）、`internal/infra/sqlite/db.go:migrations`（v1/v2） | 表数、`LatestVersion`、迁移测试 |
| 进程模型 v0.3 | `docs/stage4/README.md` §进程模型变更、guide | `cmd/agent-groups/main.go`（仅 hub/version）、`internal/runtime/driverproc.go`、`plugins/dsh/` | 子命令与进程目录比对 |
| 质量门槛 | D6 §5/§7.7、stage4 README | `Makefile`、`web/package.json` scripts、`test/e2e/` | 命令可执行性 + E2E 运行结果 |
| 已知限制 | `docs/stage4/README.md` §已知限制 1–11 | 逐条 grep：锁、清理、docker、kb_index、超时/QPS、token CLI、OTel | 见 §2.2/§2.3 |

### 2.2 已验证一致（抽查）

- README 命令与 Makefile 目标一致；默认端口 `4517`、数据目录优先级 `--data-dir > $AG_HOME > ~/.agent-groups` 与 `config.Default`/`resolveDataDir` 一致；
- 首次启动一次性 boss token、设置页轮换后旧 token 立即失效，与 `internal/hub/server_test.go:TestM4BossReadAPIsSettingsAndTokenRotate` / `internal/app/admin_test.go:TestRotateBossTokenRevokesOldToken` 一致；
- D4「27 张普通表 + FTS5」与 `internal/infra/sqlite/migrations_test.go:TestOpenMigratesToLatest`（28 张含 kb_fts，trigram tokenizer）一致；
- 错误码信封 `{ok,data|error{code,message,hint,retryable}}`、19 个 code 常量与 D3 §4 基本一致（差异见 §2.3-2）；
- v0.3 进程模型（hub + agent 本体，driver 在 hub 进程内）与 `main.go` 子命令（hub/version，无 adapter）、`docs/stage4/README.md` 披露一致；
- stage4 README 已知限制 #1/#3/#4/#5/#6/#8/#9/#10/#11 均可在代码中找到对应现状（无锁、无 tmp 清理、仅 fake docker、无后台增量索引、无 MCP 超时/QPS 强制、SSE ring 1024、内嵌仅 make build、无 token CLI、无 OTel/turn 记录）。

### 2.3 已发现漂移（建议 Stage 5 统一收敛）

| # | 严重度 | 文档说法 | 代码事实 | 建议 |
|---|---|---|---|---|
| 1 | 高 | D3 §2.1「v1 共 51 个工具」 | 实际注册 48 个：缺 `room_enter`、`worker_spawn/list/stop/config`、`task_assign/status/note`（8）；多 `project_create/list/read/update`、`task_list`（5） | 决策：补实现或把 D3 标注为"设计全集，实现差异见 review"；E2E/MCP 文档不要引用未实现工具 |
| 2 | 中 | D3 §4 错误码表（18） | 实际 19，新增 `TOOL_NOT_FOUND`（MCP 用） | D3 追加该码或注明 MCP 专用 |
| 3 | 中 | D3 §3.3 事件类型 8 种（含 `system.notice`） | 生产代码只 publish 7 种，`system.notice` 仅测试/前端防御性处理 | 确定是否保留契约；保留则补发布点，不保留则改 D3 |
| 4 | 中 | D6 §8「错误码单一来源 `internal/platform/errcode`；前端 union CI 比对」 | 实际 `internal/domain/shared/errors.go`；前端 `web/src/api/client.ts:ApiErrorCode` 手写但无 CI 比对 | 改 D6 路径；补 CI 后加 codegen/比对 |
| 5 | 高 | `/meta` 暴露 `logs.hub = <data>/logs/hub.log`；guide §10 引导按此排障 | `cmd/agent-groups/main.go:setupLogging` 只写 stderr，仓库内无 hub.log 写入者（仅 `autogit_test` 自建假文件）；`internal/app/app.go:Meta` 只声明路径 | 补 MultiWriter 落盘，或改 /meta/guide 如实写"stderr + 重定向"；`待核对` 是否计划在 Stage 5 补 |
| 6 | 低 | D6 §8 日志字段要求 `trace_id`/`agent_id`；D5 turn 记录 | 未实现（stage4 已知限制 #11），日志多为普通 slog 字段 | 在 D5/D6 标"Stage 5 落地"，避免读者按契约 grep |
| 7 | 低 | `ROADMAP.md` 末尾「目录」块 | 只列 mvp/docs stage1–3，缺 stage4、docs/guide、cmd/internal/web/test | 收尾时同步目录块 |
| 8 | 中 | `docs/stage4/review/README.md` 链接 `../../guide/editor.md` | `docs/guide/` 仅 operator/boss-usage/troubleshooting，无 editor.md | 修正链接（review 材料自检） |
| 9 | 低 | `docs/README.md`、`docs/stage4/README.md` 未收录 `review/` | review 目录已建立并在 README 索引内 | review 收尾时补两条索引 |
| 10 | 低 | D6 §5.2 E3 举例 `task.assigned` 通知 | 实现产生 `approval.resolved`/`acceptance.resolved` 通知 | 更新 D6 示例或补 task 通知类型 |
| 11 | 低 | `docs/stage4/M0-*.md` 写 `user_version=1`、`hub/adapter/version` 子命令 | 现状 schema v2、仅 hub/version（v0.3 已删 adapter） | 已注明是 M0 快照即可；阅读时勿当现状 |
| 12 | 低 | 真机测试开关 | `AG_RUN_DSH_INTEGRATION=1`、`AG_RUN_REAL_DRIVER_INTEGRATION=1` 只写在测试文件注释，README/D6/guide 未列 | 在 README「常用命令」或 D6 补两条 env 说明 |
| 13 | 低 | `docs/stage2/spike/` 与 `docs/stage2/spikes/` 并存 | 前者证据目录、后者摘要文档，命名易混 | 文档维护时在 README 说明，或后续合并命名 |
| 14 | 低 | guide 三篇无版本/日期/对应提交头（review 约定要求） | 文件头只有标题与面向说明 | 统一补头，便于漂移定位 |

`待核对`：D2 driver 协议版本 / MCP `apiVersion` 的 fail-fast 是否逐条落地（本次未逐行核对）；同目录其余 review 文档（`01/10/11/12/domains/flows`）为并行产出，其内部引用与本文口径需在收尾时交叉校对。

### 2.4 如何发现文档漂移（可复用检查点）

1. 契约数量核对：`grep 'mux.Handle' internal/hub/server.go`、`grep 'registerTool' internal/app/*.go`、`grep 'a.publish' internal/app/*.go`、`internal/domain/shared/errors.go` 常量，分别对 D3 的端点表/工具表/事件表/错误码表；
2. 配置与行为核对：`internal/platform/config/config.go:Default` ↔ guide §5；`internal/runtime/detect.go`/`internal/app/app.go:e2eFakeRuntime` ↔ guide §6；
3. 数据与迁移核对：`internal/infra/sqlite/db.go:migrations`、`schema_v1.sql` ↔ D4/M0 记录；`migrations_test.go` 断言的表数/FTS 行为；
4. 质量门槛核对：`Makefile`、`web/package.json` scripts、`test/e2e/playwright.config.ts` ↔ D6 §5/§7.7 与 README 命令；
5. 链接与索引核对：Markdown 相对链接存在性（本次已发现 §2.3-8）、`docs/README.md`/ROADMAP 索引完整性；
6. 收尾纪律：每篇交付文档标「对应提交」，设计与实现偏差只登记在 review 目录，不悄悄回改已确认设计。

## 3. 测试体系

### 3.1 单元测试分布

共 21 个 `*_test.go`（其中 `internal/app/testenv_test.go`、`internal/hub/testenv_test.go` 为测试环境 helper，无 Test 函数），103 个 `Test*` 函数；默认路径全部 hermetic（临时目录/内存 fake）。

| 包 | 文件（测试数） | 覆盖行为 |
|---|---|---|
| `internal/hub` | `server_test.go`(14)、`static_test.go`(4) | health/鉴权/leader 创建启动、消息投递与幂等、SSE Last-Event-ID、MCP、审批/验收、房间关闭、M4 读 API/settings/token、board、SPA 嵌入与 `WEB_NOT_BUILT` |
| `internal/app` | `tools_test.go`(21)、`admin_test.go`(4) | room_say 批量/闸门/回滚、delivery 合并窗口、decision 校验、验收编排（停 niuma）、通知 inbox、线程、work/知识/白板/容器 async、meeting、tmp 溢出、settings 原子写、token 轮换 |
| `internal/domain` | delivery(3)、rooms(4)、whiteboard(4) | 投递信封/署名、卡片 kind 校验与 decision 解析、白板解析/序列化/跨页引用/id |
| `internal/infra` | sqlite(4)、autogit(3) | 迁移到最新/FTS5/幂等/split、自动 git 提交/防抖/checkpoint/ignore |
| `internal/platform` | config(3)、events(3)、token(2) | 默认配置/未知键/校验、事件 ring 回放/有界/取消、token 前缀与哈希 |
| `internal/runtime` | manager(18)、adapters(1)、vendor fake 进程(3×4)、env-gated 真机(3) | fake/DSH/driver 生命周期、resume/退避、ready 超时、panic/hang 隔离、孤儿清理、dispatch；真机测试默认 skip |

### 3.2 DB / 集成 / fake 边界

- **迁移测试**：只从空库验证「迁移到 `LatestVersion`（v2）+ 28 张表 + FTS5 MATCH + 重复 Open 幂等」；**没有**用旧版本 fixture 走 v1→v2 的升级路径测试（真实升级路径仅在手工/E9 同版本重启中间接覆盖）。
- **真机集成测试**（默认 skip，不进 CI）：`AG_RUN_DSH_INTEGRATION=1` 跑真实 dsh Host/插件握手与 MCP discovery（不调模型）；`AG_RUN_REAL_DRIVER_INTEGRATION=1` 跑真实 Claude/Codex 单回合（花一次便宜模型调用）；Pi 无真机测试。
- **fake 边界**：fake runtime（进程内、env gated、自动 `room_say` 回复、按 agent token 走 MCP）、fake docker runner（`AG_FAKE_DOCKER=1` 状态机）、vendor driver 的 fake agent 进程。fake 覆盖协议与编排，不覆盖真实 vendor 行为。

### 3.3 E2E 结构与运行

- 结构：`test/e2e/` 9 个 spec、10 个 test（E1–E10）；`global-setup.mjs` 要求先 `make build`，用临时数据目录启动 `bin/agent-groups`，注入 `AG_E2E_FAKE_RUNTIME=1`、`AG_FAKE_DOCKER=1`，从 stdout 提取一次性 token 写入 `.tmp/hub.json`；Playwright `webServer` 启动 Vite dev（5273）并把 `/api/v1`、`/events` 代理到 `E2E_HUB_PORT`（默认 45990，经 `AG_HUB_ORIGIN` 传入）；`workers: 1` 顺序执行，teardown 杀 hub 并删临时目录。
- 运行：`make build` → `cd test/e2e && npx playwright test`（可选 `E2E_HUB_PORT`/`E2E_WEB_URL`/`E2E_HUB_BIN`）；最近一次 `test/e2e/test-results/.last-run.json` 为 `passed`。
- 顺序：按文件名 01→09 执行，与 E 编号不完全对应；E9（重启 hub）在最后，重启不影响前序用例。
- 判定：E1–E10 全绿 = main 通过 = ready to use（D6 §5.2）。

### 3.4 E1–E10 断言覆盖

| # | spec | 路径 | 实际断言 | 与 D6 设计断言的差异 |
|---|---|---|---|---|
| E1 | `01-setup-and-chat` | UI | `/setup` 可见 → 填名字/选 fake → 创建 → leader 行出现 | 未断言 config.toml 生成、DB 迁移、无 token 401（由单元测试覆盖） |
| E2 | `01-setup-and-chat` | UI | boss 发送 → 消息数 2 + 出现「收到:」 | 未显式断言 SSE 事件类型/seq/投递 mode（单元覆盖） |
| E3 | `04-notice-inbox` | API | decision → `notice_list` 有 `approval.resolved` → `notice_read` 标 delivered → 房间 seq 只 +1 | D6 示例为 `task.assigned`；实现通知类型不同（§2.3-10） |
| E4 | `02-approval` | UI+API | 卡片出现 → 同意 → `decision-card` → todo `refId` 状态 done | 未断言「下回合 leader 收到 decision」/重复 decision 拒绝（单元覆盖） |
| E5 | `03-acceptance` | UI+API | 验收卡 → 通过 → `acceptance-closed` → `requirement_read.status=accepted` | 未断言停 niuma / knowledge 记忆 / todo done（部分单元覆盖，knowledge 写入 `待核对`） |
| E6 | `05-tool-tmp-output` | API+FS | `kb_read` 超限 → `truncated/file/tmpDir/bytes` + 文件真实可读 | D6 举例 `room_read`；策略为通用工具（单元 `TestToolResultOverflowPolicy`） |
| E7 | `06-containers` | API | image building→ready；exec running→succeeded + exitCode 0 + fake 输出 | 仅 fake docker；真实 docker/mount/clone 未覆盖 |
| E8 | `08-autogit` | API+Git | 知识文件 tracked、`hub.db` 未 tracked、`git log` 含 `auto:`、`/autogit/status` 200 | 未断言 logs/workspaces/agents/tmp 全部 ignore、迁移前 checkpoint、每日快照 |
| E9 | `09-restart` | 进程+API | 同数据目录重启健康、`db_schema_version≥2`、agent 数据保留 | 未用旧版本 fixture 测 v1→v2 升级、未断言迁移前 checkpoint commit |
| E10 | `07-meeting` | UI+API | `meeting_request` → 待处理横幅 → 会议房间 → boss 发言 → 结束 → room closed + todo done | agent 侧 `meeting_close` 仅单元覆盖；UI 未断言 SSE 事件 |

### 3.5 环境变量速查

| 变量 | 用途 | 出现位置 |
|---|---|---|
| `AG_E2E_FAKE_RUNTIME=1` | `/meta` 暴露 fake runtime，走完整消息/卡片链路 | E2E setup/restart、guide §6 |
| `AG_FAKE_DOCKER=1` | 假 docker runner | E2E setup/restart、guide §7 |
| `E2E_HUB_PORT` / `E2E_WEB_URL` / `E2E_HUB_BIN` | E2E hub 端口 / Web URL / 二进制路径 | `test/e2e/playwright.config.ts`、`global-setup.mjs` |
| `AG_HUB_ORIGIN` | Vite dev proxy 目标 | `vite.config.ts`、playwright `webServer.env` |
| `AG_RUN_DSH_INTEGRATION=1` / `AG_RUN_REAL_DRIVER_INTEGRATION=1` | 真机集成测试开关（默认 skip） | `internal/runtime/*_integration_test.go` |

## 4. 测试缺口（核实后清单）

1. **E2E 未跑内嵌 SPA**：`webServer` 是 Vite dev（`playwright.config.ts:webServer`），D6 §5.2 要求「真实 web 构建产物」；内嵌 `embed` 仅由 `internal/hub/static_test.go` 覆盖。建议补 `pnpm preview` 或直接由 hub 单二进制提供页面。
2. **升级/迁移路径未测**：E9 是同版本重启；`migrations_test.go` 从空库起。v1→v2 旧数据目录升级、迁移前自动 git checkpoint 均无自动化用例（D6 E9 原意）。
3. **前端无自动测试**：D6 §7.7 明确不写单测，PR 只 typecheck+build；SSE 重连/退避/Last-Event-ID 补拉、离线提示、乐观重试仅人工/E2E 正常路径覆盖，断线场景无测试。
4. **安全边界未测**：`internal/hub/server.go:guardLocalHost`（DNS-rebinding Host/Origin 校验）无对应单元测试；token 轮换后旧 token 401 有单测，但「丢失 token 恢复」按产品为不支持（已知限制 #10）。
5. **真实 runtime 矩阵不在自动化内**：4 runtime 真机单回合仅 env-gated 手工；Pi 无凭据 smoke；`-race` 仅手工跑过（stage4 README），无脚本/CI。
6. **契约缺口无测试兜底**：`system.notice` 无生产发布点、D3 中 8 个工具未实现（§2.3-1）——目前没有测试或 CI 规则阻止实现与契约继续分叉。
7. **运维性行为无测试**：tmp/日志清理（7 天/200MB）、git gc/体积保留、SSE ring 超限 resync 信号、MCP 30s 超时/QPS、单实例数据目录锁均未实现（已知限制 #1/#3/#6/#8），因此也无测试。
8. **E2E 只覆盖 fake 环境**：真实 docker 路径、真实 git 缺失降级、真实 runtime 崩溃恢复（单测有 restart/backoff，E2E 无）未覆盖。
9. **PR 门禁不可一键执行**：`make test` 仅 `go test ./...`；gofmt/vet/lint、前端 typecheck/build、`go build`（含 embed）无聚合脚本（§5）。

## 5. CI 现状与缺口

- **现状**：仓库无远端 CI 配置（无 `.github/workflows/`、无 `.gitlab-ci.yml`）；质量证据 = 本地 `make test` 绿 + `test/e2e/.last-run.json` passed + stage4 README 手工记录。
- **与 D6 §5 的差距**：PR 段（gofmt/vet/golangci-lint + `go test ./...` + `pnpm typecheck/build` + `go build`）未自动化；main 段（E1–E10）未自动化；nightly（4 runtime smoke、`-race`、崩溃恢复）按 D6 延后。
- **后果**：文档/契约漂移（§2.3）不会被门禁发现；E2E 回归依赖人工执行；「E2E 绿 = ready to use」缺少可追溯的 CI 记录（仅本地 `.last-run.json`）。

## 6. 建议与风险

**近期（Stage 5 hardening 前）**

1. 文档收敛：优先修 §2.3-1/2/3/5（工具数量、错误码、事件、日志路径），同步 D6 §8 路径与 §5.2 用例措辞；给 guide 三篇补版本头；修 review README 的 `editor.md` 链接；补 `docs/README`/stage4 README 的 review 索引与 ROADMAP 目录块。
2. 测试补齐：E2E 增加「hub 单二进制提供 SPA」路径（或把 `webServer` 改为 preview build）；E9 增加旧 fixture 升级用例；新增 `guardLocalHost` 单测；SSE 断线重连的 E2E/前端手测脚本；把 `AG_RUN_*` 真机开关写进文档。
3. 门禁：新增 `make check`（`gofmt -l` + `go vet` + `go test ./...` + `web: pnpm typecheck && pnpm build`），并让 `make test` 保持纯单元；远端仓库确定后接 D6 PR/main 两段 CI。

**风险**

- 文档漂移集中在「数量型契约」（工具/端点/事件/错误码）与「运维事实」（日志路径）——这类最容易让新人和 E2E 误用，建议每次里程碑收尾跑 §2.4 的检查点。
- fake 环境通过 ≠ 真机通过：4 runtime 差异、docker、docker 缺失降级仍是手工门槛；Pi 未验收。
- 无 CI 时「E2E 绿」是本地证据，跨机器/跨环境不可复现（E2E 依赖本机 chromium 与构建产物）。

---

核对文件（本次实际读取）：`README.md`、`ROADMAP.md`、`Makefile`、`docs/README.md`、`docs/guide/{boss-usage,operator,troubleshooting}.md`、`docs/stage1/README.md`、`docs/stage2/decisions/README.md`、`docs/stage3/{README.md,plan.md,D3,D4,D6}`、`docs/stage4/{README.md,M0-engineering-foundation.md,review/README.md}`、`cmd/agent-groups/main.go`、`internal/hub/{server.go,server_test.go,static_test.go}`、`internal/app/{app.go,admin.go,tools.go,tools_test.go,admin_test.go,testenv_test.go}`、`internal/domain/shared/{types.go,errors.go}`、`internal/domain/{delivery,rooms,whiteboard}/*_test.go`、`internal/infra/{sqlite/*,autogit/*}`、`internal/platform/{config,events,token}/*`、`internal/runtime/{manager.go,detect.go,manager_test.go,driver_integration_test.go,dsh_integration_test.go}`、`internal/runtime/adapters/**`、`web/package.json`、`web/src/api/client.ts`、`test/e2e/{playwright.config.ts,global-setup.mjs,global-teardown.mjs,helpers.mjs,tests/*.spec.mjs}`、`test/e2e/test-results/.last-run.json`。
