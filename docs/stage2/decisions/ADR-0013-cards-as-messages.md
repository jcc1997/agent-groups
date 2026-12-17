# ADR-0013：卡片即消息，todos 降级为派生视图

- 状态：**已定（2026-12-15）；随 Stage 2–3 验收关闭（2026-12-16）；后端 todos/相关清理已随 2026-12-16 Stage 4 重构实现（E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）；旧数据不保留（均为测试数据）**
- 关联：[CR-004](../../changes/CR-004-cards-as-messages.md)、[Stage1 09](../../stage1/09-agent-behavior.md)、[D1](../../stage3/D1-architecture-overview.md)、[D3](../../stage3/D3-tools-api-contracts.md)、[D4](../../stage3/D4-storage-autogit.md)

## 决策

- Message 是唯一事实源；会议请求 / 审批 / 验收请求 / 知会只是带类型、状态、动作的**特殊消息卡片**。
- 删除 `todos` domain 与表；不保留 todo id/status/context/ref_id，不保留 `todo.updated`。
- 取消“一个 leader 同时只能有一条待办”的规则；同一 leader / room 可以同时存在多张未决卡，各自独立处理。
- “待办 / 注意力”是查询视图：从 room 消息中筛选未处理卡片；需要时加只读 projection，但不作为事实源。
- Room 时间线展示全部未决卡；Leader 列表固定展示最后一条消息预览（最后一条是卡则带标签）；卡片处理结果写回消息/卡片本身；delivery envelope 查询未决卡。

## 影响

- D1 的 `todos` 业务域删除（as-built 暂保留；清理纳入 2026-12-16 启动的 Stage 4 重构）。
- D3 删除 `/api/v1/todos` / `TODO_EXISTS` / `todo.updated`；新增只读 attention 查询（可选）。
- D4 删除 `todos` 表；v1 未发布，旧数据不保留（仅测试数据），不做旧数据迁移/兼容。
- 现有代码在清理完成前仍跑 as-built todo 逻辑；本文与 CR-004 是目标约束，不是已完成实现；清理在 Stage 4 重构中统一落地。

## 不做

- 不新增 `cards` 表来复制消息状态；卡片状态仍在消息/验收/会议记录中。
- 不保留一人一条 pending 的硬闸门。
- 不因为要展示全部未决卡而引入 todo 状态机。
