> 2026-12-15 CR-002：容器/镜像/exec 能力移出 v1，转 Stage Extra；D1/D3/D4/D5/D6/D7/D8 中相关设计为历史记录，待 Stage4 清理。

> **2026-12-15 CR-003（SECRETARY，纳入 v1）**：Stage 3 重新打开——D1/D2/D3/D4/D5/D6/D7/D8 已加 CR-003 增量（全局 `role=secretary`、boss room、site/currentRoom 投递边界、多 leader 全局会议、自由文档记忆、审计 delegatedBy）；[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md) 已定，**设计已收敛（文档已对齐、原型待验收）**。详见 [CR-003](../changes/CR-003-secretary-role.md) 与 [M7](../stage4/M7-secretary.md)。

# Stage 3 技术方案与工程架构设计

- [`plan.md`](plan.md)：设计阶段计划（D1–D8）与出口标准
- [`D1-architecture-overview.md`](D1-architecture-overview.md)：工程架构总览（仓库布局 / 领域划分 / 领域关系图 / 依赖图 / 进程模型 / 数据流 / 版本策略）— 已确认（2026-12-09）；**CR-003 增量已收敛（文档已对齐、原型待验收）**
- [`D2-runtime-adapters.md`](D2-runtime-adapters.md)：Runtime 层与 4 个 adapter 技术方案（契约 / manager / DSH / Codex / Claude / Pi / 能力要求 / 恢复矩阵）— 已确认（2026-12-09）；**CR-003 增量（secretary 普通 agent/session/Node）设计已收敛，文档已对齐、原型待验收**
- [`D3-tools-api-contracts.md`](D3-tools-api-contracts.md)：工具面与接口契约（共享 MCP HTTP / 工具 schema（sync/async）/ tmp 输出目录 / 房间消息卡（审批/知会）/ 通知 inbox / HTTP API / SSE / 错误码 / 配置项）— 已通过（2026-12-08）；**CR-003 增量（site/send、meeting request/confirm/close、secretary 工具、knowledge 目录、权限）设计已收敛，文档已对齐、原型待验收**
- [`D4-storage-autogit.md`](D4-storage-autogit.md)：存储与自动 git（数据目录 / SQLite DDL / 迁移 / 自动 git / config.toml）— 已通过（2026-12-08）；**CR-003 目标 schema（agent_sites、room kinds、meeting participants、删除 boss_memories、audit、白板路径）设计已收敛，文档已对齐、原型待验收**
- [`D5-observability-security-packaging.md`](D5-observability-security-packaging.md)：可观测/安全/打包（排障优先的精简版：trace + 日志 + turn 记录 + 少量计数）— 已通过（2026-12-09）；**CR-003 增量（secretary 身份/审计/安全）设计已收敛，文档已对齐、原型待验收**
- [`D6-testing-ci-frontend.md`](D6-testing-ci-frontend.md)：测试、CI 与前端工程（只有单元测试 + E2E；main E2E 通过=ready to use；前端无单测；nightly/release 延后）— 已通过（2026-12-09）；**CR-003 增量（onboarding 8 步、site、meeting、secretary、knowledge E2E 计划）设计已收敛，文档已对齐、原型待验收**
- [`D7-review-summary.md`](D7-review-summary.md)：汇总评审材料（文档地图 / 系统组成 / 关键流程 / 决议快照 / Stage 4 施工映射 / 风险 / 待确认项）— 已通过（2026-12-09）；**CR-003 增量已收敛（文档已对齐、原型待验收）**
- [`D8-hub-node-execution.md`](D8-hub-node-execution.md)：Hub–Node 分布式执行技术设计（Node 注册/WSS/放置/休眠/replay/安全）— 设计完成（2026-12-15；S4/S5 已通过）；**CR-003 仅加高层 note（secretary 普通 agent、site 是 Hub 状态），范围不变**

**阶段状态：`reopened for CR-003`（2026-12-15）**——CR-001/D8 后 D1–D8 已含 D8 增量；CR-003 又新增 `role=secretary`、boss room、多 leader 全局会议、site/currentRoom、自由文档记忆与审计增量。**D1/D2/D3/D4/D5/D6/D7/D8 已更新，设计已收敛，文档已对齐、原型待验收**；待进入实现（M6 后）。`M6 → M7 → Stage 5`，Stage 4 在 M7 完成前不关闭。
