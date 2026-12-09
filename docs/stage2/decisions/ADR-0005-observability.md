# ADR-0005：可观测（已定·本地 OTel）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：本地 OTel**
- 决策人：boss
- 依据：Stage 1 `18-system-capabilities.md` §5（不诊断 / 不遥测）；MVP `platform/trace.ts` + `trace.jsonl` 实证

## 决策问题

默认可观测做到哪一层。

## 决策

hub 内嵌 **OpenTelemetry**（Go SDK），默认**本地导出**，不依赖云、不默认远程：

1. **traces**：hub / adapter / turn 全链路 trace；跨进程传播用 hub↔adapter 帧里的 `trace_id/span_id`；adapter 为 runtime 调用建子 span（不要求 DSH/Codex/Claude/Pi 自身接 OTel SDK）。
2. **metrics**：本地 OTel metrics（agent 状态、投递队列深度、turn 耗时、错误数、SSE 连接数等）。
3. **logs**：结构化日志，带 `trace_id` 关联；敏感字段默认脱敏（token / 密钥）。
4. **运行记录**：保留回合级运行记录（room / agent / turn 串联 + 会话文件引用）用于回放，和 OTel 数据互补。
5. **导出**：默认本地文件 / 本地 OTLP exporter；用户可自行把本地 collector 接到自己的后端，但产品不内置远程上报、不做云遥测。

## “健康摘要”是什么（已删除的含糊词）

原 ADR 里的“健康摘要”是我写的一个不标准词，本意是“运行状态汇总”（agent 状态计数、投递队列深度、最近错误、耗时），不是 OTel 概念，也容易和 `/api/health` 混淆。

处理：
- **删掉“健康摘要”**；
- `/api/health` 只做存活探针（liveness）；
- 运行状态改由 OTel **metrics** 表达（`hub_agents{status}`、`delivery_queue_depth`、`turn_duration_ms`、`errors_total` 等）；
- 需要人看的排障信息，走本地日志/运行记录，不做单独“健康面板”。

## 方案对比（为什么选本地 OTel）

| 方案 | 结论 |
|---|---|
| **A. 本地 OTel（选中）** | 标准 trace/metrics/log 语义，Go 原生 SDK，跨进程可传播；代价是引入 OTel SDK 和本地导出/存储 |
| B. MVP 的 `trace.jsonl` + 日志 | 简单，但只有日志视角，没有标准指标/跨进程 trace，查询靠 grep |
| C. 云 OTel / 远程 collector 默认开启 | 违背自托管/隐私口径，默认不做（用户可自行接本地 collector） |

## 已确认口径

- 不上报遥测、不自动发送诊断（18 §5）；
- 不做设置页诊断模块（18 §5）；
- 事件表可作为审计源（与 ADR-0004 一致）。

## 尚不明确（实现细节，Stage 3 定）

- exporter 形式：本地文件 vs 本地 OTLP collector vs 双写；
- 数据保留期与轮转；
- 采样率（默认全采，是否可配）；
- 是否暴露本地 `/metrics`（建议仅本机可选）；
- 原生工具（write / edit / bash）不经过 hub 的补采方式（会话文件 / 工作区 mtime）。

## 需要 spike

不单独立项：otel-go SDK + 本地 exporter + stdio 帧 trace 传播 + 指标开销的验证，放在 Stage 3 早期（可与工程底座一起做）。

## 决策

已定（boss，2026-12-07）：本地 OTel；无云遥测；实现细节 Stage 3 定。
