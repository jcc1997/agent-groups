> 2026-12-15 CR-002：容器/镜像/exec 能力已移出 v1，转 Stage Extra；review 中容器相关 as-built 为历史记录，已在 M6.8 清理。

> **2026-12-16 as-built 说明（先读）**：本目录 23 篇 review 的基线较早（2026-12-10 `beedc49`；2026-12-12 追加 Skills v2/flow 38），**未覆盖 2026-12-16 的 Stage 4 重构、M6 收口（M6.3b–M6.7、schema v8）与 M7 SECRETARY**；未另补 `flows/40–45` 与 `domains/nodes.md`。当前 as-built、验证与证据以 [`../README.md`](../README.md)、[`../M6-distributed-execution.md`](../M6-distributed-execution.md)、[`../M6-completion-plan.md`](../M6-completion-plan.md)、[`../M7-secretary.md`](../M7-secretary.md)、[`../evidence/README.md`](../evidence/README.md) 为准。本目录保留为历史 review 材料，不重写；**Stage 4 已于 2026-12-17 验收通过并关闭（Stage 5 进行中）**，见 [Stage 4 验收记录](../acceptance.md)。

# Stage 4 代码 Review 材料（索引）

- 对应提交：`1ffed9a`（Stage 4 整改后代码基线；其后 `d926cbd` 仅 E2E 去 flake 测试改动；2026-12-12 追加 Skills v2 实现，见各篇 as-built/flow 38）
- 用途：让 boss 在不逐行读完全部代码的情况下，能完成一次**有证据的代码 review**
- 定位：本目录是 Stage 4 的一部分（实现 + review），不是产品文档；产品使用见 [`../../guide/boss-usage.md`](../../guide/boss-usage.md)

## 怎么用

1. 先读 [`01-project-structure.md`](01-project-structure.md)：建立地图（仓库/包/入口/构建物/数据目录 + 附录 A 文件覆盖索引 + 附录 B 模块→文档映射）；
2. 再读 [`10-engineering-architecture.md`](10-engineering-architecture.md)：分层/依赖/端口/进程/并发/错误/事务 + **设计 vs 实现偏差**（所有偏差集中在这里有索引）；
3. 按兴趣看：
   - 首次进入：[`flows/39-flow-first-run-setup.md`](flows/39-flow-first-run-setup.md)（6 步引导 → 可选 leader/project → 完成标记）；
  - 运行主线：[`flows/30-flow-boot.md`](flows/30-flow-boot.md) → [`flows/31-flow-agent-create-start.md`](flows/31-flow-agent-create-start.md) → [`flows/32-flow-message-turn.md`](flows/32-flow-message-turn.md) → [`flows/35-flow-tools-mcp.md`](flows/35-flow-tools-mcp.md)；
   - 提示词 / skill（2026-12-14 已实现 4 层 + hybrid）：[`flows/38-flow-prompt-skill.md`](flows/38-flow-prompt-skill.md)（配置 → 四层组合 → runtime 注入，含 skill 管理边界）；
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
| flows/ | boot / agent-create-start / message-turn / approval-notice / acceptance / tools-mcp / storage-autogit / runtime-lifecycle / prompt-skill / first-run-setup（10 篇） |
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
- 测试：E2E 扩到 18 个 spec 文件 / 20 个用例（E1–E10 + T1 内嵌 SPA、T2 团队 API、T2-UI 团队 UI、T3 v1→v4 迁移、T4-OBS、T4-ADMIN、S1 Skills API/UI、T6 agent slug/name、T7 手动建项目），`make check`/`make e2e` 本地门禁；
- 文档：D2/D3/D4/D5 追加 as-built；本目录各篇对应代码更新为整改后实现（见每篇末尾"整改更新"）。

真机验证（[`../remediation/real-smoke.md`](../remediation/real-smoke.md)）：Claude/Codex 真实回合 PASS（PONG），Docker mount/clone PASS；DSH 需 model/provider 与凭据、Pi 无 CLI/凭据（外部阻塞，待 boss 提供）。

## 增补（2026-12-11/12）：提示词 / skill

- [`flows/38-flow-prompt-skill.md`](flows/38-flow-prompt-skill.md)：Skills v2 仓库/选择/默认项/删除 → hydration → 四层 `FinalInstructions` → `AgentSpec` → `prompt/` 产物 → 热更与 runtime 注入；
- [`domains/24-domain-agents.md`](domains/24-domain-agents.md)：§11 已重写为 Skills v2 实现（仓库/选择/默认/热更/边界），§9 #14–#18 关闭，补 app/sqlite/hub/runtime 测试；
- 2026-12-12 **Skills v2 实现**：DB v4 `skills` 表（seed 8 个中文 name）、boss HTTP CRUD、leader MCP `skill_list/get/create/update/delete`（工具面 61）、统一仓库 + 每个 leader 的已选独立、niuma 由 leader 选择并可热更（Stop→Start 保留 session）、删除/停用 hydration 跳过、创建 leader 默认项；Settings/Leader/Team 前端与 E2E 16-skills 已落地。

- 重构目标：[`remediation/prompt-skill-refactor.md`](../remediation/prompt-skill-refactor.md)
