# Stage 4 整改 · audit-runtime（runtime 层规格追溯切片）

- 对应提交：`2b98148`（整改起点）
- 范围：`internal/runtime/**`、`plugins/dsh/**`；规格源 = `docs/stage3/D1`（agents/workspace/进程/生命周期）、`D2 v0.3`、`D3`（团队工具/工具面边界）、`D4`（agent 配置/目录）、`D5 v0.2`（观测/安全/打包）、`docs/stage1/09,16,17`（agent 行为/对象/配置继承）；M0–M5 不作为范围依据。
- 状态图例：✅ 符合规格 / 🟡 部分或偏差 / ❌ 未实现 / ⚪ spec-clarify（执行细节未定义，见 §11）
- 方法：逐条规格 → 实现位置 `文件:函数` → 测试 → 状态；只审 runtime/plugin 责任人范围，跨域依赖标为集成需求（app/domain/hub 属 hub-backend，workspace 生命周期属 task-17）。

## 1. 进程模型与 driver 契约（D2 v0.3 §1.1/§1.1.1/§1.2）

| # | 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|---|
| P1 | 只有 hub 进程 + agent 进程，无 adapter 子进程/子命令 | `internal/runtime/manager.go:NewManager/Spawn`；`driverproc.go:runOnceDriver`；`cmd` 无 adapter 分支 | `manager_test.go:TestDriver*`、`TestDSH*`；`grep` 无 adapter spawn | ✅ |
| P2 | driver 为 hub 内库 + 每 agent goroutine，阻塞 I/O 不阻塞 hub | `driverproc.go:runOnceDriver`（`go driver.Run`）；`adapters.NewDriver`；`internal/runtime/adapters/{codex,claude,pi}` | `TestDriverCodexLifecycle/ClaudeLifecycle/PiLifecycle`；`-race` 绿 | ✅ |
| P3 | manager↔driver 进程内 `io.Pipe` JSONL 帧；DSH 为 unix socket JSONL | `driverproc.go`（`io.Pipe` 双向）；`manager.go:startListener/handleDSHConn` | `TestDSHProtocolSpawnSendCancelStop`、`TestDSHNodeFakePluginProtocol`、`TestDriver*` | ✅ |
| P4 | 帧类型：manager→driver `send/cancel/stop`；driver→manager `ready/send_result/cancel_result/event/fatal` | `adapterproto/adapterproto.go:Inbound/Frame`；`supervisor.go:handleDriverFrame/writeDriverFrame`；`dsh.go:handleDSHFrame` | 各 driver 契约测试；DSH 测试 | 🟡 manager **不发 `stop` 帧**（driver 路径靠取消 ctx）；DSH 无 stop 帧（D2 §3.1 未定义，符合） |
| P5 | `ready` 含 protocol/runtime/sessionId/model/provider/runtimeVersion；协议不匹配拒绝 | `adapterproto.Frame`；`supervisor.go:handleDriverFrame`（protocol 校验）；`dsh.go:handleDSHFrame` | `codex/claude/pi` ready 断言；DSH ready | 🟡 protocol 校验有；**runtimeVersion/protocol 未落库/未暴露**（`runtime.Event` 无字段） |
| P6 | 事件 `turn.start/text/turn.end/status/error` 归一化 | `supervisor.go:handleRuntimeEvent`；`dsh.go:eventName` | `TestDriver*`、`TestDSH*`、`TestFakeRuntimeLifecycle` | ✅（`text` 默认关闭，符合 D2 §8） |
| P7 | 规则：单 active turn、requestId 幂等（含重连去重）、steer 不静默降级、traceparent 传播、ready 60s 超时、敏感信息仅 env | `supervisor.go:send/waitReply/addPending`；DSH 插件 `host-bridge.js`（requestId 幂等缓存）；`dsh.go:prepareDSH/dshEnv`；`driverproc.go:driverConfig` | 各 driver steer/cancel 测试；DSH 插件协议测试 | 🟡 单 active turn/不静默降级 ✅；**traceparent 帧字段存在但 manager 不填、adapter/plugin 不消费** ❌；ready 超时默认 **90s**（规格 60s）偏差；driver 路径无 requestId 去重缓存（manager 只按 requestId 关联 pending，不重放） |
| P8 | DSH 插件薄化：hello/ready、deliver（agent.steer/followup）、turn/status 事件、session resume、重连退避、requestId 幂等 | `plugins/dsh/index.js`、`lib/host-bridge.js`、`lib/hub-socket.js`、`lib/frames.js`、`lib/settings.js`、`lib/log.js` | `plugins/dsh/test/protocol.test.mjs`（19/19）、`dsh-load.mjs`（真 DSH 4/4） | ✅ |

