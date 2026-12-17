> 2026-12-15 CR-002：容器/镜像/exec 能力移出 v1，转 Stage Extra；D1/D3/D4/D5/D6/D7/D8 中相关设计为历史记录，不再属于 v1 合同。

> **2026-12-16：Stage 3 已验收关闭**。2026-12-15 CR-003（SECRETARY，纳入 v1）曾使 Stage 3 重新打开并补齐 D1–D8 增量（全局 `role=secretary`、boss room、site/currentRoom 投递边界、多 leader 全局会议、自由文档记忆、审计 delegatedBy）；[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md) 已定，boss 于 2026-12-16 验收通过。详见 [CR-003](../changes/CR-003-secretary-role.md) 与 [M7](../stage4/M7-secretary.md)；M7 实施归 Stage 4（M6 后，纳入 Stage 4 重构）。

# Stage 3 技术方案与工程架构设计

- [`plan.md`](plan.md)：设计阶段计划（D1–D8）与出口标准
- [`D1-architecture-overview.md`](D1-architecture-overview.md)：工程架构总览（仓库布局 / 领域划分 / 领域关系图 / 依赖图 / 进程模型 / 数据流 / 版本策略）— 已确认（2026-12-09）；**CR-003 增量已通过验收（2026-12-16）**
- [`D2-runtime-adapters.md`](D2-runtime-adapters.md)：Runtime 层与 4 个 adapter 技术方案（契约 / manager / DSH / Codex / Claude / Pi / 能力要求 / 恢复矩阵）— 已确认（2026-12-09）；**CR-003 增量（secretary 普通 agent/session/Node）已通过验收（2026-12-16）**
- [`D3-tools-api-contracts.md`](D3-tools-api-contracts.md)：工具面与接口契约（共享 MCP HTTP / 工具 schema（sync/async）/ tmp 输出目录 / 房间消息卡（审批/知会）/ 通知 inbox / HTTP API / SSE / 错误码 / 配置项）— 已通过（2026-12-08）；**CR-003 增量（site/send、meeting request/confirm/close、secretary 工具、knowledge 目录、权限）已通过验收（2026-12-16）**
- [`D4-storage-autogit.md`](D4-storage-autogit.md)：存储与自动 git（数据目录 / SQLite DDL / 迁移 / 自动 git / config.toml）— 已通过（2026-12-08）；**CR-003 目标 schema（agent_sites、room kinds、meeting participants、删除 boss_memories、audit、白板路径）已通过验收（2026-12-16）**
- [`D5-observability-security-packaging.md`](D5-observability-security-packaging.md)：可观测/安全/打包（排障优先的精简版：trace + 日志 + turn 记录 + 少量计数）— 已通过（2026-12-09）；**CR-003 增量（secretary 身份/审计/安全）已通过验收（2026-12-16）**
- [`D6-testing-ci-frontend.md`](D6-testing-ci-frontend.md)：测试、CI 与前端工程（只有单元测试 + E2E；main E2E 通过=ready to use；前端无单测；nightly/release 延后）— 已通过（2026-12-09）；**CR-003 增量（onboarding 8 步、site、meeting、secretary、knowledge E2E 计划）已通过验收（2026-12-16）；E2E 29/29 passed（23 spec / 29 tests，旧 21 条重写/扩展 + M7 用例，2026-12-16）**
- [`D7-review-summary.md`](D7-review-summary.md)：汇总评审材料（文档地图 / 系统组成 / 关键流程 / 决议快照 / Stage 4 施工映射 / 风险 / 确认项）— 已通过（2026-12-09）；**CR-003 增量已通过验收（2026-12-16）**
- [`D8-hub-node-execution.md`](D8-hub-node-execution.md)：Hub–Node 分布式执行技术设计（Node 注册/WSS/放置/休眠/replay/安全）— 设计完成（2026-12-15；S4/S5 已通过），已通过验收（2026-12-16）；**CR-003 仅加高层 note（secretary 普通 agent、site 是 Hub 状态），范围不变**

**阶段状态：已关闭（2026-12-16）**——2026-12-15 因 CR-003 重新打开；D1–D8 含 CR-003 增量经 boss 验收通过（2026-12-16）；Stage 3 关闭。实施序保持 `M6 → M7 → Stage 5`；M7 与 CR-004 清理纳入 2026-12-16 启动的「Stage 4 重构」；**M6 已收口（M6.3b–M6.7；schema v8；distributed F1–F11 本地/远程 ALL PASS + F12 真实 Claude PASS + 跨机 C1–C5 ALL PASS）、M7 主体已落、E2E 29/29 通过；M6+M7 已随 Stage 4 于 2026-12-17 验收通过；Stage 4 已关闭，Stage 5 进行中（2026-12-17 启动）**。
