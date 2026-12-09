# S2 Adapter Spike 契约（4 runtime）

目的：用同一份 adapter 契约支持 **DSH / Codex / Claude Code / Pi** 4 种 runtime，每种用其最便宜模型跑通一条真实回合，并声明能力矩阵。

## 形态

- hub（Go）为每个 agent spawn 一个 adapter 进程；
- hub ↔ adapter：**stdio JSONL**（stdin 指令，stdout 事件），一行一个 JSON；
- adapter 内部驱动各自 runtime 的原生协议（DSH 插件/socket、Codex app-server、Claude stream-json、Pi rpc）。

## 启动

```
<adapter-binary> --config <config.json>
```

config：

```json
{
  "agentId": "a1",
  "runtime": "dsh",
  "provider": "opencode-go",
  "model": "deepseek-v4.1-flash",
  "cwd": "/tmp/ag-s2-a1",
  "sessionId": null
}
```

- 凭据从进程环境继承（OPENCODE_API_KEY / OPENCODE_GO_API_KEY 等）或从用户级登录态读取；
- **禁止**使用官方 DeepSeek key（余额为 0）；DSH/Pi 用 `OPENCODE_GO_API_KEY` / `OPENCODE_API_KEY`（同一 key）。
- adapter 完成 runtime 侧初始化后，向 stdout 打 `ready`。

## adapter → hub（stdout，JSONL）

| type | 字段 | 说明 |
|---|---|---|
| `ready` | `runtime, sessionId, capabilities, model, provider` | runtime 已就绪，可接 send |
| `send_result` | `requestId, ok, applied, error?` | 对一次 send 的应答 |
| `event` | `event, data` | `turn.start` / `text`(data.text) / `turn.end`(data.reason) / `status` / `error`(data.code,data.message) |
| `fatal` | `error` | 不可恢复错误，随后退出 |

`capabilities` 至少包含：`followup, steer, resume, cancel`（bool）。**审批不在 adapter 能力里**，见下节。

## hub → adapter（stdin，JSONL）

| type | 字段 | 说明 |
|---|---|---|
| `send` | `requestId, text, mode` | `mode: "followup" \| "steer"` |
| `stop` | — | 优雅退出（退出码 0） |

规则：
- 一次 send 可能产生多个 `event`；turn 结束时必须有 `turn.end`；
- `send_result` 在投递被接受后立即回（`ok:true`），或失败时回 `ok:false`；
- 不支持 `steer` 的 runtime 收到 steer 时返回 `ok:false, error.code="UNSUPPORTED_MODE"`，不得静默降级（与 ADR-0002 一致）。

## 审批（不在 adapter 契约内）

- adapter 能力声明**不包含 approval**；adapter 不实现 hub↔adapter 审批回执通道。
- 审批由平台提供的 **approval MCP server** 暴露（工具形态，如 `approval_request` / `approval_decide`）；runtime 通过 MCP 调用，平台拿回执。
- adapter 只负责把该 MCP 配置挂到 runtime（DSH profile patch、Codex `mcp_servers`、Pi MCP 配置、Claude `--mcp-config`），不参与审批语义。

## 每种 runtime 的驱动方式（已定方向）

| runtime | 驱动 | 最便宜模型（本次） |
|---|---|---|
| DSH | Host-only 插件 + unix socket（MVP 已验证） | opencode-go / deepseek-v4.1-flash |
| Codex | `codex app-server` JSON-RPC（MVP 已验证） | gpt-5.6-luna |
| Claude Code | `claude --print --input-format stream-json --output-format stream-json`（本次验证） | haiku |
| Pi | `pi --mode rpc` JSONL（MVP 已验证） | opencode-go / deepseek-v4.1-flash |

## 冒烟

```bash
node docs/stage2/spike/s2/tools/adapter-smoke.mjs \
  --adapter <path-to-adapter> \
  --runtime <dsh|codex|claude|pi> \
  --model <model> \
  --provider <provider> \
  --text "Reply with exactly: PONG"
```

通过标准：`ready` 收到、一个 turn 完成、事件里出现文本 `PONG`、进程可 SIGTERM 退出。

## 边界

- spike 代码不是产品代码；每人在自己目录写：`docs/stage2/spike/s2/adapters/<runtime>/`；
- 不改 `mvp/`、`docs/`、其他 adapter、hub；不提交 git；
- 证据写各自 `NOTES.md`：构建命令、模型、耗时、原始事件关键行、限制。
