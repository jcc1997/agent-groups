# Stage 4 验收记录

- 日期：2026-12-17
- 状态：**已验收关闭（2026-12-17）**
- 阶段：Stage 4 按里程碑重建（含 Stage 4 重构 / M6 / M7）
- 上游：Stage 1–3 已验收关闭（2026-12-16）；ADR-0001–0013、D1–D8 已验收
- 验收人：boss（2026-12-17）

## 验收结论

2026-12-17，boss 验收通过 Stage 4 并关闭：

> OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成

**Stage 4 关闭（2026-12-17）；Stage 5 启动（2026-12-17）**。Stage 4 的已知小问题/边界随本验收接受，由 [Stage 5](../stage5/README.md) 自举/发布处理（见「已知边界」），**不视为已修复**。

## 验收范围

- **M0–M5 既有里程碑**：工程底座、引导/设置、agents/rooms/delivery/SSE、审批/知会/验收、项目/需求/知识/白板、会议/自动 git/tmp/SPA、Skills v2、提示词 4 层；
- **Stage 4 重构**：`web/` 整体还原 Stage 1 原型 IA/视觉（17 条路由、8 步 onboarding、秘书 tab/boss room、全局会议、Settings 11 节、`@`/`/skill` composer、cards-as-messages；保留技能仓库/LeaderConfig 全字段/team/nodes/projects/knowledge/board/acceptance 真实能力）；后端 **M7 SECRETARY W1–W11**（schema v7；五类 room kind、共享 office、site×delivery、secretary 单例、`/meetings*`、`knowledge_*`、审计、门禁）+ **CR-004 卡片即消息**（todos domain/表/API/SSE/tool/one-pending 全删；`card` 投影、多未决卡、`pending_cards`）；旧数据不保留（均为测试数据）；
- **M6.3b–M6.7**：M6.3b 清理、UI 节点选择器、M6.4 sleep/wake、M6.5 schema **v8** seq/replay/离线排队、M6.6 reconcile/ownership fence/revoke/安全部署文档、M6.7 远程 Linux，以及 **2026-12-17 跨机 Hub↔Node 补验**（SSH 反向同端口隧道，C1–C5）；
- **M6 收口**：M6.1–M6.7 实现+验证完成；M6.8 容器清理（CR-002）已完成。

## 验证摘要

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make check` | 绿 | `247d5f7` 及 M6 收口记录 |
| `go test ./... -count=1` | 全绿 | 同上 |
| `gofmt` / `go vet` / `go build ./...` | 干净 / 通过 | 同上 |
| E2E（单 runner） | **29/29 passed**（23 spec 文件 / 29 tests，1.2m，exit 0，schema v8 适配后） | `test/e2e/**` |
| distributed 本地 | **F1–F11 ALL PASS，64.7s，`--strict`** | [evidence/README.md](evidence/README.md) |
| distributed 远程 Linux | **F1–F11 ALL PASS，49.7s，`--strict`** | [evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md) |
| distributed 跨机 Hub↔Node（2026-12-17） | **C1–C5 ALL PASS，112.2s**（Mac Hub ↔ `ssh cloud` Linux Node；SSH 反向同端口隧道真实 WSS；fake runtime 仅远程） | [evidence/M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)（提交 `4ea91c5`） |
| M6-F12 真实 runtime | **PASS（Claude Code；仅 Claude）** | [evidence/F12-real-runtime.md](evidence/F12-real-runtime.md) |
| `tokens.css` 与原型 diff / `pnpm audit:spacing` | 空 / 通过 | Stage 4 重构记录 |

完整证据与命令见 [evidence/README.md](evidence/README.md)、[M6-distributed-execution.md](M6-distributed-execution.md)、[M7-secretary.md](M7-secretary.md)、[README.md](README.md)。关键提交：`247d5f7`、`6652b3b`、`7cbb203`、`1d4f9e8`、`6f0d206`/`a9855ea`、`4ea91c5`。

## 已知边界（随 Stage 4 验收接受，后续由 Stage 5 自举/发布处理；均未声称已修复）

1. **公网直连 WSS/TLS 证书验证与部署硬化**：真实证书签发/续期、安装器/升级回滚、token 轮换、备份/HA（当前 TLS 反代/守护进程为 `docs/guide/distributed-node.md` 示例；2026-12-17 跨机补验经 SSH 反向隧道，不等于公网直连 TLS 证书验证）；
2. **远程 tmp 跨机传输**：MCP 大输出以 tmp 路径回传需本机读（本地/远程 fake 与 F12 本机 Claude 不受影响）；
3. **跨机真实模型 / 跨机 F6–F8 故障注入**：跨机补验用 fake runtime；F12 仅本机 Claude；
4. **E2E 单 runner 偶发 SQLite 并发/快照锁**：最终验收中 `08-autogit` 曾 1 次 `database is locked (517)`（HTTP 500 INTERNAL），立即复跑 **29/29 passed**；并发两个 runner 时亦偶发 busy——列为后续硬化项，**未修复**；
5. **真实 runtime 覆盖**：F12 仅 Claude；Codex/DSH/Pi 真实 Node smoke、真实模型 UI 走查未做（Pi 外部阻塞）；
6. **旧 23 篇 `docs/stage4/review/` 未逐篇重写**（基线较早，以 as-built/evidence 为准）；
7. **Stage 5 角色层 prompt/skill 草稿**（`docs/stage5/role-layer-guidance.md`，英文版）与**项目层生长 skill** 尚待 Stage 5 落地/确认；
8. 其它后置：项目/知识 boss 全文搜索（Cmd+K 知识全文）、图片/消息富文本 token 后端契约；`cancel` 帧 harness 未单独断言（单测覆盖）；`agents.node_id` 仍 nullable（旧行首启固化）。

## 结论

- **2026-12-17**：boss 验收通过 Stage 4（「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」）；**Stage 4 关闭，Stage 5 启动**。
- Stage 4 交付：M0–M5 + Stage 4 重构（M7 SECRETARY + CR-004 + 前端还原）+ M6.3b–M6.7（含跨机补验）；自动化验证见「验证摘要」。
- Stage 5 入口：[`docs/stage5/README.md`](../stage5/README.md) §0.0（启动与 Stage 4 遗留清单）。