## 2. 四个 runtime 契约（D2 §1.3 能力矩阵 + §3.1–§3.4）

| runtime | followup | steer | resume | cancel | 关键实现 | 测试 | 状态/偏差 |
|---|---|---|---|---|---|---|---|
| DSH | ✅ `dsh.go:sendDSH/handleDSHFrame` | ✅ 插件 `agent.steer`（idle 显式降级 followup+degraded） | ✅ `AG_SESSION_ID` + `ctx.agents.resume` fallback（插件） | ✅ 插件 `agent.cancel`（cancel_result.cancelled） | `dsh.go`、`manager.go` socket 控制面、`plugins/dsh` | `TestDSH*`、真机 `TestRealDSHControlPlaneAndMCP` | 🟡 契约全；错误码映射与 D2 §3.1 清单不一致（用 `RUNTIME_NOT_FOUND/SPAWN_FAILED/READY_TIMEOUT` 代替 `DSH_NOT_FOUND/PROFILE_INIT_FAILED/PLUGIN_INSTALL_FAILED/DSH_EXITED`） |
| Codex | ✅ | ✅ `turn/steer`（idle steer → UNSUPPORTED_MODE，不静默降级） | ✅ `thread/resume`（失败回落 new thread+status warning） | ✅ `turn/interrupt` | `adapters/codex/codex.go`（含 per-agent `CODEX_HOME`、auth 只读复制、MCP config） | `TestCodex*`；真机 `TestRealDriverCodex` | 🟡 版本检测/pin 未实现；`config.toml` 未写 model/provider/sandbox（model/provider 走 RPC 参数，sandbox/approval 走 thread 参数）；approval fail-closed 已有 |
| Claude | ✅ 排队（≤8） | ✅ 运行中注入；idle steer 显式降级 followup+degraded | ✅ `--resume`；resume 失败 fatal `RESUME_FAILED` | ✅ kill CLI + 下回合 resume（cancel_result.cancelled） | `adapters/claude/claude.go`（`--mcp-config`/`--strict-mcp-config`/权限映射/隐式回合修复） | `TestClaude*`；真机 `TestRealDriverClaude` | 🟡 版本/flags 自检未实现（只取 `--version` 展示）；CLI 自身会写 `~/.claude/projects`（隔离依赖 CLI，未杜绝） |
| Pi | ✅ 排队（≤8） | ✅ 原生 `steer` | ✅ `--session`/`--session-id` + hint 文件；resume id mismatch 有 status | ✅ `abort`（cancel_result.cancelled → turn.end aborted） | `adapters/pi/pi.go`（严格 LF JSONL、agent_settled 结算、extension_ui fail-closed、PI_CODING_AGENT_DIR 隔离） | `TestPi*` | 🟡 版本 pin 未实现；**`mcp.json` 形状为 best-effort、未经真机验证**（S2 未接 MCP）；Pi 真机 smoke 待凭据 |

- D2 §1.3 规则「4 项能力全部硬要求、不做 capabilities 声明」：4 runtime 均实现，未声明 capabilities 字段（✅）。
- D2 §3 各 runtime 的「每 agent 环境/登录态/工具 MCP/权限」：CODEX_HOME、CODEX auth 复制、CLAUDE mcp.json、PI `PI_CODING_AGENT_DIR`+mcp.json、DSH profile patch+MCP 均已实现（🟡 见上表偏差）。

