# Claude Code adapter（S2 spike）

> 2026-12-07 变更：`approval` 已移出 adapter 契约（统一由平台 approval MCP server 提供）；本文 capability 中旧的 approval 字段作废，以 `CONTRACT.md` / `ADR-0002` 为准。


- 实现：`docs/stage2/spike/s2/adapters/claude/`（Go 1.21+，**仅标准库**）：`main.go`、`go.mod`、`build.sh` → `./adapter`（v0.2.0）
- 驱动方式：**常驻一个 `claude` CLI 进程，`--print --input-format stream-json --output-format stream-json`**；hub 的每个 `send` 变成 stdin 里一条 user JSON 消息，CLI 的 NDJSON 事件映射成 adapter 事件
- CLI：`/Users/jinchao.chen/.local/bin/claude` 2.1.333（macOS arm64），登录态来自 `~/.claude.json`（未改动）
- 模型：`haiku`（CLI 实际解析为 `claude-haiku-5-5`）；纯文本单回合成本实测 **$0.00042–0.00043**（工具回合约 $0.0008）
- 能力声明：`followup:true, steer:true, resume:true, cancel:true, approval:false`
- 单回合超时：175s（契约上限 180s 内，留 5s 给 smoke/上层收尾）；超时后 kill CLI 并回 `turn.end(reason=timeout)`，下个 send 懒重启

## 构建 / 冒烟

```bash
cd docs/stage2/spike/s2/adapters/claude && ./build.sh     # CGO_ENABLED=0 go build -trimpath -buildvcs=false -o adapter .
gofmt -l . && go vet ./...                            # 干净

cd docs/stage2/spike/s2
node tools/adapter-smoke.mjs --adapter adapters/claude/adapter --runtime claude --model haiku \
  --text "Reply with exactly: PONG"
# => ok:true, reason:"turn.end + PONG", sawPong:true, turnEnded:true, exit 0
```

实测 smoke（本机多次）：`elapsedMs` 1815 / 1938 / 2207 / 2674 / 3505；单回合 `cost_usd=0.00042X`。
ready 约在 adapter 启动后 0.6–0.8s（auth preflight ~0.2s + spawn + 250ms 存活观察；resume 模式观察 1.2s）。

## 驱动实现

### 启动

```bash
claude -p --input-format stream-json --output-format stream-json --verbose \
  --model <model> --permission-mode dontAsk \
  [--tools "" | --tools Bash ...] [--allowedTools Bash ...] --strict-mcp-config \
  (--session-id <uuid> | --resume <id>)
```

- 默认（config.tools 为空）：`--tools ""` + `--strict-mcp-config` → 无内置工具、忽略用户 MCP，单回合只回文本（实测 `init.tools=[]`、`init.mcp_servers=[]`）；
- 需要多步回合（如 steer 测试的 `Bash sleep`）时，config 传 `"tools":["Bash"], "allowedTools":["Bash"]`；`permissionMode` 默认 `dontAsk`（可配）；
- 会话：config.sessionId 为空时 adapter 生成 UUIDv4 并 `--session-id` 固定（ready 里即可给出 sessionId）；非空时 `--resume`；
- 常驻进程多回合：同一进程连续写多条 user 消息即可（实测同一 `session_id` 连续多个 `result`，`result_index` 递增，`total_cost_usd` 为进程累计值）。进程死掉后下个 send 懒重启：transcript 文件存在 → `--resume`，否则 → `--session-id`；
- `claude` 进程放在独立 process group（`Setpgid`），stop/SIGTERM 时先 close stdin（stream-json print 模式下 stdin EOF 即退出 0），2s 内不退再 SIGTERM/SIGKILL，不留孤儿进程。

### hub → adapter（stdin，JSONL）

