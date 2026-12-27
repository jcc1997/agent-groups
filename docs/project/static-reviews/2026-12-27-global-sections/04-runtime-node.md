# 04 Runtime / Node / 适配器静态 review

基线：`issue-10-integration` @ `ce38abc4`（只读）。本文件只记录静态代码审查结论，未修改基线、未跑完整验证、未做真实试跑。

## 覆盖范围与方法

- 范围：
  - `internal/runtime`（`manager.go`、`supervisor.go`、`port.go`、`driverproc.go`、`dsh.go`、`errors.go`、`prompt.go`、`detect.go`、`fakeruntime.go`/`fakescript.go` 仅 skim）；
  - `internal/runtime/adapters/{claude,codex,pi,opencode}`、`adapterutil`、`adapterproto`、`adapters.go`；
  - `internal/node`（`executor.go`、`ws.go`、`tool_output.go`、`images.go`、`models.go`、`update.go`、`node.go`、`keepawake.go`）；
  - `internal/nodewire`；
  - `internal/app` 节点/运行时协议面：`node_broker.go`、`nodeconn.go`、`runtime_events.go`、`node_reconciler.go`、`nodes.go`、`node_tools.go`、`turns.go`、`delivery_interrupt.go`，以及 `internal/hub/nodews.go`（节点 WebSocket 入口）；
  - DSH 插件 `plugins/dsh/lib/host-bridge.js` 只核对帧契约与 usage 部分。
- 方法：对照常驻 driver 生命周期（spawn/ready/restart/stop、session resume、turn 状态机、cancel/steer/followup、重连与事件顺序）、各 adapter 与 Node/Hub 的帧/超时/size 契约、Node 路径与 token 安全、并发与持久化竞态逐条读代码；对每个发现给出 file:line、触发条件与后果、建议、confidence。未重复已修复的 H-19 透传链路（`runtime.Event → nodewire → app` 已通），而是检查其上游产数缺口。
- 基线已确认的修复：H-19 的 usage 透传/持久化基线/`token_usage` 查询已在 `4e1295ba`/`b9d3f6ba` 合入；本文件不再重复报告该链路本身，只报「只有 OpenCode 产 usage」的新缺口（RT-03）。

## 发现清单

| ID | 严重级别 | 标题 | confidence |
|---|---|---|---|
| RT-01 | P1 | DSH 旧连接 `detachConn` 会失败新连接的在途请求并伪造 disconnected，且旧连接可重新接管 | high |
| RT-02 | P1 | Node `state.json` 并发写共享 `.tmp` 且锁外快照可回退，重启后 seq/session 回退导致重复投递 | high |
| RT-03 | P1 | `turn.finished.usage` 只有 OpenCode 产出，Claude/Codex/Pi/DSH 的 `token_usage` 恒为 0 | high |
| RT-04 | P1 | Codex `error` 通知的 `willRetry:true` 被当不可恢复 error，瞬时可重试错误把 Agent 钉死在 error | high |
| RT-05 | P1 | runtime 崩溃后自动重启成功，但 Hub 状态 / Node `turnActive` 不收敛（stuck running/error、永不 idle sleep） | medium-high |
| RT-06 | P2 | Codex 子进程未 `Setpgid`，`kill(-pid)` 失效，崩溃/杀进程时子进程树泄漏 | high |
| RT-07 | P2 | in-process driver reader 遇 >8MiB 行或读错误静默退出，supervisor 不知情，Agent 卡死 | high |
| RT-08 | P2 | Claude 旧进程 stdout 行未按进程代际隔离，cancel/超时后旧 `result` 可提前结束新 turn | high |
| RT-09 | P2 | DSH unix socket 写无 deadline，`stop`/`Close` 可能永久阻塞；`Close` 不主动关活跃连接 | medium-high |
| RT-10 | P2 | Node 图片落盘走 `MkdirAll`+`Rename` 跟随 symlink，agent 可把写入重定向到 workspace 外 | high |
| RT-11 | P2 | `handleReady` 绕过终态守卫，迟到的 ready 可把 stopped/crashed supervisor 复活为 idle | medium |
| RT-12 | P2 | `Manager.Spawn` check-then-act 并发可建两个 supervisor；alive 时静默忽略新 spec/session | high |
| RT-13 | P2 | OpenCode 在事件循环里同步 `postPrompt`（30s，`context.Background`），阻塞 cancel/timeout/stop，且超时预算 > Hub/Manager 20s | high |
| RT-14 | P2 | Codex 可重试 TURN_TIMEOUT 后紧跟 `interrupted` 的 `turn.end`，把 supervisor 连续超时计数清零，永不升级 | high |
| RT-15 | P2 | Reconciler 自动取消走无条件 `runtime.Cancel`，未绑定 turn token，可能取消新 turn | medium |
| RT-16 | P3 | `nodeBroker.CancelTurn` 丢弃 ack 的 `Cancelled` 字段，永远返回 `cancelled=true` | high |
| RT-17 | P3 | Pi 会话 hint 文件 + 退化到固定 `--session-id <agentId>`，reset-session 可能恢复旧会话 | medium |
| RT-18 | P3 | Node Executor 对未校验/未知 agentId 先建队列与常驻 worker，且 `e.queues`/`e.agents` 从不回收 | high |
| RT-19 | P3 | Manager / Node Executor / Hub broker 三层事件通道满即静默丢弃（含 turn.finished） | medium |
| RT-20 | P3 | 平台：整个 runtime/node 依赖 unix `Setpgid`/`syscall.Kill` 且无 build tag，Windows 不可编译且未声明 | high |

---

### RT-01（P1）DSH 旧连接 `detachConn` 会失败新连接的在途请求并伪造 disconnected，且旧连接可重新接管

