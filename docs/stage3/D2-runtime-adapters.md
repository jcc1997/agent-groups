# D2 Runtime 层与 4 个 Adapter 技术方案

- 版本：v1.2（D8 目标 + CR-003 增量；2026-12-16 验收通过；v0.3 为 as-built 修订）
- 日期：2026-12-07
- 输入：D1 工程架构总览；ADR-0002/0003；Stage 2 S2 spike 证据（`docs/stage2/spikes/S2-adapter-matrix.md` 等）
- 范围：RuntimePort、进程边界、统一 driver 帧协议、manager、4 个 runtime 的具体设计、能力/降级、错误/恢复、配置、观测
- 不在本篇：MCP 工具 schema 明细（D3）、SQLite schema（D4）
- v0.2 修订：审批/知会是 `room_say` 卡片消息（不经 adapter）；去掉独立 `mcp-server` 子命令（MCP endpoint 内置于 hub）；`thread_say` 合并进 `room_say`。
- **v1.0 / D8 修订（2026-12-14）**：runtime manager 与 4 个 adapter 从 Hub 进程迁移到 Node 进程（ag-node）；Hub 只通过 NodeBroker + WSS 下发 AgentSpec/投递/停止，并接收事件。原 §1 的“hub 进程内 manager”是 D8 前的 as-built。D8 后 agent 进程由 Node 管理，Hub 无 runtime 子进程。详见 [D8](D8-hub-node-execution.md)。
- v0.3 修订（boss 2026-12-09）：**取消 adapter 子进程与 `agent-groups adapter` 子命令**；进程统一为 **hub 进程 + agent 进程** 两类。codex/claude/pi 的协议驱动以 **hub 内 driver goroutine（库代码）** 直接驱动各自的 agent 进程；DSH 仍为 hub 内控制面 + dsh（agent 进程）内插件。新增 §1.1.1 进程边界选型的方案对比与结论（原 v0.2 把“adapter 是独立进程”当成了未披露的前置假设，属设计披露缺口）。
- **v1.2 / CR-003 修订（2026-12-15；2026-12-16 验收通过）**：SECRETARY 是普通 `role=secretary` agent，复用 4 个 runtime、session、Node 放置、skills/prompt；不新增 adapter/服务/协议；Settings → Secretary、onboarding 06、重置会话、runtime 切换新 session 与 Node 放置见 §15。site/currentRoom 是 Hub 状态，不在 runtime/adapter。

> **Stage 5 M9 调整（2026-12-17，M9 已通过 boss 审阅）**：prompt 组装已改为固定 L0（PlatformIntro + CollaborationWorkflow + hardRules）→ 可编辑 Persona（5 内置模板，schema v9）→ skills（6 内置；默认 leader 5、secretary `managing-up`；`task-framing` 替代 `requirement-design`）；旧 `RoleCommon` / `role_*` 注入与 `secretary-duty` 已退役；niuma 不再继承 leader prompt。本文 §15 的 CR-003 `role_secretary` / `secretary-duty` 记录为 2026-12-15 历史设计。当前实现见 [M9 审核包](../stage5/m9-review.md)。
> **M10（2026-12-17，进行中）**：新增内置 skill `project-playbook` 为第 7 个；当前内置 **7** / leader 默认 **6**（除 `review-practice`）、secretary 仍仅 `managing-up`、niuma 无默认、退役 **6**（含旧别名 `boss-communication`）；M9 通过时快照为 6/5（末尾计数为上条 M9 快照）。**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。评测进行中，尚无结果；见 [Stage 5 README](../stage5/README.md) §0.1。

## 1. 总体设计

### 1.1 分层（as-built v0.3；D8 目标见 §1.1.2）

```
agents 上下文（领域）
   └─ RuntimePort（端口）
        └─ runtime manager（internal/runtime，hub 进程内）
             ├─ driver（每 agent 一个 goroutine，hub 内库代码）：codex / claude / pi
             │    └─ 外部 agent 进程：codex app-server / claude / pi
             ├─ DSH 控制面（hub 内 unix socket server）
             │    └─ 外部 agent 进程：dsh（Host + plugins/dsh 插件，插件连回 hub）
             └─ hub 内置 MCP HTTP endpoint /mcp（平台工具面，见 D3）
```

- **命名**：`hub 进程`（本平台）与 `agent 进程`（runtime 本体：dsh Host / codex app-server / claude / pi）。没有第三种进程。
- **RuntimePort**：领域只关心 `spawn/resume/send(steer|followup)/cancel/stop/events`，不关心 runtime 细节。
- **driver**：hub 内的库代码（`internal/runtime/adapters/{codex,claude,pi}`），把统一命令翻译成原生协议、把原生事件翻译成统一事件；每个 agent 一个 driver goroutine，阻塞 I/O 不阻塞 hub 其他部分。
- **MCP 工具面**：4 种 runtime 统一挂 hub 内置的 **共享 HTTP MCP endpoint**（D1 已确认），DSH 插件不再注册平台工具。
- 单二进制：**`hub` / `node join` / `node run` / `version`**；不再有 `adapter` 子命令。Hub 与 Node 共用仓库/二进制，Node 承载 runtime manager。

### 1.1.2 D8 目标：Hub + Node + Agent

D8 后 runtime manager/driver/DSH 控制面全部在 **ag-node** 进程内，Hub 不再 spawn runtime：

```mermaid
graph TD
  HUB["Hub 进程<br/>app/domain/store/Broker"]
  NODE["ag-node 进程<br/>runtime manager + supervisors"]
  D1["driver: DSH 控制面"]
  D2["driver: codex/claude/pi（库 + goroutine）"]
  A1["agent 进程：dsh Host"]
  A2["agent 进程：codex/claude/pi"]
  MCP["Hub MCP /mcp"]
  HUB <-->|WSS| NODE
  NODE --> D1 --> A1
  NODE --> D2 --> A2
  A1 -- MCP URL --> MCP
  A2 -- MCP URL --> MCP
```

