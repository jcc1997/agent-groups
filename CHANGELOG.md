# Changelog

## v1.0.1-m14fix7 — 2026-12-18（生产 hotfix，无 Git tag）

生产已部署到 https://43-153-79-19.sslip.io（health 返回 `v1.0.1-m14fix7`）；Hub 与 VM/Jinchao-Mac 节点同版本。本轮不设 tag，记录生产 hotfix 与已验证 follow-ups；完整证据、复核裁决与数据清理记录见 [docs/engineering/self-bootstrap-case.md](docs/engineering/self-bootstrap-case.md)。

### 协作与可靠性

- **Node 本地工具/知识结果**：大结果由 Hub 经鉴权 WS 传到执行 Node，写入该 agent 自己的工作区 `.agent-groups/tmp`（0700/0600）；工具 envelope 返回 node-local `tmpDir`/`file` + preview/hint（默认大 `kb_read`/`knowledge_read` 落盘，显式 `offsetLines`/`maxLines` 返回内联窗口），不再把远端读不到的 Hub-local tmp 当交付。离线/旧节点/超 4 MiB 单帧明确返回 `TOOL_OUTPUT_*` 且无 Hub fallback；Node 写入后按 7 天 / 200 MiB / 512 run dirs（env `AG_NODE_TOOL_TMP_*` 可调）只清理本 agent 的 tmp，`lines` 为真实行数；Hub 记录 relay WARN/DEBUG（不含内容）。
- **OpenCode own-tmp 安全**：own-tmp 读取规则改为 `ask`（强制 `permission.asked`），driver 在 `permissionDecision` 做 realpath/symlink 校验（含 `danger-full-access`），补相对 `.agent-groups` deny；真实 OpenCode v2.6.0 规则层测试通过。真实 Mac 的 `permission.asked→reply→ReadTool` 端到端与 symlink 拒绝仍待现场验收；其他上游基线边界见 [SECURITY.md](SECURITY.md)。
- **投递自动恢复**：`QUEUE_FULL` 等失败不再永久缓存；pending 投递按有界退避自动 drain，并在 `turn.finished`/ready/idle 事件触发；webhook 背压修复（`fix(delivery): drain pending deliveries after queue backpressure`）。
- **Node 常开 keep-awake（macOS 内置）**：`node run` 自动拉起 `caffeinate -i -s -w <pid>`，无需配置/开关，替代外挂 LaunchAgent 包装；Mac 节点已切换内置并移除外层 wrapper。
- **SQLite 517 修复**：升级 `modernc.org/sqlite` v1.34.4 → v1.46.1，修复 context-cancel 查询泄漏 WAL 读快照导致的陈旧读 / `SQLITE_BUSY_SNAPSHOT (517)`；新增回归测试（SetMaxOpenConns(16) 消除 TempDir cleanup flake，913 次独立运行零失败）。

### 测试与质量底座

- **W1**：Vitest + Vue Test Utils + Pinia/jsdom 单测层（16 tests）；**A1**：验收行为契约基线（84 checks×3，事务回滚/零残留）；**G2**：Go 依赖边界守卫（6 规则、5 fixtures）；**E1**：01/09/11 首次设置/重启/迁移浏览器隔离（套件 40 tests）；**N1**：W1–W3 投递窗口矩阵与 `delivery-semantics.md`；**R1**：五 runtime × 8 阶段 Manager-visible conformance。
- 合并后门禁：`make check` PR gate OK；完整 `make e2e` **40 passed (2.5m)**。仍缺 **G1 CI / G3 verify** 及 G2/A1/E1/N1/R1 的 follow-ups（见 [self-bootstrap-case.md §7](docs/engineering/self-bootstrap-case.md)）；`make check` 尚未接入 `pnpm test:unit`。

### 数据与运维

- 按 Boss 要求清空旧 leader、聊天/会议室、deliveries、secretary 会话、节点 agent 状态与日志（备份保留）；**保留 requirements 28、projects、knowledge、skills、nodes、tasks/acceptances、persona templates**。清理误删唯一 boss room 导致“老板房尚未准备好”，已按备份结构重建空老板房并验证 `/secretary`；清理流程与 Hub 自愈作为 follow-up（记录于 [self-bootstrap-case.md](docs/engineering/self-bootstrap-case.md)）。
- M14 自举已开始（2026-12-18）；首轮 leader 观察见 [leader-work-evaluation.md](docs/engineering/leader-work-evaluation.md)。

## v1.0.0 — 2026-12-17

Agent Groups 首个正式版本（tag `v1.0.0`）已于 2026-12-17 发布并部署到 https://43-153-79-19.sslip.io。摘要：

- **执行与部署**：Hub + Node 分布式执行、per-agent 常驻 runtime driver（Claude/Codex/Pi/DSH/OpenCode；OpenCode `opencode serve --stdio`，无不保留 one-shot fallback）、seq 持久投递/离线 replay、自动 git、SQLite schema v9；GitHub Actions `v*` + Caddy TLS 自动部署、备份/回滚。
- **协作与产品**：固定 L0 / 5 内置 Persona / 7 内置 skills（leader 默认 6，含 `project-playbook`）；卡即消息、Secretary、项目/需求/知识/白板/会议、MCP 65 工具、Web UI。
- **M10–M13 记录**：首轮 prompt/skill 评测收尾 `inconclusive`（provisional；boss 暂停深评，Frame v0 留档）；OpenCode 常驻整改、公网部署与 v1 发布完成。

M8–M13 的里程碑、评测、审阅与发布说明历史已移出工作树，见 [docs/history.md](docs/history.md)（git 历史可查）。

## 已知限制

见 [README.md](README.md)「当前状态与已知限制」与 [SECURITY.md](SECURITY.md)。v1.0.0 已发布；`v1.0.1-m14fix7` 生产 hotfix 已部署（2026-12-18）；M14 自举已开始。
