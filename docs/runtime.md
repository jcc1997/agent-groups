# Runtime 与执行节点

Agent Groups 支持的 runtime 及当前状态。接入规范见 [runtime-integration-standard.md](runtime-integration-standard.md)。

| Runtime | 接入方式（当前标准） | 状态 | 备注 |
|---|---|---|---|
| **Claude Code** | 长驻 `claude -p --input-format stream-json --output-format stream-json` | 已符合常驻标准 | 使用本机 `claude` CLI 登录态；per-agent workspace；权限模式映射见下 |
| **Codex** | 长驻 `codex app-server` JSON-RPC | 已符合常驻标准 | `codex login`；每 agent 独立 `CODEX_HOME`，只读复制用户配置；thread sandbox 跟随权限模式（见下） |
| **Pi** | 长驻 `pi --mode rpc` | 已接入（常驻 driver）；真机回合尚未补齐验收 | provider 凭据走 hub/node 环境变量 |
| **DSH** | 长驻 DSH Host + plugin（Unix socket） | 已符合常驻标准 | 由 DSH 插件控制面连接；per-agent `DSH_HOME`；provider 凭据走环境 |
| **OpenCode** | 长驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（v2 HTTP API + SSE） | 已符合常驻标准（M10 完成，`c8fbab9`） | 见下方「OpenCode 现状」 |
| `fake` | 进程内假 agent | 仅测试/开发 | `AG_E2E_FAKE_RUNTIME=1`；不调用模型，不可作为正式 runtime |

## 通用约定

- **per-agent 常驻 driver**：一个长驻 agent 进程/连接跨多轮复用；同一 agent 同时只跑一个 turn；支持 cancel/followup/steer、超时、崩溃恢复、stop→start 续同一 session（不支持时在能力里明确标注）。
- **隔离**：每 agent 独立 workspace、HOME/XDG、runtime home 与凭据；token/provider key 只走 env 或 0600 文件，不写 config/日志/仓库。
- **指令与 MCP**：平台组装的 system prompt/instructions（固定 L0 + persona + prompt-mode skills + hardRules）必须注入；平台 MCP endpoint 以 remote/MCP 配置接入（70 个工具），模型不靠 shell/curl 绕过。
- **Node 放置**：Node 通过 `node` 子命令运行并上报 runtime 能力；只有装了对应 CLI 的 Node 才出现在可放置列表。单机模式 Hub 自动拉起本机 Node。
- **模型/provider**：创建或配置 agent 时填写；空 model 使用 runtime 默认（OpenCode 默认免费模型 `opencode/deepseek-v4.1-flash-free`，可用性随 OpenCode 上架变化；可通过 `opencode models` 查看可用项）。

## 插话与打断（4-T6，2026-12-26）

Hub 默认投递仍是 `followup`（排队到当前轮结束）。只有两类投递在交付层升级为**中断投递**：

1. 批次/交付行里任一消息的 `data.interrupt == true`（`room_say` 的 `interrupt` 契约，3-T7）；
2. 接收方是 CoS（`agent.Role == cos`），且批次里有 Boss（`author_kind=boss`）在全 Hub 唯一的 Boss 房间（`store.BossRoom`，CoS Chat）发的消息。

交付层行为（`internal/app/delivery_interrupt.go`、`delivery.go`、`delivery_replay.go`）：

- **空闲**（`agent.Status` 不是 `running`/`starting`，或可查询到驱动没有活跃 turn）：直接 `ModeFollowup` 发送；若误发 steer 得到 `UNSUPPORTED_MODE`/`NO_ACTIVE_TURN`，回退 `followup` 重发一次（新 requestId `deliveryID + ":followup"`）。驱动无活跃 turn 时不调用 `Cancel`；若可确认驱动仍有活跃 turn 而拒绝了 steer，则先 `Cancel` 再回退。
- **正忙**：先 `ModeSteer`。
  - `applied == steer`：成功，`AppliedMode=steer`，不 `Cancel`；
  - `applied == followup`（驱动明确降级并已接受消息）：`Cancel` 当前轮，**不重发**，把已接受的消息视为排队 followup；各 adapter 的队列保留/自动起轮行为见下表（Claude/Codex/OpenCode 本地队列保留并自动起下一轮；DSH `keepInbox:true` 保留 inbox；Pi 无 adapter 本地队列），重发可能造成重复；
  - 驱动返回 steer 被拒/不支持（`STEER_REJECTED`/`STEER_FAILED`/`SEND_REJECTED`/`DELIVER_FAILED`/`UNSUPPORTED`）：`Cancel` 当前轮，再用新 requestId `deliveryID + ":followup"` 以 `ModeFollowup` 重发同一段文本；
  - `Cancel` 失败/超时：错误原样返回，沿用交付层现有重试/失败分类，绝不把未打断记成 `applied` 或 `AppliedMode=steer`；
  - 其他传输/背压错误（`QUEUE_FULL`/`BUSY`/超时等）：沿用现有 pending 重试与 replay 语义。