- `RuntimePort` 实现位置从 `internal/runtime`（Hub）迁到 ag-node；
- AgentSpec 由 Hub 组合，经 `hub.agent.start` 下发；
- Node 物化 DSH_HOME/CLI 凭据/skills/prompt/workspace，管理 session 和 idle 休眠；
- Hub 只保存 `session_id` 投影，不保存 runtime transcript；
- 当前 as-built：M6.1/M6.2 只完成 Node 注册 + WSS/Broker 连接层，runtime manager 仍在 Hub，M6.3 迁移。

### 1.1.1 进程边界选型（v0.3 新增，原 v0.2 披露缺口）

**约束**

- 本地单用户产品；agent 规模通常为个位数（1 leader + 几个 niuma）；
- 每个 runtime 本体天然是外部进程：dsh Host（Node）、codex app-server、claude、pi —— 平台必须 spawn 并管理它们；
- 进程要求（D8 目标）：**hub + ag-node + agent**；不接受每 agent 额外多一个平台侧进程；
- 必须磨平 4 家协议差异（统一 send/steer/cancel/resume/event），且可测试、可替换。

**候选方案**

| 方案 | 形态 | 每 agent 进程数 | driver 代码位置 |
|---|---|---|---|
| **A（选中）** | hub 内 driver goroutine 直接 spawn/驱动 agent 进程 | 1（agent 进程） | hub 进程内（库 + goroutine） |
| B | 一个共享 adapter manager 进程，管理所有 agent 进程 | 1 + 共享 manager | manager 进程内 |
| C（v0.2 原方案，撤销） | 每 agent 一个 adapter 进程，adapter 再 spawn agent 进程 | 2（adapter + agent） | adapter 进程内 |

**评估**

| 维度 | A | B | C |
|---|---|---|---|
| 进程数（N 个非 DSH agent） | 1+N | 2+N | 1+2N（约翻倍） |
| 额外内存 | 0 | ~15–20MB（共享） | N × ~15–20MB（Go 空载体：S1 实测空闲 13.6MB、当前 hub ~21MB；agent 进程本身通常 60–300MB） |
| 故障隔离 | driver bug/泄漏落在 hub（可 recover/超时/有界读兜底） | manager 崩 = 所有 agent 崩 | 单 agent 隔离 |
| kill/重启粒度 | kill 该 agent 进程 + 重建该 driver goroutine | 重启 manager 影响全部 | 重启该 adapter 进程 |
| hub 代码复杂度 | 增加 3 个 driver 库调用 + per-agent goroutine，减少“spawn 自己 + 帧管道 + pid 管理” | 多一套 hub↔manager IPC + manager 内 per-agent 状态 | 多进程监管/pid/日志，hub 侧仍要 supervisor |
| 调试/运维 | 单一进程日志，无额外 pid | 两个进程日志 | 每 agent 多一个 pid/日志文件 |
| 可替换性 | driver 是库，可被替换；回退 C 只是加进程壳 | 中 | 高（但代价是进程） |

**结论：A**。B 比 A 和 C 都复杂（多一套 IPC + 共享单点故障），不选；C 的隔离收益对“本地单用户、个位数 agent”价值低，代价是进程数近翻倍与运维面扩大，撤销。

**A 的风险与兜底**

- driver 在 hub 进程内，panic 或资源泄漏会影响 hub：每 agent driver 用 recover + 单回合超时 + 有界帧读取兜住；回合一失败就 kill 该 agent 进程、重建 driver、按 session resume；
- hub 最坏情况崩溃：单用户可重启；SQLite 持久化、agent 按 session resume，in-flight 回合标失败；
- **回退条件**：agent 规模明显变大（如 >10）或需要按 runtime 独立升级/资源隔离时，重新评估 C（driver 已是库代码，加进程壳即可，帧协议与 supervisor 语义不变）。

### 1.2 统一 driver 帧协议（manager ↔ driver；进程内 io.Pipe）

- 非 DSH：manager 与 hub 内 driver 之间用下列统一帧（进程内 `io.Pipe`，非网络/非进程间）；driver 再与外部 agent 进程用该 runtime 原生协议（app-server JSON-RPC / stream-json / rpc）通信。
- DSH：manager 与 dsh agent 进程内插件之间用 unix socket JSONL（帧语义与下表一致；D 的 ready/deliver/event 等见 §3.1）。
- 启动：manager 为每 agent 创建 driver（库调用）并 spawn 外部 agent 进程；**不再 spawn `agent-groups adapter` 子进程**。

### 1.2 统一 adapter 进程契约（stdio JSONL）

启动：hub spawn `agent-groups adapter --runtime <rt> --config <agent-config.json>`。

**manager → driver（帧，一行一个 JSON；进程内 io.Pipe / DSH 为 unix socket）**

| type | 字段 | 说明 |
|---|---|---|
| `send` | `requestId, text, mode: followup\|steer, traceparent?` | 投递一条消息 |
| `cancel` | `requestId?, reason?` | 取消当前回合（不结束 agent） |
| `stop` | — | 停止 agent，优雅退出（超时后 SIGKILL） |

**driver → manager（帧，JSONL）**

| type | 字段 | 说明 |
|---|---|---|
| `ready` | `protocol, runtime, sessionId, model, provider, runtimeVersion` | runtime 侧就绪；后续才接受 send |
| `send_result` | `requestId, ok, appliedMode, degraded, error?` | 命令被接受/拒绝（不代表回合完成） |
| `cancel_result` | `requestId?, ok, error?` | 取消结果 |
| `event` | `event, data, traceparent?` | 回合事件（见下） |
| `fatal` | `error` | 不可恢复错误，随后退出（hub 决定重启/标错） |

事件类型：`turn.start`、`text`（data.text）、`turn.end`（data.reason、durationMs）、`status`（runtime 状态/idle/running/error）、`error`（结构化）。

### 1.2.1 能力要求与 events 举例

**不做 capabilities 声明**：followup / steer / resume / cancel 是契约硬要求，所有 adapter 必须实现；不满足即视为不支持该 runtime（不进入 v1），hub 在启动校验/契约测试阶段 fail fast，不做运行时降级。

