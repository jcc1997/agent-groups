# 37 Flow：runtime 生命周期（agent 进程 spawn / ready / 崩溃重启 / 孤儿 / resume / stop）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：`internal/runtime/**`（manager/supervisor/driverproc/dsh/adapters/fake）+ `internal/app/agents.go`/`runtime_events.go`/`delivery.go` + `cmd/agent-groups/main.go` 启动/关闭顺序；进程模型 = hub 进程 + agent 进程（无 adapter 进程）。
- 入口：boss `POST /api/v1/agents/{id}/start` / `.../stop`；进程内调用 `runtime.Port`（delivery 的 `Send`）；hub 启动/关闭；agent 进程崩溃由 supervisor 内部处理。
- 结果：外部 agent 进程就绪（或 DSH Host + 插件握手完成）、DB `agents.status/session_id` 与 SSE 更新；崩溃按退避重启并 resume；hub 退出时有序停止。

## 1. 触发

| 触发 | 入口 |
|---|---|
| 启动 agent（boss/SetupPage/E1） | `internal/hub/handlers.go:handleStartAgent` → `internal/app/agents.go:StartAgent` |
| 停止 agent | `handleStopAgent` → `internal/app/agents.go:StopAgent` |
| 投递消息（delivery 调度器） | `internal/app/delivery.go:deliverBatch` → `runtime.Manager.Send` |
| agent 进程崩溃 / driver 失败 | supervisor 内部 `runOnce` 返回 → `supervisor.run` 退避重启 |
| hub 启动清理残留进程 | `internal/runtime/manager.go:NewManager` → `cleanupOrphans` |
| hub 关闭 | `cmd/agent-groups/main.go:runHub` defer `manager.Close()` |
| 恢复会话（再次 start） | `StartAgent` 把 DB `agents.session_id` 放进 `runtime.AgentSpec.SessionID` |

## 2. 时序图

```mermaid
sequenceDiagram
  participant BOSS as boss/前端
  participant HUB as hub HTTP
  participant APP as app(agents/delivery)
  participant MGR as runtime.Manager
  participant SUP as supervisor(goroutine)
  participant DRV as driver(goroutine, hub 内)
  participant AGP as agent 进程
  participant DSH as dsh+plugin(agent 进程)
  participant DB as SQLite
  BOSS->>HUB: POST /agents/{id}/start
  HUB->>APP: StartAgent
  APP->>DB: UpdateAgentStatus(starting)
  APP->>MGR: Spawn(AgentSpec{sessionId, token env, cwd, MCPURL})
  MGR->>SUP: newSupervisor + start + go run()
  SUP->>AGP: dsh --profile ag（DSH 路径，env: DSH_HOME/AG_HUB_SOCKET/…）
  DSH->>MGR: hello{agentId,token,protocol} over unix socket
  MGR-->>DSH: hello_result{ok}
  DSH->>MGR: ready{sessionId,resumed}
  MGR-->>DSH: ready_result{ok}
  MGR->>MGR: handleReady → Event{ready}
  MGR->>APP: Events()（512 缓冲通道）
  APP->>DB: UpdateAgentStatus(idle, sessionId)
  APP->>BOSS: SSE agent.status
  Note over SUP,DRV: 非 DSH：supervisor 启 driver goroutine（io.Pipe 帧）<br/>driver spawn codex/claude/pi agent 进程并等待 ready 帧
  AGP-->>SUP: （driver 路径）ready 帧 → Event{ready}
  BOSS->>APP: 投递消息（delivery）
  APP->>MGR: Send(agentId, text, followup)
  MGR->>SUP: send → dsh deliver / driver Inbound{send}
  SUP-->>MGR: deliver_result/send_result{ok,appliedMode}
  SUP->>APP: Event{turn.started/turn.finished/…}
  BOSS->>APP: POST /agents/{id}/stop
  APP->>MGR: Stop(agentId)
  MGR->>SUP: stop（取消 driver ctx / SIGTERM DSH 进程组）
  SUP->>AGP: 进程退出（driver 先 kill vendor CLI）
  SUP-->>APP: ended
  APP->>DB: UpdateAgentStatus(stopped)
```

