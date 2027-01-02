# 会话压缩（compact）

compact 只压缩 Agent 当前的 runtime 会话上下文：不动 task / issue / room / 知识 / 白板等平台事实源，也不改 session 持久化格式。失败保留原 session，**不自动重试**，也不会自动改成 `reset_session`；runtime 不支持时明确返回 `unsupported`，不假装成功。

## 三种发起方式

| 谁发起 | 调用 | 目标 |
|---|---|---|
| CoS | `agent_compact` `{agentId}` | 某个 Leader（只能对 Leader，不能是 CoS/Niuma） |
| Leader | `worker_compact` `{agentId}` | 自己名下的 Niuma |
| 任意 Agent | `agent_request_compact`（无参） | 自己（只能对自己发起） |
| Boss | 在 CoS Chat 发 `/compact`（整条输入 trim 后恰好等于 `/compact`） | CoS |

- 三个工具都**立刻返回当前 intent 状态**，不等压缩完成（codex 压缩可能要几分钟）；越权/跨级返回 `FORBIDDEN` + hint。
- Boss 的 `/compact` 是命令：不落普通消息、不进投递队列；`/compact now`、`/compactx` 等仍是普通消息。CoS Chat 会给出系统回执，以及完成/失败反馈（失败含原因）。
- `/` 留给 `/compact` 这类命令；skill 用 `$` 触发（例如 `$grill-requirements`），普通文本里的 `$` 不触发。

## 状态含义（compact intent）

状态机：`requested` → `queued` → `running` → `done` | `failed`。

| state | 含义 |
|---|---|
| `requested` | 刚登记（随后立即进入 `queued` 或 `running`） |
| `queued` | 目标正忙（running/starting/stalled/error…），等它下一次 `idle` 时自动执行，不打断当前回合 |
| `running` | 正在压缩；期间新到的消息保持按序排队，压缩结束后再投递 |
| `done` | 已完成 |
| `failed` | 失败；`reason` 给出脱敏原因（`unsupported` 表示当前 runtime 不支持 compact）；清掉 queued 意图，不自动重试 |

## 怎么查看

- `worker_list` / `agent_get` 的 agent 视图带 additive 字段 `compactState` / `compactAt` / `compactReason`（没有 intent 时不输出）。
- 完成/失败给发起者一条 `agent.compact` durable notice；Boss 在 CoS Chat 看到系统消息反馈。
- 相关 audit：`agent.compact_requested` / `agent.compact_queued` / `agent.compact_running` / `agent.compact_done` / `agent.compact_failed`；Boss 命令另记 `agent.compact_command`。

## 支持矩阵

「接通」指 `internal/runtime/supervisor.go` 的 `compact()`（:865）有该 runtime 的分支、adapter（或 DSH plugin）能把 `compact` 走到底并回 `CompactResult`；没接通的一律明确返回 `unsupported`（intent 进入 `failed`，reason=`unsupported`），不假装成功。