- **落库与重放**：`requested_mode` 如实记录本次初始请求的模式（忙的中断投递为 `steer`，否则 `followup`）；`applied_mode` 记录运行时实际返回的 `steer`/`followup`（降级场景为 `followup`）。`processReplayRowLocked` 重试/重放时从 `requested_mode=steer` 或持久化消息（`data.interrupt` / Boss 在 Boss 房发给 CoS）重新判定中断语义，首轮沿用行 ID 作为 requestId/seq，回退 followup 使用确定性的 `deliveryID+":followup"`，配合运行时 requestId 去重与 Node seq 检查点不产生第二轮。
- **Node 模式**：`hub.agent.deliver` 已带 `mode`，`node.ack` 回 `appliedMode`，`hub.agent.cancel` 走现有 `runtime.Cancel` 路径；node executor 按 `mode` 调 `Manager.SendWithRequestID` 并持久化 `lastAppliedSeq/lastAppliedMode`。本任务未改驱动 steer/cancel 原语本身。

用户可见性：中断成功时消息直接进当前轮，不新增「排队中」状态；驱动拒绝/不支持 steer 时 Hub 自动回退，用户不会看到失败提示，消息在当前轮取消后的新轮处理（Codex 空闲等无需打断的场景就按普通 followup 消息处理）。

五种 Runtime 的代码/测试结论（均为 adapter 源码与 fake/fixture 测试结论；仅 Claude 做了真实 CLI 验证）：

