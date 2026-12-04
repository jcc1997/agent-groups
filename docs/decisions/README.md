# ADR 文档目录

## 编号规则

- `ADR-0001`–`ADR-0009`：MVP 历史决策，作为证据保留，不作为当前产品实施依据；
- `ADR-0010`–`ADR-0019`：Stage 2 技术决策，编号连续，不另起 v2 命名空间；
- 每个 Stage 2 ADR 必须写「MVP 实现事实」和「需要你拍板」；没有明确决策点的文档不进入 ADR 目录。

## Stage 2：需要拍板的 ADR

| ADR | 要决定什么 | 选项 | 建议 | 状态 |
|---|---|---|---|---|
| [ADR-0010](ADR-0010-hub-runtime.md) | hub 用什么语言/运行时重写 | Node/TS 继续、Go、Rust | 先验证 Node 单二进制；若打包不可接受再迁 Go | 未决 |
| [ADR-0011](ADR-0011-runtime-adapter-contract.md) | v1 支持哪些 runtime、agent 能否换 runtime、能力不足怎么处理、适配器契约 | DSH 先做/DSH+Codex/四个全做；不可换/可换；报错/降级；沿用 AgentRuntime 端口/统一 send | 先定契约；v1 先 DSH + 适配器接口；不允许已创建 agent 热换 runtime；能力不足显式标记 | 提议 |
| [ADR-0012](ADR-0012-hub-agent-transport.md) | hub 与 agent adapter 用什么传输 | unix socket JSONL、stdio JSON-RPC、HTTP/SSE | 本地单机继续 unix socket JSONL；其他传输后续扩展 | 未决 |
| [ADR-0013](ADR-0013-storage.md) | v2 数据怎么存 | SQLite、文件+事件日志、嵌入式 KV | 继续 SQLite，按新对象模型重做 schema | 提议 |
| [ADR-0014](ADR-0014-observability.md) | 默认可观测做到哪 | 本地 trace/log、OTel、普通日志 | 默认本地 trace/log；OTel 可选不默认 | 提议 |
| [ADR-0015](ADR-0015-desktop-shell.md) | 首版是否做桌面壳 | 浏览器+本地服务、Tauri/原生壳、仅服务器 | 首版浏览器；桌面壳后置 | 提议 |
| [ADR-0016](ADR-0016-install-upgrade.md) | 安装/签名/升级形态 | 单二进制+安装脚本、包管理器、容器 | 单二进制+安装脚本；自动更新首版不做 | 未决 |
| [ADR-0017](ADR-0017-permissions-security.md) | 访问控制边界 | token+localhost、账号/RBAC、完整 OAuth | token 覆盖所有 HTTP/SSE/WS；不做账号/RBAC | 提议 |
| [ADR-0018](ADR-0018-cost-control.md) | 成本能力做到哪 | 只展示、预算告警、硬限额 | 首版只展示/提示，不做硬限额 | 提议 |
| [ADR-0019](ADR-0019-data-directory-backup-migration.md) | 数据目录/备份/迁移策略 | 手动备份恢复、自动定时备份、云端 | 保持目录结构，提供手动 backup/restore；迁移事务化 | 提议 |

## 文件目录

```text
docs/decisions/
  README.md
  MVP-BASELINE.md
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

## 历史 ADR（MVP）

这些是 MVP 过程记录，不是 Stage 2 待决策项：

- `ADR-0001` 房间是聚合根
- `ADR-0002` 投递三种模式
- `ADR-0003` DSH Web 网关——**历史废弃**，MVP 最终实现是 Host-only 插件
- `ADR-0004` 会话所有权
- `ADR-0005` SQLite
- `ADR-0006` leader 原生聊天 UI
- `ADR-0007` 四种房间
- `ADR-0008` 待办类型与知会
- `ADR-0009` 白板 block Markdown
