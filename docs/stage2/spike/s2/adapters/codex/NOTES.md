# Codex adapter（S2 spike）

> 2026-12-07 变更：`approval` 已移出 adapter 契约（统一由平台 approval MCP server 提供）；本文 capability 中旧的 approval 字段作废，以 `CONTRACT.md` / `ADR-0002` 为准。


- 实现目录：`docs/stage2/spike/s2/adapters/codex/`（Go，**仅标准库**；`main.go` + `go.mod` + `build.sh`）
- 驱动方式：**长驻 `codex app-server` 子进程**（JSON-RPC over stdio，一行一个 JSON 帧），adapter 把 hub 的
  `send/stop` 翻译成 `turn/start` / `turn/steer` / `turn/interrupt`，把 app-server 的 notification 翻译成契约事件。
  没有使用 `codex exec` 兜底。
- 运行时：本机 `codex-cli 0.134.0`（`/opt/homebrew/bin/codex`），登录态直接继承 `~/.codex/auth.json`
  （ChatGPT 订阅；**未修改、未复制 token**），`CODEX_HOME` 继承进程环境（默认 `~/.codex`）。
- 模型：**`gpt-5.6-luna`**（主）；**`gpt-6-luna`**（兜底）。`provider` 传空时继承 `~/.codex/config.toml`
  的 `model_provider = "custom"`（→ `https://chatgpt.com/backend-api/codex`），实测 `ready.provider="custom"`。
- 能力声明：`followup:true, steer:true, resume:true, cancel:true, approval:true`
- 冒烟结论：**PASS（退出码 0，`sawPong: true`）**，实测总耗时 **17.96s / 18.15s / 20.27s（三次）**、单回合 `turn.end.durationMs≈12.9–15.9s`。

## 1. 构建 / 运行

```bash
cd docs/stage2/spike/s2/adapters/codex
./build.sh          # CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o adapter .
# 或直接：go build -o adapter .
```

本机环境：macOS darwin arm64，Go **1.27.1**，codex **0.134.0**。`go vet ./...`、`gofmt -l .` 干净。

冒烟（契约验收）：

```bash
cd docs/stage2/spike/s2
node tools/adapter-smoke.mjs --adapter adapters/codex/adapter --runtime codex \
  --model gpt-5.6-luna --text "Reply with exactly: PONG"
```

实测关键输出（原文摘录）：

```json
{"ok":true,"reason":"turn.end + PONG","runtime":"codex","model":"gpt-5.6-luna","elapsedMs":20269,
 "ready":{"type":"ready","runtime":"codex","sessionId":"01a24e7a-1af7-7162-8a5d-1b39b159504e",
   "capabilities":{"followup":true,"steer":true,"resume":true,"cancel":true,"approval":true},
   "model":"gpt-5.6-luna","provider":"custom"},
 "sendResult":{"type":"send_result","requestId":"r1","ok":true,"applied":true},
 "sawPong":true,"turnEnded":true,"failed":null}
```

adapter 该轮完整事件序列（stdout JSONL，按序）：

```json
{"type":"ready","runtime":"codex","sessionId":"01a24e7a-...","capabilities":{"followup":true,"steer":true,"resume":true,"cancel":true,"approval":true},"model":"gpt-5.6-luna","provider":"custom"}
{"type":"send_result","requestId":"r1","ok":true,"applied":true}
{"type":"event","event":"status","data":{"level":"warning","message":"Model metadata for `gpt-5.6-luna` not found. Defaulting to fallback metadata; ..."}}
{"type":"event","event":"status","data":{"status":"active","threadId":"01a24e7a-..."}}
{"type":"event","event":"turn.start","data":{"threadId":"01a24e7a-...","turnId":"01a24e7a-2692-..."}}
{"type":"event","event":"status","data":{"level":"warning","message":"Skill descriptions were shortened to fit the 2% skills context budget. ..."}}
{"type":"event","event":"text","data":{"itemId":"msg_...","phase":"final_answer","text":"PONG","threadId":"01a24e7a-...","turnId":"01a24e7a-2692-..."}}
{"type":"event","event":"status","data":{"status":"idle","threadId":"01a24e7a-..."}}
{"type":"event","event":"turn.end","data":{"durationMs":15942,"reason":"completed","threadId":"01a24e7a-...","turnId":"01a24e7a-2692-..."}}
```

手动驱动（不经 smoke；注意 `stop` 要等 `ready` 后发，否则 adapter 会在建会话前优雅退出）：

