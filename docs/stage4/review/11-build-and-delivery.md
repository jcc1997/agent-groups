# 11 构建与交付

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：构建链、依赖、生成物/嵌入物、可复现性、运行配置、版本/迁移/升级、交付缺口
- 相关：`Makefile`、`cmd/agent-groups/main.go`、`internal/hub/static.go`/`webdist`、`web/`、`docs/guide/operator.md`

## 1. 构建链

```mermaid
flowchart LR
  A["web/ 源码"] --> B["pnpm install --frozen-lockfile"]
  B --> C["pnpm build<br/>vue-tsc + vite → web/dist"]
  C --> D["复制到<br/>internal/hub/webdist/files"]
  D --> E["go:embed all:files<br/>（internal/hub/webdist/embed.go）"]
  E --> F["go build -ldflags -X main.version<br/>→ bin/agent-groups（单二进制）"]
```

- `internal/hub/webdist/embed.go` 用 `//go:embed all:files` 把前端嵌进二进制；
- 启动时 `internal/hub/static.go:attachStatic` 挂 SPA（非 `/api/v1/*`、非 `/mcp` 的 GET）：
  - 有产物：`index.html` + 静态资源 + 深路由 fallback；
  - 无产物：`503 WEB_NOT_BUILT` 并提示 `make web`；
- `make test` = `go test ./...`（不需要 web 产物）；`make run` = build + 以 `./data` 启动。

## 2. 依赖与版本

| 依赖 | 位置 | 说明 |
|---|---|---|
| Go 1.27+ | `go.mod` | 仅 `github.com/BurntSushi/toml` + `modernc.org/sqlite`（纯 Go，无 cgo） |
| Node 24 + pnpm 10 | `web/package.json`、`pnpm-lock.yaml` | 构建期依赖：vue/pinia/router/vite/vue-tsc |
| git | 运行时 | 自动 git 与代理 workspace；缺失只影响 autogit |
| runtime CLI | 运行时 | dsh / codex / claude / pi，按官方方式安装/登录；平台只检测+spawn |
| docker | 运行时（可选） | 容器工具；缺失返回 `CONTAINER_UNAVAILABLE` |

## 3. 生成物与嵌入物

| 路径 | 来源 | 是否提交 |
|---|---|---|
| `bin/agent-groups` | `go build` | 否（ignored） |
| `web/dist/` | vite build | 否（ignored） |
| `internal/hub/webdist/files/*` | `make web` 复制 | 否（仅 `.gitkeep` 提交；`.gitignore` 规则） |
| `internal/infra/sqlite/schema_v1.sql` | 从 D4 文档人工同步（Stage 4 生成） | 是（手写维护） |
| `plugins/dsh/` bundle | 手写 Node | 是 |
| `internal/hub/webdist/embed.go` | 手写 | 是 |

- 内嵌前端是**构建期产物**：裸 `go build` 会用占位 `.gitkeep` 启动并返回 503（设计如此，避免仓库提交构建产物）；
- `.gitignore` 同时忽略 `web/dist/`、`webdist/files/*`、`bin/`、`node_modules`。

## 4. 可复现性与环境

- clean checkout 构建步骤：`make build`（需网络装 pnpm 依赖）；
- 版本写入方式：`-ldflags "-X main.version=<VERSION>"`，`make build` 默认 `0.1.0-dev`；
- 离线限制：首次 `pnpm install` 需网络；Go 依赖在 `go.sum` 锁定；
- 已知构建陷阱（已写入 README/operator）：裸 `go build` 无前端、直接 `go run ./cmd/agent-groups` 同样无前端。

## 5. 运行与配置加载顺序

`cmd/agent-groups/main.go:runHub`：

1. `syscall.Umask(0o077)`（数据目录/文件私有）；
2. 解析 `--data-dir`/`--host`/`--port`；
3. 数据目录：flag > `$AG_HOME` > `~/.agent-groups` → `os.MkdirAll(0700)`；
4. `config.toml`：不存在则写默认（0600），存在则加载；未知字段警告；flag 覆盖 host/port；`config.Validate`；
5. `setupLogging`（slog JSON 到 stderr，级别来自 `[obs]`）;
6. autogit committer 创建 + 迁移前 checkpoint；
7. `sqlite.Open`（WAL/PRAGMA/迁移）；
8. `ensureBossToken`（首次生成并打印一次）；
9. runtime manager / docker runner / store / app.New / app.Start；
10. hub HTTP server 启动；打印监听地址、MCP endpoint、首次 token URL；
11. SIGINT/SIGTERM → HTTP shutdown → app.Shutdown → manager.Close → DB close。

