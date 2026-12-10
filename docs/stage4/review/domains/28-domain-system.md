# 28 · system 领域（设置 / token / runtime 检测 / 版本 / 自动 git 状态）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：设置 `internal/app/admin.go:Settings/UpdateSettings` + `internal/platform/config`（config.toml 加载/校验/原子保存/默认值）；token `internal/platform/token`、`internal/app/admin.go:RotateBossToken`、`cmd/agent-groups/main.go:ensureBossToken`、`internal/infra/sqlite/agents_rooms.go:LookupToken/RevokeBossTokens/InsertToken`、`internal/hub/server.go:requireKind`；runtime 检测 `internal/domain/ports/ports.go:RuntimeDetector` + `internal/infra/detect/detect.go` + `internal/app/app.go:Meta`；版本/升级 `cmd/agent-groups/main.go`（version/`version` 子命令）+ `internal/infra/sqlite/db.go:Migrate` + 自动 git 预 checkpoint；自动 git 状态 `internal/infra/autogit/autogit.go` + `internal/app/app.go:gitTrigger/GitStatus` + `internal/hub/handlers.go:handleGitStatus`；HTTP `internal/hub/server.go:Handler`（settings/token/autogit/meta 路由）。
- 相关表：`access_tokens`、`meta`；相关文件：`<data>/config.toml`（0600，自动 git 版本化）、`<data>/.git/`、`<data>/hub.db`（`PRAGMA user_version`）。

## 1. 职责与边界

做什么：
- **设置**：`config.toml` 是唯一真源（server/obs/mcp/autogit 四组）；`GET/PATCH /api/v1/settings`（JSON merge-patch → 校验 → 原子写 → 重载），返回 `restartRequired`（仅 server.host/port 变化时为 true）；设置变更写审计并触发自动 git。
- **token**：boss token 首次启动生成并只打印一次；每请求按 SHA-256 哈希查 `access_tokens` 做鉴权（boss/agent 两类，agent token 绑定 agentId）；`POST /api/v1/token/rotate` 撤销所有 boss token 并签发新 token（只返回一次）；agent token 由 agents 域生成/绑定（见 24）。
- **runtime 检测**：`GET /api/v1/meta` 返回 4 个 runtime 的可用性/版本；实现按 PATH `exec.LookPath` + `${runtime} --version`（每 CLI 2s 超时、整体 30s TTL 缓存）；E2E 模式可注入 `fake`。
- **自动 git 状态**：数据目录本地 git 仓库（无 remote）的 debounce 自动提交；`GET /api/v1/autogit/status` 返回 enabled/initialized/debounce/lastCommit/lastError；设置页展示。
- **版本/升级相关**：二进制 version（`-ldflags -X main.version`）→ `version` 子命令、`/health`、`/meta`；DB append-only 迁移 + `user_version`（当前 v2）；升级路径只依赖“替换二进制 + 启动迁移”，迁移前由自动 git checkpoint 文件型数据。

不做什么：
- 不做自动更新/下载/升级检查（D5 §9“不自动更新”）；无“最新版本查询”“升级前版本兼容矩阵”实现。
- 不实现数据目录单实例锁（D1 §5.2 要求；README 已列为已知限制）。
- 不实现 OTel trace/指标（D5；只有 slog + DB）。
- 不做 token 找回/CLI 重置（DB 只存哈希；README 已知限制）；不实现 agent token 独立轮换 API（见 24）。
- 不实现 runtime 版本 pin/范围校验（D2 §7 的 `RUNTIME_VERSION_UNSUPPORTED` 只有错误码，无检测逻辑）。
- 不实现日志/记录清理任务（`obs.retentionDays/maxTotalMB` 已配置但无消费者，见 §9）。

