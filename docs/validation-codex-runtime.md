# 验证：Codex 作为第二运行时（task-22）

- 日期：2026-11-24
- 环境：macOS（Apple Silicon，seatbelt 沙箱），`codex-cli 0.134.0`（`/opt/homebrew/bin/codex` → Caskroom 二进制），`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`），Node `v20.19.6`
- 范围：task-22 的 5 个问题（MCP 工具注入 / 身份 / steer / 审批 / 混合房间）
- 产出：`spike/codex-runtime/`（房间 MCP server + 房间权威 + Codex app-server 客户端 + 5 组可复跑脚本 + 日志/证据），本文
- 未改动：`~/.codex`（只读拷贝 `auth.json`）、`~/.dsh`（只读凭据进内存）、Codex/DSH 安装目录、`hub/`、`driver/`、`core/`、`runtime/` 及其它 spike/docs
- 复用的已有结论（不重复验）：Codex app-server 常驻、`thread/start`、`turn/start`、`turn/steer`、`turn/interrupt`、`thread/resume`；每进程 `CODEX_HOME` + `config.toml [mcp_servers]` 生效且不串；`turn/steer` 在真实工具调用回合里同回合插入；Codex 原生 `multi_agent` 默认开启必须禁（`docs/validation-approval-codex.md` B1/B2/B3，`docs/runtime-spike.md` 路线 C）
- DSH 对照引用的既有实测：`docs/validation-agent-process.md` §6.3.1（网关 `mode=steer` 同回合插入、`turn/start` 只 1 次、模型改口）、D 组（ACP 无 steer、SDK 回合中 prompt = followup 排队）、`docs/validation-approval-codex.md` A 组（DSH 单一 `approval/request` waterfall）

> 证据口径：每条结论都能在 `spike/codex-runtime/logs/latest-q<N>-*.log` 里找到对应 `[check] PASS <结论> :: <原始输出>`；
> 原始帧/meta/房间状态在 `logs/latest-q<N>-evidence.json`。最终一轮完整复跑：**Q1 7/7、Q2 10/10、Q3 7/7、Q4 6/6、Q5 6/6 全 PASS**（`bash spike/codex-runtime/run-all.sh` 退出码 0）。
> 没跑通/跑不了的写「不能」或「未验证」，不写「理论上可以」。

---

## 0. 结论三栏

### 0.1 五问结论（先看这张）

| # | 问题 | 结论 | 关键证据（一句话） |
|---|---|---|---|
| 1 | 最小 MCP server（stdio，`room_read`/`room_say`/`thread_say`）配进每进程 `CODEX_HOME` 的 `config.toml [mcp_servers]`，真回合里 Codex 会话能否看到并调用？ | **能** | `mcpServerStatus/list` 有 `room` 及其 5 个工具；真回合产生 `mcpToolCall{server:"room",tool:"room_read|room_say|thread_say",status:"completed"}`，房间层/线程两条 marker 真落地（Q1a–Q1e） |
| 2 | MCP server 是进程级还是会话级？怎么知道调用者是哪个 agent（env 注入 agentId？）？同进程多 thread 会不会串身份？ | **能**（但要按 thread 映射；见下） | 实例是 **thread 作用域**：不同 thread 的 tools/call 落在不同 MCP 进程（每个实例只出现一个 threadId），同 thread 跨回合复用同一实例；spawn env 身份是配置级、对同进程所有 thread **相同**；每次 tools/call 的 `_meta.threadId` / `_meta["x-codex-turn-metadata"]` 由 Codex 注入且各 thread 正确；`thread/start` 的 `config` 可做**每 thread** MCP（含 env）注入且不泄漏（Q2a–Q2h） |
| 3 | `turn/steer` 能否在与 MCP 工具调用共存时插入并让下一步看到？与 DSH 是否一致？ | **能，且与 DSH 语义一致** | 慢 MCP 工具（`room_read delayMs=6000`）进行中发 `turn/steer{expectedTurnId}`：返回同一 turnId、`turn/started` 只 1 次、steer 输入项在该 turn 内出现（工具完成后 6ms = 下一步边界）、模型最终回 `STEER-<nonce>` 且跳过原计划的 `room_say`、turn `completed`（Q3a–Q3g） |
| 4 | Codex 的 `mcpServer/elicitation/request` 与 `item/commandExecution/requestApproval` 能否被我们的客户端接住并回执？与 DSH 审批语义怎么统一？ | **能**（两条通道都接住且回执真实生效） | MCP 工具：`{action:"accept"}` → 工具执行/落消息，`{action:"decline"}` → `mcpToolCall.status="failed"`、房间无消息；命令：`{decision:"accept"}` → 命令真执行，`{decision:"decline"}` → command item `status:"declined"` 且不执行（Q4a–Q4f）；统一方案见 §1.3 |
| 5 | 混合房间：一个 DSH 会话 + 一个 Codex 会话同房间，一条广播 fan-out，两者都回、回复能分清谁说的？ | **能** | 真 DSH SDK 会话（进程 pid 96508）+ 真 Codex app-server 会话（进程 pid 96491）同房间、同一份 room MCP 实现：一条广播 seq=1，两条回复 seq=2（DSH-A/runtime=dsh）/ seq=3（Codex-A/runtime=codex），作者与 runtime 均可分辨（Q5a–Q5f） |

### 0.2 能（实测通过）

