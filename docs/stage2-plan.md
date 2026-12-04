# Stage 2 架构与选型计划

- 日期：2026-12-04
- 状态：启动
- 上游：Stage 1 已验收（`docs/stage1-acceptance.md`）
- 原则：只做 ADR + spike，不写产品功能；重要结论落档后才能进入 Stage 3

## 目标

回答真实产品的技术底座问题，并把每个决策写成可审阅的 ADR 或 spike 证据。

## ADR 编号约定

MVP 已有 `docs/decisions/ADR-0001..0009`，是 MVP 历史决策；Stage 2 从 ADR-0010 继续编号，不另起 v2 命名空间。

Stage 2 新建：

```text
docs/decisions/
  ADR-0010-hub-runtime.md
  ADR-0011-runtime-adapter-contract.md
  ADR-0012-hub-agent-transport.md
  ADR-0013-storage.md
  ADR-0014-observability.md
  ADR-0015-desktop-shell.md
  ADR-0016-install-upgrade.md
  ADR-0017-permissions-security.md
  ADR-0018-cost-control.md
  ADR-0019-data-directory-backup-migration.md
```

## 优先级与顺序

第一批（必须先有结论）：

1. ADR-0010 hub runtime；
2. ADR-0011 运行时适配器契约；
3. ADR-0012 hub ↔ agent 传输；
4. ADR-0013 存储；
5. ADR-0015 桌面外壳；
6. ADR-0016 安装/签名/升级。

第二批（可与第一批并行）：

- ADR-0014 日志/trace/metrics；
- ADR-0017 权限与安全；
- ADR-0018 成本核算；
- ADR-0019 数据目录/备份/迁移。

## 需要重点验证的 spike

1. **hub ↔ agent 传输**：Unix socket JSONL / stdio / HTTP 对比，至少跑通一条真实 runtime 回合；
2. **runtime adapter**：FakeRuntime + DSH 适配器，验证统一事件模型、能力协商、turn 失败/取消；
3. **存储**：SQLite schema 覆盖 room/message/thread/draft/board node/token reference/attachment；
4. **单二进制与桌面壳**：Tauri vs 本地服务 + 浏览器，验证安装、升级、端口/锁、崩溃恢复；
5. **通知**：浏览器 Notification 权限、点击回跳、后台标签页行为；
6. **草稿刷新保留**：最终产品要求，验证落库/本地持久化方案；
7. **白板节点引用**：稳定 id、复制引用、跨页引用失效。

## 出口

- ADR-0010/0011/0012/0013/0015/0016 有明确结论或 spike 证据；
- 关键 spike 可复现、记录命令与结果；
- 更新 `docs/roadmap-v2.md` 决策日志；
- 经 boss 确认后进入 Stage 3 工程底座。

## 当前状态

已产出 Stage 2 ADR 初稿：[`docs/decisions/README.md`](decisions/README.md)。

- [x] ADR-0010..0019 初稿全部落档；均补 MVP 实现事实，待 spike/评审；
- [ ] spike 实施与证据（hub 语言打包 / 适配器传输 / 存储与安装）；
- [ ] 结论落档；
- [ ] boss 评审。