| Runtime | 忙时 steer | 空闲时 steer | Cancel 行为 | cancel 后已排队 followup |
|---|---|---|---|---|
| **Claude** | 支持：向常驻 CLI stdin 注入 stream-json `user` 消息，报告 `applied=steer`；在**下一个 step boundary** 生效，正在运行的工具不会被中止。真实 Claude Code CLI 2.1.358 已验证（见下）。 | adapter 显式降级：`applied=followup`（`degraded=true`）并新起一轮；Hub 正常会在空闲时直接发 followup。 | `handleCancel` 丢弃当前 CLI 进程并 `finishTurn("cancelled")`；`CancelResult` ok/cancelled=true。 | 保留：adapter 本地 `queue` 在 `finishTurn` 后由 `dispatchNextQueued` 自动起下一轮。 |
| **Codex** | 支持：对活跃 turn 调 JSON-RPC `turn/steer`；失败返回 `STEER_REJECTED`，成功 `applied=steer`。 | 不支持：返回 `UNSUPPORTED_MODE`（明确不静默降级）；Hub 回退 followup 新 requestId。 | 调 `turn/interrupt`；失败 `CANCEL_FAILED`；成功 `CancelResult` cancelled=true，之后由 `turn/completed(interrupted)` 收尾。 | 保留：`queuedSends` 在 `turn/completed` 后由 `maybeStartNext` 自动起下一轮（Codex 忙时 steer 被拒不会把消息排进队列，Hub 会 cancel+resend）。 |
| **Pi** | 支持：RPC `steer`；失败 `SEND_REJECTED`/`SEND_TIMEOUT`/`RUNTIME_EXITED`，成功 `applied=steer` 并上报 `status=steer_queued`。 | 已知边界：RPC `steer` 成功时仍报 `applied=steer` 但不会自动起轮；Hub 在空闲时直接发 `followup`，不依赖它。 | 上报 `cancelled = current!="" || streaming` 并发送 RPC `abort`；无 adapter 本地 followup 队列（流式 followup 用 Pi 的 `streamingBehavior:"followUp"`）。 | adapter 无本地队列；Pi 服务端在 `abort` 后对流式 followup 队列的处理未做真实 Pi 验证，T6 只覆盖 adapter/fake 测试。 |
| **OpenCode** | 支持：运行中 POST prompt `delivery:"steer"`；失败 `STEER_FAILED`，成功 `applied=steer`。 | adapter 显式降级：无活跃 turn 时 `applied=followup`（`degraded=true`）并新起一轮；有队列时排入本地队列。 | POST `/api/session/{id}/interrupt` 请求打断；宽限期后强制结束并重启 server；`finishTurn` 生成 `cancelled` 的 `turn.end`。 | 保留：本地 `queue` 在取消的 `finishTurn` 后由 `dispatchNextQueued` 自动起下一轮。 |
| **DSH** | 真实 plugin（`plugins/dsh/lib/host-bridge.js`）在 `isRunning()` 时调用 `agent.steer(message)` 并回 `appliedMode=steer`；失败回 `DELIVER_FAILED` 等错误。 | 真实 plugin 显式降级：`isRunning()==false` 时 `appliedMode=followup`、`degraded=true`、`degradeReason=agent-idle`，调用 `agent.followup` 起新轮。`testdata/fakedsh` 覆盖 idle 降级与 cancel 协议。 | 调 `runtime.agent.cancel({kind:'user'},{keepInbox:true})`，`CancelResult` ok 且 `cancelled=isRunning()`；失败 `CANCEL_FAILED`。 | 保留：`keepInbox:true` 明确保留排队 inbox，cancel 只打断当前轮，不丢已排队投递；真实 DSH Host 的忙时 steer/cancel 本轮未做真机验收（fakedsh/plugin 代码级）。 |

真实 Claude Code 验证（2026-12-26，`claude` 2.1.358）：

```bash
AG_RUN_REAL_DRIVER_INTEGRATION=1 go test ./internal/runtime/ -run 'TestRealDriverClaude(MidTurnSteer)?' -v -count=1
```

- `TestRealDriverClaudeMidTurnSteer`：真实 Claude 用 Bash 执行 `sleep 8` 的一轮进行中（TurnStarted 后 2s）发送 `ModeSteer`，返回 `applied=steer`；同一轮只有 1 个 `turn.finished`（status=completed），模型没有回复原指令的 `FIRST_DONE`，而是在工具结束后的下一步收到 steer 文本并回复 `STEERED`（约 8.5s，原 `sleep` 未被中止）；随后同一 session 的第二个 followup 轮正常回复 `SECOND_DONE`。
- `TestRealDriverClaude`：单轮 `PONG` 仍通过（2.34s）。
- 未做的真实 CLI 验证：Codex/Pi/OpenCode/DSH 的忙时 steer 与 cancel 仅按 adapter/fake/fixture 测试与源码确认，未在本轮真机跑；Claude 的 cancel 仅由 fakeclaude 测试覆盖（真实 CLI 的 cancel 未单独跑）。

## 每 Agent 的 Git 提交身份

- Hub 为每个 Agent 组装独立的提交身份，通过 runtime 子进程环境变量注入 `GIT_AUTHOR_NAME`、`GIT_AUTHOR_EMAIL`、`GIT_COMMITTER_NAME`、`GIT_COMMITTER_EMAIL`。名字取 Agent 显示名（空时回退 Agent ID），邮箱为 `<agentId>@agents.local`（基于不可变 ID 的稳定 ASCII 地址，不随改名变化）。
- 身份只走 env、覆盖宿主/全局 git 身份，**不写入任何 gitconfig**（系统/全局/仓库级均不写）。本机 in-process runtime 与 Node 模式一致：Hub 在 `AgentSpec` 中组装，Node 模式经附加线协议字段 `gitAuthorName`/`gitAuthorEmail`/`gitCommitterName`/`gitCommitterEmail` 下发，Node 再写入 runtime 子进程环境（committer 为空时回退 author）。
- **改名需重启**：`PATCH /agents/{id}/config` 改 `name` 只更新 Hub 数据；保存后前端提示需要重启，重启后新进程使用新名字，正在运行的进程在重启前仍沿用旧身份。
- **混用版本边界**：旧 Node 忽略这些附加字段；**新 Hub + 旧 Node** 会丢失身份字段，子进程回退宿主/全局 git 身份（旧 Hub + 新 Node 无字段，同样回退宿主身份）。

