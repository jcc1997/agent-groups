# 变更请求（Change Requests）

跨 stage 的产品/架构变更在这里登记，然后拆入 Stage 1–4；不在单一 stage 目录里维护“跨阶段大文档”。

| CR | 变更 | 状态 |
|---|---|---|
| [CR-001](CR-001-distributed-execution.md) | Hub–Node 分布式执行 / 异地部署 | 方案已确认；Stage2/3 已验收关闭（2026-12-16）；**M6 已随 Stage 4 验收通过（2026-12-17），Stage 4 已关闭，Stage 5 进行中** |
| [CR-002](CR-002-container-deferred.md) | 容器/镜像能力移出 v1，转入 Stage Extra | 已决定，文档 + 代码清理完成 |
| [CR-003](CR-003-secretary-role.md) | SECRETARY 全局秘书角色 | **已批准并验收（2026-12-16）；M7 主体已落、E2E 29/29 通过（2026-12-16，归 Stage 4 重构）；2026-12-17 随 Stage 4 验收通过**：A–G 关闭；纳入 v1（M7）；Stage1–3 已验收关闭；Stage 4 已关闭，Stage 5 进行中 |
| [CR-004](CR-004-cards-as-messages.md) | 卡片即消息，移除 todos domain | **已实现（2026-12-16 Stage 4 重构）；2026-12-17 随 Stage 4 验收通过**：todos domain/表/API/SSE/tool/one-pending 全删；消息派生 `card` 投影与多未决卡；旧数据不保留（仅测试数据）；E2E 29/29 通过 |

流程：

1. CR 登记目标、边界、影响；
2. Stage 1 更新产品需求/原型；
3. Stage 2 补 ADR/spike；
4. Stage 3 补技术设计（D8）并更新 D1–D7；
5. Stage 4 加里程碑/实现/测试/review；
6. 完成后更新 ROADMAP 和 as-built。

> 2026-12-16：CR-004 后端 todos/相关清理已随「Stage 4 重构」落地（schema v7 删表 + card 投影 + `pending_cards`）；旧数据不保留（均为测试数据，无需迁移兼容）；E2E 29/29 通过。**2026-12-17：CR-001/CR-003/CR-004 均已随 Stage 4 验收通过；Stage 4 已关闭，Stage 5 进行中。**