| # | 结论 | 关键证据 |
|---|---|---|
| A1 | **Codex 的工具注入接缝就是 MCP**：stdio MCP server + `<CODEX_HOME>/config.toml` 的 `[mcp_servers.room]`（command/args/env），真回合稳定可用；工具调用以 `mcpToolCall` item 通知客户端，参数与结果都在 | Q1b/Q1c/Q1d/Q1e；`logs/latest-q1-evidence.json` 的 `mcpCalls` 与 MCP 侧 `room-mcp.jsonl` |
| A2 | **同 thread 跨回合复用同一 MCP 实例**；不同 thread 用不同实例（每个实例的 tools/call 只出现一个 threadId） | Q2b（thread1 pid=95487 / thread2 pid=95491，两者 spawn env 相同）、Q2c2（thread1 第二回合仍 pid=95487）；`evidence.json.mcpInstanceToThreads` |
| A3 | **身份双通道可用**：① 配置级 env（`[mcp_servers.room.env]` 注入 `CR_MEMBER/CR_RUNTIME`，一台 app-server 一套）；② 调用级 `_meta`（`threadId` + `x-codex-turn-metadata{session_id,thread_id,turn_id,sandbox,turn_started_at_unix_ms,model}`）由 Codex 注入，不是模型参数 | Q2a（whoami 回报 spawn env + ppid=app-server pid）、Q2c（两 thread 的 `_meta.threadId` 各自正确） |
| A4 | **`thread/start` 的 `config` 可做每 thread 的 MCP 注入**（`config:{mcp_servers:{probe:{command,args,env}}}` 被接受；该 thread 真调到 per-thread env 的 `probe_whoami`；未挂 config 的 thread4 看不到 probe；与进程级 `[mcp_servers]` 是**合并**关系——同 thread 里全局 room 仍可用） | Q2d/Q2e/Q2e2/Q2f；thread3 内 probe env=`codex-thread-probe-*`、room env=`codex-a` 并存 |
| A5 | **每 app-server / CODEX_HOME 的 MCP 实例与会话落盘完全隔离**：各自拉起自己的 MCP 子进程（ppid=各自 app-server），thread/list 互不可见 | Q2g/Q2h；`~/.codex` 指纹前后一致（Q1g） |
| A6 | **`turn/steer` 在 MCP 工具调用进行中可用**：`expectedTurnId` 匹配、同 turnId、不新起回合；steer 输入在该 turn 内**下一步边界**出现（工具完成的同一毫秒级之后），模型下一步改口 | Q3b/Q3c/Q3d/Q3e；`timing={toolStartedAt,steerSentAt:+1ms,toolCompletedAt,steerUserMessageAt:+4ms,turnCompletedAt}` |
| A7 | **审批两条通道都可接住且双向回执生效**（accept 真执行 / decline fail-closed），且审批请求带 `threadId`/`turnId`（MCP 还带 `serverName`、`tool_description`、`tool_params`；命令还带 `itemId`/`command`/`cwd`/`reason`/`availableDecisions`/`proposedExecpolicyAmendment`） | Q4a–Q4f；`latest-q4-evidence.json` |
| A8 | **混合房间成立**：两个真实运行时同房间、同一条广播、同一份房间状态；两边工具调用身份各自正确（codex-a/codex 的 MCP 进程 pid=96564；dsh-a/dsh 的 MCP 进程 pid=96563） | Q5a–Q5f |

### 0.3 不能 / 边界（实测过，确实不行或被设计排除）

| # | 结论 | 卡在哪 / 证据 |
|---|---|---|
| 1 | **不能用「一个 env 身份」区分同一 app-server 里的多个 thread/agent** | 同进程所有 MCP 实例的 spawn env 来自同一份 `config.toml`：`whoami` 回报的 `CR_MEMBER` 在两个 thread 完全相同（Q2b）。若平台把 env 当 agentId，同进程多 agent 会混。做法：一 agent 一 app-server/CODEX_HOME，或按 `_meta.threadId` 映射，或 `thread/start` 每 thread 注入不同 env（A4 已验证可行） |
| 2 | **不能把 MCP server 当成「进程级单例」或「固定一个进程」** | 一个 app-server 在 4 个 thread 的过程中起了 6 个 room MCP 实例：1 个只做 `tools/list`（status 发现用）、其余每 thread ≥1 个；tools/call 实例与 thread 观测为 1:1。平台不能假设 MCP 进程数/pid 稳定，也不能用「MCP 进程」当身份锚点 |
| 3 | **Codex 没有 DSH 那种「同进程插件注册工具」的接缝**（0.134 的 plugin/hooks 不是这个） | `codex plugin --help` 只有 add/list/marketplace/remove（marketplace 安装单元）；默认 `codex plugin list` = "No marketplace plugins found."；`features plugins stable=true`、`plugin_hooks removed=false`；schema 里 `hooks/list` 是生命周期钩子（PreToolUse 等 metadata），没有平台注册 tool 的 API。平台工具只能走 MCP（+`mcpServer/tool/call` 这类客户端直调，本任务未验） |
| 4 | **Codex 会自动挂内置 `codex_apps` MCP server（本机 201 个工具），不是自己配的多出来的** | Q1a 的 `mcpServerStatus/list` 同时有 `codex_apps`（201 工具）与 `room`（5 工具）；`figma` 在 `thread/start(config)` 之后出现在进程级 status 里。平台接入必须显式审计/关闭（`features.apps=false` 未验，见 §8） |
| 5 | **`item/commandExecution/requestApproval` 不是「任何命令都会问」**：`approvalPolicy=untrusted` + 简单 `echo` 在 read-only 沙箱里直接放行（0 审批） | Q4 第一版实测：untrusted 下 `echo` 无审批请求。确定性触发方式见 A7 与 §6.2：read-only + `on-request` + 模型带 `sandbox_permissions="require_escalated"` 重试（探针 `probe-approval.mjs`） |
| 6 | **steer 不打断正在执行的工具**（它是「下一步插入」，不是「立刻停止工具」） | Q3 时间线：steer 在工具开始后 +1ms 被接受，但 steer 的 userMessage item 在工具 completed 后 +4ms（下一步边界）才出现；工具本身照常跑完（item `durationMs=6058`，观测窗口 6062ms） |

### 0.4 未验证（没跑或环境不允许，不当作结论）

