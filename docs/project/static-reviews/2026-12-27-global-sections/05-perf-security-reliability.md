# 05 性能·安全·可靠性静态 review

基线：`ce38abc4`（issue/10-integration）。本文只做静态分析，未执行攻击、未改基线代码、未运行 `make verify` / E2E。

## 覆盖范围与方法

- **范围**：`cmd/agent-groups`、`internal/{hub,app,infra,node,nodewire,platform,runtime,domain}`、`web/src`（SSE / API / Markdown / Composer / 图片缓存 / PWA）、`deploy/`、`scripts/deploy.sh`、`scripts/` 下部署与预览脚本、SQLite schema 与查询、`config` 默认值。
- **方法**：沿数据与信任边界静态追踪，重点看横切风险而非普通功能缺陷，和 03/04 的纯功能 bug、已知 H-18（回合恢复）/H-19（token 观测，已修）区分：
  - 入口鉴权与连接器：Boss token、agent token、node token、join token、MCP endpoint、Node WebSocket、SSE、静态文件、图片池；
  - 外部面：监听地址、反代/Caddy、systemd、部署脚本、preview 容器、auto-git、文件权限；
  - 数据面：SQLite 连接参数/索引/事务/增长、FTS 重建、事件总线、delivery 队列、node broker、内存映射、文件落盘、日志与 trace；
  - 资源面：请求体上限、帧上限、图片配额、gzip/压缩、浏览器内存与长列表；
  - 运维面：备份/恢复、schema 拒绝/升级、优雅关闭、自更新、崩溃一致性。
- **不包含**：依赖供应链审计（Go/npm 版本 CVE 扫描）、真实公网渗透、压测数据、OS 内核/SSH 加固、真实 Claude/Codex 运行时的进程级行为。

## 发现清单

### SEC-1（P1）官方部署以 root 运行 Hub、本地 Node 和所有 Agent runtime

- **证据**：`deploy/agent-groups-hub.service:8-13`（`User=root`、`Group=root`、`HOME=/root`、`AG_NODE_WORKSPACE_ROOT=/var/lib/agent-groups/workspaces`）；`cmd/agent-groups/localnode.go:64-66` 由 Hub 进程派生子进程 `agent-groups node run`，OS 用户与 Hub 相同；`internal/runtime/adapters/claude/claude.go:627-643`、`codex/codex.go:515-538`、`opencode/opencode.go:844-869`、`pi/pi.go:445-467` 在 Node 进程内再派生真实 agent CLI；`SECURITY.md` 明确 leader/niuma 默认 `danger-full-access`。
- **触发/影响**：官方部署单元与 `scripts/deploy.sh` 默认 root SSH/root 服务。Node 是 Hub 子进程、agent CLI 是 Node 子进程，因此 agent 的 shell 命令、prompt injection 或任意工具调用都以 root 身份执行，可读写 `/root/.ssh`、系统文件、其他用户数据，Host 级 bypass 的爆炸半径从“用户数据”扩大到“整台主机”。`HOME=/root` 还会让 runtime 回退读取 root 的全局凭据目录。
- **建议**：拆出专用非 root 用户（至少 `agent-groups` 运行 Hub/Node，且把数据目录、Node 数据目录、workspace 归其所有；Node 与 Hub 可再分用户）；systemd 用 `User=` / `ProtectSystem` / `NoNewPrivileges` / `PrivateTmp` 等基础加固；不要在 root 的 `HOME` 下运行 runtime；部署脚本不要默认 `root@`。如果产品决策确实是 root，需要在 `SECURITY.md` 明确写出风险与限制。
- **Confidence**：high（服务单元与进程派生链直接可见）。

### SEC-2（P1）Boss token 进入 URL query：SSE 每次连接都带 `?token=`，且服务端所有路由都接受 query token

- **证据**：`web/src/api/sse.ts:127-136` 同时设置 `Authorization` 头并在 query 里追加 `params.set('token', authToken.value)`；`internal/hub/server.go:270-282` `bearerToken()` 在无 `Authorization` 时回退 `r.URL.Query().Get("token")`，该中间件覆盖 Boss API、图片下载、节点分发与 SSE 全部路由；`SECURITY.md` 要求外部访问时不要记录 `Authorization` 头、token 不进日志；`deploy/preview/preview.sh:296-299` 还把含 token 的截图/状态保存到远端 `state/*.env`。
- **触发/影响**：只要 Boss 打开 Web UI，SSE 重连（网络抖动、代理重启、标签页唤醒）就会把长期有效的 Boss token 放进请求行。Caddy/Nginx/CDN/Sentry/浏览器网络导出/企业代理一旦记录 URL，就会以明文形式落盘；query 也更容易通过复制 URL、日志快照扩散。服务端还允许 `POST` 等写接口使用 `?token=`，任何意外的 URL 日志都会变成完整 Boss 凭据。SSE 已经用 `fetch` + `Authorization: Bearer`，无需 query token。
- **建议**：客户端 SSE 去掉 `token` query（保留 `Authorization` 头）；服务端 `bearerToken()` 只从 `Authorization` 读 token（如确需兼容，仅对 `GET /api/v1/events` 单独接受一次性短时 ticket，不接受长期 Boss token）；访问日志配置避免记录 query/Authorization，并在文档中重申。预览链接的 token 属于一次性实例，可保留但收紧 `state` 文件权限（0600）。
- **Confidence**：high。

