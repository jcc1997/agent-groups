# 30 Flow：hub 启动

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 入口：`agent-groups`（默认）或 `agent-groups hub [--data-dir --host --port]`
- 结果：进程监听 HTTP、MCP endpoint 可用、DB 就绪、后台循环启动、打印首次 token URL

## 1. 触发

终端启动二进制 → `cmd/agent-groups/main.go:run` → `runHub`（无子命令时默认）。

## 2. 时序图

```mermaid
sequenceDiagram
  participant OS as OS/终端
  participant MAIN as cmd/main.go
  participant CFG as platform/config
  participant GIT as infra/autogit
  participant DB as infra/sqlite
  participant RT as runtime.Manager
  participant APP as app.App
  participant HUB as hub.Server
  OS->>MAIN: agent-groups [hub] flags
  MAIN->>MAIN: runHub → umask(077) → 解析 flags
  MAIN->>CFG: MkdirAll(dataDir,0700) → WriteDefault/Load/Validate
  MAIN->>MAIN: setupLogging(cfg)（slog JSON→stderr）
  MAIN->>GIT: New(...) + Checkpoint("pre-migration")
  MAIN->>DB: sqlite.Open(hub.db)（PRAGMA/迁移）
  MAIN->>DB: ensureBossToken（首次生成/打印一次）
  MAIN->>RT: NewManager(DataDir,Version,Logger) + Err()
  MAIN->>APP: app.New(Deps{Store,Runtime,Detector,Knowledge,Boards,Docker,Git,...})
  MAIN->>APP: app.Start(ctx)（恢复 async 状态/启动投递/启动 runtime events 消费）
  MAIN->>HUB: hub.New(Deps{Config,App,...}).Handler()
  MAIN->>OS: 监听 :port（打印 listening / MCP endpoint / 首次 token URL）
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 入口 | `cmd/agent-groups/main.go:run` → `runHub` | `hub`/`version` 子命令分派；flags 解析 |
| umask | `runHub` 首行 `syscall.Umask(0o077)` | 保证后续文件 0600/0700 |
| 数据目录 | `runHub` → `resolveDataDir` | flag > `$AG_HOME` > `~/.agent-groups`；`os.MkdirAll(0700)` |
| 配置 | `config.WriteDefault`（首次）/`config.Load`/`config.Validate` | 未知字段 warn；flag 覆盖 host/port |
| 日志 | `setupLogging` | slog JSON handler → stderr，级别由 `[obs].log_level` |
| 自动 git | `autogit.New` + `committer.Checkpoint("pre-migration")` | 在 DB 打开前，保证迁移前有 checkpoint；失败只 warn |
| DB | `sqlite.Open` → `DB.Migrate` | WAL/PRAGMA；append-only 迁移；`user_version` |
| boss token | `ensureBossToken(db)` | 无 boss token 时生成并把明文返回给 main 打印（否则 `""`） |
| runtime manager | `runtimemgr.NewManager` + `manager.Err()` | 建 `<data>/hub.sock`、清理孤儿 pid；失败启动即退出 |
| docker | `AG_FAKE_DOCKER=1 ? docker.NewFake() : docker.New()` | 仅影响容器工具 |
| app 装配 | `app.New(Deps{...})` | store=db.NewStore()、detector=detect.New()、knowledge=files.NewKnowledgeWriter、boards=boards.New、git=committer、mcpURL |
| app 启动 | `app.Start(ctx)` | `store.RecoverAsyncState`（building→failed、running exec→unknown）；`dispatcher.start`；`go consumeRuntimeEvents` |
| HTTP | `hub.New(...).Handler()` → `http.Server.ListenAndServe` | 路由见 12 §5；静态 SPA 由 `attachStatic` 挂 |
| 打印 | `runHub` | `listening at`、`MCP endpoint`、首次 `open: ...?token=` |
| 关闭 | SIGINT/SIGTERM → `signal.NotifyContext` | `httpSrv.Shutdown(10s)` → `app.Shutdown` → `manager.Close`（defer）→ `db.Close`（defer） |

## 4. 数据变更

- 文件：`<data>/config.toml`（首次）、`<data>/hub.db`(+wal/shm)、`<data>/.git/`（pre-migration commit）、`<data>/hub.sock`、`<data>/agents/*`（清理孤儿时可能改）；
- DB：迁移建表、`access_tokens`（首次 boss token）；
- 事件：无（app.Start 后才有事件）。

## 5. 错误与边界

| 情况 | 行为 |
|---|---|
| 数据目录不可写 | `MkdirAll` 失败 → 退出并报错 |
| config 解析失败/校验失败 | 退出；未知字段仅 warn |
| DB 迁移失败 | 回滚事务、退出；旧数据保留（升级前有 git checkpoint） |
| `user_version > 支持版本` | 退出并提示升级二进制 |
| hub.sock 被占用 | `NewManager` 返回 error（`Err()`）→ 退出 |
| 端口被占用 | `ListenAndServe` 返回错误 → runHub 返回 error 退出 |
| 二次启动同数据目录 | **无单实例锁**：可能因 SQLite 锁/端口冲突失败（已记录限制） |
| git 不存在 | autogit 记 lastError，不影响启动 |

## 6. 并发/事务/锁

- 启动阶段顺序执行；app.Start 后并发：投递调度 goroutine、runtime 事件消费 goroutine、autogit debounce goroutine、HTTP 每请求 goroutine；
- `www` 无共享写；DB 单连接池多读、写走事务。

## 7. 测试

- `internal/hub/server_test.go`（启动/路由/auth）、`internal/infra/sqlite/migrations_test.go`（迁移）、`internal/platform/config/config_test.go`；
- E2E：`test/e2e/global-setup.mjs` 启动 hub + 取 token，`09-restart.spec.mjs` 验证重启后 schema/数据完好。

## 8. 设计偏差 / review 疑点

- D5 的 OTel/turn 记录未在启动链出现（未实现）；
- 无数据目录锁（设计有）；
- `/meta` 的 `logs.turns` 路径没有写入者；
- review 疑点：`ensureBossToken` 打印到 stdout（终端历史泄漏风险）；启动时 `Checkpoint` 与 DB 迁移失败后的恢复路径；`AG_FAKE_DOCKER`/`AG_E2E_FAKE_RUNTIME` 环境变量是否可能在正式环境被误用。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

启动链新增/变更：

1. `runHub` 先获取 `<data>/.lock` flock（`internal/platform/lock`；二次启动直接报错）；
2. `sqlite.Open` 前：自动 git checkpoint，若 `0<user_version<Latest` 先 WAL checkpoint 并复制 `hub.db.bak`（0600）；
3. 迁移到 v3（projects.repo_url/default_branch）；`obs.Setup` + `obs.NewTracer`（`<data>/obs/traces.jsonl`）；
4. 日志：rotating `logs/hub.log`（+stderr），`/meta.obs` 暴露 hub/adapter/dsh/turns/traces/metrics 路径；
5. app.Deps 接线：`Tracer/TurnRecords/Metrics`、`[delivery]`/`[tmp]` 配置、Workspace，`maintenance` 启动清理；
6. autogit 每日 snapshot + `git gc --auto` 调度（`committer.StartScheduler`）；
7. 关闭顺序：HTTP shutdown → app.Shutdown → manager.Close → DB close；obs shutdown flush。
