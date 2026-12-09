# Pi adapter（S2 spike）

> 2026-12-07 变更：`approval` 已移出 adapter 契约（统一由平台 approval MCP server 提供）；本文 capability 中旧的 approval 字段作废，以 `CONTRACT.md` / `ADR-0002` 为准。


- 实现目录：`docs/stage2/spike/s2/adapters/pi/`（Go，**仅标准库**）
- 驱动方式：**长驻 `pi --mode rpc` 子进程**（strict JSONL：stdin 命令 / stdout 响应+事件），adapter 把 hub 的 `send/stop` 翻译成 pi RPC，把 pi 事件翻译成契约事件
- 模型/路由：**`opencode-go / deepseek-v4.1-flash`**（pi 内建 provider；`OPENCODE_API_KEY` 鉴权；未使用官方 DeepSeek key）
- 能力声明：`followup:true, steer:true, resume:true, cancel:true, approval:false`
- 冒烟：`node tools/adapter-smoke.mjs --adapter adapters/pi/adapter --runtime pi --model deepseek-v4.1-flash --provider opencode-go --text "Reply with exactly: PONG"` → **退出码 0，`sawPong:true`，elapsed 2.4–3.0s（两次 2434ms / 终次 2952ms）**

## 1. 安装 / 构建

```bash
cd docs/stage2/spike/s2/adapters/pi
npm init -y
npm install --no-audit --no-fund @earendil-works/pi-coding-agent@1.6.0   # 121 packages / ~5s
./build.sh                                                               # go build -> ./adapter
```

- 本机实测环境：macOS darwin arm64；Node **v24.21.0**（pi 要求 >= 22.19）；Go **1.27.1**。
- 本地安装版本：`@earendil-works/pi-coding-agent 1.6.0`，其依赖 `@earendil-works/pi-ai 1.6.0` 已内置
  `opencode-go` provider（`sk_go…` 用 `OPENCODE_API_KEY`）与模型 `deepseek-v4.1-flash`
  （`openai-completions`，baseUrl `https://opencode.ai/inference/go/openai/v1`，cost in 0.15 / out 0.6 per M）。
- adapter 默认从自身目录解析 pi：`PI_BIN`（可覆盖）→ `node_modules/.bin/pi` → `node <pkg>/dist/bundle/cli.js` 兜底。
- `.gitignore`（本目录）忽略 `adapter`、`run/`；根 `.gitignore` 已覆盖 `adapters/*/node_modules/`、`adapters/*/package*.json`。**未提交 git。**

## 2. 冒烟（契约验收）

```bash
cd docs/stage2/spike/s2
node tools/adapter-smoke.mjs --adapter adapters/pi/adapter --runtime pi \
  --model deepseek-v4.1-flash --provider opencode-go --text "Reply with exactly: PONG"
```

实测输出（原始见 `run/evidence/smoke-final.json`）：

```json
{"ok":true,"reason":"turn.end + PONG","elapsedMs":2952,"sawPong":true,"turnEnded":true,
 "ready":{"runtime":"pi","sessionId":"smoke-mxcotwt6",
          "capabilities":{"followup":true,"steer":true,"resume":true,"cancel":true,"approval":false},
          "model":"deepseek-v4.1-flash","provider":"opencode-go"},
 "sendResult":{"requestId":"r1","ok":true,"applied":true}}
```

adapter 发出的完整事件序列（该轮）：

```json
{"type":"event","event":"turn.start","data":{"requestId":"r1"}}
{"type":"event","event":"text","data":{"text":"PONG"}}
{"type":"event","event":"turn.end","data":{"reason":"end_turn","requestId":"r1","aborted":false}}
```

直接手动驱动（不经过 smoke）：

```json
// config.json
{"agentId":"a1","runtime":"pi","provider":"opencode-go","model":"deepseek-v4.1-flash","cwd":"/tmp/ag-s2-a1","sessionId":null}
```

```bash
printf '%s\n' '{"type":"send","requestId":"r1","text":"Reply with exactly: PONG","mode":"followup"}' \
  '{"type":"stop"}' | adapters/pi/adapter --config config.json
# 调试：PI_ADAPTER_DEBUG=1 时把 pi stderr 与关键生命周期打到 adapter stderr（不含 key）
```

## 3. pi 1.6.0 RPC 协议（实测，非只读文档）

启动：

```bash
pi --mode rpc --provider opencode-go --model deepseek-v4.1-flash \
   --session-dir <run>/<agentId>/sessions --session-id <agentId>
# env: PI_CODING_AGENT_DIR=<run>/<agentId>/home
#      PI_OFFLINE=1 PI_SKIP_VERSION_CHECK=1 PI_TELEMETRY=0 OPENCODE_API_KEY=<只读凭据>
```

### 3.1 原始帧（真实模型一轮，`run/evidence/raw-rpc-probe.txt`）

