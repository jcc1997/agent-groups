# ADR-v2-009：成本核算与控制（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](MVP-BASELINE.md)

## MVP 实现事实

- 平台不管理模型 key、不代用户配置 runtime；
- `scripts/run-metrics.mjs` 是 run 级统计脚本，覆盖需求/任务/验收/房间/线程/对话字数/工具调用/空档/知识库，**没有 token 或 cost 统计**；
- 没有在线预算、限额、告警或强制停止；
- 运行记录里可能有 runtime usage 原始数据，但平台尚未聚合，不能假设已有成本能力。

证据：`scripts/run-metrics.mjs`、`product/10-metrics-and-acceptance.md`、`platform/trace.ts`。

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
