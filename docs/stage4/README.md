# Stage 4 按里程碑重建

设计依据：[`docs/stage3/README.md`](../stage3/README.md)（D1–D8 含 CR-003 增量，**已验收；Stage 3 于 2026-12-16 关闭**）+ ADR-0001–0013。
仓库根目录即产品代码目录（不另起仓库、不建 `app/`）。

> **2026-12-17：Stage 4 已验收关闭（Stage 5 进行中）**——boss 验收通过：「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」；验收记录见 [acceptance.md](acceptance.md)。Stage 1–4 均已验收关闭；Stage 5 于 2026-12-17 启动（见 [docs/stage5/README.md](../stage5/README.md) §0.0）。Stage 4 交付：M0–M5 + Stage 4 重构（M7 SECRETARY + CR-004 + 前端还原）+ M6.3b–M6.7（含 2026-12-17 跨机 Hub↔Node 补验 C1–C5）；`make check`/`go test ./... -count=1` 绿、E2E 29/29、distributed F1–F11 本地/远程 ALL PASS、F12 真实 Claude PASS；已知边界随验收接受、由 Stage 5 自举/发布处理（见文末）。

> **2026-12-15 CR-003（SECRETARY，纳入 v1）**：Stage 2–4 重新打开（reopened for CR-003）。新增 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[M7 SECRETARY](M7-secretary.md)；v1 收口顺序改为 **M6 分布式执行 → M7 SECRETARY → Stage 5**；**Stage 4 在 M7 完成前不关闭**。Stage1 角色/房间/交互与 D1–D8 设计增量并行更新；2026-12-16 已验收关闭 Stage 1–3。

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 工程底座：hub 可启动、`/health`、`/meta`、SQLite 迁移、`config.toml`、boss token、MCP endpoint 骨架 | ✅ 2026-12-09 |
| M1 | 引导/设置 + runtime 检测 + agents/rooms/delivery 底座 + DSH 控制面（真实 Host/插件/MCP 已验证；模型回合待凭据手工 smoke） | ✅ 2026-12-09 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox + SSE（E2E E1/E2/E4 绿） | ✅ 2026-12-09 |
| M3 | 验收闭环（E2E E5 绿：验收房间 + 图 board/approval + 需求关闭） | ✅ 2026-12-09 |
| M4 | 项目/需求/任务/知识库/白板/容器 + Codex/Claude/Pi adapter（DSH/Claude/Codex 真机单回合 smoke PASS；Pi 待凭据） | ✅ 2026-12-09 |
| M5 | 会议 + 自动 git + tmp 输出策略 + SPA 内嵌 + 设置收尾（E2E E6–E10 绿） | ✅ 2026-12-09 |
| **M6** | **Hub–Node 分布式执行（异地部署/Node/放置/休眠/replay）** | **✅ 已验收通过（2026-12-17）**：M6.3b 清理 / M6.4 sleep-wake / M6.5 schema v8 seq-replay-离线排队 / M6.6 reconcile-revoke-安全部署文档 / M6.7 远程 Linux/跨机补验均完成；`test/distributed` F1–F11 本地 64.7s / 远程 49.7s ALL PASS（`--strict`），2026-12-17 跨机 Hub↔Node（SSH 反向同端口隧道）C1–C5 ALL PASS 112.2s，F12 真实 Claude sleep→wake 同 session PASS；证据见 [M6](M6-distributed-execution.md)、[evidence](evidence/README.md) |
| **M7** | **SECRETARY（CR-003：全局秘书、boss room、multi-leader meeting、site、自由知识目录）** | **✅ 已验收通过（2026-12-17；Stage 4 重构）**：W1–W11 主体实现（schema v7；M6.5 起 v8 / site×delivery / secretary 单例 / 8 步 onboarding / boss room / 全局会议 / 知识目录 / 审计 / 前端还原）；E2E 29/29 passed；见 [M7-secretary.md](M7-secretary.md) |