```text
→ {"id":"p-1","type":"get_state"}
← {"id":"p-1","type":"response","command":"get_state","success":true,"data":{
     "model":{"id":"deepseek-v4.1-flash","provider":"opencode-go","api":"openai-completions",...},
     "sessionId":"probe-001","sessionFile":"/tmp/pi-probe/sessions/2026-...-probe-001.jsonl",
     "messageCount":0,"isStreaming":false}}
→ {"id":"p-2","type":"prompt","message":"Reply with exactly: PONG"}
← {"id":"p-2","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}
← {"type":"agent_start"}
← {"type":"turn_start"}
← {"type":"message_start"} / {"type":"message_end"}        # system、user、assistant 各一对
← {"type":"message_update","usage":{...},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"PONG"}}
← {"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"PONG"}]},"toolResults":[]}
← {"type":"agent_end","messages":[...],"willRetry":false}
← {"type":"agent_settled","aborted":false}
```

其它已用命令：`steer`（回 `{"disposition":"queued"}`）、`abort`；帧类型合计：
`response:3, agent_start:1, turn_start:1, message_start/end:3, message_update:3, turn_end:1, agent_end:1, agent_settled:1`。

### 3.2 实测确认的规则 / 坑

1. **strict JSONL，只能按 LF 切帧**：官方明确不能用会把 `U+2028/U+2029` 当行分隔的 readline；adapter 用 byte-stream 按 `\n` 切（去尾部 `\r`）。
2. **stdout 必须持续读**：pi 尊重 stdout 背压，客户端停读会让 pi 卡住；adapter 独立 goroutine 常读。
3. **命令带可选 `id`**，响应回带同一 `id`；命令异步处理，必须按 id 关联（不能按响应顺序）。
4. **prompt 响应 ≠ 回合完成**：`success:true` 只表示“接受/排队/被 handler 处理”，`data.disposition ∈ {started, queued, handled}`；回合结束看事件流。
5. **结算信号是 `agent_settled`**（不是 `agent_end`）：`agent_end` 只是单次低层 run 结束，自动重试/溢出恢复/压缩/steer/follow-up 之后还可能继续；`agent_settled{aborted}` 才是“不会自动继续”。
6. **流式中再发 prompt 必须带 `streamingBehavior`**（`"steer"` 或 `"followUp"`），否则命令报错；adapter 用事件流维护 `streaming` 标志并自动补 `"followUp"`。
7. **`steer` 是原生能力**：流式/工具执行中发送 → 回 `queued`，作为用户消息插到工具结果之后、下一次 LLM 调用之前，同一 run（`agent_start` 仍 1 次）；空闲时发送也会排队，随下一条 prompt 生效。
8. **`abort`**：打断当前操作并等会话 idle 再回响应；随后 `agent_settled{aborted:true}`。实测 abort→turn.end 40ms。
9. **`extension_ui_request` 会阻塞**：不答就一直挂在工具调用上；adapter 逐条回 `{"type":"extension_ui_response","id":...,"cancelled":true}`（fail-closed）。
10. **会话**：`--session-id <id>` 按当前 cwd 项目查找/创建；`--session <file>` 直接开指定会话文件（跨 cwd 恢复用它）。pi **没有会话所有权锁**，两个进程可同写一个 session 文件，恢复前必须由 hub 确认旧进程已死。
11. pi 的 stderr 只做诊断（如 `Warning: No project session found with id '...'; creating a new session`），adapter 默认不转发（`PI_ADAPTER_DEBUG=1` 才转发），并保留尾部供 fatal 诊断（会先 redact 凭据）。

## 4. adapter 设计