## 3. manager / supervisor 可靠性与恢复（D2 §2、§5）

| # | 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|---|
| R1 | 每 agent supervisor 状态机 spawning→ready→running/idle→stopping→stopped/crashed，pid/socket/log 路径 | `internal/runtime/manager.go:State*`；`supervisor.go:State*/run/stop` | `TestDSH*`、`TestDriver*`、`TestManagerCloseClosesEvents` | 🟡 **无 `stalled` 状态**（规格含 stalled）；pid 有（`host.pid`/`agent.pid`）、socket（hub.sock）、日志有 |
| R2 | spawn：写 config（0600）、创建 driver、spawn 外部 agent 进程、等 ready、记录 protocol/sessionId/runtimeVersion | `driverproc.go:prepareDriver/runOnceDriver`；`dsh.go:prepareDSH/runOnceDSH`；`supervisor.go:handleReady` | 同上 | 🟡 sessionId 记录/恢复 ✅；protocol/runtimeVersion 未记录/未暴露 |
| R3 | send/steer/cancel/stop：转发命令、requestId 匹配、超时、幂等 | `supervisor.go:send/cancel/stop`；`driverproc.go:sendDriver/cancelDriver`；`dsh.go:sendDSH/cancelDSH` | `TestDriver*`、`TestDSHProtocol*` | 🟡 超时（`RequestTimeout` 20s）✅；requestId 匹配 ✅；**重放幂等仅 DSH 插件侧有缓存**，driver 侧无 |
| R4 | 崩溃处理：退避重启（1s/2s/4s…上限 3–5），超限标 error/stalled | `supervisor.go:run`（`RestartBackoff` 1s→30s ×2，`RestartMax` 5，超限 crashed+EventFatal） | `TestDSHRestartWithBackoffAndResume`、`TestDSHRestartExhaustedEmitsFatal`、`TestDriverRestartWithBackoffAndResume` | 🟡 退避/上限 ✅；**READY_TIMEOUT 由 `Spawn` 返回、manager 不在内部 kill+retry**（与 D2 §1.2 规则 5 有差）；超限写 `crashed`+fatal→app 置 error，不写 `stalled` |
| R5 | 崩溃前后未完成回合标失败 | `supervisor.go:run`（`failPending(TURN_FAILED)`） | 无直接单测 | 🟡 实现有、缺测试 |
| R6 | 孤儿回收：启动扫描 pid/socket 清理死进程 | `manager.go:cleanupOrphans`（host.pid/agent.pid/legacy adapter.pid）；`startListener`（陈旧 hub.sock） | `TestOrphanCleanupAndStaleSocket` | ✅ |
| R7 | 恢复：hub 重启后按持久化 sessionId + runtime 能力 resume | `app` 传 `AgentSpec.SessionID`；`driverproc.driverConfig`/`dsh.dshEnv` 注入；各 adapter/plugin resume | `TestDSHResumeSessionID`、`TestCodexResumeThread`、`TestPiResumeSession`、`TestClaude*` | 🟡 resume 能力 ✅；**hub 重启不自动 respawn/resume**（需再 start），DB agent 状态也不 reconciliation（app 侧问题，见 §8） |
| R8 | 背压：单 active turn、followup 队列上限、工具并发上限 | 单 turn 由各 adapter/插件保证；队列：claude/pi `maxQueuedSends=8`，codex 队列无上限；`adapterproto.Limits.FollowupQueueMax` 仅写入 config、驱动未消费 | 部分（`TestClaude*` 排队路径） | 🟡 `FollowupQueueMax` 未接线；codex 队列无上限；工具并发属 hub MCP（非 runtime） |
| R9 | 有序停止（先停 runtime，再关 HTTP/DB）；Stop 超时 SIGKILL | `manager.go:Close`；`supervisor.go:stop/shutdownDriver`；`cmd` defer `manager.Close` | `TestManagerCloseClosesEvents`、`TestDriverHangIsContainedAndAgentProcessKilled` | ✅ |
| R10 | DSH 插件断线：重连（退避）、断线期间投递排队、超阈值 stalled | 插件 `host-bridge.js` 重连/事件有界队列/ready 重发；manager `detachConn` 直接失败 pending | `plugins/dsh/test/protocol.test.mjs`；`manager.go:detachConn` 无测试 | 🟡 重连 ✅；**manager 在断线期间不排队投递**（pending 以 `DELIVER_TIMEOUT` 失败）；无 stalled 阈值 |
| R11 | 进程 panic/hang 兜底（v0.3 §1.1.1：recover + 单回合超时 + 有界帧读 + kill agent 进程 + 重启） | `adapters/*Run` defer recover；`driverproc.runOnceDriver` recover；`shutdownDriver` 超时 kill `agent.pid`；adapter 回合 watchdog | `TestDriverPanicIsContained`、`TestDriverHangIsContainedAndAgentProcessKilled` | ✅ |
| R12 | 失败恢复矩阵其余项：runtime 进程崩溃→error/stalled+重试；MCP 不可用→结构化错误+重试不阻塞回合；DB 锁→报错保留状态 | runtime 崩溃重试 ✅；MCP 不可用由 hub MCP/client 决定（runtime 不感知，D2 期望 runtime 侧不阻塞） | 无 | 🟡 MCP/DB 两条不在 runtime 层可验证（跨域）；runtime 进程崩溃路径 ✅ |