与其他 domain 的交互：
- agents：token 鉴权把 `agentId` 注入 context（`/mcp` 用 agent token）；runtime 检测供创建页选择；agent 创建/配置/验收等触发自动 git。
- rooms/whiteboard/knowledge/work：写文件/业务动作调 `app.gitTrigger`（触发清单见 §2）。
- 启动链：`cmd/agent-groups/main.go:runHub`（config → autogit checkpoint → DB 迁移 → token → runtime manager → app → hub）；细节见 30。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据/文件 | 对外接口 |
|---|---|---|---|
| 读取设置 | `internal/app/admin.go:Settings` → `config.Load` | config.toml | `GET /api/v1/settings`（boss） |
| 修改设置 | `internal/app/admin.go:UpdateSettings`（merge → `config.Validate` → `config.Save` 原子 tmp+rename → reload；audit `settings.update`；`gitTrigger("config")`） | config.toml（0600）、audit_log | `PATCH /api/v1/settings` → `{settings,restartRequired}` |
| 配置默认值/模板/校验 | `internal/platform/config/config.go:Default/DefaultTOML/WriteDefault/Load/Save/Validate` | config.toml | 启动/设置 |
| boss token 首次签发 | `cmd/agent-groups/main.go:ensureBossToken`（无 boss token 时 `token.Generate(KindBoss)` + `InsertToken`，明文交 main 打印一次） | access_tokens | 启动打印 URL |
| token 生成/哈希 | `internal/platform/token/token.go:Generate/Hash`（前缀 `agb_`/`aga_` + 32B 随机 URL-safe；SHA-256 hex） | — | 内部 |
| 请求鉴权 | `internal/hub/server.go:requireKind`（读 Bearer → `token.Hash` → `LookupToken` → kind 校验 + agentId 注入）；`guardLocalHost`（Host 校验） | access_tokens | 所有 boss/agent 路由；`/mcp` |
| boss token 轮换 | `internal/app/admin.go:RotateBossToken`（tx：`RevokeBossTokens` + `InsertToken` + audit） | access_tokens、audit_log | `POST /api/v1/token/rotate` → `{token,createdAt}` |
| token 查询/撤销 SQL | `internal/infra/sqlite/agents_rooms.go:LookupToken/RevokeBossTokens/InsertToken/ReplaceAgentToken` | access_tokens | 内部 |
| runtime 检测 | `internal/infra/detect/detect.go:New/Detect/Invalidate/detectOne`（2s/CLI、30s TTL）；`internal/app/app.go:Meta`（缺省补 unavailable；`AG_E2E_FAKE_RUNTIME=1` 注入 fake） | — | `GET /api/v1/meta`（boss） |
| runtime 检测端口 | `internal/domain/ports/ports.go:RuntimeDetector`；DTO `shared.RuntimeInfo/RuntimeDetection` | — | 内部 |
| 自动 git 提交器 | `internal/infra/autogit/autogit.go:New/Trigger/Checkpoint/Close/Status/commit` | `<data>/.git/`、`.gitignore` | 内部（`app.gitTrigger`） |
| 自动 git 触发点 | `internal/app/app.go:gitTrigger`（调用方：`agents.CreateLeader` onboarding、`rooms.decide` acceptance、`tools_work` requirement-create/update、`knowledge_tools` kb-write/kb-delete/memory-capture、`whiteboard_tools` board-write、`admin.UpdateSettings` config） | — | 业务副作用 |
| 自动 git 状态 | `internal/app/app.go:GitStatus` → `Committer.Status`；`internal/hub/handlers.go:handleGitStatus` | — | `GET /api/v1/autogit/status`（boss） |
| 迁移前 checkpoint | `cmd/agent-groups/main.go:runHub`（`autogit.New` 后、`sqlite.Open` 前 `Checkpoint("pre-migration")`） | `<data>/.git/` | 启动 |
| DB 迁移/版本 | `internal/infra/sqlite/db.go:Migrate/apply/SchemaVersion`（append-only v1/v2；`user_version > LatestVersion` 报“upgrade the binary”） | hub.db | 启动、`/meta.db_schema_version` |
| 二进制版本 | `cmd/agent-groups/main.go:version`（`-X main.version`）、`run` 的 `version` 子命令 | — | `agent-groups version`、`/health`、`/meta.version` |

## 3. 代码结构