### SEC-3（P1）auto-git 把 `obs/traces.jsonl`、`obs/metrics.jsonl` 和 `node-dist` 二进制提交进数据目录 git

- **证据**：`internal/infra/autogit/autogit.go:25-39` 的 `.gitignore` 只有 `logs/`、`workspaces/`、`/agents/`、`tmp/`、`cache/`、`/images/`，没有 `obs/` 和 `node-dist/`；`internal/infra/autogit/autogit.go:275-283` 每次 debounce 提交执行 `git add -A`；`internal/platform/obs/tracer.go:48` 把 trace 写到 `<data>/obs/traces.jsonl`；`internal/app/metrics.go` 写 `<data>/obs/metrics.jsonl`；`scripts/deploy.sh:105-123` 把 node 二进制发布到 `<DATA_DIR>/node-dist/<version>/`。`docs/architecture.md:104` 明确写着“DB/logs/tmp/agents token 文件/obs 不进 git”。
- **触发/影响**：任意一次触发 auto-git（知识库写入、issue 更新等）都会把持续增长的 `obs/traces.jsonl`、`metrics.jsonl` 以及 `node-dist` 下的平台二进制 stage 进数据目录 git。结果：(1) 仓库体积随 trace 和二进制反复膨胀，本地 `.git` 与部署前 tar 备份都被拖大；(2) 运行时 trace/运维元数据进入 git 历史，违背文档承诺，且无清理路径；(3) 修复 `.gitignore` 只影响新仓库，已有仓需要迁移。
- **建议**：在 `ignoreFile` 增加 `/obs/`、`/node-dist/`（必要时 `*.tmp`、`*.partial`）；`repairGitignore` 同步修复已有仓库；增加 auto-git 测试断言 obs/node-dist 文件永不进入提交；部署脚本把 node-dist 放到数据目录之外（如 `/opt/agent-groups/node-dist`）或明确排除。
- **Confidence**：high（文件路径与 ignore 列表直接对照）。

### SEC-4（P2）缺少安全响应头/CSP；长期 Boss token 存 localStorage，页面仍有两处 `innerHTML` 注入面

- **证据**：`web/src/components/ui/MarkdownView.vue:75` 使用 `v-html`（底层 `web/src/lib/markdown.ts` 已 `html:false` + `validateLink` 白名单，基本安全）；`web/src/lib/enhanceMarkdown.ts:155` 将 mermaid 返回的 SVG 赋给 `diagram.innerHTML`（`securityLevel: 'strict'`）；`web/src/components/ui/Composer.vue:350,363` 将 `props.modelValue`（来自 localStorage 草稿中的 `html`，`web/src/lib/drafts.ts`）直接赋给 `editor.innerHTML`；`web/src/api/auth.ts:15-20` Boss token 长期存于 `localStorage`；`internal/hub/static.go:47-85` 与 `deploy/Caddyfile` 未设置 CSP、`X-Content-Type-Options`、`Referrer-Policy`、`frame-ancestors`。
- **触发/影响**：Boss token 一旦被 XSS/恶意浏览器扩展窃取即为全权限（可创建 `danger-full-access` agent → 结合 SEC-1 可拿下主机）。当前 Markdown 渲染和 Composer 粘贴（`Composer.vue:522-560` 把粘贴内容转成纯文本）已做过防护，但草稿 `html` 无白名单校验直接回灌 `innerHTML`，mermaid 版本、SVG 清洗和浏览器解析差异依赖第三方库；缺少 CSP/nosniff/Referrer-Policy 使纵深防御不足。
- **建议**：Hub 静态响应与 Caddy 统一加安全头（严格 CSP、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`frame-ancestors 'none'`）；Composer 草稿不把不可信 HTML 直接 `innerHTML`，改为解析白名单节点或重建成纯文本/受控 token DOM；mermaid 输出先经 DOMPurify 或仅允许 SVG 白名单元素；考虑把长期 token 改为短期 session + 可撤销 refresh。
- **Confidence**：medium（Markdown/粘贴路径本身已有防护，风险来自信任边界与纵深防御）。

### SEC-5（P2）MCP `initialize` 每次分配 session 且永不清理，session 绑定可被省略

- **证据**：`internal/hub/mcp.go:53-62` 每次 `initialize` 调用 `s.newMCPSession(ident.AgentID)`；`internal/hub/server.go:374-379` 只做 `s.sessions[sessionID] = agentID`，没有上限、TTL 或删除逻辑；`internal/hub/mcp.go:45-50` 非 initialize 时 `checkMCPSession` 仅在请求带 `Mcp-Session-Id` 时校验，缺失即放行（`server.go:382-397`）；`initialize` / `tools/list` 不经过 `CallTool` 的 per-agent QPS 限制（`internal/app/tools.go:136-153`）。
- **触发/影响**：持有任意 agent token 的进程（或失控 agent 循环）可无限调用 `initialize`/`tools/list`，`s.sessions` 无界增长占用内存（DoS），且 1MB 请求体可反复分配；session 校验可选，意味着它并不提供实际安全边界，却仍暴露内存开销。
- **建议**：给 `sessions` 加 LRU/TTL + 每 agent 上限，或在 `initialize` 复用/覆盖同 agent session；对 `initialize`、`tools/list` 也应用限流/并发上限；如果 session 不打算强制绑定，干脆移除内存表或明确其仅作协议兼容。
- **Confidence**：high。

