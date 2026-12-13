# 12 共享底座（非 domain 部分）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：config、token/auth、event bus、SQLite 引擎/迁移/事务、HTTP API 传输、MCP 传输、日志与观测、id
- 这些不属于任何一个业务 domain，被所有层共用；业务域自身的实现见 `domains/*`

## 1. config（`internal/platform/config`）

- `Config` 结构：`[server] host/port`、`[obs] enabled/log_level/retention_days/max_total_mb`、`[mcp] tool_timeout_ms`、`[autogit] enabled/debounce_ms`、`[onboarding] completed`（setup 完成/跳过标记）；`Default()`、`DefaultTOML`、`Load()`（缺字段用默认值、未知字段返回给调用方警告）、`Validate()`；
- 位置：`<data>/config.toml`（0600、进自动 git）；首次启动由 main 写入默认模板；
- 覆盖：`--host/--port` 只改内存配置不写回；`--data-dir` 决定配置文件位置；
- 设置页修改：`app.ChangeSettings`（`internal/app/admin.go`）合并 patch、原子写文件、返回 `restartRequired`；
- **review 关注**：`Load` 的未知字段处理、`Validate` 覆盖是否完整、写回时手工注释丢失（已记录为限制）。

## 2. token / auth（`internal/platform/token`、`internal/hub/server.go`）

- 生成：32 字节随机 + 前缀（boss `agb_` / agent `aga_`），只存 SHA-256 哈希；
- 表：`access_tokens(id, token_hash, kind, agent_id, created_at, revoked_at, rotated_from)`；
- 鉴权中间件：`hub.requireKind(kind, next)` → `Store.LookupToken(hash)` → 校验 kind；boss→`/api/v1/*`，agent→`POST /mcp`；`GET /api/v1/health` 公开；
- 首次 boss token：`main.ensureBossToken` 生成并**只打印一次**；轮换：`POST /api/v1/token/rotate`（`app.RotateBossToken` 撤销所有旧 boss token）；
- agent token：创建 leader 时生成，哈希入库、明文写 `<data>/agents/<id>/agent.json`（0600），启动时经 env `AG_AGENT_TOKEN` 注入 runtime；
- **review 关注**：token 比较是否常量时间、SSE 是否支持 header/`?token=`、轮换后旧 SSE 连接处理、丢失恢复缺失（Stage 5）。

## 3. event bus 与 SSE（`internal/platform/events`、`internal/hub/sse.go`）

- `Bus.Publish(typ, data)`: 分配单调 id、写入 ring（`DefaultBuffer=1024`）、广播给订阅者；
- `Bus.Subscribe(afterID)`: 回放 ring 中 `id > afterID` 的事件，再接收实时事件；
- `hub.handleEvents`: 读 `Last-Event-ID` 或 `?after=`，`text/event-stream`，15s `: ping`；帧：`id:\nevent: message\ndata: {type,ts,data}\n\n`；
- 已实现事件类型（`app.publish` 调用点）：`message.created`、`room.updated`、`room.closed`、`agent.status`、`todo.created`、`todo.updated`、`delivery.failed`；D3 列出的 `system.notice` 未实现；
- **review 关注**：慢订阅者/通道满时的丢弃或阻塞策略、ring 溢出时前端是否显式 resync、SSE 断线重连测试覆盖。

## 4. SQLite 引擎 / 迁移 / 事务（`internal/infra/sqlite`）

- `Open`: DSN PRAGMA（`journal_mode=WAL`、`synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=5000`）、`SetMaxOpenConns(4)`；
- 迁移：`migrations` 列表 append-only（v1=`schema_v1.sql` 27 表+FTS5；v2=`schema_v2.sql` 增量）、事务内执行、`PRAGMA user_version`；
- `Store` 实现 `ports.Queries/ports.Store`，按域拆文件：`agents_rooms.go` / `todos_delivery.go` / `work_acceptance.go` / `m4.go`；`WithTx(ctx, fn)` 提供跨 query 事务；
- 启动恢复：`RecoverAsyncState` 把 building 镜像标 failed、running exec 标 unknown；
- **review 关注**：迁移脚本是否只加不改、FTS5 依赖（modernc 默认含 FTS5）、`busy_timeout` 与并发写、`WithTx` 使用是否覆盖所有多写、`outbox` 表未使用（设计遗留）。

## 5. HTTP API 传输（`internal/hub`）