## macOS 上 agent 的 git 认证（GitHub.com HTTPS）

- 仅当节点（`agent-groups node run`）进程环境带有非空 `GH_TOKEN` 或 `GITHUB_TOKEN` 且系统为 macOS 时，平台为所有 agent/runtime 子进程环境（Claude/Codex/Pi/OpenCode 的 agent 进程、DSH Host 及 host-side DSH CLI）注入 `GIT_TERMINAL_PROMPT=0`，并在已有 `GIT_CONFIG_*` 环境配置之后追加两条 **GitHub.com HTTPS 作用域** 的 Git 环境配置：`credential.https://github.com.helper=`（空值重置）与 `credential.https://github.com.helper=!gh auth git-credential`。
- 因此 agent 对 `https://github.com/...` 的 `git push/fetch/clone` 走 `gh` 非交互认证，**不会调用 osxkeychain**，也不会因隔离 HOME + `x-access-token` 弹 macOS 钥匙串对话框。需节点 `PATH` 中有 `gh` 且 token 有效；若 `gh` 缺失/无效或 token 失效，GitHub.com HTTPS 认证会直接失败（`GIT_TERMINAL_PROMPT=0` 非交互，且不会回退到 osxkeychain）。显式 `-c credential.helper=...` 命令仍可用；token 只留在环境变量，不写入 git config/参数/日志/仓库。
- 重置只作用于 GitHub.com HTTPS：**不设置、不修改 `GIT_CONFIG_NOSYSTEM`**，也不修改系统/全局 gitconfig；其他 host 的凭据助手（系统/全局/本地配置）保持原样，SSH remote 认证不受影响。无 token、或非 macOS 时不注入（行为不变）。
- 范围仅 **GitHub.com HTTPS**；GitHub Enterprise（GHE）、其他非 GitHub host、GitHub plain HTTP 与 SSH 不在本修复范围，保留原行为（其他 host 若系统配置了 osxkeychain 仍可能使用它）。`GIT_TERMINAL_PROMPT=0` 对所有子进程 git 命令生效。

## 权限模式（permissionMode，2026-12-18）

- **角色默认（产品决策）**：leader 与 niuma 默认 `danger-full-access`——他们需要直接使用 shell、git 与测试，不能逐次等待审批；cos 默认 `workspace-write`。`permissionMode` 可显式配置为 `workspace-write` / `danger-full-access` / `read-only`；`workspace-write` 与 `read-only` 始终保持受限，不得因缺省或降级被提升为全权。
- **Claude Code**：`danger-full-access` → `--permission-mode bypassPermissions` 加 `--allow-dangerously-skip-permissions`（新版 Claude Code 要求二者同时传入）；`workspace-write` → `acceptEdits`，`read-only` → `plan`，后两者均不传 `--allow-dangerously-skip-permissions`；缺省/未知值回退 `acceptEdits`（ADR-0008：不默认 bypass）。
- **Codex**：`Config.Sandbox` 为空时由 `PermissionMode` 派生 thread sandbox——`danger-full-access`（含 `bypasspermissions`/`full`）→ `danger-full-access`；`read-only`（含 `readonly`/`plan`）→ `read-only`；`workspace-write`/`default`/空/未知 → `workspace-write`；显式 `Sandbox` 始终优先。
- **风险取舍**：在 Claude 上 `danger-full-access` 是 CLI 级权限 bypass，在 Codex 上是无沙箱的主机访问（可读写主机文件、执行 shell）；这是为让 leader/niuma 完成真实工作而**有意接受的主机级 bypass 风险**（见 [SECURITY.md](../SECURITY.md)）。OpenCode 的 `danger-full-access` 仍由 session ruleset 拒绝敏感读取（见下）；cos 或显式降级为 `workspace-write`/`read-only` 的 agent 不应被提升到该模式。
- **证据边界**：上述 Claude 映射由 fake Claude CLI 的 argv dump 断言（`TestClaudePermissionModeArgs`），Codex 由 fake `thread/start` 参数断言（`TestCodexSandboxMapping`、`TestCodexSandboxFollowsPermissionMode`），角色默认由 `TestPermissionModeDefaults` 固定；均为 fake/参数级证据，未在真实 Claude/Codex CLI 上真机验收。