## 4. 配置 / 环境 / 安全（D2 §4/§6/§7；D5 §8）

| # | 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|---|
| C1 | `<data>/agents/<id>/adapter-config.json` 0600 幂等，字段 agentId/runtime/model/provider/cwd/sessionId/permissionMode/mcp/limits | `driverproc.go:prepareDriver/driverConfig`；`writeJSONLine` | `TestDriverCodexLifecycle`（config 存在）；`TestDriver*` | ✅（`Env` 内存字段 `json:"-"` 不落盘） |
| C2 | 凭据只经 env，不进 config/日志；adapter 不改用户家目录；每 agent 独立 runtime home | `adapterutil.ProcessEnv`/`sanitizedEnv`；codex `prepareCodexHome`（auth 只读复制）；claude/pi 独立 CLI 参数/env；日志脱敏 `redact/redactSecrets` | `TestCodex*`；代码审查 | 🟡 凭据 env ✅；codex 读 `~/.codex` 只读 ✅；**claude CLI 自身写 `~/.claude`**（非 adapter 直接写，未隔离）；日志脱敏覆盖 token/sk/berer，但无统一 `trace_id` 字段 |
| C3 | 权限模式显式传入，默认不能 danger-full-access（ADR-0008） | `manager.go:validateSpec`（默认 `workspace-write`）；claude 映射（默认 acceptEdits，不默认 bypass）；DSH `DSH_PERMISSION_MODE`；codex sandbox/approval 默认 read-only/never | `TestClaudeIdleSteer…`（无关）；无权限单测 | 🟡 默认值符合；**无测试断言权限 env/映射** |
| C4 | 子进程 env 白名单（D2 §6）；token 经 env 注入；数据目录 0700、config/log 0600 | `sanitizedEnv`/`ProcessEnv` 过滤 `AG_*`/`DSH_*`；`cmd` umask 077；`writeFileAtomic`/`WriteAgentPID` 0600 | 无 | 🟡 env 过滤 ✅；**白名单是“黑名单式过滤”**（未限制其余 env）；文件权限实现无测试 |
| C5 | 版本与兼容：4 runtime pin + 启动检测，超范围 `RUNTIME_VERSION_UNSUPPORTED`；adapter 协议 v1 不匹配拒绝 | 协议 v1 校验有；版本检测**仅** `infra/detect` 展示（hub `/meta`），runtime 启动不检测 pin | 无 | ❌ pin/范围拒启未实现；🟡 协议校验 ✅ |

