# Stage 2 架构与选型计划

- 日期：2026-12-04（2026-12-15 因 CR-003/CR-004 更新；2026-12-16 验收关闭）
- 状态：**已关闭（2026-12-16）**：ADR-0001–0013 全部已定（含 CR-001 ADR-0011、CR-003 ADR-0012、CR-004 ADR-0013）；Stage 3 CR-003 增量评审通过，Stage 2 关闭
- 重新打开记录：2026-12-14 因 CR-001/M6 打开（ADR-0011 + S4/S5，2026-12-15 已定）→ 2026-12-15 因 CR-003 再次打开（ADR-0012；不重开 ADR-0001–0011）→ 2026-12-16 验收通过并关闭
- 上游：Stage 1 已验收关闭（2026-12-16；`../stage1/acceptance.md`）
- 原则：只做 ADR + spike，不写产品功能；重要结论落档后才能进入 Stage 3

## 目标

回答真实产品的技术底座问题，并把每个决策写成可审阅的 ADR 或 spike 证据。

## ADR 编号约定

MVP 历史决策归档在 `mvp/docs/mvp-final/decisions/`；当前 Stage 2 ADR 从 `ADR-0001` 重新编号，目录只放当前决策。

Stage 2 新建：

```text
docs/stage2/decisions/
  ADR-0001-hub-runtime.md
  ADR-0002-runtime-adapter-contract.md
  ADR-0003-hub-agent-transport.md
  ADR-0004-storage.md
  ADR-0005-observability.md
  ADR-0006-desktop-shell.md
  ADR-0007-install-upgrade.md
  ADR-0008-permissions-security.md
  ADR-0009-cost-control.md
  ADR-0010-data-directory-backup-migration.md
  ADR-0011-hub-node-execution.md
  ADR-0012-secretary-site-presence.md
  ADR-0013-cards-as-messages.md
```

2026-12-15 CR-004 追加 ADR-0013（卡片即消息）；后端 todos 清理纳入 2026-12-16 启动的 Stage 4 重构，不阻塞 Stage 2 关闭。

## 优先级与顺序

第一批（必须先有结论）：

1. ADR-0001 hub runtime；
2. ADR-0002 运行时适配器契约；
3. ADR-0003 hub ↔ agent 传输；
4. ADR-0004 存储；
5. ADR-0006 桌面外壳；
6. ADR-0007 安装/签名/升级。

第二批（可与第一批并行）：

- ADR-0005 日志/trace/metrics；
- ADR-0008 权限与安全；
- ADR-0009 成本核算；
- ADR-0010 数据目录/备份/迁移。

## 需要重点验证的 spike

1. **hub ↔ agent 传输**：Unix socket JSONL / stdio / HTTP 对比，至少跑通一条真实 runtime 回合；
2. **runtime adapter**：FakeRuntime + DSH 适配器，验证统一事件模型、能力协商、turn 失败/取消；
3. **存储**：SQLite schema 覆盖 room/message/thread/draft/board node/token reference/attachment；
4. **单二进制与桌面壳**：Tauri vs 本地服务 + 浏览器，验证安装、升级、端口/锁、崩溃恢复；
5. **通知**：浏览器 Notification 权限、点击回跳、后台标签页行为；
6. **草稿刷新保留**：最终产品要求，验证落库/本地持久化方案；
7. **白板节点引用**：稳定 id、复制引用、跨页引用失效。

## 出口

- ADR-0001/0002/0003/0004/0006/0007 有明确结论或 spike 证据；
- **ADR-0011** + S4（Node transport）/S5（session sleep-resume）通过；
- **ADR-0012（CR-003）**：全局 SECRETARY、site/currentRoom 在场与投递边界、room kinds（boss/leader/office/meeting/acceptance）、membership vs delivery、会议与会话/知识目录决策落档并通过评审；
- **ADR-0013（CR-004）**：卡片即消息、todos 降级为派生视图；后端清理纳入 Stage 4 重构（2026-12-16 确认）；
- 关键 spike 可复现、记录命令与结果；
- 更新 `ROADMAP.md` 决策日志；
- 经 boss 确认后进入 Stage 3 工程底座。

