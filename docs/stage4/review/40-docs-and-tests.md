# 40 文档与测试

- 对应提交：`1ffed9a`（Stage 4 整改后，2026-12-10 工作区）
- 范围：docs 文档体系与维护规则、文档 ↔ 代码一致性检查点、测试体系（单元 / 迁移 / E2E E1–E10 + T1–T4 + S1 + T6 + T7）、测试缺口、CI 现状与建议
- 方法：只读核对 `docs/` 全树、`README.md`、`ROADMAP.md`、`Makefile`、`cmd/`、`internal/**/*_test.go`、`plugins/dsh/test/`、`web/package.json`、`test/e2e/**`、`test/e2e/test-results/.last-run.json`；引用遵循本目录约定（代码 `文件:函数`，文档用路径，不写行号）；不确定处标 `待核对`

## 0. 摘要（当前事实）

- **文档**：`docs/stage4/review/` 24 篇均已对齐 `1ffed9a`；D2/D3/D4/D5 已追加 **As-built 增补**（实现与设计差异以增补为准）；`docs/stage4/remediation/`（audit ×3、gap-register、obs-shape、real-smoke）是整改证据层；`docs/guide/` 内容已更新到 team/workspace/config/obs，但仍缺版本头。
- **单元测试**：37 个 Go `*_test.go`（2 个纯 helper）＋ 1 个 DSH 插件 JS 协议测试；**165 个 Go 测试函数 + 1 个 TestMain**；新增 team/workspace/hardening/obs/maintenance/B7 单测；真机集成测试默认 skip。
- **E2E**：18 个 spec 文件 / **20 个用例** = E1–E10 + T1（内嵌 SPA）+ T2（团队 API）+ T2-UI（团队 UI）+ T3（v1→v4 迁移）+ T4-OBS（trace/turn/metrics）+ T4-ADMIN（需求 admin/配置回滚/FTS）+ S1（Skills API + UI）+ T6（agent slug/name）+ T7（boss 手动建项目）；E1 走 6 步 setup（介绍 → leader → project）；`test/e2e/test-results/.last-run.json` = passed。
- **门禁**：本地 `make check`（gofmt/vet + `go test ./...` + 前端 typecheck）与 `make e2e`（build + Playwright）；**无远端 CI runner**；`-race` 未进门禁（仅 README 手工记录）。

## 1. 文档体系

| 文档类 | 位置 | 读者 | 权威性 | 维护规则 |
|---|---|---|---|---|
| 入口/阶段 | `README.md`、`ROADMAP.md` | 首次接触者/协作方 | 命令/依赖/阶段状态 | 交付变化同步；`README.md` 命令与已知限制当前滞后（见 §2.3） |
| 使用与运维 | `docs/guide/{boss-usage,operator,troubleshooting}.md` | boss / operator / 排障者 | 使用与运维事实 | 行为变化同步；已更新 team/workspace/obs，但仍无版本/日期/提交头 |
| 产品定义 | `docs/stage1/` | 产品/设计 | 冻结的产品行为权威 | 只读；交互变更走新决策 |
| 架构决策 | `docs/stage2/decisions/`（10 ADR）＋ `spikes/`（摘要）、`spike/`（证据） | 全员 | ADR 权威；修订用 amendment | 不重开；`spike/` 与 `spikes/` 双目录命名易混 |
| 工程设计 | `docs/stage3/D1–D7` | 实现者/reviewer | 设计权威；**D2/D3/D4/D5 文末 As-built 增补为实现事实** | 追加不重写；D6 尚无 as-built（见 §2.3） |
| 交付/整改 | `docs/stage4/README.md`、`M0-*.md`、`remediation/` | 交付评审/lead | 交付状态、已知限制、整改证据 | `README.md` 需随整改收尾更新（lead 负责）；M0 记录是历史快照 |
| 代码 review | `docs/stage4/review/`（本项目） | boss / reviewer | 当前实现 + 设计偏差 + 测试覆盖 | 每篇标 `对应提交`；引用不写行号；不确定标 `待核对` |

## 2. 文档 ↔ 代码一致性检查点

### 2.1 事实来源对照