```json
// config.json
{"agentId":"a1","runtime":"codex","provider":"","model":"gpt-5.6-luna","cwd":"/tmp/ag-s2-a1","sessionId":null}
```

```bash
printf '%s\n' '{"type":"send","requestId":"r1","text":"Reply with exactly: PONG","mode":"followup"}' \
              '{"type":"stop"}' | adapters/codex/adapter --config /tmp/ag-s2-a1/config.json
```

## 2. app-server 协议入口（0.134.0，`codex app-server --help` / `generate-json-schema` 核对）

adapter 启动子进程：

```
codex app-server --disable multi_agent -c 'mcp_servers={}' [config.codexArgs...]
```

- `--disable multi_agent`：强制关闭 Codex 原生 multi-agent（否则会派生子 agent，单 agent adapter 不需要）。
- `-c mcp_servers={}`：**不继承本机用户配置里的 MCP server**（本机有 15+ 个，含需要 OAuth/网络失败的），
  adapter 进程保持 hermetic；MCP/工具注入不在本次 spike 范围。可用 config `disableUserMcp:false` 关掉该隔离。
- 工作目录 = `config.cwd`，env 全量继承（`~/.codex/auth.json` 由 codex 自己读）。

握手与调用（JSON-RPC 2.0，stdout/stdin 各一行一个 JSON）：

| 步骤 | 方法 | 关键参数 | 返回 / 通知 |
|---|---|---|---|
| 1 | `initialize` | `clientInfo{name,version}` | `{userAgent,codexHome,platformFamily,platformOs}` |
| 2a | `thread/start` | `model,cwd,sandbox:"read-only",approvalPolicy:"never"`（provider 非空才带 `modelProvider`） | `thread.id`（= sessionId）、`model`、`modelProvider`、`thread.path`（rollout 落盘路径） |
| 2b | `thread/resume` | `threadId,cwd,model,...` | 同上（跨进程续会话） |
| 3 | `turn/start` | `threadId,input:[{type:"text",text,text_elements:[]}],effort:"low"` | `turn.id`；随后 `turn/started` → `item/*` → `turn/completed` |
| 4 | `turn/steer` | `threadId,expectedTurnId,<input>` | `{turnId}`（同一 turn 的下一步注入） |
| 5 | `turn/interrupt` | `threadId,turnId` | `{}`，随后 `turn/completed.status="interrupted"` |

要点（均为本次实测 / 文档已验）：

- 帧是 **JSONL**（非 Content-Length 帧）；请求/响应用数字 `id`，server→client 的审批请求用 `id + method`，通知只有 `method`。
- `thread/start` 同时落盘 rollout（`~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`，路径见 `thread.path`）；
  `CODEX_HOME` 用真实 `~/.codex`（因为不能复制 auth token），所以会话文件会写入用户目录，属 Codex 正常行为。
- `turn/start` 在回合进行中会被并入当前回合并返回**幽灵 turn id**——adapter 不用它排队，属主回合进行中收到
  followup 时先入队，等 `turn/completed` 再发下一条 `turn/start`。
- `turn/steer` 的 `expectedTurnId` 是防串台前置条件；不匹配会返回 JSON-RPC error（adapter 回 `ok:false, STEER_REJECTED`）。
- 拒绝/超时兜底：每类请求都有 adapter 侧超时（`initialize 30s`、`thread/* 90s`、`turn/start 45s`、`steer 30s`、
  `interrupt 10s`），回合硬超时默认 **170s**（配置 `turnTimeoutMs`，钳制 30–175s）：超时先 `turn/interrupt`，
  5s 内仍无 `turn/completed` 则补发 `turn.end(reason="timeout")`，保证“一次 send 必有 turn.end”。

## 3. 事件映射（Codex notification → hub event）

