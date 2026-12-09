# S2：4 runtime × 统一 adapter 契约（真机矩阵）

- 日期：2026-12-07
- 状态：完成；证据供 boss 确认 ADR-0002/0003 契约与能力矩阵
- 对应：`docs/stage2/decisions/ADR-0001/0002/0003`
- 契约：`docs/stage2/spike/s2/CONTRACT.md`
- 原始数据：`docs/stage2/spike/s2/artifacts/s2-matrix.json`

## 一、结论

4 种 runtime 已通过**同一份 adapter 契约**（hub ↔ adapter = stdio JSONL；adapter 内部驱动各自原生协议），用各自最便宜模型各跑通一条真实回合：

| runtime | 最便宜模型 | 结果 | 端到端耗时 | 能力声明（followup / steer / resume / cancel） |
|---|---|---|---:|---|
| DSH 0.2.2-rc.5 | opencode-go / deepseek-v4.1-flash | ✅ PONG | 5.6s | true / **false** / true / true |
| Codex 0.134.0 | gpt-5.6-luna | ✅ PONG | 17.6s | true / true / true / true |
| Claude Code 2.1.333 | haiku | ✅ PONG | 3.0s | true / true / true / true |
| Pi 1.6.0 | opencode-go / deepseek-v4.1-flash | ✅ PONG | 3.3s | true / true / true / true |

> 审批**不在 adapter 契约里**：平台提供 approval MCP server，runtime 通过 MCP 调用；adapter 只负责把该 MCP 配置挂到 runtime。详见 `CONTRACT.md`「审批」一节。

hub 侧 `agent create → send → 事件 → turn.end` 全部走通；`docs/stage2/spike/s2/run-matrix.sh` 一键复跑。

## 二、架构与实现

```
hub (Go, HTTP test API)
  └─ spawn per agent → adapter 进程（stdio JSONL）
       ├─ DSH adapter     → dsh headless（隔离 DSH_HOME + opencode-go patch）
       ├─ Codex adapter   → codex app-server（JSON-RPC）
       ├─ Claude adapter  → claude --print --input-format stream-json --output-format stream-json
       └─ Pi adapter      → pi --mode rpc（长驻子进程，JSONL）
```

- hub：`docs/stage2/spike/s2/hub/`，提供 `POST /api/agents`、`POST /api/agents/{id}/send`、`GET /api/agents/{id}/events`、`POST /api/agents/{id}/stop`；
- 每个 adapter 自带 `main.go`（Go stdlib only）、`build.sh`、`NOTES.md`；
- 统一事件：`turn.start` / `text` / `turn.end` / `error`；能力不足时按契约返回 `UNSUPPORTED_MODE`，不静默降级。
- 测试工具：`tools/adapter-smoke.mjs`（单 adapter 冒烟）、`tools/matrix.mjs`（4 runtime 矩阵）。

## 三、steer 与 followup 的判据（Claude 判别实验）

定义（沿用 MVP-ADR-0002）：
- **followup（排队）**：等当前回合结束后才投递，形成**独立下一回合**；
- **steer（插入）**：塞进当前回合，在**下一步边界**生效；不打断正在跑的工具/命令；
- **interrupt（打断）**：中止当前回合。

判别实验（Claude stream-json，haiku）：让 Claude 计划两步工具（`Bash sleep 8` → `Bash echo SECOND` → 回 DONE），在第一个工具运行中注入"不要运行第二条命令，只回 STEERED"：

| 指标 | 实验组（注入） | 对照组（不注入） |
|---|---|---|
| tool_use 次数 | **1**（只有 sleep 8） | 2（含 echo SECOND） |
| 最终文本 | **STEERED**（无 DONE） | DONE |
| result 数量 | 1 | 1 |
| num_turns | 2 | 3 |

实验组第二条命令从未执行、模型在同一回合内改口 → **steer**，不是 followup。后续 adapter 已按此实现：运行中 `mode=steer` 直接注入；运行中 `mode=followup` 由 adapter 排队成独立下一回合。
原始证据：`artifacts/claude-steer-raw.json`、adapter 的 `NOTES.md`；复跑脚本 `tools/claude-steer-raw.mjs`、`tools/steer-smoke.mjs`。

## 四、各 runtime 要点

### DSH
- 驱动：`dsh headless --patch <patch> --json [--session-id] <text>`；隔离 `DSH_HOME`，profile 内 patch 指定 `opencode-go` provider + `deepseek-v4.1-flash`。
- 坑：`--patch` 必须在 `--json` 之前；官方 DeepSeek key 余额为 0，必须用 `OPENCODE_GO_API_KEY`。
- **限制**：headless 路径不支持 steer/approval（能力声明 false）。DSH 的 steer/approval 需要 Host-only 插件路径（MVP 已验证），Go hub 侧尚未接 → 列为 Stage 3 第一项。