| 事实 | 文档来源 | 代码/实现来源 | 核对方式 |
|---|---|---|---|
| 构建/测试/门禁 | `README.md`「常用命令」、`Makefile`、D6 §5 | `Makefile`：build/web/test/fmt-check/lint/web-check/check/e2e | 目标定义与 README 命令比对 |
| 工具面 | D3 §2.1 + §11 As-built | `internal/app/*.go:registerTool`（生产 61 个） | 名称集合；`test_sleep` 仅 `hardening_test.go` 注册/注销，剔除后 61 |
| Boss HTTP API | D3 §3 + §11.3 | `internal/hub/server.go:Handler`（35 条 `mux.Handle`） | 路由集合与 as-built 增补比对 |
| SSE | D3 §3.3 + §11.4 | `internal/app/*.go:publish`（7 类业务事件）+ `internal/hub/sse.go` 合成 `system.notice` resync | 事件名集合与前端 `stores/events.ts` |
| DB/迁移 | D4 + §6/§7 As-built | `internal/infra/sqlite/{schema_v1..v4.sql,db.go:migrations,skills.go}`（29 表含 FTS；v1–v4）、`migrations_test.go` | `LatestVersion`、表数、迁移测试、E2E T3 |
| 运行时/观测 | D2 §11、D5 §12 As-built | `internal/runtime/**`、`internal/platform/obs/{setup,logfile,tracer}.go`、`internal/app/{maintenance,turns}.go` | 文件路径/字段/保留策略 |
| workspace | D4 §6、D2 §11 | `internal/infra/workspace`、`internal/app/workspace.go`、`agent_view.go:buildAgentSpec` | worktree 布局、projection 字段 |
| 已知限制 | `docs/stage4/README.md` §已知限制、`README.md` | 逐条 grep：lock/cleanup/gc/FTS/MCP hardening/OTel/logs | 见 §2.3 滞后项 |

### 2.2 已验证一致（抽查）

- **工具面 61**：实际注册 62 个名字中含测试专用 `test_sleep`（`hardening_test.go` 内注册并 defer 删除），生产面 = 61，与 D3 §11.7 一致；
- **logs.hub 已落地**：`internal/platform/obs/setup.go:Setup` 用 `io.MultiWriter` 同时写 rotating `<data>/logs/hub.log` 与 stderr（D5 §12.2、guide §10 一致）；旧 review 稿「/meta 只声明路径、无写入者」判断已过时；
- **SSE resync**：`internal/hub/sse.go` 在 Last-Event-ID 过旧时发合成 `system.notice{reason:"resync"}`（无 id），D3 §11.4 已回写；前端 `stores/events.ts` 据此 REST 补拉；
- **DB 现状**：迁移 v1→v2→v3→v4（v3 为 project repo binding，v4 为 skills 仓库），29 张表（28 普通 + kb_fts）；`migrations_test.go` 覆盖 latest/FTS/幂等/split/seed；E2E T3 用 v1 fixture 升到 v4；
- **review 目录**：24 篇 header 均为 `1ffed9a`（含 README；`flows/38` 为 2026-12-11 补写，header 仍标代码基线 `1ffed9a`）；本目录相对链接解析 **0 broken**；`docs/README.md` 已收录 `stage4/review/`；
- **门禁可执行**：`make check` = `fmt-check + go vet + go test ./... + web pnpm typecheck`；`make e2e` = `build`（web + go 单二进制）+ `E2E_HUB_PORT=45990 npx playwright test`；E2E 最近一次 `.last-run.json = passed`（0 failed）；
- **真实能力**：B7 `real-smoke.md` 记录 Claude/Codex 真机回合 PASS、真实 docker 镜像构建与 mount/clone PASS；DSH 因缺 provider 凭据 fail-fast（`RUNTIME_CONFIG_REQUIRED`）、Pi 无 CLI/凭据（外部阻塞）。

### 2.3 已发现漂移（截至 `1ffed9a`）

