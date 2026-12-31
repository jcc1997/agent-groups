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

## 现状支持范围

- **codex**：已接通（`thread/compact/start` + `thread/compacted`）；in-process 与 node 模式（`hub.agent.compact` 控制帧）都支持。
- **claude / opencode / pi / dsh**：明确返回 `unsupported`（intent 进入 `failed`，reason=`unsupported`）。
