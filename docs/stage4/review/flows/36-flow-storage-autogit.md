# 36 · 流程：存储 / 迁移 / 自动 git / tmp 输出

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：文件与 DB 的持久化边界（D4）、hub 启动/迁移顺序、config.toml 原子写、自动 git（ADR-0010）触发与提交、工具大输出 tmp 目录策略（D3 §2.2）、数据目录布局。代码入口：`cmd/agent-groups/main.go:runHub`；实现：`internal/platform/config/config.go`、`internal/infra/sqlite/*`、`internal/infra/autogit/*`、`internal/infra/files`、`internal/infra/boards`、`internal/app/knowledge_tools.go:materializeOutput`/`limitToolResult`、`internal/app/admin.go:UpdateSettings`、`internal/app/app.go:Start`。
- 阅读约定：R=读、W=写、E=事件/外部副作用；`文件:函数` 为仓库相对路径。

## 1. 触发 / 入口

| 触发 | 入口 | 说明 |
|---|---|---|
| hub 启动 | `cmd/agent-groups/main.go:runHub` | 建数据目录 → 首次生成 config.toml → 加载/校验 → 日志 → **post-migration 前自动 commit（pre-migration checkpoint）** → sqlite.Open（迁移）→ 生成 boss token → runtime manager → app.Start（async 恢复）→ HTTP 监听 |
| 配置保存 | `PATCH /api/v1/settings` → `internal/app/admin.go:UpdateSettings` | merge-patch → 校验 → `config.Save`（原子 tmp+rename）→ 重载 → `gitTrigger("config")` |
| 知识库写/删/记忆 | MCP `kb_write`/`kb_delete`/`memory_capture`（`internal/app/knowledge_tools.go`） | 文件写 → audit → `gitTrigger("kb-write"/"kb-delete"/"memory-capture")` |
| 白板写 | MCP `block_*`/`page_*`（`internal/app/whiteboard_tools.go`） | 页文件原子写 → audit → `gitTrigger("board-write")` |
| 验收知识记忆 | `internal/app/rooms.go:writeAcceptanceKnowledge`（验收 approved 副作用） | `files.WriteKnowledge("acceptance/<req>.md")`；由 `decide` 里的 `gitTrigger("acceptance")` 合并提交 |
| 项目/需求变更 | `internal/app/tools_work.go:toolRequirementCreate`/`toolRequirementUpdate`；`internal/app/agents.go:CreateLeader` | `gitTrigger("requirement-create"/"requirement-update"/"onboarding")` |
| 工具大输出 | 任意 MCP tool 返回 → `internal/app/tools.go:CallTool` → `internal/app/knowledge_tools.go:limitToolResult` | >1KB 或 >100 行 → 写 agent cwd 下 tmp 目录，返回路径 + 元数据 |
| hub 关闭 | `main.go` 返回：`httpSrv.Shutdown` → `application.Shutdown` → defer LIFO（`manager.Close` → `db.Close` → `committer.Close`） | 关闭时 flush 未提交的 autogit（`Committer.Close`） |
| 迁移/升级 | `internal/infra/sqlite/db.go:Open` → `Migrate` → `apply` | append-only migration；`user_version` 控制；DB 版本高于代码 → 拒绝启动 |

## 2. 时序图

```mermaid
sequenceDiagram
  autonumber
  participant MAIN as cmd/main.runHub
  participant CFG as platform/config
  participant GIT as infra/autogit
  participant DB as infra/sqlite
  participant APP as app.App
  participant WR as 文件写入路径（files/boards）
  participant HUB as hub HTTP/MCP

  MAIN->>MAIN: umask 077 + MkdirAll(dataDir,0700)
  MAIN->>CFG: Stat/WriteDefault(config.toml,0600) → Load（首启/后续）
  MAIN->>CFG: Validate
  MAIN->>MAIN: setupLogging（slog JSON → stderr）
  MAIN->>GIT: New(dataDir, cfg.Autogit.Enabled, debounce, logger)
  MAIN->>GIT: Checkpoint("pre-migration")  %% 先提交文件型数据
  GIT->>GIT: git lookup → git init（若无 .git）→ 写 .gitignore → git add -A → status → commit
  MAIN->>DB: Open(hub.db)：WAL/PRAGMA → Migrate（v1..v2，事务）
  MAIN->>MAIN: ensureBossToken（access_tokens）
  MAIN->>APP: app.New(...)；app.Start(ctx)：RecoverAsyncState → dispatcher.start → runtime events loop
  MAIN->>HUB: hub.New + ListenAndServe
  Note over WR,GIT: 运行期：kb/board/acceptance 写文件 → app.gitTrigger(trigger,summary)
  WR->>GIT: Trigger（debounce 重置）
  GIT->>GIT: 窗口到期 → commit：git add -A → status → commit "auto: <trigger> <summary>"
  HUB->>WR: PATCH /settings → config.Save（tmp+rename）→ gitTrigger("config")
  MAIN->>GIT: 退出 Close() flush 未提交触发
```

