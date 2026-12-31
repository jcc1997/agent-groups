# Runtime 与执行节点

Agent Groups 支持的 runtime 及当前状态。接入规范见 [runtime-integration-standard.md](runtime-integration-standard.md)。

| Runtime | 接入方式（当前标准） | 状态 | 备注 |
|---|---|---|---|
| **Claude Code** | 长驻 `claude -p --input-format stream-json --output-format stream-json` | 已符合常驻标准 | 使用本机 `claude` CLI 登录态；per-agent workspace；权限模式映射见下 |
| **Codex** | 长驻 `codex app-server` JSON-RPC | 已符合常驻标准 | `codex login`；每 agent 独立 `CODEX_HOME`，只读复制用户配置；thread sandbox 跟随权限模式（见下） |
| **Pi** | 长驻 `pi --mode rpc` | 已符合常驻标准；真实两轮 / 忙时 steer / cancel 已验证（2026-12-28） | provider 凭据走 hub/node 环境变量；usage 汇总回合内 `turn_end` 的 message/toolResults usage |
| **DSH** | 长驻 DSH Host + plugin（Unix socket） | 已符合常驻标准 | 由 DSH 插件控制面连接；per-agent `DSH_HOME`；provider 凭据走环境；usage 由插件汇总回合内 `assistant/message` step usage |
| **OpenCode** | 长驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（v2 HTTP API + SSE） | 已符合常驻标准（M10 完成，`c8fbab9`） | 见下方「OpenCode 现状」 |
| `fake` | 进程内假 agent | 仅测试/开发 | `AG_E2E_FAKE_RUNTIME=1`；不调用模型，不可作为正式 runtime |

## 通用约定