- 路由在 `hub/server.go:Handler()`：`GET /api/v1/health`（公开）、`/api/v1/meta`、agents（list/create/get/start/stop/PATCH config）、rooms（list/get/messages GET+POST/close）、events、todos、projects/requirements/tasks/knowledge/boards、settings GET+PATCH、token/rotate、autogit/status——全部 boss token；
- 处理函数在 `hub/handlers.go`：解析参数 → 调 `app.<UseCase>` → `writeOK`/`writeError`；
- 统一信封 `{ok:true,data}` / `{ok:false,error:{code,message,hint?,retryable?}}`；错误码→HTTP 映射在 `writeError`；
- 静态 SPA 在 `hub/static.go`（见 11）；`/mcp` 是独立入口（见 §6）；
- **review 关注**：参数校验是否都在 handler、错误码/状态码映射、是否所有写接口都有 `clientRequestId` 支持（目前只有消息类有）、CORS/Origin 校验是否实现（当前未见）。

## 6. MCP 传输（`internal/hub/mcp.go`）

- `POST /mcp`：`requireAgent` 中间件 + handler 内 identity 再校验；
- 方法：`initialize`（设置 `Mcp-Session-Id` header，但后续请求不校验 session）、`tools/list`、`tools/call`、`notifications/initialized|cancelled`；未知方法 JSON-RPC -32601；
- `tools/call` → `app.CallTool(agentID, name, args)` → 结果 `{"content":[{"type":"text","text":<json>}],"isError":<protocol>}`；`isError=true` 仅协议级失败；
- **review 关注**：session 未绑定、无 30s 超时、无 QPS、无协议版本协商校验（initialize 回显请求版本）、大输出 tmp 机制（在 app.CallTool，非此处）。

## 7. 日志与观测（现状）

- `main.setupLogging`：slog JSON 到 **stderr**，级别来自 `[obs].log_level`；
- `/api/v1/meta`：version、db_schema_version、data_dir、log_dir、logs{hub,turns}、runtime 检测结果；
- 异步容器日志：`<data>/logs/images|execs/<id>.log`（由 `app.writeAsyncLog` 写）；
- **D5 设计的 OTel trace/metrics/turn 记录尚未实现**；`logs/turns` 只是 meta 里的约定路径，当前没有写入者（偏差已记入 10 §7/ stage4 限制）；
- **review 关注**：日志是否含敏感信息（token/密钥）、错误日志是否可操作、后续补 OTel 的接入点（app/tool/runtime 处）。

## 8. id（`internal/platform/id`）

- `id.New(prefix)` = `prefix_<UTC时间>_<4字节hex>`；用于 msg/room/agent/todo/...；
- **review 关注**：碰撞概率（按时间+随机，本地单机可接受）、是否所有主键都用它、排序依赖（不要依赖 id 排序，seq 另有字段）。

## 9. 审查小结

| 项 | 结论 |
|---|---|
| 配置 | 单一来源清晰；写回丢注释是已知限制 |
| 鉴权 | token-only 实现完整；SSE/轮换/丢失恢复需关注 |
| 事件 | ring 回放实现简单；慢订阅者与 system.notice 缺失 |
| 存储 | 迁移 append-only、WAL 合理；outbox 未用、单实例锁缺失 |
| 传输 | HTTP/MCP 骨架完整；session/超时/限流/Origin 校验未实现 |
| 观测 | 仅结构化日志；OTel/turn 记录未落地 |

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- **config**：新增 `[delivery] window_ms/batch_limit/retry_max/retry_backoff_ms`、`[tmp] retention_days/max_per_agent_mb`，并接线到 app；
- **token/auth**：撤销 token 返回 `TOKEN_REVOKED`；Origin/Host 校验（loopback/config host，跨源 403）；
- **event bus/SSE**：Last-Event-ID 过旧/未知时返回合成 `system.notice{reason:"resync"}`（无 id），前端 REST 补拉；
- **SQLite**：v4 迁移（v3 projects.repo_url/default_branch；v4 skills 仓库 + seed）；迁移前 `.bak`；`agent_config_audits` 查询/回滚；skills CRUD 审计；
- **MCP**：sync 工具 30s 超时、每 agent 10 QPS、`Mcp-Session-Id` 绑定校验；工具输出 tmp 契约不变；
- **观测**：`platform/obs`（OTel JSONL exporter、turn 记录、metrics）、`logs/hub.log` rotating + 脱敏、`/meta.obs` 路径；
- **锁**：`platform/lock` flock 单实例（二次启动 actionable error）；
- **日志路径**：runtime 日志改为 `logs/adapter-<agentId>.log` / `logs/dsh-<agentId>.log`（agentDir 仅保留 pid/ready/prompt/config）。