**出口状态（2026-12-16）**：ADR-0012 经 boss 确认 + Stage 3 CR-003 增量设计评审通过，Stage 2 关闭条件已满足；Stage 2 于 2026-12-16 验收关闭。M6/M7 实施归 Stage 4，不属 Stage 2 关闭条件。

## 当前状态

已产出 Stage 2 ADR 初稿：[`docs/stage2/decisions/README.md`](decisions/README.md)。

- [x] ADR-0001..0010 初稿全部落档；每份有明确需要拍板项；
- [x] ADR-0001 收敛 + S1 spike（Node vs Go：内存 / 打包 / 插件形态；见 [`spikes/S1-packaging-memory.md`](spikes/S1-packaging-memory.md)）；ADR-0001 已定 Go；
- [x] S2 spike（统一 adapter 契约 + 4 runtime × 最便宜模型真机；见 [`spikes/S2-adapter-matrix.md`](spikes/S2-adapter-matrix.md)）；
- [ ] S3 spike（安装 / 升级 / 数据）——不阻塞 Stage 2 关闭；安装/升级验证延后到对外前（Stage 5，ADR-0007）；
- [x] 结论落档（ADR-0001–0010 全部已定，2026-12-07）；
- [x] **Stage 2 重新打开并完成（2026-12-15）**：ADR-0011 已定；S4（Node transport）通过，S5（session sleep/resume）Claude 实测通过、DSH/Codex/Pi 按环境补；随 Stage 2 于 2026-12-16 验收关闭。
- [x] boss 评审（2026-12-07，ADR 完成）。
- [x] **CR-003 重新打开（2026-12-15）→ 已关闭（2026-12-16）**：新增 [ADR-0012](decisions/ADR-0012-secretary-site-presence.md)（已定，设计决策）；ADR-0012 经 boss 确认 + Stage 3 CR-003 增量设计评审通过，Stage 2 于 2026-12-16 关闭；M6/M7 实施归 Stage 4（M7 主体已落、E2E 通过），不阻塞 Stage 2 关闭。
- [x] **CR-004（2026-12-15；2026-12-16 确认）**：新增 [ADR-0013](decisions/ADR-0013-cards-as-messages.md)（已定，卡片即消息）；后端 todos/相关清理纳入 2026-12-16 启动的「Stage 4 重构」一并完成，旧数据不保留（仅测试数据）。

## CR-003 重新打开（2026-12-15）

- 上游：[CR-003（SECRETARY）](../changes/CR-003-secretary-role.md)、[CR-002（容器移出 v1）](../changes/CR-002-container-deferred.md)；
- 范围：全局唯一 `role=secretary`、boss room、leader room/office 重命名、site=currentRoomId（presence + 实时投递边界）、多 leader 全局会议、自由文档知识目录（删除 `boss_memories`）、审计 `delegatedBy`；
- 本阶段只新增 **ADR-0012** 并更新索引；ADR-0001–0011 不重开；实施与架构细节分别落 D1/D3/D4/D5/D6/D7/D8 与 Stage 4 M7；
- **不新增 spike**：本决策是产品对象/权限/状态机调整，不引入新的外部技术不确定性；分布式执行仍按 ADR-0011/S4/S5；
- 出口（已满足）：ADR-0012 经 boss 确认 + Stage 3 CR-003 增量设计评审通过（见 [`docs/stage3/plan.md`](../stage3/plan.md)）；Stage 2 已于 2026-12-16 关闭。M6/M7 实施归 Stage 4（M7 主体已落、E2E 通过；已随 Stage 4 验收通过，2026-12-17），不属 Stage 2 关闭条件。

## CR-004（2026-12-15 追加 ADR-0013；2026-12-16 确认）

- 上游：[CR-004](../changes/CR-004-cards-as-messages.md)；
- 范围：卡片即消息、移除 todos domain/表；ADR-0013 已定；
- 后端 todos/相关清理纳入 2026-12-16 启动的「Stage 4 重构」全面处理，不单独排期；旧数据不保留（均为测试数据，无需迁移兼容）。