## 3. 调用链（函数级 + 进程边界）

### 3.1 启动

| 步骤 | 位置 | 进程边界/说明 |
|---|---|---|
| HTTP → app | `internal/hub/handlers.go:handleStartAgent` → `internal/app/agents.go:StartAgent` | hub 进程 |
| 前置校验 | `StartAgent`：archived→CONFLICT；idle/running→直接返回；建 `agents/<id>/work` 0700；token 取 `agent.json`，缺失则 `token.Generate` + `ReplaceAgentToken` + `writeAgentFile` | 文件 + DB |
| 置 starting | `store.UpdateAgentStatus(..., AgentStarting)` | DB |
| 构造 spec | `runtime.AgentSpec{AgentID,Runtime,Model,Provider,Cwd=work,SessionID=agent.SessionID,PermissionMode,MCPURL,TokenEnv,Env{AG_AGENT_TOKEN,AG_AGENT_ID}}` | 进程内 |
| Spawn | `internal/runtime/manager.go:Spawn`：`validateSpec`（runtime 白名单、token/permission 默认值）→ 已有 alive supervisor 则 `waitReady`；否则 `newSupervisor` 注册 map → `start(ctx)` | hub 进程 |
| supervisor 启动 | `internal/runtime/supervisor.go:start`：`go run()`；`waitReady` 等 `readyCh`/`endedCh`/`ReadyTimeout`（默认 90s） | hub 进程 |
| 监督循环 | `supervisor.run` → `runOnce` 按 runtime 分派：`runOnceDSH` / `runOnceDriver` / `runOnceFake` | hub 进程 |
| DSH：准备 | `internal/runtime/dsh.go:prepareDSH`（建目录、`writeDSHProfilePatch`、读 profile manifest 判定插件安装/升级、必要时 `dsh plugin --profile ag add <abs plugins/dsh>`） | hub 进程执行子命令（agent 进程之外的短命 CLI） |
| DSH：spawn | `dsh.go:runOnceDSH`：`exec.Command(dshBin, "--profile", "ag")` + `dshEnv`（DSH_HOME/DSH_AGENTS_HOME/AG_HUB_SOCKET/AG_AGENT_ID/AG_AGENT_DIR/AG_AGENT_TOKEN/AG_PROTOCOL/AG_CWD/AG_READY_FILE/AG_PLUGIN_LOG/AG_RESUME_FALLBACK/可选 AG_SESSION_ID/AG_MODEL/AG_PROVIDER/DSH_PERMISSION_MODE）；`Setpgid`；stdout/stderr→`host.log`；写 `host.pid` | **agent 进程**（dsh Host + 插件） |
| DSH：握手 | `manager.handleDSHConn`（unix socket `<data>/hub.sock`，hello 校验 agentId+token+protocol）→ `hello_result` → 插件 `ready` → `dsh.handleDSHFrame` → `supervisor.handleReady` → `ready_result`；插件写 `ready.json` | 进程间 unix socket JSONL |
| driver：准备 | `internal/runtime/driverproc.go:prepareDriver` 写 `adapter-config.json`（0600；`Env` 为 `json:"-"` 不落盘）；`Manager.newDriver` → `adapters.NewDriver`（codex/claude/pi） | hub 进程 |
| driver：运行 | `runOnceDriver`：`io.Pipe`×2（manager→driver / driver→manager）；`go driver.Run(driverCtx,inR,outW,driver.log)`；`readDriverFrames` 解析 stdout 帧→`handleDriverFrame` | hub 进程（driver 库 goroutine） |
| driver：vendor CLI | `codex.New(...).Run`/`claude`/`pi`：`spawnCodex/spawn`/`spawnPi` 用 `adapterutil.ProcessEnv(cfg.Env, overrides)` 起 **agent 进程**（`codex app-server` / `claude -p --input-format stream-json ...` / `pi --mode rpc`），写 `agent.pid`，ready 后发 `ready` 帧 | **agent 进程**（vendor CLI，stdout 是 driver 的 pipe） |
| fake | `fakeruntime.go:runOnceFake`：无外部进程，直接 `handleReady("fake-<id>")` | hub 进程 |
| ready 事件 | `supervisor.handleReady`：首次 close `readyCh`、记录 session、`m.emit(Event{Type:ready})` | hub 进程（512 缓冲通道，丢弃时 warn） |
| 事件消费 | `internal/app/runtime_events.go:consumeRuntimeEvents` → `handleRuntimeEvent`：`agents.StatusFromRuntimeEvent` → `CanTransition` 校验 → `UpdateAgentStatus(status, SessionID)` → `publish("agent.status")` | hub goroutine + DB + SSE |
| 返回 | `Spawn` 等到 ready 返回 nil；`StartAgent` 再强制置 idle + 发布 | app/DB |