```json
{"type":"ready","protocol":1,"runtime":"claude","sessionId":"788cce1f-…","model":"haiku","provider":"","runtimeVersion":"2.1.333"}
```

**events**：adapter 在一次回合中持续上报的统一事件流（runtime 不同、事件统一）：

```json
{"type":"event","event":"turn.start","data":{"turn":1}}
{"type":"event","event":"status","data":{"status":"running"}}
{"type":"event","event":"text","data":{"text":"PONG"}}
{"type":"event","event":"turn.end","data":{"reason":{"kind":"completed"},"durationMs":1200}}
{"type":"event","event":"error","data":{"code":"AUTH_REQUIRED","message":"claude not logged in","retryable":false}}
```

注意：**events 不是 boss 看到的 chat 数据流**。chat 数据是房间消息（agent 通过 MCP 工具如 `room_say` 产生），经 rooms → SSE 推给 boss；events 是 runtime 执行流（回合开始/结束、状态、错误），供 hub 更新 agent 状态、标消息投递结果、写运行记录与指标。`text` 事件默认关闭（见 §8，assistant text 不回传）。

**规则**

1. 一个 agent 同一时刻最多一个 active turn；followup 由 adapter 或 hub 排队。
2. `requestId` 幂等：重复 send 不得产生重复回合；重连后按 requestId 去重。
3. `steer` 是契约要求：adapter 返回 `UNSUPPORTED_MODE` 视为契约违约（bug/版本不兼容），hub 报错并标记 agent error；不做静默降级。
4. `traceparent`（W3C）随每帧传播，adapter 为 runtime 调用建子 span。
5. adapter 启动后 60s 内未 ready → hub 判 `READY_TIMEOUT`；崩溃由 manager 退避重启（上限 N 次），超过标 `error` 并向上暴露。
6. 敏感信息（token/密钥）只经环境变量，不进 config/日志。

### 1.3 能力要求（全部必须）

| runtime | followup | steer | resume | cancel | 备注 |
|---|---|---|---|---|---|
| DSH | ✓ | ✓（插件路径） | ✓ | ✓ | steer 通过插件 `agent.steer()` |
| Codex | ✓ | ✓（turn/steer） | ✓（thread/resume） | ✓（turn/interrupt） | app-server 实验性，pin 版本 |
| Claude Code | ✓ | ✓（运行中消息在下一步边界注入） | ✓（--resume） | ✓（kill + resume，best-effort） | 无原生 interrupt 时用 kill |
| Pi | ✓ | ✓ | ✓ | ✓（abort） | 无 session 所有权锁，需 hub 保证旧进程死亡 |

规则：
- 4 项能力全部是硬要求；当前 4 种 runtime 均满足（S2 证据；DSH steer 走插件路径，Stage 4 回归）。
- 不满足的 runtime 不接入 v1；未来要加新 runtime 时回 ADR-0002 重议。
- 运行中 followup 必须排队到下一回合，不得混成 steer。

### 1.4 错误模型

统一错误码（附 `retryable`）：

| code | 场景 | 处理 |
|---|---|---|
| `RUNTIME_NOT_FOUND` | 二进制缺失 | 不自动装；agent 标不可用 + 指引 |
| `RUNTIME_VERSION_UNSUPPORTED` | 版本不在支持范围 | 同上 |
| `AUTH_REQUIRED` | 登录态缺失（Claude/Codex） | 报错 + 指引，不重试 |
| `SPAWN_FAILED` | 进程拉不起来 | 退避重试；超限标 error |
| `READY_TIMEOUT` | 就绪超时 | kill + 重试；超限标 error |
| `BUSY` | 已有 active turn 且不能排队 | 由 hub 排队/报错 |
| `UNSUPPORTED_MODE` | steer 不支持 | 结构化报错，不静默降级 |
| `TURN_FAILED` | 回合失败 | 上报 event:error + turn.end(error)，消息标失败可重试 |
| `DELIVER_TIMEOUT` | 投递无应答 | 不确定态，消息标未知，提示核对 |
| `PROTOCOL_MISMATCH` | 协议版本不匹配 | 拒绝该 agent，要求升级 |
| `PLUGIN_VERSION_MISMATCH` | DSH 插件不兼容 | 自动更新/报错（见 DSH 节） |

## 2. Adapter Manager（internal/runtime）

职责：

- 每个 agent 一个 **supervisor**：状态机（spawning → ready → running/idle → stopping → stopped/crashed）、agent 进程 pid、socket、日志路径、driver goroutine 生命周期；
- spawn：写入 agent config（0600）、创建 driver（DSH 为 socket 客户端）、spawn 外部 agent 进程、等待 ready、记录 protocol/sessionId/runtimeVersion；
- send/steer/cancel/stop：转发命令、匹配 requestId、超时控制、幂等去重；
- 崩溃处理：退避重启（如 1s/2s/4s/…，上限 3–5 次）；超出后 agent 标 `error/stalled`；崩溃前后未完成回合标失败；
- 孤儿回收：hub 启动扫描 `<data>/agents/<id>/` 下 pid/socket，清理死进程；hub 退出有序停止；
- 恢复：hub 重启后按持久化 sessionId + runtime 能力 resume；
- 背压：单 active turn；followup 队列上限（防无限堆积）；工具调用并发上限。

## 3. 4 个 Adapter 设计

### 3.1 DSH（插件控制面 + MCP 工具）

**形态**：hub 进程内 DSH 控制面 + dsh（agent 进程）内的 Node 插件，unix socket JSONL；没有 adapter 进程/子命令；工具走平台 MCP（profile patch 挂）。

**进程与目录**

- 每 agent：`<data>/agents/<id>/` 下 `dsh-home/`（独立 DSH_HOME）、`profile ag`、`host.log`、`host.pid`、`ready.json`；
- hub 监听 `<data>/hub.sock`；插件 hello 带 `agentId + token + protocol` 鉴权。

**握手与回合**