| # | 项 | 原因 / 下一步 |
|---|---|---|
| 1 | `item/fileChange/requestApproval`、`item/permissions/requestApproval` 的触发与回执形状 | 本任务只验了 MCP elicitation + command 两条。schema 有对应类型（`FileChangeRequestApprovalResponse` / `PermissionsRequestApprovalResponse`），README 可作下一步 |
| 2 | `approvalsReviewer="auto_review"`（Auto 审阅子 agent）/ granular `AskForApproval{granular:{...}}` | 只从 schema 看到枚举，没有真跑；平台若要「LLM 预审 → 人工」需另验 |
| 3 | 关闭内置 `codex_apps` / `figma` 的确定方式 | 只审计到存在与出现时机；未试 `[features] apps=false` 或 config 关闭，也未验关闭后工具面变化 |
| 4 | `mcpServer/tool/call`（客户端按 threadId 直调 MCP 工具，不经模型） | schema 有此方法（required `server/threadId/tool`），未跑；若可用，平台做「系统工具」可少一轮模型 |
| 5 | 每 thread 注入 MCP 的并发/资源成本（多 agent 共用一 app-server 时 1 thread 1 组 MCP 实例） | 只验「能注入、不泄漏」；未压测 10+ thread / MCP 进程数、内存、启动延迟 |
| 6 | `turn/interrupt`、`thread/resume` 与「进行中 MCP 调用/steer」的组合 | 已有单验（`docs/runtime-spike.md` C 组），本任务未混测 |
| 7 | MCP server 主动向 Codex 发 `elicitation/create`（真正的 MCP elicitation，不是 tool-call 审批） | 本 spike 的 room MCP server 没有 elicitation 能力；Codex 把 tool-call 审批也路由到 `mcpServer/elicitation/request`，两者如何区分（`_meta.codex_approval_kind` vs 普通 form）只在 schema 层看过 |
| 8 | 非 macOS / 非 seatbelt 沙箱下的命令审批形状 | 本机 macOS；命令审批的 `cwd/command/commandActions` 与 sandbox 平台相关，Linux 需另验 |

---

## 1. Codex × DSH：「工具注入 + steer + 审批」三面差异

### 1.1 工具注入

| 维度 | DSH | Codex 0.134 | 平台适配 |
|---|---|---|---|
| 接缝 | **插件机制**（Cordis，同进程 `ctx.tools.register`，可 `tools/pre-execute` 拦/合成审批）；MCP 也有（`dsh-mcp-client` 插件，`--patch` 挂） | **只有 MCP**（进程级 `config.toml [mcp_servers]`，或 `thread/start` 的 `config` 每 thread 注入）；`plugin` 是 marketplace 安装单元，`hooks` 是生命周期钩子，均非工具注册 API | 房间工具做成 MCP server，两个运行时挂同一份；DSH 侧走 `dsh-mcp-client`，Codex 侧走 `config.toml`/per-thread config |
| 身份粒度 | 工具回调里直接有 agent/会话上下文（插件可知道是谁） | 进程级 env（配置级）+ 调用级 `_meta.threadId`（Codex 注入）；没有「MCP server 直连 agent 身份」的协议字段 | adapter 用 `threadId→agent` 映射；或每 thread 注入 env |
| 多 agent | 每 agent 一个 Host 进程（或同 Host 多 agent，插件按 agent 区分） | 每 app-server 多 thread；thread 级 MCP 注入已验可行，但 MCP 实例数随 thread 增长 | 建议：一个「agent 组」一 app-server，thread=会话；env 身份 + `_meta` 双键 |
| 额外工具面 | — | 内置 `codex_apps`（本机 201 工具）+ `figma` 等会出现在工具列表；原生 `multi_agent` 默认开（必须禁） | 接入 checklist 必须包含：禁用/审计 `features.apps`、`multi_agent=false`，并在每 thread 实际工具列表上做白名单审计 |

### 1.2 steer

| 维度 | DSH | Codex 0.134 | 一致性 |
|---|---|---|---|
| 入口 | `AgentHandle.steer()`（driver 插件 `deliver(mode:"steer")`）；网关 `session/prompt {mode:"steer"}` / `session/updateQueue{kind:"steer"}` | `turn/steer {threadId, expectedTurnId, input}` | **语义一致、入口不同** |
| 语义 | 同一回合「下一步」插入（`dsh-agent-loop` `steer(input) → send(input,"next-step",true)`），不新起回合；已验网关 steer `turn/start` 只 1 次、模型改口（`docs/validation-agent-process.md` §6.3.1） | 同一 turn 内下一步插入；本任务在 MCP 工具进行中实测：同 turnId、`turn/started` 1 次、模型下一步改口（Q3） | 一致（都是「下一步插入」而不是排队下一轮/打断工具） |
| 特殊点 | **SDK 通道没有 steer**：回合中再 `session/prompt` = `followup` 排队到下一轮（已验）；ACP 没有 steer | steer 可作用于**进行中的工具调用**但工具不会被打断，steer 具体在下一步边界生效（Q3 时间线：+1ms 接受、工具完成后 +4ms item 出现） | 平台每运行时 adapter 分派：DSH 走 AgentHandle/gateway，Codex 走 `turn/steer`；不能用同一「prompt 注入」冒充 |

### 1.3 审批

| 维度 | DSH | Codex 0.134 | 统一方案 |
|---|---|---|---|
| 通道 | 单一 `approval/request` waterfall（`user-approval` 服务；`agent`/`callId`/`toolName`/`reason`/`signal`）；`policy=never` 在 dispatch 前 reject | 多条 server→client 请求：**MCP 工具调用**走 `mcpServer/elicitation/request`（`_meta.codex_approval_kind="mcp_tool_call"`，含 `serverName`/`threadId`/`turnId`/`tool_params`）；**命令**走 `item/commandExecution/requestApproval`（`threadId`/`turnId`/`itemId`/`command`/`cwd`/`reason`/`availableDecisions`）；另有 fileChange/permissions | 平台只暴露**一个审批事件**：`{runtime, agentId(threadId→agent), toolName:"mcp__room__room_say"|"command:zsh", callId:itemId|requestId, reason, detail}` |
| 决策词表 | `allowed-once` / `rejected` / `cancelled` | MCP：`{action: accept\|decline\|cancel}`；命令：`{decision: accept\|decline\|cancel}`，另有 `acceptForSession`、`acceptWithExecpolicyAmendment`、`applyNetworkPolicyAmendment` | 平台侧只发一次性 allow：`allowed-once→accept`、`rejected→decline`、`cancelled→cancel`；**忽略/禁用** `acceptForSession`（避免隐式会话级放行）与 execpolicy amendment（除非产品明确要「记住规则」） |
| 默认询问面 | MCP 工具调用默认**不问**（已验：插件合成 ask 才进通道）；文件读/网络也不问 | MCP 工具调用默认**必问**（`features.tool_call_mcp_elicitation stable=true`；本任务实测 approvalPolicy=never 也发 elicitation，不接/不回执会挂住）；命令按 sandbox/approvalPolicy 决定 | 平台要「统一闸门」：DSH 侧用插件 `tools/pre-execute` 合成 ask；Codex 侧天然有 elicitation，直接接住按平台策略决定 |
| 与 agent 的关联 | 请求自带 agent/session | MCP elicitation 自带 `threadId`/`turnId`；命令审批自带 `threadId`/`turnId`/`itemId` | adapter 用 threadId→agent 映射即可统一到「谁被审批」；比 DSH 的 `agent` 字段多一层映射，但字段齐全 |
| 超时/挂起 | `signal` 可取消 | 客户端不回执 → 工具/命令一直等（本任务所有回合都显式应答；**未实测**不回执的超时行为） | Codex 适配层必须保证「必答」：任何 server→client 请求都要有兜底（reject + 记录），否则回合挂死 |