### 3.2 投递（Send）

`deliveryDispatcher` 合并窗口后 `internal/app/delivery.go:deliverBatch` → `runtime.Port.Send(ctx, agentID, envelope, followup)` →
- DSH：[`dsh.go:sendDSH`] 生成 `requestId` → socket `deliver{requestId,text,mode}` → 插件 `deliver_result{ok,appliedMode}`（idle steer 会被插件显式降级为 followup 并带 degraded）→ `reply.appliedMode` 返回 app；
- driver：`driverproc.go:sendDriver` 写 `Inbound{send}` 到 `driverIn` → 读侧 `send_result{ok,appliedMode}` → 返回；
- 超时（`RequestTimeout` 默认 20s）→ `DELIVER_TIMEOUT`（retryable）；socket/pipe 断开 → `TURN_FAILED`/`NOT_READY`；app 写 `deliveries.status=failed|applied` 并发布 `delivery.failed`。

### 3.3 事件映射（runtime → agent）

`supervisor.handleRuntimeEvent`（driver 帧与 DSH `event` 帧共用）：`turn.start→turn.started`、`turn.end→turn.finished`、`text` 默认丢弃（`EmitAssistantText=false`）、`status`、`error`；fatal 帧→`recordFatal+cancelDriverRuntime`（DSH 为 terminateHost）→ run 循环退避重启。`domain/agents:StatusFromRuntimeEvent`：ready→idle、turn.started→running、turn.finished→idle、status(仅合法状态)→同值、fatal→error。

### 3.4 停止 / 关闭

- `StopAgent` → `runtime.Manager.Stop` → `supervisor.stop`：置 stopping、close `stopCh`、`cancelDriverRuntime`（driver 收到 ctx 后 kill vendor CLI 并返回）、DSH 写 error 帧 + `signalProcess(SIGTERM)`；等 `endedCh`（DSH `terminateProcessGroup` 超时 SIGKILL；driver `shutdownDriver` 超时从 `agent.pid` 兜底 kill）→ app 置 stopped（runtime stop 失败仅 log）。
- `manager.Close`（hub 退出 defer）：置 closed → cancel rootCtx → 关 socket listener → 并发 stop 所有 supervisor → 等全部结束+accept goroutine → 删 `hub.sock` → close `events` 通道。
- `NewManager`：`startListener`（陈旧 socket 先 dial 探测，占用报错，残留删除；路径过长回退短临时目录）→ `cleanupOrphans`（读 `agents/*/host.pid|agent.pid|legacy adapter.pid`，存活进程 `terminateProcess`，删 pid/`ready.json`）。

## 4. 数据变更

- DB：`agents.status`（starting→idle→running↔idle→stopped/error）、`agents.session_id`（每次事件携带的 manager `SessionID`）；`deliveries.status/applied_mode`；`audit_log`（创建等业务动作，runtime 生命周期本身不写审计）。
- 文件：`<data>/agents/<id>/` 下 `work/`、`agent.json`（含 MCP token 明文 0600）、`host.log`/`driver.log`、`host.pid`/`agent.pid`、`ready.json`、`adapter-config.json`、`dsh-home/`（`profiles/ag/cordis.patch.yml`、插件安装、profile patch——模型/provider/MCP 行）、`codex-home/`/`pi-agent/`；`<data>/hub.sock`（0600）。
- 事件：`runtime.Events()`（ready/turn.started/turn.text/turn.finished/status/fatal）→ SSE `agent.status`；投递失败 `delivery.failed`。
- 进程：hub 进程 + 每 agent 1 个 agent 进程（dsh/codex/claude/pi）；driver 与 supervisor 都是 hub 内 goroutine（无 adapter 进程）。