```mermaid
sequenceDiagram
  participant HUB as hub
  participant DSH as dsh Host + plugin
  participant MCP as hub MCP endpoint
  HUB->>DSH: spawn dsh --profile ag（env: DSH_HOME/AG_HUB_SOCKET/AG_AGENT_TOKEN/AG_SESSION_ID/...）
  DSH->>HUB: hello {agentId, token, protocol}
  HUB-->>DSH: hello_result {ok}
  DSH->>HUB: ready {sessionId, resumed}
  HUB-->>DSH: ready_result {ok}
  HUB->>DSH: deliver {requestId, text, mode}
  DSH->>MCP: 工具调用（room_say 等平台工具）
  MCP->>HUB: ToolExecutor
  HUB-->>MCP: result
  DSH-->>HUB: deliver_result {ok, appliedMode}
  DSH-->>HUB: event turn.started / status / turn.finished
```

**关键点**

- 插件是 **Host-only**（DSH 要求 JS）；只做控制面：hello/ready、deliver（`agent.steer/followup`）、事件（turn/status）、session resume；
- 不注册平台工具；平台工具由 profile patch 配置的 **hub HTTP MCP** 提供（`mcp__platform__*`）；DSH 的 HTTP MCP 支持需 Stage 4 验证，必要时用 DSH 专用 stdio→HTTP bridge；
- session resume：`AG_SESSION_ID` + 插件 `ctx.agents.resume()`，失败按配置降级 create；
- 版本：插件 bundle 独立版本；hub 查 `<DSH_HOME>/profiles/<p>/node_modules/<bundle>/package.json` 与 profile bundles；不匹配时 `remove`+`add` 热更新（S1 已验证同 pid 热替换）或重启 Host；
- 权限：`DSH_PERMISSION_MODE` 显式传入，默认不能 danger-full-access（ADR-0008）；
- 错误映射：`DSH_NOT_FOUND` / `PROFILE_INIT_FAILED` / `PLUGIN_INSTALL_FAILED` / `READY_TIMEOUT` / `DSH_EXITED`（带 host.log 尾部，脱敏）。

**风险**：插件薄化后 steer/卡片消息路径要在 Stage 4 真机回归（MVP 插件是全功能版）；DSH 版本次轮改动（profile patch/MCP 加载）需 pin。

### 3.2 Codex（app-server JSON-RPC）

**形态**：hub 内 driver（goroutine）spawn 并驱动外部 `codex app-server`（agent 进程），JSON-RPC over stdio；工具走 MCP（`CODEX_HOME/config.toml [mcp_servers]`）。

**每 agent 环境**

- 独立 `CODEX_HOME=<data>/agents/<id>/codex-home/`；
- 写入 `config.toml`：model/provider、`[mcp_servers.platform]`（`url = "http://127.0.0.1:<port>/mcp"`、`bearer_token_env_var = "AG_AGENT_TOKEN"`）、sandbox/审批策略（native approval 关闭；审批/知会走 `room_say` 卡片消息）；
- 登录态：从用户 `~/.codex/auth.json` **只读复制**到该 CODEX_HOME（0600）；不写用户目录。

**协议流程**

```mermaid
sequenceDiagram
  participant ADP as adapter(codex)
  participant CX as codex app-server
  ADP->>CX: initialize
  ADP->>CX: thread/start {model, cwd, config}
  ADP-->>HUB: ready {sessionId=threadId}
  HUB->>ADP: send {mode}
  ADP->>CX: turn/start {input}
  CX-->>ADP: notifications（item/completed agent_message、turn/started/completed、mcpToolCall）
  ADP-->>HUB: event turn.start/text/turn.end
  Note over ADP,CX: steer → turn/steer {expectedTurnId}；cancel → turn/interrupt
  ADP->>CX: thread/resume {threadId}（恢复）
```

**关键点**

- `turn/steer` 同回合注入、`turn/interrupt`、跨进程 `thread/resume` 均已 S2 实测；
- MCP 工具调用以 `mcpToolCall` 事件可见，工具结果由 MCP server 返回给 Codex；
- 版本：app-server 为 experimental，pin `codex-cli 0.134.0`；启动检测版本，超出支持范围报 `RUNTIME_VERSION_UNSUPPORTED`；
- 错误：JSON-RPC error → 统一错误码；进程退出→`DSH_EXITED` 类处理（`RUNTIME_EXITED`）。

**风险**：app-server 协议可能变化（pin + 契约测试）；独立 CODEX_HOME 的 auth 复制策略需评审（隐私/刷新）。

### 3.3 Claude Code（stream-json）

**形态**：hub 内 driver（goroutine）spawn 并驱动外部 `claude -p --input-format stream-json --output-format stream-json --verbose`（agent 进程）；工具走 MCP（`--mcp-config`）。

**关键参数**

```
claude -p --input-format stream-json --output-format stream-json --verbose \
  --model <model> --permission-mode <mode> \
  --mcp-config <agent-dir>/mcp.json --strict-mcp-config \
  [--resume <sessionId>] [--tools ...]
```

**输入/输出**

- 输入：`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"..."}]}}`；
- 输出事件：`system/init(session_id)`、`assistant(content: text|tool_use)`、`user(tool_result)`、`result(subtype/usage)`；
- `result` 视为回合结束。

**steer / followup / cancel / resume（均已 S2 实测）**

- 回合运行中写入 user message → 在**下一步边界注入当前回合**（steer；工具不打断）；
- 回合运行中 `mode=followup` → adapter 排队，当前回合 `result` 后作为**独立下一回合**写入；
- idle 的 steer → 按 followup 起新回合（平台层不应在 idle 要求 steer）；
- `cancel`：优先发 control interrupt（如可用），否则 kill CLI + 下一回合 `--resume`（best-effort）；
- `resume`：持久化 session_id，重启用 `--resume <id>`；CLI 意外退出时按 transcript 兜底。
- 注意：steer 若晚于 CLI 已发出 `result` 才到达，会退化为新回合，adapter 需补隐式回合事件（S2 已验证）。

**工具/审批/权限**