**一句话统一**：DSH 是「一条审批通道 + 默认不问」，Codex 是「多条审批通道 + MCP 工具默认必问」；统一成平台的一条审批事件，差异全部吸收在 adapter 的 `request 形状 ↔ decision 词表` 映射里，平台策略层只看到 `{runtime, agentId, toolName, reason, callId}`。

---

## 2. 环境、复跑与证据口径

### 2.1 复跑命令

```bash
# 五组顺序跑（真调模型，约 6–9 分钟）
bash spike/codex-runtime/run-all.sh

# 单组
node spike/codex-runtime/run-1-mcp-tools.mjs     # Q1 MCP 工具注入，7 checks
node spike/codex-runtime/run-2-identity.mjs      # Q2 身份/作用域，10 checks
node spike/codex-runtime/run-3-steer.mjs         # Q3 steer × 工具调用，7 checks
node spike/codex-runtime/run-4-approval.mjs      # Q4 审批两通道，6 checks
node spike/codex-runtime/run-5-mixed-room.mjs    # Q5 混合房间，6 checks
```

- 退出码 0 = 该组全 PASS；每行 `[check] PASS/FAIL <一句话> :: <原始输出>`。
- 每次运行写 `spike/codex-runtime/logs/<tag>-<时间戳>.log`，刷新 `logs/latest-<tag>.log`；原始证据（MCP 侧 JSONL、房间快照、Codex 帧、审批 params）写临时 runDir 的 `evidence.json` 并拷到 `logs/latest-q<N>-evidence.json`。
- 本轮最终结果：**Q1 7/7、Q2 10/10、Q3 7/7、Q4 6/6、Q5 6/6**（`run-all.sh` 退出码 0）。

### 2.2 独立环境（用户环境不变）

```text
每次运行 runDir = $(mktemp -d)/ag-cr-q<N>-*（自动清理，不写仓库内临时文件）
  Codex: <runDir>/codex-home = CODEX_HOME（auth.json 从 ~/.codex 只读拷贝 chmod 600；
         config.toml: model/model_provider(custom, 本机 AIS Switch 代理 127.0.0.1:15721)、
                      sandbox_mode、approval_policy、[features] multi_agent=false、
                      [mcp_servers.room] command=node args=[lib/room-mcp.mjs] env=CR_*
         → 会话落盘 <CODEX_HOME>/sessions/…；~/.codex 全程只读）
  DSH(Q5): <runDir>/dsh-home = DSH_HOME（dsh 首次启动自动 seed shipped profiles）、
           <runDir>/agents-home = DSH_AGENTS_HOME、<runDir>/agents/dsh-a = 会话 cwd；
           --patch 两个 overlay：llm-pi-ai 的 opencode-go provider（apiKeyEnv 注入）+
           @deepseek-ai/dsh-mcp-client（挂同一份 room-mcp.mjs，env=CR_*）
           凭据：~/.dsh/.credentials.yaml 的 OPENCODE_GO_API_KEY 只读进内存 → 子进程 env，不打印不落盘
房间权威：脚本进程内 HTTP 127.0.0.1:<随机端口>；MCP server 每个 tools/call 转发到这里
```

### 2.3 被测机器事实（Codex 0.134 协议，来自 `codex app-server generate-json-schema`）

- `thread/start` 参数含 `config`（object，`additionalProperties: true`）→ 本次验证了 `config.mcp_servers.*` 每 thread 注入（Q2d–Q2f）。
- `turn/steer` 必填 `threadId` + `expectedTurnId` + `input`；`turn/start` 可 per-turn 覆盖 `approvalPolicy`（本任务 Q4 用 `on-request`）。
- `ClientRequest` 另有 `mcpServer/tool/call{server,threadId,tool}`、`config/read`、`config/value/write`、`config/mcpServer/reload` 等（本任务只用了 `config/read` 与 `mcpServerStatus/list`）。
- MCP `tools/call` 的 params 键 = `["_meta","name","arguments"]`；`_meta` 由 Codex 注入（见 §4.2），**不是**模型给的 arguments。
- 审批类型：`McpServerElicitationRequest`（`serverName`/`threadId`/`turnId`/`mode:"form"`/`_meta`/`message`/`requestedSchema`；response `{action:"accept"|"decline"|"cancel"}`）；`CommandExecutionRequestApproval`（见 §6.1；response `{decision:...}`，`decline` = 拒绝但回合继续，`cancel` = 拒绝并中断回合）。

---

## 3. Q1 原始输出（MCP 工具注入，7/7 PASS）

做法：临时 `CODEX_HOME` 的 `config.toml` 写 `[mcp_servers.room]` → `thread/start` → 一个真回合让模型依次 `room_read` → `room_say`（房间层 marker）→ `thread_say`（线程 marker）。

```toml
# <CODEX_HOME>/config.toml（节选）
sandbox_mode = "read-only"
approval_policy = "never"

[mcp_servers.room]
command = "/Users/jinchao.chen/.local/share/fnm/node-versions/v20.19.6/installation/bin/node"
args = ["…/spike/codex-runtime/lib/room-mcp.mjs"]
env = { CR_MEMBER = "codex-a", CR_AGENT = "codex-q1", CR_RUNTIME = "codex", CR_ROOM_URL = "http://127.0.0.1:55215", CR_MCP_LOG = "…/room-mcp.jsonl" }

[features]
multi_agent = false
```

