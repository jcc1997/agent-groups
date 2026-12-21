# Changelog

## 未发布（PR #48，待 review）

2026-12-21 · 汇总 PR #48 的未发布变更（F2 投递完成性 + P1 双向协议/健康投影/reconciler + 适配器超时分类）。发布前请先复核下方「发布注意」。

### 投递完成性与错误分类（F2，I1–I4 + C 源头分类）

- **源头错误分类（C）**：可重试 `TURN_TIMEOUT` → `stalled`；连续 3 次才升级 `error`（带 `TURN_TIMEOUT_ESCALATED`）；不可重试仍 `error`。
- **I1 + I4**：`deliveries.failure_class`（`abandoned` / `deferred`）区分死信与可延迟失败；`deliveries.requeued_at` 记录最近一次手动重投，年龄预算按 `max(created_at, requeued_at)`（旧行 NULL 兼容 created_at）；按类重试预算（回压 20 次/10m，传输 60 次/24h）；预算耗尽写 dead-letter notice + 审计；Secretary 新增 MCP 工具 `delivery_requeue`，按原行 id/seq 手动重投并重置预算。重投前校验 Node 检查点 projection（缺失/seq≤lastApplied 返回 CONFLICT、原死信零副作用保留，hint 新发消息）；replay 仅对确有发送尝试证据（attempts>0 或 dispatched/sent）的行按 lastAppliedSeq 结算，requeued 且 attempts=0 的旧 seq 不会假 applied，直接 dead-letter 保留原因。
- **I2**：新增 `room:<id>:resolved` 连续已解决前缀（复用现有 cursors scope，无新表/列）；`room_say` 发言闸取 `max(cursor, resolved)`，不跨 pending/dispatched；审计 `cursor.resolved_advanced`。
- **I3**：窄口 `error→idle` 恢复（正向证据 + Node active + 无在途 + 可重试超时 + 每小时 3 次，从审计计数、重启有效），不改全局状态机。
- **适配器超时分类统一**：claude/codex/pi 的 `TURN_TIMEOUT` error 事件标 `retryable:true`（`adapterutil.RetryableErrorEvent`，opencode 原有已带）；codex 加 per-turn guard，一个超时回合只发一次 `TURN_TIMEOUT`（新回合可再次触发），避免 supervisor 连续阈值被重复计数。

### P1 双向协议、健康投影与自动恢复

- **P1-A 协议与证据（`c30b7cc`）**：`internal/nodewire/nodewire.go` 增加可选 `Frame/Hello.Epoch`、`Heartbeat{Epoch,SentAt,Agents[]AgentDigest}`、`node.ping`/`node.pong`（`NodePing`/`NodePong`）；Node 每次 WS 连接生成随机 hex epoch 并由 writer 给所有 Node→Hub 帧盖 epoch（不回显入站），心跳携带 agent 摘要（processState/queueDepth/queueFull/lastAppliedSeq/eventSeq/sessionId/turnActive/lastEventAt），收到 ping 立即回 pong；Hub 做 epoch fence（不匹配帧 debug 丢弃、旧 Node 空 epoch 放行），`internal/app/node_evidence.go` 纯内存记录连接/心跳摘要/pong 证据。新字段全部可选/omitempty，`ProtocolVersion` 保持 1。
- **P1-C 只读健康投影（`48fb7e0`）**：`internal/domain/shared/types.go` 新增 `shared.ChannelHealth` 与 `Agent.Health *ChannelHealth`（inbound/outbound/overall/reason/since/lastInboundAt/lastOutboundAt，仅投影不落库）；`internal/app/channel_health.go` 按节点断连/心跳超时、旧 Node 无摘要 unknown、agent 摘要缺失/静默、queueFull、sleeping/stopped 规则派生；`decorateRuntimeProjection` 填充，list/detail API 均带出 `health`，terminal agent 返回 nil 不误报。
- **P1-D Reconciler（`2c818e1`）**：`internal/app/node_reconciler.go` 默认 5s tick（仅 nodeExecution）；主动节点判定并接线 `decorateNode`（有本进程证据时 Connected+心跳/frame 新鲜→online，!Connected 或超时→offline，无证据回退现有 TTL），切换写 `node.channel_degraded`/`node.channel_recovered` 审计并 publish `node.health`；对能力节点按 `nodePingInterval=30s` 发 `node.ping` 并记录 `RecordNodePingSent`（`ping_timeout=10s` 未回 pong → outbound down）；对 Connected+digest 新鲜节点自动恢复：`process_missing`/digest 或投影 stopped/sleeping → `autoWakeAgent("reconciler_<reason>")`，`agent_silent` → `runtime.Cancel`，每 agent 每小时最多 3 次（审计 `agent.auto_recover` 计数，重启有效）+ 内存退避 500ms→30s，成功 publish `agent.recovered`；健康 overall/reason 变化写 `agent.health_degraded`/`agent.health_recovered` 并 publish `agent.health`。不写 status、不转 error，不碰投递/cursor/状态机/schema。
- **验证摘要**：P1-A `go test ./internal/nodewire ./internal/node ./internal/hub ./internal/app -count=1` 全绿；P1-B `go test ./internal/runtime/... -count=1` 与 `-run 'TURN_TIMEOUT|TurnTimeout'` 全绿；P1-C/D 新增用例、app/shared 全量与 `-race` 通过；合并树 `2c818e1` 上 `go test ./internal/app ./internal/nodewire ./internal/node ./internal/hub -count=1` 全 PASS（app 57.7s / nodewire 2.0s / node 17.5s / hub 17.8s）。app 全量有一次已知时序 flake `TestM66RevokeNodeReconcile`（基线 `1c50323` 同样可复现），重跑通过。

