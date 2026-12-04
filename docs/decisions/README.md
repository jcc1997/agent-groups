# ADR 索引

MVP 决策编号：`ADR-0001`–`ADR-0009`。Stage 2 技术决策从 `ADR-0010` 继续编号，不另起 v2 命名空间。

所有 Stage 2 技术 ADR 必须先对照 [MVP 技术基线](MVP-BASELINE.md)，并在开头写「MVP 实现事实」。

MVP 是验证版本，不是完整产品；ADR 不把 MVP 未完成项当发现，也不以 MVP 为功能清单，只把已验证的机制和硬约束作为输入。

| ADR | 主题 | 状态 |
|---|---|---|
| [ADR-0010](ADR-0010-hub-runtime.md) | hub runtime 选型 | 未决，待 spike |
| [ADR-0011](ADR-0011-runtime-adapter-contract.md) | 运行时适配器契约 | 提议，待 spike |
| [ADR-0012](ADR-0012-hub-agent-transport.md) | hub ↔ agent adapter 传输 | 未决，待 spike |
| [ADR-0013](ADR-0013-storage.md) | 存储 | 提议：继续 SQLite |
| [ADR-0014](ADR-0014-observability.md) | 日志 / trace / metrics | 提议 |
| [ADR-0015](ADR-0015-desktop-shell.md) | 桌面外壳 | 提议：首版浏览器 |
| [ADR-0016](ADR-0016-install-upgrade.md) | 安装 / 签名 / 升级 | 未决 |
| [ADR-0017](ADR-0017-permissions-security.md) | 权限与安全 | 提议（含 MVP 鉴权缺口） |
| [ADR-0018](ADR-0018-cost-control.md) | 成本核算与控制 | 提议 |
| [ADR-0019](ADR-0019-data-directory-backup-migration.md) | 数据目录 / 备份 / 迁移 | 提议 |

## 历史（MVP）

- `ADR-0001` 房间是聚合根
- `ADR-0002` 投递三种模式
- `ADR-0003` MVP DSH 网关历史决定（不是 Stage 2 结论）
- `ADR-0004` 会话所有权
- `ADR-0005` SQLite
- `ADR-0006` leader 原生聊天 UI
- `ADR-0007` 四种房间
- `ADR-0008` 待办类型与知会
- `ADR-0009` 白板 block Markdown