```console
$ 请求 mcpServerStatus/list
[check] PASS Q1a config.toml 的 [mcp_servers.room] 被 Codex 进程加载（mcpServerStatus/list 有 room 及其工具） :: [{"name":"codex_apps","tools":[201 个内置工具]},{"name":"room","tools":["whoami","thread_say","room_say","room_read","thread_read"]}]

# 真回合（模型按指令依次调 3 个房间工具）
[check] PASS Q1b 真回合里 Codex 会话真的调用了 room_* 工具（mcpToolCall item，server=room） :: tools=["room_read","room_say","thread_say"] statuses=["completed","completed","completed"]
[check] PASS Q1c turn 正常完成（status=completed） :: status=completed agentMsgs=["DONE"]
[check] PASS Q1d MCP server 进程真的收到了 tools/call（身份来自 spawn env：member=codex-a / runtime=codex） :: calls=[{"tool":"room_read","member":"codex-a","runtime":"codex","pid":95226},{"tool":"room_say",…},{"tool":"thread_say",…}]
[check] PASS Q1e 工具体真的执行了：房间层出现 room_say 的 marker、线程里出现 thread_say 的 marker :: {"roomMsg":{"seq":3,"author":"Codex-A"},"threadMsg":{"seq":2,"author":"Codex-A"}}
[check] PASS Q1f 平台前提：本进程 config.toml 已显式关掉原生 multi_agent（features list = false）
[check] PASS Q1g 用户 ~/.codex 全程只读（auth.json/config.toml 指纹前后一致）
```

协议帧原文（`latest-q1-evidence.json.mcpCalls`）：

```json
{"server":"room","tool":"room_say","status":"completed","durationMs":7,
 "arguments":{"text":"Q1-ROOM-wkaczw"},
 "result":{"content":[{"type":"text","text":"{\n  \"ok\": true,\n  \"scope\": \"room\",\n  \"message\": {\n    \"id\": \"m-3\",\n    \"seq\": 3,\n    \"author\": \"Codex-A\",\n    \"text\": \"Q1-ROOM-wkaczw\"…"}]}}
```

MCP server 侧看到的 tools/call params 键 = `["_meta","name","arguments"]`（`_meta` 见 §4.2；不是模型可控的 arguments）。

---

## 4. Q2 原始输出（作用域与身份，10/10 PASS）

### 4.1 MCP 实例作用域（thread 级，不是进程级单例）

一个 app-server、4 个 thread，`room` MCP 实例数时间线（`latest-q2-evidence.json.mcpInstanceTimeline`）：

```json
[{"phase":"P0 initialize 之后","instances":0},
 {"phase":"P1 mcpServerStatus/list 之后","instances":1},
 {"phase":"P2 thread1 start 之后","instances":1},
 {"phase":"P2 thread2 start 之后","instances":2},
 {"phase":"P3 thread1 真回合之后","instances":3},
 {"phase":"P3 thread1 第二回合之后","instances":3},
 {"phase":"P4 thread3（带 config）start 之后","instances":3},
 {"phase":"P4 thread3 真回合之后","instances":5},
 {"phase":"P4 thread4 真回合之后","instances":6}]
```

实际 tools/call 落点（`mcpInstanceToThreads`，pid → threadIds）：**每个收到调用的实例只出现一个 threadId**，不同 thread 不同 pid；同 thread 第二回合仍是同一 pid：

```json
{"95487":{"pid":95487,"tools":["whoami","whoami"],"threadIds":["01a20b52-3945-…"]},   // thread1（两个回合）
 "95491":{"pid":95491,"tools":["whoami"],"threadIds":["01a20b52-398d-…"]},            // thread2
 "95613":{"pid":95613,"tools":["whoami"],"threadIds":["01a20b52-9384-…"]}}            // thread3（per-thread config）
```

- 另有一个只做 `tools/list` 的实例（status/发现用，pid 95320）和若干只 `tools/list` 的 per-thread 发现实例。
- 结论：**Codex 会为会话拉起多组 MCP 实例；tools/call 实例与 thread 观测为 1:1，但总数/pid 不稳定**——平台不能假设「进程级单例」或固定实例数。

```console
[check] PASS Q2a MCP server 是 Codex 进程拉起的独立子进程，身份来自 spawn env（whoami 回报 env 身份与 ppid） :: {"spawnEnv":{"CR_MEMBER":"codex-a","CR_AGENT":"codex-q2","CR_RUNTIME":"codex"},"mcpPid":95487,"mcpPpid":95307,"appServerPid":95307}
[check] PASS Q2b MCP 实例是 thread（会话）作用域：不同 thread 的 tools/call 落在各自专属的 MCP 进程（pid 不同），而 spawn env 身份对两者完全相同 :: {"thread1":{"pid":95487,"env":{…codex-a}},"thread2":{"pid":95491,"env":{…codex-a}}}
[check] PASS Q2c2 同一 thread 的连续两个回合仍落在同一个 MCP 实例（实例按 thread 绑定，不是按 turn 新建） :: {"turn1":{…,"pid":95487},"turn1b":{…,"pid":95487}}
[check] PASS Q2g 不同 app-server/CODEX_HOME 各自拉起自己的 MCP 子进程（pid 不同、ppid 分别是各自的 app-server） :: {"home1":{"mcpPid":95487,…},"home2":{"mcpPid":95792,"mcpPpid":95776,"appServerPid":95776}}
[check] PASS Q2h home1 的 thread 在 home2 的 thread/list 里看不到（会话落盘/列表按 CODEX_HOME 隔离）
```

### 4.2 会话级身份：Codex 注入的 `_meta`（关键发现）

MCP server 侧 `tools/call` 的原始 params（`latest-q2-evidence.json.rawCalls.thread1[0].rawParams`）：

```json
{"_meta":{
   "progressToken":1,
   "x-codex-turn-metadata":{
     "session_id":"01a20b52-3945-7e52-9e2b-b10141171e68",
     "thread_id":"01a20b52-3945-7e52-9e2b-b10141171e68",
     "turn_id":"01a20b52-399c-7f53-b5c3-01b2009a1fc7",
     "sandbox":"seatbelt",
     "turn_started_at_unix_ms":1795486267805,
     "model":"llm-gateway--deepseek-v4.1-flash-1017",
     "user_input_requested_during_turn":true},
   "threadId":"01a20b52-3945-7e52-9e2b-b10141171e68"},
 "name":"whoami","arguments":{}}
```