- 证据：`internal/runtime/supervisor.go:872-885`（`detachConn`）、`internal/runtime/supervisor.go:889-900`（`attachConn`）、`internal/runtime/supervisor.go:112-127`（`handleDSHFrame` 的 `ready` 分支）、`internal/runtime/manager.go:752-759`（连接 reader 退出时无条件 `c.sup.detachConn(c)`）。
- 触发条件与后果：
  1. 插件断线重连时，新连接 `ready` → `attachConn(new)` 把 `s.conn` 换成 new 并关闭 old；old 连接的 `handleDSHConn` reader 随即退出并调用 `detachConn(old)`。`detachConn` 只对 `s.conn == conn` 做了保护（不清空 new），但 **没有** 用同一条件保护后面的 `emit(status:"disconnected")` 和 `failPending(...)`。于是旧连接退出会广播一个假的 `disconnected`，并把新连接上正在等待 ack 的 `deliver`/`cancel` pending 全部失败为 `DELIVER_TIMEOUT (delivery unknown)`。Hub 会认为未被接受而重试，实际新连接可能已接受并执行 → 重复 turn。
  2. `handleDSHFrame(conn, frame)` 全程不校验 `conn == s.conn`：被替换的旧连接如果迟到一帧 `ready`（或 `deliver_result`/`event`），`ready` 分支会再次 `attachConn(old)`，把新连接踢掉；旧连接的事件/结果也会进入状态机。两条连接同时调用 `handleRuntimeEvent` 还会并发写无锁的 `retryableTimeoutStreak`（`supervisor.go:82,1004-1006`）。
- 建议：`detachConn` 仅在 `s.conn == conn` 时清空、emit disconnected、failPending；非当前连接的 detach 静默关闭。`handleDSHFrame` 入口校验连接仍是当前连接（除首次 ready 前握手外），ready 只允许当前连接或显式顶替并关闭旧连接；对 per-agent reader 状态加锁或保证单 reader。
- confidence：high（代码路径确定；触发只要求「重连 + 旧连接关闭与新投递并发」，重连是设计内常态）。
- 是否核对：已静态核对；未跑真实重连复现。

### RT-02（P1）Node `state.json` 并发写共享 `.tmp` 且锁外快照可回退，重启后 seq/session 回退导致重复投递

- 证据：`internal/node/executor.go:1330-1374`（`persistState`：锁内只拷贝到局部 `p`，解锁后在 `:1364-1372` 固定写 `state.json.tmp` 再 rename）；并发调用者：`observeEvent` 在单独事件循环 goroutine 调 `persistState`（`executor.go:1568-1570`）、per-agent worker 在 `handleDeliver`/`handleStart`/`handleStop`/`runIdleSleep` 调用（`executor.go:1153-1155, 945, 1200, 1483`）、`StopAll` 在另一 goroutine 调用（`executor.go:548-550`）。
- 触发条件与后果：
  1. 同一个 agent 的 worker 与事件循环（或 `StopAll`）几乎同时 `persistState`：两者都 `os.WriteFile("state.json.tmp")`（truncate 同一文件），随后各自 `os.Rename`。可导致 rename `ENOENT`、读到半截/混合 JSON，或留下旧内容。
  2. 更严重的是快照顺序：每个调用者在锁内拍快照后释放锁再写盘，落盘顺序不受锁顺序约束。事件循环可拿着 `lastAppliedSeq=N-1` 的旧快照在 worker 写完 `lastAppliedSeq=N` 之后 rename 覆盖，`state.json` 回退。Node 重启后 `loadPersistedStates` 得到旧 seq，Hub 重放 `seq=N` 的 delivery 时 Node 判 `N > lastAppliedSeq` 而再次 `Manager.Send` → 重复 turn/重复消息，破坏 M6.5「at most once」承诺。session 回退同理。
- 建议：per-agent（或全局）state 写序列化，且在同一临界区完成「快照 + 写唯一临时文件（`os.CreateTemp`）+ rename」，或使用单调版本号拒绝旧快照覆盖；临时文件名必须唯一。
- confidence：high（并发调用点与固定 tmp 名均可直接看到）。
- 是否核对：已静态核对代码路径；未构造竞态测试复现。

### RT-03（P1）`turn.finished.usage` 只有 OpenCode 产出，Claude/Codex/Pi/DSH 的 `token_usage` 恒为 0

- 证据：
  - 消费端已打通：`internal/app/runtime_events.go:42-55` 读取 `ev.Usage` 并累计；`internal/runtime/adapters/opencode/opencode.go:1557-1559` 是唯一在 `turn.end` 里写 `usage` 的 adapter；
  - Claude：`claude.go:66-84` 的 `claudeEvent` 根本没有 `usage` 字段（Claude CLI stream-json `result` 自带 `usage`/`modelUsage`），`claude.go:1143-1151` 的 `turn.end` 也无 `usage`；
  - Codex：`codex.go:1069-1108` 的 `onTurnCompleted` 不写 `usage`，也没有处理 Codex 的 token usage 通知；
  - Pi：`pi.go:672-689`、`705-721` 的 `agent_settled`/超时 `turn.end` 不写 `usage`，也未解析消息里的 usage；
  - DSH：`plugins/dsh/lib/host-bridge.js:703-716` 的 `turn/end` 只转发 `turn/reason/durationMs`，没有 `usage`。
- 触发条件与后果：任何 Claude/Codex/Pi/DSH agent 运行后，H-19 引入的 `agent_token_usage` / `turn record usage` / MCP 工具 `token_usage` 都返回 0（无记录），而只有 OpenCode 有数。Boss 已明确 token 消耗是唯一成本指标；这会让按 runtime 的观测与 Agent 自查结果系统性失真（看起来像 0 token）。
- 建议：按各 runtime 真实协议补齐 usage 计算并由 adapter 放入 `turn.end.data.usage`：Claude `result.usage`（含 cache_read/cache_creation）按 turn 直接取；Codex 处理 app-server 的 token usage 通知 / turn 结果中的 usage；Pi 解析消息 usage 或按其会话累计差值（同 OpenCode 的基线方式+持久化）；DSH 插件在 `turn/end` 带 usage。补齐后为各 adapter 增加 usage 契约测试；文档中不要把该功能写成「所有 runtime 已支持」。
- confidence：high。
- 是否核对：已 grep 全仓确认除 OpenCode 外没有其它 `usage` 生产者；未跑真实 CLI 校验字段格式。