- **进程模型**：adapter 自身常驻；启动即 spawn 一个 `pi --mode rpc` 子进程；`send(followup)` → `prompt`，`send(steer)` → `steer`，契约外的 `{"type":"cancel"}` → `abort`；`stop`/stdin EOF/SIGTERM/SIGINT → 关 pi stdin 等其有序退出（6s 后 SIGTERM，再 2s SIGKILL），adapter 退出码 0。
- **ready**：spawn 后发 `{"id":"init-1","type":"get_state"}`，拿到响应才发 `ready`（含 pi 回报的 sessionId/model/provider），之前到达的 hub 命令先排队。
- **requestId 绑定**：每次 followup send 在写 `prompt` 前把 requestId 放入 `awaitRun` 队列；`agent_start` 从队列取一个绑为当前 run（并回 `turn.start{requestId}`）；`agent_settled` 回 `turn.end{requestId,reason}`。保证一个 send 最终必有 turn.end；排队 follow-up 与引擎重试（同 run 二次 `agent_start`）不会错配。
- **超时**：单回合 170s（< 契约 180s）看门狗，到点 `event(error/TURN_TIMEOUT)` + `abort` + `turn.end{reason:"timeout"}`；prompt/steer 等命令 30s 未 ack 回 `send_result ok:false(SEND_TIMEOUT)`；init 90s 未就绪 `fatal(PI_INIT_TIMEOUT)`。
- **凭据**：`OPENCODE_API_KEY` → `OPENCODE_GO_API_KEY`（env）→ 只读解析 `~/.dsh/.credentials.yaml` 的 `OPENCODE_GO_API_KEY`（支持 `env:`/`file:` 间接引用），只注入 pi 子进程 env；**不打印、不落盘**（已扫描 adapter 目录与 run 产物：无 key 前缀）。
- **隔离**：每 agent 一套 `adapters/pi/run/<agentId>/{home,sessions,work}`，`PI_CODING_AGENT_DIR` 指向 `home`，`--session-dir` 指向 `sessions`；**不写 `~/.pi`**（已验证 adapter 运行期间 `~/.pi` 无文件变更）。`run/` 可随时删除重建（仅运行痕迹，无凭据）。
- **恢复**：`run/<agentId>/session-file.txt` 持久化上次 pi sessionFile；下次 config 带 `sessionId` 时优先 `--session <file>`（跨 cwd 也接得回），否则 `--session-id <id>`；ready 后若 pi 实际 sessionId 与请求不一致会发 `status{phase:"resume_id_mismatch"}`。
- **文本事件口径**：每条 assistant turn 结束时发一条 `text`（内容 = `turn_end.message` 的完整文本），不做 delta 流式；原因见 §7-1。

## 5. 事件映射（pi → hub）

| pi 帧 | hub 输出 | 说明 |
|---|---|---|
| `response(command=get_state)` | `ready` | data.model/sessionId 填入 ready |
| `response(command=prompt/steer)` | `send_result` | `ok:true, applied = disposition!=="handled"`；失败 `ok:false` + `error.code` |
| `agent_start`（新 run，绑定 requestId） | `event turn.start {requestId}` | 队列为空时 requestId=="" |
| `agent_start`（同 turn 内重试，已绑定） | `event status {phase:"agent_restart"}` | 不重复发 turn.start |
| `turn_end.message` | `event text {text}` | 该 assistant 回合完整文本（空文本不发） |
| `tool_execution_start/end` | `event status {phase:"tool_start"/"tool_end", tool, isError}` | 观测用 |
| `agent_settled{aborted}` | `event turn.end {reason:"end_turn"\|"aborted", requestId, aborted}` | 唯一结算点 |
| `extension_ui_request` | `event status {phase:"extension_ui_request"}` + 自动 `cancelled` 回执 | approval=false |
| `error` 帧 | `event error {code:"RUNTIME_ERROR", message}` | 透传 |
| prompt 被 handler 消费 | `send_result{applied:false}` + `event turn.end{reason:"handled"}` | 不产生 run |
| 子进程意外退出 / init 超时 / 170s 超时 | `fatal{code:PI_EXITED\|PI_INIT_TIMEOUT}` / `event error(TURN_TIMEOUT)`+`turn.end{reason:"timeout"}` | |
| `stop`、stdin EOF、SIGTERM/SIGINT | —（退出码 0） | 等 pi 有序退出 |

`turn.end.reason` 取值：`end_turn` / `aborted` / `timeout` / `handled` / `send_failed`。

## 6. 验证证据（除契约冒烟外的 16 项自测，全 PASS）

用 `/tmp/pi-caps-test.mjs`（等价 mini hub）驱动 adapter，结果存 `run/evidence/capability-checks.json`：

| # | 检查 | 实测 |
|---|---|---|
| A1–A2 | spawn→ready、capabilities 五字段 | 267ms；capabilities 与声明一致 |
| A3–A4 | 首回合 followup：accepted + PONG | send_result `ok/applied=true`；turn 2533ms；`text:"PONG"` |
| A5 | 同进程第二回合（idle 后） | `text:"TWO"`，1876ms |
| A6–A7 | 流式中 steer（bash sleep 6 期间） | steer `queued`；最终 `text:"STEERED"`（模型改口，工具回合未丢） |
| A8 | 该回合正常结算 | `turn.end{reason:"end_turn"}` |
| A9 | 长工具回合 cancel | `abort→turn.end(aborted:true)` **40ms** |
| A10 | cancel 后继续新回合 | `text:"AFTER_ABORT"` |
| A11 | `{"type":"stop"}` | adapter 退出码 **0**（进程生命周期 19.5s） |
| A12 | 全程单一 sessionId | `caps-test` |
| B1–B4 | 同 agentId + sessionId 重启 resume | ready.sessionId 不变；模型回忆起 `MANGO7`；退出码 0 |
| — | SIGTERM 清理 | adapter 退出码 0（51ms），pi 子进程被回收，无孤儿 |