- `thread1` 与 `thread2` 的 `_meta.threadId` 分别等于各自 thread id（Q2c PASS）。
- `_meta` 是 Codex 运行时注入，**不是**模型可控参数（模型只能给 `arguments`；本 spike 的 MCP server 把两者分字段记录）。
- 这是「同进程多 thread 不串身份」的可靠依据：env 相同（配置级），靠 `_meta.threadId` 区分会话/agent。

### 4.3 `thread/start` 的 per-thread MCP 注入（附加发现）

```console
[check] PASS Q2d thread/start 接受 config 字段（不报错） :: thread3=01a20b52-9384-…
[check] PASS Q2e 带 config 的 thread 能看到并调用 per-thread 注入的 probe MCP（env 身份 = per-thread） :: probeWho={"spawnEnv":{"CR_PROBE_ID":"codex-thread-probe-k1vkj4"},"pid":95614,"ppid":95307}
[check] PASS Q2e2 per-thread config 是「合并」不是「替换」：同一 thread 里 room（进程级 config）仍可见可调用 :: thread3 里 room whoami=…CR_MEMBER:"codex-a"…
[check] PASS Q2f 未挂 config 的 thread4 看不到 probe 工具 → per-thread config 注入不泄漏到同进程其它 thread :: thread4 calls=[] messages=["NO-PROBE-TOOL"]
```

- 注入写法：`thread/start {config:{mcp_servers:{probe:{command,args,env,startup_timeout_sec}}}}`；thread3 的 `probe_whoami` pid=95614、env=`CR_PROBE_ID=codex-thread-probe-*`。
- `config/read` 仍只显示进程级 `mcp_servers=["room"]`（per-thread config 不进全局 config，thread 作用域）。
- 边界观察：注入后进程级 `mcpServerStatus/list` 显示 `["codex_apps","figma","room"]`（多了内置 `figma`）→ **工具面审计必须以会话内模型实际可见工具为准**，不能只看 status。

---

## 5. Q3 原始输出（steer × 进行中的 MCP 工具调用，7/7 PASS）

做法：同一个 thread 两个回合。基线回合不 steer；steer 回合在 `mcpToolCall item/started` 后立刻发 `turn/steer{expectedTurnId}`，要求「别调工具、只回 STEER-<nonce>」。慢工具 = `room_read {delayMs:6000}`（spike 专用参数，模拟慢房间服务）。

```console
## 回合 A（基线，不 steer）
mcpCalls=[{"tool":"room_read","status":"completed","durationMs":6059},{"tool":"room_say","status":"completed","durationMs":6}]
agentMessages=["I'll call the room_read tool with the specified delay first.","TOOL-DONE"]

## 回合 B（steer 在工具调用进行中注入）
room_read item/started at=1795486358601；turn/steer 发出 at=1795486358602（工具开始后 +1ms）；响应={"turnId":"01a20b53-800a-75a1-8f5a-45023eac1edc"}
时间线: mcpToolCall(started=1795486358601, completed=1795486364663) steerUserMessage(started=1795486364667) turnCompleted=1795486368861；工具 durationMs=6058
mcpCalls=[{"tool":"room_read","status":"completed","durationMs":6058}]   ← 原计划的 room_say 没有执行
agentMessages=["I'll run the same sequence: read the room timeline first, then post the message.","STEER-84rv0e"]
本 turn 的 turn/started 次数=1；房间消息数 before=2 after=2

[check] PASS Q3b turn/steer 的 expectedTurnId 与实际进行中的 turn 匹配，返回同一 turnId（不新起回合） :: expected=01a20b53-800a-…, response={"turnId":"01a20b53-800a-…"}, turnStartedCount=1
[check] PASS Q3c steer 发生在 MCP 工具调用**进行中**（room_read item/started 之后、item/completed 之前） :: {"toolStartedAt":1795486358601,"steerSentAt":1795486358602,"toolCompletedAt":1795486364663,"toolDurationMs":6062}
[check] PASS Q3d steer 的输入项在同一回合内出现（steer userMessage item started 在工具调用开始之后、turn/completed 之前） :: {"steerUserMessageAt":1795486364667,"turnCompletedAt":1795486368861,"msAfterToolCompleted":4}
[check] PASS Q3e 模型在同一回合的下一步真的看到了 steer（最终回复是 STEER marker，而不是基线计划的 TOOL-DONE） :: {"messages":["STEER-84rv0e"]}
[check] PASS Q3f steer 后没有再执行原计划的 room_say（工具调用退化），房间层没有 Q3-SHOULD-NOT-APPEAR 消息
[check] PASS Q3g 回合完成状态正常（completed，不是 interrupted） :: status=completed
```

**语义细节（重要）**：steer 在工具调用进行中被接受（+1ms），但 steer 的 `userMessage` item 在工具 **completed 之后 +4ms**（下一步边界）才出现，工具本身照常跑完（item `durationMs=6058`，观测窗口 6062ms） → Codex 的 steer 是「下一步插入」，不是「打断正在跑的工具」。这与 DSH 一致（`docs/validation-agent-process.md` §6.3.1：网关 steer 不重启回合、模型改口；`dsh-agent-loop` `steer → send(input,"next-step")`）。

**差异**：DSH 的 steer 入口是 `AgentHandle.steer()` / 网关 `mode:"steer"`，而 **DSH SDK 通道没有 steer**（回合中 `session/prompt` = `followup` 排队到下一轮，已验）；Codex 入口是 `turn/steer{expectedTurnId}`。平台 adapter 不能把「投递一条 prompt」同时当两个运行时的 steer。

---

## 6. Q4 原始输出（审批两通道，6/6 PASS）

### 6.1 两条请求的原始形状

**MCP 工具调用审批**（`mcpServer/elicitation/request`，即使 `approvalPolicy:"never"` 也会发）：