## 5. 错误与边界

| 情况 | 行为（当前实现） |
|---|---|
| 二进制缺失（dsh/vendor CLI） | driver/DSH 启动失败：DSH `RUNTIME_NOT_FOUND`（`dshBinary`/插件缺失）；driver 由 adapter 返回 `RUNTIME_NOT_FOUND`（codex/claude）或 `PI_SPAWN_FAILED`（pi）→ fatal 帧 → 重启循环；Spawn 返回错误，app 置 agent=error |
| 未登录/凭据缺失 | Claude `AUTH_REQUIRED`（resume/result 分类）、Codex initialize/thread 失败按 `mapRuntimeErrorCode` 映射；最终 fatal→error |
| ready 超时 | `Manager.Spawn` 等 `ReadyTimeout`（默认 90s）→ `READY_TIMEOUT`（retryable）→ app 收到后 `supervisor.stop`；**不会在 manager 内 kill+重试 N 次**（差异见 §8） |
| agent 进程崩溃 / driver 返回错误 | `runOnce` 返回 → `failPending(TURN_FAILED)` → 退避重启（1s 起、×2、上限 30s，`RestartMax` 默认 5）→ 每次重建前保留 `session`，DSH 用 `AG_SESSION_ID`、driver 用 config.SessionID 触发 resume；超过上限 → `crashed` + `EventFatal` + app=error |
| driver panic | adapter `Run` defer recover→kill agent 进程→返回 error；hub 侧 goroutine 再 recover 兜底 → 同上重启路径（`TestDriverPanicIsContained`） |
| driver 挂死 | `shutdownDriver`：取消 ctx → 等 `StopTimeout` → 从 `agent.pid` `terminateProcess` 强杀 → 最多再等 1s，然后放弃该 goroutine（hub 继续工作；`TestDriverHangIsContainedAndAgentProcessKilled`） |
| DSH 插件断开 | `handleDSHConn` EOF → `detachConn`：清 conn、发布 `status=disconnected`、所有 pending deliver 以 `DELIVER_TIMEOUT`（delivery unknown）失败；dsh Host 进程继续跑，插件按退避重连（200ms→5s）后重新 hello/ready（同一 agentId 重绑） |
| DSH 插件 fatal | 顶层 `fatal` 帧：记录 fatal、emit `status=error`、`terminateHost`（SIGTERM）→ 重启循环；插件本身不退出 Host |
| agent 进程 stall（无响应但未退出） | 无通用检测：仅靠各 driver 的回合超时（codex 170s/claude 175s/pi 170s）与 `RequestTimeout`；回合失败会 kill/abort 或返回错误，但不会自动标记 `stalled` |
| hub 崩溃后重启 | `NewManager.cleanupOrphans` 清理残留 `host.pid`/`agent.pid` 进程与陈旧 `hub.sock`；DB 中 agent 状态**不 reconciliation**（可能残留 idle/running）；再次 start 时用 DB session_id 走 resume；未完成投递由 delivery/DB 状态体现 |
| hub 关闭 | SIGTERM → `signal.NotifyContext` → `httpSrv.Shutdown(10s)` → `app.Shutdown`（停 delivery、取消 runtime 事件消费）→ `manager.Close`（有序 stop 全部 agent、删 socket、关 events）→ DB 关闭 |
| 停止超时 | DSH：进程组 SIGTERM→等 `StopTimeout`→SIGKILL；driver：取消 ctx→超时后从 `agent.pid` kill；`supervisor.stop` 若 ctx 超时返回错误（app 只 log 并仍置 stopped） |

## 6. 并发 / 事务 / 锁

