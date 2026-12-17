# OpenCode 常驻接入 Spike（M10 整改可行性）— Stage 5

- **后续状态（2026-12-17）**：本 spike 的结论已落地——M10 已完成常驻整改（commit `c8fbab9`），`opencode serve --stdio` v2 HTTP+SSE driver 替换了 one-shot 路径且不保留 fallback；真实 2-turn smoke 证据、边界与完成判定见 [m10-closeout.md](m10-closeout.md)。本页保留为 spike 完成时点的历史记录（当时尚未改生产代码）。
- 日期：2026-12-17（时间盒 20–30 分钟）；HEAD `09215d9` + 未提交 eval artifacts；**未改生产代码、未 commit**。
- 环境：macOS arm64，`/opt/homebrew/bin/opencode` = **opencode v2.6.0**（`opencode-runtime.md` 记录的是 v2.0.32，存在版本漂移）。
- 标准：按 `docs/stage5/runtime-integration-standard.md` 逐项核对。结论：**可常驻；推荐 `opencode serve --stdio`（v2 HTTP API）做 per-agent 长驻 driver**；`acp` 可作备选但覆盖/验证不足；默认 `serve`/`service` 与 `run` 不合规。
- 可复跑脚本：`test/spike/opencode-persistent/two_turn_probe.py`、`acp_handshake.py`（Python stdlib，隔离 HOME/XDG，不打印 key）。证据：`/tmp/ag-opencode-persistent-spike/final-probe.log`、`acp-handshake.log`、`openapi.json`（v2.6.0 本机 OpenAPI：175 paths / 647 schemas）。

## 1. 入口对比与推荐

| 入口 | 形态 | 判定 | 依据 |
|---|---|---|---|
| `opencode serve --stdio --port 0 --hostname 127.0.0.1` | 长驻进程；stdout 首行 `{"url":"http://127.0.0.1:<随机端口>"}`；stdin 关闭即退出；HTTP Basic `opencode:<OPENCODE_PASSWORD>`；v2 OpenAPI | **推荐（主）** | 2-turn 真机 PASS；每 agent 随机端口不冲突；SSE 事件/权限/steer/cancel/token-cost 均为显式 API |
| `opencode acp` | 长驻 stdio NDJSON JSON-RPC（Agent Client Protocol v1） | 备选（不推荐首发） | `initialize` 握手 PASS（ §5 ）；未跑 turn；model/instructions/cost/steer 语义未验证 |
| `opencode serve`（无 `--stdio`）/ `--service` | 机器级后台服务，默认固定端口 4096，共享全局 DB | 不推荐 | 本机已有 `serve --service` 常驻进程（非本 spike 启动）；per-agent 隔离会端口冲突且共享状态 |
| `opencode run` | 每 turn 一次性进程（当前 adapter） | **删除，不保留 fallback**（boss 明确） | 违反标准 §1/3；无 steer；每轮冷启动 |

注：`serve --stdio` 就是 `run --standalone` 内部自用的 private server 形态（二进制内 `cli.standalone.endpoint` 以 `serve --stdio --port 0` + `OPENCODE_PASSWORD` 启动客户端），即 v2 HTTP API 是 OpenCode 自己的完整控制面，不是旁路。

## 2. 真机 2-turn 探针（PASS；2 个极短免费模型 turn）

- 模型：`opencode-go/subq-savant-1.4-free`。凭据：`~/.local/share/opencode/opencode.db` `credential` 表 active `opencode-go`（label `OpenCode Go 2`，JSON key，51 字符）**仅经子进程 env `OPENCODE_API_KEY` 注入**（不打印、不落盘）；`auth.json` 旧 key 已过期（401 `provider.auth`）。`opencode/*` 免费模型本轮 429 `provider.free-limit`（retryAfterMs≈73 分钟），未等待。
- 隔离：私有 HOME/XDG + `OPENCODE_CONFIG_DIR/CONFIG` + agent 工作目录；config 写 `model:"opencode-go/subq-savant-1.4-free"`、`instructions:[<RUN>/cfg/instructions.md]`（含唯一 marker `OC_SPIKE_SYSPROMPT_7f3a`）。
- 流程：1 个 `serve --stdio` 进程 → `POST /api/session` 建 session → `GET /api/event` SSE → 2 次 `POST /api/session/{id}/prompt`（`delivery:"queue"`，同 session、同进程）→ 关闭 stdin。