```json
{"method":"mcpServer/elicitation/request",
 "params":{"threadId":"01a20b53-c801-7b12-9fc2-c7202cd18b4a",
           "turnId":"01a20b53-c831-7413-bea5-77020d95b2e4",
           "serverName":"room","mode":"form",
           "_meta":{"codex_approval_kind":"mcp_tool_call",
                    "persist":["session","always"],
                    "tool_description":"在房间层发一条消息。闸门：…",
                    "tool_params":{"text":"MCP-ACCEPT-h5g1bi"},
                    "tool_params_display":[{"name":"text","value":"MCP-ACCEPT-h5g1bi","display_name":"text"}]},
           "message":"Allow the room MCP server to run tool \"room_say\"?",
           "requestedSchema":{"type":"object","properties":{}}}}
```

**命令执行审批**（`item/commandExecution/requestApproval`；触发：`sandbox=read-only` + `approvalPolicy=on-request` + 模型带 `sandbox_permissions="require_escalated"` + `justification` 重试）：

```json
{"method":"item/commandExecution/requestApproval",
 "params":{"threadId":"01a20b54-0e89-7a40-9630-2323341d3f6b",
           "turnId":"01a20b54-0ec1-75e1-ab5d-08f46efaa307",
           "itemId":"call_00_inl5v9iplmnrjwwt87sgivuu",
           "startedAtMs":1795486394619,
           "reason":"验证命令执行审批",
           "command":"/bin/zsh -lc 'echo CMD-ACCEPT-h5g1bi > …/cmd-accept-h5g1bi.txt'",
           "cwd":"…/ws",
           "commandActions":[{"type":"unknown","command":"…"}],
           "proposedExecpolicyAmendment":["/bin/zsh","-lc","…"],
           "availableDecisions":["accept",{"acceptWithExecpolicyAmendment":{…}},"cancel"]}}
```

### 6.2 回执效果（双向）

```console
## A：MCP 工具 accept
[check] PASS Q4a 客户端接住了 mcpServer/elicitation/request（serverName/threadId/_meta.codex_approval_kind 齐全）
[check] PASS Q4b 回 {action:"accept"} 生效：工具真执行、房间层出现 marker :: {"status":"completed","roomHasMarker":true}

## B：MCP 工具 decline
mcpCall={"tool":"room_say","status":"failed"}；模型侧文本="`room_say` was rejected by the user, so the message was not sent."
[check] PASS Q4c 回 {action:"decline"} 生效：工具 fail-closed（状态失败 / 结果含 rejected），房间层没有 marker :: {"status":"failed","resultText":"","roomHasMarker":false}

## C：命令 accept
[check] PASS Q4d 客户端接住了 item/commandExecution/requestApproval（含 threadId/turnId/itemId/command/cwd/reason/availableDecisions） :: count=1
[check] PASS Q4e 回 {decision:"accept"} 生效：提权命令真执行（exitCode 0、目标文件出现 marker） :: {"status":"completed","exitCode":0,"fileExists":true}

## D：命令 decline
[check] PASS Q4f 回 {decision:"decline"} 生效：提权命令不执行（目标文件不存在、marker 未出现） :: {"approvals":1,"fileExists":false,"commandItem":{"status":"declined","output":""}}
```

补充：`approvalPolicy=untrusted` 下简单 `echo` 直接放行（0 审批请求）——**命令审批不是「所有命令都问」**，确定性触发需要「沙箱会拦的动作 + 模型请求提权」；`sandbox_permissions` 的参数名与 `require_escalated`/`with_additional_permissions` 值来自 Codex 二进制里的工具描述（`probe-approval.mjs` 复跑）。

### 6.3 与 DSH 的统一方案（落到 adapter）

| 平台审批事件（统一） | DSH 来源 | Codex 来源 | 回执映射 |
|---|---|---|---|
| `{runtime:"dsh", agentId, toolName, callId, reason}` | `approval/request {agent,callId,toolName,reason,signal}` | — | `allowed-once` / `rejected` / `cancelled` |
| `{runtime:"codex", agentId:threadId→agent, toolName:"mcp__<server>__<tool>", callId:null, reason:message, detail:{_meta,requestedSchema}}` | — | `mcpServer/elicitation/request` | `{action:"accept"|"decline"|"cancel"}` |
| `{runtime:"codex", agentId:threadId→agent, toolName:"command", callId:itemId, reason, detail:{command,cwd}}` | — | `item/commandExecution/requestApproval` | `{decision:"accept"|"decline"|"cancel"}`；平台只发一次性（不用 acceptForSession/amendment） |

---

## 7. Q5 原始输出（混合房间，6/6 PASS）

做法：房间权威（脚本进程）一份状态、两个成员（`codex-a`/runtime=codex、`dsh-a`/runtime=dsh）；同一条广播渲染两份信封 fan-out；Codex 侧 `turn/start`，DSH 侧 `session/prompt`（真 `dsh --profile sdk` 进程）；两边挂**同一份** `lib/room-mcp.mjs`（下方 pid 均为 MCP 子进程）。

```console
Codex 会话就绪: threadId=01a20b54-6d13-74a0-98c4-e53e168fdf02 (app-server pid=96491)
DSH 会话就绪: sessionId=sg-dsh-a-01 pid=96508 initialize=2199ms（模型 opencode-go/deepseek-v4.1-flash）
Codex 回合完成 status=completed
DSH tool/call=["mcp__room__room_read","mcp__room__room_say"]
房间层最后两条: [{"seq":2,"authorId":"dsh-a","author":"DSH-A","runtime":"dsh","text":"DSH-REPLY-e3r5r1"},
                {"seq":3,"authorId":"codex-a","author":"Codex-A","runtime":"codex","text":"CODEX-REPLY-e3r5r1"}]
[check] PASS Q5a 一条广播 fan-out 给两个运行时：两者收到的 messageIds 相同、各自水位推进到广播 seq :: {"codex":{"messageIds":["m-1"],"watermarkAfter":1},"dsh":{"messageIds":["m-1"],"watermarkAfter":1}}
[check] PASS Q5b 两个运行时都回了：房间层出现 Codex 与 DSH 各自 marker 的 room_say 消息
[check] PASS Q5c 回复能分清谁说的：消息带 authorId + runtime（codex vs dsh），且两者 seq 不同、作者不同
[check] PASS Q5d 两个运行时用的是同一个房间 MCP server 实现（同一 server 文件、同一房间状态），各自 MCP 进程里 room_say 都真的执行了 :: codex MCP 进程 pid=96564；dsh MCP 进程 pid=96563
[check] PASS Q5e 身份不串：Codex 的 MCP 调用身份全是 codex-a/codex，DSH 的全是 dsh-a/dsh；两边 MCP 进程 pid 不同
[check] PASS Q5f 房间时间线顺序成立：广播 seq=1 → 两条回复 seq=2、3（房间状态只有一份，两个运行时写同一份）
```