### SEC-6（P3，观察）`token.Generate` 忽略 `crypto/rand.Read` 错误

- **证据**：`internal/platform/token/token.go:37-40`：`_, _ = rand.Read(buf)`，随后把可能全零的 `buf` 当成 token。
- **触发/影响**：`crypto/rand` 失败概率极低，但失败时 Boss/agent/node/join token 会退化为固定全零内容，导致凭据可预测。属于防御性编码问题。
- **建议**：检查 `rand.Read` 错误并返回 error（或 panic 拒绝启动/签发）；生成长度不足时补读或失败。
- **Confidence**：high（代码事实；触发概率低）。

### SEC-7（P3，观察）HTTP Server 只设 `ReadHeaderTimeout`，缺少 body 读超时/空闲超时

- **证据**：`cmd/agent-groups/main.go:219-223` 只设置 `ReadHeaderTimeout: 10s`，未设置 `ReadTimeout`/`IdleTimeout`（SSE 需要较长写时间，可单独用 `ResponseController` 处理，不能直接设 `WriteTimeout`）；公开的 `POST /api/v1/nodes/join`（`internal/hub/server.go:90`，无鉴权中间件）会在校验 join token 前用 `decodeJSON` 读取最多 1MB body（`internal/hub/server.go:436-446`）。
- **触发/影响**：未鉴权的 join 端点可被慢速/半开连接占住连接和 goroutine（Caddy 默认不设请求体超时）；本地安装威胁较低，公网部署需注意。
- **建议**：为非流式请求设置合理的 `ReadTimeout`/`IdleTimeout`，或对请求体读取用 `http.TimeoutHandler`/连接级超时；`/nodes/join` 增加限流；SSE 路由使用独立 server 或 `http.ResponseController` 延长写超时。
- **Confidence**：medium（实际暴露面取决于反代与网络）。

### REL-1（P1）优雅关闭路径失效：SSE 阻塞 10s 预算，本地 Node/runtime 被 SIGKILL 成孤儿进程

- **证据**：`cmd/agent-groups/main.go:209` 用 `signal.NotifyContext` 创建 `ctx`，`main.go:229-232` 把同一个 `ctx` 传给 `startLocalNode`；`cmd/agent-groups/localnode.go:64` 用 `exec.CommandContext(ctx, ...)` 启动 Node，Go 在 `ctx` 取消时会 `Process.Kill()`（SIGKILL），且 `localnode.go:94-97` defer 里再次 `cmd.Process.Kill()`；`cmd/agent-groups/node.go:146-158` 的 SIGTERM handler 与 `exec.Close()` 因此无法执行；`internal/runtime/adapters/claude/claude.go:642` / `opencode/opencode.go:855` / `pi/pi.go:460` 给 agent CLI 设置了 `Setpgid: true`，但没有 `Pdeathsig`，Node 被强杀后 agent 进程组成为孤儿继续运行（`codex/codex.go:515-538` 连 `Setpgid` 都没有）；`cmd/agent-groups/main.go:245-251` 先 `httpSrv.Shutdown(10s)`，SSE handler（`internal/hub/sse.go:138-170`）只在 `r.Context().Done()` 或连接断开时返回，活跃 SSE 会一直阻塞到超时，之后共用同一个已过期的 `shutdownCtx` 调用 `application.Shutdown`；`internal/app/delivery.go:61-71` 的 `dispatcher.stop()` 直接清空尚未 flush 的批次。
- **触发/影响**：官方说明 Boss 通过长期打开的 UI 使用 Hub，部署/重启/`systemctl restart` 时极大概率有 SSE 在连。现象：(1) 每次重启都等满 10s 后被强杀；(2) `application.Shutdown` 拿不到剩余时间，后台循环/DB 关闭不等完成；(3) 本地 Node 被 SIGKILL，正在运行的 agent CLI 进程成为孤儿（可能继续占端口/写 workspace/持有锁），未完成的回合丢失且 H-18 不会自动续跑；(4) 1s 合并窗口内已落库但未生成 delivery row 的消息批次被丢弃，只能靠下一次消息触发。
- **建议**：把 SSE 连接纳入可取消的 server base context，shutdown 时先广播结束 SSE 再等待；为 HTTP shutdown 与 app shutdown 分配独立、充足的时间预算；不要用信号 `ctx` 作为子进程 `CommandContext`，改由 `os.Interrupt`/SIGTERM 显式优雅停止 Node 并等待（如 5-10s），必要时对 Node 加 `Pdeathsig`/进程组清理；`dispatcher.stop()` 前把排队批次持久化为 pending delivery 或等待窗口 flush；`TimeoutStopSec` 与内部超时对齐。
- **Confidence**：high（代码路径与 Go 标准库行为明确）。

### REL-2（P1）部署备份与回滚不可靠：活库 tar、包含整个 workspaces/node-dist/images、schema 升级后回滚必然启动失败