- **per-agent 常驻 driver**：一个长驻 agent 进程/连接跨多轮复用；同一 agent 同时只跑一个 turn；支持 cancel/followup/steer、超时、崩溃恢复、stop→start 续同一 session（不支持时在能力里明确标注）。
- **隔离**：每 agent 独立 workspace、HOME/XDG、runtime home 与凭据；token/provider key 只走 env 或 0600 文件，不写 config/日志/仓库。
- **协议 DTO 单一来源（B2）**：跨 runtime / Node / adapter 共享的 `AgentSpec` / `Event` / `Skill` 唯一定义在 `internal/protocol`（v1 wire JSON 字段名与 `omitempty` 不变）；`runtime.AgentSpec`、`nodewire.AgentSpec`、`adapterproto.Config` 嵌入复用，边界只映射本地字段（runtime 的 Cwd/Env/WorktreePath/InstructionDigest、wire 的 Token/git 身份、adapter 配置的 mcp/limits 形状与仅内存的 Env/prompt/skills）。`adapter-config.json` 仍不含 Env、secrets、SystemPrompt/Guidance/Skills；新增共享字段只改 `internal/protocol`，由字段穷举映射测试守住。
<<<<<<< HEAD
- **指令与 MCP**：平台组装的 system prompt/instructions（固定 L0 + persona + prompt-mode skills + hardRules）必须注入；平台 MCP endpoint 以 remote/MCP 配置接入（78 个工具），模型不靠 shell/curl 绕过。
=======
- **指令与 MCP**：平台组装的 system prompt/instructions（固定 L0 + persona + prompt-mode skills + hardRules）必须注入；平台 MCP endpoint 以 remote/MCP 配置接入（76 个工具），模型不靠 shell/curl 绕过。
>>>>>>> 96c89cb1 (feat(requests): unified pending-requests read model + pending_requests tool + dashboard API (#92 P2b))

- **指令/skill 变更下一轮生效（8-T3）**：skill/prompt/人格/选择变更不再 Stop→Start 重载常驻 runtime，也不打断当前回合；下一次真实投递（普通消息 envelope 或 system/notice 文本）会按需在末尾附加带版本标记的最新有效指令/skill 刷新块（固定共同/角色提示词 + persona + 全部已解析 skill 完整正文与 id/name/description 元数据 + hardRules；原生 skill 模式也包含正文与说明；纯 runtime/model 不改变指纹）。发送成功后记录版本，已是当前版本不重复附加；Start 成功以本次 Spawn 实际注入的 `AgentSpec.InstructionDigest` 作为初始已送达版本（Start 失败不记录），刚启动后的第一条消息不重复附带。失败/hello replay 按当前版本重试；snapshot-backed notice 重放剥离旧刷新块并按当前版本重算；ack 丢失结算不凭空记录版本；Hub 重启后内存表为空，下一轮至多安全重发一次。刷新块只发给该 agent 本人，不写 messages、不发 room 消息、不影响未读/游标/needsReply，Leader/Niuma 刷新文本不出现 Boss。
- **Node 放置**：Node 通过 `node` 子命令运行并上报 runtime 能力；只有装了对应 CLI 的 Node 才出现在可放置列表。单机模式 Hub 自动拉起本机 Node。
- **Node 自更新与回滚（REL-4）**：Hub `node.update` 更新前先校验 artifact sha256/size、执行 `<artifact> version` 预检；安装时保留 `<exe>.prev` 并写 `<exe>.update.json` 待健康状态，原子替换后 `syscall.Exec`。新版本 30s 内未完成 Hub 握手、启动失败或崩溃重启（有界尝试）会自动恢复 `.prev` 并 re-exec 旧版本，重连后向 Hub 补发 `UPDATE_FAILED` ack；健康更新保留 `.prev` 供 `agent-groups node update --rollback`（或 Hub `POST /api/v1/nodes/{id}/update` body `{"action":"rollback"}`）显式回退；无 `.prev` 时返回清晰错误。旧节点首次仍需手工升级一次。
- **Node/agent 优雅停止与孤儿进程**：Node 收到 SIGTERM 后取消 `RunWS` 循环，`runNodeRun` 的 defer 调用 `Executor.Close()` 停止全部 agent/runtime 子进程后退出。Hub 停止本机 Node 时不再用 `exec.CommandContext` 让 ctx 取消直接 SIGKILL，而是 `exec.Command` 启动后显式发 SIGTERM 并等待（8s 预算），超时才 SIGKILL 进程组。Linux 上本机 Node 设 `Pdeathsig=SIGTERM`（Hub 异常死亡时触发 Node 自己的停止流程），Claude/Codex/OpenCode/Pi/DSH 的 agent 子进程设 `Pdeathsig=SIGKILL`（Node 被强杀后内核回收 agent，避免孤儿继续占端口/写 workspace）；macOS 无 `Pdeathsig`，依赖上述优雅停止路径。所有 agent 子进程都以独立进程组启动（`Setpgid`，pgid = 子进程 pid），停止/杀进程树时用 `kill(-pid)` 覆盖其 shell/工具子进程；进程已退出（ESRCH）时退化为按单 pid 发送。启动孤儿清理按 pid 或残留进程组回收上个 Hub 进程留下的 agent 及其子进程（即使组 leader 已退出）。
- **模型/provider**：创建或配置 agent 时填写；空 model 使用 runtime 默认（OpenCode 默认免费模型 `opencode/deepseek-v4.1-flash-free`，可用性随 OpenCode 上架变化；可通过 `opencode models` 查看可用项）。
- **Token 用量（usage，只统计 token、不统计金额）**：Claude 取 stream-json `result.usage`（`input_tokens`/`output_tokens`/`cache_read_input_tokens`→`cache.read`/`cache_creation_input_tokens`→`cache.write`，忽略 `total_cost_usd`），写入 `turn.end.usage`；Codex 取 app-server `thread/tokenUsage/updated` 的 `tokenUsage.total`（thread 累计，`inputTokens` 扣除 `cachedInputTokens` 得 input、cached→`cache.read`、`outputTokens`/`reasoningOutputTokens`→output/reasoning），按 thread 持久化基线换算本回合 delta，`turnId` 非当前活跃轮时只推进基线不计入。无 usage 的回合 `turn.end` 不带 `usage`。上述字段名按协议文档/fake 契约测试固定，尚未在真实 Claude/Codex CLI 上验证。

## 插话与打断（4-T6，2026-12-26）

Hub 默认投递仍是 `followup`（排队到当前轮结束）。交付层**只对以下三种合法组合**按中断投递处理（防御性校验作者、房间、接收方与角色；其他情况即使消息带 `data.interrupt=true` 也一律普通 followup）：

1. **CoS → Leader**：CoS 在 Leader 房间（`room.Kind == leader`）发言，消息带 `data.interrupt == true`，接收方是该房间的 Leader；
2. **Leader → Niuma**：Leader 在自己的 office/团队房间（`room.Kind == office`）发言，消息带 `data.interrupt == true`，接收方是该房间的 Niuma；
3. **Boss → CoS**：Boss 在唯一的 Boss 房间（`store.BossRoom`，CoS Chat）发言，接收方是 CoS（无需 `data.interrupt` 标记）。

Niuma→Leader 伪造 `data.interrupt`、Leader→CoS、CoS 在非 Leader 房、Boss 在非 Boss 房带 `data.interrupt`、无标记的 CoS/Leader 普通消息等均不会升级；`room_say` 侧的顶层 `interrupt` 校验与嵌套 data 过滤由 3-T7 负责，交付层仍做上述兜底校验。

交付层行为（`internal/app/delivery_interrupt.go`、`delivery.go`、`delivery_replay.go`）：

- **忙闲判断**：优先使用运行时权威的活跃 turn 信息——in-process `runtime.Manager` 的 active turn（`StateRunning`）；Node 模式使用节点上报的 `turnActive`（snapshot / ack 加法字段，并随 `turn.started`/`turn.finished` 事件更新）。仅当运行时没有活跃 turn 上报能力时才回退 DB `running`；**`starting` 不算忙**（除非运行时确认有活跃 turn）。Node 旧版本缺 `turnActive` 时按 unknown/不忙处理（直接 followup）。
- **空闲**（无活跃 turn）：直接 `ModeFollowup` 发送；若误发 steer 得到 `UNSUPPORTED_MODE`/`NO_ACTIVE_TURN`（如 Codex 空闲），回退 `followup` 重发一次（新 requestId `deliveryID + ":followup"`）。无活跃 turn 时不调用 `Cancel`；若明确确认驱动仍有活跃 turn 而拒绝了 steer，才先 `Cancel` 再回退。
- **正忙**：先 `ModeSteer`。
  - `applied == steer`：成功，`AppliedMode=steer`，不 `Cancel`；
  - `applied == followup` 且带 `degraded=true` / `degradeReason=agent-idle`（驱动空闲降级、已新起一轮），或无法确认已存在独立活跃 turn：**视为已交付，不 `Cancel`、不重发**。否则会取消刚起的新轮导致消息丢失（Claude/OpenCode 空闲 steer、DSH `agent-idle`、修复后的 Pi 空闲 steer 都走此路径）；
  - 只有**确认存在独立活跃 turn 且没有 idle 降级标记**时，`applied == followup` 才表示消息已排在该轮之后：`Cancel` 当前轮，**不重发**，让已排队的 followup 自己跑（Claude/OpenCode 本地 queue 保留并自动起下一轮；DSH `keepInbox:true` 保留 inbox；Pi 无 adapter 本地队列）。**`Cancel` 失败**时错误原样返回并沿用既有重试/失败分类，已接受/已起轮的 followup 绝不重发（重试只重试 `Cancel`，并靠运行时 requestId 去重避免重复），也绝不把未打断记成成功或 `AppliedMode=steer`；
  - 驱动返回 steer 被拒/不支持（`STEER_REJECTED`/`STEER_FAILED`/`SEND_REJECTED`/`DELIVER_FAILED`/`UNSUPPORTED`）：`Cancel` 当前轮，再用新 requestId `deliveryID + ":followup"` 以 `ModeFollowup` 重发同一段文本；
  - 其他传输/背压错误（`QUEUE_FULL`/`BUSY`/超时等）：沿用现有 pending 重试与 replay 语义。
- **落库与重放**：`requested_mode` 如实记录本次初始请求的模式（忙的中断投递为 `steer`，否则 `followup`）；`applied_mode` 记录运行时实际返回的 `steer`/`followup`（降级场景为 `followup`）。`processReplayRowLocked` 重试/重放时从 `requested_mode=steer` 或持久化消息重新判定中断语义：首轮沿用行 ID 作为 requestId/seq；回退 followup 使用确定性的 `deliveryID+":followup"`；`requested_mode=steer` 的行重放时若已空闲，也使用该确定性 fallback requestId（并优先查询 Manager 缓存），保证 Manager requestId 去重缓存跨重放仍生效、不产生第二轮；Node 则用 seq 检查点去重。
- **Node 模式**：`hub.agent.deliver` 带 `mode`；`node.ack` 回 `appliedMode` 及加法字段 `degraded`/`degradeReason`；`AgentSnapshot` / `node.ack` 带加法字段 `turnActive`（旧节点缺省为 unknown）、`eventSeq`、`turnToken`、`bootId`、`turnRev`。node executor 按 `mode` 调 `Manager.SendWithRequestIDResult` 并持久化 `lastAppliedSeq/lastAppliedMode/lastAppliedDegraded/lastAppliedDegradeReason`；重复 seq 的 ack 原样返回上次应用的 degraded 元数据。Node 的 `state.json` 按 agent 串行落盘（在 per-agent 锁内取快照，写同目录唯一临时文件并 fsync 后 rename；不持 `e.mu` 做磁盘 I/O），并发 `persistState` 不会共用临时文件，旧快照也不会覆盖更新的 seq/session（重启后 `lastAppliedSeq` 不回退，重放不会重复投递）。**中断投递简化设计**：不忙直接 `followup`；忙先 `steer`，返回 `applied=followup`（无论空闲降级还是忙时排队，消息已被运行时接受）立即按 `followup` 记账为已交付，**不 Cancel、不重发、不进入任何 accepted-followup pending 状态**——此时打断降级为「这一轮结束后看到」；已接受的 followup 若 Node 崩溃重启可能随运行时队列丢失，这是既有 followup 语义边界。仅当驱动返回 steer 被拒/不支持（消息未被接受）才走条件取消：Hub 用发送 steer 前观测到的当前 turn ID 调 `Manager.CancelTurn(ctx, agentID, expectedTurnID)` → supervisor 向 adapter cancel 帧带 `expectedTurnId`，adapter 在自身串行 handler 与当前 turn/requestId/turnId 比较，不匹配即 no-op（不误杀新 turn）；取消成功或确认原 turn 已切走后，才用确定性 `deliveryID+":followup"` requestId 重发 followup；Cancel 报错则行保持 pending，下次重试从头按上述规则重新判断（消息从未被接受，不会重复）。无法可靠提供 turn 身份/条件取消的 runtime（DSH plugin、旧节点无 turnToken）不 Cancel，直接按 followup 交付并降级。Hub broker 按 `(bootId, turnRev)` 单调合并，`EventSeq` 只在同一 `bootId` 内比较；`bootId` 变化重置该节点投影，hello/snapshot 的 `processState=stopped/sleeping` 无论如何清 `turnActive/turnToken`。**旧节点兼容**：旧节点 ack 缺 `AppliedMode` 时按 `followup` 记账（请求 steer 时记为 `applied=followup, degraded=true`），旧节点缺 `turnActive` 按不忙处理，忽略附加字段。本任务未改驱动 steer/cancel 原语本身。

- **Reconciler 自动取消与异步对账（CODE-07 / RT-15）**：`node.heartbeat` 的 `AgentDigest` 增加加法字段 `turnToken`/`turnRev`（omitempty；旧节点缺省按无 token 处理，随 turn 变化由 node 在每次 `turn.started`/`turn.finished` 更新，与 snapshot 的 `turnToken`/`turnRev` 同源）。Node 模式 15m `agent_silent` 默认只告警/记录（health 告警 + 审计，不自动取消）；只有配置 `[health] agent_silent_auto_cancel = true` 时才自动取消。Hub reconciler 判断 hung/silent turn 后只在 digest 带非空 `turnToken` 且 broker 投影未显示已切到别的 turn（inactive 或不同 token）时自动取消，走 `CancelWithToken` → `hub.agent.cancel{expectedTurnToken}` → node executor 条件取消（节点按当前活跃 turn 身份比较，不匹配 no-op 返回 `cancelled=false`，不回落无条件 `Cancel`）；旧节点/无 token/投影显示 turn 已变化时安全跳过并只记录一次跳过日志，不发送无 token cancel，也不消耗恢复配额。reconciler 的 node.ping、wake/spawn、cancel 等动作改为有界异步执行（每目标单飞去重、全局并发上限、动作超时派生自对账 ctx；对账循环不被单个慢请求阻塞，Shutdown 取消并等待在途动作）。

用户可见性：中断成功时消息直接进当前轮，不新增「排队中」状态；驱动拒绝/不支持 steer 时 Hub 自动回退，用户不会看到失败提示，消息在当前轮取消后的新轮处理（Codex 空闲等无需打断的场景就按普通 followup 消息处理）。

五种 Runtime 的代码/测试结论（2026-12-28 已用真实 vendor CLI 跑完 basic 两轮、忙时 steer、忙时 cancel，见下方「真实 runtime 矩阵验证」；其余行为仍以 adapter 源码与 fake/fixture 测试为准）：

| Runtime | 忙时 steer | 空闲时 steer | Cancel 行为 | cancel 后已排队 followup |
|---|---|---|---|---|
| **Claude** | 支持：向常驻 CLI stdin 注入 stream-json `user` 消息，报告 `applied=steer`；在**下一个 step boundary** 生效，正在运行的工具不会被中止。真实 Claude Code CLI 2.1.358 已验证（见下）。 | adapter 显式降级：`applied=followup`、`degraded=true`、`degradeReason=agent-idle`，并新起一轮；Hub 正常会在空闲时直接发 followup。 | `handleCancel` 丢弃当前 CLI 进程并 `finishTurn("cancelled")`；`CancelResult` ok/cancelled=true。真实 Claude Code CLI 2.1.358 已验证：cancel 成功、同 session 下一轮可继续（见下）。 | 保留：adapter 本地 `queue` 在 `finishTurn` 后由 `dispatchNextQueued` 自动起下一轮。 |
| **Codex** | 支持：对活跃 turn 调 JSON-RPC `turn/steer`；失败返回 `STEER_REJECTED`，成功 `applied=steer`。真实 `codex-cli 0.134.0` 已验证（见下）。 | 不支持：返回 `UNSUPPORTED_MODE`（明确不静默降级）；Hub 回退 followup 新 requestId。 | 调 `turn/interrupt`；失败 `CANCEL_FAILED`；成功 `CancelResult` cancelled=true，之后由 `turn/completed(interrupted)` 收尾。真实 `codex-cli 0.134.0` 已验证：cancel 成功、同 session 下一轮可继续（见下）。 | 保留：`queuedSends` 在 `turn/completed` 后由 `maybeStartNext` 自动起下一轮（Codex 忙时 steer 被拒不会把消息排进队列，Hub 会 cancel+resend）。 |
| **Pi** | 支持：RPC `steer`；失败 `SEND_REJECTED`/`SEND_TIMEOUT`/`RUNTIME_EXITED`，成功 `applied=steer` 并上报 `status=steer_queued`。真实 `pi 1.6.0` 已验证（见下）。 | 已修复：无活跃/待起轮次时 steer 改为显式降级 `applied=followup`、`degraded=true`、`degradeReason=agent-idle`，发送 RPC `prompt` 新起一轮（此前会返回 applied=steer 但不起轮导致搁置）。 | 上报 `cancelled = current!="" || streaming` 并发送 RPC `abort`；无 adapter 本地 followup 队列（流式 followup 用 Pi 的 `streamingBehavior:"followUp"`）。真实 `pi 1.6.0` 已验证：abort 后同 session 下一轮 followup 正常（见下）。 | adapter 无本地队列；真实 Pi 在 `abort` 后的同 session 下一轮 prompt 已验证正常完成（见下）；流式 followup 队列仍由 adapter/fake 测试覆盖。 |
| **OpenCode** | 支持：运行中 POST prompt `delivery:"steer"`；失败 `STEER_FAILED`，成功 `applied=steer`。真实 `opencode v2.6.0` 已验证（见下）。 | adapter 显式降级：无活跃 turn 时 `applied=followup`、`degraded=true`、`degradeReason=agent-idle` 并新起一轮；有队列时排入本地队列。 | POST `/api/session/{id}/interrupt` 请求打断；宽限期后强制结束并重启 server；`finishTurn` 生成 `cancelled` 的 `turn.end`。真实 `opencode v2.6.0` 已验证：cancel 成功、同 session 下一轮可继续（见下）。 | 保留：本地 `queue` 在取消的 `finishTurn` 后由 `dispatchNextQueued` 自动起下一轮。 |
| **DSH** | 真实 plugin（`plugins/dsh/lib/host-bridge.js`）在 `isRunning()` 时调用 `agent.steer(message)` 并回 `appliedMode=steer`；失败回 `DELIVER_FAILED` 等错误。真实 `dsh 0.2.2-rc.5` 已验证（见下）。 | 真实 plugin 显式降级：`isRunning()==false` 时 `appliedMode=followup`、`degraded=true`、`degradeReason=agent-idle`，调用 `agent.followup` 起新轮。`testdata/fakedsh` / `fake-plugin.mjs` 覆盖 idle 降级与 cancel 协议。 | 调 `runtime.agent.cancel({kind:'user'},{keepInbox:true})`，`CancelResult` ok 且 `cancelled=isRunning()`；失败 `CANCEL_FAILED`。真实 `dsh 0.2.2-rc.5` 已验证：cancel 成功、同 session 下一轮可继续（见下）。 | 保留：`keepInbox:true` 明确保留排队 inbox，cancel 只打断当前轮，不丢已排队投递；真实 DSH Host 的忙时 steer/cancel 已验证（见下）。 |

真实 Claude Code 验证（2026-12-26，`claude` 2.1.358）：

```bash
AG_RUN_REAL_DRIVER_INTEGRATION=1 go test ./internal/runtime/ -run 'TestRealDriverClaude(MidTurnSteer)?' -v -count=1
```

- `TestRealDriverClaudeMidTurnSteer`：真实 Claude 用 Bash 执行 `sleep 8` 的一轮进行中（TurnStarted 后 2s）发送 `ModeSteer`，返回 `applied=steer`；同一轮只有 1 个 `turn.finished`（status=completed），模型没有回复原指令的 `FIRST_DONE`，而是在工具结束后的下一步收到 steer 文本并回复 `STEERED`（约 8.5s，原 `sleep` 未被中止）；随后同一 session 的第二个 followup 轮正常回复 `SECOND_DONE`。
- `TestRealDriverClaude`：单轮 `PONG` 仍通过（2.34s）。

### 真实 runtime 矩阵验证（2026-12-28）

- **测试入口**：`internal/runtime/real_runtime_matrix_test.go`（默认 `t.Skip`，`AG_RUN_REAL_DRIVER_INTEGRATION=1` 门控）；保留原有 `driver_integration_test.go`、`dsh_integration_test.go`、`adapters/opencode/v26_real_test.go`。
- **环境**：
  - Pi 需要 Node 22+（本机用 Node 24）；DSH `dsh plugin ... add` 需要 PATH 中可用的 `pnpm`（本机 corepack 缓存缺少 `pnpm.cjs`，使用系统 standalone pnpm）。
  - Pi/OpenCode 用 `OPENCODE_API_KEY`；DSH 的 `opencode-go` profile 用 `OPENCODE_GO_API_KEY`；凭据只经进程环境变量注入，不打印、不落盘。
  - Codex 真实测试在临时 HOME 中运行 `codex`：复制 `~/.codex/auth.json` 并去掉 `config.toml` 中本机 Codex 0.134.0 不兼容的 `model_catalog_json` 行（该 catalog 含不支持的 `effort: "max"`），不改用户原配置；其余 runtime 用默认 HOME。
- **命令**：
  ```bash
  AG_RUN_REAL_DRIVER_INTEGRATION=1 AG_RUN_DSH_INTEGRATION=1 OPENCODE_REAL_TEST=1 \
    OPENCODE_API_KEY=... OPENCODE_GO_API_KEY=... \
    go test ./internal/runtime ./internal/runtime/adapters/opencode \
      -run '^Test(RealDriver|RealDSHControlPlaneAndMCP|OpenCodeV26RealRuleLayer)' -v -count=1
  ```
- **结果（2026-12-28，17 项全部通过，总耗时约 162s + 1.5s）**：
  - 版本与路线：Claude Code 2.1.358（`haiku`）、`codex-cli 0.134.0`（`gpt-5.6-luna`）、`pi 1.6.0`（`opencode-go/deepseek-v4.1-flash`）、`dsh 0.2.2-rc.5`（`opencode-go/deepseek-v4.1-flash`）、`opencode v2.6.0`（`opencode-go/deepseek-v4.1-flash`）。
  - 两轮同 session：Pi/DSH/OpenCode 各完成 `PONG` + `PONG2`，session 不变（Claude/Codex 原有 `TestRealDriverClaude`/`TestRealDriverCodex` 通过）；DSH 控制面 + MCP 真实 Host 测试通过；OpenCode 真实 v2.6 规则层测试通过。
  - 忙时 steer：Claude/Codex/Pi/DSH/OpenCode 均在 `sleep` 回合中发送 `ModeSteer`，返回 `applied=steer`，只有 1 个 `turn.finished`、回复 `STEERED` 不含 `FIRST_DONE`，随后同 session 第二轮 `SECOND_DONE` 成功。
  - 忙时 cancel：Claude/Codex/Pi/DSH/OpenCode 均在 `sleep` 回合中 `m.Cancel`，`Cancel` 竞价返回 <=5ms、`turn.finished` 状态为 `cancelled`/`interrupted`/`aborted`、取消事件约 21–25ms；没有 `FIRST_DONE`，只产生 1 个 `turn.finished`，同 session 下一轮 `AFTER_CANCEL` 成功完成。
  - 补充重复：OpenCode cancel 稳定时序后 5/5 通过；DSH cancel 延后到工具执行后 5/5 通过。
- **时序说明（真实模型边界）**：OpenCode 的 `tool_start` 在模型开始流式生成工具参数时发出，DSH 插件目前不向 Hub 转发 tool 生命周期事件；如果取消发生在工具真正执行之前，cancel 本身仍立即成功并结束本轮，但会话历史里留着一条未回答的旧用户消息，下一轮模型可能继续旧指令（例如再跑 `sleep 30` 回 `FIRST_DONE`）。这是中断后模型上下文行为，不是 adapter/session 状态错误；矩阵测试在确认工具已开始执行后再取消，断言保持严格（取消快、单 finish、无旧结果、下一轮新结果、session 不变）。早期取消后的模型续跑行为记为产品观察项，首版本后评估是否注入取消标记。
- **仍未做的真实环境项**：各 runtime 同 Hub+Node 的 stop→start 会话恢复专项（OpenCode 已有 M10 真实两轮含 stop→start，其余 runtime 矩阵测试只覆盖同进程/同 session 两轮）、Boss 插话的真实 UI 场景（E2E F13 fake runtime；T4 OpenCode 真机）、OpenCode `permission.asked→reply→ReadTool` 端到端与 own-tmp/symlink 拒绝、DSH 控制面/真实 Host 以外未覆盖项。
- **证据保存**：本机 `.dev/evidence/real-runtime-matrix-20261228204847.txt`（sha256 `0602aa3571504e959588f480a32c81f6963397fbf7474af360c47b4e8f9c783a`）；补充 OpenCode/DSH 5 连证据分别 `real-opencode-cancel-wait-exec-20261228203626.txt`（sha256 `977bb9fddd78b0ef8c0d17a19d01f270e2db363c5b72c4f178ac1237638cfbf1`）、`real-dsh-cancel-6s-20261228204746.txt`（sha256 `7f247852e1f49482a4d63b9ae27457c897f26af2243b03cf794be13da46aacc0`）；`.dev/evidence/` 不入库。

## 断线、Hub 重启与超时接续（4-T7，2026-12-26）

- **断线**：节点断连只清 live working 状态，不把 DB 状态改成 idle（`running` 保持 `running`）；节点状态投影由连接证据判定 offline（含连接后尚未收到首个 heartbeat 即断开的场景，使用 `LastFrameAt` 证据而非回退 DB TTL）；断线期间消息保留 pending/`dispatched` 行，不丢、不失败、游标不前进。
- **重连 `node.hello` 状态核对**（`reconcileHelloStatus`）：`running`/`starting` 且进程 active 且有活跃回合（`turnActive=true`，或旧节点 `Status=running` 回退）保持/恢复 `running`；`stalled` + active + 活跃回合恢复 `running`；有活跃回合但明确 `turnActive=false` 的新节点可收敛 `idle`；进程 `sleeping`/`stopped`/缺失则进入 `stalled`（不误报 idle），随后按 `lastAppliedSeq` 重放未应用行并从 DB session auto-wake/启动同一会话；已应用 seq 只结算不重发，断线期间消息恰好送达一次。
- **Hub 重启**：启动 `reconcileAgentsOnStartup` 将 `starting`/`running` 标记为 `stalled`（session 保留）；`idle`/`stopped`/`error`/`archived` 不动；pending deliveries 由 `recoverQueuedDeliveries` 保留，待节点重连 `hello` 重放：运行中的活跃回合恢复 `running`；进程不在的 `stalled` agent 通过 replay auto-wake 同一 DB session 并送达一次，只有收到运行时 `ready`/`idle` 等确认后才收敛 `idle`。
- **超时**：Claude/Codex/Pi 默认没有整回合 wall-clock 硬上限（未配置 `TurnTimeoutMs`/为 0 时不启动回合计时器，正常长回合不会产生 `TURN_TIMEOUT`）；显式配置 `TurnTimeoutMs` 为 opt-in 超时路径，所有 runtime 统一钳制在 30s–30m，超时仍返回可重试 `TURN_TIMEOUT`。OpenCode 保持 10m 默认 / 30m 上限的进展重置空闲超时（见 M14）。可重试的 `TURN_TIMEOUT` 按 supervisor 分类进入可恢复 `stalled`（保留 `lastError` kind=timeout，不打开终态 error episode/notice），下一轮 `turn.finished`/`idle` 后继续同一 session，pending 投递按 seq/requestId 去重只送达一次；明确分类为可恢复的终态 `error`（`TURN_TIMEOUT` 且带 recoverable 元数据）仍走 T5a `agent.error` episode/notice 与 `tryRecoverAgentFromError` 自动 `error→idle` 恢复，同样沿用原 session、pending 不丢不重复。显式 cancel/stop、崩溃/退出、启动/请求级超时和同 session 恢复不依赖整回合超时。
- **连续超时计数与 `timedOut` 标记（RT-14）**：adapter 因自身 turn 超时中断而结束的 `turn.end` 带结构化 `timedOut: true`（Codex 对 `turn/interrupt` 回 `turn/completed status=interrupted` 时 `reason` 仍是 `interrupted`，`timerForceEnd` 的 `timeout` 结束也带该标记）；supervisor 在 `turn.finished` 时只在非超时结束（无 `timedOut: true` 且 `reason!=timeout`，如正常完成或用户 cancel/stop）才清零连续超时计数，连续 3 次可重试 `TURN_TIMEOUT` 第三次升级为不可恢复 `TURN_TIMEOUT_ESCALATED` `error`（仅由真实/显式配置超时触发；Claude/Codex/Pi 默认关闭整回合超时后正常长回合不再触发）。Codex 超时被强制结束后的迟到 `turn/completed` 被忽略，不产生重复 `turn.finished`；超时后成功回合清零计数，重启/新 supervisor 从 0 开始。
- **可重试错误（Codex `willRetry` / Pi `agent_end`）**：Codex app-server 的 `error` 通知带 `willRetry:true` 时表示 runtime 会在当前 turn 内自行重试；adapter 不发终态 `error` 事件，而是发非终态进度 `status`（`phase=agent_retry`，保留 `code`/`message`/`threadId`/`turnId`，supervisor 不产生 `status=error`），重试成功的 turn 照常 `running→idle`；只有 `willRetry:false` 才发不可恢复 `error`（supervisor 判 `error`）。Pi 同类路径已核对：`agent_end willRetry:true` 只发 `status phase=agent_retry`，Pi 自动重试还通过 `auto_retry_start/end` 事件表达，`error` record 不携带 `willRetry`，无同类钉死问题。
- **不误报空闲**：任何断线、重启、超时恢复或尚未确认状态都不会把运行的 agent 写成 `idle`；前端 working/SSE 投影在断连时清除“在工作”指示但 DB/agent 状态保持原状态，恢复确认后展示真实状态。
- **崩溃自动重启（RT-05）**：runtime 在 turn 进行中退出且未自行发出 `turn.finished` 时，supervisor 在重启前合成 `turn.finished`（reason=`error`）并清空当前 turn；可自动重启的进程退出类错误（`RUNTIME_EXITED`/`RUNTIME_EXIT`/`PI_EXITED`，含 adapter error/fatal 帧）按可恢复 `status=stalled` 上报而不是终态 `error`，重启预算耗尽时仍以 `EventFatal` 进入终态 `error`。Hub 把 `status=restarting` 映射为 `stalled`；非首次 `ready` 在 supervisor 已落回 idle 时追加 `status=idle`（turn 仍运行的重连只发 `ready`，不改 running/active），首次 ready 仍只发 `ready` 事件。Node `observeEvent` 收到 `status=restarting/idle/stalled/error/fatal/ready` 或 `ready` 事件时按 backend `State` 校正 `turnActive`（仅确认后端不在 `running` 时清除，`restarting` 直接清除），清除后重新触发 idle sleep 计时与 snapshot/digest。
- **Driver 帧/读取失败（RT-07）**：in-process driver 的帧读取器（`adapterproto.LineDecoder`，单帧行上限 8 MiB，共享常量 `MaxLineBytes`）遇到超限行、读错误或 driver 仍在运行时的意外 EOF，不再静默退出而是作为 driver 失败上报 supervisor：取消 driver、关闭管道解除写阻塞、failPending 为可重试 `TURN_FAILED`、必要时合成 `turn.finished(error)`，并按既有重启预算重启（超限错误码 `DRIVER_FRAME_TOO_LARGE`）；正常 stop/Close 仍返回正常停止，不触发错误或误重启。adapter 侧 stdout/stdin 统一使用有界 scanner（native stdout 上限 32 MiB），scanner 错误作为 `RUNTIME_READ_FAILED` 上报 run loop 并纳入可恢复崩溃分类；事件大文本在 emit（及 supervisor 入口兜底）按 `MaxEventTextBytes`（1 MiB）截断、`message`/`errorMessage` 按 `MaxEventMessageBytes`（4000 字节）截断，正常事件形状不变。
- **Claude 进程代际隔离（RT-08）**：Claude adapter 每次启动 CLI 进程分配递增 generation，stdout 行（`claudeLine{gen,data}`）与退出/读取错误事件都带该 gen；`handleClaudeLine`/`handleClaudeResult` 只接受当前活跃进程 gen 的行，旧 gen 的 `system/init`、`assistant`、`result`（成功或错误）全部丢弃：不改 session/turn 状态、不发文本/错误/完成事件、不触发隐式 turn，旧进程退出/读取错误只清理自身 gen。cancel/超时丢弃旧进程后立即起的新 turn 不会被旧进程在退出宽限期内延迟输出的 `result` 提前结束或污染；`drainStartupLines` 与 `handleProcExit` 的残留行检查也按 gen 过滤。`fakeclaude` 的 `FAKE_CLAUDE_STALE_ON_EOF_MS`/`FAKE_CLAUDE_STALE_ON_EOF_ERROR` 在 stdin EOF 后延迟输出旧行，测试覆盖 cancel/timeout × 成功/错误 result 及旧进程退出事件不影响新进程。
- **DSH 连接写超时与关闭（RT-09）**：hub→plugin unix socket 每次写都设置 `SetWriteDeadline`：deliver/cancel 取 `min(RequestTimeout, ctx deadline)`，握手/应答帧用 `RequestTimeout`，stop 的 error 帧用 500ms 短超时；写超时返回 `DELIVER_TIMEOUT`（其他写失败返回 `NOT_READY`）并关闭该连接让插件重连，避免半帧污染流。`dshConn.close` 不等待卡住的写，写中止后关闭不会死锁/泄漏；`Manager.Close` 除关闭监听外还会主动关闭所有已接受的活跃 plugin 连接，空闲连接不会阻塞关闭。
- **ready 终态守卫与 Spawn 运行代（RT-11）**：`handleReady` 检查 `stopping` 与终态（stopping/stopped/crashed）并与 `stop` 串行化：迟到 ready 不改变状态、不覆盖 session、不关闭 readyCh、不发 ready/idle 事件，DSH 握手也不会把连接挂到停止/终态 supervisor；正常首次 ready 与非首次 ready（RT-05 的 ready+idle 收敛）语义不变。`Manager.Spawn` 只复用 alive 且仍有活跃运行代的 supervisor（未 stopping、run loop 未结束），`waitReady` 返回后会再次校验，失效的 supervisor 先 stop 再新建。
- **Spawn 单飞与 spec 复用/冲突（RT-12）**：`Manager.Spawn` 用 per-agent 单飞锁串行化检查-登记-启动（并发相同 spec 只建一个 supervisor/driver；不同 spec 会先 stop 旧 supervisor 再启新的，不泄漏孤儿）；显式 `Stop`/`Close` 不取该锁，并通过 per-agent stop 代次让并发 Stop 胜出，竞态中的 Spawn 返回 `STOPPED` 而不是复活 agent。alive supervisor 仅在 spec 关键字段一致时幂等复用（runtime/model/provider/cwd/worktree/env/权限/MCP/角色/提示词/skills/guidance/超时与队列上限等；`InstructionDigest` 不参与；未提供 token 视为沿用）；session 兼容规则：新 `SessionID` 等于原请求值或当前运行 session 时复用，非空请求变空（reset）或换成其他值时重启。Node `handleStart` 在 active 且 spec（含 session）变化时显式 `Stop` 后 `Spawn`，stop 失败不启动重复进程；相同 spec 的重复 start 保持幂等复用。
- **Pi 会话 hint 与 reset-session（RT-17）**：Hub 未下发 `SessionID`（首次启动或 reset-session 后）时，Pi adapter 清掉旧 hint 并生成随机 UUID 作为 `--session-id`（不再退化为 `<agentId>` 常量）；下发非空 `SessionID` 时，仅当 `pi-session-hint.json`（0600，`{"sessionId","sessionFile"}`）记录的 `sessionId` 与请求一致且会话文件仍为存在普通文件才用 `--session <file>` 恢复，否则清理/忽略 hint 并回退 `--session-id <SessionID>`；旧版无校验的 `pi-session-file.txt` 不再读取并在启动时删除。`ResetAgentSession` 清 DB session 与 broker 缓存后以空 `SessionID` 启动、或停用 agent 下次启动时由 adapter 生成新会话，不恢复旧会话文件。fake Pi 的 `--session`/会话文件与单测覆盖上述路径；真实 Pi CLI 的 `--session-id` 复用语义与 reset-session 两轮 smoke 尚未实测。
- **复核修复（2026-12-26，简化设计）**：删除 accepted-followup Cancel 重试/持久化/replay 特判/预算豁免，已接受 followup 立即按 `followup` 已交付；reject→cancel 改由 `Manager.CancelTurn` → adapter 串行条件取消（`expectedTurnId`），不匹配 no-op 不杀新 turn，取消失败行 pending 从头重试不重复，无法条件取消则直接 followup 降级；Node 投影加入 `bootId`/`turnRev`（boot 变化重置、停止/休眠清 turn 状态、同 boot 按 turnRev 单调）；hello reconcile 支持 `idle + turnActive=true → running`、旧节点显式 `Status=idle` 收敛 `idle` 并复用清 `lastError`/working 副作用。；补充：Node snapshot 带真实 `lastAppliedMode`/degraded，ack 丢失后 replay 结算优先按 snapshot 实际 applied mode、旧节点缺省按 `followup`（不把已接受 followup 记成 steer）；stale snapshot 整体丢弃（不写字段/不强制清 turn/不抬 TurnRev），legacy 无 TurnRev 帧可 stop→active 收敛，旧投影 `BootID=""` 升级新 BootID 时重置接管；OpenCode cancel 与 interrupt HTTP 绑定，HTTP 完成前不 `finishTurn`/`dispatchNextQueued` 起下一轮，T1 自然结束的迟到 interrupt 不影响 T2。；再修：live `Executor.Snapshot()` 同样带 `lastAppliedMode/degraded`；same-`TurnRev` 但旧 `EventSeq`/`LastAppliedSeq` snapshot 整体丢弃；新 BootID→空 BootID（降级旧节点）重置投影后按 legacy 规则收敛；OpenCode `interruptDeferred` 期间 grace timer 不杀 server/不中断下一轮，按失败收尾 deferred 等待。

## 每 Agent 的 Git 提交身份

- Hub 为每个 Agent 组装独立的提交身份，通过 runtime 子进程环境变量注入 `GIT_AUTHOR_NAME`、`GIT_AUTHOR_EMAIL`、`GIT_COMMITTER_NAME`、`GIT_COMMITTER_EMAIL`。名字取 Agent 显示名（空时回退 Agent ID），邮箱为 `<agentId>@agents.local`（基于不可变 ID 的稳定 ASCII 地址，不随改名变化）。
- 身份只走 env、覆盖宿主/全局 git 身份，**不写入任何 gitconfig**（系统/全局/仓库级均不写）。本机 in-process runtime 与 Node 模式一致：Hub 在 `AgentSpec` 中组装，Node 模式经附加线协议字段 `gitAuthorName`/`gitAuthorEmail`/`gitCommitterName`/`gitCommitterEmail` 下发，Node 再写入 runtime 子进程环境（committer 为空时回退 author）。
- **改名需重启**：`PATCH /agents/{id}/config` 改 `name` 只更新 Hub 数据；保存后前端提示需要重启，重启后新进程使用新名字，正在运行的进程在重启前仍沿用旧身份。
- **配置变更后的“现在重启 / 等它空下来”（PRD-03，2026-12-28）**：`model`/`runtime`/`provider` 等只在 Spawn 时进入 `AgentSpec`，保存配置本身不重启运行中的 driver；Boss 通过 `POST /api/v1/agents/{id}/restart` 选择立即（无 body/`{"when":"now"}`）或等空下来（`{"when":"idle"}`）。`when=idle` 在 `starting`/`running`/`stalled` 持久化 pending（`agents.restart_pending=1`、`restartPending:true`，幂等、不打断当前回合），无在途回合（`idle`/`stopped`/`error`/`created`）时立即 stop→start；进入 `idle`（`turn.finished`/`ready`/`status=idle`、error 恢复、node hello 收敛或进行中的 start 完成）时后台消费 pending 并执行 stop→start（最新配置/模型；runtime 改变用新 session）。手动 `stop`/归档/节点 revoke、`restart`/`reset_session`、显式 start 进入 Spawn 前清除 pending；失败先消费即清并记 `agent.restart` result=failed 与 lastError，不循环。pending 随 Hub 重启保留：已 idle 的在启动（node 模式等该节点 hello 收敛）后执行，运行中的待下次 idle 触发。Boss 前端（Leader 配置页与 Niuma 配置弹窗）保存需要重启的字段（runtime/model/provider/name）后统一弹“现在重启 / 等它空下来”：现在重启调无 body 的立即重启，等它空下来调 `{"when":"idle"}`；返回 `agent.restartPending=true` 显示“已安排：等 Agent 空下来后自动重启生效”，无在途回合被立即重启时按已重启提示，失败显示“配置已保存，但安排重启失败”并可重试；关闭弹窗不调用重启接口。agent 带 `restartPending=true` 时配置页运行状态与团队列表显示“等待空下来后重启”（手动停止/重启会清除 pending）。
- **混用版本边界**：旧 Node 忽略这些附加字段；**新 Hub + 旧 Node** 会丢失身份字段，子进程回退宿主/全局 git 身份（旧 Hub + 新 Node 无字段，同样回退宿主身份）。

## macOS 上 agent 的 git 认证（GitHub.com HTTPS）

- 仅当节点（`agent-groups node run`）进程环境带有非空 `GH_TOKEN` 或 `GITHUB_TOKEN` 且系统为 macOS 时，平台为所有 agent/runtime 子进程环境（Claude/Codex/Pi/OpenCode 的 agent 进程、DSH Host 及 host-side DSH CLI）注入 `GIT_TERMINAL_PROMPT=0`，并在已有 `GIT_CONFIG_*` 环境配置之后追加两条 **GitHub.com HTTPS 作用域** 的 Git 环境配置：`credential.https://github.com.helper=`（空值重置）与 `credential.https://github.com.helper=!gh auth git-credential`。
- 因此 agent 对 `https://github.com/...` 的 `git push/fetch/clone` 走 `gh` 非交互认证，**不会调用 osxkeychain**，也不会因隔离 HOME + `x-access-token` 弹 macOS 钥匙串对话框。需节点 `PATH` 中有 `gh` 且 token 有效；若 `gh` 缺失/无效或 token 失效，GitHub.com HTTPS 认证会直接失败（`GIT_TERMINAL_PROMPT=0` 非交互，且不会回退到 osxkeychain）。显式 `-c credential.helper=...` 命令仍可用；token 只留在环境变量，不写入 git config/参数/日志/仓库。
- 重置只作用于 GitHub.com HTTPS：**不设置、不修改 `GIT_CONFIG_NOSYSTEM`**，也不修改系统/全局 gitconfig；其他 host 的凭据助手（系统/全局/本地配置）保持原样，SSH remote 认证不受影响。无 token、或非 macOS 时不注入（行为不变）。
- 范围仅 **GitHub.com HTTPS**；GitHub Enterprise（GHE）、其他非 GitHub host、GitHub plain HTTP 与 SSH 不在本修复范围，保留原行为（其他 host 若系统配置了 osxkeychain 仍可能使用它）。`GIT_TERMINAL_PROMPT=0` 对所有子进程 git 命令生效。

## 权限模式（permissionMode，2026-12-18）

- **角色默认（产品决策）**：所有角色（CoS、Leader、Niuma）在 runtime 启动时默认 `danger-full-access`——他们需要直接使用 shell、git 与测试，不依赖用户手动配置。`permissionMode` 可显式配置为 `workspace-write` / `danger-full-access` / `read-only`；显式配置的 `workspace-write` 与 `read-only` 始终保持受限，不得因缺省或降级被提升为全权。
- **Claude Code**：`danger-full-access` → `--permission-mode bypassPermissions` 加 `--allow-dangerously-skip-permissions`（新版 Claude Code 要求二者同时传入）；`workspace-write` → `acceptEdits`，`read-only` → `plan`，后两者均不传 `--allow-dangerously-skip-permissions`；缺省/`default`/未知值按 runtime 默认映射为 `bypassPermissions`。
- **Codex**：`Config.Sandbox` 为空时由 `PermissionMode` 派生 thread sandbox——显式 `workspace-write` → `workspace-write`；`read-only`（含 `readonly`/`plan`）→ `read-only`；`danger-full-access`（含 `bypasspermissions`/`full`）、`default`、空、未知 → runtime 默认 `danger-full-access`；显式 `Sandbox` 始终优先。
- **风险取舍**：在 Claude 上 `danger-full-access` 是 CLI 级权限 bypass，在 Codex 上是无沙箱的主机访问（可读写主机文件、执行 shell）；这是为让所有 agent 完成真实工作而**有意接受的主机级 bypass 风险**（见 [SECURITY.md](../SECURITY.md)）。OpenCode 的 `danger-full-access` 仍由 session ruleset 拒绝敏感读取（见下）；显式降级为 `workspace-write`/`read-only` 的 agent 不得被提升到该模式。
- **证据边界**：上述 Claude 映射由 fake Claude CLI 的 argv dump 断言（`TestClaudePermissionModeArgs`），Codex 由 fake `thread/start` 参数断言（`TestCodexSandboxMapping`、`TestCodexSandboxFollowsPermissionMode`），角色默认由 `TestPermissionModeDefaults` 固定；均为 fake/参数级证据，未在真实 Claude/Codex CLI 上真机验收。

## OpenCode 现状（M10 常驻整改完成）

- OpenCode 是第 5 个 runtime，M8 以 one-shot `opencode run` 接入；2026-12-17 M10 已完成常驻整改（commit `c8fbab9`）：per-agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1` 的 v2 HTTP+SSE driver，**`opencode run` one-shot 路径已删除、不保留 fallback**。
- 真实 2-turn smoke 通过（OpenCode v2.6.0）：同一常驻 server / 同一 session `ses_d7c27cd40ffe5u13F0qdWGsfBw` 跨两轮与 stop→start 复用；`whoami` / `room_say` MCP 工具 ok、system prompt / instructions marker 生效；单常驻 server 进程、stop 后无残留、无 `opencode run` 进程；turn1 12574ms / turn2 7778ms。证据与收口判定见 [history.md](history.md)（历史 M10 记录）。
- 权限：不再使用 `--auto`；每个 session 下发显式 permission ruleset，`permission.asked` 由 driver 自动应答——默认 `danger-full-access`（空/缺省值也归入此模式）允许平台 MCP 与 shell/读写，敏感读取（hub.log / hub-data / 凭据等）仍由 ruleset 拒绝；显式 `workspace-write` 允许平台 MCP 与 workspace 内读写、拒绝敏感读取与 workspace 外读/写，并**拒绝 bash/shell**（OpenCode v2 bash 无 OS sandbox）；`read-only` 拒绝变更操作。**Node 本地工具 tmp 读取**：OpenCode v2.6.0 规则匹配是字面路径、最后匹配生效（workspace 内文件由 `FileAccess.resolve` 转成相对 resource，如 `.agent-groups/tmp/<run>/output.txt`）。因此本 agent 自己 `<cwd>/.agent-groups/tmp/**` 的读取规则是 **`ask`（不是 allow）**：强制进入 driver 的 `permissionDecision`，先解析 symlink/真实路径，只有仍落在该 agent 自己的 tmp 根内才放行；symlink 逃逸、tmp 根被 symlink 替换或目标缺失一律 reject（**含 `danger-full-access`**）。其他 `.agent-groups`（绝对路径与相对路径）在规则层 `deny`（修复相对 `.agent-groups` 落入基线 allow 的问题）；tmp 内写入/编辑在 `workspace-write` 下仍拒绝。说明：OpenCode 规则层不跟随 symlink，其他普通 workspace 路径的既有 symlink 行为不在本改动范围。
- turn 超时（M14，2026-12-18）：OpenCode 基于活跃 turn 所属 session 的**进展事件重置的空闲计时**（text delta、tool input/called/success/failed、usage.updated、execution.started、permission.asked）；其他 session、超时/取消后的迟到事件与未知事件不续命（取消/超时后启动的下一轮须先收到自己的 `execution.started` 才接受进展重置）。OpenCode 默认空闲预算 **10 分钟**，显式配置上限 **30 分钟**；Claude/Codex/Pi 默认**不设整回合 wall-clock 硬上限**（`TurnTimeoutMs=0` 时无回合计时器），显式 opt-in 超时对所有 runtime 统一钳制在 30s–30m（manager 对 OpenCode 也保证 ≥30s；显式 >175s 的覆盖不再被截断）。真正静默/显式超时 → interrupt → `TURN_TIMEOUT`（`code`/`message`/`retryable` 形状不变，可恢复）；可重试 `TURN_TIMEOUT` 由 supervisor 分类为可恢复 `stalled`（保留 `lastError`/kind=timeout），下一轮 `turn.finished`/`idle` 后沿用原 session 继续；若分类为终态 `error`，`lastError` 在 agent 保持 `error`（如 `turn.finished` 映射 idle 被拒绝）时保留，只有成功转换到 running/idle 才清除。
- **异步 prompt / 取消 / 超时 / 幂等（RT-13）**：`POST /api/session/{id}/prompt`（新 turn 与 steer）在独立 goroutine 执行并经 `promptResults` 回投事件循环，prompt 在途时事件循环仍处理 SSE/cancel/timeout/stop；prompt 请求 ctx 派生自 adapter 生命周期 ctx（stop/Close 或取消单次请求都会中止 HTTP），超时 `defaultPromptTimeout = 10s`，低于上游 Manager `RequestTimeout` 与 Node `nodeDeliverAckTimeout` 20s，慢/挂起 prompt 先得到确定的 `SPAWN_FAILED`/`PROMPT_FAILED`/`STEER_FAILED` 而不是让上游 `DELIVER_TIMEOUT`。取消在途的新 turn prompt 立即返回 `cancel_result(cancelled=true)` 与 `send_result(CANCELLED)`，迟到结果按 generation 丢弃，不会开启或覆盖新 turn；turn 结束/取消/超时时在途 steer 一律取消并回 `STEER_FAILED`，不会落到后续 turn；prompt 在途期间该 session 的 SSE 事件先有界缓存（2048 条），接受后回放、失败丢弃；stop/Close 取消并等待所有后台 HTTP goroutine（prompt/permission/interrupt）退出不泄漏。**prompt 幂等键**：使用 OpenCode v2 `session.prompt` 的 `id` 字段（同 id 重复提交返回原 item、不新增第二条消息/turn；跨 session 复用返回 409）；driver 协议 send 帧新增加法字段 `idempotencyKey`（supervisor 填 `SendWithRequestID` 的 delivery requestId），OpenCode adapter 以 `msg_ag_<sha256(sessionID + idempotencyKey||requestId)[:16]>` 作为 prompt `id`，同一 delivery 的重试（含 adapter 重启）复用同一 id，不同 delivery/会话得到不同 id。已知边界：若首次 prompt 已被 OpenCode 接受但 ack 在预算内未返回，adapter 报失败并由上层重试；重试按同一 id 去重不会重复 turn，但首次执行的迟到或已结束 SSE 事件可能已错过，重试建立的本地 turn 可能只能等空闲超时或取消收尾。
- 已知边界：真实 Mac 的 mid-turn steer/cancel 已真机验收（2026-12-28，见「真实 runtime 矩阵验证」；早期取消窗口见该节时序说明）；`permission.asked→reply→ReadTool` 端到端与 own-tmp 读取/symlink 拒绝尚未做真机验收（fake server 单测 + 真实 v2.6.0 规则层 permission 测试覆盖）；SSE 断线重连不重放已错过事件；空 model 默认免费 `opencode/deepseek-v4.1-flash-free`；OpenCode v2 的 `GET /api/config` 会回显 env 明文，因此本地 API URL / password 只在 driver 内使用、不对外泄露。
- 接入历史（M8 one-shot 接入与当时限制）与常驻 spike 已移出工作树，见 [history.md](history.md)（历史 M8/M10 记录）；当前实现以本节为准。

## Token 用量：Pi 与 DSH（RT-03）

- **形状**：`turn.finished` 事件的 `usage` 与共享 `runtime.Event.Usage` 一致：`{input, output, reasoning, cache:{read, write}}`（只统计 token，不含 cost）。无 usage 的回合不带 `usage` 字段。
- **Pi**：每回合汇总本回合内所有 Pi `turn_end` 记录的 `message.usage` 与 `toolResults[].usage`（tool loop 多步、自动重试的多次 assistant message 累加；`reasoning` 已含在 `output` 里不重复加）。`turn_end` 到达时没有活跃 hub turn（取消/超时后的迟到记录）不计数；新回合与 `turn.end` 后清空累计，避免跨回合重复计数。
- **DSH**：DSH `turn/end` 本身不带 usage；插件在 `assistant/message` 事件（每个 step 一条，含 `inputTokens/outputTokens/reasoningTokens?/cacheReadTokens?/cacheWriteTokens?`）累计到当前 turn，在 `turn/end` 时放进插件 `turn.finished` 事件的 `data.usage`；Go 侧按普通事件透传到 `runtime.Event.Usage`。`turn/start` 重置累计，`turn` 不匹配的迟到 `assistant/message` 忽略。失败重试的 `assistant/attempt` 不携带 usage，无法计数。
- 证据：`internal/runtime/adapters/pi/pi_test.go`（多步+toolResults 汇总、重试合并、跨回合隔离、无 usage 缺省）、`internal/runtime/dsh_usage_test.go`（DSH 帧解析→`Event.Usage`）、`plugins/dsh/test/protocol.test.mjs`（插件多 step 汇总、无 usage/跨回合隔离）。

## 相关

- [runtime-integration-standard.md](runtime-integration-standard.md)（10 条准入标准、当前状态表、教训）

## H3 工作状态（`agent.working`，2026-12-19）

issue `req_20261217T140447_29e2b3b9`：Leader / niuma 开始干活时，其**当前 site 房间**立即显示临时的“干活中…”指示；不写入 `messages`/DB、不新建房间、不生成假聊天消息，不做逐 token 流式输出。提示层的“先回复/ack”规则由对应改动负责；本层只提供 Hub 自动状态 + 可见指示。

### 后端语义

- **开始**：runtime 归一化事件 `turn.started`（或 `status: running|active`）到达 Hub 后，发布 SSE `agent.working`，`roomId` 取该 agent 的当前 site（`resolveSiteRoomID`）。同一 `(agentId, roomId)` 的重复 start/status 去重，不重复发事件。
- **清理**：`turn.finished`、非 running 的 `status`（`idle`/`error`/`stalled`/`offline`/`disconnected`/`restarting`/`ready` 等）、`fatal`、`ready`、`stop`/`archive`/`delete`、节点 WebSocket 断连（`UnregisterNodeConnection` 仅清 live 状态，DB 状态仍由既有 node hello/reconcile 负责）。清理事件仍带原 `agentId`/`roomId`/`since`，`working:false`。
- **只对 boss 可见房间发布**：`BossEventVisible` 对 `agent.working` 沿用消息的 `RoomVisibleToBoss` 规则（3-T6 起 `office` 团队房间对 boss 可见，office 内 agent 的 working 同样发布到 boss SSE 并进入 `GET /agents` 投影）；未知/不可见房间不发布。
- **当前 site 变更**：回合进行中 agent 移动 site（`room_enter` / 被召回等）时发布一条 `working:true` + 新 `roomId`（`reason:"site.changed"`，保留 `since`），旧房间不残留；移到不可见房间或不再 running 时发 `working:false`。office 不再是例外：移入/移出 office 按可见房间正常发布迁移事件。
- **终态/迟到事件与站点竞态**：`agentWorkingStarted` 在 `workingMu` 内重读持久行，只有 `status=running` 才可开始/移动指示；`stop`/`archive`/`delete`/`error` 之后的迟到 `turn.started` / `status:running` 一律拒绝并清理 stale（不产生 `agent.working`），`applyWorkingSiteChanges` 也走同一校验，不会因旧 tracked 状态跳过检查而重启终态 agent 的指示。`turn.finished`/stop/archive/delete 的清理路径保持不变。
- **中途回执不隐藏（active-turn 语义，2026-12-19 确认）**：回合内 Agent 的 `room_say`（先回执/ack）不清除指示；回合结束（通常紧接最终回复）、出错、stop/archive/delete、断连才清。因此“先回复再长干活”（prompt-v8 ack-first）期间仍显示“干活中…”，回执本身不会让指示消失；不做 token 级流式。
- **只读投影（重载/API）**：`GET /api/v1/agents`、`GET /api/v1/agents/{id}`（以及 `/api/v1/cos` 的 `agent`）带 `working: true`、`workingRoomId`、`workingSince`；只在 live boss-visible 回合出现（无新表/列/迁移）。前端重载与 SSE 重连时从该投影 + `currentRoomId` 恢复：**当前 site（`currentRoomId`）优先于 `workingRoomId`**（后者仅在快照缺当前 site 时作回退，避免 site 变更瞬态把指示放回旧房间）；**不**根据持久 `status=running` 推断——清理/断连/终态后即使旧状态行仍为 running，也不会复活旧指示；真实运行中的 live 回合会恢复，已清空/终态/无 live 回合不显示。
- **Hub 重启的边界**：Hub 重启会清空其内存 working 状态与 SSE 指示（本机 local node 随 Hub 停止，通常已无 live 回合）；**远端执行节点上仍在跑的活动回合**不会在重启后自动重建指示，直到该节点重新连接并有后续 runtime 事件（如新的 `turn.started` / `status:running`）到达；既有启动 reconcile / node hello 仍负责 DB 状态，不新增 working 持久化。
- **不影响**既有 `agent.status`、`message.created`、`site.changed`、投递/游标/消息表逻辑。

SSE 事件（`event: message` 内的 JSON 形状）：

```json
{
  "type": "agent.working",
  "ts": "2026-12-19T10:50:26Z",
  "data": {
    "agentId": "decent-sara",
    "agentName": "Leader SSE",
    "role": "leader",
    "roomId": "room_20261219T105026_b737f369",
    "working": true,
    "reason": "turn.started",
    "at": "2026-12-19T10:50:26Z",
    "since": "2026-12-19T10:50:26Z"
  }
}
```

`working:false` 使用同一形状（`reason` 如 `turn.finished`、`status:error`、`status:disconnected`、`fatal`、`ready`、`stopped`、`deleted`、`node.disconnected`、`site.changed`）；`working:true` 的 `reason` 可为 `turn.started`、`status:running`、`status:active`、`site.changed`。

### 前端 UI

- **位置**：`WorkingIndicator.vue` 挂在 `ThreadPanel.vue` 的 thread 视图内；`RoomActivityLine.vue` 在 `DesktopLeaderPage.vue` 的房间时间线末尾显示「在工作」状态行（`data-testid="activity-working"`）。Boss 房保留既有“正在整理…”（`cos-typing`，由 cos busy/starting 驱动）不改；指示对 leader、niuma、cos 生效（同房多 agent 各自一行、按 `roomId` 精确匹配），窄屏复用同一套组件。
- **样式/稳定性**：头像 + 姓名 + “干活中…”，虚线 pill（`WorkingIndicator.vue`，非 `.message-item` / `.msg`，无时间戳，不进入消息列表/DB）。
- **DOM 钩子**：`[data-testid="working-indicator"][data-room-id][data-count][role="status"]`；每个 agent 为 `[data-testid="working-agent"][data-agent-id][data-agent-role]`。样式在 `WorkingIndicator.vue` scoped，`prefers-reduced-motion` 下关闭动画。
- **状态仓库**：`web/src/stores/working.ts`（只存 id/name/role/room；SSE `agent.working` 驱动；`agent.status` 非 running 作为兜底清理；`site.changed` 移动；SSE `reconnecting`/`offline`/`stop`/`reset` 清空，`live` 重连后用 `refreshGlobalState`（含 `/cos`）对账）。竞态保护：REST 快照只对“请求发出后没有更新 live 信号”的 agent 生效，旧快照不会覆盖新 start/clear。
- **不持久化**：指示器不写 `messages` 行、不发 `message.created`、不建 room；E2E/Go 测试断言消息数不因指示器增加且消息文本不含“干活中”。

### 观测与证据命令

- **实时 SSE**（boss token；`after=0` 或省略会回放 ring 尾部，观察新事件建议先取 `LastID` 或用 `after` 当前尾号）：

  ```bash
  curl -sN -H "Authorization: Bearer $BOSS_TOKEN" \
    "http://127.0.0.1:4517/api/v1/events?after=0" \
    | grep --line-buffered '"type":"agent.working"'
  ```

- **Hub 日志**（结构化 slog；每次 start/clear 状态迁移各一行，重复信号不刷屏）：

  ```bash
  grep 'agent working state' "$DATA_DIR/logs/hub.log"
  # msg="agent working state" event=agent.working agentId=... agentName=... role=... roomId=... working=true|false reason=...
  ```

- **浏览器/Playwright 实时 DOM**：`[data-testid="working-indicator"][data-room-id="<roomId>"]`、`[data-testid="working-agent"][data-agent-id="<agentId>"]`（文本含“干活中”）；发送消息后应在 `turn.started` 后迅速出现；中途 ack 不使其消失（active-turn），最终回复/回合结束、错误、stop/archive/delete、断连时空闲后 `working-indicator` 数量回到 0；刷新后按投影恢复或保持为空。
- **自动证据**：

  ```bash
  # 后端：app 生命周期/清理/多 agent/site 移动/office 可见/stop/archive/node disconnect
  # + B1 终态后迟到事件/站点竞态拒绝、active-turn 中途 ack 不清除回归
  go test ./internal/app -run TestWorking -count=1 -v
  # Hub SSE 实流：agent.working start/clear、无消息持久化、office 可见
  go test ./internal/hub -run TestAgentWorkingSSE -count=1 -v
  # 前端 store + 组件
  cd web && pnpm vitest run test/smoke/working.test.ts
  # E2E（真实 hub + 浏览器 + 真实 SSE；隔离 hub 用 AG_FAKE_TURN_HOLD_MS 让假回合在 started 与回复之间停留以便观察）
  cd test/e2e && H3_EVIDENCE_DIR=/tmp/ag-h3-evidence E2E_HUB_PORT=45990 \
    ./node_modules/.bin/playwright test tests/23-working-indicator.spec.mjs
  ```

- E2E 仅测试钩子：`AG_FAKE_TURN_HOLD_MS`（毫秒；默认 0，fake runtime 在 `turn.started` 与回复间等待，仅 E2E/开发；不影响生产 runtime）；`startIsolatedHub({ env })` 可为隔离 hub 传额外环境变量。