| Codex (`method`) | 条件 | adapter `event` | `data` |
|---|---|---|---|
| `turn/started` | — | `turn.start` | `turnId, threadId` |
| `item/agentMessage/delta` | 仅 `extraEvents:true` | `text.delta` | `text(delta), itemId, turnId, threadId` |
| `item/completed` | `item.type=="agentMessage"` | `text` | `text`(完整文本), `itemId`, `phase`, `turnId`, `threadId` |
| `item/started`/`item/completed` | 工具类 item（commandExecution/mcpToolCall/fileChange/webSearch/dynamicToolCall），仅 `extraEvents:true` | `tool` | `phase,kind,itemId,command/status/exitCode/server/tool/query/durationMs` |
| `turn/completed` | — | `turn.end` | `turnId, reason`(=codex `status`: `completed\|interrupted\|failed`, 另有 adapter 合成的 `timeout`), `threadId, durationMs, errorCode?, errorMessage?` |
| `thread/status/changed` | — | `status` | `status`(`active\|idle\|systemError...`), `threadId` |
| `warning` / `configWarning` | — | `status` | `level:"warning", message` |
| `error` | — | `error` | `code`(取 `codexErrorInfo`，否则 `RUNTIME_ERROR`), `message, threadId, turnId, willRetry` |
| server→client 审批请求 | 仅 `extraEvents:true` | `approval` | `kind` + `threadId/turnId/itemId/reason/command/server/tool` |
| `fatal`（类型） | initialize/thread 建立失败、codex 进程异常退出 | `fatal` | `error{code,message}`，随后进程退出（1） |

默认只发契约列出的 `turn.start / text / turn.end / status / error`（`extraEvents` 默认 false，保持与 CONTRACT 严格一致）。

**审批（capability approval:true）**：Codex app-server 的审批是 server→client JSON-RPC 请求
（`item/commandExecution/requestApproval`、`item/fileChange/requestApproval`、`mcpServer/elicitation/request` 等）。
S2 契约 v1 **没有 hub→adapter 的审批回执消息**，所以 adapter 的语义是“可挂审批 + fail-closed 自动裁决”：
默认 `approvalMode:"decline"` 自动回 `decline`/`denied`，`approvalMode:"accept"` 时自动 `accept`；
若 deepseek hub 以后加审批通道，只需把 `onServerRequest` 的自动裁决换成向 hub 转发等回执。
本轮单回合冒烟用 `sandbox:"read-only" + approvalPolicy:"never"`，未触发任何审批请求。

## 4. 能力矩阵与实测证据（capability matrix）

| 能力 | 声明 | 实测 | 证据 |
|---|---|---|---|
| followup | true | PASS | 冒烟：`send_result ok:true` + 1 个 `turn.start`/`text(PONG)`/`turn.end(completed)` |
| followup 排队 | true | PASS | 连发 2 条 followup（第 2 条在回合中到达）：两条各有 1 个 `send_result`；`texts=["ONE","TWO"]`，2 个 `turn.end(completed)`，退出码 0 |
| steer | true | PASS | 回合中（模型正在数 1..400）发 `mode:"steer"`：`turn.start` 只有 **1** 次、同一 `turnId`，`texts=[<1..400 长文本>, "STEERED"]`，`turn.end(completed)`；`send_result ok:true` |
| resume | true | PASS | 进程 A：`turn/start` 教暗号 banana → ready.sessionId=X；进程 B：config `sessionId:X` → `thread/resume` 后问暗号 → `text "banana"`，`ready.sessionId` 仍为 X |
| cancel | true | PASS（=stop 打断） | 回合进行中 hub 发 `stop`：adapter 发 `turn/interrupt` → `turn.end(reason:"interrupted")`，**stop→exit 88ms**，退出码 0。契约 v1 没有独立 cancel 消息，cancel 能力即“回合内可中断”（另见回合硬超时路径） |
| approval | true | 语义级（未产生真实审批） | 见 §3；单回合配置 `approvalPolicy:"never"` 下 0 次审批请求 |
| 模型兜底 | — | PASS | config `model:"gpt-5.4-mini"`（已知不可用，Codex 返回 `model_not_found`）→ 第 1 个 `turn.end(failed)` + `error(model_not_found)` + `status(warning: 改用 gpt-6-luna)` → 自动以 `gpt-6-luna` 重跑同一 send → `text "PONG"`；**同一 send 仍只有 1 个 `send_result`** |

### 耗时（本机实测）

| 场景 | 耗时 |
|---|---|
| `codex app-server` 启动 + `initialize` | ~0.25s（initialize RTT） |
| adapter 启动 → 首个 `ready`（含 spawn+initialize+thread/start） | **~4.8s**（debug 计时；另一轮观察 2.7–4.8s，含 Codex 加载 skills/instructions） |
| PONG 单回合 `turn.end.durationMs` | **12.9–15.9s**（`gpt-5.6-luna`, effort=low）；冒烟总耗时 17.96–20.27s（3 次） |
| steer 注入 → 最终改口 | 数 1..400 回合总 43.5s，steer 后模型下一步改回 `STEERED`，`turn.start` 仍 1 次 |
| interrupt → `turn.completed(interrupted)` | ~90ms（stop 全流程 88ms） |
| followup 排队 2 轮（ONE/TWO） | ~30s（两回合顺序执行） |