- **证据**：`scripts/deploy.sh:35` 在旧 Hub 仍在运行时直接 `tar -czf /var/backups/agent-groups/data-<STAMP>.tgz` 整个 `DATA_DIR`（包含 `hub.db` 与 `hub.db-wal`/`-shm`，无 SQLite backup API，也没有停服务/`VACUUM INTO`）；同一 tar 会打包 `deploy/agent-groups-hub.service:12` 指定的 `AG_NODE_WORKSPACE_ROOT=/var/lib/agent-groups/workspaces`（agent 的全部工作区/依赖/构建产物）、`images/` 和 `node-dist/` 二进制，同机仅保留 10 份；`scripts/deploy.sh:68-76` 健康检查失败时只回滚 `current` 符号链接并 `systemctl restart`，不恢复数据快照；`internal/infra/sqlite/version.go:108-110` 与 `db.go:143-148` 在新版本应用了 migration 后，旧二进制遇到 `schema vN > supported` 会直接拒绝启动；`docs/architecture.md:36,104` 也说明 DB 不在 auto-git、没有备份功能。
- **触发/影响**：
  1. **回滚死锁**：只要新 release 追加了 `migrations`（v101+），部署后若健康检查失败或上线后发现严重问题，脚本回滚到旧二进制但旧二进制拒绝打开已被升级的 DB，服务起不来；必须人工找到 tar 手动解压恢复，且恢复期间可能有新写入。
  2. **备份可能不可用**：对正在写入的 WAL 数据库做普通 tar 不是原子快照，`hub.db` 与 `hub.db-wal` 可能来自不同时间点，恢复后可能损坏或丢事务（`synchronous=NORMAL` 下断电/崩溃还可能丢最近已提交事务）。
  3. **备份体积/磁盘风险**：workspaces + node 二进制 + 图片 + obs 全部进入每次部署的 tar，保留 10 份且与数据同盘，部署脚本 `set -e` 下 tar 失败会直接中断发布；大工作区还会拉长部署窗口。
- **建议**：用 SQLite 在线备份 API（`VACUUM INTO` / `sqlite3 .backup`）在停写或一致读事务下生成 `hub.db` 快照，并单独备份 `config.toml`、`knowledge/`、`projects/` 等文件型数据；备份排除 `workspaces/`、`node-dist/`、`obs/`、`images/`（或单独按需备份）；回滚策略与 migration 策略绑定（expand/contract、双写或明确回滚时自动恢复快照并验证）；把备份/恢复流程做成可测试脚本，定期做恢复演练；部署期间先停服务或短暂冻结写入，避免活 tar。
- **Confidence**：high。

### REL-3（P1）日志/trace 无界增长且 `obs.enabled=false` 仍写 trace；每请求同步打开/关闭 trace 文件

- **证据**：`cmd/agent-groups/main.go:168-177` 无论 `cfg.Obs.Enabled` 是否为 false 都无条件 `obs.NewTracer(dataDir)`；`internal/platform/obs/tracer.go:46-56` 使用 `AlwaysSample` + `SimpleSpanProcessor`；`tracer.go:163-193` 每次导出都 `os.OpenFile(... O_APPEND)`、写入、关闭；`internal/hub/server.go:484-500` 每个 HTTP 请求（含静态资源/SSE 握手）都创建 span；`internal/app/maintenance.go:51-53,128-146` 的 `cleanFilesByAge` 只按 `ModTime` 删除 7 天前的文件，而 `obs/traces.jsonl`、`obs/metrics.jsonl` 持续被 append，mtime 永远新鲜，永远不会被删；`internal/platform/obs/records.go:29-50` 写 `logs/turns/<agent>/<date>.jsonl`，但维护循环只扫描 `tmp/` 与 `obs/`，从不清理 turns；`cmd/agent-groups/localnode.go:51-58` 把 Node stdout/stderr 追加写入 `logs/node.log`，无轮转；`deploy/preview/entrypoint.sh:16-30` 特意设 `obs.enabled=false`“avoid observability churn”，但 tracer 仍会在预览实例内写 `obs/traces.jsonl`。
- **触发/影响**：长时间运行的实例上 `obs/traces.jsonl`、`metrics.jsonl`、`logs/turns/**`、`logs/node.log` 无限增长，最终打满磁盘导致 SQLite 写入/日志/上传全部失败；同时每个请求/工具调用/回合结束都在请求线程里同步 open+write+close 一个全局锁保护的文件，延迟随并发和文件系统变慢放大，且并发 span 在 `jsonLineExporter.mu` 串行化。预览实例也违背“quiet”配置。
- **建议**：让 tracer 遵循 `cfg.Obs.Enabled`（或独立配置）；改为 `BatchSpanProcessor` 或常驻文件句柄 + 按大小轮转与总量上限；为 `obs/`、`logs/turns/`、`logs/node.log` 增加统一的按大小/天数/总容量清理（参考 `RotatingWriter`）；`logs/turns` 按日期删除；`maintenance.go` 不要只依赖 mtime 判断活跃文件，需看文件增长上限。
- **Confidence**：high。

### REL-4（P2）Node 自更新没有备份与回滚/健康检查，坏版本会把远程 Node 变砖