### RT-04（P1）Codex `error` 通知的 `willRetry:true` 被当不可恢复 error，瞬时可重试错误把 Agent 钉死在 error

- 证据：`internal/runtime/adapters/codex/codex.go:1188-1207`（解析 `willRetry` 但只放进 data，仍调用 `a.emit.Event("error", map{"code":..., "message":...})`，没有 `retryable`/是否忽略）；`internal/runtime/supervisor.go:1034-1072`（`handleRuntimeEvent` 的 `error` 分支只读 `data["retryable"]`，默认 false，`ErrorRecoverable=false`）；`internal/domain/agents/agents.go:80-81`（`error` 状态只能转 `starting/stopped/archived`，不能自行回到 running/idle）。
- 触发条件与后果：Codex app-server 在流式请求失败会先发 `{"method":"error","params":{"willRetry":true,...}}` 然后自行重试。adapter 把它变成一条不可恢复的 `status=error`；Hub `applyRuntimeStatus` 将 agent 写成 `error`。之后即使 Codex 重试成功并完成 turn，`turn.started`/`turn.finished` 触发的 `running`/`idle` 不在 `error` 的合法迁移里（`agents.go:63-86`），Agent 仍被钉在 `error`，后续自动投递/唤醒（`autoWakeStatus` 不含 error）全部拒绝，必须人工 retry/restart。`willRetry:false` 才应作为错误处理。
- 建议：`willRetry=true` 时不发 `error` 事件（或发 `retryable:true` 的非终态信号/仅 status 进度）；只有 `willRetry=false` 才发不可恢复 error。顺带核对 Pi `agent_end willRetry` 与 Pi `error` record 的语义一致。补一条 codex fake 测试。
- confidence：high。
- 是否核对：已静态核对 codex 通知形状与 Hub 状态机；未用真实 codex 复现。

### RT-05（P1）runtime 崩溃后自动重启成功，但 Hub 状态 / Node `turnActive` 不收敛（stuck running/error、永不 idle sleep）

- 证据：
  - `internal/runtime/supervisor.go:419-457`：`runOnce` 失败/崩溃后 supervisor 只 `failPending`、`setState(Spawning)`、`emit(EventStatus{Status:"restarting"})`，然后重启；不会补发 `turn.finished`。
  - `internal/runtime/supervisor.go:571-608`：重启成功后的 `handleReady` 因为 `readyOnce` 已用，只发 `EventStatus{Status:"ready"}`（不是 `EventReady`）。
  - `internal/app/agents.go:102-117` + `internal/domain/shared/types.go:69-78`：`StatusFromRuntimeEvent("status","restarting"/"ready")` 都返回 `""`（`ready` 不是合法 agent status），所以 DB 里的 `running` 永远不会因重启收敛到 `idle`；若崩溃路径里有 adapter 发了不可恢复 `error` 事件（例如 Codex `onProcExited` 的 `ErrorEvent("RUNTIME_EXITED")`、Pi `onChildExit`、OpenCode `handleServerExit` 的 `finishTurn` 错误事件），DB 会变成终态 `error`，即使 supervisor 随后把进程拉起来也不再接受投递。
  - `internal/node/executor.go:1532-1558`：`observeEvent` 只在 `EventTurnStarted`/`EventTurnFinished`/`EventFatal` 维护 `st.turnActive`；崩溃重启过程中没有这些事件（`EventStatus restarting/ready` 不处理），`turnActive` 永久保持 true。`maybeArmIdle`（`executor.go:1400`）和 `runIdleSleep`（`executor.go:1451`）都要求 `!turnActive`，因此该 agent 的 idle sleep 永远不再触发；`HealthDigest`/`Snapshot` 也一直报 busy（直到下一次投递真的产生 turn.finished 才会清掉）。
- 触发条件与后果：任何 driver/外部进程在 turn 进行中崩溃（opencode server 退出、codex app-server crash、pi exit 等）。supervisor 重启成功后 Hub DB 仍显示 `running`（或 `error`），Node 认为 turn 仍活跃 → 不再自动休眠、健康/工作指示错误，严重时 Agent 停摆需人工恢复。
- 建议：supervisor 在 `runOnce` 返回错误时合成 turn 终止或明确状态事件（例如 `turn.finished reason=error` + 对有自动重启的情形发可恢复 `stalled` 而非终态 error；`handleReady` 的非首次 ready 也应触发 Hub 状态收敛/重算）；Node `observeEvent` 在 `EventStatus error/stalled/fatal/restarting/ready` 时按后端 `State` 校正 `turnActive`；adapter 崩溃发出的错误事件若 supervisor 会自动重启，不应标成 `ErrorRecoverable=false` 的 terminal error。
- confidence：medium-high（supervisor/Node 侧状态机静态确定；具体某次崩溃是否先产生 terminal error 取决 adapter 路径）。
- 是否核对：已静态核对；未跑真实崩溃重启。

### RT-06（P2）Codex 子进程未 `Setpgid`，`kill(-pid)` 失效，崩溃/杀进程时子进程树泄漏

- 证据：`internal/runtime/adapters/codex/codex.go:515-537` 创建 `exec.Command(a.cfg.CodexBin, ...)` 后只设置 `Dir/Env`，**没有** `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`（对比 `claude.go:642`、`pi.go:460`、`opencode.go:855`、`dsh.go:307` 都设置了）；但 `codex.go:312-325`（`finish`）与 `codex.go:332-341`（`killAgentProcess`）都用 `syscall.Kill(-pid, SIGTERM/SIGKILL)` 杀进程组；`internal/runtime/manager.go:853-863` 的 `signalProcess` 同样优先 `Kill(-pid)`。
- 触发条件与后果：codex 不是进程组 leader 时 `Kill(-pid, ...)` 返回 ESRCH，只剩 `cmd.Process.Signal/Kill` 杀到 app-server 本身。app-server 派生的 shell/工具子进程、以及强杀（SIGKILL、panic containment、`killAgentProcessFromPIDFile` 兜底）时的子进程会成为孤儿继续运行（可能继续改 workspace、占用资源）。manager 的孤儿清理 (`manager.go:787-822`) 也只能杀记录到的主 pid。
- 建议：在 `spawnCodex` 设置 `SysProcAttr{Setpgid: true}`（其他 adapter 已如此）；并核对其它直接用 `syscall.Kill(-pid)` 的位置是否都有对应 Setpgid；补一条进程组测试。
- confidence：high。
- 是否核对：已静态核对所有 `SysProcAttr` 与 `Kill(-pid)` 调用点。

