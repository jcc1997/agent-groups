# Stage 2 架构与选型计划

- 日期：2026-12-04
- 状态：启动
- 上游：Stage 1 已验收（`docs/stage1-acceptance.md`）
- 原则：只做 ADR + spike，不写产品功能；重要结论落档后才能进入 Stage 3

## 目标

回答真实产品的技术底座问题，并把每个决策写成可审阅的 ADR 或 spike 证据。

## ADR 编号约定

MVP 已有 `docs/decisions/ADR-0001..0009`，是 v1 历史决策，不直接复用编号。

Stage 2 新建：

```text
docs/decisions/v2/
  ADR-v2-001-hub-runtime.md
  ADR-v2-002-agent-runtime.md
  ADR-v2-003-hub-agent-protocol.md
  ADR-v2-004-storage.md
  ADR-v2-005-observability.md
  ADR-v2-006-desktop-shell.md
  ADR-v2-007-install-upgrade.md
  ADR-v2-008-permissions-security.md
  ADR-v2-009-cost-control.md
  ADR-v2-010-data-directory-backup-migration.md
```

## 优先级与顺序

第一批（必须先有结论）：

1. ADR-v2-001 hub runtime；
2. ADR-v2-002 agent runtime；
3. ADR-v2-003 hub ↔ agent 协议；
4. ADR-v2-004 存储；
5. ADR-v2-006 桌面外壳；
6. ADR-v2-007 安装/签名/升级。

第二批（可与第一批并行）：

- ADR-v2-005 日志/trace/metrics；
- ADR-v2-008 权限与安全；
- ADR-v2-009 成本核算；
- ADR-v2-010 数据目录/备份/迁移。

## 需要重点验证的 spike

1. **hub ↔ agent 协议**：stdio / Unix socket / JSON-RPC，至少跑通一条真实 runtime 回合；
2. **runtime adapter**：DSH / Codex / Claude Code / Pi 的统一事件模型，重点是 turn 失败、重试、取消；
3. **存储**：SQLite schema 覆盖 room/message/thread/draft/board node/token reference/attachment；
4. **单二进制与桌面壳**：Tauri vs 本地服务 + 浏览器，验证安装、升级、端口/锁、崩溃恢复；
5. **通知**：浏览器 Notification 权限、点击回跳、后台标签页行为；
6. **草稿刷新保留**：最终产品要求，验证落库/本地持久化方案；
7. **白板节点引用**：稳定 id、复制引用、跨页引用失效。

## 出口

- ADR-v2-001/002/003/004/006/007 有明确结论或 spike 证据；
- 关键 spike 可复现、记录命令与结果；
- 更新 `docs/roadmap-v2.md` 决策日志；
- 经 boss 确认后进入 Stage 3 工程底座。

## 当前状态

已产出 v2 ADR 初稿：[`docs/decisions/v2/`](../decisions/v2/README.md)。

- [x] 第一批 ADR 初稿（001/002/003）；ADR-v2-002 基于 MVP 插件路径提议，ADR-v2-003 未决，均待 spike；
- [ ] spike 实施与证据（Go 二进制/DSH 网关/adapter 协议）；
- [ ] 结论落档；
- [ ] boss 评审。