- **证据**：`internal/node/update.go:150-166` 下载校验后直接 `os.Rename(tmp, exePath)` 覆盖正在运行的可执行文件，没有保留 `.prev`；`update.go:118-125` 随后 `syscall.Exec` 原地替换进程；没有任何“新二进制启动失败/无法重连后自动回滚”的机制；Hub 侧只在 Node 连不上后标记 offline（Node 无法再接收 `node.update`）。
- **触发/影响**：被更新的 Node 如果在新版本上启动崩溃、缺少运行库、配置不兼容或网络握手失败，Node 会离线且失去远程修复能力，只能人工上机恢复；对多台远程节点是运维单点风险。当前只校验 sha256/size（防下载损坏），不校验运行可用性。
- **建议**：安装前把旧二进制保留为 `.prev`（或版本目录 + 符号链接）；启动时由 launcher/systemd 健康检查（例如 N 秒内未能连上 Hub/心跳成功则自动切回旧版本）；至少提供 `ag node update --rollback` / 文档化恢复路径；Hub 侧保留上次版本 artifact 便于回退。
- **Confidence**：high（代码路径）；触发取决于新版本质量。

### REL-5（P2）Node → Hub 运行时事件在队满时被静默丢弃（含 `turn.finished`/`fatal`）

- **证据**：`internal/app/node_broker.go:45`、`118-119` 创建固定 512 缓冲的 `events` channel；`node_broker.go:741-745` `select { case b.events <- ev: default: log.Warn("node runtime event dropped ...") }`；消费者 `internal/app/runtime_events.go:15-31` 单 goroutine 串行 `handleRuntimeEvent`，内部做多次同步 DB 读写/恢复/审计（`runtime_events.go:41-79`）；`turn.text` 等流式事件与 `turn.finished`/`fatal` 共用同一队列。
- **触发/影响**：大批量 tool 输出/流式文本事件、SQLite 写锁等待（5s busy timeout）或 token usage 写库变慢时，512 队列可被打满，被丢弃的不只是可丢的 `turn.text`，还包括 `turn.finished`、`fatal`、`ready` 等状态迁移事件。后果：Agent 状态/回合结束、token 用量累计、delivery pending-drain 唤醒、错误恢复都可能丢失，表现为 UI 卡在 running、账目少记、待发 delivery 不重试。相比 SSE 的慢消费者可 REST resync，这里没有补偿机制（snapshot 只带进程/seq 摘要，不补事件）。
- **建议**：把控制类事件（ready/turn.started/turn.finished/fatal/status）与流式事件（turn.text）分流或为关键事件提供持久/重试队列；对 `turn.text` 做合并限流；队列满时对关键事件阻塞（带背压）或持久化并在重连后重放；Hub 能检测丢失并主动请求 Node resync。
- **Confidence**：medium-high（机制确定，触发依赖负载与 DB 延迟）。

### PERF-1（P2）`hub_search` 聊天搜索全量扫描所有可见房间，逐条消息做可见性/作者查询并累积全部命中

- **证据**：`internal/app/hub_search.go:193-242` 对每个可见房间按 500 条分页扫完整历史；`hub_search.go:205` 每条消息调用 `readVisibleForAgent`；office 房间中该函数每条消息调用 `loadOfficeMemberRoles`（`internal/app/office_routing.go:350-365` → `office_routing.go:19-37` 每次查 `RoomAgentMembers`），`officeMessageAddressedToRole` 还可能逐条查 `IsThreadFollower`（`office_routing.go:75-136`）；`hub_search.go:213` 在 Go 里做逐 rune 线性匹配；`hub_search.go:217` 每个命中调用 `messageAuthorNameRole` → `GetAgent` 查询（`internal/app/rooms.go:32-45`）；`hub_search.go:218-230` 在房间内命中数不封顶，全部 append 到 `out` 后才在 `hub_search.go:237-240` 截断；文档搜索 `hub_search.go:355-392` 对每个项目做 FTS 查询，并对 boss/own-agent 自由文档走全树 `filepath.WalkDir` + 逐文件读取/`ToLower`（`internal/infra/files/docs.go:432-503`）。
- **触发/影响**：随着消息/文档历史增长，单次 `hub_search` 的耗时与 DB 查询次数线性增长（office 房间是 O(消息数) 次 DB 查询），且会一次拉出整房间命中到内存；MCP 每 agent 允许 10 QPS、工具超时 30s，agent 可以反复触发，竞争 SQLite 连接池（4 连接）并拖慢 SSE/投递。
- **建议**：为消息建立 FTS5（或倒排）索引并把可见性/权限过滤下推到 SQL，按命中上限早停；房间角色和 thread follower 在请求内一次性缓存；作者信息批量查询或消息表冗余 author display/role；文档自由根建索引或至少限制遍历文件数/字节数并缓存；时间/字节预算内返回部分结果。
- **Confidence**：high。

### PERF-2（P2）Agent/Room 列表接口 N+1 与全量未读扫描，消息/卡片装饰逐条查库

