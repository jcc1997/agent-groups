# CR-004：卡片即消息，移除 todos domain

- 状态：**已确认（2026-12-16）**：Stage1 文档与原型已验收；**后端 todos 及相关清理纳入「Stage 4 重构」全面处理（2026-12-16 启动）**，不单独排期；旧数据不保留（均为测试数据，无需迁移兼容）
- 影响：Stage1 需求（已验收）、Stage3 目标设计（已随 Stage 1–3 验收关闭，2026-12-16）、Stage4（Stage 4 重构：纳入，与 M7 / 后端重构一并完成）
- 关联：[Stage1 09-agent-behavior](../stage1/09-agent-behavior.md)、[Stage1 screens/leaders](../stage1/screens/leaders.md)、[prototype-ui-spec](../stage1/ui-design/prototype-ui-spec.md)

## 1. 决策

- **Message 是唯一事实源**；卡片只是带类型、状态、动作的“特殊一点的消息”，不是独立实体。
- **没有 todo domain、没有 `todos` 表、没有 todo id/status/context/ref_id、没有 `todo.updated`**。
- **没有“一个 leader 同时只能有一条待办”的产品规则**；同一 leader / 同一房间可以同时存在多张未决卡，各自独立处理。
- “待办 / 注意力”只是从消息派生的**只读视图**：查询某 leader/room 中尚未处理的卡片，不单独持久化。
- **room 时间线保留并展示全部未决卡/历史卡**；Leader 列表固定展示**最后一条消息预览**（若最后一条是卡，带标签 + 标题），不聚合多张卡。
- 通知、审计、delivery envelope 都基于 message/card，不再读取 todo 表。

## 2. 卡片语义

| 卡片 | 未决状态 | 处理 | 说明 |
|---|---|---|---|
| 会议请求 | pending | boss 确认 / 暂不开 | 确认后建 meeting room，原卡更新状态 |
| 审批 | pending | boss 同意 / 拒绝 | 结果写回卡片消息 |
| 验收请求 | submitted / pending | boss 通过 / 打回 | 验收状态来自验收记录/卡片 |
| 知会 | 无 | 无动作 | 信息性消息；不算未决卡 |

- 一张卡处理完只影响它自己，不影响同房间其他未决卡；
- 卡片可以连续产生；不再返回 `TODO_EXISTS`；
- 房间时间线是完整事实记录；列表/通知只是派生投影。

## 3. 原型（已完成，随 Stage 1 验收，2026-12-16）

- `AgentRow` 固定展示最后一条消息预览；若最后一条是卡片，带 `标签 + 标题`；
- 同一 leader 的多张未决卡全部在 room 时间线中展示，不在列表聚合；
- 同一 leader 演示多张卡（会议请求 + 审批），全部可见；
- `todos` 不进入原型数据模型。

## 4. 后端清理（纳入 Stage 4 重构）

2026-12-16 boss 确认：不单独排期，**纳入本次「Stage 4 重构」全面处理**（与 M7 / 后端重构一并完成）：

- 删除 `todos` 表、`internal/domain/todos`、SQLite todo 读写；
- 删除 one-pending 校验 / `TODO_EXISTS`；
- 删除 `GET /api/v1/todos` 与 `todo.updated`；
- delivery envelope 改为查询该 leader 的未决卡（不落库）；
- 删除/改写相关单测、E2E、审计事件；
- 如需性能，增加只读 attention 查询/投影，但不作为事实源。
- 旧数据不保留（均为测试数据），无需迁移兼容；如涉及旧 todos 数据直接丢弃。

> 清理落地前，现有实现仍按 as-built todo 逻辑运行；本 CR 的目标设计已随 Stage 1–3 验收（2026-12-16）确认，后端清理在 Stage 4 重构中一并完成，完成前不代表已清理。