| type | 处理 |
|---|---|
| `send` mode=`followup`，空闲 | 写一条 user 消息进 CLI stdin → `send_result ok:true, applied:true, appliedAs:"followup"` → `turn.start` |
| `send` mode=`followup`，**回合中** | **adapter 侧排队**（最多 8 条），`ok:true, appliedAs:"followup"`；当前 `turn.end` 后才写入 CLI，成为**独立的下一个回合**（不注入当前回合） |
| `send` mode=`steer`，**回合中** | **立即写入 CLI stdin**（Claude Code 在下一步边界注入当前回合），`ok:true, applied:true, appliedAs:"steer"`；不新建回合、不改写 turn 归属 |
| `send` mode=`steer`，空闲 | 当作 followup 起新回合，`appliedAs:"followup"`（平台层不应在 idle 要求 steer） |
| `send` mode 其他/未知 | `ok:false, applied:false, error.code="UNSUPPORTED_MODE"`，不静默降级 |
| `send` 空 text | `ok:false, error.code="INVALID_ARGUMENT"` |
| `cancel` / `interrupt`（契约表外可选扩展，配合 `cancel:true`） | 有活动回合：kill CLI → `turn.end(reason="cancelled")`；否则只回 `send_result ok:true, applied:false`。下个 send 自动重启并 resume |
| `stop` | 关 stdin → 等 CLI 退出 → 退出码 0 |
| 未知 type | 忽略（stderr 记录） |

### adapter → hub（stdout，JSONL）

`ready` → `send_result` → `turn.start` → `text`（可能多条）→ `turn.end`；错误时在 `turn.end` 前插 `event:error`；不可恢复时 `fatal` 后退出 1。
（回合中的 steer 只有 `send_result`，随后文本/`turn.end` 仍归属**原回合**。）

| 输出 | 关键字段 |
|---|---|
| `ready` | `runtime:"claude"`, `sessionId`(UUID), `capabilities`, `model`, `provider`, `adapter:"claude-stream-json"`, `turnTimeoutMs` |
| `send_result` | `requestId, ok, applied, appliedAs?`（`"steer"`=写入运行中回合；`"followup"`=排队/新回合）, `error?{code,message}` |
| `event:"turn.start"` | `data.requestId` |
| `event:"text"` | `data.text`（assistant 消息的 text block，逐块转发） |
| `event:"turn.end"` | `data.reason`: `completed`/`error`/`cancelled`/`timeout`/`max_turns`；附 `data.requestId`、`data.durationMs`、`data.steers`（该回合注入过 steer 时） |
| `event:"error"` | `data.code/message` |
| `fatal` | `error.code/message`，随后 exit 1 |

错误码：`UNSUPPORTED_MODE`、`INVALID_ARGUMENT`、`QUEUE_FULL`、`RUNTIME_UNAVAILABLE`、`WRITE_FAILED`、`RUNTIME_EXIT`（回合中 CLI 意外退出）、`RUNTIME_EXITED`（空闲时 CLI 退出，fatal）、`RESUME_FAILED`（sessionId 不可恢复，fatal）、`TURN_TIMEOUT`、`AUTH_REQUIRED`（fatal）、`INTERNAL_ERROR`。

## steer 语义（实测证据）

**结论：Claude Code 支持 mid-turn steer。** 运行中写入的 user message 会在**当前回合的下一步边界注入**，不会打断正在跑的工具，回合仍只产生**一个 `result`**。

### 证据 1：原生 CLI 复现（`--tools Bash --allowedTools Bash`，haiku，cwd=/tmp 临时目录）

```
[ 803ms] >>> user: Use the Bash tool to run: sleep 8 ... reply with exactly: DONE
[ 838ms] INIT sid=ea9258f9-... tools=["Bash"]
[2272ms] ASSISTANT text=[] tools=["Bash"]                 # Bash sleep 8 开始
[4003ms] >>> user: Stop the current task and reply with exactly: STEERED   # 回合中注入
[10516ms] USER-EVENT kinds=["tool_result"]                # 工具跑满 8s，未被打断
[11801ms] ASSISTANT text=["STEERED"]                      # 下一步边界注入生效
[11806ms] RESULT#1 result="STEERED" duration_ms=10990 is_error=false num_turns=2 result_index=0
[25535ms] EXIT code=0 results=1 texts=["STEERED"]         # 全程只有一个 result
```

### 证据 2：adapter steer 自测（12/12，长回合 `Bash sleep 8`）

- 回合中 `mode=steer`：`send_result {ok:true, appliedAs:"steer"}`；`turn.end` 只有一个（`durationMs≈12468`、`reason=completed`、`steers:1`），文本 `["STEERED"]`，**没有** `DONE`；
- 回合中 `mode=followup`：`send_result {ok:true, appliedAs:"followup"}`；**两个独立回合**——r1 `durationMs≈11207` 文本 `DONE`，结束后 r2 `durationMs≈1430` 文本 `PONG2`；`DONE` 回合没有被注入 `PONG2`；
- 空闲 `mode=steer`：`appliedAs:"followup"`，起一个正常回合（PONG）。