- `Manager.mu`：保护 `agents` map / listener / closed / initErr；`Manager.events` 用独立 `eventsMu` 保护关闭标志，发送为**非阻塞 select**（缓冲 512，满则丢弃并 warn）。
- `agentSupervisor.mu`：保护 state/session/stopping/proc/driverIn/driverCancel/conn/pending；`writeMu` 串行化对 driver pipe 的写；DSH conn 有自己的写锁；`pending map[requestId]chan reply` 关联 deliver/send/cancel 应答，单次请求 meantime 用 `RequestTimeout`。
- `supervisor.run`：单 goroutine 驱动，`stopCh`/`rootCtx` 广播停止；`endedCh` 关闭一次用于 Spawn/Stop 等待。
- DSH socket：每连接一个读 goroutine（`handleDSHConn`）；同 agent 重连时新 conn 替换旧 conn（旧 conn close）；hello 前 15s deadline 防陈旧连接。
- DB：runtime 生命周期各写独立（无跨 runtime/DB 事务）；app 的 `handleRuntimeEvent` 每事件 5s 超时更新；delivery 的 Send 与 cursor 推进在同一 app 流程但非同一 DB 事务。
- 无进程间锁：同一 agent 的 runtime 进程由 supervisor 单实例保证（重复 Spawn 复用 alive supervisor）；多 hub 共享数据目录无锁（README 已知限制）。

## 7. 测试

- `internal/runtime/manager_test.go`：
  - `TestFakeRuntimeLifecycle`（fake：ready/send/turn 事件/cancel/stop/二次 stop）；
  - `TestDSHProtocolSpawnSendCancelStop`（fake DSH Host：hello 认证、ready、deliver 落 followup/steer 降级、cancel、host.pid、stop 清理）；
  - `TestDSHResumeSessionID`、`TestDSHReadyTimeout`（READY_TIMEOUT 且状态不悬挂）；
  - `TestDSHRestartWithBackoffAndResume`（模拟崩溃 1 次→restarting→ready，session 不变）、`TestDSHRestartExhaustedEmitsFatal`（超限 EventFatal+state crashed）；
  - `TestDriverCodexLifecycle/ClaudeLifecycle/PiLifecycle`（in-process driver + 假 vendor CLI；agent.pid 存在/删除、无 adapter.pid、goroutine 不泄漏）；`TestDriverIdleSteerIsRejected`；`TestDriverRestartWithBackoffAndResume`；`TestDriverPanicIsContained`；`TestDriverHangIsContainedAndAgentProcessKilled`；
  - `TestDSHNodeFakePluginProtocol`（真实 Node 假插件跨语言 socket JSONL）；`TestOrphanCleanupAndStaleSocket`（host.pid+agent.pid+legacy adapter.pid、陈旧 socket）；`TestSpawnUnknownAndInvalidSpecs`；`TestManagerCloseClosesEvents`；`TestDetect`。
- `internal/runtime/adapters/*_test.go`：driver 契约（ready/send/steer/cancel/stop、resume、缺失二进制、协议错误）。
- 环境门控真机：`TestRealDSHControlPlaneAndMCP`（真 dsh + 真插件 + HTTP MCP）、`TestRealDriverClaude`/`TestRealDriverCodex`（真 CLI 单回合）。
- E2E：E1（setup 创建 leader→自动 start，fake runtime）、E9（重启后 schema/数据完好；**未断言 agent resume**）。
- 缺口：DSH 插件断线重连/排队投递无单测（Node 假插件只测基本协议）；`Spawn` 的 READY_TIMEOUT→stop 后 supervisor 状态机并发路径少测；hub 重启后 agent 状态 reconciliation 无测试；`manager.Close` 与并发 Spawn/Send 无竞态测试（建议 `-race` 下补）。

## 8. 设计偏差 / review 疑点