- **证据**：`internal/app/agents.go:223-231` `ListAgents` 对每个 agent 调用 `decorateAgent`；`internal/app/agent_view.go:295-356` 每个 agent 依次做 CurrentSite、roomForAgent、LatestMessage、`DecorateMessageForAgent`、currentTaskFor、`effectiveConfigFor` 等多组查询；对 Niuma，`agent_view.go:317-320` 调用 `unreadCountForAgent`：`internal/app/office_routing.go:372-407` 从游标开始按 500 条分页遍历**所有**未读消息，每条 `messageUnreadForAgent` → `readVisibleForAgent`（office 房间每条再查一次成员角色）并可能逐条 `IsThreadFollower`；`internal/app/admin.go:325-347` `BossRooms` 每个房间调用 `roomSummaryView`（`internal/app/rooms.go:76-94`）执行 LatestSeq/LatestMessage/RoomMembers/作者 GetAgent/bossUnreadCount 约 5 条查询；`internal/app/rooms.go:281` 返回消息前 `DecorateMessages` 对每条请求/裁决消息再做 `GetRequestDecision`/`GetMessage`/`GetAgent`（`internal/app/cards.go:36-40`、`internal/app/request_decisions.go:723-773`）。
- **触发/影响**：团队规模/消息历史增长后，`GET /api/v1/agents`、`GET /api/v1/rooms`（UI 刷新/SSE 事件后常用）会变成 N×M 次查询；一个长期未读的 office 房间会让每次 agent 列表请求都遍历数千条消息并对每条发 DB 查询，延迟和 SQLite 争用明显，且 UI 轮询/刷新会放大。
- **建议**：未读数下沉为 SQL 聚合或游标增量计数（对 office 路由先算一次房间成员角色、按规则过滤后再计数），避免在应用层逐条消息查询；为列表接口提供批量加载（IN 查询/预加载 agent、room、config、request_decisions 映射）；消息装饰所需决策状态按消息 ID 批量查询；必要时缓存或分页/按需返回字段。
- **Confidence**：high。

### PERF-3（P2）事件总线按条数而非字节数保留完整消息载荷，SSE 订阅缓冲放大内存；每个订阅者每条事件查库

- **证据**：`internal/platform/events/bus.go:40-65` `Publish` 将完整 JSON payload 存入 1024 条 ring，同时拷贝给每个订阅者的 128 缓冲 channel（`internal/hub/sse.go:113` `bus.Subscribe(after, 128)`），不做字节上限/载荷裁剪；`internal/app/rooms.go:528`、`internal/app/tools.go:846` 等把完整 `message.created`（单批最多 10 条 × 单条文本上限 16KB，`internal/domain/rooms/rooms.go:18,209`，另有卡片/图片引用等）发布到总线；`internal/hub/sse.go:120,145` 对每个连接、每条事件调用 `BossEventVisible`，后者在 `internal/app/admin.go:363-389` 发 `RoomVisibleToBoss` 查询（`GetRoom`）；SSE 连接数没有上限/拒绝策略。
- **触发/影响**：Agent 连续发送大消息批次即可在 ring 保留约数十至上百 MB 的 JSON（1024 × 单条事件可达约 160KB），每个打开的 Boss 标签页再持有一份 128 条缓冲，内存放大明显；多标签页 + 慢客户端还增加 GC 压力。每个标签页每条事件一次 SQLite 查询， broadcasts 放大 DB 负载。
- **建议**：ring 与订阅 channel 改用字节预算（或只存事件 ID + 小元数据，大 payload 由客户端按需 REST 拉取）；限制 SSE 连接数/每连接缓冲；把房间可见性判断提前到发布侧或按事件缓存，不要在每订阅者循环里查 DB；大消息事件可只发摘要 + `messageId`。
- **Confidence**：high（代码机制）；实际峰值取决于消息大小与并发。

### PERF-4（P2）`audit_log` 缺少 `target` 索引且全库审计/历史表无保留策略

- **证据**：`internal/infra/sqlite/schema.sql:281-293` 仅建 `idx_audit_actor ON audit_log(actor_id, created_at)`；`internal/infra/sqlite/m7.go:81-86` 按 `actor_id='system' AND action=? AND target=? AND created_at>=?` 计数；`m7.go:91-113` `ListAuditEntriesByTargets` 按 `WHERE target IN (...) ORDER BY id DESC LIMIT ?` 查询，没有 `target` 索引；`internal/app/maintenance.go` 只清理文件系统 tmp/obs，不裁剪 `audit_log`、`messages`、`deliveries`、`notices`、`agent_error_events`、`outbox`（且 `outbox` schema 有表但代码无读写）。
- **触发/影响**：所有变更持续写入 `audit_log` 与消息/delivery 表，长期部署后 `GET /api/v1/issues/{id}/changes`（issue changes）与恢复配额 `CountAuditEntries` 会全表扫描，随数据量变慢；SQLite 单文件无限增长，磁盘/备份/`VACUUM` 成本上升。
- **建议**：在 schema（未发布前可直接改 `schema.sql`，已发布走迁移）增加 `audit_log(target, id DESC)` 以及覆盖 `(actor_id, action, target, created_at)` 的索引；制定保留/归档策略（审计按天数或按月归档、消息/事件按需保留）；定期 checkpoint/维护；清理未使用表或注明用途。
- **Confidence**：high。

### PERF-5（P2）`kb_index` 在单个 immediate 写事务里重建整项目 FTS；自由文档搜索每次全树读文件