## 3. 调用链（按层，含读/写/事件）

### A. 启动与迁移

1. `cmd/agent-groups/main.go:run`（仅 hub/version 子命令）→ `runHub`：
   - `syscall.Umask(0o077)`；`resolveDataDir`（`--data-dir` > `$AG_HOME` > `~/.agent-groups`）；`os.MkdirAll(dataDir,0o700)` W。
   - config：`os.Stat`/`config.WriteDefault`（首启写模板 0600）W → `config.Load` R（未知 key 警告 + 校验）。
   - 参数覆盖 host/port → `cfg.Validate()` → `setupLogging`（slog JSON handler 到 **stderr**；`internal/platform/config/config.go` 只提供配置，不写日志文件）。
2. 自动 git 初始化：`autogit.New(dataDir, cfg.Autogit.Enabled, cfg.Autogit.DebounceMs, slog.Default())`；`defer committer.Close()`；`committer.Checkpoint(ctx,"pre-migration")` **同步**执行（失败仅 `slog.Warn`）→ `internal/infra/autogit/autogit.go:commit`：
   - `gitPath`（`exec.LookPath("git")`）→ 无 git 只记 `Status.LastError`；
   - 非 git 仓库 → `git init -q`；无 `.gitignore` → 写 `ignoreFile`（*.db/*.db-wal/*.db-shm/*.db.bak/*.lock、logs/、workspaces/、agents/、tmp/、cache/、.DS_Store）W；
   - `git add -A` → `git status --porcelain`（无变化则返回）→ `git -c user.name=Agent Groups -c user.email=local commit -q -m "auto: pre-migration checkpoint"`；更新 `Status{Initialized,LastCommitAt,LastCommitMessage}`。
3. DB：`sqlite.Open(<dataDir>/hub.db)` → DSN `_txlock=immediate&_pragma=busy_timeout(5000)&journal_mode(WAL)&synchronous(NORMAL)&foreign_keys(ON)`；`db.Migrate()`：
   - `SchemaVersion` R（`PRAGMA user_version`）；若 `current > LatestVersion` → 返回“升级二进制”错误（拒绝启动）；
   - 逐条 migration（append-only slice：v1 `schema_v1.sql` 初始化 27 普通表+FTS5、v2 `schema_v2.sql` `ALTER TABLE containers ADD COLUMN docker_id`）在**事务**内执行 `splitStatements` → `PRAGMA user_version = n` → commit；失败回滚且不推进版本（`internal/infra/sqlite/db.go:apply`）。
   - 无 DB 文件快照 `.bak`（D4 §2.3 设计有，未实现，见偏差）。
4. boss token：`ensureBossToken` R/W（access_tokens）；有 active boss token 则返回空（不重复打印）。
5. `runtime.NewManager` W（创建 `<data>/agents`、监听 `<data>/hub.sock`）、docker runner 选择（`AG_FAKE_DOCKER=1`→fake）、`db.NewStore()`、`app.New(Deps{Store,Runtime,Detector,Knowledge,Boards,Docker,Git,…})`。
6. 信号 ctx → `application.Start(ctx)`：`store.RecoverAsyncState(now)` W（images building→failed、container_execs running→unknown，D4 §5.7）→ `deliveryDispatcher.start` → 起 runtime events consumer goroutine。
7. `hub.New` + `http.Server{Handler:srv.Handler()}`；打印地址/MCP URL/首次 boss token。

### B. 配置保存（settings）

1. `internal/hub/handlers.go:handlePatchSettings` → 原始 JSON → `internal/app/admin.go:UpdateSettings`。
2. `UpdateSettings`：`settingsMu.Lock`（全局配置锁）→ `config.Load` R → `json.Marshal` 现配置 → `deepMerge(patchObj)` → `json.Unmarshal` 成 `config.Config` → `next.Validate()`（失败 `BAD_ARG`）→ `config.Save(path,next)` W → `config.Load` R 重载 → 计算 `restartRequired`（host/port 变更才 true）→ `audit("settings.update")` W（audit_log）→ `gitTrigger("config","config.toml")` E。
3. `internal/platform/config/config.go:Save`：`toml.Marshal` → 写头部注释 → `os.MkdirAll(0700)` → `os.CreateTemp(dir,".config-*.toml")` → `Chmod(0600)` → `Write` → `Sync` → `Close` → `os.Rename(tmp,path)`（原文件原子替换；`defer os.Remove(tmp)` 清理）W。
4. 副作用：host/port 变更需重启（运行中的 `Server.cfg` 仍是旧值，`guardLocalHost` 用旧 host）；`obs.log_level` 等改动要重启才重新 setupLogging（文档说明“下一次启动生效”）。

### C. 文件写入路径（真源 → 自动 git）

| 数据 | 写入位置 | 原子性 | 触发 |
|---|---|---|---|
| 知识库文件 | `internal/infra/files/files.go:WriteKnowledge` → `<data>/projects/<safeProjectId>/knowledge/<relPath>`（MkdirAll 0700、WriteFile 0600） | 直接覆盖（非 tmp+rename） | `gitTrigger("kb-write"/"kb-delete"/"memory-capture")` |
| 白板页 | `internal/infra/boards/boards.go:WritePage` → `<data>/boards/<safeReqId>/<pageId>.md` | 同目录 tmp + `os.Rename` 原子 | 7 个写工具各自 `gitTrigger("board-write")` |
| 验收记忆 | `internal/app/rooms.go:writeAcceptanceKnowledge` → `files.WriteKnowledge` | 直接覆盖 | 由同一裁决的 `gitTrigger("acceptance")` 覆盖（debounce 窗口内） |
| async 工具日志 | `internal/app/containers.go:writeAsyncLog` → `<data>/logs/images|execs/<id>.log` | 直接写 | 无（`logs/` 被 autogit 忽略） |
| tmp 工具输出 | `internal/app/knowledge_tools.go:materializeOutput` → `<data>/agents/<id>/work/.agent-groups/tmp/<tool>-<ts>-<rand>/output.txt` | 直接写 | 无（`agents/` 被 autogit 忽略） |
| DB | `<data>/hub.db`（+WAL/SHM） | SQLite WAL | 永不进 git（ignore `*.db*`） |

### D. 自动 git（debounce → commit）

1. `internal/app/app.go:gitTrigger` → `ports.GitCommitter.Trigger(trigger,summary)`（nil = 未装配，no-op）。
2. `internal/infra/autogit/autogit.go:Trigger`：`!enabled` 直接返回；`mu` 下记录 `trigger/summary`；首次 `time.AfterFunc(debounce)`，后续 `timer.Reset(debounce)`（窗口从最后一次触发重新计时；默认 5000ms = config `autogit.debounce_ms`；config 未写时 `Default()` 给 5000）。
3. 到期回调：取走 trigger/summary → `commit`（`commitMu` 串行）：gitPath → init/ignore（仅首次）→ `git add -A`（30s 超时 ctx）→ `git status --porcelain`：
   - 无变化 → 仅更新 `Initialized/LastError==""`，**不提交**；
   - 有变化 → `git commit -m "auto: <trigger> <summary>"`，作者固定 `Agent Groups <local>`，**无 remote/无 push**；成功后写 `Status.LastCommitAt/LastCommitMessage` + `slog.Info("auto-git commit")`；失败 `setError`（截断 500 字符）并返回 error（回调里 Warn）。
4. `Checkpoint(ctx,trigger)`：同步版（启动 pre-migration 用），失败返回错误由调用方 Warn。
5. `Close()`：停止 timer 并同步 flush 未处理触发（关闭时不丢最后一次 commit 机会）；`Status()` 供 `GET /api/v1/autogit/status`（enabled/initialized/debounceMs/lastCommitAt/lastCommitMessage/lastError）。
6. 提交内容：仅数据目录中未被 ignore 的文件（config.toml、projects/**/knowledge/**、boards/**、任何新增未忽略文件）；DB/logs/workspaces/agents/tmp/cache 不进 git（已验证 `git ls-files` 只含 `.gitignore`、`config.toml`、`projects/...`）。

### E. 工具大输出 tmp 策略

1. 所有 MCP 工具：`internal/app/tools.go:CallTool` 执行 handler → `a.limitToolResult(agentID, name, data)`。
2. `limitToolResult`（`internal/app/knowledge_tools.go`）：`json.Marshal(data)` → `len<=1024 && lines<=100` 原样返回；否则 `materializeOutput`：
   - 目录 `<data>/agents/<agentID>/work/.agent-groups/tmp/<tool>-<YYYYMMDD-HHMMSS>-<4字节hex>/`（MkdirAll 0700）W；
   - 文件 `output.txt`（WriteFile 0600，完整 JSON）W；
   - 返回 `{truncated:true,tmpDir,file:"output.txt",bytes,lines,tool,hint}`。
3. `kb_read` 另有窗口化渲染（`renderToolText`）：按 `offsetLines/maxLines` 取窗口，1KB/100 行阈值内返回 `{path,content,bytes,lines,truncated:false}`，超限物化全文并提示用 agent 原生工具按窗口读（E6 契约）。
4. 无清理任务（7 天/单 agent 200MB 未实现，见偏差）；agent 的 runtime cwd 边界由 runtime 负责（D3 §2.1.1），平台不写 workspace 的 `.git/info/exclude`（tmp 在 data-dir `agents/` 下，已被 autogit 忽略）。

### F. 关闭 / 崩溃恢复

- 正常关闭：`ctx.Done()` → `httpSrv.Shutdown(10s)` → `application.Shutdown`（停 dispatcher、取消 runtime events consumer、等待 goroutine）→ defer LIFO：`manager.Close()`（停 agent 进程）→ `db.Close()` → `committer.Close()`（flush autogit）。
- 崩溃恢复：DB 迁移由事务保证；`app.Start` 的 `RecoverAsyncState` 标记中断的 async 容器工作；投递队列是内存态（重启丢失 pending 批次，消息/游标仍在 DB）；autogit 的 debounce 中未提交变更会在下次触发/关闭时才提交（崩溃时可能丢失最后一窗口的提交——文件本身已落盘，数据不丢）。

## 4. 数据变更

| 载体 | 内容 | 进 git |
|---|---|---|
| `config.toml` | 实例配置/UI 设置（唯一真源，0600） | 是 |
| `hub.db` + `-wal/-shm` | 元数据：agents/rooms/messages/todos/acceptances/tasks/…（WAL） | 否（ignore） |
| `projects/<projectId>/knowledge/**` | 知识库 markdown（真源） | 是 |
| `boards/<requirementId>/*.md` | 白板 markdown（真源） | 是 |
| `agents/<agentId>/{work,agent.json,…}` | runtime cwd、agent 身份快照（含 raw MCP token）、tmp 输出 | 否（ignore `agents/`） |
| `logs/{hub.log?,images/,execs/}` | 运行/async 日志（`hub.log` 见偏差） | 否（ignore `logs/`） |
| `hub.sock` | runtime 控制面 unix socket | 否（ignore `.lock` 不含 socket，但 D4 布局未把 sock 列入 git；实际数据目录 git 只 add 非忽略文件，`hub.sock` 会被 add？——`*.lock` 不匹配 `hub.sock`，需待核对：首个 checkpoint 在 socket 创建前执行，运行中触发时 socket 已存在 → 是否被提交） |
| `.git/` | 自动提交历史（无 remote） | — |

事件/SSE：存储流程本身不发布 SSE；`GET /api/v1/autogit/status` 暴露状态。投递/通知事件见 33/34。

## 5. 错误与边界分支

- 数据目录不可写/创建失败 → `runHub` 直接返回错误（启动失败）。
- config.toml 解析失败 / 校验失败 → 启动失败（未知 key 仅 Warn）。
- migration：`user_version > LatestVersion` → 拒绝启动并提示升级二进制；单条 migration 失败 → 事务回滚、不推进版本、启动失败；`splitStatements` 假设 DDL 内字符串无分号（测试覆盖）。
- boss token 查询/插入失败 → 启动失败。
- runtime manager 初始化失败（socket/目录）→ 启动失败（`manager.Err()`）。
- autogit：git 缺失/init 失败/add/commit 失败 → 只 `Status.LastError` + Warn，**不阻塞业务**；pre-migration checkpoint 失败 → Warn 后继续启动。
- 文件：知识/白板路径校验失败（绝对路径/`..`/逃逸）→ 工具 `INTERNAL`；白板非法 pageId → `INTERNAL`（参数错误语义待核对）；缺失文件 → `NOT_FOUND`。
- 工具 tmp 写失败 → `limitToolResult` 退回原 data（不丢结果，可能内联超大）或 `renderToolText` 返回 truncated+hint（materialization 失败文本）。
- DB busy/locked（多进程）：`busy_timeout=5000` 后返回错误，工具 `INTERNAL`——**无数据目录单实例锁**，两个 hub 可同时打开同一 DB（D1 §5.2 未实现，见偏差）。
- 崩溃：内存投递队列/未 flush autogit 触发丢失（文件/DB 已持久化）。

## 6. 并发 / 事务 / 锁

- SQLite：单连接池 `SetMaxOpenConns(4)`、DSN `_txlock=immediate`（写事务立即取写锁）、WAL + busy_timeout 5000；`store.WithTx` 是唯一跨表事务入口（app 用例）。
- 配置：`internal/app/admin.go` 包级 `settingsMu` 串行 read-modify-write（整文件重写；last-write-wins，D4 §5.9 已声明手工编辑并发风险）。
- autogit：`Committer.mu` 保护 timer/trigger 字段；`commitMu` 串行真正 git 命令；debounce 合并连续触发；`Close` 在退出时 flush。
- 文件写入：白板/配置用 tmp+rename 原子；知识库直接覆盖（非原子）；无跨进程文件锁。
- 启动顺序：**pre-migration checkpoint 先于 DB 打开**（保证迁移失败时文件型数据可回滚），但 DB 快照 `.bak` 未做。
- 单实例：无 `<data>/.lock`/flock 实现 → 并发 hub 会同时迁移/写 DB/自动提交 git（高风险，见 README 已知限制）。

## 7. 对应测试

- `internal/infra/autogit/autogit_test.go`：`TestAutoGitCommitsFileDataAndIgnoresRuntimeFiles`（temp git 仓库：提交 config.toml+projects/...、ls-files 不含 hub.db/logs/、.gitignore 被跟踪）、`TestAutoGitDebounceCoalescesTriggers`（3 次触发 1 次提交）、`TestAutoGitCheckpointAndDisabled`（Checkpoint 同步提交；disabled 不建仓库）。
- `internal/app/admin_test.go:TestSettingsAtomicWriteAndRestartFlag`（merge-patch、落盘 `log_level = "debug"`、非法拒绝不破坏文件、server.port 变 restartRequired）。
- `internal/infra/sqlite/migrations_test.go`：`TestOpenMigratesToLatest`（user_version/27+1 表/关键表存在）、`TestFTS5Works`、`TestOpenIsIdempotent`、`TestSplitStatementsDropsCommentOnlyChunks`。
- `internal/app/tools_test.go:TestKnowledgeAndMemoryTools`（知识文件落盘/索引）、`TestWhiteboardToolsAndCrossPageRefs`（board markdown 落盘断言）、`TestToolResultOverflowPolicy`（E6：room_read 大结果 tmp 文件可读、元数据齐全）。
- `internal/hub/server_test.go:TestM4BossReadAPIsSettingsAndTokenRotate`（settings HTTP + 知识文件落盘）、`TestAcceptanceFlowClosesRequirementAndRoom`（验收知识文件）。
- 未覆盖：migration 失败回滚、DB 版本过高拒绝启动、git 缺失/commit 失败的非阻塞路径、多进程并发、tmp 目录清理、崩溃后 autogit 尾部丢失。

## 8. 设计偏差 + review 疑点

**已验证的实现偏差**
1. **迁移前 DB 文件快照 `.bak` 未实现**：D4 §2.3 要求“迁移前自动 git commit + DB 文件本地 .bak 快照（非 git）”；实现只做文件型数据的 pre-migration checkpoint，DB 迁移失败无 .bak 回滚兜底（事务回滚保护 schema 变更，但无数据级快照）。
2. **每日兜底快照未实现**：D4 §3.1 触发列表含“每日兜底快照”；`gitTrigger` 调用点只有 config/onboarding/requirement-create/update/kb-write/kb-delete/memory-capture/board-write×7/acceptance（grep 可核）；无定时快照。
3. **无 `git gc`/仓库体积保留策略**：D4 §3.3 提到定期 `git gc --auto`；实现无。
4. **`/meta.logs.hub` 声明的 `<data>/logs/hub.log` 实际未写入**：`internal/app/app.go:Meta` 返回 log_dir/logs 路径，但 `cmd/agent-groups/main.go:setupLogging` 只输出 stderr；数据目录中只有 async 工具日志（`logs/images`、`logs/execs`）会落盘（**待核对**：是否 Stage 5 补文件日志）。
5. **tmp 输出清理未实现**：D3 §2.2/D4 §5.4 的 7 天 / 单 agent 200MB 清理任务缺失；`materializeOutput` 只写不清理。
6. **workspace `.git/info/exclude` 写入未实现**：D3 §2.2 约定 hub 往 workspace 仓库写 `.agent-groups/` exclude；当前 tmp 输出在 data-dir `agents/` 下（被 autogit 忽略），未触碰 workspace 仓库（若未来 tmp 跟随 worktree 需要补）。
7. **git 未初始化时的行为**：任务描述为“git not initialized → skip with log”；实现选择在启用时自动 `git init` + 写 `.gitignore`（与 D4 §3.1“平台维护 `~/.agent-groups/.git`”一致；但与任务描述字面不同）。
8. **投递队列不持久化**（跨流程关联的存储偏差）：见 22 域；存储层 `deliveries` 表只做投递记录，不作为可恢复 outbox。
9. **知识文件写入非原子**（`files.WriteKnowledge` 直接覆盖）vs 白板/配置 tmp+rename；一致性问题仅在进程崩溃时出现。
10. **进程模型变更（2026-12-09）与本流程无关但影响部署**：`cmd/agent-groups` 只剩 `hub`/`version` 子命令（adapter 子命令取消，codex/claude/pi driver 在 hub 进程内，见 D2 v0.3）；自动 git 提交内容包含 `config.toml` 等文件，不涉及二进制/插件。

**review 疑点 / 建议**
- **单实例数据目录锁缺失**（最高优先级）：`flock(<data>/.lock)` 未实现，两个 hub 会并发迁移/写 DB/auto commit；D1 §5.2 要求。
- **`hub.sock` 是否会被 autogit 提交**（待核对）：`.gitignore` 无 `*.sock`/`hub.sock`；pre-migration checkpoint 在 socket 创建前执行没问题，但**运行期** `kb-write` 等触发时 `hub.sock` 已存在 → `git add -A` 可能把 Unix socket 加进版本库（git 对 socket 文件通常报错/跳过？需实测；E2E E8 断言 git log 正常，未见异常）。建议在 ignoreFile 增加 `hub.sock`、`*.sock`。
- **git 缺失时的静默降级**：`Status.LastError` 只在 `/api/v1/autogit/status` 暴露；设置页未接（前端 M5 只做了只读块）；打包环境需确保 git 可用或在文档明示。
- **config.toml 整文件重写丢注释**（D4 §5.9 已声明）：`config.Save` 生成固定头注释 + TOML，手工注释会丢；last-write-wins。
- **pre-migration checkpoint 的时机**：在 config 加载后、DB 打开前执行，首次启动会提交刚生成的 config.toml + .gitignore（已验证）；若配置错误导致启动失败，仍会先 commit 一份配置（无害）。
- **tmp 输出含敏感数据**：完整工具结果（可能含 token/环境敏感信息）写入 agent cwd 0600；需 EOF 清理与权限保持。
- **启动失败路径的副作用**：runtime manager 初始化失败时 DB 已打开/迁移完成、pre-migration commit 已发生；无回滚（可接受，DB 迁移幂等）。
- **未来接入 OTel/turn 记录**（D5 未实现）：日志/运行记录当前依赖 stderr + DB 状态；`logs/turns` 目录在 /meta 中声明但无生产者（同 hub.log 偏差）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文启动顺序、数据目录、autogit/tmp 策略的变化（B2/B4/B5）。

- **启动顺序（新）**：`cmd/agent-groups/main.go:runHub`：建数据目录 → **`internal/platform/lock:Acquire(<data>/.lock)` 单实例 flock（二次启动返回可操作错误）** → 首次生成/加载 config → `obs.Setup`（hub.log）→ pre-migration autogit checkpoint → `sqlite.Open`（**迁移前若 0<user_version<Latest 则 `PRAGMA wal_checkpoint(TRUNCATE)` + 复制 `<data>/hub.db.bak`（0600、非 git）**，再按 append-only migrations 升级，migration v3 增 projects.repo_url/default_branch）→ boss token → runtime manager（可选 Tracer/Traceparent 注入）→ app.Start（delivery 恢复、maintenance、metrics 循环、runtime 事件、SSE/HTTP 监听）。
- **配置新增**：`[delivery] window_ms/batch_limit/retry_max/retry_backoff_ms`、`[tmp] retention_days/max_per_agent_mb`（默认 1000/20/3/200、7/200），`internal/platform/config/config.go` 校验；其它 `[server]/[obs]/[mcp]/[autogit]` 沿用。
- **数据目录布局（更新）**：`<data>/workspaces/<projectId>/repo`（项目基仓：repo_url clone 或 git init）与 `wt/<agentId>`（每 agent worktree，分支 `agent/<agentId>`），由 `internal/infra/workspace:Manager` 管理；`<data>/logs/hub.log`（轮转 20MB×5/7 天/总 500MB）、`<data>/logs/turns/<agentId>/<date>.jsonl`、`<data>/obs/traces.jsonl`、`<data>/obs/metrics.jsonl`；`<data>/agents/<agentId>/work/.agent-groups/tmp` 大输出；`.gitignore` 增加 `hub.sock`、`*.sock`、`*.lock`、`*.db.bak`、`logs/`、`workspaces/`（`internal/infra/autogit:ignoreFile`）。
- **autogit（D4 §3）**：debounce 提交仍由 `gitTrigger` 触发（config/kb/board/requirement/acceptance/memory/container 等）；新增 `internal/infra/autogit:StartScheduler(ctx,24h)` 每日快照（trigger="daily snapshot"）+ `git gc --auto`（`GCAuto`），main 启动并在 shutdown 等待；`autogit.commit` OTel span；pre-migration checkpoint 保留；`.bak`/sock/db/workspaces/logs 永不进 git。
- **tmp/日志清理与诊断**：`internal/app/maintenance.go:RunMaintenance` 启动即跑 + 每小时：agent tmp 按 `tmp.retention_days` 整目录删除、单 agent `max_per_agent_mb` 最旧优先淘汰；`logs/images`、`logs/execs`、`obs/` 过期文件清理。`image_build` 的 docker 输出（stdout+stderr tail 16KB）写入 `logs/images/<id>.log` 便于排障（B7）。
- **失败语义**：迁移失败留 `.bak` 供本地回滚；lock 冲突拒绝启动；hub.log 写失败不致命（文件+stderr MultiWriter）；autogit 失败记录 status 不影响业务写入。
- **测试证据**：`internal/platform/lock`、`internal/infra/sqlite/migrations_test.go:TestMigrationCreatesDatabaseSnapshot`、`internal/infra/autogit/autogit_test.go`（日快照/gc/ignore）、`internal/app/maintenance_test.go`、`internal/app/b7_smoke_test.go`（docker context/诊断）、`internal/app/delivery_test.go`（重启恢复）；E2E `08-autogit.spec.mjs`、`09-restart.spec.mjs`、`11-migration-upgrade.spec.mjs`、`14-obs.spec.mjs`（obs 文件）。
