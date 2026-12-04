# ADR-0009：成本核算与控制（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)

## 需要你拍板

**成本能力首版做到哪一步？**

建议：先记录和展示 usage/cost，做异常提示；不做预算硬限额；后续再加预算告警。

## 参考

MVP 验证证据见 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)；本 ADR 只记录 Stage 2 决策，不复述 MVP 实现。

## 目标

- boss 能看到项目/需求/agent 的成本；
- 成本异常可发现；
- 不替用户管理模型 key，不做计费。

## 提议

- 记录每次 turn 的 usage/cost（有则记，无则标记 unknown）；
- 按 project/requirement/agent 聚合；
- 首版只做展示与异常提示，不做硬限额；
- 后续可加预算阈值与通知，不默认阻断。

## Spike 必须验证

1. DSH/Codex/Pi 的 usage 字段覆盖；
2. 失败/取消回合的成本记录；
3. 按项目/需求/agent 聚合查询；
4. 无 usage 时的降级显示；
5. 成本数据脱敏与存储位置。

## 未决

- 是否首版做预算告警；
- 是否支持硬限额；
- 成本口径（provider 账单 vs 平台估算）。