### RT-07（P2）in-process driver reader 遇 >8MiB 行或读错误静默退出，supervisor 不知情，Agent 卡死

- 证据：`internal/runtime/adapterproto/adapterproto.go:219-243`（`LineDecoder` 用 `bufio.Scanner`，上限 8MiB；超限返回 `bufio.ErrTooLong`）；`internal/runtime/driverproc.go:242-257`（`readDriverFrames` 遇任何错误只 `log.Debug` 后 `return`，没有通知 supervisor）；`internal/runtime/driverproc.go:146-186`（`runOnceDriver` 仅等 `done`/`stopCh`/`rootCtx`，reader 退出后 driver 的 `outW.Write` 会被无人读取的 `io.Pipe` 永久阻塞）；事件源无截断：如 `codex.go:1242-1248` 发完整 `item.Text`、`claude.go:1017-1023` 发完整 assistant 文本、`claude.go:1137-1139` 发完整 fallback 文本。
- 触发条件与后果：driver 发出一条 `event` JSON 行 >8MiB（长 tool 输出回显/超长 assistant 文本，或 adapter 未来的大字段），reader 退出 → driver 的 run loop 阻塞在 `Emitter.Encode` 写 pipe → 后续发送的 `send` frame 也因 `writeDriverFrame` 写 `io.Pipe` 无人读而阻塞；supervisor 仍处 Running，直到 Hub 20s/3min 超时也只会报 `DELIVER_TIMEOUT`，无法自愈；cancel 同样超时（读不到 ack）。同理 driver 侧 `codex.go:560-580` 等 scanner 错误（如 codex 32MB 行超限）也静默，不产生 fatal/exit。
- 建议：`readDriverFrames` 退出时视同 driver 失败（记录 error、`cancelDriverRuntime`、`failPending`、触发 supervisor 重启/状态转换）；对 adapter 事件中的大文本做上限截断（复用 `adapterutil.Truncate` 或按字节截断）并对超大行给出 protocol error；统一 driver 两侧 scanner 错误向 run loop 上报。
- confidence：high（机制确定；触发需 >8MiB 事件，概率中低但后果是永久挂死）。
- 是否核对：已静态核对 pipe/scanner 行为；未构造 >8MiB 用例。

### RT-08（P2）Claude 旧进程 stdout 行未按进程代际隔离，cancel/超时后旧 `result` 可提前结束新 turn

- 证据：`internal/runtime/adapters/claude/claude.go:566-668`（每次 `spawn` 启动新的 `pumpClaudeStdout`，但都写入同一个 `a.claudeLines` channel，行上无 gen 标记）；`claude.go:671-686` 不区分进程；`claude.go:981-993`（cancel 走 `dropCurrentProc`，仅异步 SIGTERM 旧进程，立刻 `finishTurn`）、`claude.go:1155-1165`（timeout 同样 `dropCurrentProc`）；`claude.go:1226-1233`（`dropCurrentProc` 只置 `a.proc=nil`，旧进程尚有最长约 2s 存活并继续输出）；`claude.go:1048-1111`（`handleClaudeResult` 不检查事件来源进程 gen，直接对当前 `a.turn` 调 `finishTurn`）。对比 `handleProcExit` 有 `ev.gen` 检查（`claude.go:1168`）。
- 触发条件与后果：turn T1 被 cancel/timeout 后立即来 T2（或队列里有下一条），新 `spawn` 已启动且 `a.turn=T2`；旧进程在退出前吐出的 `assistant`/`result` 行被 run loop 正常处理：`result` 会把 T2 提前 `finishTurn("completed"/"error")` 并 `dispatchNextQueued`，旧 `assistant` 文本也会算进 T2。`system init` 的 `session_id` 也可能覆盖 `a.sessionID`（`claude.go:1004-1008`）。导致 turn 归属错乱、消息丢失/提前结束。
- 建议：`procHandle` 带 gen 给 stdout 行打标（如 `claudeLine{gen, data}`），`handleClaudeLine`/`handleClaudeResult` 丢弃 `gen != currentGen` 的行；cancel/timeout 后在旧进程退出或明确隔离前不要复用其输出。
- confidence：high。
- 是否核对：已静态核对；未跑真实 claude cancel+resend 复现。

### RT-09（P2）DSH unix socket 写无 deadline，`stop`/`Close` 可能永久阻塞；`Close` 不主动关活跃连接

- 证据：`internal/runtime/manager.go:688-695`（`dshConn.write` 在 `c.mu` 下直接 `enc.Encode`，无 `SetWriteDeadline`，也不接收 ctx）；`internal/runtime/dsh.go:215`、`dsh.go:259-265`（`sendDSH` 写帧不随 ctx/RequestTimeout 超时）；`internal/runtime/supervisor.go:750-760`（`stop()` 在信号进程之前同步 `conn.write(error frame)`）；`internal/runtime/manager.go:491-520`（`Close` 只关闭 listener，不主动关闭各 supervisor 的活跃 `dshConn`；随后 `m.wg.Wait()` 等所有 `handleDSHConn` 返回）。
- 触发条件与后果：插件进程卡死/不再读 socket，使 unix socket 发送缓冲满：`sendDSH` 的 `Write` 阻塞超过调用方 ctx（`waitReply` 的 ctx 超时无法打断已阻塞的 `Write`），`stop` 永久卡在写 error frame，`Manager.Close` 永远等不到连接 reader 退出。`handleRuntimeEvent` 等也可能因 `c.mu` 卡住。属于句柄/goroutine 泄漏与退出挂死风险。
- 建议：每次 `write` 根据调用 ctx/RequestTimeout 设置 `SetWriteDeadline`（在 `c.mu` 下），写失败/超时关闭连接；`stop` 写帧用短超时且不阻塞主流程，之后直接关闭 conn；`Manager.Close` 遍历 supervisor 关闭当前 `dshConn`（并破除 `io.Pipe` 等），再 `wg.Wait()`。
- confidence：medium-high（网络阻塞条件明确，触发依赖插件卡死）。
- 是否核对：已静态核对写路径与 Close 顺序；未实测卡死。