- **证据**：`internal/app/knowledge_tools.go:376-421` 扫描/读取项目全部知识文件后，用一次 `WithTx` 调 `KBIndexReplace`，`internal/infra/sqlite/m4.go:13-24` 在事务内 `DELETE FROM kb_fts WHERE project_id=?` 再逐条 `INSERT`；`internal/infra/sqlite/db.go:44` 连接串为 `_txlock=immediate&_pragma=busy_timeout(5000)`，写事务一开始就拿写锁；`internal/infra/files/docs.go:432-503` 的 `DocsStore.Search` 每次查询遍历整个文档根目录、逐文件读取（≤256KB）并 `ToLower` 做子串匹配（被 `knowledge_search` 和 `hub_search` 的 boss/agent 根调用）。
- **触发/影响**：知识库变大或由 Leader/CoS 触发 `kb_index` 时，整个重建事务持有 SQLite 单写锁（MCP 工具最长 30s），期间消息写入、投递状态、审计等写操作会排队，超过 5s 等待即返回 `SQLITE_BUSY`；极端情况下工具超时回滚浪费全部工作。自由文档搜索每次请求做全树磁盘 IO，与聊天搜索叠加放大。
- **建议**：`kb_index` 按文件分批提交（或按 doc 增量 upsert）、重建前读取快照并在短事务中替换，或让 FTS 重建走单条连接/离线维护窗口；限制单项目索引大小/时间预算；为自由文档搜索建轻量索引（或至少缓存文件列表/内容摘要，按修改时间增量更新），设置遍历上限。
- **Confidence**：high。

### PERF-6（P2）前端聊天图片 object URL 缓存与按房间消息状态无界增长；首屏 JS 包较大

- **证据**：`web/src/lib/chatImages.ts:136-169` 的 `objectUrlCache` 是全局 `Map`，只在 fetch 失败时删除，永久保留 `URL.createObjectURL(blob)` 生成的 URL 与 Blob（单张图片上限 5MB，`internal/app/image_pool.go:27`），从不 `revokeObjectURL`；`web/src/stores/rooms.ts:63` 的 `messagesByRoom` 按房间长期保留已加载/实时消息（`rooms.ts` 无 LRU/裁剪，仅 reset 清空）；`web/dist/assets/index-8UlKmoIt.js` 为 1.3MB（压缩前）主包，另有大量 mermaid 懒加载块。
- **触发/影响**：长时间打开的 Boss 标签页浏览多个房间/大量图片后，Blob 与 DOM 消息累积，内存持续增长直到刷新/OOM；主包较大影响首次加载体验（尤其移动网络）。
- **建议**：图片缓存改 LRU 并在淘汰/卸载时 `URL.revokeObjectURL`，或直接使用短时鉴权 URL/Service Worker 缓存；消息列表按房间设置上限/虚拟滚动并释放离开房间的旧窗口；评估主包拆分（按路由懒加载、减少初始依赖）与 gzip/brotli 后的体积目标。
- **Confidence**：medium-high（前端状态生命周期直接可见）。

## 已核对良好项

