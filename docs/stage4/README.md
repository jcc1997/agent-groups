# Stage 4 按里程碑重建

设计依据：[`docs/stage3/README.md`](../stage3/README.md)（D1–D8 含 CR-003 增量，**已验收；Stage 3 于 2026-12-16 关闭**）+ ADR-0001–0013。
仓库根目录即产品代码目录（不另起仓库、不建 `app/`）。

> **2026-12-16：Stage 1–3 已验收关闭；boss 启动「Stage 4 重构」（进行中，尚未完成）**——以 Stage 1 原型为前端还原基准，后端按 M7 SECRETARY + CR-004（todos 及相关清理）一并重构；旧数据不保留/丢弃（均为测试数据，无需迁移兼容）。保留 M0–M5 既有 as-built 与 M6.3 已落状态；顺序仍为 M6 → M7 SECRETARY → Stage 5，**Stage 4 在 M6 + M7 完成前不关闭，Stage 5 不开始**。

> **2026-12-15 CR-003（SECRETARY，纳入 v1）**：Stage 2–4 重新打开（reopened for CR-003）。新增 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[M7 SECRETARY](M7-secretary.md)；v1 收口顺序改为 **M6 分布式执行 → M7 SECRETARY → Stage 5**；**Stage 4 在 M7 完成前不关闭**。Stage1 角色/房间/交互与 D1–D8 设计增量并行更新；2026-12-16 已验收关闭 Stage 1–3。

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 工程底座：hub 可启动、`/health`、`/meta`、SQLite 迁移、`config.toml`、boss token、MCP endpoint 骨架 | ✅ 2026-12-09 |
| M1 | 引导/设置 + runtime 检测 + agents/rooms/delivery 底座 + DSH 控制面（真实 Host/插件/MCP 已验证；模型回合待凭据手工 smoke） | ✅ 2026-12-09 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox + SSE（E2E E1/E2/E4 绿） | ✅ 2026-12-09 |
| M3 | 验收闭环（E2E E5 绿：验收房间 + 图 board/approval + 需求关闭） | ✅ 2026-12-09 |
| M4 | 项目/需求/任务/知识库/白板/容器 + Codex/Claude/Pi adapter（DSH/Claude/Codex 真机单回合 smoke PASS；Pi 待凭据） | ✅ 2026-12-09 |
| M5 | 会议 + 自动 git + tmp 输出策略 + SPA 内嵌 + 设置收尾（E2E E6–E10 绿） | ✅ 2026-12-09 |
| **M6** | **Hub–Node 分布式执行（异地部署/Node/放置/休眠/replay）** | **进行中（2026-12-16：M6.3 第一片已落——placement API / Node Executor / 协议 v1 / `test/distributed` F1–F4 通过；UI 节点选择、M6.3b、M6.4–M6.7 未做）；范围不变，纳入 Stage 4 重构** |
| **M7** | **SECRETARY（CR-003：全局秘书、boss room、multi-leader meeting、site、自由知识目录）** | **设计已验收（2026-12-16）；待实施（M6 后，纳入 Stage 4 重构）；前置 M6；见 [M7-secretary.md](M7-secretary.md)** |

当前质量门槛：`make check` 绿（2026-12-16 复跑）；`make e2e` **as-built 21 个用例**（原 22 去掉容器 E7；含 setup、Skills v2、agent slug/name、全局提示词、执行节点管理；2026-12-16 复跑 21/21）；M6.3 第一片 headless `node test/distributed/run.mjs` **F1–F4 ALL PASS**（真实二进制 + 独立 Node 进程，fake runtime；见 [test/distributed/README.md](../../test/distributed/README.md)）。**M7 的 onboarding 8 步/秘书/会议/site/知识目录用例是计划（未运行）**，见 D6 §15；M7 实施时改写 E1/E10 并新增用例后重新计数。

**2026-12-14 重新打开 Stage 4**：新增 M6 异地部署/多执行节点。M0–M5 不回归；M6 完成前 Stage 4 不标记完成，Stage 5 不开始。

**2026-12-15 CR-003（SECRETARY，纳入 v1）**：新增 M7；M6 + M7 完成后 Stage 4 才关闭，Stage 5 才开始。设计与完整讨论见 [CR-003](../changes/CR-003-secretary-role.md)。

**CR-003 重新打开范围**：角色（全局 secretary）、room kinds（boss/leader/office/meeting/acceptance）、site/currentRoom、大会（多 leader 全局会议）、记忆（自由文档，删除 `boss_memories`）、审计（delegatedBy）、onboarding 8 步与 UI；对应 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、D1/D2/D3/D4/D5/D6/D7/D8 增量与 [M7](M7-secretary.md)。M6 范围不变，只做分布式执行；M7 在其后。