## 7. 耗时

| 项 | 实测 |
|---|---|
| npm install（121 packages） | ~5s |
| adapter spawn → `ready`（含 pi 启动 + get_state） | **267ms**（另有 smoke 全流程含 spawn 的轮次） |
| 单回合 prompt → `turn.end`（真实模型，短回复） | **1.9–2.7s**（独立回合：2533ms 首回合、1876ms 次回合；冒烟总耗时含 spawn/ready） |
| steer 接受（流式中） | 亚秒级（`queued`） |
| cancel（abort）→ aborted turn.end | **40ms** |
| `stop` → adapter 退出 | 退出码 0；SIGTERM 51ms 且无孤儿 pi |
| 冒烟总耗时（smoke 计时，含 spawn+ready+一回合） | **2434ms / 2952ms**（两次） |

## 8. 限制 / 风险 / 未验证

1. **text 事件非增量流式**：按“每条 assistant 回合一条完整文本”发。原因：契约/冒烟要求单条事件文本含 `PONG`，而 delta 可能被切碎；pi 的 `message_update.text_delta` 帧已实测存在（§3.1），hub 需要打字机效果时可改为 delta（建议同时保留 turn 末全量以对齐）。当前若 hub 逐条追加 text 事件，语义是“每回合一段完整文本”。
2. **approval=false 未接审批闸门**：pi 原生没有权限系统；adapter 对 `extension_ui_request` 一律 `cancelled`（fail-closed），不会挂死，但也不存在“问 hub 放行”的路径。接审批需按 validation-pi-agent.md T5 加 extension + 双向回执。
3. **cancel 是契约外扩展**：契约 stdin 只有 `send`/`stop`；adapter 额外支持 `{"type":"cancel"}`（映射 `abort`）。能力矩阵声明 `cancel:true`，但 hub 侧目前没有该命令入口，需 S3 补契约（与 ADR-0002 的“不得静默降级”一致，adapter 未对未知 mode 兜底）。
4. **steer 不单独产生 turn.end**：steer 只有 `send_result`，消息并入当前/下一次 run，由该 run 绑定的 requestId 结算；如果只发 steer 且之后不再 prompt，hub 不会收到 turn.end（这是 pi 语义，不是丢事件）。
5. **会话所有权**：pi 无锁（两个进程可同写一个 session 文件）；resume 前 hub 必须确认旧进程/旧 adapter 已死（adapter 只负责新进程接回，不做租约）。
6. **pi 版本锁死 1.6.0**：RPC 协议跨版本兼容性未验证；升级前需重跑本目录冒烟 + 自测脚本。
7. **单回合 170s 上限**：长工具回合超时会 abort 并 `turn.end(timeout)`；超过 180s 的回合不支持（契约要求）。
8. **未验证**：真实模型下 steer 与“回合最后一步结算”的毫秒级竞态（本次只验了工具执行中 steer）、审批 timeout 路径、容器/沙箱边界、Linux/Windows、10+ 并发 agent。
9. **stderr 默认静默**：pi 的 warning 只在 `PI_ADAPTER_DEBUG=1` 时转发；fatal 消息里附带 redact 的 stderr 尾部。
10. **模型成本**：每回合约数千 token system prompt（pi 默认 coding assistant prompt），`deepseek-v4.1-flash` 单价很低；本 spike 未做用量汇总（pi `get_session_stats` 已实测返回 tokens/cost，可扩展进 `turn.end` 或 metrics）。

## 9. 文件与证据

```text
docs/stage2/spike/s2/adapters/pi/
├── main.go           adapter 实现（约 1.3k 行，无三方依赖）
├── go.mod            module piadapter; go 1.22
├── build.sh          go build -trimpath -buildvcs=false -o adapter .
├── adapter           构建产物（gitignored）
├── package.json / package-lock.json / node_modules/   npm 安装的 pi 1.6.0（gitignored）
├── .gitignore        忽略 adapter、run/
├── NOTES.md          本文件
└── run/              运行时隔离区（gitignored，可删）：
    ├── <agentId>/{home,sessions,work}   PI_CODING_AGENT_DIR / --session-dir / cwd
    ├── <agentId>/session-file.txt       resume 用 session 文件路径
    └── evidence/                        本 NOTES 的原始证据
        ├── smoke-final.json / smoke-summary.json
        ├── capability-checks.json
        └── raw-rpc-probe.txt
```

复跑：

```bash
cd docs/stage2/spike/s2/adapters/pi && npm install --no-audit --no-fund \
  @earendil-works/pi-coding-agent@1.6.0 && ./build.sh
cd ../.. && node tools/adapter-smoke.mjs --adapter adapters/pi/adapter --runtime pi \
  --model deepseek-v4.1-flash --provider opencode-go --text "Reply with exactly: PONG"
```
