# Runtime 与执行节点

Agent Groups 支持的 runtime 及当前状态。接入规范见 [runtime-integration-standard.md](runtime-integration-standard.md)；部署与模型配置见 [guide/operator.md](guide/operator.md#6-runtime-准备)。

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
- **指令与 MCP**：平台组装的 system prompt/instructions（固定 L0 + persona + prompt-mode skills + hardRules）必须注入；平台 MCP endpoint 以 remote/MCP 配置接入（66 个工具），模型不靠 shell/curl 绕过。
- **Node 放置**：Node 通过 `node` 子命令运行并上报 runtime 能力；只有装了对应 CLI 的 Node 才出现在可放置列表。单机模式 Hub 自动拉起本机 Node。
- **模型/provider**：创建或配置 agent 时填写；空 model 使用 runtime 默认（OpenCode 默认免费模型 `opencode/deepseek-v4.1-flash-free`，可用性随 OpenCode 上架变化；可通过 `opencode models` 查看可用项）。不同 runtime 的凭据来源见 [guide/operator.md](guide/operator.md#6-runtime-准备)。
- **Node 部署/安全/撤销**：[guide/distributed-node.md](guide/distributed-node.md)。

## macOS 上 agent 的 git 认证（GitHub.com HTTPS）

- 仅当节点（`agent-groups node run`）进程环境带有非空 `GH_TOKEN` 或 `GITHUB_TOKEN` 且系统为 macOS 时，平台为所有 agent/runtime 子进程环境（Claude/Codex/Pi/OpenCode 的 agent 进程、DSH Host 及 host-side DSH CLI）注入 `GIT_TERMINAL_PROMPT=0`，并在已有 `GIT_CONFIG_*` 环境配置之后追加两条 **GitHub.com HTTPS 作用域** 的 Git 环境配置：`credential.https://github.com.helper=`（空值重置）与 `credential.https://github.com.helper=!gh auth git-credential`。
- 因此 agent 对 `https://github.com/...` 的 `git push/fetch/clone` 走 `gh` 非交互认证，**不会调用 osxkeychain**，也不会因隔离 HOME + `x-access-token` 弹 macOS 钥匙串对话框。需节点 `PATH` 中有 `gh` 且 token 有效；若 `gh` 缺失/无效或 token 失效，GitHub.com HTTPS 认证会直接失败（`GIT_TERMINAL_PROMPT=0` 非交互，且不会回退到 osxkeychain）。显式 `-c credential.helper=...` 命令仍可用；token 只留在环境变量，不写入 git config/参数/日志/仓库。
- 重置只作用于 GitHub.com HTTPS：**不设置、不修改 `GIT_CONFIG_NOSYSTEM`**，也不修改系统/全局 gitconfig；其他 host 的凭据助手（系统/全局/本地配置）保持原样，SSH remote 认证不受影响。无 token、或非 macOS 时不注入（行为不变）。
- 范围仅 **GitHub.com HTTPS**；GitHub Enterprise（GHE）、其他非 GitHub host、GitHub plain HTTP 与 SSH 不在本修复范围，保留原行为（其他 host 若系统配置了 osxkeychain 仍可能使用它）。`GIT_TERMINAL_PROMPT=0` 对所有子进程 git 命令生效。

## 权限模式（permissionMode，2026-12-18）

- **角色默认（产品决策）**：leader 与 niuma 默认 `danger-full-access`——他们需要直接使用 shell、git 与测试，不能逐次等待审批；secretary 默认 `workspace-write`。`permissionMode` 可显式配置为 `workspace-write` / `danger-full-access` / `read-only`；`workspace-write` 与 `read-only` 始终保持受限，不得因缺省或降级被提升为全权。
- **Claude Code**：`danger-full-access` → `--permission-mode bypassPermissions` 加 `--allow-dangerously-skip-permissions`（新版 Claude Code 要求二者同时传入）；`workspace-write` → `acceptEdits`，`read-only` → `plan`，后两者均不传 `--allow-dangerously-skip-permissions`；缺省/未知值回退 `acceptEdits`（ADR-0008：不默认 bypass）。
- **Codex**：`Config.Sandbox` 为空时由 `PermissionMode` 派生 thread sandbox——`danger-full-access`（含 `bypasspermissions`/`full`）→ `danger-full-access`；`read-only`（含 `readonly`/`plan`）→ `read-only`；`workspace-write`/`default`/空/未知 → `workspace-write`；显式 `Sandbox` 始终优先。
- **风险取舍**：在 Claude 上 `danger-full-access` 是 CLI 级权限 bypass，在 Codex 上是无沙箱的主机访问（可读写主机文件、执行 shell）；这是为让 leader/niuma 完成真实工作而**有意接受的主机级 bypass 风险**（见 [SECURITY.md](../SECURITY.md)）。OpenCode 的 `danger-full-access` 仍由 session ruleset 拒绝敏感读取（见下）；secretary 或显式降级为 `workspace-write`/`read-only` 的 agent 不应被提升到该模式。
- **证据边界**：上述 Claude 映射由 fake Claude CLI 的 argv dump 断言（`TestClaudePermissionModeArgs`），Codex 由 fake `thread/start` 参数断言（`TestCodexSandboxMapping`、`TestCodexSandboxFollowsPermissionMode`），角色默认由 `TestPermissionModeDefaults` 固定；均为 fake/参数级证据，未在真实 Claude/Codex CLI 上真机验收。

## OpenCode 现状（M10 常驻整改完成）

- OpenCode 是第 5 个 runtime，M8 以 one-shot `opencode run` 接入；2026-12-17 M10 已完成常驻整改（commit `c8fbab9`）：per-agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1` 的 v2 HTTP+SSE driver，**`opencode run` one-shot 路径已删除、不保留 fallback**。
- 真实 2-turn smoke 通过（OpenCode v2.6.0）：同一常驻 server / 同一 session `ses_d7c27cd40ffe5u13F0qdWGsfBw` 跨两轮与 stop→start 复用；`whoami` / `room_say` MCP 工具 ok、system prompt / instructions marker 生效；单常驻 server 进程、stop 后无残留、无 `opencode run` 进程；turn1 12574ms / turn2 7778ms。证据与收口判定见 [history.md](history.md)（历史 M10 记录）。
- 权限：不再使用 `--auto`；每个 session 下发显式 permission ruleset，`permission.asked` 由 driver 自动应答——默认 `workspace-write` 允许平台 MCP 与 workspace 内读写，拒绝敏感读取（hub.log / hub-data / 凭据等）与 workspace 外读/写，并**默认拒绝 bash/shell**（OpenCode v2 bash 无 OS sandbox；`danger-full-access` 为显式 opt-in，敏感读取仍拒绝）；`read-only` 拒绝变更操作。**Node 本地工具 tmp 读取**：OpenCode v2.6.0 规则匹配是字面路径、最后匹配生效（workspace 内文件由 `FileAccess.resolve` 转成相对 resource，如 `.agent-groups/tmp/<run>/output.txt`）。因此本 agent 自己 `<cwd>/.agent-groups/tmp/**` 的读取规则是 **`ask`（不是 allow）**：强制进入 driver 的 `permissionDecision`，先解析 symlink/真实路径，只有仍落在该 agent 自己的 tmp 根内才放行；symlink 逃逸、tmp 根被 symlink 替换或目标缺失一律 reject（**含 `danger-full-access`**）。其他 `.agent-groups`（绝对路径与相对路径）在规则层 `deny`（修复相对 `.agent-groups` 落入基线 allow 的问题）；tmp 内写入/编辑在 `workspace-write` 下仍拒绝。说明：OpenCode 规则层不跟随 symlink，其他普通 workspace 路径的既有 symlink 行为不在本改动范围。
- turn 超时（M14，2026-12-18）：基于活跃 turn 所属 session 的**进展事件重置的空闲计时**（text delta、tool input/called/success/failed、usage.updated、execution.started、permission.asked）；其他 session、超时/取消后的迟到事件与未知事件不续命（取消/超时后启动的下一轮须先收到自己的 `execution.started` 才接受进展重置）。默认空闲预算 **10 分钟**，显式配置上限 **30 分钟**（manager 对 OpenCode 保证 ≥30s；显式 >175s 的 OpenCode 覆盖不再被截断）；其他 runtime 的 driver 默认 170s 与 manager 的 30s–175s 显式覆盖校验不变。真正静默超时 → interrupt → `TURN_TIMEOUT`（`code`/`message`/`retryable` 形状不变，可恢复）；`lastError` 在 agent 保持 `error`（如 `TURN_TIMEOUT` 后的 `turn.finished` 映射 idle 被拒绝）时保留，只有成功转换到 running/idle 才清除。
- 已知边界：真实 Mac 的 mid-turn steer/cancel、`permission.asked→reply→ReadTool` 端到端与 own-tmp 读取/symlink 拒绝尚未做真机验收（fake server 单测 + 真实 v2.6.0 规则层 permission 测试覆盖；见 [self-bootstrap-case.md §7](engineering/self-bootstrap-case.md)）；SSE 断线重连不重放已错过事件；空 model 默认免费 `opencode/deepseek-v4.1-flash-free`；OpenCode v2 的 `GET /api/config` 会回显 env 明文，因此本地 API URL / password 只在 driver 内使用、不对外泄露。
- 接入历史（M8 one-shot 接入与当时限制）与常驻 spike 已移出工作树，见 [history.md](history.md)（历史 M8/M10 记录）；当前实现以本节为准。

## 相关

- [runtime-integration-standard.md](runtime-integration-standard.md)（10 条准入标准、当前状态表、教训）
- [guide/operator.md](guide/operator.md)（runtime CLI 准备、provider 凭据、模型选择）
- [guide/distributed-node.md](guide/distributed-node.md)（Node 加入/升级/撤销）