| # | 严重度 | 文档说法 | 当前事实 | 建议/owner |
|---|---|---|---|---|
| 1 | 高 | `docs/stage4/README.md`：质量门槛仅 E1–E10；review 对应提交 `beedc49`；§已知限制 1/2/3/5/6/8/11 仍写「未实现」 | E2E 已 20 用例（含 T1–T4 + S1/Skills v2 + T6/agent naming）；review 已 `1ffed9a` + Skills v2 as-built；锁/清理/git gc+FTS 增量/MCP 超时+QPS/SSE resync/OTel+turn+metrics+hub.log 均已实现（D2/D4/D5 as-built、B4/B5） | lead 收尾重写 stage4 README/index；已知限制只保留仍成立项（token CLI、Pi/DSH 凭据、真实 docker 全链路等） |
| 2 | 中 | D6 §5.2 只列 E1–E10 | 实际门禁 20 用例，追加 T1–T4 + S1 + T6 + T7（内嵌 SPA、团队、迁移、obs、admin、skills、agent naming、manual project） | 给 D6 追加 As-built 章节（或独立 test-plan as-built），记录 T 系列与本地 `make check/e2e` |
| 3 | 中 | D6 §5.1 PR 门禁：gofmt/vet/lint + unit + 前端 typecheck+build + go build | `make check` 仅 gofmt/vet/unit/前端 typecheck（无前端 build、无 go build）；`make build` 在 `make e2e` 前置；无远端 runner | 若要完全对齐 §5.1，把 `web-check` 改为 `typecheck+build` 并加 `go build`；远端仓库确定后接 CI |
| 4 | 中 | D6 §8：错误码单一来源 `internal/platform/errcode`；前端 union CI 比对 | 实际 `internal/domain/shared/errors.go`；前端 `web/src/api/client.ts:ApiErrorCode` 手写，无 CI 比对 | 改 D6 路径；CI 接入后加 codegen/比对（或删除该承诺） |
| 5 | 中 | `README.md`「常用命令」/「已知限制」 | 未列 `make check`/`make e2e`；已知限制中锁/清理/gc 已实现；「E2E E1–E10」应为 20 用例 | lead 重写 README 入口时一并修 |
| 6 | 低 | `ROADMAP.md` 末尾「目录」块 | 缺 stage4、docs/guide、cmd/internal/web/test 等当前目录 | 收尾时同步 |
| 7 | 低 | `docs/guide/` 三篇无版本/日期/对应提交头 | 内容已更新（team/workspace/obs/配置），仅缺头 | 统一补头，便于漂移定位 |
| 8 | 低 | D6 §5.2 E3 举例 `task.assigned` 通知 | 实现产生 `approval.resolved`/`acceptance.resolved`；notice 通道与 seq 断言已覆盖 | 更新 D6 示例或补 task 通知类型（不阻塞） |
| 9 | 低 | `docs/stage3/D2–D5` 设计正文与实现差异 | 已各有 As-built 增补（D2 §11、D3 §11、D4 §6/§7、D5 §12），正文保持设计原意 | 阅读顺序：正文=设计，增补=实现；D6 待补同等 as-built |
| 10 | 低 | `docs/stage4/M0-*.md` 写 `user_version=1`、`hub/adapter/version` 子命令 | 现状 schema v3、仅 hub/version（v0.3 删 adapter） | 已标明 M0 快照即可，勿当现状读 |
| 11 | 低 | `docs/stage2/spike/` 与 `docs/stage2/spikes/` 并存 | 前者 s1/s2 证据、后者摘要文档 | 文档维护时说明两者的关系 |

`待核对`：DSH/Pi 真机矩阵结论依赖外部凭据/安装（`real-smoke.md` 已记录阻塞）；`-race` 仅 stage4 README 手工记录「绿」，无本 commit 可复现记录；D5 metrics/trace 字段与 obs-shape 的逐字段一致性由 review/12 覆盖，本稿不重复。

### 2.4 如何发现文档漂移（可复用）

1. 契约数量：`grep 'registerTool' internal/app/*.go`（剔除测试专用 `test_sleep`）、`grep 'mux.Handle' internal/hub/server.go`、`publish(...)` 事件名、`internal/domain/shared/errors.go` 常量，分别对 D3 正文 + §11 as-built；
2. 实现差异：优先读 D2/D3/D4/D5 文末 As-built；review 目录每篇「设计 vs 实现偏差」应与之交叉；
3. DB/迁移：`internal/infra/sqlite/db.go:migrations` 与 `schema_v*.sql` 对照 D4 + §6/§7；
4. 门禁与证据：`Makefile`、`test/e2e/test-results/.last-run.json`、`docs/stage4/remediation/real-smoke.md`；
5. 索引/链接：Markdown 相对链接存在性（本次 review 目录 0 broken）、`docs/README.md`/stage4 README 索引完整；
6. 收尾纪律：每篇 review 标 `对应提交`；设计与实现偏差只登记在 as-built/review，不悄悄回改已确认设计。

