# Stage 4 代码 Review 材料（索引）

- 对应提交：`beedc49`（2026-12-10 工作区；代码状态 = Stage 4 交付）
- 用途：让 boss 在不逐行读完全部代码的情况下，能完成一次**有证据的代码 review**
- 定位：本目录是 Stage 4 的一部分（实现 + review），不是产品文档；产品使用见 [`../../guide/boss-usage.md`](../../guide/boss-usage.md)

## 怎么用

1. 先读 [`01-project-structure.md`](01-project-structure.md)：建立地图（仓库/包/入口/构建物/数据目录 + 附录 A 文件覆盖索引 + 附录 B 模块→文档映射）；
2. 再读 [`10-engineering-architecture.md`](10-engineering-architecture.md)：分层/依赖/端口/进程/并发/错误/事务 + **设计 vs 实现偏差**（所有偏差集中在这里有索引）；
3. 按兴趣看：
   - 运行主线：[`flows/30-flow-boot.md`](flows/30-flow-boot.md) → [`flows/31-flow-agent-create-start.md`](flows/31-flow-agent-create-start.md) → [`flows/32-flow-message-turn.md`](flows/32-flow-message-turn.md) → [`flows/35-flow-tools-mcp.md`](flows/35-flow-tools-mcp.md)；
   - 业务闭环：[`flows/33-flow-approval-notice.md`](flows/33-flow-approval-notice.md)、[`flows/34-flow-acceptance.md`](flows/34-flow-acceptance.md)；
   - 业务域：[`domains/`](domains/)（每篇含"能力→代码位置"映射，system/workspace 也按实际能力位置 review）；
   - 共享底座：[`12-shared-platform.md`](12-shared-platform.md)；构建交付：[`11-build-and-delivery.md`](11-build-and-delivery.md)；
   - 文档与测试：[`40-docs-and-tests.md`](40-docs-and-tests.md)。
4. 每篇末尾有"review 关注点/风险"和"设计 vs 实现偏差"，可以直接当作提问清单。

## 约定

- 引用代码用 `文件:函数`，**不写行号**（避免文档漂移）；对应提交见每篇头部；
- 描述的是**当前实现**，不是设计意图；偏差显式列出；
- 不确定项标 `待核对`（作者不应猜）；
- 本目录不修改代码，仅用于 review。

## 文档清单

| 文档 | 范围 |
|---|---|
| [01-project-structure.md](01-project-structure.md) | 仓库/包/分层/入口/构建物/数据目录 + 文件覆盖索引 + 模块映射 |
| [10-engineering-architecture.md](10-engineering-architecture.md) | 分层与依赖规则、端口、进程模型、并发/锁、错误模型、数据所有权/事务、设计偏差 |
| [11-build-and-delivery.md](11-build-and-delivery.md) | 构建链、生成物/嵌入、可复现、运行配置、版本/迁移/升级、交付缺口 |
| [12-shared-platform.md](12-shared-platform.md) | config、token/auth、eventbus、SQLite 引擎/迁移/事务、HTTP/SSE/MCP 传输、日志与观测、id |
| domains/ | work / rooms / delivery / todos / agents / workspace / knowledge / whiteboard / system（9 篇） |
| flows/ | boot / agent-create-start / message-turn / approval-notice / acceptance / tools-mcp / storage-autogit / runtime-lifecycle（8 篇） |
| [40-docs-and-tests.md](40-docs-and-tests.md) | 文档体系与一致性检查点、测试/E2E 覆盖、CI 现状与缺口 |

## 覆盖声明

- 附录 A 按目录列出 `cmd/ internal/ web/src plugins/dsh test/` 下全部手写源文件（排除 `node_modules`、构建产物、`webdist/files`）；
- 所有目录/文件在附录 B 都有对应 review 文档；没有"没人负责"的代码目录；
- 文档本身（README/guide/stage1–4/ROADMAP）在 40 号文档里 review。
