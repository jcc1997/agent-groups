# ADR-0005：日志 / trace / metrics（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)

## 需要你拍板

**默认可观测做到哪一层？**

建议：本地 trace/log + 健康摘要；OTel/远程导出可选，不默认开启；不做云端遥测。

## 参考

MVP 验证证据见 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)；本 ADR 只记录 Stage 2 决策，不复述 MVP 实现。

## 选项

1. **保留文件 trace + 结构化日志 + SQLite 健康/运行摘要**（轻量，符合自托管）
2. 直接上 OTel + collector（重，默认用户无 collector）
3. 只写普通日志（失去可回放过程）

## 提议

- 默认零外部依赖：trace.jsonl + 结构化日志 + 本地健康摘要；
- 所有敏感字段默认脱敏；
- 提供可选 OTel/远程导出，不默认开启；
- 不做云端遥测；用户数据不出本机/用户服务器。

## Spike 必须验证

1. trace/log 文件轮转与大小上限；
2. 房间/agent/turn 的 trace id 串联；
3. 本地 `/api/health` 与运行摘要；
4. 通知/搜索/草稿等新能力的可观测事件；
5. 脱敏覆盖 token、模型 key、附件路径。

## 未决

- 是否引入 OTel；
- trace 保留期与轮转策略；
- 是否把事件表作为审计源。