### RT-10（P2）Node 图片落盘走 `MkdirAll`+`Rename` 跟随 symlink，agent 可把写入重定向到 workspace 外

- 证据：`internal/node/images.go:87-121`：`writeAgentImage` 直接 `os.MkdirAll(filepath.Join(dir, ".agent-groups", "images"), 0700)`（`:92-94`），`os.CreateTemp(imagesDir, ...)`、`os.Chmod(tmp)`、`os.Rename(tmp, path)`（`:100-119`），全程没有 `os.Root`/`Lstat` 校验；对比同包 `tool_output.go:162-192, 354-372` 已经用 `os.Root` + `Lstat` 防止 `.agent-groups`、其子目录以及目标路径经 symlink 逃出 workspace。另外 `injectDeliveryImages`（`images.go:46-83`）会在每条带 Hub 图片 URL 的 delivery 上触发这些写。
- 触发条件与后果：agent 可在自己的 workspace 内把 `.agent-groups/images` 换成指向任意目录的 symlink（或该目录本身被替换）；下一条包含 Hub 图片 URL 的 delivery 到达时，Node 进程（在 workspace 外权限）会把 `img_*.png` 写到 symlink 目标目录，形成受控文件名/扩展名（内容为 Hub 图片池字节）的越界写入；可覆盖目标目录下同名 `img_*.ext` 文件。与 tool_output 已修的路径安全不一致。
- 建议：复用 `tool_output.go` 的 `os.Root`/`ensurePrivateRootDir` 模式写图片，禁止 images 目录及其组件为 symlink；同时给图片文件加大小/数量保留策略（目前只增不减），并考虑每张图的下载超时。
- confidence：high（代码路径明确；利用需要 agent 能在 workspace 创建 symlink，这正是 Node 路径隔离要防的场景）。
- 是否核对：已静态核对；未实际构造 symlink 复现。

### RT-11（P2）`handleReady` 绕过终态守卫，迟到的 ready 可把 stopped/crashed supervisor 复活为 idle

- 证据：`internal/runtime/supervisor.go:511-521`（`setState` 对 `StateStopped/StateCrashed` 做了终态不可复活守卫）；`internal/runtime/supervisor.go:571-598`（`handleReady` 直接在锁内 `if s.state != StateRunning { s.state = StateIdle }`，绕过 `setState` 的终态守卫，也不检查 `stopping`）；`internal/runtime/manager.go:295-301`（`Spawn` 看到 `existing.alive()`（`alive` 仅判断非 stopped/crashed）会直接 `waitReady` 而不重新启动进程）。
- 触发条件与后果：DSH 连接 reader goroutine 与 `run` goroutine 并发；`stop()` 等待 `endedCh` 返回后 state 已为 `Stopped`，此时旧连接若恰好送来一帧 `ready`（在进程被杀/连接关闭前的窗口），`handleReady` 将其改为 `StateIdle`。随后再次 `Spawn` 同一 agent 会认为 existing 仍 alive，`waitReady` 立即返回 nil（`readyCh` 已关闭），但实际没有运行中的 Host/driver → agent 显示 started 却没有进程；`State()`/`ActiveTurn`/调度也会误判。
- 建议：`handleReady` 走 `setState(StateIdle)` 或显式检查 `stopping`/终态并丢弃；ready 处理与 stop 串行化（由 supervisor 主循环处理或加状态机锁）；`Manager.Spawn` 对 alive 但无有效运行代的 supervisor 做验证。
- confidence：medium（窗口竞态依赖时序；状态机和入口条件确定）。
- 是否核对：已静态核对；未复现时序。

### RT-12（P2）`Manager.Spawn` check-then-act 并发可建两个 supervisor；alive 时静默忽略新 spec/session

- 证据：`internal/runtime/manager.go:295-309`：`existing := m.agent(...)`、`existing.alive()`、`m.agents[id] = sup` 分两次加锁（`m.agent` 与后面的 `m.mu.Lock`），中间没有占位/单飞；`internal/runtime/driverproc.go:31-80`（`driverConfig` 在启动时一次性读取 `spec`，运行中不会更新）；`internal/node/executor.go:919-944`（`handleStart` 调用 `backend.Spawn` 成功后把新 `rspec`/session 记入 `st.spec`/`st.sessionID` 并返回旧 `backend.SessionID`）。
- 触发条件与后果：
  1. 两个并发 `Spawn`（如 Hub `autoWakeAgent` 与手动 Start 竞态、或 hub 重试）都看到没有 alive supervisor，各自 `newSupervisor` 并 `run`；后写 map 的把前者覆盖但前者的 `run`/外部进程继续存活无人管理 → 进程/goroutine 泄漏、两个 Host 同时连同一 token/session。
  2. 对已 alive 的 supervisor 再次 `Spawn` 新 spec（更新 systemPrompt/skills/model/session reset）会直接 `waitReady` 返回 nil，旧配置/旧 session 继续运行；Node `handleStart` 还把新 `rspec` 记入 `st.spec` 并把旧 session 回报给 Hub，造成状态与真实进程不一致。
- 建议：`Spawn` 用 per-agent 单飞锁/在 map 放占位 `spawning` supervisor，冲突时返回明确的「已存在」错误或按策略先 stop 再起；对已有 supervisor 比对 spec 关键字段（runtime/session/model/instructionDigest）决定 reuse 还是 restart；Node `handleStart` 若 spec 变化应显式 stop+spawn 或拒绝。
- confidence：high（并发窗口与 reuse 语义直接可见）。
- 是否核对：已静态核对；未写并发复现。