- **鉴权分层**：Boss API、agent MCP、node REST/WS 使用不同 token kind，`requireKind` 校验 kind/绑定 agent/撤销状态（`internal/hub/server.go:235-268`）；token 只存 SHA-256（`internal/platform/token/token.go:44-47`），agent token 文件 0600 且不进 auto-git。
- **Node 接入安全**：join token 一次性且带过期，`ConsumeNodeJoinToken` 用单条条件 `UPDATE ... used_at IS NULL AND expires_at > ?` 原子消费（`internal/infra/sqlite/nodes.go:20-31`）；revoked node 的 frame 在 `nodeFrameAllowed`/`agentOwnedByNode` 被拒绝（`internal/app/node_broker.go:560-600`）；Node WebSocket 有 4MB 读上限（`internal/hub/nodews.go:57-58`、`internal/node/ws.go:115`）与连接 epoch 过滤；Node 自更新校验 manifest 路径白名单、平台、sha256、size（`internal/node/update.go:168-206,214-275`）；`nodedist.Resolve` 只允许 manifest 列出且非 symlink 的普通文件（`internal/nodedist/nodedist.go:176-205`）。
- **请求体与图像资源限制**：JSON 接口普遍 1MB `MaxBytesReader`/`LimitReader`（`internal/hub/server.go:431-446`、`internal/hub/handlers.go:109,390`、`internal/hub/mcp.go:35`）；图片上传按大小限制并用 magic bytes 嗅探 png/jpeg/gif/webp（不接受 SVG/HTML，`internal/app/image_pool.go:35-49,92-108`），池总量 1GiB，去重按 SHA-256，写文件原子且 0600/0700（`image_pool.go:115-156,248-278`）；下载按 room 成员/SHA 所属授权，不暴露 Hub 本地路径（`image_pool.go:170-215`）；MCP 有 per-agent 10 QPS 限流与 30s 超时（`internal/app/tools.go:136-153,208-230`）。
- **路径穿越与符号链接**：知识库 `ValidateRelPath` 拒绝绝对路径/`..`/NUL，`secureJoin` + `ensureProjectRootWithinData` 校验项目身份与祖先 symlink（`internal/infra/files/files.go`、`docs.go:88-180,188-250`）；白板/issue 路径用 `safeSegment`；Node 工具输出用 `os.Root` + `Lstat` 拒绝 symlink + 0700/0600 原子写（`internal/node/tool_output.go:137-270`）；Node 自更新临时文件写在同一目录再 rename。
- **XSS/Markdown/PWA**：Markdown 渲染默认 `html:false`、`validateLink` 禁 `javascript:`/`data:`/协议相对 `//`、外链 `noopener noreferrer`（`web/src/lib/markdown.ts`）；Composer 粘贴强制转纯文本节点（`Composer.vue:522-560`）；mermaid 用 `securityLevel: 'strict'` 且错误消息用 `textContent`（`enhanceMarkdown.ts`）；Service Worker 明确不缓存 `/api/`、`/events`、`/mcp`、带 Authorization 的响应，只缓存同源静态 GET（`web/public/sw.js`）。
- **本地监听防护**：默认 `127.0.0.1:4517`（`internal/platform/config/config.go:108-118`）；loopback 模式下 `guardLocalHost` 校验 Host/Origin 防 DNS rebinding（`internal/hub/server.go:286-370`）；无 CORS 放行；`umask 077`、config/db/凭据文件 0600、目录 0700（`cmd/agent-groups/main.go:76`，config Save 使用临时文件 + fsync + rename；`internal/platform/lock` flock 单实例锁）。
- **日志脱敏与文件系统保护**：`obs.Handler` 对含 token/secret/api_key/authorization/password/cookie/credential 的 attr 脱敏，字符串含 `bearer ` 也脱敏（`internal/platform/obs/handler.go:101-125`）；`hub.log` 大小轮转 20MB×5 + 7 天 + 500MB 上限（`obs/logfile.go`）；知识/白板/图片原子写；SQLite 使用 WAL、`busy_timeout(5000)`、`foreign_keys(ON)`、`_txlock=immediate`（`internal/infra/sqlite/db.go:38-50`）。
- **数据版本与损坏拒绝**：启动前 `CheckDataDir` 直接读 SQLite 头，旧格式 v1–99、更新版本、截断/非法头、symlink 等直接拒绝且不改磁盘文件（`internal/infra/sqlite/version.go`）；migration 版本严格递增校验、每个 migration 在独立事务中执行并成功后推进 `user_version`（`db.go:76-178`）；`--data-dir` 默认/AG_HOME 解析明确，单实例锁防止双 Hub 共库。
- **auto-git 安全边界**：git 仅本地无 remote、全部用 `exec.CommandContext` 参数传递无 shell 拼接、不提交 DB/WAL/lock/logs/workspaces/agents token 文件/images（除 SEC-3 的 obs/node-dist 遗漏）；提交前有 checkpoint，失败不阻塞业务（`internal/infra/autogit/autogit.go`）。
- **配置与预览默认值**：配置项有范围校验（端口、日志级别、delivery/tmp 等，`config.Validate`）；预览实例使用独立数据目录、`127.0.0.1:<backend>` 绑定 + Caddy 反代、容器限制内存/CPU；preview 状态读取用 `sed` 不 `source` 远程文件（`deploy/preview/preview.sh`）。
- **工具/知识权限**：知识写/删与 `kb_index` 仅 Leader/CoS，boss 根仅 Leader/CoS 写，Niuma 不可读 boss 根（`internal/app/knowledge_docs.go:100-122`、`knowledge_tools.go:368-375`）；白板变更仅限专用 `board_*` 入口；自动 git 与审计写入在业务路径中集中处理。
- **进程级单写者与持久化**：delivery 使用每 agent 锁与持久化 seq，落库先于发送，ack 丢失可重放；pending autodrain 有退避与死信预算；数据目录单实例 flock；Node 重启后 snapshot/hello 重建投影并有 epoch 栅栏。

## 局限

- 仅静态阅读基线 `ce38abc4`；未运行压测、并发测试、故障注入、`make check` / `make verify` / E2E，也未在真实浏览器或真实 Claude/Codex/OpenCode/DSH/Pi runtime 上验证，因此 PERF-* 的实际耗时与内存峰值、REL-1/REL-4 的现场表现需通过后续验证确认。
- 严重级别是基于“单 Boss 本地部署 + 官方部署脚本/预览环境”的威胁模型判断；如果产品明确只接受 root 单机部署、或明确接受把 token 放 query 的预览约定，相关条目可按产品决策重新定级，但 SEC-1/SEC-2 与 `SECURITY.md` 现有表述不一致仍应处理。
- 只覆盖了性能/安全/可靠性横切面；业务逻辑缺陷、Agent 可见面/提示词问题分别见 03/04 及 `2026-12-27-agent-surface.md`；已知 H-18（回合恢复）和 H-19（token 用量观测，已修）未重复展开。
- 未做依赖供应链 CVE、Go/npm 版本过旧评估，也未检查远端主机实际 `/etc/caddy/Caddyfile`、systemd drop-in、日志采集器、SSH 配置是否与仓库样例一致。
- 部分结论依赖规模假设（消息数、workspace 大小、知识库大小、SSE 标签页数量）；代码中已标注相关参数与 confidence。未修改基线任何文件，也未触碰 `~/.agent-groups`。
