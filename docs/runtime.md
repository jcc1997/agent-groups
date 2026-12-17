# Runtime 与执行节点

Agent Groups 支持的 runtime 及当前状态。接入规范见 [runtime-integration-standard.md](runtime-integration-standard.md)；部署与模型配置见 [guide/operator.md](guide/operator.md#6-runtime-准备)。

| Runtime | 接入方式（当前标准） | 状态 | 备注 |
|---|---|---|---|
| **Claude Code** | 长驻 `claude -p --input-format stream-json --output-format stream-json` | 已符合常驻标准 | 使用本机 `claude` CLI 登录态；per-agent workspace |
| **Codex** | 长驻 `codex app-server` JSON-RPC | 已符合常驻标准 | `codex login`；每 agent 独立 `CODEX_HOME`，只读复制用户配置 |
| **Pi** | 长驻 `pi --mode rpc` | 已接入（常驻 driver）；真机回合尚未补齐验收 | provider 凭据走 hub/node 环境变量 |
| **DSH** | 长驻 DSH Host + plugin（Unix socket） | 已符合常驻标准 | 由 DSH 插件控制面连接；per-agent `DSH_HOME`；provider 凭据走环境 |
| **OpenCode** | **只接受 per-agent 常驻 driver**（`opencode serve --stdio`）；**不接受 one-shot CLI，不保留 `opencode run` fallback** | **常驻整改实现中（task-121，`serve --stdio`）；未完成** | 见下方「OpenCode 现状」 |
| `fake` | 进程内假 agent | 仅测试/开发 | `AG_E2E_FAKE_RUNTIME=1`；不调用模型，不可作为正式 runtime |

## 通用约定

- **per-agent 常驻 driver**：一个长驻 agent 进程/连接跨多轮复用；同一 agent 同时只跑一个 turn；支持 cancel/followup/steer、超时、崩溃恢复、stop→start 续同一 session（不支持时在能力里明确标注）。
- **隔离**：每 agent 独立 workspace、HOME/XDG、runtime home 与凭据；token/provider key 只走 env 或 0600 文件，不写 config/日志/仓库。
- **指令与 MCP**：平台组装的 system prompt/instructions（固定 L0 + persona + prompt-mode skills + hardRules）必须注入；平台 MCP endpoint 以 remote/MCP 配置接入（65 个工具），模型不靠 shell/curl 绕过。
- **Node 放置**：Node 通过 `node` 子命令运行并上报 runtime 能力；只有装了对应 CLI 的 Node 才出现在可放置列表。单机模式 Hub 自动拉起本机 Node。
- **模型/provider**：创建或配置 agent 时填写；空 model 使用 runtime 默认（OpenCode 默认免费模型 `opencode/deepseek-v4.1-flash-free`，可用性随 OpenCode 上架变化；可通过 `opencode models` 查看可用项）。不同 runtime 的凭据来源见 [guide/operator.md](guide/operator.md#6-runtime-准备)。
- **Node 部署/安全/撤销**：[guide/distributed-node.md](guide/distributed-node.md)。

## OpenCode 现状（常驻整改中）

- OpenCode 是第 5 个 runtime，M8 接入；但当时实现是**每 turn spawn 一次 `opencode run`** 的 one-shot 例外，**不符合当前标准**。
- 2026-12-17 boss 明确：**只接受 persistent；直接删掉 `opencode run` one-shot 路径，不保留 fallback**。当前 task-121 正在实现 **per-agent 常驻 `opencode serve --stdio`**；在常驻 adapter 通过真实 2-turn smoke 之前，**不视为合规的正式 runtime，M10 不算完成**。
- 可行性 spike（2-turn 同 session；v2.6.0）见内部文档 [stage5/opencode-persistent-spike.md](stage5/opencode-persistent-spike.md)；接入历史与已知限制见 [stage5/opencode-runtime.md](stage5/opencode-runtime.md)（内部过程资料）。
- 当前不能用 one-shot 路径作为正式接入或临时 fallback；已有 M8 的 one-shot smoke 记录只作历史证据。

## 相关

- [runtime-integration-standard.md](runtime-integration-standard.md)（10 条准入标准、当前状态表、教训）
- [guide/operator.md](guide/operator.md)（runtime CLI 准备、provider 凭据、模型选择）
- [guide/distributed-node.md](guide/distributed-node.md)（Node 加入/升级/撤销）