### RT-13（P2）OpenCode 在事件循环里同步 `postPrompt`（30s，`context.Background`），阻塞 cancel/timeout/stop，且超时预算 > Hub/Manager 20s

- 证据：`internal/runtime/adapters/opencode/opencode.go:1137-1142`（`postPrompt` 用 `context.Background()`，timeout `promptTimeout=30s`）；`opencode.go:1418-1434`（`startTurn` 在 `a.loop` goroutine 中同步调用它）；`opencode.go:1238-1247`（steer 同样同步）；`opencode.go:1163-1190`（`loop` 串行处理 `cmds`/SSE/timeout/stop）。上游超时：`internal/app/node_broker.go:29-30`（`nodeDeliverAckTimeout=20s`）、`internal/runtime/manager.go:228-230`（`RequestTimeout=20s`）。
- 触发条件与后果：OpenCode server `/api/session/{id}/prompt` 响应慢或挂住时，adapter 事件循环最多阻塞 30s：期间 SSE（turn 完成/工具事件/usage）、cancel 命令、idle timer 到期信号、stop/ctx 都无法处理；Hub/Node 在 20s 已判 `DELIVER_TIMEOUT`，重试的 send 排进 `cmds` 也在后面；若第一次 POST 实际成功，重试会再次 `postPrompt` → 重复 turn（虽然 OpenCode 可能按 delivery 去重？未提供 idempotency key）。死锁窗口内连 cancel 也无法执行。
- 建议：`postPrompt` 改为异步 goroutine 回投结果到 loop（与 interruptResults 模式相同），使用 ctx 可取消、超时 ≤ 上游 ack 预算；或至少缩短到 <20s 且支持 stopCh 取消；明确 prompt 请求幂等键。
- confidence：high（同步阻塞与超时常量确定）。
- 是否核对：已静态核对；未实测慢 server。

### RT-14（P2）Codex 可重试 TURN_TIMEOUT 后紧跟 `interrupted` 的 `turn.end`，把 supervisor 连续超时计数清零，永不升级

- 证据：`internal/runtime/adapters/codex/codex.go:629-651`（`timerTurnLimit` 先 `RetryableErrorEvent("TURN_TIMEOUT"...)`，然后发 `turn/interrupt`，5s 后再 forceEnd `turn.end reason=timeout`）；正常 codex 会在 interrupt 后很快发 `turn/completed`（status=interrupted），`codex.go:1069-1108` 将其转成 `turn.end reason="interrupted"`；`internal/runtime/supervisor.go:1001-1006`：`turn.finished` 时 `if reason != "timeout" { s.retryableTimeoutStreak = 0 }`。
- 触发条件与后果：codex turn 重复超时，但每次 interrupt 都会被 codex 正常确认为 `status=interrupted`（未走到 5s forceEnd）。每次 timeout 先让 `retryableTimeoutStreak++`，随即 `turn.finished reason=interrupted` 把它清零，`retryableTimeoutEscalationThreshold=3` 的升级（TURN_TIMEOUT_ESCALATED → terminal error）对 codex 永不生效；Agent 一直停在可恢复的 `stalled`/idle 循环，上游无法得到终态可见性（且与 Claude/OpenCode 的超时路径行为不一致）。
- 建议：在 adapter 侧 timeout 触发的 turn 结束事件里带明确的 timeout 标记（或 supervisor 记录「本 turn 由超时错误开启并在 turn.finished 时按是否超时决定是否保留 streak」，而不是依赖 reason 字面值）；补 conformance 用例覆盖「超时后 interrupted 完成」三次升级。
- confidence：high。
- 是否核对：已静态核对；未真实触发 codex 超时。

### RT-15（P2）Reconciler 自动取消走无条件 `runtime.Cancel`，未绑定 turn token，可能取消新 turn

- 证据：`internal/app/node_reconciler.go:490-496`（`action=="cancel"` 时 `a.runtime.Cancel(ctx, agent.ID)`）；`internal/node/executor.go:1251-1271`（无条件 cancel 直接 `backend.Cancel`，不带 `ExpectedTurnToken`）；`internal/app/node_broker.go:324-328` 已存在 `CancelWithToken` 分支（构造 `AgentCancel{ExpectedTurnToken}`），且 Node 侧 `handleCancel`（`executor.go:1223-1249`）与 runtime `CancelTurn` 已支持条件取消；但 `nodewire.AgentDigest`（`internal/nodewire/nodewire.go:215-225`）没有 `TurnToken` 字段，reconciler 拿不到 token。
- 触发条件与后果：reconciler 依据某个旧的 digest/投影判定 `agent_silent` 且 `TurnActive` 时，在心跳/证据刷新前刚好原 turn 结束、新 turn 开始（如排队 followup 自动启动），无条件 `hub.agent.cancel` 会把新 turn 取消，导致正常消息被打断。设计上 interrupt 路径强调「retries never cancel a newer turn」，自动恢复路径绕过了这个保护。
- 建议：在 `AgentDigest` 增加 `TurnToken`/`TurnRev`（或让 reconciler 从 broker projection 取 `TurnToken`），改用 `CancelWithToken`/条件取消；无 token/旧节点时不自动 cancel（或按保守策略只记录）。
- confidence：medium（竞态窗口依赖时序，但接口能力已存在却未用是明确的）。
- 是否核对：已静态核对；未复现。

### RT-16（P3）`nodeBroker.CancelTurn` 丢弃 ack 的 `Cancelled` 字段，永远返回 `cancelled=true`

