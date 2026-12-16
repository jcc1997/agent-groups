# Stage 4 M6 验收证据索引（2026-12-16）

> 状态：**M6 实现+验证完成，待 boss 验收**；**Stage 4 尚未关闭，Stage 5 未开始**。本目录归集 M6 收口的验收证据；M7 as-built 见 [../M7-secretary.md](../M7-secretary.md)，整体状态见 [../README.md](../README.md)。

## 文件

| 文件 | 用途 | 结论要点 |
|---|---|---|
| [M6.7-remote-linux.md](M6.7-remote-linux.md) | M6.7 远程 Linux（`ssh cloud` / OpenCloudOS 9.4 x86_64）单 runner F1–F11 验收记录 | **F1–F11 ALL PASS，49.7s，`--strict`，exit 0，leftover processes: none**；同一 Linux 主机 local node + 5 nodes、fake runtime；首跑 F6 失败为 harness 竞态（`missing sessionId`），改 `waitAgentReadySession` 后全绿（test-side，非产品缺陷）；旧 `/tmp/ag-s4` 未触碰 |
| [F12-real-runtime.md](F12-real-runtime.md) | M6-F12 真实 runtime sleep→wake 同 session 续聊本机 smoke | **PASS（Claude Code `claude` 2.1.333 / `haiku`，真实 ag-node）**：marker A 回复 → idle TTL 15s → `processState=sleeping`（实测 runtime 子进程退出、sessionId 不变）→ 休眠中收含 marker B 的消息 → 同 `sessionId` 唤醒并召回 A → 再次休眠；未设 fake runtime；只测 Claude |

## 最终门禁（2026-12-16）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make check`（gofmt / vet / Go 单测 / web typecheck） | 绿（`247d5f7`） | 提交与 M6 收口记录 |
| `go test ./... -count=1` | 全绿 | 同上 |
| E2E（`make build` 后单 runner `E2E_HUB_PORT=45995 E2E_WEB_PORT=5273 npx playwright test`） | **29/29 passed**（23 spec 文件 / 29 tests，1.2m，exit 0；schema v8 适配后） | `test/e2e/**`；`6652b3b` E2E schema v8 |
| distributed 本地 `node test/distributed/run.mjs --bin ... --timeout 40 --strict` | **F1–F11 ALL PASS，64.7s** | `test/distributed/README.md`；`/tmp/ag-m66-local-final-report.json` |
| distributed 远程 Linux（`--strict --keep --report`） | **F1–F11 ALL PASS，49.7s** | [M6.7-remote-linux.md](M6.7-remote-linux.md) |
| F12 真实 runtime | **PASS（Claude Code）** | [F12-real-runtime.md](F12-real-runtime.md) |

相关提交：`247d5f7`（M6.3b–M6.6 + schema v8）、`6652b3b`（E2E schema v8）、`7cbb203`（distributed-node guide + M6 completion plan）、`1d4f9e8`（final distributed harness + evidence）。

## 复现入口

- harness 与 F1–F11 flow 说明：[`test/distributed/README.md`](../../../test/distributed/README.md)
- 部署 / TLS 反代 / systemd / launchd：[`docs/guide/distributed-node.md`](../../guide/distributed-node.md)
- M6 计划与 as-built：[`../M6-distributed-execution.md`](../M6-distributed-execution.md)、[`../M6-completion-plan.md`](../M6-completion-plan.md)

## 已知限制 / 后置（如实）

- 远程验收是**同一 Linux 主机单 runner**（hub + 5 nodes，fake runtime），未做跨机 Hub↔Node，也未在远程跑真实 claude；F12 只测 Claude（Codex/DSH/Pi 未跑；Pi 外部阻塞）。
- ack 丢失短路 / 重复注入由 Go fake-WS 测试覆盖；`cancel` 帧 harness 未单独断言（单测覆盖）。
- TLS 反代 / 守护进程是 `docs/guide/distributed-node.md` 的可复制示例；真实证书自动签发、安装器、token 轮换、HA 留 Stage 5；远程 tmp 跨机传输也留 Stage 5。
- **SQLite 并发/快照锁偶发**：并发两个 E2E runner 时曾 `busy`（建议单 runner）；最终验收期间 lead 单 runner 跑 `make e2e` 时 `08-autogit` 曾 1 次 `database is locked (517)`（HTTP 500 INTERNAL），立即复跑 **29/29 passed**——属已知偶发、非本次功能回归，列为后续硬化项（尚未修复）。Cmd+K 知识全文、图片/消息富文本 token 后置；旧 `/tmp/ag-s4` 残留进程未动。
- **待 boss 验收；Stage 4 尚未关闭，Stage 5 未开始。**