## 5. prompts / skills / 配置继承 / worktree / niuma 团队（D1 §3.2、D3 §2.1/§2.7、D4 agent_configs、Stage1 09/16/17）

| # | 规格条目 | 现状 | 状态 |
|---|---|---|---|
| X1 | 提示词六层（平台底稿→角色模板→个人说明→项目说明→需求说明→动态上下文），组合后可预览，变更下次对话生效（Stage1 17 §2） | `internal/runtime` 完全无 prompt 概念；DSH 插件未注册 systemPrompt（`inject=['agents']`）；driver 无 system prompt 注入参数 | ❌（`AgentSpec` 无字段） |
| X2 | Skills 内置 8 个、leader 可开关、niuma 继承/覆盖、自定义 skill（Stage1 17 §3） | 无 skills 数据结构/注入/文件布局 | ❌ ⚪ Q1 |
| X3 | 配置继承 niuma > leader > 角色模板 > 平台默认；同字段取最高优；skills 集合合并（D1 §3.2、Stage1 17 §7） | `MergeConfig` 只做单 agent JSON merge-patch（`internal/domain/agents/agents.go`）；无继承链；`AgentSpec` 无 role/template/prompt 字段 | ❌（解析层属 app/domain；runtime 需消费结果，见 Part 2） |
| X4 | 每 agent 一个 worktree；runtime cwd = 工作区/worktree（D1 §3.2 workspace；D3 §2.1.1；D4 §1 `<data>/workspaces/<projectId>`） | `AgentSpec.Cwd` 存在；`StartAgent` 传 `<data>/agents/<id>/work`；无 workspaces/worktree 生命周期（task-17 范围） | 🟡 字段有、语义未实现（`AgentSpec` 无 WorktreePath/Branch/ProjectID）⚪ Q2 |
| X5 | niuma 团队：leader 创建/配置/启停 niuma、max_niuma、继承 leader runtime/model/skills/权限（D1 §3.2、D3 worker_*、Stage1 16 §6） | 工具层未实现（task-13）；runtime 层：同一 supervisor 可运行任意角色 agent（无角色概念），可 spawn/resume/stop by id；但无 role/leader/guidance 字段 | 🟡 通用生命周期可复用；团队语义 ❌；⚪ Q3/Q9 |
| X6 | niuma 初始 guidance/角色职责/当前任务注入（Stage1 09 §2、17 §6） | 无 guidance 注入路径；提示词/技能均缺 | ❌ ⚪ Q3 |

## 6. D5 runtime 相关观测/安全/打包（D5 §3–§6、§8–§9）