## 6. 版本 / 迁移 / 升级

- DB：append-only 迁移（`internal/infra/sqlite/db.go` 的 `migrations`，v1 schema + v2 增量）；`PRAGMA user_version`；失败不推进版本；
- 升级前：autogit checkpoint `auto: pre-migration checkpoint` + DB `.bak`（临时文件，非备份功能）；
- 升级方式（当前）：停 hub → 替换二进制 → 启动；
- 回滚：旧二进制 + 文件型数据 `git checkout`；DB 无备份（ADR-0010）。

## 7. 交付缺口（已记录到 stage4 已知限制）

| 项 | 现状 | 影响 |
|---|---|---|
| 安装脚本 / 签名 / 公证 / 自动更新 | 未实现（D5/D6 对外前补） | 目前只能源码构建；macOS Gatekeeper 未处理 |
| CI（PR/main 门禁） | 无远端 CI | 门禁靠本地 `make test` + E2E |
| 跨平台产物 | 未做四平台交叉编译（D5 方案 A） | 当前仅本机构建 |
| 版本检查/CHANGELOG | 未实现 | 无升级提示 |
| `make build` 产物校验（checksum） | 无 | 发布前补 |

## 8. Review 关注点

1. `make build` 是否在 clean checkout 可复现（需确认 pnpm-lock 与 Node 版本约束）；
2. `webdist/files` 生成/清理与 `.gitignore` 是否可能把旧前端误打进二进制（`make web` 先删除再复制，需 review 其 shell 命令）；
3. 迁移 append-only 是否被遵守（`schema_v2.sql` 是否只加不改）；
4. 预览/开发模式与生产 SPA fallback 的行为差异（Vite 代理 vs hub 静态）；
5. 版本号只在链接期注入，`version` 子命令与 `/meta` 是否一致。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- 构建/嵌入链不变；`Makefile` 新增 `fmt-check`/`lint`/`web-check`/`check`（PR 门禁）/`e2e`（build + Playwright）；
- go.mod 新增 OTel 依赖（otel + otel/sdk/trace；无网络 exporter）；
- DB 迁移到 **v4**（v3：projects.repo_url/default_branch；v4：skills 仓库 + 8 个平台 seed）；迁移前会写 `hub.db.bak`（0600）并做 WAL checkpoint；
- 运行时新增 `obs/`（traces/metrics）、`logs/turns/`、`logs/{adapter,dsh}-<agent>.log`、`<data>/.lock`；
- 已知构建/环境注意：Docker Desktop 下数据目录须在共享路径（默认 `~/.agent-groups` 可以；`/tmp` 下 mount 会空）；`make build` 仍是唯一正确构建方式（裸 `go build` 无 SPA）。

## 9. 开发期工作流（2026-12-11）

生产构建链不变；新增一条与 `make build` 解耦的本地开发环：

| 入口 | 行为 |
|---|---|
| `make dev` → `scripts/dev.sh` | 并行起 Vite `127.0.0.1:5180`（HMR；`DEV_WEB_PORT` 可覆盖）与 hub `127.0.0.1:4517`；轮询 `cmd/`、`internal/**/*.go`（0.5s），变更后 `go build` 并重启 hub；构建失败保留旧进程 |
| `make dev-hub` | 只起 hub（同样热重载）；适合配合 `--web-dir` 或纯 API 调试 |
| `--web-dir <dir>` | hub 启动参数：静态 SPA 从磁盘目录读取（要求 `index.html`），默认仍读 `go:embed`；不改变生产二进制行为 |

- 开发数据目录 `.dev/data`（已 gitignore），与 `make run` 的 `./data` 隔离；
- `scripts/dev.sh` 不做 `pnpm build`/`make web`，前端由 Vite 提供，后端构建不再依赖前端产物；
- token 仍只在 hub 首次启动打印；开发界面 origin 是 5180（避开本机 5173 常见的占用），需把打印 URL 的端口换过去（sessionStorage 丢失则重置 `.dev/data`）；
- `make build` 每次都会重建前端，**不要**在 Go 热循环里用它；`make dev` 直接 `go build`。
