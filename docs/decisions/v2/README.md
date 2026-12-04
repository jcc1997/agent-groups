# v2 ADR 索引（Stage 2）

MVP 的 `docs/decisions/ADR-0001..0009` 是 v1 历史决策，不直接复用编号。

所有 ADR 必须先对照 [MVP 技术基线](MVP-BASELINE.md)，并在 ADR 开头写「MVP 实现事实」；没有这一步的 ADR 不接受评审。

| ADR | 主题 | 状态 |
|---|---|---|
| [ADR-v2-001](ADR-v2-001-hub-runtime.md) | hub runtime 选型 | 未决，待 spike |
| [ADR-v2-002](ADR-v2-002-agent-runtime.md) | agent runtime / DSH 接入方式 | 提议（Host-only 插件路径，待 spike） |
| [ADR-v2-003](ADR-v2-003-hub-agent-protocol.md) | hub ↔ agent adapter 协议 | 未决，待 spike |
| [ADR-v2-004](ADR-v2-004-storage.md) | 存储 | 提议：继续 SQLite |
| [ADR-v2-005](ADR-v2-005-observability.md) | 日志 / trace / metrics | 提议 |
| [ADR-v2-006](ADR-v2-006-desktop-shell.md) | 桌面外壳 | 提议：首版浏览器 |
| [ADR-v2-007](ADR-v2-007-install-upgrade.md) | 安装 / 签名 / 升级 | 未决 |
| [ADR-v2-008](ADR-v2-008-permissions-security.md) | 权限与安全 | 提议（含 MVP 鉴权缺口） |
| [ADR-v2-009](ADR-v2-009-cost-control.md) | 成本控制 | 提议 |
| [ADR-v2-010](ADR-v2-010-data-directory-backup-migration.md) | 数据目录 / 备份 / 迁移 | 提议 |

规则：ADR 状态为「提议」时不能作为 Stage 3 实施依据；必须补齐 spike 证据并经 boss 确认后改为「已定」。