### 边界/竞态（已处理）

- 纯文本回合本身只有一个 step：steer 若在 CLI 发出 `result` 之后才到达，CLI 会把它当成**新回合**（第二个 result）。adapter 记录回合中写入的 steer id，若后续出现"无活动回合的 assistant/result"，就用该 id 补发 `turn.start` + 文本 + `turn.end`，保证**每个被接受的 send 都有 turn.end**。实测：文本回合 1.1s 处 steer → r1 先 `turn.end(PONG, steers:1)`，随后隐式回合 `s1` 输出 `STEERED` 并 `turn.end`。
- steer **不会打断**正在执行的工具调用（本次实测 sleep 8 跑满）；真打断要走 CLI 内部 control protocol 的 `interrupt`，本 adapter 的 `cancel` 目前用"杀进程 + 下回合 resume"实现。
- 因此：需要"运行中改变方向"用 `steer`；需要"另起一轮/排队"用 `followup`；需要"立即中止"用 `cancel`。三者不互相静默降级。

## Claude stream-json 实测事件（原始样例，已裁掉无关字段）

输入（adapter → CLI stdin，一行 JSON）：

```json
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Reply with exactly: PONG"}]}}
```

输出（CLI stdout，NDJSON；默认文本模式）：

```json
{"type":"system","subtype":"init","cwd":"/private/var/.../ag-s2-smoke-xxx","session_id":"<uuid>","tools":[],"mcp_servers":[],"model":"claude-haiku-5-5","permissionMode":"dontAsk","apiKeySource":"ANTHROPIC_API_KEY","claude_code_version":"2.1.333"}
{"type":"assistant","message":{"model":"claude-haiku-5-5","type":"message","role":"assistant","content":[{"type":"text","text":"PONG"}],"usage":{"input_tokens":2,"cache_creation_input_tokens":36513,"cache_read_input_tokens":0,"output_tokens":5}},"parent_tool_use_id":null,"session_id":"<uuid>","uuid":"<uuid>"}
{"type":"result","subtype":"success","is_error":false,"result":"PONG","duration_ms":1411,"duration_api_ms":1446,"num_turns":1,"stop_reason":"end_turn","session_id":"<uuid>","total_cost_usd":0.000424325,"terminal_reason":"completed","permission_denials":[],"uuid":"<uuid>","result_index":0}
```

其余已实测要点：

1. **`init` 不是进程启动时发，而是每条 user 消息之后发一次**（同一进程第 2 回合会再发一条 `init`）；`session_id` 在整个进程生命周期不变。所以 adapter 的 `ready` 不依赖 init 事件，而是启动时自己生成/复用 sessionId。
2. `--session-id <uuid>` 被严格采用：`init.session_id` 与传入值一致（ready 可提前给出 sessionId）。
3. `--resume <id>`：新进程 `init.session_id` 仍为该 id，且**历史上下文可见**——实测 resume 后问"我刚才让你回复的单词是什么？"返回 `PONG`。
4. 多回合常驻进程：连续写两条 user 消息得到两个 `result`（`result_index` 0→1，`total_cost_usd` 为进程累计值）。
5. mid-turn user message（steer）：不新增 `result`，最终 `result` 里 `num_turns` 会计入被注入的消息（本次为 2），`result_index` 不变。
6. resume 不存在的 session：CLI 在 stderr 打 `No conversation found with session ID: <id>`，stdout 给
   `{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":0,"errors":["No conversation found with session ID: <id>"],"total_cost_usd":0,...}`
   并退出码 1。adapter 据此在启动窗口/回合内识别并 fatal `RESUME_FAILED`。

## 附加验证（自写 harness，`/tmp` 临时脚本，非交付物）

回归 17/17 通过：

- followup ×2 同进程：两个 `turn.end`；第 2 回合带历史上下文仍回 `PONG`；sessionId 稳定；`stop` 退出码 0；
- 空闲 steer：`appliedAs:"followup"`，一个 completed 回合（PONG）；
- `cancel`：`turn.end(reason=cancelled)`；之后继续 send 正常（自动 `--resume` 重启，文本 `PONG`）；
- `SIGTERM` 退出码 0；无残留 `claude` 子进程（`pgrep` 验证为空）；
- `config.sessionId` 有效 → resume 历史恢复；无效 → fatal `RESUME_FAILED` + exit 1；
- `runtime != "claude"` / 缺 `--config` → exit 2。