1. **READY_TIMEOUT 的重试语义**：D2 §1.2 规则 5 要求“就绪超时 → kill+重试；超限标 error”；实现是 `Spawn` 等 `ReadyTimeout` 后返回错误并由 app `stop`，**manager 内部不重试**；退避重启只覆盖“进程/driver 已退出”的路径。→ 待核对是否需要把 ready 超时并入 restart 计数。
2. **hub 重启不自动 resume**：DB 有 session_id 与 agent 记录，但 `app.Start` 不做 agent reconciliation，也不自动 `Spawn`；需要 boss/前端再点 start 才恢复（D1 §5.2 的设计是“hub 重启后按 sessionId resume”，但未定义自动/手动触发）。E9 只验证数据完好。
3. **agent 状态残留**：hub 崩溃后 DB 中 `starting/idle/running` 可能残留；虽然孤儿进程被清理，但状态不会回退到 stopped/error，UI 可能显示“运行中”而实际无进程。
4. **`stalled` 不可达**：设计有 stalled（回合超时/无响应），实现仅把回合超时映射为 error 事件/turn.end(timeout)，DB 状态不会进入 stalled（`StatusFromRuntimeEvent` 只认 runtime 上报的合法 status，而 supervisor 不发 stalled）。
5. **无 OTel/指标**：D2 §6/D5 的 `runtime.spawn/ready/send/turn/cancel` span 与 ready 延迟/重启次数/队列长度 metrics 未实现；排障依赖 slog + DB + `/meta`。
6. **events 丢弃**：`Manager.emit` 非阻塞丢弃（仅 warn），高负载/DB 慢时 SSE 与状态可能丢失事件；没有丢弃计数指标（review 建议补）。
7. **DSH 停止靠信号**：hub→插件无 stop 帧（D2 §3.1 未定义），`Stop` 直接 SIGTERM 进程组，host 是否优雅 dispose 依赖 dsh 自身；插件在途回合可能被硬中断（投递记录由 app/DB 兜底）。
8. **DSH 首次启动/插件升级在 ready 前同步执行**：`prepareDSH` 的 `dsh plugin add`（pnpm）最长受 `PrepareTimeout=180s` 限制，期间 Spawn 阻塞；失败会计入重启循环（可能反复安装）。`待核对`是否应在 hub 启动时全局预装/缓存。
9. **pid 兜底与复用风险**：driver 的 `agent.pid` 由 adapter 写入并在退出时删除；hub 崩溃后 `cleanupOrphans` 按该 pid 杀进程，若 pid 已被系统复用可能误杀（当前无进程名/cmdline 校验）。
10. **manager 运行状态与 DB 状态双真源**：`Runtime.State`（spawning/ready/.../crashed）与 `agents.status`（created/starting/idle/...）是两套枚举，映射只在 `StatusFromRuntimeEvent`；`Manager.State` 未暴露给 HTTP，UI 完全依赖事件投影。
11. **fake runtime 的边界**：`RuntimeFake` 只在 `AG_E2E_FAKE_RUNTIME=1` 时出现在 `/meta`，但 `AgentSpec.Runtime=fake` 在 manager 层始终可用；生产误配置可直接创建 fake agent（无第二道防护）。
12. **进程模型已按 D2 v0.3 实现（非偏差）**：无 adapter 子进程；driver 在 hub 内 goroutine（io.Pipe 帧），每 agent 只有 1 个外部 agent 进程；DSH 控制面在 hub 内 socket server。`runtime.Detect`（runtime 包）与 `infra/detect` 重复、前者的 `DetectRuntimes` 无调用（见 24 §9）。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- **manager 启动**：`Spawn` 构造 AgentSpec → 创建 `<agentDir>/prompt/*` 并写 adapter config（0600，prompt 不进 config）→ 非 DSH 走 `driverproc.go` io.Pipe + `go driver.Run`；DSH 走 per-agent DSH_HOME + 插件安装/版本校验 + socket 握手；
- **发送**：`SendWithRequestID` → supervisor 有界 requestId 去重 → driver frame 带 traceparent；DSH 断线时入 bounded queue（超限 BUSY，grace 内重连 flush，否则 stalled）；
- **回合/停止**：driver 自己 spawn vendor CLI（写 agent.pid）；stop 用 ctx 取消（in-process）；崩溃退避重启（上限）+ session resume；孤儿清理 host.pid/agent.pid/legacy adapter.pid；有界并发/队列；
- **观测**：`runtime.send` span；事件带 SessionID/RuntimeVersion/TurnID/Traceparent；日志落 `logs/{adapter,dsh}-<agentId>.log`；
- **真机结果**：Claude/Codex PASS（Claude 需 MCP allowlist；Codex 需 `default_tools_approval_mode=approve`），DSH 缺 model/provider 时 `RUNTIME_CONFIG_REQUIRED`，Pi 外部阻塞。