实测（`/tmp/ag-opencode-persistent-spike/final-probe.log`）：

| 项 | 实测 |
|---|---|
| 进程启动 → 读到 url | **0.12s**（pid 99161 两轮全程存活） |
| session | `ses_d7c3bad0cffeT4b3eGSGqpvkD6`（两轮同一 session） |
| turn1 send→started / first-token / first-delta / succeeded | 0.81s / 1.86s / 3.02s / **3.04s** |
| turn2（同 session 续聊）→ 同上 | 0.01s / 1.66s / 2.00s / **2.24s**（缓存复用） |
| turn1 回复 | `PONG-1\nOC_SPIKE_SYSPROMPT_7f3a` → **instructions 注入生效** |
| turn2 回复 | `OC_SPIKE_SYSPROMPT_7f3a PONG-2` → **同 session 上下文连续** |
| tokens / cost（Session.Info） | input 3956 / output 43 / reasoning 79 / cache.read 8960 / cost 0；`session.usage.updated` 2 次 |
| SSE 事件类型（节选） | `session.execution.started/succeeded`、`session.step.started/first-token/streamed/ended`、`session.text.started/delta/ended`、`session.reasoning.started/ended`、`session.inbox.enqueued/delivered`、`session.instructions.updated`、`mcp.status.changed`（配置 MCP 时） |
| 生命周期 | 关闭 stdin 后 server 自行 `exit 0`；`ps` 复核无残留进程 |
| 脚本自检 | 8/8 checks true（`final-run/result.json`） |

## 3. 按接入标准逐项核对（以 v2 HTTP API 为 driver 底座）

| # | 标准项 | 证据 / 判定 |
|---|---|---|
| 1 | 长驻 | ✅ 一个 per-agent `serve --stdio` 跨多轮；0.12s 就绪 |
| 2 | 会话连续 | ✅ 同 session 两轮 recall；stop→start 未实测：`POST /api/session` 可带 `id`（已存在则幂等返回），隔离数据目录有持久 DB，路径可行待 smoke |
| 3 | 事件/流式/队列/steer/cancel | 流式 ✅ SSE `text.delta` 等；steer/queue：`Session.Inbox.Delivery = steer \| queue`（默认 steer，"before agent's next model call, even mid-work"）；cancel：`POST /api/session/{id}/interrupt`（另有 inbox DELETE/PATCH、`/wait`）。**steer/cancel 仅 OpenAPI 静态确认，未功能实测** |
| 4 | prompt/instructions | ✅ config `instructions:[file]`，marker 被模型复述；另有 per-session `experimental/.../instructions/entries` |
| 5 | MCP/工具 | 配置 ✅ `mcp.servers.platform` 被 v2.6.0 识别并发起连接（`mcp.status.changed` server=platform）；`Mcp.RemoteConfig` 字段仍含 type/url/headers/oauth/codemode/protocol；**真实 MCP 连接/工具调用未测**。安全实测：`GET /api/config` 会把 `{env:AG_AGENT_TOKEN}` 解析为明文返回 → driver 不得把本地 API/密码暴露给 agent/UI |
| 6 | 隔离/权限 | 隔离 ✅（私有 HOME/XDG/config，不读全局 auth；凭据仅 env 注入）。权限：不再需要 `--auto`；`session.create.permissions` 接受 Ruleset（allow/deny/ask，覆盖 agent 规则），`permission.asked` 事件 + `POST .../permission/{requestID}/reply`（once/always/reject）可做审批；**权限语义/默认 ask 行为待实测**；建议 deny hub.log、hub-data、~/.agent-groups、token 文件 |
| 7 | 生命周期/故障 | stdio 关闭自动退出 ✅；cancel/timeout 用 interrupt API；崩溃后 supervisor 重启 driver + 持久 session id 恢复（待测）；运行中到达的 send 走 steer/queue |
| 8 | 模型/成本 | 模型显式 `{providerID,id}`；空 model 回退沿用 `resolveModel`（免费默认，不静默付费）。tokens/cost 可取（Session.Info + `usage.updated`）。错误结构化：`execution.failed.data.error.type` 实测见 `provider.free-limit`(429)、`provider.auth`(401)，可映射现有 `classifyProviderError`；**token/cost 口径需校准**（cache.read>input） |
| 9 | 接入面 | runtime 已是正式 enum/registry/detect/UI；本次只换 driver 内部，不改接入面 |
| 10 | 测试/证据 | fake long-lived server 可行且比 fake CLI 简单：`httptest.Server` 实现 `/api/session`、`/prompt`、`/event`(SSE)、`/interrupt`、`/permission`；单测覆盖两轮同 session、cancel、timeout、restart+resume、权限拒绝、MCP config 无 token 字面量；真实 smoke 用本脚本 |