- 平台工具经 `--mcp-config` 注入：`{"mcpServers":{"platform":{"type":"http","url":"http://127.0.0.1:<port>/mcp","headers":{"Authorization":"Bearer ${AG_AGENT_TOKEN}"}}}}`，`--strict-mcp-config` 只认平台 MCP；
- 审批/知会走 `room_say` 卡片消息（D3 §2.4），不经过 adapter；
- `--permission-mode` 显式配置（默认不用 bypassPermissions）。

**风险**：Claude CLI flags 随版本变化（pin 2.1.333 + 启动自检）；`--tools` 与 MCP 组合需 Stage 4 全量验证。

### 3.4 Pi（`--mode rpc`）

**形态**：hub 内 driver（goroutine）spawn 并驱动外部 `pi --mode rpc`（agent 进程）；工具走 MCP（agent 目录 `mcp.json`）。

**每 agent 环境**

- `PI_CODING_AGENT_DIR=<data>/agents/<id>/pi-agent/`（隔离 `~/.pi`）；
- 写入 `mcp.json`：`platform`（`--url http://127.0.0.1:<port>/mcp --bearer-token-env-var AG_AGENT_TOKEN`）；
- 安装：本地 npm `@earendil-works/pi-coding-agent@1.6.0`（随产品分发或首次安装，pin 版本）。

**RPC**

- 命令：`prompt` / `steer` / `abort` / `get_state` / `get_entries`；
- 事件：`agent_start` / `agent_end` / 回合消息事件（以纯文本/工具事件归一化）；
- resume：`--session-id` / `--session <file>`；**pi 无 session 所有权锁**，hub 必须保证旧进程已死再 resume。

**关键点**

- steer/cancel/resume 全部 S2 实测（16/16）；
- 工具名 `mcp__platform__<tool>`；
- 审批/知会走 `room_say` 卡片消息；pi 原生无权限系统，extension gate 在 Stage 4 再评估是否保留；
- 版本 pin 1.6.0；启动检测版本。

**风险**：pi 升级会改 RPC 帧格式（pin + 契约测试）；无所有权锁的恢复竞态。

## 4. 配置（hub → adapter）

`<data>/agents/<id>/adapter-config.json`（0600，一次写入、幂等）：

```json
{
  "agentId": "ag_xxx",
  "runtime": "codex",
  "model": "gpt-5.6-luna",
  "provider": "custom",
  "cwd": "/abs/agent/work",
  "sessionId": "thread-or-null",
  "permissionMode": "workspace-write",
  "mcp": {
    "url": "http://127.0.0.1:18080/mcp",
    "tokenEnv": "AG_AGENT_TOKEN"
  },
  "limits": { "turnIdleTimeoutMs": 1800000, "followupQueueMax": 20 }
}
```

- 凭据只从进程环境读取（`OPENCODE_GO_API_KEY` / 用户登录态），不写 config；
- adapter 不修改用户家目录（Codex/Claude/Pi 均为每 agent 独立目录）。

## 5. 失败恢复矩阵

| 故障 | 行为 |
|---|---|
| hub 崩溃 | 重启后清理孤儿、respawn adapter/DSH Host、按 sessionId resume；未完成投递标失败 |
| adapter 崩溃 | manager 退避重启（上限 N）；重启后 resume；在途回合标 `TURN_FAILED` |
| runtime 进程崩溃 | adapter 标 `error/stalled`，上报 hub；是否自动重启由策略决定（默认退避重启，超限标 error） |
| MCP endpoint 不可用（hub 重启中） | 工具调用返回结构化错误并重试；不阻塞回合结束；hub 恢复后自愈 |
| DSH 插件断开 | 重连（退避）；断线期间投递排队；超过阈值标 stalled |
| DB 锁/写失败 | 写操作报错并保留本地状态，不丢编辑（沿用 Stage 1 异常规则） |

## 6. 观测与安全

- spans：`runtime.spawn`、`runtime.ready`、`runtime.send`、`runtime.turn`、`runtime.cancel`、`tool.call`（D3）；
- attributes：runtime、agentId、model、provider、error.code；
- metrics：ready 延迟、回合耗时、失败/取消率、重启次数、followup 队列长度；
- 日志：adapter 日志按 agent 分文件、脱敏 token/密钥；`trace_id` 关联；
- 安全：共享 MCP endpoint 按每 agent token 鉴权（只监听 127.0.0.1）；token 经 env 注入 runtime；子进程 env 白名单；数据目录 0700，config/log 0600。

## 7. 版本与兼容

| runtime | 本轮 pin | 检测 | 兼容策略 |
|---|---|---|---|
| DSH | 0.2.2-rc.5 | `dsh --version` | 超出范围拒绝启动，提示 |
| Codex | codex-cli 0.134.0 | `codex --version` | app-server 实验性，契约测试 + pin |
| Claude Code | 2.1.333 | `claude --version` | flags 自检（启动 probe） |
| Pi | 1.6.0 | `pi --version` | RPC 契约测试 + pin |
| adapter 协议 | v1 | ready.protocol | 不匹配拒绝该 agent |

## 8. 关于 assistant text

- **是什么**：模型在回合中输出的自然语言正文（assistant message），不是通过平台工具发送到房间的消息。
- 产品语义：boss 在房间里看到的是 agent 通过 `room_say` 等工具产生的消息；assistant text 是执行过程的中间产物。
- 默认处理：**不回传**（不进入统一事件、不落房间）；需要排障时可由显式开关把 `text` 事件写入运行记录。
- 例外：如果以后要做"直聊直接显示 leader 原话"，才需要把 assistant text 作为正式事件回传；当前不做。

### 8.1 风险：agent 只回 assistant text、不调 room_say

**会发生**：assistant text 是模型最自然的输出方式，弱模型/新 agent/长上下文时可能直接"回答"而不调用 `room_say`，导致 boss 看不到回复。

**为什么不能靠 expectReply 猜**：boss 发的消息也可能确实不需要回复；平台用投递来源猜"是否该回复"不可靠（上一版用 `expectReply` 已被否决）。**平台不猜**，改为让 agent 显式声明。