## 3. 测试体系

### 3.1 单元测试分布（37 个 Go test 文件 / 165 测试 + 1 TestMain）

| 包 | 文件（测试数） | 覆盖行为（含整改新增） |
|---|---|---|
| `internal/app` | admin(4)、b7_smoke(2)、delivery(3)、hardening(2)、maintenance(2)、obs_records(2)、remediation(4)、team(10)、tools(21)、workspace(2) | 卡/投递/闸门、验收编排、work/知识/白板/容器/团队/会议、tool 超时/QPS、delivery 持久化/重试、清理、obs turn 记录、workspace、config 审计/回滚、需求 cancel/reopen、B7 docker 诊断 |
| `internal/domain` | delivery(3)、rooms(4)、whiteboard(4) | 投递信封、卡片校验/decision、白板解析/引用/序列化 |
| `internal/hub` | hardening(4)、server(14)、static(4)、team(4) | 鉴权/健康/agents/rooms/SSE/MCP/M4 API、SPA 嵌入、锁/限流/超时、团队投影 |
| `internal/infra` | autogit(4)、sqlite migrations(5)、workspace(1) | 自动 git/checkpoint/防抖、迁移 v1→v4/FTS/幂等/seed、worktree 生命周期 |
| `internal/platform` | config(4)、events(3)、lock(1)、obs(3)、obs tracer(1)、token(2) | 配置、事件 ring/回放、flock、JSONL log/trace、metrics、token 哈希 |
| `internal/runtime` | adapters(1)、claude(5)、codex(4)、pi(4)、driver 集成(2)、DSH 集成(1)、manager(19, 含 TestMain)、obs(8)、remediation(9) | fake/DSH/driver 生命周期、resume/退避、panic/hang、会话/投递队列、trace 传播、MCP 硬化、真机 env-gated |

- **测试环境 helper**：`internal/app/testenv_test.go`、`internal/hub/testenv_test.go`（0 test）。
- **条件跳过**：git 缺失（autogit/workspace）、node 缺失（DSH 跨语言协议）、真实 CLI 缺失；**env-gated 真机**：`AG_RUN_REAL_DRIVER_INTEGRATION=1`（Claude/Codex 单回合）、`AG_RUN_DSH_INTEGRATION=1`（DSH Host/插件/MCP discovery）。
- **插件**：`plugins/dsh` 有 Node 协议测试 `npm test` → `node --test test/protocol.test.mjs`（fake-host/fake-hub）；不进入 `make check`。

### 3.2 迁移与集成边界

- 迁移：3 个 append-only 版本（v1 init schema / v2 containers docker id / v3 project repo binding），`migrations_test.go` 从空库验证 latest、FTS5 MATCH、重复 Open 幂等、splitStatements；**旧版本升级路径由 E2E T3 覆盖**（v1 fixture → v3 + 数据可读）；
- 真机集成测试默认 skip（不调模型），单测用 fake runtime 进程/fake docker runner 保持 hermetic；
- **真实能力验证**：B7 `docs/stage4/remediation/real-smoke.md`（手工记录，2026-12-10）：Claude/Codex 真机回合 PASS，docker image build + mount/clone PASS；DSH `RUNTIME_CONFIG_REQUIRED`（缺 provider 凭据）、Pi 无 CLI/凭据 = 外部阻塞。

### 3.3 E2E 结构与断言覆盖（18 spec / 20 用例）

`test/e2e/` 由 `global-setup.mjs` 启动真实 hub 单二进制（临时数据目录、`AG_E2E_FAKE_RUNTIME=1 AG_FAKE_DOCKER=1`），Playwright `webServer` 启动 Vite dev（5273）并代理到 `E2E_HUB_PORT`（默认 45990）；`workers: 1` 顺序执行（文件名 01→17）。S1 覆盖 skills 仓库 API/UI、leader/niuma 选择独立、热更与删除跳过；T6 覆盖 slug id / 展示名生成与改名；E1 覆盖 01–04 介绍 → 05 创建 leader → 06 创建首项目。