- `internal/platform/config/config.go`：Config（Server/Obs/MCP/Autogit）+ Default/DefaultTOML/WriteDefault/Load/Validate/Save；Load 返回未知键（调用方 warn）；Save 重写整文件（注释头 + TOML）并原子替换。
- `internal/app/admin.go`：`settingsMu` 串行化读改写；`Settings`/`UpdateSettings`（JSON merge-patch 支持嵌套对象、null 删除）；`RotateBossToken`（tx）；KnowledgeTree/KnowledgeFile 与 work 只读 API 也在此文件（system 域与 boss 只读 API 混放，review 注意）。
- `internal/platform/token/token.go`：`Generate`/`Hash`；不含存储。
- `internal/hub/server.go`：路由 + `requireKind` 鉴权（每请求一次 DB 查）+ `guardLocalHost`；`handlers.go`：settings/token/autogit handler。
- `internal/infra/detect/detect.go`：Detector（互斥锁 + cron 式过期缓存；串行探测 4 个 CLI）、`Invalidate`（当前无调用者）。
- `internal/infra/autogit/autogit.go`：Committer（debounce timer + `commitMu` 串行化实际 git 操作；ignore 模板；失败写 status.LastError 不返回业务错误）；`Close` 在 hub 退出时 flush（`cmd` defer）。
- `internal/infra/sqlite/db.go`：迁移执行（每迁移一个事务，成功后 `PRAGMA user_version`）；`LatestVersion` 校验。
- `cmd/agent-groups/main.go`：启动顺序 + `ensureBossToken` + version 注入 + `setupLogging`。

## 4. 数据模型

- `access_tokens`：id、token_hash(UNIQUE)、kind(boss|agent)、agent_id、created_at、revoked_at、rotated_from；只存哈希；boss token 可多行（rotate 后旧行 revoke、新行有效；`ensureBossToken` 只看是否存在未撤销 boss token）。
- `meta` 表：schema 元信息（`schema_v1.sql` 首表）；DB 版本真实来源是 `PRAGMA user_version`（当前 2）。
- `config.Config`：`server{host,port}`、`obs{enabled,log_level,retention_days,max_total_mb}`、`mcp{tool_timeout_ms}`、`autogit{enabled,debounce_ms}`；默认 host=127.0.0.1、port=4517、obs enabled/info/7/500、mcp 30000、autogit enabled/5000。
- `shared.GitStatus`：enabled、initialized、debounceMs、lastCommitAt、lastCommitMessage、lastError。
- `shared.RuntimeInfo`：bin、available、version、state、error；`RuntimeDetection` 为 map。
- 文件：config.toml（0600、整文件重写、自动 git）；`<data>/.git`（无 remote；作者固定 `Agent Groups <local>`；message `auto: <trigger> [summary]`）；`.gitignore` 忽略 `*.db*`、`logs/`、`workspaces/`、`agents/`、`tmp/`、`cache/` 等。

## 5. 对外接口

- Boss HTTP（boss token；均 `guardLocalHost`）：
  - `GET /api/v1/meta` → `{version, db_schema_version, data_dir, log_dir, logs{hub,turns}, started_at, runtimes{...}}`；
  - `GET /api/v1/settings` → Config；`PATCH /api/v1/settings`（merge-patch）→ `{settings, restartRequired}`（仅 host/port 变化为 true）；
  - `POST /api/v1/token/rotate` → `{token,createdAt}`（旧 boss token 立即失效；其他会话需重新贴 token）；
  - `GET /api/v1/autogit/status` → GitStatus；
  - `GET /api/v1/health`（公开）/`GET /api/v1/events`（boss SSE，属 12/22）。
- 鉴权：`Authorization: Bearer <token>`；boss 路由拒绝 agent token（403），agent 路由拒绝 boss token/未绑定 agent 的 token（401）；agent 身份注入 `identity{Kind,AgentID}` 供 `/mcp` 用。
- 二进制：`agent-groups version` 打印版本；`/health`/`/meta` 携带 version。
- 无设置写入的事件/SSE；无 `/metrics`。

## 6. 状态机与不变量

- **token 生命周期**：boss token `active → revoked`（rotate 一次撤销全部 active boss token，插 1 行新 token）；agent token 由 `ReplaceAgentToken` 绑定/替换（start 时缺失才重建）；鉴权每次查 DB，无缓存 → revoke 立即生效。
- **config 保存**：单写者（`settingsMu` 进程内锁 + 原子 rename），无并发热写；非法值/未知字段：`Validate` 拒绝已知字段非法值，`Load` 对未知键 warn 并忽略。
- **自动 git**：debounce 期内多次 Trigger 合并为一次（last trigger 覆盖 summary）；`commitMu` 保证 git 操作串行；无变更时只更新 initialized、不产生空提交；失败只写 status（`LastError`）并日志，不阻塞业务、不重试。
- **迁移**：append-only；每迁移事务；失败回滚且不推进 `user_version`；`user_version > LatestVersion` 拒绝启动（提示升级二进制）。
- **不变量**：DB 只存 token 哈希（明文仅首次返回/agent.json）；config.toml 0600；数据目录 0700（cmd umask）；自动 git 不包含 DB/agents/workspaces/logs。