**判据（按回合）**：回合结束检查两件事：

1. 本回合是否产生了 **boss 可见的 outbound 消息**（`room_say`，含线程消息与审批/知会卡；验收卡等）；
2. 是否调用了 **`no_reply(reason)`** 工具（显式声明"已读到，无需回复"）。

| 情况 | 处理 |
|---|---|
| 有可见消息 | 回合完成；此后 assistant text 一律忽略 |
| 无可见消息，但有 `no_reply` | 标"已读无需回复"，完成，不提醒 |
| 无可见消息，也没有 `no_reply` | 进入提醒流程（最多一次） |

`no_reply` 是平台工具面的一部分（D3 定义 schema）；agent 在确实无需回复时调用它，平台据此不再提醒、boss 也不会看到"未回复"提示。

补充语义：
- `no_reply` **只对当前回合有效**；下一次投递需要重新判断（该回就回、不回就再调一次 no_reply）。
- 同一回合里既有可见消息又调了 `no_reply` → **以可见消息为准**（no_reply 视为冗余，忽略）。
- `no_reply` 的 reason 记入审计/运行记录，boss 侧不弹提示（最多在运行记录里可查）。

**提醒流程（最多一次，防悖论/防循环）**：

1. 平台给 agent 发一条**系统提醒**（不进房间、boss 不可见）："你刚才没有向房间发送可见消息。需要回复请用 `room_say`；如果确实无需回复，请调用 `no_reply(reason)`；平台只提醒这一次。"
2. 提醒后：仍未产生可见消息且未调 `no_reply` → 标 `deliveredNoReply`，agent 状态置"未回复"，boss 看到状态并可手动重试；**不再自动提醒**。
3. 冷却窗：同一 agent 的提醒最多 N 分钟一次，避免连续投递刷提醒、刷模型成本。
4. 悖论关闭：提醒只发一次 + 明确给出 `no_reply` 退出通道；agent 第二次即使仍只输出 assistant text 也不会再被提醒。

**其他规则**：

- 提示词硬约束：系统提示 + 投递信封写"回复必须通过 `room_say`；assistant text 不会送达 boss；无需回复时调用 `no_reply`"；工具描述同样写清。
- **不做平台兜底转消息**（见 §8.2），平台不替 agent 说话。
- **候选（不采用）**：完全不做提醒，仅标"未回复" + boss 手动重试——更安静，但 boss 需要自己发现；如果不想加 `no_reply` 工具，就退回这个方案。
- **验收用例**：Stage 4 用弱模型构造三类回合——只输出 assistant text、有 room_say、调用 no_reply——验证提醒只发一次、no_reply 后不提醒、提醒后仍无消息时状态/重试链路；4 种 runtime 都要覆盖。

### 8.2 已否决：平台把 assistant text 兜底发房间（不做）

- 技术上可行（adapter 回传 finalText，hub 替 agent 发一条消息），但**产品上不对，已否决**：
  1. 平台伪造 agent 消息，违背"平台提供工具、agent 决定怎么表达"的产品原则；
  2. assistant text 常含内部推理/工具旁白，直接发房间会把不该暴露的过程给 boss（MVP 失败模式已有"不该暴露的暴露了"）；
  3. 房间/线程归属、重复消息、会议/验收语义都会乱，且 boss 无法区分 agent 真发言与平台补发；
  4. 会掩盖"模型不按工具约定回复"的问题，让问题静默化。
- **替代做法**：按 §8.1 的检测 + 状态 + 重试——回合结束没有 outbound 房间消息 → 标 `deliveredNoReply`/stalled，boss 看到"未回复"并重试；平台不替 agent 说话。
- 结论：不做平台兜底；assistant text 永远不转成 chat 消息。

## 9. 风险 / 评审记录

0. **进程边界无隔离（v0.3 决策的代价）**：driver 在 hub 进程内，driver 的 panic/泄漏/阻塞会影响 hub；用 per-agent recover + 单回合超时 + 有界帧读取 + kill agent 进程兜底；若 agent 规模变大或需要按 runtime 独立升级/资源隔离，按 §1.1.1 回退到独立 adapter 进程。
1. **DSH 插件薄化**：从 MVP 全功能插件改为“控制面插件”，steer/卡片消息路径需 Stage 4 真机回归（MVP 有全功能版可对照）。
2. **Codex 每 agent CODEX_HOME 的 auth 复制**：只读复制用户 auth 的策略（隐私、过期刷新）需要确认。
3. **Claude interrupt 通道**：优先 control interrupt，失败 fallback kill+resume；需在 Stage 4 验证。
4. **Pi 无 session 所有权锁**：hub 侧的恢复顺序约束。
5. ~~每 agent 一个 MCP 进程~~ **已定（2026-12-07）**：改为共享 HTTP MCP endpoint（hub 内置，按 agent token 鉴权），无每 agent MCP 进程；DSH HTTP MCP 支持 Stage 4 验证。
6. ~~统一事件里的 text~~ **已定（2026-12-07）**：默认**不回传 assistant text**（模型自然语言正文）；产品的房间消息以 agent 调用平台工具（room_say 等）产生的消息为准。assistant text 仅作为可选调试/运行记录事件，默认关闭。
7. ~~capabilities 声明~~ **已定（2026-12-07，boss）**：取消 capabilities——followup/steer/resume/cancel 为契约硬要求，所有 adapter 必须实现；不做运行时能力声明/降级。

## 10. ADR / D1 映射

| 来源 | D2 落点 |
|---|---|
| ADR-0002 4 runtime/契约/能力 | §1.2 契约、§1.3 能力矩阵、§3 各 adapter |
| ADR-0003 传输 + 进程边界 | §1.1 as-built 两类进程、§1.1.1 进程边界选型、§1.1.2 D8 目标、§1.2 帧契约、§3 各 adapter |
| ADR-0008 token-only | §4 配置、§6 socket/MCP token、权限模式 |
| D1 §5 进程模型 | §1.1、§3 进程与目录 |
| D1 §9 工具面统一 MCP | §3 各 adapter 的 MCP 挂载方式 |