**CR-004（2026-12-15；2026-12-16 确认纳入 Stage 4 重构）**：卡片即消息、todos domain/表删除；Stage1 文档与原型已验收（2026-12-16）；**后端 todos 及相关清理全面纳入本次「Stage 4 重构」一并完成，不单独排期**；旧数据不保留（均为测试数据，无需迁移兼容）。见 [CR-004](../changes/CR-004-cards-as-messages.md) / [ADR-0013](../stage2/decisions/ADR-0013-cards-as-messages.md)。

里程碑记录：

- [M0-engineering-foundation.md](M0-engineering-foundation.md)
- [M7-secretary.md](M7-secretary.md)

## M6

- 计划：[M6-distributed-execution.md](M6-distributed-execution.md)
- 技术：[D8](../stage3/D8-hub-node-execution.md)
- Flow 验收不走 UI；UI 仍用现有 Playwright 回归。
- M6.3 第一片 headless harness：[`test/distributed/README.md`](../../test/distributed/README.md)（`node test/distributed/run.mjs`，F1–F4）。

## M7

- 计划/验收：[M7-secretary.md](M7-secretary.md)
- 决策：[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[CR-003](../changes/CR-003-secretary-role.md)
- 技术：[D1](../stage3/D1-architecture-overview.md)、[D3 §13](../stage3/D3-tools-api-contracts.md)、[D4 §9](../stage3/D4-storage-autogit.md)、[D5 §14](../stage3/D5-observability-security-packaging.md)、[D6 §15](../stage3/D6-testing-ci-frontend.md)、[D2 §15](../stage3/D2-runtime-adapters.md)、[D8 §17](../stage3/D8-hub-node-execution.md)
- 前置：M6 完成；M7 完成前 Stage 4 不关闭，Stage 5 不开始。

## 代码 review 材料（review/）

Stage 4 = 实现 + boss 代码 review。review 导航见 [`review/README.md`](review/README.md)：项目结构/文件覆盖索引、工程架构（含设计 vs 实现偏差）、构建与交付、共享底座、9 个业务域、9 条运行流程、文档与测试覆盖。Skills v2 实现追加于 2026-12-12（DB v4/HTTP/MCP/UI/E2E）。

> **2026-12-15 CR-002**：容器/镜像/exec 能力移出 v1，转入 Stage Extra；M6.8 已完成清理（工具 61→52、schema v6 删表、UI/测试/文档移除）；下面 as-built 中涉及容器的内容是历史记录，不属于 v1。

## 进程模型变更（2026-12-09，v0.3；2026-12-14 M6 目标为 hub + node + agent）

- 取消 adapter 子进程与 `agent-groups adapter` 子命令；进程只剩两类：**hub 进程 + agent 进程**（dsh / codex / claude / pi 本体）。
- codex/claude/pi 的协议 driver 在 hub 进程内（每 agent 一个 goroutine，manager↔driver 走进程内 io.Pipe 帧）；DSH 仍是 hub 内控制面 + dsh 进程内插件。
- 设计披露：D2 v0.3 §1.1/§1.1.1（三方案对比与结论）、ADR-0003 修订记录（含原决策缺口与回退条件）。
- 验证：`go test ./...` 绿、`go test -race ./internal/runtime/...` 绿；E2E E1–E10 全绿；真实 Claude/Codex 单回合经 in-process driver 通过；真实 DSH+插件+HTTP MCP 回归通过。真实 Pi 仍待凭据。

## 已知限制 / 外部阻塞（2026-12-10 整改后）

1. **DSH 真机**：代码已 fail-fast（缺 model/provider → `RUNTIME_CONFIG_REQUIRED`），但本机无 provider key 环境，真实模型回合无法验证——需 boss 提供凭据或批准例外；
2. **Pi 真机**：本机无 `pi` CLI/凭据，未验证——需安装+凭据或批准例外；
3. **远端 CI**：本地 `make check`（PR：gofmt/vet/单元/前端 typecheck）与 `make e2e`（main：build+Playwright 21 用例）已就绪，但未接远端 runner（是否本轮接入由 boss 决定）；
4. token 丢失无 CLI 找回/重置（DB 只存哈希），只能重置数据目录（Stage 5 补 `agent-groups token` 类命令）；
5. 安装脚本/签名/公证/自动更新/nightly 仍按 D5/D6 延后到对外前；
6. `make build` 才会把 SPA 构建产物嵌入二进制（裸 `go build` 会 503 WEB_NOT_BUILT）；
7. （历史，CR-002 已处理）容器/镜像/exec 已移出 v1 并在 M6.8 清理；不再属于 v1 能力或已知限制；
8. 4 runtime 的「原生 skill 发现」未实现：Skills v2 由平台统一仓库选择并注入 system prompt（DB v4 + HTTP/MCP + UI，D2/D3/D4 已记录）；版本/来源、文件导入仍按 B2/B3 待确认；DSH provider 目前只能通过 `PATCH /agents/{id}/config` 设置（UI 未暴露 provider 输入）。