## 5. 配置扩展（CONTRACT 6 字段之外，均可省略）

```json
{
  "agentId":"a1","runtime":"codex","provider":"","model":"gpt-5.6-luna",
  "cwd":"/tmp/ag-s2-a1","sessionId":null,
  "effort":"low", "sandbox":"read-only", "approvalPolicy":"never",
  "fallbackModels":["gpt-6-luna"], "turnTimeoutMs":170000,
  "extraEvents":false, "approvalMode":"decline", "disableUserMcp":true,
  "codexBin":"/opt/homebrew/bin/codex", "codexArgs":[], "debug":false
}
```

- `sessionId` 非空 → `thread/resume`；resume 失败时发 `status(warning)` 并自动新建 thread（仍发 ready）。
- `debug:true` 把 JSON-RPC 帧日志写 stderr（不含 token）；默认静默，stdout 只有契约 JSONL。

## 6. 限制 / 未验证项

1. **`codex app-server` 是 experimental**（help 里标注）：协议随版本变。已用 0.134.0 pin；升级前建议用
   `codex app-server generate-json-schema` 做契约回归（本次按该 schema 核对 `ThreadStartParams/TurnStartParams/
   TurnSteerParams/TurnInterruptParams/服务器通知`）。未做旧/新版本兼容。
2. **`approval:true` 是“可挂审批 + 自动裁决”**，不是双向审批：契约 v1 没有 hub→adapter 的审批回执通道，
   所以 adapter 只能 fail-closed 自动 `decline`（或配置 `accept`）。真实审批交互（hub 决策后放行/拒绝工具）**未验**。
3. **未验证工具/命令回合**：本轮按任务要求“单回合不触发工具”，`sandbox:"read-only"`；`tool` 事件与
   `mcpServer/elicitation/request` 审批分支没有真实触发过（只按 schema 实现）。
4. **未验证 `steer` 与工具调用并发的时序**（本回合无工具）；同回合模型改口已验（1 次 `turn.start`、同 `turnId`）。
   若 steer 到达时恰好回合刚结束，adapter 回 `ok:false, NO_ACTIVE_TURN`（**不静默降级为 followup**，与 ADR-0002 一致）。
5. **cancel 无独立消息**：契约只有 `stop`。cancel 能力通过 `stop`/回合硬超时触发 `turn/interrupt` 证明；
   若 hub 需要“回合内 cancel 但进程不退”，需在契约加消息（adapter 内部逻辑已具备）。
6. **一次 send 的模型兜底会产生 2 个 `turn.end`**（第 1 个是真实失败的运行时回合，第 2 个是兜底重试回合），
   但每个 send 仍只有 1 个 `send_result`。正常配置（`gpt-5.6-luna` 可用）不会走该路径。
7. **会话落盘在真实 `~/.codex/sessions`**（因为用真实 `CODEX_HOME` 读登录态；不复制 token）。
   每次冒烟/测试会在用户目录新增 rollout 文件，属 Codex 正常行为；未做清理。
8. `thread/start` 会加载用户 `~/.codex` 的 skills/hooks/plugins（会看到 “Skill descriptions were shortened…” 等
   `status(warning)` 事件）；`notify` hook 在本进程内未触发（未产生 turn-ended 外呼）。
9. 模型元数据告警：`gpt-5.6-luna`/`gpt-6-luna` 不在 Codex 本地 model catalog（models 缓存解析报错），
   Codex 用 fallback metadata 跑通（`status(warning)` 已透传）；不影响真实调用（PONG 正常）。
10. 未测：多 thread 同进程、并发 send 相关性（adapter 串行处理 stdin）、image input、`thread/fork`、超长上下文/
    compaction；未压测 10+ 并发 agent。
11. 本目录 spike 代码，未提交 git。

## 7. 关键实现点（main.go）

- 单 goroutine 事件循环（stdin 行 / codex 帧 / timer / signal / 进程退出统一入 channel），无锁状态机；
  stdout 由 `emitter`（mutex + `json.Encoder`）保证一行一个 JSON 原子写出。
- 请求-响应用 `pending map[id]callback`；每个请求带独立超时 timer（token 防串台），超时回调 `RPC_TIMEOUT`。
- 进程退出/写失败 → `event(error)` + `fatal{code:"RUNTIME_EXITED"}` 后退出非 0；stop/EOF/SIGTERM → 优雅中断后 **exit 0**。
- `~/.codex` 只读使用；不打印/不落盘任何 token、key。