## 11. As-built 增补（Stage 4 整改，2026-12-10）

- **AgentSpec（additive）**：`Role/LeaderID/RoleTemplate/ProjectID/MaxNiuma/WorktreePath/Branch/SystemPrompt/Skills/SkillMode/Guidance/TurnTimeoutMs/FollowupQueueMax`；`SystemPrompt` 由 app 组合（角色 guidance + prompt + 技能文本 + D3 §2.6 信封 + D2 §8.1 硬约束），runtime 只注入：
  - DSH：`$DSH_HOME/AGENTS.md`（marker-owned、resume 幂等）；
  - Claude/Pi：`--append-system-prompt`；Codex：thread/resume `developerInstructions`；
  - 原生 skill 发现：2026-12-14 起 DSH 原生（物化到 `<dshHome>/skills`），其他 runtime 暂由 app 组合注入。
- **worktree/cwd**：`WorktreePath` 由 workspace 域创建后传入；runtime 校验存在（不存在 → INVALID_ARGUMENT），从不自行创建/clone；cwd = worktree。
- **可靠性**：requestId 有界去重（last 256，重发不产生第二个回合）；DSH 断线投递队列（bounded 32，超限 BUSY，重连 30s 内恢复，超时 DELIVER_TIMEOUT+stalled）；`stop` 用 ctx 取消（进程内 driver），不单独发 stop 帧；runtimeVersion 记录并随事件上报；DSH 版本 minor 不匹配 fail-fast（`RUNTIME_VERSION_UNSUPPORTED`）。
- **观测**：driver 日志 `<data>/logs/adapter-<agentId>.log`，DSH Host 日志 `<data>/logs/dsh-<agentId>.log`（agentDir 保留 pid/ready/prompt）；`runtime.send` span hook（`ManagerDeps.Tracer`，由 hub 注入 OTel）；driver/DSH 帧与事件携带 traceparent；事件带 `SessionID/RuntimeVersion/TurnID`。
- **Prompt artifacts**：`<agentDir>/prompt/{system.md,skills.json,meta.json}` 0600；绝不写入 adapter-config.json 之外的敏感位置。

## 12. Skills v2 / 热更 As-built（2026-12-12）

- **仓库来源**：prompt 中的 `### <中文 name>` + Markdown body 来自 DB `skills`（app 在 `effectiveConfigFor` 中 hydrate），不再从内置 embed 直接取；
- **选择语义**：leader 与 niuma 的 `skills` 各自独立，`EffectiveNiuma` 只继承 leader 的非 skill 字段；删除/停用 id 在 hydration 时跳过；
- **热更路径**：app 对运行中的 niuma 先 `Stop` 再 `Spawn`（同 agent id、保留 `session_id`），由 runtime 用新 `AgentSpec` 重写 prompt artifacts，用户不需要手动重启；停止/启动失败只返回 warning，配置已保存；
- **Prompt 渲染时机**：`supervisor.start` 同步渲染（所有 runtime 含 fake），而不是在 driver/DSH `runOnce` 内；渲染失败使 `Spawn` 失败，避免旧 prompt 残留；
- **DSH 清理**：runtime 从 dsh 切到其它 runtime 或 prompt 为空时，删除 marker-owned `<dshHome>/AGENTS.md`；外部文件不覆盖；
- 新增 runtime 测试：`reload_test.go` 覆盖 fake/DSH/Codex driver 的 Stop→Spawn 重写与清空场景。

## 13. DSH 本机配置继承 As-built（2026-12-13）

- 每个 agent 仍使用独立 `<data>/agents/<id>/dsh-home`，不共享用户 `~/.dsh` 的 session/cache/profile；
- hub 启动时读取本机 DSH 配置（`AG_DSH_HOST_HOME` → `DSH_HOME` → `~/.dsh`，profile 默认 `web`，可用 `AG_DSH_PROFILE` 覆盖）的 `agent-default-model`，得到默认 model/provider；
- `GET /meta` 暴露 `dshDefaults{model,provider,profile,source,credentialsAvailable}`（绝不含密钥）；
- DSH `StartAgent` 在 agent 未显式配置 model/provider 时回退到本机默认值；setup 会预填；
- runtime 在启动前把本机 `.credentials.yaml` 复制到 per-agent `dsh-home/.credentials.yaml`（0600）；数据目录 `agents/` 已被 `.gitignore` 排除，密钥不进 config/log、不写日志。

## 14. 四层提示词与 Skills hybrid As-built（2026-12-14）

- 提示词：平台介绍（产品固定）→ 角色通用职责（leader/niuma，全局可配）→ Agent 专属 prompt → Skills（native 或 prompt）→ 固定硬规则；
- config.toml `[prompts] role_leader / role_niuma`；空值回退内置通用职责；平台介绍不可配；
- `FinalInstructionsWith(eff, overrides, skillMode)`：native 模式不把 skill 正文折进 prompt；prompt 模式保留 skills 块；
- `GET /meta.promptDefaults` 返回 `platformIntro/roleLeader/roleNiuma`；
- DSH：启动前把已选 skill 物化到 `<dshHome>/skills/<id>/SKILL.md`，由 `skill-filesystem`/`tool-skill` 原生发现；Claude/Codex/Pi 暂走 prompt fallback；
- 角色模板已从提示词层删除；旧 `roleTemplate` 兼容读取但不参与组合。
- 详见 [`prompt-skill-refactor.md`](../stage4/remediation/prompt-skill-refactor.md)。

- 提示词/技能生命周期与配置盘点：[`stage4/remediation/prompt-skill-lifecycle.md`](../stage4/remediation/prompt-skill-lifecycle.md)


## D8 修订：AgentSpec / Session / Skill 执行位置（2026-12-14）

- `AgentSpec` 由 Hub 组合（prompt/skills/runtime/model），通过 WSS 下发 Node；
- Node 负责：
  - spawn/resume runtime 进程；
  - DSH_HOME、CLI 凭据、MCP 注入；
  - native skills 物化；
  - workspace cwd（默认 `~/.agent-groups-workspace/<agent-id>`）；
  - session 本地持久化与 `lastAppliedSeq`；