当前质量门槛（2026-12-16 Stage 4 重构 + M6 收口后）：

- **`make check` 绿**（`247d5f7`）；**`go test ./... -count=1` 全绿**；`gofmt`/`go vet` 干净；`go build ./...` 通过；**`make build` 可用**；`tokens.css` 与原型 diff 为空；`pnpm audit:spacing` 通过；
- **E2E 全量 29/29 passed（2026-12-16，23 个 spec 文件 / 29 tests，1.2m，exit 0；schema v8 适配后，单 runner）**：`make build` 后 `E2E_HUB_PORT=45995 E2E_WEB_PORT=5273 npx playwright test`；旧 21 条已按新 IA/契约重写/扩展为 29 条，覆盖 8 步 onboarding + 06 必选 secretary、Leader 房/审批/验收、meeting request→confirm 自动跳→多 leader/site→close 回位、Secretary tab/boss room/site/SitePanel、@Secretary 冷召回+/skill、Settings Secretary、autogit/restart/embedded/migration v1→v8/team/office/OBS/ADMIN/skills/names/project/prompts/nodes；
- **`test/distributed` F1–F11 ALL PASS**：本地 64.7s、远程 Linux（`ssh cloud`，OpenCloudOS 9.4，单 runner 同机 hub+5 nodes）49.7s，均 `--strict`、leftover processes none；schema v8 持久 seq/replay 已覆盖（[test/distributed/README.md](../../test/distributed/README.md)、[evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)）；
- **M6.7 跨机 Hub↔Node 补验 PASS（2026-12-17）**：Mac 本机 Hub ↔ `ssh cloud` Linux Node，经 `ssh -N -R 46321:127.0.0.1:46321 cloud` 同端口隧道跑真实 WSS/MCP；**C1–C5 ALL PASS，112.2s**（join/online → 远端 leader 执行/回复落库 → stop/restart 同 session → idle sleep/wake 同 session → revoke 退出/旧 token 401），fake runtime 仅远程；证据 [evidence/M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)、脚本 `test/distributed/cross-machine.mjs`；
- **M6-F12 真实 runtime smoke PASS（仅 Claude Code）**：本机真实 ag-node 上 sleep→wake 同 session 并召回上一轮 marker（[evidence/F12-real-runtime.md](evidence/F12-real-runtime.md)）；
- 非阻塞观察 / 已知后置：SQLite 并发/快照锁偶发——并发两个 E2E runner 时曾 busy（建议单 runner）；最终验收期间 lead 单 runner 跑 `make e2e` 时 `08-autogit` 曾 1 次 `database is locked (517)`（HTTP 500 INTERNAL），立即复跑 **29/29 passed**，属已知偶发、非本次功能回归，列为后续硬化项（尚未修复）；MCP 1KB 截断需读 tmp；远程 tmp 跨机传输留 Stage 5；远程 Linux 单 runner 验收为同机 hub+5 nodes + fake runtime（未跑远程真实 claude）；跨机 Hub↔Node 已单独补验（Mac Hub ↔ 远程 Linux Node，SSH 反向同端口隧道，C1–C5 ALL PASS，fake runtime；**公网直连 TLS/WSS 证书验证、跨机真实模型、跨机 F6–F8 故障注入仍未做**）；F12 只测 Claude（Codex/DSH/Pi 未跑，Pi 外部阻塞）；ack 丢失短路由 Go fake-WS 覆盖、`cancel` 帧 harness 未单独断言；TLS 反代/守护进程为部署文档示例，真实证书/安装器/token 轮换/HA 留 Stage 5；Cmd+K 知识全文、图片/消息富文本 token 后置；旧 `/tmp/ag-s4` 残留进程未动。

**2026-12-14 重新打开 Stage 4**：新增 M6 异地部署/多执行节点。M0–M5 不回归；M6 完成前 Stage 4 不标记完成，Stage 5 不开始。

