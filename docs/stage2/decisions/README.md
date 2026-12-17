# ADR 索引（Stage 2）

本目录只放当前 Stage 2 决策；MVP 历史决策和实现基线在 [`mvp/docs/mvp-final/decisions/`](../../../mvp/docs/mvp-final/decisions/README.md)，不属于当前决策。

每个 ADR 都包含「需要你拍板」；没有明确决策点的不进入本目录。

> 2026-12-15：**Stage 2 因 CR-003 重新打开**；新增 ADR-0012（SECRETARY / site / 全局会议 / 自由知识目录）。ADR-0001–0011 仍有效，不重开。本轮状态见 [`../plan.md`](../plan.md)。
>
> 2026-12-16：**Stage 2–3 验收关闭**：ADR-0001–0013 全部已定；ADR-0012 经 boss 确认、Stage 3 CR-003 增量评审通过（Stage 2 关闭条件满足）；CR-004 后端 todos/相关清理纳入「Stage 4 重构」，旧数据不保留（仅测试数据，无需迁移兼容）。

| ADR | 要决定什么 | 建议 | 状态 |
|---|---|---|---|
| [ADR-0001](ADR-0001-hub-runtime.md) | hub 用什么语言/运行时 | Go（S1：内存/体积/启动优势明显；S2 验证真机链路） | 已定（Go，2026-12-07） |
| [ADR-0002](ADR-0002-runtime-adapter-contract.md) | v1 runtime 范围、能否换 runtime、适配器契约 | 4 种 runtime；统一契约；4 项能力硬要求（不做 capabilities 声明） | 已定（2026-12-07） |
| [ADR-0003](ADR-0003-hub-agent-transport.md) | hub 与 adapter 用什么传输 | 分层：hub↔adapter stdio JSONL；adapter↔runtime 原生协议 | 已定（2026-12-07） |
| [ADR-0004](ADR-0004-storage.md) | 数据怎么存 | 继续 SQLite，按新对象模型重做 schema | 已定（SQLite，2026-12-07） |
| [ADR-0005](ADR-0005-observability.md) | 默认可观测做到哪 | 本地 OTel（traces/metrics/logs）；无云遥测 | 已定（本地 OTel，2026-12-07） |
| [ADR-0006](ADR-0006-desktop-shell.md) | 首版是否做桌面壳 | 不做桌面壳；浏览器 + 本地服务 | 已定（不做，2026-12-07） |
| [ADR-0007](ADR-0007-install-upgrade.md) | 安装/签名/升级形态 | 单二进制 + 安装脚本；自动更新首版不做 | 已定（方案 A，2026-12-07） |
| [ADR-0008](ADR-0008-permissions-security.md) | 访问控制边界 | token 覆盖所有 HTTP/SSE/WS；不做账号/RBAC | 已定（token-only，2026-12-07） |
| [ADR-0009](ADR-0009-cost-control.md) | 成本能力做到哪 | 首版不做（1.0 后再说） | 已定（首版不做） |
| [ADR-0010](ADR-0010-data-directory-backup-migration.md) | 数据目录/版本管理 | 不做备份；整个数据目录自动 git commit（无 remote）；无手动 backup | 已定（自动 git，2026-12-07） |
| [ADR-0011](ADR-0011-hub-node-execution.md) | Hub/Node 分布式执行与放置 | Hub 控制面 + ag-node 执行面；WSS；session 原生；不做 run 调度 | 已定，S4/S5 证据通过（2026-12-15） |
| [ADR-0012](ADR-0012-secretary-site-presence.md) | CR-003：全局 SECRETARY、site/currentRoom 在场模型、room kinds 与全局会议、自由文档记忆 | 全局唯一 `role=secretary`；site=currentRoomId 仅决定实时投递；boss/leader/office/meeting/acceptance 五类 room；membership 决定读写；会议 request→confirm→close；删除 `boss_memories`，文档目录替代 DB 记忆 | **已定（2026-12-15）；随 Stage 2–3 验收关闭（2026-12-16）；M7 主体已落、E2E 29/29 通过（2026-12-16，归 Stage 4 重构）；M6+M7 已随 Stage 4 验收通过（2026-12-17）** |
| [ADR-0013](ADR-0013-cards-as-messages.md) | CR-004：卡片是消息还是独立 todo 实体 | 卡片即特殊消息；删除 todos domain/table；多未决卡并存、全部展示；待办为派生视图 | **已定（2026-12-15）；已实现（2026-12-16 Stage 4 重构；E2E 29/29 通过）；2026-12-17 随 Stage 4 验收通过** |

> 2026-12-04：ADR 收敛到评审版；0009 已定（首版不做成本）。
> 2026-12-07：**ADR-0001–0010 全部已定**（boss 确认）。S1/S2 spike 证据见 `docs/stage2/spikes/`；Stage 2 出口条件满足。
> 2026-12-15：**CR-001 重开完成**：ADR-0011 已定，S4/S5 通过。
> 2026-12-15：**CR-003 再次重开**：ADR-0012 已定（设计决策；实施归 Stage 4 M7，待 M6 后）；Stage 2 状态改为重新打开。
> 2026-12-16：**Stage 1–3 验收关闭**：Stage 2 关闭条件（ADR-0012 经 boss 确认 + Stage 3 CR-003 增量通过）已满足；M6/M7 实施归 Stage 4（M7 待 M6 后）；CR-004 后端 todos/相关清理纳入 2026-12-16 启动的「Stage 4 重构」，旧数据不保留（均为测试数据）。
>
> 2026-12-16（Stage 4 重构）：M7 主体已落、E2E 29/29 通过；CR-004 后端清理已实现。
>
> 2026-12-17：**M6+M7 已随 Stage 4 验收通过；Stage 4 已关闭，Stage 5 进行中**。ADR 决策内容不变。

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
  ADR-0011-hub-node-execution.md
  ADR-0012-secretary-site-presence.md
  ADR-0013-cards-as-messages.md
```