## 7. 相关流程

- 启动/设置/token 全链：30（boot：config → autogit checkpoint → DB migrate → boss token → runtime → hub）。
- 自动 git 文件写入链（文件型数据 → Trigger → debounce → commit）：36 storage-autogit。
- token 轮换前端链路：SettingsPage → `POST /token/rotate`（见 12/前端文档）。
- runtime 检测 → 创建 leader：31（SetupPage 用 `/meta.runtimes` 选择 runtime）。

## 8. 测试

- `internal/platform/config/config_test.go`：默认模板可 Load、未知键上报、非法值拒绝。
- `internal/platform/token/token_test.go`：前缀/哈希稳定性。
- `internal/infra/autogit/autogit_test.go`：文件数据提交 + DB/agents 忽略、debounce 合并、Checkpoint/disabled。
- `internal/app/admin_test.go`：`TestSettingsAtomicWriteAndRestartFlag`（PATCH → 持久化/restartRequired/非法值）、`TestRotateBossTokenRevokesOldToken`（旧 token 失效、新 token 可用、DB 只存哈希）、boss 只读 API/知识文件。
- `internal/hub/server_test.go`：`TestMetaRequiresBossTokenAndReportsRuntimes`、`TestMetaIncludesFakeRuntimeInE2EMode`、`TestM4BossReadAPIsSettingsAndTokenRotate`、`TestHealthIsPublic`、鉴权/路由。
- `internal/infra/sqlite/migrations_test.go`：迁移到最新、幂等、FTS5。
- E2E：`08-autogit.spec.mjs`（E8 文件写入被 auto commit、DB 不在 git、/autogit/status）、`09-restart.spec.mjs`（E9 重启后 schema≥2、数据可读）。
- 缺口：`internal/infra/detect` **无单测**（检测/缓存/超时未覆盖）；升级路径（旧二进制/新 DB、备份/回滚）无测试；token rotate 的并发/会话影响无测试。

## 9. 设计 vs 实现偏差

1. **runtime 版本检测未实现 pin/范围校验**：D2 §7 要求 DSH/Codex/Claude/Pi 启动检测版本、超出支持范围拒绝（`RUNTIME_VERSION_UNSUPPORTED`）；实现只有 `infra/detect` 的 PATH 探测 + `--version` 字符串展示，无版本范围判断，runtime 启动也不校验版本（`internal/runtime` 无 version 检查）。
2. **runtime 检测只看 PATH**：`internal/infra/detect/detectOne` 仅 `exec.LookPath`；`internal/runtime/detect.go` 另有一套“PATH + 常见安装目录”的探测（含 pi 的 `/tmp/pi-install` 等），但 hub 未使用，二者重复且行为不一致（`待核对`是否删一套或合并）。
3. **设置生效范围夸大/不一致**：`restartRequired` 只对 server.host/port 为 true；但 obs（日志级别/保留）、mcp.timeout、autogit（enabled/debounce）在运行中修改后**不会**热生效（hub 在启动时用旧 cfg 构建 hub/committer，且无 reload 机制），需要重启却未提示。
4. **obs 保留/上限无消费者**：`obs.retention_days`/`max_total_mb` 已配置/校验，但没有清理任务读取（README 已知限制）。
5. **`/meta` 的 logs.turns 路径无写入者**（D5 的 turn 记录未实现）；`log_dir` 目录也未必存在（只有异步工具 logs 子目录按需创建）。
6. **无数据目录单实例锁**（D1 §5.2）：两个 hub 可同时打开同一数据目录，靠 SQLite/端口冲突“碰运气”（README 已知限制）。
7. **无升级版本检查/兼容矩阵**：D5 §9 的“替换二进制 + 启动迁移 + 旧二进制回滚”只有 append-only 迁移与“新 DB 旧二进制拒绝启动”保护；无迁移前备份 DB（README 说“DB 本地 .bak 临时快照，不是备份功能”但代码中无自动 .bak 生成，`待核对`该描述来源）。
8. **设置 PATCH 无 schema 白名单**：`UpdateSettings` 用 JSON merge 后反序列化到 Config，多出的键会被静默忽略（`config.Load` 的未知键警告只覆盖启动路径），PATCH 非法未知字段不会报错——配置漂移风险。
9. **只校验 Host、未校验 Origin**：`internal/hub/server.go:guardLocalHost` 在 server.host 为 loopback 时校验 `r.Host` 是否 loopback（其余绑定交给反向代理）；D3 §3.1/D5 §8 要求的 Origin 校验（防 DNS rebinding）未实现，CORS 也未显式关闭（默认无 CORS 头）。
10. **`Detector.Invalidate` 无调用者**：无手动刷新检测入口（只能等 30s TTL）。
11. **自动 git 与设置页描述差异**：D4 §3 触发含“每日兜底快照”，实现无定时器（只有业务 Trigger + 启动 checkpoint + Close flush）→ 无每日兜底；安装新 runtime 后最多 30s 才被前端看到（缓存 TTL）。
12. **自动 git 的 `.git/info/exclude`/workspace 策略未实现**（D4 §1/§3.2）：数据目录用 `.gitignore`，workspace 目录不存在（见 25）。
13. **version 子命令只有版本号**：无 build commit/构建时间/平台信息（`待核对`发布需求）；`-ldflags -X main.version` 由 Makefile 注入，裸 `go build` 为 `0.1.0-dev`（见 11 构建文档）。