- 证据：`internal/app/node_broker.go:308-317`（`CancelTurn` 调 `controlCommandToken` 成功后直接 `return true, nil`）；`internal/app/node_broker.go:339-373`（`controlCommandToken` 用 `_, err = b.sendAndWait(...)` 丢弃 ack）；而 Node 侧 `internal/node/executor.go:1223-1249` 在 `ExpectedTurnToken` 不匹配或 runtime 不支持条件取消时明确返回 `Ack.Cancelled=false`；`internal/runtime/dsh.go:719-721` 与 `supervisor.go:713-732` 也返回 `false`。
- 触发条件与后果：当前唯一调用点 `internal/app/delivery_interrupt.go:394-400` 忽略了返回的 `cancelled` 布尔，所以暂时不影响分支；但 `runtime` 的可选条件取消契约已经明确要求 `cancelled` 语义（`CancelTurn` 注释「mismatch is a no-op returning cancelled=false」），任何未来调用方/审计/UI 依据该返回值都会误判「已取消」。Node 的取消 ack 丢失了可观测性。
- 建议：`controlCommandToken` 返回 `(nodewire.Ack, error)`，`CancelTurn` 解析 `ack.Cancelled`（nil 用旧节点语义兼容返回 true 或 explicit unknown；false 必须返回 false）；给 broker CancelTurn 加单测。
- confidence：high。
- 是否核对：已静态核对；无行为回归影响说明见上。

### RT-17（P3）Pi 会话 hint 文件 + 退化到固定 `--session-id <agentId>`，reset-session 可能恢复旧会话

- 证据：`internal/runtime/adapters/pi/pi.go:362-379`（`pi-session-file.txt` 持久化在 agentDir，不随 session 变化/清除）；`pi.go:381-402`（`piArgs`：`cfg.SessionID` 非空且 hint 文件存在就优先 `--session <hint>`，即使 hint 对应旧 session；`cfg.SessionID == ""`（reset 后）则固定 `--session-id sanitizeName(AgentID)`）；`internal/app/m7_agents.go:84-91`（reset-session 清 DB session + broker session，但不会清 node agentDir 下的 pi hint 文件）。
- 触发条件与后果：Agent reset-session 后 Hub 传空 `SessionID`，Pi adapter 仍用同一 `--session-id <agentId>` 和旧 session dir；如果 Pi 在该 id 已存在时恢复旧会话（或新会话沿用旧 id），reset-session 变成 no-op 或上下文泄漏。即使 reset 有效，hint 文件也在下次任意 `SessionID` 切换时被优先使用，可能加载错误会话。该行为依赖 Pi CLI 对 `--session-id` 的语义（未真实试跑验证）。
- 建议：session hint 文件按主机下发的 `SessionID` 命名/校验，Hub 清 session 时通过 spec 指示（如空 session 时删除 hint 并生成随机 id 而不是 AgentID 常量）；在真实 Pi 上跑 reset-session 两轮 smoke 确认。
- confidence：medium（代码路径确定；Pi CLI exact behavior 未实测）。
- 是否核对：已静态核对；未真实运行 Pi。

### RT-18（P3）Node Executor 对未校验/未知 agentId 先建队列与常驻 worker，且 `e.queues`/`e.agents` 从不回收

- 证据：`internal/node/executor.go:585-633`（`Dispatch` 对 start/deliver/stop/cancel 先 `e.enqueue(strings.TrimSpace(p.AgentID), ...)`，agentID 的合法性/归属检查在 `handleStart`/`handleDeliver` 等 worker 内才做）；`executor.go:748-769`（`enqueue` 为每个新 key `newAgentQueue()` 并 `go e.worker(agentID, q)`，map 只增不减）；全文件无 `delete(e.queues/...)`。
- 触发条件与后果：Hub 发送畸形/空/未知 agentId 的命令（bug 或旧 Hub 重放）也会创建永久 goroutine 和 map 条目；正常但已删除/归档的 agent 队列也永久保留。长期运行或异常重放会累积 goroutine/内存；空 agentId 的坏命令还会把错误归到共享的 `queues[""]` 上。
- 建议：`Dispatch` 解析后先校验 agentId 格式与归属（可用轻量缓存/项目检查）再入队；为 worker 增加空闲回收（queue 为空且一段时间无任务时退出并删除 map entry）或 stop/archive 时清理。
- confidence：high（代码路径确定；实际量级取决于 Hub 是否发送非法 id）。
- 是否核对：已静态核对。

### RT-19（P3）Manager / Node Executor / Hub broker 三层事件通道满即静默丢弃（含 turn.finished）

- 证据：`internal/runtime/manager.go:258-269`（`emit` 非阻塞，满 512 丢事件并 Warn）；`internal/node/executor.go:1492-1501`（`outEvents` 512 满即丢）；`internal/app/node_broker.go:741-745`（`b.events` 512 满即丢）。
- 触发条件与后果：消费端慢（Hub 事件处理含 SQLite 写入、SSE、reconcile 等同步操作）或突发大量事件（如长 turn 的 text/status/tool 事件、多个 agent 同时完成）时，`turn.finished`/`turn.started`/`error` 可能与进度事件一起被丢弃。缺失 `turn.finished` 会让 `turns.go` 的 turn 记录/lastTurn/提醒逻辑、Node `observeEvent` 的 turnActive、Hub 状态机丢转移；虽然有 hello/reconcile 可在节点重连时兜底，但正常连接期没有重放。目前等待消费列表是单 goroutine 串行。
- 建议：控制面关键事件（turn.started/finished/error/fatal/ready）与可丢弃的进度事件（text/status phase）分级；关键事件使用阻塞发送并配短超时/背压，或在丢弃后触发一次快照/状态对账；至少对丢弃 `turn.finished` 打 error 级别指标。
- confidence：medium（丢弃行为确定；是否常发取决于负载）。
- 是否核对：已静态核对。

### RT-20（P3）平台：整个 runtime/node 依赖 unix `Setpgid`/`syscall.Kill` 且无 build tag，Windows 不可编译且未声明

- 证据：`internal/runtime/manager.go:824-863`（`syscall.Kill`）、`internal/runtime/adapters/{claude,codex,pi,opencode}`、`internal/runtime/dsh.go:307`（`syscall.SysProcAttr{Setpgid: true}`）、`internal/node/update.go:60`（`syscall.Exec`）、`keepawake_unix_test.go` 仅测试节点打 tag；仓库内 `internal/runtime`、`internal/node` 没有任何 `//go:build` 平台拆分文件，Windows 的 `syscall` 包没有 `Kill`/`Setpgid`，因此 `GOOS=windows` 编译会直接失败。
- 触发条件与后果：如果有人按「桌面工具」在 Windows 上构建 hub/node，会编译失败；或者未来有人误以为支持而增加交叉编译平台。`platform` 字段/文档只在设计上默认 macOS/Linux。
- 建议：明确在 README/CONTRIBUTING/发布脚本声明仅支持 darwin/linux；若要支持 Windows，为进程组/信号/Exec 抽平台实现并做 CI 构建矩阵门禁；至少添加一个 build tag 让不支持平台给出清晰编译错误。
- confidence：high。
- 是否核对：已核对没有 build 约束的平台文件；未实际跑 GOOS=windows 构建。