- Agent 进程可 idle 休眠，消息到达用同一 session id resume；
- Hub 不读取 Node 文件；不保存 runtime transcript；
- 失败/重连/reconcile：见 D8 §6/§7。

## 15. CR-003 增量：SECRETARY 作为普通 runtime agent（2026-12-15；2026-12-16 验收通过）

> 上游：[CR-003](../changes/CR-003-secretary-role.md)、[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)。**不新增 runtime、adapter 协议、进程或服务**；SECRETARY 走与 leader/niuma 完全相同的 Node runtime 链路。

### 15.1 形态与 AgentSpec

- SECRETARY 是 `agents` 表的一行：`role=secretary`、全局唯一 id（slug）、`leader_id` 为空；有自己的 runtime/model/provider/session/token/配置。
- `AgentSpec` 增加/使用 `Role=secretary`（非 leader、非 niuma）；没有 niuma/leader 待办/验收职责；不进入 Agents 普通列表。
- 提示词组合沿用四层，但角色通用职责用 **`role_secretary`**（`config.toml [prompts] role_secretary`；`GET /meta.promptDefaults` 增加 `roleSecretary`）：
  `平台介绍 → role_secretary → SECRETARY 专属 system prompt → 选中的 skills（默认 secretary-duty）→ 平台 hard rules`。
- `secretary-duty` 是平台 skill 种子（`skills` 表 `created_by_kind=platform`，enabled）；Settings → Secretary 的 skills 列表与 leader 一样从共享仓库选择，**默认选中 `secretary-duty`**。为避免 leader/niuma 默认继承错误，该 skill 的默认选中是 secretary 专属逻辑（创建 secretary 时默认选中；不改变 leader/niuma 的默认集合）。
- skills 物化与四 runtime 路径与 D2 §14 相同；无新增 adapter 能力/协议字段。

### 15.2 Settings 与生命周期（runtime 侧）

| 设置 | 行为 |
|---|---|
| runtime / model / provider | 走既有 agent 配置保存/审计；修改模型等下次启动/下次回合生效（按现有 agent 配置语义）；runtime 切换需要重启，**旧 session 不能跨 runtime resume**，UI 提示将开启新 session |
| system prompt / skills | 存 agent 配置；下一次运行生效；无额外 hard gate（规则在 prompt/skills） |
| 启动 / 停止 / 重启 | 走既有 agent 状态机与 Node 启动路径（M6 后由 Node 执行）；不可删除 |
| 重置会话 | 新 session id；**不清** `knowledge/agents/<secretaryId>/` / `knowledge/boss/` / 项目知识；清空后下一次投递按新 session 启动 |
| 状态 | 复用 agent 状态（running/idle/sleeping/stopped/error 投影），不新增“away/外派”状态 |
| Node 选择 | M6 完成后按 placement 规则：创建时选 Node（默认本地/自动），启动后锁定；运行、休眠、resume 都在该 Node |

- onboarding 06 创建 secretary 时：校验 runtime/model（从已就绪 Node/runtime 中选，预选默认）→ 写入 agent + 配置 + token → 建 boss room / membership（app 编排，不属 runtime）→ 启动（或按现有创建语义）。
- 既有实例一次性创建入口复用同一创建用例；不会创建第二个 secretary。
- 生命周期与普通 agent 相同：created → starting → idle/running/stalled/stopped/error；空闲可 idle 休眠，消息/@/会议唤醒；Node/Hub 重启按 session id resume（D8）。
- SECRETARY 的“会话重置”与“runtime 切换开启新 session”是两件事；两者都不删除文件知识。

### 15.3 投递、site 与 Node 边界

- **site/currentRoom 是 Hub 控制面状态**（D4 `agent_sites`），不属于 runtime/adapter/Node，也不写入 AgentSpec。
- delivery 的选批在 Hub：只有 `agent_sites.current_room_id` 对应 room 的消息会被实时投递；其他 room 为 backlog；site 变化后 Hub 重算并投递当前 site 的 backlog。
- Node 只收到“给某 agent 的 delivery”（文本/模式/session 信息），按 M6 的 `hub.agent.deliver` 执行；Node 不判断 room 成员关系、不感知 room kind/site。
- 秘书随 boss 移动（`secretary.currentRoomId == boss.currentRoomId`）在 Hub 事务内完成；Node 不需要“跟随”逻辑。
- SECRETARY 被派出到 `room_read`/`room_say` 某个 leader room 时，只是工具调用，不改变 site，也不改变 Node 上运行位置。
- Boss 没有 runtime；boss site 只用于 presence、secretary 跟随、强制召回与 UI。

### 15.4 身份与工具

- SECRETARY 使用自己的 agent token（与其它 agent 相同签发/哈希/轮换/撤销机制）；**不持有、不冒用 boss token**。MCP 工具调用按 token 绑定 agentId，authorKind=secretary。
- 工具面与 boss 管理能力对齐（D3 §13.4）；adapter 不感知角色差异，工具权限在 Hub `ToolExecutor` 判定。
- 强制召回、会议出入场、site 切换等均由 Hub 应用服务执行；runtime 只负责工具调用/回合。
- 无“秘书专用”runtime 或“秘书专用”MCP endpoint。

### 15.5 风险 / M7 实施落定项

1. `role_secretary` / `secretary-duty` 的默认选择与共享 `skills` 仓库的 `default_selected` 语义需在 M7 落定（建议 secretary 专属默认，不改 leader/niuma 默认集合）。
2. 切换 runtime 时的 session 提示与 UI 等待重启状态要覆盖（与普通 agent 的 runtime 切换一致）。
3. SECRETARY 在 Node 上休眠/唤醒复用 M6 session resume；真实 4 runtime 的 resume 仍按 D8/S5 证据与手工 smoke。
4. 与 D2 §11/§14 as-built 的 `roleTemplate` / prompt 组合相比，只新增 `role_secretary` 一层；不改已有 leader/niuma 组合。
