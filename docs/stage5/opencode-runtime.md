# OpenCode runtime（第 5 个正式 runtime）— Stage 5

> **M8 历史记录（2026-12-17）**：本页记录 M8 时期的 `opencode run` one-shot 接入、smoke 与当时限制，**不是当前行为**。M10 已完成常驻整改：现行为 per-agent 常驻 `opencode serve --stdio`（v2 HTTP+SSE），`opencode run` 路径已删除、无 fallback；当前口径见 [docs/runtime.md](../runtime.md)、[docs/runtime-integration-standard.md](../runtime-integration-standard.md) 与 [m10-closeout.md](m10-closeout.md)。
>
> **2026-12-18（M14）更新**：OpenCode 的 turn 超时已从 wall-clock 硬上限改为**空闲计时**——活跃 turn 所属 session 的进展事件（text delta、tool input/called/success/failed、usage.updated、execution.started、permission.asked）重置计时；默认空闲预算 **10 分钟**，显式配置上限 **30 分钟**（manager 对 OpenCode 保证 ≥30s，且不再按 175s 截断；其他 runtime 的 170s 默认 / 30s–175s 校验不变）。真正静默超时仍中断并报 `TURN_TIMEOUT`（`code`/`message`/`retryable` 形状不变），可恢复。见 [docs/runtime.md](../runtime.md) 与 [m14-bootstrap-blockers.md](m14-bootstrap-blockers.md) §7.1。