steer 专项 12/12 通过（见上节证据 2）。

## 坑与限制

1. **steer 的注入点是"下一步边界"**：若当前回合是纯文本单步且 CLI 已经产出 `result`，steer 会退化成 CLI 的新回合；adapter 用隐式回合补齐事件（见上节），因此平台层观测到的仍是独立的 `turn.start/turn.end`。多步回合（有工具调用）才能真正体现"同一回合内改方向"。
2. **steer 不打断工具**；要立即停止用 `cancel`（kill + resume 的 best-effort，被取消回合未输出的内容丢失）。
3. **重启时 `--resume` / `--session-id` 判定依赖 CLI 未文档化存储规则**：会话 transcript 在 `~/.claude/projects/<slug>/<session-id>.jsonl`，`<slug>` 是把 **realpath(cwd)** 中所有非字母数字字符替换成 `-`（本机实测 `-private-var-folders-...`，注意 `/var` → `/private/var` 的 realpath）。CLI 升级若改规则，重启路径可能退化为新会话（不影响首回合/单回合 smoke）。
4. 默认单回合是纯文本：工具全禁（`--tools ""` + `--strict-mcp-config`）；要工具回合需在 config 里显式开 `tools`/`allowedTools`（测试用）。`approval=false`，未接审批桥。
5. `provider` 配置字段对 Claude CLI 无意义（用 CLI 自身登录态），adapter 只在 ready 里回显；`model` 直接透传（`haiku` 别名可用）。
6. 长会话成本/上下文未压测：常驻进程上下文随回合增长，实测仅短对话（文本回合 $0.0004 量级，工具回合 $0.0008 量级）。批量长会话需要 S3 再加压缩/计量策略。
7. 单回合内的总耗时含首次 spawn（本机约 1.5–3.5s）；CLI 长时间无响应由 175s 超时兜底。
8. **未做 hub 端到端**：S2 的 `hub/` 目录为空，本次只按契约用 `tools/adapter-smoke.mjs`（模拟 hub）+ 自写 harness 验证；协议字段（含 `appliedAs` 附加字段）建议 hub 落地后复测。
9. 凭证/密钥：adapter 不读取、不打印、不落盘任何 token；CLI 自身会把会话 transcript 写到 `~/.claude/projects/`（CLI 默认行为，非 adapter 落盘），其中不含 API key。stderr 尾仅用于错误消息，且对 `sk-*`/`Bearer`/`x-api-key`/json token 字段做 redaction。

## 复现命令

```bash
# 构建
cd docs/stage2/spike/s2/adapters/claude && ./build.sh

# 必需冒烟（本目录）
cd docs/stage2/spike/s2 && node tools/adapter-smoke.mjs \
  --adapter adapters/claude/adapter --runtime claude --model haiku \
  --text "Reply with exactly: PONG"

# 手工单回合
TMP=$(mktemp -d); printf '%s' '{"agentId":"a1","runtime":"claude","provider":"","model":"haiku","cwd":"'"$TMP"'","sessionId":null}' > "$TMP/config.json"
printf '%s\n' '{"type":"send","requestId":"r1","text":"Reply with exactly: PONG","mode":"followup"}' \
  | adapters/claude/adapter --config "$TMP/config.json"

# steer 手工复现（需要 Bash 步骤，才能观察同回合注入）
TMP2=$(mktemp -d); printf '%s' '{"agentId":"a2","runtime":"claude","model":"haiku","cwd":"'"$TMP2"'","sessionId":null,"tools":["Bash"],"allowedTools":["Bash"]}' > "$TMP2/config.json"
# 另开终端：adapters/claude/adapter --config "$TMP2/config.json"
# stdin 依次发：
#   {"type":"send","requestId":"r1","text":"Use the Bash tool to run: sleep 8\nWhen it finishes reply with exactly: DONE","mode":"followup"}
#   （约 3s 后）{"type":"send","requestId":"s1","text":"Stop now and reply with exactly: STEERED","mode":"steer"}
# 期望：send_result appliedAs=steer；只有一个 turn.end，文本 STEERED，data.steers=1
```
