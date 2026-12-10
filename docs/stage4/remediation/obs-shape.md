# D5 观测落地形状（Lead 裁定，2026-12-10）

- 依据：D5 §3–§6；D2 §6（trace 传播）
- 用途：B5 可观测批次的实现契约（hub-backend 写 app/hub/log/DB；runtime-layer 写 runtime hooks/日志；frontend 只读 `/meta` 与设置页）
- 原则：排障优先、本地文件、无 collector、无 `/metrics` 端点；**不记消息正文、token、密钥**

## 1. 文件与路径（固定）

| 路径 | 内容 | 写者 |
|---|---|---|
| `<data>/logs/hub.log` | hub 结构化 JSONL 日志（轮转 20MB×5，保留 7 天） | hub-backend（统一 slog handler → 文件+stderr） |
| `<data>/logs/adapter-<agentId>.log` | codex/claude/pi driver 日志（原 `agentDir/driver.log` 改为此处；agentDir 保留 pid/ready/prompt） | runtime-layer |
| `<data>/logs/dsh-<agentId>.log` | DSH Host 日志（原 `agentDir/host.log` 改为此处） | runtime-layer |
| `<data>/logs/turns/<agentId>/<YYYY-MM-DD>.jsonl` | turn 记录（一行一个 delivery/turn 批次） | hub-backend（app 事件/投递/tool 调用处） |
| `<data>/obs/traces.jsonl` | OTel 本地文件 exporter | hub-backend（OTel SDK）+ runtime-layer 建 span |
| `<data>/obs/metrics.jsonl` | 周期快照（每 10s 一行；shutdown flush） | hub-backend |
| `<data>/obs/` | 目录 0700、文件 0600、不进 git | — |

`/meta` 增加字段：`obs: {enabled, log_dir, logs:{hub, adapter_tpl, dsh_tpl}, turns_dir, traces_file, metrics_file}`；保留既有 `log_dir`/`logs` 向后兼容。

## 2. 日志字段（slog JSON handler 统一注入）

固定字段：`ts`（RFC3339）、`level`、`component`（hub/app/runtime/autogit/docker）、`agent_id`、`trace_id`、`span_id`、`event`、`msg`、`error.code`。
- 从 `context` 取 trace/span 注入处理器；无 trace 时省略；
- 脱敏：`token`、`*_API_KEY`、`Authorization`、请求头原文、消息正文一律不写；只写 id/seq/kind/状态/错误码；
- 保留策略：单文件 20MB×5、7 天、目录总量 500MB（obs.maxTotalMB），超出按最旧删除；由 hub-backend 的 rotating writer 实现。

## 3. Trace（OTel Go SDK，本地文件 exporter）

- 全采；span 清单与属性（名字 = 属性集固定）：
  - `http.request`：method、path、status、duration；
  - `agent.turn`：agent.id、runtime、room.id、delivery.id、mode、outcome、duration；
  - `tool.call`：agent.id、tool.name、status、error.code、duration、args 摘要（≤200 字符、不含正文）；
  - `runtime.send`：agent.id、runtime、delivery.id、mode、degraded；
  - `delivery.flush`：agent.id、room.id、batchSize、outcome；
  - `autogit.commit`：trigger、files、duration、status。
- 传播：hub → 帧 `traceparent`（W3C，runtime-layer 在 driver enc/dec 保留并注入 context）；runtime → MCP 请求尽量带 `traceparent` header，带不了则用 agent.id + 当前 turn 关联并标 `trace.degraded=true`。
- 导出：`obs/traces.jsonl` 一行一个 span（`{trace_id,span_id,parent_span_id,name,start,end,attributes,status}`），shutdown flush。

## 4. turn 记录（JSONL，一行一个投递批次）

```jsonc
{"deliveryId":"dlv_x","agentId":"ag_x","roomId":"room_x","mode":"followup",
 "messages":[{"roomId":"room_x","seq":12,"kind":"text"}],
 "turn":{"startedAt":"...","endedAt":"...","outcome":"completed|failed|cancelled|no_reply","durationMs":1234,
         "sessionId":"...","runtime":"codex","runtimeVersion":"..."},
 "toolCalls":[{"name":"room_say","status":"ok","errorCode":"","durationMs":12,"argsSummary":"messages=1"}],
 "traceId":"..."}
```
- `outcome=no_reply` 由 app 回合结束判定（D2 §8.1）；`deliveredNoReply` 单独记录在 turn.outcome 或 agent 状态事件（见 §6）；
- delivery/turn 开始与结束各写一行（或一行更新语义：开始行 `phase:"start"`，结束行 `phase:"end"`）——采用两行，便于崩溃时看到未结束回合；
- 不记正文，只记 room/seq/kind 与 tool 参数摘要。

## 5. metrics（周期快照）

`obs/metrics.jsonl` 每 10s 一行：
```jsonc
{"ts":"...","agents":{"idle":1,"running":2,"stalled":0,"error":0},"deliveryQueueDepth":3,
 "errorsTotal":{"hub":0,"app":0,"runtime":1},"runtimeRestarts":{"dsh":0,"codex":1,"claude":0,"pi":0},
 "sseConnections":1}
```
- 不暴露 HTTP 端点；不建看板；只用于排障时看最后一两行。

## 6. agent 状态 / 未回复（D2 §8.1，与 B1/B3 联动）

- app 在回合结束判定：`replied`（有 boss 可见 outbound）/`no_reply`（调了 no_reply）/`deliveredNoReply`（提醒一次后仍无）；
- 对外：`GET /agents`、`GET /agents/{id}` 增加 `lastTurn:{status,at,roomId}`；SSE `agent.status` 带 `reason`；
- 提醒消息走 manager `SendWithRequestID` 的系统投递（不进房间、boss 不可见），有冷却窗；boss 手动重试 = 重新发消息（普通消息 API）。

## 7. 分工与验收

| 项 | owner | 验收 |
|---|---|---|
| rotating log writer + slog handler + hub.log + /meta obs 字段 | hub-backend | 日志真实落盘、轮转、脱敏测试、/meta 路径存在 |
| turn 记录 writer（delivery/turn/toolCalls）+ 未回复状态 | hub-backend | 一次真实回合产生 start/end 两行；tool.call 记录；no_reply 三态测试 |
| metrics 快照 | hub-backend | 10s 一行、shutdown flush、字段正确 |
| OTel SDK + span + traceparent 传播 | hub-backend（SDK/exporter）+ runtime-layer（帧传播/子 span） | 一次回合 traces.jsonl 有 http.request/agent.turn/tool.call/runtime.send 且 trace_id 一致 |
| runtime 日志路径改造 (adapter/dsh log) + 版本号记录到 ready/agent 状态 | runtime-layer | 路径符合、/meta 能指到；`Manager.RuntimeVersion` 可用 |
| 设置页只读展示（日志路径、自动 git 状态） | frontend（已有，补充 obs 路径） | 设置页显示新路径，testid 不变 |