| 文件 | 用例 | 路径 | 核心断言 |
|---|---|---|---|
| 01-setup-and-chat | **E1** | UI+API | setup→leader 页；`config.toml`/`hub.db` 存在；匿名 `/meta` 401；带 token `/meta` 200 且 schema≥2 |
| 01-setup-and-chat | **E2** | UI+API | boss 发送→2 条消息+「收到:」；API 消息 seq 单调、含 leader 消息 |
| 02-approval | **E4** | UI+API | 审批卡→同意→`decision-card`；todo done；重复 decision（400/409）；decision 消息落库、交付后 leader 自动回复 |
| 03-acceptance | **E5** | UI+API | 验收卡→通过→`acceptance-closed`；requirement accepted+closedAt；房间 closed；todo done；验收记忆文件存在 |
| 04-notice-inbox | **E3** | API | decision→notice `approval.resolved`；`notice_read` 标 delivered；notice 不占 room seq |
| 05-tool-tmp-output | **E6** | API+FS | 超大 kb_read → `truncated/path/bytes`；tmp 文件真实可读 |
| 06-containers | **E7** | API | fake docker：image building→ready；exec running→succeeded + exitCode 0 |
| 07-meeting | **E10** | UI+API | `meeting_request`→待处理横幅→会议页→boss 消息→关闭；room closed + todo done |
| 08-autogit | **E8** | API+Git | 知识文件 tracked、DB 未 tracked、`git log` 含 `auto:`、`/autogit/status` 200 |
| 09-restart | **E9** | 进程+API | 同数据目录重启健康、schema≥2、agent 数据保留（旧 09-restart 即 E9） |
| 10-embedded-spa | **T1** | HTTP+UI | hub 单二进制直接服务内嵌 SPA：index/assets/深路由 fallback、API 404 JSON、浏览器深链刷新可用 |
| 11-migration-upgrade | **T3** | 进程+API+FS | v1 fixture（user_version=1）→ 启动迁移到 v3；旧 project 可读；`user_version` 与 `/meta` 一致 |
| 12-team | **T2** | MCP+API | `worker_spawn/list`；`room_enter`+团队房双向投递；boss 看不到 work 房（rooms 过滤 + 403）；验收 approved→niuma stopped + requirement accepted |
| 13-team-ui | **T2-UI** | UI+API | leader-config→团队：创建 niuma→行可见；stop/start 状态；保存 prompt→API `effectiveConfig.prompt` 反射；团队房不可见 |
| 14-obs | **T4-OBS** | 进程+FS | 真实回合产生 turn start/end（不含正文）、`obs/traces.jsonl` 含 http.request/delivery.flush/agent.turn/tool.call、`obs/metrics.jsonl` 含 agents/deliveryQueueDepth/sseConnections |
| 15-admin-requirements | **T4-ADMIN** | UI+API+MCP | N14 cancel/reopen UI（远端状态一致）；N16 config audits+rollback（prompt-v1 回滚生效）；X7 kb_write 即时可搜/kb_delete 移除 |

- 运行：`make e2e`（先 build，再 `cd test/e2e && E2E_HUB_PORT=45990 npx playwright test`）；可选 `E2E_WEB_URL`/`E2E_HUB_BIN`/`E2E_MIGRATE_PORT`；最近 `.last-run.json = passed`。
- 说明：主 UI 用例跑 Vite dev，**内嵌 SPA 由 T1 直接打 hub 单二进制**覆盖（补上原「真实构建产物」缺口）；T3 自行 spawn 独立 hub（独立端口/数据目录），E9（09-restart）会重启主 hub 并改写 `.tmp/hub.json`，其后 spec 复用同一数据目录与 token。

### 3.4 D6 断言对齐状态

- E1/E2/E5 已补 D6 表格中的 config/DB/401/meta、seq/消息、房间/todo/knowledge 断言；E4 补重复裁决 + decision 落库/交付后新回合；E9 保持同数据目录重启，旧 fixture 升级由 T3 补；E10 补关闭 + todo；
- T1–T4 对应 D6/整改新增门禁（内嵌 SPA、团队、迁移、obs、admin/FTS），D6 正文尚未记录（§2.3-2）；
- 仍存小差异：E3 通知类型示例（`task.assigned` vs `approval.resolved`）；E6 设计示例为 `room_read`、实际用 `kb_read`（策略通用，单元 `TestToolResultOverflowPolicy` 覆盖）。

## 4. 测试缺口（截至 `1ffed9a`）