| # | 规格条目 | 实现位置 | 状态 |
|---|---|---|---|
| O1 | 轻量 OTel trace：`runtime.spawn/ready/send/turn/cancel` span + 属性 + `traceparent` 帧传播（D5 §3、D2 §6） | 无 span 库/无 traceparent 传播（帧字段仅定义） | ❌ |
| O2 | turn 记录 `logs/turns/<agentId>/<date>.jsonl`（delivery/turn/tool/session；D5 §4） | runtime 只发事件；无 writer；`/meta` 声明路径无写入者 | ❌（跨域：app 拥有 delivery/tool 记录；runtime 需提供 turn 事件/钩子）⚪ Q4 |
| O3 | metrics/counters：`hub_runtime_restarts_total{runtime}` 等（D5 §5） | 重启次数仅内部 attempts 局部变量，无计数导出 | ❌ ⚪ Q4 |
| O4 | 日志：`logs/hub.log`、`logs/adapter-<agentId>.log`、`logs/dsh-<agentId>.log`，固定字段含 `trace_id/span_id`，脱敏（D5 §4） | runtime 写 `<agentDir>/host.log`、`<agentDir>/driver.log`（0600）；无 hub/adapter/dsh 命名、无固定字段、无 trace_id | 🟡 路径/字段偏差（H11 也记录）；脱敏部分（`redactSecrets/hostLogTail`） |
| O5 | 排障入口 `/meta` 的日志与 turn 路径、runtime 检测状态（D5 §6） | app `Meta` 返回 paths；runtime 未向该路径写；检测在 infra/detect（见 28） | 🟡 |
| O6 | 安全：token-only、env 注入、每 agent 独立 runtime home、四 runtime 权限 pin、插件 bundle 随二进制分发（D5 §8） | token/env/home/权限默认 ✅；版本 pin ❌；**DSH 插件 go:embed 分发未实现**（runtime 只从文件系统定位 `plugins/dsh`） | 🟡 打包项属 cmd（集成需求） |
| O7 | 打包/升级：插件 bundle `go:embed` 进二进制、首次启动检测 4 runtime、解压插件（D5 §9） | 同上（embed 缺失）；首次启动检测由 app `/meta` 惰性 | 🟡 集成需求（cmd） |

## 7. 测试与真机矩阵（D6 §4 相关）

| # | 要求 | 现状 | 状态 |
|---|---|---|---|
| T1 | runtime 单元/契约测试（4 runtime + manager/supervisor） | `internal/runtime/manager_test.go` 18 个；adapters 各包契约测试；`-race` 绿 | ✅ |
| T2 | 4 runtime 真机矩阵 + Pi 凭据（D6 §4、B7/T6） | DSH（真 Host+插件+HTTP MCP）PASS；Claude/Codex 真机单回合 PASS；Pi 无凭据未跑 | 🟡（Pi 待凭据） |
| T3 | DSH 插件协议测试（假 hub 真 socket + 真 DSH 加载） | `plugins/dsh/test/protocol.test.mjs` 19/19、`dsh-load.mjs` 4/4 | ✅ |
| T4 | E2E 团队场景/多 runtime（D6 §5.2；T2/T6） | E2E 仅单 leader + fake runtime | ❌（团队场景属 B8/task-15） |

## 8. 审计结论摘要

- ✅ 已符合：进程模型（hub+agent）、driver/socket 帧通道、4 runtime 的 followup/steer/resume/cancel、manager 崩溃退避/孤儿回收/有序停止、panic/hang 兜底、DSH 插件控制面、per-agent home/env/文件权限。
- 🟡 部分/偏差（runtime 可修）：traceparent 传播缺失、ready 超时 90s vs 60s、runtimeVersion/protocol 未记录/暴露、`Throw` 无；stop 帧未用；requestId 去重仅插件侧；`FollowupQueueMax` 未接线；stalled 状态缺失；DSH 断线不排队投递；错误码映射与 D2 §3.1 清单不一致；版本检测/pin 缺失；Codex `config.toml` model/provider/sandbox 未写；Claude 版本/flags 自检缺失；Pi `mcp.json` 形状未验证；日志路径/字段/trace_id 与 D5 不一致。
- ❌ 未实现（本批整改 Part 2/3）：prompts/skills 配置与注入（X1/X2）、配置继承在 runtime 侧的消费（X3）、per-agent worktree/cwd 语义（X4，依赖 task-17）、niuma 团队语义/guidance（X5/X6，依赖 task-13）、D5 trace/turn/metrics/logs（O1–O4）、版本 pin（C5）。
- 跨域依赖（非 runtime 可独立完成，需集成）：AgentSpec 调用点/继承解析（hub-backend）、worktree/repo 生命周期（task-17）、worker_* 工具（task-13）、D5 obs/turn/metrics 形状与 writer（hub-backend/lead）、插件 embed（cmd/lead）、no_reply 提醒流（app/rooms）。

## 9. runtime 侧整改计划（本任务 Part 2/3）