- 状态：**已接入并通过真实免费模型 smoke（2026-12-17；M8 完成；历史记录）**；**当前行为见 [docs/runtime.md](../runtime.md)、[docs/runtime-integration-standard.md](../runtime-integration-standard.md) 与 [m10-closeout.md](m10-closeout.md)：per-agent 常驻 driver（`opencode serve --stdio`），不接受 one-shot、不保留 fallback；本页 one-shot 接入/限制为 M8 历史记录**。`make check` 绿、E2E 29/29、distributed F1–F11 本地 ALL PASS；lead 合并 `82e3ea8` 后在 HEAD 复跑：`make check` 绿、E2E 29/29、distributed F1–F11 ALL PASS **63.0s**（本页 §8 的 64.0s 为合并前实测）。**2026-12-17 M10 整改前更正：当时实现是每 turn spawn 一次 `opencode run` 的 one-shot 例外，不符合统一常驻标准；已列为 M10 必须整改项——该整改已完成（`c8fbab9`），见 [m10-closeout.md](m10-closeout.md)。**
- 运行时：`opencode`（OpenCode v2.0.32，`/opt/homebrew/bin/opencode`）；平台内为 in-process driver（与 codex / claude / pi 同层），外层仍是 Hub + Node 架构。
- 关联：[operator 指南](../guide/operator.md#6-runtime-准备)、[distributed-node 指南](../guide/distributed-node.md)、[`internal/runtime/adapters/opencode/`](../../internal/runtime/adapters/opencode/)。

## 1. 为什么加 OpenCode

OpenCode v2 自带一批**免费模型**（免登录、无需 API Key），适合在 Stage 5 用来测 prompt / skills / 角色层与项目层协作。平台把它作为第 5 个正式 runtime；不改变前 4 个 runtime（dsh / codex / claude / pi）与 fake 的行为。

## 2. 能力与实现要点

| 项 | 行为 |
|---|---|
| 驱动方式 | 每次 turn 一个 `opencode run --standalone --format json --auto` 进程（OpenCode 的 non-interactive run 是一次性的）；driver 在 hub 进程内按 agent 串行调度 turn，超时/取消 kill 进程组 |
| session | 首轮**不传 `--session`**，由 OpenCode 隐式创建；adapter 从 JSONL 的 `sessionID` 学回 id，并在 `turn.end` 前用第二条 `ready` 帧告知 supervisor；后续 turn 与 stop→start / idle sleep→wake 均传 `--session <ses_...>` 续聊 |
| prompt 注入 | app 组合好的最终 `AgentSpec.SystemPrompt` 原样写入 `<agentDir>/opencode/instructions.md`（0600），通过隔离 config 的 `instructions: [绝对路径]` 注入（OpenCode 在每个 turn 读取）；实测模型能复述系统提示里的唯一 marker |
| MCP | 把平台 `/mcp` 挂为 remote MCP：`mcp.servers.platform = { type:"remote", url, oauth:false, protocol:"legacy", codemode:false, headers:{Authorization:"Bearer {env:AG_AGENT_TOKEN}"} }`；`protocol:"legacy"` 对齐 hub 的 MCP 2025-06-18，`codemode:false` 让 65 个工具保持为原生工具（`platform_whoami` / `platform_room_say` …） |
| 权限 | 非交互 turn 固定 `--auto`（MCP 工具实测可调用）；未做平台 `permissionMode` → OpenCode 权限规则的映射，也**没有**额外 deny 规则——`--auto` 会自动批准 OpenCode 未被显式拒绝的操作（含 shell / edit），这是已知安全边界（见 §7） |
| 模型 | `provider/model` 规则见 §3；`--model` 显式传入并从 config 兜底；空 model 只回退到**免费**默认，不静默选付费模型；错误不自动换模型 |
| 隔离 | 每 agent：`HOME=<agentDir>/opencode-home`（含 `.config/.local/share/.local/state/.cache`）、`OPENCODE_CONFIG=<agentDir>/opencode/opencode.json`、`OPENCODE_CONFIG_DIR=<agentDir>/opencode`、`OPENCODE_DISABLE_PROJECT_CONFIG=1`；不读写用户全局 `~/.config/opencode` / `auth.json`，也忽略仓库里的项目 `opencode.json`。子进程 `PWD` 显式设为 agent cwd（否则 OpenCode 会从继承的 `PWD` 把 workspace 认成 hub 的仓库目录） |
| 安全 | token 只从子进程 env 取（`AG_AGENT_TOKEN`，`{env:...}` 插值），config / instructions 0600、目录 0700 且不含 token 字面量；错误/stderr 先对 env 中 `*TOKEN*/*SECRET*/*KEY*` 值做脱敏。对话与工具调用发生在 `AgentSpec.Cwd`（Node 的 agent workspace） |
| 队列/steer | 同一 agent 同时只跑一个 turn；进行中到达的 send 进入队列（`Limits.FollowupQueueMax`，默认 8 / manager 传 20），满则 `QUEUE_FULL`。OpenCode one-shot 无法中途注入，`steer` 显式降级为下一轮 followup（`appliedMode=followup`, `degraded=true`） |
| 取消 / 超时 / 错误 | cancel：kill 进程组 → `cancel_result(cancelled=true)` → `turn.end reason=cancelled`，driver 可继续复用；超时（2026-12-18 M14 起为**空闲计时**，替代 M8 的 170s wall-clock）：活跃 turn 所属 session 的进展事件重置计时，默认空闲 **10 分钟**、显式配置上限 **30 分钟**（manager 保证 ≥30s），静默超限才报 `TURN_TIMEOUT` 并中断；JSONL `error` → `provider.quota`/429 映射 `TURN_FAILED`（retryable）、401/403 → `AUTH_REQUIRED`、model not found → `RUNTIME_VERSION_UNSUPPORTED`；进程崩溃 → `RUNTIME_EXIT` + stderr 尾部 |
| 事件 | JSONL `text` → `text`；`tool_use` → `status(phase=tool_end, tool, toolCallId, ok)`；`step_start/step_finish` 仅内部消费；发生 `turn.start` / `turn.end`（正常 `end_turn`、`cancelled`、`timeout`、`error`） |

引擎注册/接线：`internal/domain/shared/types.go`（`RuntimeOpencode`，`Runtimes()` 末尾追加）、`internal/runtime/adapters/adapters.go`、`internal/runtime/detect.go`、`internal/runtime/manager.go`、`internal/app/metrics.go`、`internal/app/secretary.go`、`internal/node/node.go`（能力探测走 `shared.Runtimes()`，**有 opencode 才上报**，不在所有环境写死）、Web runtime 列表/默认（`web/src/api/meta.ts`、`CreateLeaderDialog.vue`、`Onboarding.vue`、`settingsView.ts`、Secretary 设置）。

## 3. 免费模型与默认策略

无登录态下本机 `opencode models --standalone` 列出 12 个免费模型：

`opencode/deepseek-v4.1-flash-free`、`opencode/big-pickle`、`opencode/mimo-v2.6-flash-free`、`opencode/nemotron-3.5-lightning-free`、`opencode/nemotron-3.5-super-vl-free`、`opencode/nemotron-3-ultra-free`、`opencode/ll-alpha-free`、`opencode/longcat-2.5-preview-free`、`opencode/muse-spark-1.3-contributor-free`、`opencode/cat-jam-free`、`opencode/glm-5.3-flash-free`、`opencode/space-bunny-free`。

- 实测可调用：`deepseek-v4.1-flash-free`（真实 smoke PASS）、`big-pickle`（真实 smoke PASS）、`mimo-v2.6-flash-free`、`nemotron-3.5-lightning-free`（短探针 PASS）；`cat-jam-free` / `glm-5.3-flash-free` / `space-bunny-free` 当时返回 `Model unavailable: ...`（`provider.no-route`，与上架/地区有关）。以 `opencode models` 实时结果为准。
- **默认模型（空 model）**：`opencode/deepseek-v4.1-flash-free`（`opencode.DefaultModel`，测试固定断言它带 `-free`）；不静默回退到付费模型、不自动切换模型。
- **model 规则**（`resolveModel`）：
  - `model` 已含 `/` → 原样使用（`opencode/big-pickle`、`deepseek/deepseek-chat`）；
  - `model` 为裸名（如 `big-pickle`）→ 前缀 provider；provider 缺省为 `opencode` → `opencode/big-pickle`；
  - provider=`opencode` + 空 model → 免费默认；provider 非 opencode + 空 model → **报错**（避免猜一个付费/错误模型）；
  - 含空白或空段（`/x`、`x/`）→ 报错。
- **凭据**：免费模型无需登录。付费 provider 可通过 hub/node **进程环境变量**提供（如 `OPENCODE_API_KEY`、`DEEPSEEK_API_KEY`、`ANTHROPIC_API_KEY` …；实测 `OPENCODE_API_KEY` 会扩出 `opencode-go/*` 目录、`ANTHROPIC_API_KEY` 会扩出 `anthropic/*` 目录）。per-agent 隔离 HOME 意味着**不读取**用户在终端 `opencode auth login` 写入全局 `~/.local/share/opencode/auth.json` 的登录态；需要该登录态的场景目前是限制（§7）。付费调用未做 smoke。

## 4. 用法

```bash
# 1) 安装 opencode v2（本机 /opt/homebrew/bin/opencode；放在 Node 服务用户的 PATH 里）
opencode --version   # opencode v2.0.32

# 2) 正常启动 hub + node（Node 能力探测会自动上报 opencode，/meta 也会出现）
# 3) UI 创建 leader/secretary：Runtime 选 OpenCode；model 留空 = 免费默认
#    也可填 opencode/deepseek-v4.1-flash-free、opencode/big-pickle，或裸模型名
```

- UI：`RUNTIME_ORDER` = `dsh, codex, claude, pi, opencode, fake`（fake 仍只由 `AG_E2E_FAKE_RUNTIME=1` 暴露）；Onboarding 选 OpenCode 时默认填 `deepseek-v4.1-flash-free` / provider `opencode`，其他 dialog 留空即走 adapter 免费默认。
- 手工创建（API）：`POST /api/v1/agents {"name":"...","runtime":"opencode","model":"opencode/deepseek-v4.1-flash-free","provider":"opencode","prompt":"..."}`。
- Node 上需安装 opencode CLI（见 [distributed-node](../guide/distributed-node.md)）；没有 opencode 的远端节点能力列表不变。

## 5. 真实 smoke（免费模型；真实 hub + node + opencode）

临时目录 `/tmp/ag-opencode-smoke/run-*`（不动 `~/.agent-groups` / `.dev/data` / 旧证据），`make build` 的 `bin/agent-groups hub --data-dir <tmp>/hub-data --port <随机>`（hub 自动拉起 local node）。驱动脚本在 `/tmp/ag-opencode-smoke/run.mjs`（未入库，可复跑）。两轮真实免费模型均 PASS：

| 项 | 主 smoke（deepseek free） | 备选 smoke（big-pickle） |
|---|---|---|
| root | `/tmp/ag-opencode-smoke/run-MXR4OOIC`（final binary；早前 `run-MXR31658` 同配置也 PASS） | `/tmp/ag-opencode-smoke/run-MXR3293I` |
| model | `opencode/deepseek-v4.1-flash-free` | `opencode/big-pickle` |
| leader / room | `bright-ethan` / `room_20261217T053805_90c341ab` | `dear-leo` / `room_20261217T045239_113b7a7a` |
| sessionId | `ses_d7d7e03f2ffe3bBTTsRDX7HX6C` | `ses_d7da79c55ffeghTJFERd8UIbcB` |
| turn1 回复 | seq=2，`authorKind=leader`；含 agentId、系统提示口令、唯一标记 | seq=2；同左 |
| turn1 工具（turn record） | `whoami ok`、`room_say ok` | `whoami ok`、`room_say ok`（+ `no_reply ok`） |
| turn1 回复文本（脱敏原文） | `whoami agentId: bright-ethan` / `系统提示口令: OC_SYSPROMPT_MXR4OOIC` / `唯一标记: OC_TURN1_MXR4OOIC` | 含 `agentId: dear-leo` / `OC_SYSPROMPT_MXR3293I` / `OC_TURN1_MXR3293I` |
| turn record | `runtime=opencode`、`runtimeVersion=opencode v2.0.32`、`outcome=completed`、`sessionId` 同上 | 同左 |
| stop → start | `sessionId` 前后相同（`same=true`）；`state.json` 保留 `sessionId`/`processState=stopped` | 同左 |
| turn2 回复 | seq=4：`上一轮唯一标记: OC_TURN1_MXR4OOIC` / `本轮新标记: OC_RECALL_MXR4OOIC`（recall=true） | seq=4：`上一轮唯一标记（回忆）：OC_TURN1_MXR3293I` + `OC_RECALL_MXR3293I` |
| turn2 工具 | `room_say ok` | `room_say ok`（+ `no_reply ok`） |
| MCP / 配置 | `mcp connected server=platform tools=65`（两轮各一次）；config 0600、token 字面量不在 config/instructions；`instructions` 含系统提示 marker（1650B system prompt / 1591B instructions） | 同左 |
| 进程参数 | 第 1 轮：`opencode run --standalone --format json --auto --model opencode/deepseek-v4.1-flash-free`（**无 `--session`**）；stop→start 后：`… --session ses_d7d7e0…` | 同左（`opencode/big-pickle`） |

其他验证点：

- 系统提示注入：leader 的 `prompt` 里写入口令 `OC_SYSPROMPT_<run>`，模型在 room_say 文本里原样复述 → `instructions` 注入链路真实生效（不只是文件存在）。
- `location services booted directory=/private/tmp/ag-opencode-smoke/run-MXR4OOIC/workspace/bright-ethan`：OpenCode 的 workspace/git root 是 agent 的 workspace，不是 hub 仓库（`PWD` 修复生效）。
- `GET /api/v1/meta` → `runtimes.opencode = {bin:"/opt/homebrew/bin/opencode", available:true, version:"opencode v2.0.32"}`；local node `capabilities.runtimes` 含 `{id:"opencode", version:"opencode v2.0.32"}`。
- 单元测试（fake opencode CLI）：`go test ./internal/runtime/adapters/opencode/` 覆盖 model 归一/默认（空 model 只能回退免费默认）、JSONL 解析、session 首轮隐式创建 + 续聊、队列/steer 降级、cancel 后复用、超时恢复、provider 错误映射（quota/auth/crash）、MCP config 的 env 插值且无 token 字面量、文件 0600/目录 0700、PWD/隔离 env、缺失 binary 的 `RUNTIME_NOT_FOUND`。

### 5.1 回归门禁（最终代码；2026-12-17）

- `make check`：**PR gate OK**（gofmt / go vet / 全部 Go 单测 / `pnpm typecheck`）。
- `make e2e`（单 runner，`E2E_HUB_PORT=45990`）：**29 passed（1.2m）**。期间遇到一次 Stage 4 已知的 `08-autogit` 偶发超时（测试内 `git ls-files` 等待 auto-git commit 40s 未出现，随后 webServer 被空闲回收导致后续连带失败）；清理进程后**单 runner 重跑 29/29 通过**，与本次 opencode 改动无关（E2E 走 fake runtime）。
- `node test/distributed/run.mjs --bin ./bin/agent-groups --strict --timeout 40`：**F1–F11 ALL PASS（64.0s）**；本地 node capabilities 已包含 opencode，fake runtime 用例不受影响。
- 另修复 `agentSupervisor.handleReady` 一个既有竞态（先 close(readyCh) 再写 session → `Spawn` 返回后立刻 `SessionID()` 偶发读到空串）；改为先写 session/state 再放行 readyCh，`TestDriverRestartWithBackoffAndResume -count=8` 稳定通过。

## 6. 失败模式 / 排障

| 现象 | 原因/处理 |
|---|---|
| 免费模型报 `Free usage limit reached` **且是首轮** | v2.0.32 的坑：对**不存在**的 session 显式传 `--session <new>`（本意是「create if not exists」）会被网关当成 free-limit 拒绝；与真实额度无关（同一模型带已存在 session 或不带 `--session` 可正常调用）。本 adapter 首轮不传 `--session`，从 JSONL 学 id；不要手工改回首轮传 id |
| 续聊第一节就报 `Free usage limit reached` | 持久化的 session id 在 OpenCode 侧已不存在（例如 `opencode-home` 被清掉/换机）：带不存在的 `--session` 会命中上一条误报。可「重置会话」（清空 sessionId）让它重新按首轮流程建 session；这是当前限制，不是真的额度用尽 |
| `provider.quota` / `TURN_FAILED` | 真的免费额度耗尽（按 IP 共享，每日重置，非按模型）；换免费模型通常无效；等重置或走 Go/Console。adapter 不自动切换模型 |
| `AUTH_REQUIRED` | 付费 provider 凭据缺失/无效；免费模型不需要凭据 |
| `Model unavailable: ...`（`provider.no-route`） | 该免费模型当时不可用（上架/地区）；`opencode models --standalone` 重新选一个 |
| 没有回复 / lastTurn=deliveredNoReply | 看 `<nodeData>/logs/turns/<agentId>/*.jsonl` 的 toolCalls；系统提示要求对外回复必须 `room_say`；模型只输出 assistant text 不算回复（平台会发一次 reminder） |
| 启动 `RUNTIME_NOT_FOUND` | Node 服务用户 PATH 里找不到 `opencode`；`config.opencodeBin` / `OPENCODE_BIN` 可指定；重启 node 刷新能力 |
| `opencode run` 残留 | adapter 在 cancel/timeout/stop/panic 时 kill 进程组并清理 `agent.pid`；`--standalone` 不依赖也不留下后台 service。测试/排障可用 `pgrep -fl 'opencode run'` |
| 老数据迁移 | 无 schema 变化；旧 runtime 不受影响。opencode 的 per-agent 状态在 `<nodeData>/agents/<id>/opencode/` 与 `opencode-home/`，均可重新生成（session 丢失=新会话） |

## 7. 已知限制 / 未完成

1. **不读取 OpenCode 全局登录态**：per-agent 隔离 HOME 下 `opencode auth login`（全局 `auth.json`）不生效；免费模型不受影响；付费 provider 目前只能靠进程 env 凭据（未做付费真实调用验证）。若产品要支持「用本机 opencode 登录态跑付费模型」，需要另行设计受限凭据共享（不建议直接共享全局 home）。
2. **`--auto` 权限较宽**：未映射平台 `permissionMode`，也未配置细粒度 `permissions` 规则；`--auto` 会自动批准未被显式 deny 的 shell/edit 等操作（与 claude 的 acceptEdits / codex 的 sandbox 不相同）。后续可按 platform MCP 工具 allowlist / workspace 写入 deny 规则收紧。
3. **channels**：steer 只能降级为 followup（one-shot CLI 无法中途注入）；无 token/成本面板数据（只看 runtimeVersion、turn duration；opencode `step_finish` 的 tokens/cost 目前未上报到平台 obs）。
4. **多模型/配额**：不自动 fallback；`opencode models` 列表未注入 `/meta` 的 `models`（UI 模型输入为手填）；免费模型可用性随上架/地区变化。
5. **真实 smoke 范围**：本机真实 hub+node+opencode（非远程 Linux 节点、非跨机）；未做远程节点真实模型 smoke（远程节点需另装 opencode；F1–F11 仍用 fake）。
6. 已观测到 v2.0.32 首轮 `--session` 新建 bug 及绕行；若升级 OpenCode 后行为变化，需回归 `internal/runtime/adapters/opencode` 与真实 smoke。
7. 未改 `docs/stage5` 其它 prompt/frame 文档（属其它 task）；未 commit（按约定）。
