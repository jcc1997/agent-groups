# S2 前置：4 runtime × 最便宜模型（原生 CLI 冒烟）

- 日期：2026-12-07
- 目的：确认本机 4 种 runtime 都可用，并且各自“最便宜的可用模型”能跑通一条真实回合；作为 S2 adapter spike 的基线。
- 环境：macOS arm64（M4 Pro / 24GB）；dsh 0.2.2-rc.5；codex-cli 0.134.0；Claude Code 2.1.333；pi 1.6.0（本地 npm 安装）。

## 结论表

| runtime | 驱动入口（S2 adapter 候选） | 本次使用的最便宜模型 | 结果 | 耗时 | 备注 |
|---|---|---|---|---|---|
| DSH | Host-only 插件 + unix socket（MVP 已验证） | `opencode-go / deepseek-v4.1-flash` | ✅ 返回 `PONG` | 3.7s | 需 `OPENCODE_GO_API_KEY`（DSH 凭据服务/环境变量）；官方 `deepseek-official` 余额为 0，不可用。usage: 4095 in / 4 out |
| Codex | `codex app-server` JSON-RPC（MVP 已验证） | `gpt-5.6-luna` | ✅ 返回 `PONG` | 24.6s | ChatGPT 登录（auth.json）；`gpt-5.4-mini` 不在账号可访问目录；`gpt-6-luna` 也可用（16.0s）。源码未暴露定价，“最便宜”按代际/层级推断 |
| Claude Code | `claude --print --input-format stream-json --output-format stream-json`（已验证） | `haiku` | ✅ 返回 `PONG` | 10.6s | 订阅登录；`--output-format json` 报 `total_cost_usd=0.00278`；**steer 已实测支持**（运行中消息在下一步边界注入） |
| Pi | `pi --mode rpc` JSONL（MVP 已验证） | `opencode-go / deepseek-v4.1-flash` | ✅ 返回 `PONG` | 2.2s | 本地 npm 安装 1.6.0；用 `OPENCODE_API_KEY`（与 DSH 的 `OPENCODE_GO_API_KEY` 同一 key）；pi 默认的 deepseek 官方余额为 0，不可用 |

## 复现

```bash
# DSH（opencode-go 路由 patch）
cat > /tmp/dsh-cheap-patch.yml <<'EOF'
- id: llm-pi-ai
  name: "@deepseek-ai/dsh-llm-pi-ai"
  config:
    providers:
      opencode-go:
        apiKeyEnv: OPENCODE_GO_API_KEY
- id: agent-default-model
  name: "@deepseek-ai/dsh-agent-default-model"
  config:
    provider: opencode-go
    model: deepseek-v4.1-flash
    reasoningEffort: low
EOF
OPENCODE_GO_API_KEY=... dsh headless --patch /tmp/dsh-cheap-patch.yml "Reply with exactly: PONG"

# Codex
codex exec -m gpt-5.6-luna --skip-git-repo-check --sandbox read-only "Reply with exactly: PONG"

# Claude Code
claude -p --model haiku "Reply with exactly: PONG"

# Pi（本地安装）
cd /tmp/pi-install
OPENCODE_API_KEY=... ./node_modules/.bin/pi -p --provider opencode-go --model deepseek-v4.1-flash "Reply with exactly: PONG"
```

## 关键发现 / 风险

1. 凭据：DSH/Pi 只能走 `opencode-go` 网关（`OPENCODE_GO_API_KEY`），官方 DeepSeek key 余额为 0；Claude Code 走订阅；Codex 走 ChatGPT 登录。
2. Codex 的“最便宜模型”没有价格目录可查：用 `gpt-5.6-luna` 作为最低代际/层级候选，`gpt-6-luna` 兜底；后续如拿到定价再校准。
3. opencode-go 目录里有免费模型（`beam-free` / `hy4-flash-free` 等），本次未验证可用性；如可用可作为真正零成本测试模型。
4. Claude Code 的中途 steer 已实测支持（stream-json 运行中消息 = 下一步边界插入，不是排队）；原“不支持”结论已作废。
5. 审批不在 adapter 能力内：统一由平台 approval MCP server 提供（本次新增决定）。
5. 以上只是原生 CLI 冒烟，不等于 adapter 已支持；S2 要把 4 种驱动方式包进同一 adapter 契约，并用同样的最便宜模型跑一条回合。