1. **无远端 CI**：只有本地 `make check`/`make e2e`；E2E/门禁结果不可跨机器追溯（当前证据 = `.last-run.json` + review/README）。
2. **`-race` 未进门禁**：stage4 README 记录手工 `go test -race ./internal/runtime/...` 绿，本 commit 无自动化记录；nightly/崩溃恢复按 D6 延后。
3. **真机矩阵仍部分外部阻塞**：Claude/Codex/docker 已 PASS（B7）；DSH 缺 provider 凭据、Pi 无 CLI/凭据；4 runtime 自动 smoke 未纳入 E2E（D6 明确真机差异靠里程碑手工）。
4. **E2E 仅 fake 环境**：fake runtime/fake docker；真实 docker 语义（mount/clone）只在 B7 手工验证；无真实 runtime 回合的 E2E。
5. **前端无单测（D6 约定）**：交互正确性依赖 E2E + 人工走查；SSE 断线/退避/补拉仅正常路径 E2E，无故障注入用例。
6. **`make check` 覆盖缺口**：无前端 build（仅 typecheck）、无 `go build`/`-race`、无插件 JS 测试（`plugins/dsh npm test`）——与 D6 §5.1 PR 门禁不完全对齐。
7. **历史残留（不阻塞）**：M0 记录为快照；`stage2/spike` 双目录；`docs/stage4/README.md` 已知限制列表滞后（§2.3-1）。

## 5. CI 现状与缺口

- **本地 PR 门禁（`make check`）**：`gofmt -l` 检查（`fmt-check`）+ `go vet`（`lint`）+ `go test ./...`（`test`）+ 前端 `pnpm typecheck`（`web-check`）；
- **本地 main 门禁（`make e2e`）**：`make build`（`pnpm install --frozen-lockfile && pnpm build` → 复制 `web/dist` 进 `internal/hub/webdist/files` → `go build bin/agent-groups`）+ Playwright 20 用例；
- **远端 CI**：无 `.github/workflows`、无 `.gitlab-ci.yml` —— D6 §5 的 PR/main 两段尚未接到远端 runner；nightly（4 runtime smoke、`-race`、崩溃恢复）按 D6 延后；
- **缺口**：门禁结果只存在本地（`.last-run.json`、review/README 手工记录）；无 `-race`/前端 build/插件测试入口；E2E flaky 需固定数据与等待条件（D6 §10 风险）。

## 6. 建议与风险

1. **文档收敛（优先）**：lead 重写 stage4 README/index 时更新 review 提交、质量门槛（20 用例）与已知限制（只留仍成立项）；给 D6 追加 As-built（T1–T4 + S1 + `make check/e2e`），修正 §5.1/§8（errcode 路径、前端 build）；同步 README 常用命令、ROADMAP 目录块、guide 版本头；D3/D4/D5 正文保持设计、差异只在 as-built。
2. **门禁**：把 `web-check` 改为 `typecheck+build` 并加 `go build`/`plugins/dsh npm test`；远端仓库确定后接 D6 §5.1/§5.2 CI；`-race` 进 nightly。
3. **测试**：真机矩阵用 B7 脚本固化（DSH/Pi 需 boss 提供凭据/环境后补）；E2E 增加 SSE 断线/重连补拉与真实 docker 的可选项目；保持 `make e2e` 顺序与临时数据目录隔离。
4. **风险**：文档漂移集中在「数量型契约」（工具/端点/事件）与「交付状态」（stage4 README/README 滞后）——每次里程碑/整改收尾跑 §2.4 检查点；无远端 CI 时 E2E 证据依赖本地，跨环境不可复现。

---

核对文件（本次实际读取）：`README.md`、`ROADMAP.md`、`Makefile`、`docs/README.md`、`docs/guide/{boss-usage,operator,troubleshooting}.md`、`docs/stage3/{D2,D3,D4,D5,D6}`、`docs/stage4/{README.md,M0-engineering-foundation.md,review/**,remediation/**}`、`cmd/agent-groups/main.go`、`internal/{app,domain,hub,infra,platform,runtime}/**/*_test.go`、`internal/{hub/server.go,infra/sqlite/db.go,infra/sqlite/migrations_test.go,platform/obs/{setup,logfile,tracer}.go,app/{workspace,maintenance,turns}.go}`、`plugins/dsh/{package.json,test/*}`、`web/src/api/client.ts`、`test/e2e/{playwright.config.ts,global-setup.mjs,helpers.mjs,tests/*.spec.mjs,test-results/.last-run.json}`。