- **Part 2（本批）**：扩展 `runtime.AgentSpec`（role/leader/roleTemplate/prompts/skills/guidance/worktree/project/branch/limits）→ DSH profile/plugin、codex/claude/pi driver 配置注入；niuma 会话复用通用 spawn/resume/stop，补 role/guidance；保持两进程模型与帧协议向后兼容（新字段可选、旧调用不变）；契约测试补 prompt/skills/worktree/guidance 注入断言；`-race` 绿。
- **Part 3（待 hub-backend 给出 obs 形状）**：runtime 侧 hooks（turn/session 事件、状态迁移、重启计数、traceparent 透传、turn 记录写入或事件供 app 写），按 lead 拆分 scope；不与 Part 2 混提。
- 不在本任务：app/domain/hub 代码、workspace repo 生命周期（task-17）、worker_* 工具（task-13）、cmd/embed（lead）。

## 10. 与 gap-register 对应

本切片覆盖 `docs/stage4/remediation/gap-register.md`：N2（继承，runtime 消费侧）、N3（prompts/skills，runtime 注入侧）、N9/N10（worktree=cwd 的 AgentSpec 侧）、N4/N5（niuma 会话/team 投递 runtime 侧）、O1/O2/O3/O4（runtime 观测）、C5/版本、H11（日志落地）；N1/N6/N7/N8/X* 属 hub-backend/frontend/workspace owner，不在本切片实现，只报告集成需求。

## 11. spec-clarify（执行细节未定义，需 lead/boss 拍板）

| # | 问题 | 需谁定 |
|---|---|---|
| Q1 | **prompts/skills 文件布局与注入方式**：六层提示词由谁组合（app 解析后整串传入 AgentSpec，还是 runtime 读文件/DB？）；skills 表示（id+描述+正文？目录？）；DSH 用 systemPrompt section/profile 还是环境变量；Codex 用 `AGENTS.md`/config `instructions` 还是 thread 参数；Claude `--append-system-prompt`；Pi 用哪个入口；resume 时是否重复注入；预览/审计如何拿运行时有效提示词 | lead/boss |
| Q2 | **workspace/worktree 生命周期**：项目 repo 来源（本地路径？git URL？项目表无字段）、`<data>/workspaces/<project>/<task>` 布局、branch 命名/创建者、一个 agent 一个 worktree 的绑定与清理、与容器 mount/clone 的关系、失败语义；AgentSpec 需哪些字段 | lead/task-17 |
| Q3 | **niuma guidance/角色模板内容**：初始 guidance 是 system prompt 还是首条 user message；模板文案来源（产品文案文件？）；resume 后如何避免重复注入；max_niuma/团队限制在 runtime 侧是否只作为提示词文本 | lead + 产品文案 |
| Q4 | **D5 obs 形状**：trace span/事件/metrics/turn 记录由谁定义与落盘；runtime 暴露何种 hook/事件；turn 记录字段/路径/轮转；traceparent 在 driver 帧与 MCP 请求中的传播边界 | lead/hub-backend |
| Q5 | **版本 pin 策略**：支持版本范围/检测失败行为（拒启 `RUNTIME_VERSION_UNSUPPORTED` vs warn）；检测点在 spawn 还是启动一次；DSH 插件版本与 dsh 版本兼容矩阵 | lead |
| Q6 | **no_reply/提醒归属**：per-turn outbound 可见消息与 no_reply 的计数在 app 层，runtime 需否新增 turn 结束原因/信号（如 `no_reply` 标记事件） | lead/hub-backend |
| Q7 | **stop 帧语义**：driver 路径是否必须发 `{"type":"stop"}`（当前取消 ctx）；DSH 是否需要 stop 帧（D2 §3.1 未定义）；统一 graceful stop 语义 | lead |
| Q8 | **requestId 重连幂等**：driver 进程内无重连；若 hub 重发同一 requestId，是否需要 adapter 缓存 replay（D2 §1.2 规则 2 的落点） | lead |
