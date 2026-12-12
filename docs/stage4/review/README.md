# Stage 4 代码 Review 材料（索引）

- 对应提交：`1ffed9a`（Stage 4 整改后代码基线；其后 `d926cbd` 仅 E2E 去 flake 测试改动）（2026-12-10 工作区；代码状态 = Stage 4 交付；2026-12-11 补 `flows/38` 与 `domains/24` §11，代码基线不变）
- 用途：让 boss 在不逐行读完全部代码的情况下，能完成一次**有证据的代码 review**
- 定位：本目录是 Stage 4 的一部分（实现 + review），不是产品文档；产品使用见 [`../../guide/boss-usage.md`](../../guide/boss-usage.md)

## 怎么用

1. 先读 [`01-project-structure.md`](01-project-structure.md)：建立地图（仓库/包/入口/构建物/数据目录 + 附录 A 文件覆盖索引 + 附录 B 模块→文档映射）；
2. 再读 [`10-engineering-architecture.md`](10-engineering-architecture.md)：分层/依赖/端口/进程/并发/错误/事务 + **设计 vs 实现偏差**（所有偏差集中在这里有索引）；
3. 按兴趣看：
   - 运行主线：[`flows/30-flow-boot.md`](flows/30-flow-boot.md) → [`flows/31-flow-agent-create-start.md`](flows/31-flow-agent-create-start.md) → [`flows/32-flow-message-turn.md`](flows/32-flow-message-turn.md) → [`flows/35-flow-tools-mcp.md`](flows/35-flow-tools-mcp.md)；
   - 提示词 / skill：[`flows/38-flow-prompt-skill.md`](flows/38-flow-prompt-skill.md)（配置 → 六层组合 → runtime 注入，含 skill 管理边界）；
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
| flows/ | boot / agent-create-start / message-turn / approval-notice / acceptance / tools-mcp / storage-autogit / runtime-lifecycle / prompt-skill（9 篇） |
| [40-docs-and-tests.md](40-docs-and-tests.md) | 文档体系与一致性检查点、测试/E2E 覆盖、CI 现状与缺口 |

## 覆盖声明

- 附录 A 按目录列出 `cmd/ internal/ web/src plugins/dsh test/` 下全部手写源文件（排除 `node_modules`、构建产物、`webdist/files`）；
- 所有目录/文件在附录 B 都有对应 review 文档；没有"没人负责"的代码目录；
- 文档本身（README/guide/stage1–4/ROADMAP）在 40 号文档里 review。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

Stage 4 曾于 review 时判定未通过（D1–D6 规格缺项）；已按 [`../remediation/gap-register.md`](../remediation/gap-register.md) 整改完成并重跑：

- 产品能力：niuma 团队/worker_*、room_enter、task_*、workspace 域（repo/worktree/runtime cwd、容器 mount/clone/端口）、需求 cancel/reopen、Leader 配置页/团队 UI、未回复链路；
- 可靠性：数据目录锁、MCP 超时/QPS/session、delivery 持久化/重试/batchLimit/窗口、SSE resync、Origin、tmp/日志清理、git 快照/gc、DB `.bak`；
- 可观测：OTel spans/traceparent、turn 记录、metrics、`hub.log`、`/meta.obs`；
- 测试：E2E 扩到 15 个 spec 文件 / 16 个用例（E1–E10 + T1 内嵌 SPA、T2 团队 API、T2-UI 团队 UI、T3 v1→v2 迁移、T4-OBS、T4-ADMIN），`make check`/`make e2e` 本地门禁；
- 文档：D2/D3/D4/D5 追加 as-built；本目录各篇对应代码更新为整改后实现（见每篇末尾"整改更新"）。

真机验证（[`../remediation/real-smoke.md`](../remediation/real-smoke.md)）：Claude/Codex 真实回合 PASS（PONG），Docker mount/clone PASS；DSH 需 model/provider 与凭据、Pi 无 CLI/凭据（外部阻塞，待 boss 提供）。

## 增补（2026-12-11/12）：提示词 / skill

- 新增 [`flows/38-flow-prompt-skill.md`](flows/38-flow-prompt-skill.md)：配置 → effectiveConfig（一般字段继承；skills 当前实现仍并集，2026-12-12 需求已改无继承）→ 六层 `FinalInstructions` → `AgentSpec` → `prompt/` 产物 → DSH/Claude/Pi/Codex 注入，附 skill 管理边界与 review 疑点；
- [`domains/24-domain-agents.md`](domains/24-domain-agents.md)：修正“提示词/skills 未实现”旧结论（B1–B3 已落地），增补 §11「提示词与 skill 管理」，同步“不做什么”与设计偏差 #1–#3（niuma 工具/一般配置继承已关闭；skills 继承按 2026-12-12 改为无继承，实现待修）；
- 测试补 `internal/domain/agents/config_test.go`（skill 校验/解析/继承/FinalInstructions 顺序）；E2E 未直接断言 prompt 内容，Skills 编辑无 E2E（已登记缺口）。
- 2026-12-12 boss 裁定：leader/niuma 的 skills **无继承关系**（各自独立）；**每个 leader 有独立 skill 仓库**（创建时复制平台默认，leader 之间不共享；先选 leader，列表 + 搜索 + 详情编辑；leader 只改自己创建的、boss 改所有；允许删除）、leader 的已选 skills 由人配置、niuma 从所属 leader 仓库选且可改并热更、取消推荐组合、创建 leader 默认选中（21 B6–B13）。需求文档与 stage1 原型已更新；实现无仓库/热更、仍保留推荐组合与 skills 并集，登记为 [24-domain-agents §9 #14–#18](domains/24-domain-agents.md) 待修。