**结论**：混合房间成立。两个运行时用同一份工具实现与同一份房间状态，回复归属由「成员身份 + runtime + 消息 seq」三层可分辨；两边 MCP 进程各自独立、身份 env 不串。

---

## 8. 平台接入结论

Codex 可以按下面的最小结构接进平台（本任务全部实测）：

1. **一 agent 一 `codex app-server` 进程 + 一 `CODEX_HOME`**（最稳，身份=进程 env；已验证隔离）；
   若要「一进程多 agent」，用 `thread = agent 会话`，**必须**按 `_meta.threadId` 映射 agent（或 `thread/start config` 每 thread 注入不同 env，已验证可行）。
2. **房间工具 = 一份 MCP server**（stdio），Codex 走 `config.toml [mcp_servers.<name>]`（进程级）或 `thread/start config`（每 thread）；DSH 走 `dsh-mcp-client` 插件。同一份实现两个运行时共用（Q5 已证）。
3. **steer 用 `turn/steer{expectedTurnId}`**，语义与 DSH 一致（同回合下一步注入）；DSH 侧走 AgentHandle/gateway，不要用 SDK prompt 冒充。
4. **审批 adapter**：接住 `mcpServer/elicitation/request`（MCP 工具）与 `item/commandExecution/requestApproval`（命令），统一成平台一条审批事件；**必须保底应答**（否则回合挂住），平台只发一次性决定。
5. **接入 checklist（必做）**：
   - `[features] multi_agent = false`（原生委派默认开，已验必须禁）；
   - 审计/关闭内置 `codex_apps`（本机 201 工具）与 `figma` 等额外工具面；
   - MCP server env 注入身份，且工具实现**以 `_meta.threadId` 复核**身份（不要只信 arguments）；
   - MCP 实例数按 thread 增长（不是单例），启动/资源要按「每会话一组 MCP 进程」估算；
   - 用户 `~/.codex` 只读，全部隔离在临时 `CODEX_HOME`。

**一句话判断**：**能——Codex 可以作为第二运行时同等接入平台**（工具注入 / 同回合 steer / 审批回执 / 混合房间四项全部实测打通），但等价性靠 adapter 补齐：工具只能是 MCP（没有 DSH 式同进程插件接缝）、steer 与审批的协议形状不同、且必须显式禁原生 multi_agent 并审计内置 apps 工具面。

---

## 9. 未验证 / 环境限制（不是产品结论）

| 项 | 说明 |
|---|---|
| `item/fileChange/requestApproval` / `item/permissions/requestApproval` / `approvalsReviewer=auto_review` / granular approval | 未触发或未跑；schema 中存在，形状与回执可参考 `codex app-server generate-json-schema` |
| 关闭 `codex_apps` / `figma` 的确定方式 | 只审计到存在与出现时机；`[features] apps=false` 等未验 |
| `mcpServer/tool/call` 客户端直调 | 未跑；协议里有（required `server/threadId/tool`） |
| 每 thread MCP 注入的并发/资源成本、长期稳定性 | 未压测；只验功能与隔离 |
| MCP 侧主动 `elicitation/create`（与 tool-call 审批同为 elicitation 通道） | 未验；本 spike 的 room MCP 无 elicitation 能力 |
| 不回执审批时的超时/挂起行为 | 未实测（所有回合都显式应答）；适配层必须假设「不回执 = 挂住」 |
| Linux/Windows 沙箱下的命令审批形状 | 本机 macOS seatbelt；`cwd/commandActions` 与 sandbox 平台相关 |
| 模型/成本 | 未统计 token；本轮 5 组约 15 个真回合，用量小但未计量 |
| 环境依赖 | 本机 AIS Switch 代理（`127.0.0.1:15721`）、`~/.codex/auth.json`、`~/.dsh` 的 `OPENCODE_GO_API_KEY`；换机器需按 README 前置调整 |

---

## 10. 产物索引

```text
spike/codex-runtime/
├── README.md                    本 spike 的文件/复跑/隔离说明
├── run-all.sh                   五组顺序复跑（退出码 0 = 全 PASS）
├── run-1-mcp-tools.mjs          Q1：MCP 工具注入（7 checks）
├── run-2-identity.mjs           Q2：作用域与身份（10 checks）
├── run-3-steer.mjs              Q3：steer × 工具调用（7 checks）
├── run-4-approval.mjs           Q4：审批两通道（6 checks）
├── run-5-mixed-room.mjs         Q5：混合房间（6 checks）
├── probe-approval.mjs           一次性探针：命令审批触发方式
├── lib/room-mcp.mjs             房间 MCP stdio server（room_read/room_say/thread_say/thread_read/whoami）
├── lib/probe-mcp.mjs            单工具探针 MCP（probe_whoami）
├── lib/room.mjs                 房间权威最小实现（时间线/水位/闸门/信封）
├── lib/authority.mjs            房间权威 HTTP（/tool/call、/state）
├── lib/codex-client.mjs         Codex app-server JSON-RPC 客户端（帧日志 + 审批应答钩子）
├── lib/codex-home.mjs           临时 CODEX_HOME + config.toml 构造
├── lib/log.mjs                  运行日志 / check / 证据读取
├── config.sample.toml           样例：Codex `<CODEX_HOME>/config.toml`（mcp_servers + multi_agent=false）
├── room-mcp.patch.sample.yml    样例：DSH --patch 挂同一份 room MCP 的 dsh-mcp-client overlay
└── logs/                        latest-q<N>-*.log、latest-q<N>-evidence.json、历史日志
```

本文：`docs/validation-codex-runtime.md`