### 发布注意（含 Mellow Lucy review 要求）

- **schema v10 迁移**：同一 v10 迁移新增两个可空列 `deliveries.failure_class` 与 `deliveries.requeued_at`（`internal/infra/sqlite/schema_v10.sql`，启动时随 migration 自动应用，迁移前有本地 `hub.db.bak` 快照）。旧版本写下的 `failed` 行 `failure_class` 为 NULL，**不能直接 `delivery_requeue`**；旧行 `requeued_at` 为 NULL 时年龄预算回退 `created_at`。回滚到旧二进制前需备份并按迁移回滚注意处理（旧代码不读新列但 DB `user_version=10` 会被旧版本拒绝打开，需回滚 DB 快照）。
- **MCP 工具面 69 → 70**：新增 Secretary 专用 `delivery_requeue`（F2 dead-letter 手动重投）；工具面计数与相关测试已按 70 对齐。
- **重试预算**：F2 重试预算目前是代码默认 + Deps 注入，**未进 `config.toml`**（回压 20 次/10m，传输 60 次/24h）；调参需改代码/注入，不是配置项。
- **协议兼容与旧 Node 回退**：P1 新字段全部可选/omitempty，`ProtocolVersion` 保持 1；旧 Node（无 epoch/无摘要）连新 Hub：epoch fence 放行、心跳照常刷新 LastSeenAt、健康投影显示 `unknown/legacy_node_no_digest`、reconciler 不发 ping 不误报；新 Node 连旧 Hub 时旧 Hub 忽略新字段。健康投影与 reconciler 状态均为内存派生，不新增表/列，Hub 重启由 `node.hello`/心跳重建。
- **回退开关 / cursor 语义不变**：本次未新增独立 config 开关；协议字段停用/旧 Node 即退回现有 hello+TTL 行为，`resolved` watermark 忽略即旧闸行为；`cursor` 语义始终为「成功投递位置」，F2 不改写 cursor，`resolved` 仅在发言闸参与 `max(cursor, resolved)`，`deferred` 不推进水位。
- **P1 未做/偏差（诚实记录）**：Web UI 健康标签未做（仅 API `Agent.health` JSON）；reconciler 限次耗尽不写 `status=error`（只停动作+审计/日志，留待后续）；`eventSeq` 断档尚未触发按需 `node.agent.snapshot`（仅记录/可观测）；`node.ping` 的 Seq 按连接重置（非跨重连全局单调）；真实 Node↔Hub WS 的 ping→pong 与真实 Claude/Codex/Pi CLI 超时可恢复性未做真实端到端验证（node/hub 协议单测与 fake CLI/conformance 已验证）。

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