### Codex
- 驱动：`codex app-server` JSON-RPC（experimental，pin 0.134.0）；ChatGPT 登录态只读使用，未复制 token。
- 已实测：`turn/steer` 同回合注入（改口 STEERED）、`turn/interrupt`（~88ms，interrupted）、跨进程 `thread/resume`（banana）、followup FIFO（ONE/TWO）、`gpt-5.4-mini` 失败→`gpt-6-luna` 兜底。
- 最慢（17.6s 端到端，3 次 17.96–20.27s）；属于该模型/订阅路线的正常延迟。
- 审批：不在 adapter 契约；后面统一由平台 approval MCP server 提供。

### Claude Code
- 驱动：常驻 `claude -p --input-format stream-json --output-format stream-json --verbose --model haiku --permission-mode dontAsk --tools "" --strict-mcp-config`。
- 最便宜模型 `haiku`（实测解析为 `claude-haiku-5-5`），单回合成本 **$0.000425–0.000426**（`total_cost_usd`）。
- **steer 已实测支持**：运行中写入的 user message 会在**下一步边界**注入当前回合（不打断运行中的工具），不是排队到下一回合；mid-turn followup 由 adapter 排队成独立下一回合；idle 的 steer 按 followup 处理。能力声明 `steer:true`。
- 额外验证：steer 专项 12/12（含"注入后放弃原计划第二条命令"判别实验）、多回合共用 session、followup 保留上下文、cancel 后可续、stop/SIGTERM 无残留、无效 sessionId → fatal。
- **限制**：steer 必须在运行中注入（CLI 已发出 result 后会退化为新回合，adapter 有隐式回合兜底）；cancel 为 best-effort（kill + transcript resume）。

### Pi
- 驱动：长驻 `pi --mode rpc`；provider `opencode-go`、模型 `deepseek-v4.1-flash`，用 `OPENCODE_API_KEY`（与 DSH 同一 key）；本地 pin `@earendil-works/pi-coding-agent 1.6.0`。
- 额外验证 16/16：流式中 steer 改口、cancel（~40ms aborted）、同 sessionId resume 回忆上下文、SIGTERM 无孤儿；`PI_CODING_AGENT_DIR` 隔离，`~/.pi` 零写入。
- **限制**：approval 不在 adapter 契约（由平台 approval MCP 提供；spike 未接 MCP 装载）；pi 无 session 所有权锁（resume 需 hub 保证旧进程已死）。

## 五、结论与风险

1. **统一契约成立**：4 种原生协议差异可以被同一个 stdio JSONL 契约包住；hub 不需要知道 runtime 细节。
2. **能力矩阵必须显式**：Claude 不支持 steer、DSH spike 路径不支持 steer/approval；平台必须按能力声明排队/报错并留痕，不能静默降级（与 ADR-0002 一致）。
3. **审批移出 adapter 契约**：统一由平台提供 **approval MCP server**（工具形态），runtime 通过 MCP 调用；adapter 只负责把 MCP 配置挂到 runtime（DSH profile patch / Codex mcp_servers / Pi MCP / Claude --mcp-config）。
4. **凭据依赖本机登录态**：DSH/Pi 走 `OPENCODE_GO_API_KEY`（官方 DeepSeek 余额 0），Codex 走 ChatGPT 登录，Claude 走订阅；这是用户环境责任，平台只检测可用性。
5. **spike 级质量**：错误处理、长会话、并发、真实工具调用未压测；adapter 进程生命周期/孤儿回收在 Stage 3 需要工程化。
6. **ADR-0001 条件**：Go hub 已用真实 DSH 跑通（headless 路径）；但 ADR 里写的「真实 DSH 插件」路径（steer/approval）尚未在 Go hub 接 → 建议作为 Stage 3 第一项，或追加 S2b。

## 六、复现

```bash
cd docs/stage2/spike/s2
bash run-matrix.sh        # 构建 hub + dsh adapter，起 hub，跑 4 runtime 矩阵
node tools/steer-smoke.mjs --adapter adapters/claude/adapter --runtime claude --model haiku   # steer 专项
```

证据：`docs/stage2/spike/s2/artifacts/s2-matrix.json`、各 adapter 的 `NOTES.md`、`artifacts/hub.log`。

## 七、范围说明

- spike 代码不是产品代码；不进入 `mvp/`、不提交 git；
- 未覆盖：真实工具调用（房间/文件/审批卡片）、多 agent 并发、崩溃恢复、数天级稳定性、成本汇总。
