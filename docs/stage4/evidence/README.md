# Stage 4 M6 验收证据索引（2026-12-16；2026-12-17 跨机补验）

> 状态：**Stage 4 已验收关闭（2026-12-17）；Stage 5 进行中（2026-12-17 启动）**。本目录归集 M6 收口的验收证据（M6 已随 Stage 4 验收通过）；M7 as-built 见 [../M7-secretary.md](../M7-secretary.md)，整体状态见 [../README.md](../README.md)、[../acceptance.md](../acceptance.md)。

## 文件

| 文件 | 用途 | 结论要点 |
|---|---|---|
| [M6.7-remote-linux.md](M6.7-remote-linux.md) | M6.7 远程 Linux（`ssh cloud` / OpenCloudOS 9.4 x86_64）单 runner F1–F11 验收记录 | **F1–F11 ALL PASS，49.7s，`--strict`，exit 0，leftover processes: none**；同一 Linux 主机 local node + 5 nodes、fake runtime；首跑 F6 失败为 harness 竞态（`missing sessionId`），改 `waitAgentReadySession` 后全绿（test-side，非产品缺陷）；旧 `/tmp/ag-s4` 未触碰 |
| [M6.7-cross-machine.md](M6.7-cross-machine.md) | M6.7 **跨机**补验：Mac 本机 Hub ↔ 远程 `ssh cloud` Linux Node（SSH 反向同端口隧道 46321，真实 WSS；fake runtime 仅远程） | **C1–C5 ALL PASS，112.2s**：远程 Node join/online（linux/amd64）→ 显式放置的 leader 在远端执行 → boss→Hub→远端 fake→MCP 经隧道回 Hub→回复落库/delivery applied → stop/restart 同 session → idle sleep/wake 同 session → revoke 后 Node 退出/agent stopped/旧 token 401；Hub/本机无该 agent runtime 目录；旧 `/tmp/ag-s4` 未触碰；隧道承载体≠公网直连 TLS 证书验证 |
| [F12-real-runtime.md](F12-real-runtime.md) | M6-F12 真实 runtime sleep→wake 同 session 续聊本机 smoke | **PASS（Claude Code `claude` 2.1.333 / `haiku`，真实 ag-node）**：marker A 回复 → idle TTL 15s → `processState=sleeping`（实测 runtime 子进程退出、sessionId 不变）→ 休眠中收含 marker B 的消息 → 同 `sessionId` 唤醒并召回 A → 再次休眠；未设 fake runtime；只测 Claude |

## 最终门禁（2026-12-16；2026-12-17 跨机补验）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make check`（gofmt / vet / Go 单测 / web typecheck） | 绿（`247d5f7`） | 提交与 M6 收口记录 |
| `go test ./... -count=1` | 全绿 | 同上 |
| E2E（`make build` 后单 runner `E2E_HUB_PORT=45995 E2E_WEB_PORT=5273 npx playwright test`） | **29/29 passed**（23 spec 文件 / 29 tests，1.2m，exit 0；schema v8 适配后） | `test/e2e/**`；`6652b3b` E2E schema v8 |
| distributed 本地 `node test/distributed/run.mjs --bin ... --timeout 40 --strict` | **F1–F11 ALL PASS，64.7s** | `test/distributed/README.md`；`/tmp/ag-m66-local-final-report.json` |
| distributed 远程 Linux（`--strict --keep --report`） | **F1–F11 ALL PASS，49.7s** | [M6.7-remote-linux.md](M6.7-remote-linux.md) |
| **跨机 Mac Hub ↔ 远程 Linux Node**（`cross-machine.mjs --port 46321`） | **C1–C5 ALL PASS，112.2s** | [M6.7-cross-machine.md](M6.7-cross-machine.md)；`/tmp/ag-cross-report2.json` |
| F12 真实 runtime | **PASS（Claude Code）** | [F12-real-runtime.md](F12-real-runtime.md) |

相关提交：`247d5f7`（M6.3b–M6.6 + schema v8）、`6652b3b`（E2E schema v8）、`7cbb203`（distributed-node guide + M6 completion plan）、`1d4f9e8`（final distributed harness + evidence）。

## 复现入口

- harness 与 F1–F11 flow 说明：[`test/distributed/README.md`](../../../test/distributed/README.md)
- 跨机补验入口：[`test/distributed/cross-machine.mjs`](../../../test/distributed/cross-machine.mjs)（`node test/distributed/cross-machine.mjs --port 46321 --keep --timeout 40`；证据 [M6.7-cross-machine.md](M6.7-cross-machine.md)）
- 部署 / TLS 反代 / systemd / launchd：[`docs/guide/distributed-node.md`](../../guide/distributed-node.md)
- M6 计划与 as-built：[`../M6-distributed-execution.md`](../M6-distributed-execution.md)、[`../M6-completion-plan.md`](../M6-completion-plan.md)

## 已知边界（已随 Stage 4 验收接受，后续由 Stage 5 自举/发布处理；均未声称已修复）

- 远程单 runner 验收是**同一 Linux 主机**（hub + 5 nodes，fake runtime）；**跨机 Hub↔Node 已单独补验**：Mac 本机 Hub ↔ `ssh cloud` Linux Node，经 SSH 反向同端口隧道真实 WSS，C1–C5 ALL PASS（[M6.7-cross-machine.md](M6.7-cross-machine.md)）。仍未做：**公网直连 TLS/WSS 证书验证**（跨机流量由 SSH 隧道承载；生产 TLS 反代仍为部署文档示例）、**跨机真实模型**（跨机用 fake runtime；F12 仅本机 Claude）、F6–F8 的**跨机故障注入**。F12 只测 Claude（Codex/DSH/Pi 未跑；Pi 外部阻塞）。
- ack 丢失短路 / 重复注入由 Go fake-WS 测试覆盖；`cancel` 帧 harness 未单独断言（单测覆盖）。
- TLS 反代 / 守护进程是 `docs/guide/distributed-node.md` 的可复制示例；真实证书自动签发、安装器、token 轮换、HA 留 Stage 5；远程 tmp 跨机传输也留 Stage 5。
- **SQLite 并发/快照锁偶发**：并发两个 E2E runner 时曾 `busy`（建议单 runner）；最终验收期间 lead 单 runner 跑 `make e2e` 时 `08-autogit` 曾 1 次 `database is locked (517)`（HTTP 500 INTERNAL），立即复跑 **29/29 passed**——属已知偶发、非本次功能回归，列为后续硬化项（尚未修复）。Cmd+K 知识全文、图片/消息富文本 token 后置；旧 `/tmp/ag-s4` 残留进程未动。
- **Stage 4 已于 2026-12-17 验收通过并关闭；Stage 5 进行中（2026-12-17 启动）**。以上边界随验收接受，后续由 Stage 5 自举/发布处理；另见 [../acceptance.md](../acceptance.md)。
