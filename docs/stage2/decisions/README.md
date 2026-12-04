# ADR 索引（Stage 2）

本目录只放当前 Stage 2 决策；MVP 历史决策和实现基线在 [`mvp/docs/mvp-final/decisions/`](../../../mvp/docs/mvp-final/decisions/README.md)，不属于当前决策。

每个 ADR 都包含「需要你拍板」；没有明确决策点的不进入本目录。

| ADR | 要决定什么 | 建议 | 状态 |
|---|---|---|---|
| [ADR-0001](ADR-0001-hub-runtime.md) | hub 用什么语言/运行时 | 先验证 Node 单二进制；不可接受再迁 Go | 未决 |
| [ADR-0002](ADR-0002-runtime-adapter-contract.md) | v1 runtime 范围、能否换 runtime、能力不足策略、适配器契约 | v1 先 DSH + 稳定适配器契约；不热换；能力不足显式标记 | 提议 |
| [ADR-0003](ADR-0003-hub-agent-transport.md) | hub 与 adapter 用什么传输 | 首版 unix socket JSONL；其他传输后续扩展 | 未决 |
| [ADR-0004](ADR-0004-storage.md) | 数据怎么存 | 继续 SQLite，按新对象模型重做 schema | 提议 |
| [ADR-0005](ADR-0005-observability.md) | 默认可观测做到哪 | 本地 trace/log；OTel 可选不默认 | 提议 |
| [ADR-0006](ADR-0006-desktop-shell.md) | 首版是否做桌面壳 | 首版浏览器；桌面壳后置 | 提议 |
| [ADR-0007](ADR-0007-install-upgrade.md) | 安装/签名/升级形态 | 单二进制 + 安装脚本；自动更新首版不做 | 未决 |
| [ADR-0008](ADR-0008-permissions-security.md) | 访问控制边界 | token 覆盖所有 HTTP/SSE/WS；不做账号/RBAC | 提议 |
| [ADR-0009](ADR-0009-cost-control.md) | 成本能力做到哪 | 首版只展示/提示，不做硬限额 | 提议 |
| [ADR-0010](ADR-0010-data-directory-backup-migration.md) | 数据目录/备份/迁移策略 | 保持目录结构，提供手动 backup/restore；迁移事务化 | 提议 |

## 文件

```text
docs/stage2/decisions/
  README.md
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
```