## 已核对良好项

- **Hub↔Node 认证与帧围栏**：节点 WebSocket 先 `NodeFromToken` 校验 token（revoked 拒绝，见 `internal/app/nodes.go:470-477`），hello 协议版本强校验，读限制 `nodewire.MaxFrameBytes=4MiB`（`internal/hub/nodews.go:58`）；每帧 epoch 栅栏与 heartbeat epoch 校验（`nodews.go:131-148`）；broker 对 ack/event/snapshot 统一做 node 存在/未撤销与 agent 归属（`agentOwnedByNode`，`node_broker.go:537-597`）；`filterSnapshotAgents` 防跨节点伪造投影。
- **线协议 allow-list**：`specToWire`（`node_broker.go:844-897`）只透传模型/提示词/skill/身份/单个 agent token/git 身份，不带 Hub Cwd/WorktreePath/通用 Env；`nodewire.AgentSpec` 注释与结构一致；token 不进日志（hub WS/节点端均未打印 payload，Node executor ack 错误经 `sanitizeError` 去 token 与本地路径，`executor.go:1825-1851`）。
- **Node 工具输出落盘**：`tool_output.go` 使用 `os.Root` + `Lstat` + `ensurePrivateRootDir` 拒绝 symlink 逃逸、`writeRootFileAtomic` 同目录临时文件 O_EXCL/0600/fsync/rename、并做由大小/数量/时间三限的清理；`Hub WriteToolOutput` 先查能力再发帧并做 frame 大小与 ack file 名校验（`node_broker.go:390-460`）。
- **OpenCode 权限与隔离**：`buildPermissionRules`/`permissionDecision` 对 workspace 外 read、`.agent-groups`/`auth.json`/`.ssh`/`.env` 敏感路径、bash（workspace-write 下拒绝）、own tool tmp 的 symlink 解析都做了拒绝/校验；`isOwnToolTmpResource` 要求 tmp root 本身解析到 workspace 内且目标在内（`opencode.go:2049-2338`）；`OPENCODE_DISABLE_PROJECT_CONFIG=1`、私有 `HOME`/`XDG_*`、仅 127.0.0.1 URL + 随机 Basic 密码、`sanitize` 脱敏（`opencode.go:735-752, 903-912, 2371-2396`）。
- **Claude/OpenCode / Codex MCP 配置**：不落明文 token（`${VAR}`/`{env:}`/`bearer_token_env_var`）；Codex auth/config 从用户目录只读复制到 0600 的 per-agent CODEX_HOME；Claude `--permission-mode` 不默认 `bypassPermissions`（ADR-0008），OpenCode `permissionMode` 默认 workspace-write/read-only 收紧。
- **Node 自更新校验**：平台/版本/path 前缀/Size/64-hex SHA256 校验，限流下载到临时文件、sha256+大小核对、chmod/fsync/rename，失败清理临时文件（`internal/node/update.go:150-270`）。
- **Node 生命周期/seq**：Node `handleStart` 不把 node 缓存 session 填回空 spec（尊重 Hub session 单一真相，`executor.go:895-909`）；delivery `seq` 持久化 checkpoint 在 ack 前写盘，重复 seq 从 state 应答且不唤醒 sleeping agent（`executor.go:1012-1040`）；idle sleep/worker FIFO 保证同 agent runtime 操作串行；`StopAll` 在 revoke 时停止全部 agent 并保存 state。
- **Hub interrupt/steer 语义与幂等**：`delivery_interrupt.go` 绑定 expectedTurnID 的条件取消、steer 拒绝 fallback followup、请求 id 幂等与 degraded 语义完整；OpenCode 新 usage 基线含持久化 `usage.json` + 跨重启恢复、取消/超时后 stale barrier 防重复计数（H-19 修复主体正确；上游产数缺口见 RT-03）。
- **DSH 环境与配置**：`sanitizedEnv` 过滤宿主 `AG_*`/`DSH_*`，profile patch 写文件前检查 manager-owned 标记、YAML/URL 安全过滤（`yamlSafe`/`urlSafe`），`redactSecrets` 用于 host log tail 与命令输出（`dsh.go:547-662`）。
- **Node 模型发现**：`opencode models --standalone` 10s 超时 + 输出 cap + 单飞锁 + 缓存 TTL，错误脱敏（`models.go:146-290`）；Node WS 通过 epoch/附加 frames 兼容旧节点（新字段均 omitempty，`nodewire` 协议版本保持 1）。

## 局限

- 纯静态阅读，未修改基线、未跑 `make verify`/测试、未做真实 runtime smoke；RT-01/02/05/11/15 等竞态与恢复结论来自代码路径分析，真实触发概率/顺序需并发测试或故障注入验证。
- 未完整审计 `fakeruntime.go`/`fakescript.go`（测试/E2E 专用）、`keepawake` 细节与 DSH 插件全部 862 行 JS（只核对了帧/ready/usage 契约）；`internal/app` 的 delivery/delivery_interrupt、`node_tools`、`node_models` 只在与 runtime/node 协议相交处核对，业务权限/UI/SQLite schema 不在本 section。
- 平台差异只做代码层判断（Windows 不可编译）；未在 Linux 上核对 `os.Root`/`Setpgid` 行为是否有差异。
- 部分 vendor CLI 语义（Pi `--session-id` 复用行为、Claude stream-json `result.usage` 字段名、OpenCode SSE `usage.updated` 与 `execution.succeeded` 的严格顺序）需在真实版本上确认，对应项已标 confidence=medium 或只在建议中提及。
