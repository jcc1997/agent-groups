# v2 ADR 索引（Stage 2）

MVP 的 `docs/decisions/ADR-0001..0009` 是 v1 历史决策，不直接复用编号。

所有 ADR 必须先对照 [MVP 技术基线](MVP-BASELINE.md)，并在 ADR 开头写「MVP 实现事实」；没有这一步的 ADR 不接受评审。

| ADR | 主题 | 状态 |
|---|---|---|
| [ADR-v2-001](ADR-v2-001-hub-runtime.md) | hub runtime 选型 | 未决，待 spike |
| [ADR-v2-002](ADR-v2-002-agent-runtime.md) | agent runtime / DSH 接入方式 | 提议（Host-only 插件路径，待 spike） |
| [ADR-v2-003](ADR-v2-003-hub-agent-protocol.md) | hub ↔ agent adapter 协议 | 未决，待 spike |
| ADR-v2-004 | 存储 | 待写（MVP 是 node:sqlite WAL） |
| ADR-v2-005 | 日志 / trace / metrics | 待写 |
| ADR-v2-006 | 桌面外壳 | 待写 |
| ADR-v2-007 | 安装 / 签名 / 升级 | 待写 |
| ADR-v2-008 | 权限与安全 | 待写 |
| ADR-v2-009 | 成本控制 | 待写 |
| ADR-v2-010 | 数据目录 / 备份 / 迁移 | 待写 |

规则：ADR 状态为「提议」时不能作为 Stage 3 实施依据；必须补齐 spike 证据并经 boss 确认后改为「已定」。