**2026-12-15 CR-003（SECRETARY，纳入 v1）**：新增 M7；M6 + M7 完成后 Stage 4 才关闭，Stage 5 才开始。设计与完整讨论见 [CR-003](../changes/CR-003-secretary-role.md)。

**CR-003 重新打开范围**：角色（全局 secretary）、room kinds（boss/leader/office/meeting/acceptance）、site/currentRoom、大会（多 leader 全局会议）、记忆（自由文档，删除 `boss_memories`）、审计（delegatedBy）、onboarding 8 步与 UI；对应 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、D1/D2/D3/D4/D5/D6/D7/D8 增量与 [M7](M7-secretary.md)。M6 范围不变，只做分布式执行；M7 在其后。

**CR-004（2026-12-15；2026-12-16 已实现；2026-12-17 随 Stage 4 验收通过）**：卡片即消息、todos domain/表/API/SSE/tool/one-pending 已全删；消息派生 `card` 投影与多未决卡、`pending_cards`；E2E 29/29 通过；旧数据不保留（均为测试数据，无需迁移兼容）。见 [CR-004](../changes/CR-004-cards-as-messages.md) / [ADR-0013](../stage2/decisions/ADR-0013-cards-as-messages.md)。

里程碑记录：

- [acceptance.md](acceptance.md) — **Stage 4 验收记录（已验收关闭，2026-12-17）**
- [M0-engineering-foundation.md](M0-engineering-foundation.md)
- [M6-completion-plan.md](M6-completion-plan.md)
- [M7-secretary.md](M7-secretary.md)

## M6

- 计划/收口：[M6-distributed-execution.md](M6-distributed-execution.md)、[M6-completion-plan.md](M6-completion-plan.md)
- 技术：[D8](../stage3/D8-hub-node-execution.md)
- 证据：[evidence/README.md](evidence/README.md)（[M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)、[M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)、[F12-real-runtime.md](evidence/F12-real-runtime.md)）
- Flow 验收不走 UI；UI 仍用 Playwright E2E 29/29 回归。
- headless harness：[`test/distributed/README.md`](../../test/distributed/README.md)（`node test/distributed/run.mjs`，F1–F11 ALL PASS）。
- 实施状态：M6.1–M6.7 实现+验证完成（2026-12-16），**已随 Stage 4 验收通过（2026-12-17）**；M6.8（容器清理）已于 2026-12-15 完成。

## M7