| runtime | 当前状态 | 结论与依据 |
|---|---|---|
| **codex** | 已接通 | 原生可：`thread/compact/start` + `thread/compacted`，adapter `handleCompact`（`internal/runtime/adapters/codex/codex.go:1115`），`supervisor.compact()` 的 `codex` 分支；in-process 与 node 模式（`hub.agent.compact` 控制帧）都支持 |
| **opencode** | 已接通 | 原生可：opencode v2.6.0 `POST /api/session/{sessionID}/compact` → SSE `session.compaction.ended/failed`（`GET /api/experimental/session/{id}/context/usage` 的 `compacted/compactionCount` 可证）；adapter `handleCompact`（`internal/runtime/adapters/opencode/opencode.go`），`supervisor.compact()` 的 `opencode` 分支；in-process 与 node 模式（`hub.agent.compact` 控制帧）都支持；真实 v2.6.0 测试 `OPENCODE_REAL_TEST=1`（`compacted=true compactionCount=1`） |
| **claude** | 未接通（返回 `unsupported`） | 原生可：Claude Agent SDK 文档「Commands in Agent SDK sessions → Compact history with /compact」——把 `/compact` 作为用户消息发给 `-p --input-format stream-json` 会话即可压缩，完成时收到 `system/compact_boundary`（`compact_metadata.trigger/pre_tokens/post_tokens`）；Claude Code 2.1.358 实测：`/compact` → `system/status{status:"compacting"}` → `system/status{compact_result:"success"}` + `compact_boundary`（`pre_tokens` 17731 → `post_tokens` 7942），压缩后下一轮仍答出之前上下文；`claude --help` 没有 compact 子命令 |
| **pi** | 未接通（返回 `unsupported`） | 原生可：pi 1.6.0 RPC（`pi --mode rpc`）有 `{"type":"compact"}` 命令（安装包 `docs/rpc-commands.md` 的「Compaction → compact」），返回 `{type:"response", command:"compact", success, data:{summary, firstKeptEntryId, tokensBefore, estimatedTokensAfter, usage}}`，事件 `compaction_start`/`compaction_end`；实测 1.6.0：`tokensBefore` 10399 → `estimatedTokensAfter` 9833，压缩后下一轮仍答出之前上下文；`pi --help` 没有 compact 选项/子命令 |
| **dsh** | 未接通（返回 `unsupported`） | 原生可（DSH 侧）：`@deepseek-ai/dsh-compaction` 的 `CompactionEngine.compactNow(agent, signal, sourceCommandId?)`（`dsh-compaction/src/index.ts:162`），用户面 `/compact` 由 `@deepseek-ai/dsh-command-compact` 注册（`dsh-command-compact/src/index.ts`）；AG 的 `ag` profile（`@deepseek-ai/dsh-base`）默认挂载 `commands` / `compaction-basic` / `command-compact`（`dsh --profile ag --dump-config` 可见）。但 AG 的 DSH 控制面插件 `plugins/dsh` 只处理 `deliver`/`cancel` 帧（协议表见 `plugins/dsh/README.md`），没有 command adapter，hub 侧调不到 `/compact` |

**node 模式提醒**：node 的 WebSocket 读循环负责把 `hub.agent.compact` 转给 executor；更旧的 node 会忽略该帧（Hub 只能等到 ack 超时）—— 真机 compact 前先确认 node 版本已包含这个转发（`internal/node/ws.go` 的 `TypeAgentCompact` 路由，alpha.27 起）。

**真机证据（node 模式 opencode compact，2027-01-02，alpha.28）**：VM 节点上真实 opencode Leader `funny-roberto`（opencode v2.6.1）经 CoS `agent_compact` → 06:16:14Z `agent.compact_running` → 06:16:45Z `agent.compact_done`（31s），node.log `agent compacted agentId=funny-roberto commandId=cmd_...`，session 保留；对 node 重启后处于 `stopped`（`processState=stopped`）的 agent 调 compact 会快速失败并返回 `agent is stopped on this node`（不挂 4m ack 超时）——失败面也符合预期。

**未接通 runtime 的接入方案与代价**（本 task 不改代码，建议作为后续 task）：

- **claude**：claude adapter 处理 inbound `compact` → 往现有 stream-json 进程写一条 `/compact` 用户消息 → 等 `system/compact_boundary`（或 `system/status{compact_result:"failed"}` 带 `compact_error`）→ 回 `CompactResult`；`supervisor.compact()` 加 `claude` 分支。要处理「回合进行中不压」（现行 adapter 的 inbound switch 只有 `send`/`stop`/`cancel`，`internal/runtime/adapters/claude/claude.go:956`），以及用户消息字面量正好是 `/compact` 时 CLI 会当成命令的歧义。
- **pi**：pi adapter 处理 inbound `compact` → 走现有 `request()` 发 RPC `{"type":"compact"}` → 用 `response` 的 `success`/`data`（或 `compaction_end.errorMessage`）回 `CompactResult`；`supervisor.compact()` 加 `pi` 分支（现行 inbound switch 见 `internal/runtime/adapters/pi/pi.go:1033`）。纯 RPC，代价最小。
- **dsh**：hub→plugin 协议加 `compact {requestId}` 帧 + `compact_result`；插件 `inject` 增加 `compaction`，收到后调 `ctx.compaction.compactNow(agent, signal, commandId)`（`null`=没有可压缩历史；`ManualCompactionError` 的 `busy`/`cancelled`/`changed`/`summary`/`commit`/`persistence` 映射成失败原因）；hub 侧照 `cancelDSH`（`internal/runtime/dsh.go:273`）的 requestId 模式加 `compactDSH`，`supervisor.compact()` 加 `dsh` 分支。改动面最大（协议 + 插件 + hub + fake host 测试）。