## OpenCode 现状（M10 常驻整改完成）

- OpenCode 是第 5 个 runtime，M8 以 one-shot `opencode run` 接入；2026-12-17 M10 已完成常驻整改（commit `c8fbab9`）：per-agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1` 的 v2 HTTP+SSE driver，**`opencode run` one-shot 路径已删除、不保留 fallback**。
- 真实 2-turn smoke 通过（OpenCode v2.6.0）：同一常驻 server / 同一 session `ses_d7c27cd40ffe5u13F0qdWGsfBw` 跨两轮与 stop→start 复用；`whoami` / `room_say` MCP 工具 ok、system prompt / instructions marker 生效；单常驻 server 进程、stop 后无残留、无 `opencode run` 进程；turn1 12574ms / turn2 7778ms。证据与收口判定见 [history.md](history.md)（历史 M10 记录）。
- 权限：不再使用 `--auto`；每个 session 下发显式 permission ruleset，`permission.asked` 由 driver 自动应答——默认 `workspace-write` 允许平台 MCP 与 workspace 内读写，拒绝敏感读取（hub.log / hub-data / 凭据等）与 workspace 外读/写，并**默认拒绝 bash/shell**（OpenCode v2 bash 无 OS sandbox；`danger-full-access` 为显式 opt-in，敏感读取仍拒绝）；`read-only` 拒绝变更操作。**Node 本地工具 tmp 读取**：OpenCode v2.6.0 规则匹配是字面路径、最后匹配生效（workspace 内文件由 `FileAccess.resolve` 转成相对 resource，如 `.agent-groups/tmp/<run>/output.txt`）。因此本 agent 自己 `<cwd>/.agent-groups/tmp/**` 的读取规则是 **`ask`（不是 allow）**：强制进入 driver 的 `permissionDecision`，先解析 symlink/真实路径，只有仍落在该 agent 自己的 tmp 根内才放行；symlink 逃逸、tmp 根被 symlink 替换或目标缺失一律 reject（**含 `danger-full-access`**）。其他 `.agent-groups`（绝对路径与相对路径）在规则层 `deny`（修复相对 `.agent-groups` 落入基线 allow 的问题）；tmp 内写入/编辑在 `workspace-write` 下仍拒绝。说明：OpenCode 规则层不跟随 symlink，其他普通 workspace 路径的既有 symlink 行为不在本改动范围。
- turn 超时（M14，2026-12-18）：基于活跃 turn 所属 session 的**进展事件重置的空闲计时**（text delta、tool input/called/success/failed、usage.updated、execution.started、permission.asked）；其他 session、超时/取消后的迟到事件与未知事件不续命（取消/超时后启动的下一轮须先收到自己的 `execution.started` 才接受进展重置）。默认空闲预算 **10 分钟**，显式配置上限 **30 分钟**（manager 对 OpenCode 保证 ≥30s；显式 >175s 的 OpenCode 覆盖不再被截断）；其他 runtime 的 driver 默认 170s 与 manager 的 30s–175s 显式覆盖校验不变。真正静默超时 → interrupt → `TURN_TIMEOUT`（`code`/`message`/`retryable` 形状不变，可恢复）；`lastError` 在 agent 保持 `error`（如 `TURN_TIMEOUT` 后的 `turn.finished` 映射 idle 被拒绝）时保留，只有成功转换到 running/idle 才清除。
- 已知边界：真实 Mac 的 mid-turn steer/cancel、`permission.asked→reply→ReadTool` 端到端与 own-tmp 读取/symlink 拒绝尚未做真机验收（fake server 单测 + 真实 v2.6.0 规则层 permission 测试覆盖）；SSE 断线重连不重放已错过事件；空 model 默认免费 `opencode/deepseek-v4.1-flash-free`；OpenCode v2 的 `GET /api/config` 会回显 env 明文，因此本地 API URL / password 只在 driver 内使用、不对外泄露。
- 接入历史（M8 one-shot 接入与当时限制）与常驻 spike 已移出工作树，见 [history.md](history.md)（历史 M8/M10 记录）；当前实现以本节为准。

## 相关

- [runtime-integration-standard.md](runtime-integration-standard.md)（10 条准入标准、当前状态表、教训）

## H3 工作状态（`agent.working`，2026-12-19）

issue `req_20261217T140447_29e2b3b9`：Leader / niuma 开始干活时，其**当前 site 房间**立即显示临时的“干活中…”指示；不写入 `messages`/DB、不新建房间、不生成假聊天消息，不做逐 token 流式输出。提示层的“先回复/ack”规则由对应改动负责；本层只提供 Hub 自动状态 + 可见指示。

### 后端语义

- **开始**：runtime 归一化事件 `turn.started`（或 `status: running|active`）到达 Hub 后，发布 SSE `agent.working`，`roomId` 取该 agent 的当前 site（`resolveSiteRoomID`）。同一 `(agentId, roomId)` 的重复 start/status 去重，不重复发事件。
- **清理**：`turn.finished`、非 running 的 `status`（`idle`/`error`/`stalled`/`offline`/`disconnected`/`restarting`/`ready` 等）、`fatal`、`ready`、`stop`/`archive`/`delete`、节点 WebSocket 断连（`UnregisterNodeConnection` 仅清 live 状态，DB 状态仍由既有 node hello/reconcile 负责）。清理事件仍带原 `agentId`/`roomId`/`since`，`working:false`。
- **只对 boss 可见房间发布**：office 房间与 office 消息同等不可见（`BossEventVisible` 过滤 `agent.working`）；niuma 只有会议房间是 boss 可见的当前 site（office 保持不可见）。
- **当前 site 变更**：回合进行中 agent 移动 site（`room_enter` / 被召回 / 会议确认等）时发布一条 `working:true` + 新 `roomId`（`reason:"site.changed"`，保留 `since`），旧房间不残留；移到 office（不可见）或不再 running 时发 `working:false`。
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

- **位置**：Leader 房间（`DesktopLeaderPage`/`MobileLeaderPage`，直聊 + 验收 timeline 末尾）与会议讨论（`MeetingDesktop`/`MeetingMedium`/`MeetingMobile`/讨论-only `BoardWorkspace`）；`MeetingRoomPage` 把 `roomId` 传入。Boss 房保留既有“正在整理…”（`cos-typing`，由 cos busy/starting 驱动）不改；新指示在 Leader/验收/会议房间对 leader、niuma、cos 生效（同房多 agent 各自一行、按 `roomId` 精确匹配）。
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
  # 后端：app 生命周期/清理/多 agent/site 移动/office 隐藏/stop/archive/node disconnect
  # + B1 终态后迟到事件/站点竞态拒绝、active-turn 中途 ack 不清除回归
  go test ./internal/app -run TestWorking -count=1 -v
  # Hub SSE 实流：agent.working start/clear、无消息持久化、office 不泄漏
  go test ./internal/hub -run TestAgentWorkingSSE -count=1 -v
  # 前端 store + 组件
  cd web && pnpm vitest run test/smoke/working.test.ts
  # E2E（真实 hub + 浏览器 + 真实 SSE；隔离 hub 用 AG_FAKE_TURN_HOLD_MS 让假回合在 started 与回复之间停留以便观察）
  cd test/e2e && H3_EVIDENCE_DIR=/tmp/ag-h3-evidence E2E_HUB_PORT=45990 \
    ./node_modules/.bin/playwright test tests/23-working-indicator.spec.mjs
  ```

- E2E 仅测试钩子：`AG_FAKE_TURN_HOLD_MS`（毫秒；默认 0，fake runtime 在 `turn.started` 与回复间等待，仅 E2E/开发；不影响生产 runtime）；`startIsolatedHub({ env })` 可为隔离 hub 传额外环境变量。