- 计划/验收：[M7-secretary.md](M7-secretary.md)
- 决策：[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[CR-003](../changes/CR-003-secretary-role.md)
- 技术：[D1](../stage3/D1-architecture-overview.md)、[D3 §13](../stage3/D3-tools-api-contracts.md)、[D4 §9](../stage3/D4-storage-autogit.md)、[D5 §14](../stage3/D5-observability-security-packaging.md)、[D6 §15](../stage3/D6-testing-ci-frontend.md)、[D2 §15](../stage3/D2-runtime-adapters.md)、[D8 §17](../stage3/D8-hub-node-execution.md)
- 前置：M6 完成（已满足）；M7 已随 Stage 4 验收通过（2026-12-17）。
- 实施状态：W1–W11 主体已落（2026-12-16），**已随 Stage 4 验收通过（2026-12-17）**；as-built 与边界见 [M7-secretary.md](M7-secretary.md) 状态头。

## 代码 review 材料（review/）

Stage 4 = 实现 + boss 代码 review。review 导航见 [`review/README.md`](review/README.md)：项目结构/文件覆盖索引、工程架构（含设计 vs 实现偏差）、构建与交付、共享底座、9 个业务域、9 条运行流程、文档与测试覆盖。Skills v2 实现追加于 2026-12-12（DB v4/HTTP/MCP/UI/E2E）。

> **2026-12-15 CR-002**：容器/镜像/exec 能力移出 v1，转入 Stage Extra；M6.8 已完成清理（工具 61→52、schema v6 删表、UI/测试/文档移除）；下面 as-built 中涉及容器的内容是历史记录，不属于 v1。

## 进程模型变更（2026-12-09，v0.3；2026-12-14 M6 目标为 hub + node + agent）

- 取消 adapter 子进程与 `agent-groups adapter` 子命令；进程只剩两类：**hub 进程 + agent 进程**（dsh / codex / claude / pi 本体）。
- codex/claude/pi 的协议 driver 在 hub 进程内（每 agent 一个 goroutine，manager↔driver 走进程内 io.Pipe 帧）；DSH 仍是 hub 内控制面 + dsh 进程内插件。
- 设计披露：D2 v0.3 §1.1/§1.1.1（三方案对比与结论）、ADR-0003 修订记录（含原决策缺口与回退条件）。
- 验证（历史 2026-12-09）：`go test ./...` 绿、`go test -race ./internal/runtime/...` 绿；E2E E1–E10 全绿；真实 Claude/Codex 单回合经 in-process driver 通过；真实 DSH+插件+HTTP MCP 回归通过。真实 Pi 仍待凭据。（当前 M6 收口后的验证见上「当前质量门槛」。）

## 已知边界（随 Stage 4 验收接受；后续由 Stage 5 自举/发布处理，2026-12-17）

1. **真实 runtime Node 端 smoke**：M6-F12 只覆盖 Claude Code（本机真实 ag-node）；Codex/DSH/Pi 的 Node 端真实 smoke 未跑——Pi 本机无 CLI/凭据（外部阻塞），DSH provider key 仍待凭据；
2. **远程部署/安全**：`docs/guide/distributed-node.md` 的 TLS 反代、systemd/launchd、目录权限为可复制示例；真实证书自动签发、安装器、node token 轮换 UI/API、HA 留 Stage 5；远程 tmp 跨机传输留 Stage 5；**跨机 Hub↔Node 已验 SSH 反向同端口隧道 + fake runtime**，但公网直连 WSS/TLS 证书验证与跨机真实模型仍未测；
3. **远端 CI**：本地 `make check`（PR：gofmt/vet/单元/前端 typecheck）与 `make e2e`（main：build + Playwright 29 用例，单 runner）+ `test/distributed`（本地/远程 F1–F11）已就绪，但未接远端 CI runner；并发跑两个 E2E runner 时 SQLite 偶发 busy（建议单 runner）；最终验收中单 runner 亦曾 1 次 `08-autogit` `database is locked (517)`，立即复跑 29/29 passed，列为后续硬化项（见上「非阻塞观察」）；
4. token 丢失无 CLI 找回/重置（DB 只存哈希），只能重置数据目录（Stage 5 补 `agent-groups token` 类命令）；
5. 安装脚本/签名/公证/自动更新/nightly 仍按 D5/D6 延后到对外前；
6. `make build` 才会把 SPA 构建产物嵌入二进制（裸 `go build` 会 503 WEB_NOT_BUILT）；
7. （历史，CR-002 已处理）容器/镜像/exec 已移出 v1 并在 M6.8 清理；不再属于 v1 能力或已知限制；
8. 4 runtime 的「原生 skill 发现」未实现：Skills v2 由平台统一仓库选择并注入 system prompt（DB v4 + HTTP/MCP + UI，D2/D3/D4 已记录）；版本/来源、文件导入仍按 B2/B3 待确认；DSH provider 可在创建/配置表单（model + provider）中填写并 PATCH；
9. **已知后置**：项目/知识 boss 全文搜索（Cmd+K 知识全文）、图片/消息富文本 token 后端契约；`cancel` 帧 harness 未单独断言（单测覆盖）；15s WSS heartbeat 周期单测覆盖、harness 走 HTTP heartbeat；`agents.node_id` schema 仍 nullable（旧行首启固化）；远程单 runner 验收为同机 hub+5 nodes + fake runtime；跨机 Hub↔Node 已补验（SSH 反向同端口隧道，fake runtime；公网直连 TLS/WSS 证书验证与跨机真实模型未测）。
