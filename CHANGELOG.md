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

Agent Groups 首个正式版本（tag `v1.0.0`）已于 2026-12-17 发布并部署到 https://43-153-79-19.sslip.io 。主要变化如下；完整里程碑与证据在 [docs/stage5/](docs/stage5/README.md) 与 [ROADMAP.md](ROADMAP.md)，发布摘要见 [docs/release-notes/v1.0.0.md](docs/release-notes/v1.0.0.md)。

### 发布与部署

- **M12 发布流水线 + 公网部署硬化**：GitHub Actions `v*` 流水线（PR gate → Linux 构建 → 版本校验 → SSH 部署）、systemd、Caddy + Let's Encrypt TLS（`43-153-79-19.sslip.io`）、健康版本检查与自动回滚、部署前数据快照；修复反代场景 Host/Origin 守卫（`78f9446`）；新增 `make build-linux` 手工部署辅助；验收证据见 [M12 验收记录](docs/stage5/m12-acceptance.md)。
- **M13 v1 发布**：`v1.0.0` tag + [release notes](docs/release-notes/v1.0.0.md)；生产部署于 `43.153.79.19`，公网 health 返回 `version=v1.0.0`；生产数据从干净初始状态开始（M12 验收探针已清理）。

### 平台与协作

- Hub + Node 架构：单机 Hub 自动拉起本机 Node；独立 Node 可 join / 撤销；WSS、schema 迁移、节点放置与 seq 持久投递/离线 replay。
- 多 runtime：Claude Code、Codex、Pi、DSH、OpenCode（第 5 个）。**OpenCode 已于 M10 完成常驻整改（`c8fbab9`）：per-agent 常驻 `opencode serve --stdio`（v2 HTTP+SSE）；`opencode run` one-shot 路径已删除、不保留 fallback**；标准为 per-agent 常驻 driver。
- M10 收口：OpenCode 常驻 driver 通过真实 2-turn smoke（单常驻 server、同 session、`whoami`/`room_say` MCP、instructions marker、stop→start 恢复）；证据、已知边界与完成判定见 [docs/stage5/m10-closeout.md](docs/stage5/m10-closeout.md)。
- 协作层：固定 L0（PlatformIntro + CollaborationWorkflow + hardRules + `Terms we use` 术语）+ 可编辑 Persona 模板（**5 内置**，默认 `leader-design-veteran`；copy-on-create）+ Skills（**7 内置**、leader 默认 6、secretary 默认仅 `managing-up`、niuma 无默认）。
- **prompt-v6**：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。
- 术语表（Frame / Brief / Swarm / Handback / Rollup / Playbook）嵌入固定 L0；`project-playbook` 为第 7 个内置 skill（leader 默认）。
- `knowledge/boss/`：leader + secretary 可读/写/删（旧仅 secretary 可写已废弃）；`managing-up`、（原 `boss-communication`）、`task-framing`（替代 `requirement-design`）落地。
- Secretary 低自主助理 / 文书定位；niuma 不继承 leader 人格或 skills。

### 产品体验

- Web UI：8 步 onboarding、Boss/Leader/Office/Meeting/Acceptance 房间、卡片即消息、审批/验收/裁决、项目/需求/知识库/白板、会议、全局搜索、`@`/skill composer、Settings 11 节。
- 权限与审计：boss/agent token、角色权限、agent config 审计、knowledge 权限、skills 权限。
- 数据：自动 git（文件型数据）、SQLite schema **v9** `persona_templates`、schema 迁移与 checkpoint。
- 工具：**65 个 MCP 工具**（room、agent/worker、task/requirement/acceptance、knowledge/kb/board、meeting、skill、settings 等）。

### 评测与文档

- M10 首轮 prompt/skill 评测（frame-v0-pilot-subq）收尾：4 valid / 2 timeout；裁决 `inconclusive`（provisional；评测在整改前的 one-shot adapter 上进行，该 adapter 已由 M10 常驻 driver 替换）；boss 决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法。
- **M11 v1 文档重建**：新增 [README](README.md)、[docs/architecture.md](docs/architecture.md)、[docs/collaboration.md](docs/collaboration.md)、[docs/runtime.md](docs/runtime.md)、[docs/glossary.md](docs/glossary.md)、[docs/runtime-integration-standard.md](docs/runtime-integration-standard.md)、[CONTRIBUTING](CONTRIBUTING.md)、[SECURITY](SECURITY.md)、本 CHANGELOG 与 [docs/future](docs/future/README.md)；旧 `mvp/`、`docs/stage1–4/`、`docs/changes/` 清理，`docs/stage-extra/` 迁 `docs/future/`。

## 已知限制

见 [README.md](README.md)「当前状态与已知限制」与 [SECURITY.md](SECURITY.md)。v1.0.0 已发布；`v1.0.1-m14fix7` 生产 hotfix 已部署（2026-12-18）；M14 自举已开始。
