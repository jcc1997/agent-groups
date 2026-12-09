# M0 工程底座

- 日期：2026-12-09
- 目标：让 hub 以单二进制跑起来，并把后续里程碑依赖的底座（配置/迁移/鉴权/MCP 端点）落好。

## 交付

| 项 | 实现 |
|---|---|
| Go 工程骨架 | `cmd/agent-groups`（hub/adapter/version）；`internal/{hub,infra,platform}`；`Makefile` |
| `config.toml` | 首次启动生成（0600）；`internal/platform/config` 负责加载/默认值/校验/未知字段警告；`--data-dir`/`--host`/`--port` 只做覆盖 |
| SQLite 迁移 | `internal/infra/sqlite`：WAL + PRAGMA；append-only 迁移；`user_version`；DDL 来自 D4（27 张普通表 + FTS5，`schema_v1.sql` 从 D4 提取，D4 v0.7 修订 `access_tokens.kind/agent_id`） |
| 鉴权 | boss token / agent token 分离（SHA-256 哈希入库，1 对 1 绑定）；首次启动生成 boss token 且只打印一次；数据目录/文件按 0700/0600（umask 077） |
| HTTP API | `GET /api/v1/health`（公开 liveness）、`GET /api/v1/meta`（boss token） |
| MCP endpoint | `POST /mcp`（agent token，JSON 响应）：`initialize` / `tools/list`（空）/ `tools/call`（TOOL_NOT_FOUND）/ `notifications/initialized` |
| 日志 | slog JSON 输出，级别来自 `config.toml` |

## 验证

```bash
make build && make test
./bin/agent-groups hub --data-dir /tmp/ag-test --port 45991
```

实测（2026-12-09）：

- 首次启动：生成 `config.toml`、迁移到 `user_version=1`、打印带 boss token 的 URL；
- `GET /api/v1/health` → 200；`GET /api/v1/meta` 无 token → 401，boss token → 200（`db_schema_version=1`）；
- `POST /mcp` 用 boss token → 403（拒绝 boss token 走 MCP）；agent token 的 `initialize/tools/list` 在单元测试覆盖；
- 数据目录文件 0600 / 目录 0700。

## 未做（留给 M1）

- runtime 检测（`/meta` 的 `runtimes` 目前为空）；
- agents 领域 + leader 创建/启动；
- DSH Host 插件控制面（投递/steer/事件/session）；
- 工具面（`room_*`、卡片消息等，M2 起）；
- SSE `/api/v1/events`（M2）；
- CI 配置（等远端仓库确定后接入 PR/main 门禁）。