## 4. 改造建议与工作量（仅建议；未改生产代码）

- 保留：`Config`/`resolveModel`、`setupPaths`+`childEnv` 隔离、instructions 写入、MCP config 生成、`probeVersion`、`classifyProviderError`、turn 队列/超时框架、ready 帧。
- 替换：`runArgs`+每 turn `exec.Command("opencode run …")` → `Run()` 启动一次 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（子进程 env 加随机 `OPENCODE_PASSWORD`），读 stdout 首行取 url；HTTP Basic 客户端 + SSE goroutine；`POST /api/session`（带持久 id）建/恢复；每 send `POST …/prompt`（运行中 steer 用 `delivery:"steer"`，普通 followup 用 `"queue"`）；cancel/timeout `POST …/interrupt`；事件映射：`text.delta→text`、`tool.called/success/failed→status(tool…)`、`execution.succeeded→turn.end(end_turn)`、`execution.failed→归因错误`、`usage.updated→tokens/cost`；stop/panic 杀进程组并依赖 stdin 关闭自退。
- 粗估：adapter **~450–700 LOC**（HTTP/SSE 客户端+映射为主）+ fake server/单测 **~350–500 LOC**；**`opencode run` one-shot 路径直接删除，不保留 fallback**（boss 2026-12-17 明确；唯一接受形态 = persistent）。
- 风险：① 安全——本地 API 权限大（`/api/config` 回显 env 明文、可改 MCP/配置），password 只留子进程 env、只绑 127.0.0.1、URL/password 不外泄；② API 漂移——v2.6.0 vs 文档 v2.0.32（175 paths/647 schemas、model 配置形态已变），需按版本做契约测试/锁版本；③ 权限收紧策略需产品拍板；④ SSE 断线重连/事件去重、fake 与真机差异；⑤ resume 与 mid-turn steer/cancel 未实测。
- 未知项（下一步最优先）：stop→start 同 session 恢复；mid-turn steer/interrupt 真机；权限 ask/reply 真机；真实 MCP 工具调用；ACP 全流程与 model/instructions/cost 能力；长稳（≥30 turn 内存/SSE 质量）。

## 5. ACP 握手证据（`/tmp/ag-opencode-persistent-spike/acp-handshake.log`）

`opencode acp` → `initialize`（protocolVersion 1）→ `agentInfo {"name":"OpenCode","version":"2.6.0"}`；`agentCapabilities`: `loadSession:true`、`sessionCapabilities:{list,resume,fork,close,delete,additionalDirectories}`、`promptCapabilities:{embeddedContext,image}`、`mcpCapabilities:{http:true,sse:false}`、`_meta:{"opencode/child-session-updates":true}`；顶层 `_meta:{"steering":{"supported":true}}`；`authMethods` 指向 `opencode auth login`。未验证：`session/new`+prompt、model 选择、instructions 注入、token/cost、权限请求、MCP server 注入。若后续要求纯 stdio（不要 loopback HTTP），ACP 是最自然的替代候选。

## 6. 结论

- **可常驻：是**。`opencode serve --stdio` + v2 HTTP API 作为 per-agent 长驻 driver 真机 2-turn PASS；标准 1/2/4/8 关键项已证，3/5/6 有明确 API 与初步证据、需补功能实测。
- **推荐**：以 `serve --stdio` HTTP v2 为主方案推进 M10；**`opencode run` one-shot 路径删除、不保留 fallback**；`acp` 作为备选保留（若要求 ACP 标准化/无端口，再补全流程 spike）。
- 本 spike 未改生产代码、未 commit、未触碰 eval-m10 文件/进程、未调用 Codex/OpenAI、未使用付费调用（2 个免费 turn）。