## 10. review 关注点 / 风险

- **鉴权实现简单但正确性关键**：每请求一次 DB 查哈希，无缓存（性能可接受，单用户）；`guardLocalHost` 依赖 Host 头，反代/容器场景需确认；token 明文只出现一次（首次 URL/rotate 响应），若丢失只能重置数据目录（无找回路径）。
- **设置热更新边界**：PATCH 成功但大量字段需重启；前端只按 `restartRequired`（host/port）提示，用户可能误以为 obs/autogit 已生效。
- **自动 git 失败静默**：git 缺失/权限/仓库损坏只写 status.LastError，业务继续；`/autogit/status` 是唯一可见面，设置页是否显著提示 LastError 需核对前端。
- **迁移前 checkpoint 失败只 warn**：git 不可用时升级仍有文件回滚风险（README 已说明无自动备份）。
- **token rotate 的连锁影响**：撤销全部 boss token 会让已登录的 boss 前端（sessionStorage）立即 401，rotate 响应只给新 token；前端是否正确替换并提示（见前端文档）需核对。
- **runtime 检测与真实启动不一致**：检测到 available 不代表能 ready（登录态/版本/插件安装都可能失败）；创建 leader 时的错误映射依赖 `StartAgent` 的 runtime 错误码（`RUNTIME_NOT_FOUND/AUTH_REQUIRED/READY_TIMEOUT` 透传），前端提示需核对。
- **system 域代码分散**：`internal/app/admin.go` 同时承载 settings/token 与 boss 只读 API（knowledge/work 查询），边界与 D1 的“domain/system”划分不完全一致（无 `internal/domain/system` 包，规则散在 app/infra）。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- **设置**：config 新增 `[delivery]`/`[tmp]` 段并接线；`/meta.obs` 暴露 log/turn/trace/metrics 路径；PATCH 支持 provider/model/permissions 等；
- **token**：撤销 token 返回 `TOKEN_REVOKED`；boss rotate 旧 token 立即失效；agent token 仍只存哈希 + agent.json 快照；
- **数据目录锁**：`internal/platform/lock` flock `<data>/.lock`，二次启动 actionable error；
- **观测**：`internal/platform/obs`（OTel provider + 本地 JSONL exporter、turn 记录、metrics writer）、`logs/hub.log` rotating+脱敏；
- **配置审计/回滚**：`GET /agents/{id}/config/audits`、`POST /agents/{id}/config/rollback {auditId,confirm:true}`，回滚写新审计行；
- **Origin/Host**：loopback/config host 白名单，跨源 403；**runtime 检测**：仍为 PATH+常见路径 + 30s 缓存；版本 pin：DSH minor 校验。
- 未变/外部：安装脚本/签名/公证/自动更新仍延后（D5 §9）；Pi/DSH 真机凭据外部阻塞。
