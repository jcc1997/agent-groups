# 变更请求（Change Requests）

跨 stage 的产品/架构变更在这里登记，然后拆入 Stage 1–4；不在单一 stage 目录里维护“跨阶段大文档”。

| CR | 变更 | 状态 |
|---|---|---|
| [CR-001](CR-001-distributed-execution.md) | Hub–Node 分布式执行 / 异地部署 | 方案已确认，Stage2/3 完成；Stage4 M6 进行中 |
| [CR-002](CR-002-container-deferred.md) | 容器/镜像能力移出 v1，转入 Stage Extra | 已决定，文档 + 代码清理完成 |
| [CR-003](CR-003-secretary-role.md) | SECRETARY 全局秘书角色 | 设计讨论已收敛（A–G 关闭），待批准；**纳入 v1（M7）**；Settings 需 SECRETARY section + skills |

流程：

1. CR 登记目标、边界、影响；
2. Stage 1 更新产品需求/原型；
3. Stage 2 补 ADR/spike；
4. Stage 3 补技术设计（D8）并更新 D1–D7；
5. Stage 4 加里程碑/实现/测试/review；
6. 完成后更新 ROADMAP 和 as-built。
