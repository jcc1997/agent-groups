# M6 收口计划：M6.3 余项与 M6.4–M6.7

> 只读审计基线：HEAD `575b0c0`（当时 schema v7、共享 office、M7 主体已落、E2E 29/29、`test/distributed` F1–F4 ALL PASS）；本文是收口前的只读审计与施工计划，决策记录保留，不改代码。
> 收口前结论（历史）：M6.3 第一片（placement/WSS/protocol v1/Node Executor/nodeBroker/F1–F4）已落；当时 M6.3 余项与 M6.4–M6.7 尚未完成，是当时 Stage 4 的主要缺口（后于 2026-12-17 随 Stage 4 验收关闭）。

> **执行结果（2026-12-16 完成；2026-12-17 随 Stage 4 验收通过并关闭，Stage 5 已启动）**：boss 验收「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」；见 [acceptance.md](acceptance.md)。
>
> | 切片 | 结果 | 关键交付 / 证据 |
> |---|---|---|
> | **S0** M6.3b 清理 | ✅ done | Hub 无 `workspace`/repo clone/worktree 与执行期 `dshDefaults`；project `repoUrl` 仅元数据；F11 PASS（Hub 无 nested `.git`/`workspaces`/`agents/<id>/` 运行目录） |
> | **S1** M6.4 sleep/wake | ✅ done | idle TTL→`sleeping`+`sessionState=resumable`；`processState/sessionState/nodeStatus/nodeName` 投影；`node.hello`/`node.agent.snapshot`；消息同 `sessionId` 唤醒；F5 PASS |
> | **S2** M6.5 seq/replay | ✅ done | **schema v8** `deliveries.seq`+`UNIQUE(agent_id, seq)`，状态 `pending/dispatched/applied/failed`；Node `state.json` `lastAppliedSeq/lastAppliedMode`；离线 pending/重连 replay/ack 丢失/Hub 重启/site cancel；F6–F8 PASS |
> | **S3** M6.6 reconcile/安全/部署 | ✅ done | startup/hello/snapshot reconcile（`stalled` 可 auto-wake、idle 不主动拉起、ownership fence）；`RevokeNode`（agents→stopped 保留 session、pending→failed、审计、node 退出/401）；TLS/反代/systemd/launchd 文档 [`docs/guide/distributed-node.md`](../guide/distributed-node.md)；F9–F11 PASS |
> | **S4** M6.7 远程 Linux | ✅ done | `ssh cloud` OpenCloudOS 9.4 新 `/tmp/ag-flow-m67-20261216-1858` 单 runner **F1–F11 ALL PASS 49.7s（`--strict`）**；旧 `/tmp/ag-s4` 未触碰；[evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md) |
> | **F12** 真实 runtime | ✅ PASS（仅 Claude） | 本机真实 ag-node + Claude Code `haiku`：sleep→wake 同 `sessionId` 并召回上一轮 marker；[evidence/F12-real-runtime.md](evidence/F12-real-runtime.md) |
>
> **最终门禁**：`make check` 绿（`247d5f7`）；`go test ./... -count=1` 全绿；`gofmt`/`go vet`/`go build ./...` 通过；E2E **29/29 passed**（schema v8 适配后 `6652b3b`，23 spec 文件 / 29 tests，单 runner，1.2m，exit 0）；distributed 本地 F1–F11 **64.7s** / 远程 **49.7s** ALL PASS；F12 PASS。提交：`247d5f7`（M6.3b–M6.6）、`6652b3b`（E2E schema v8）、`7cbb203`（distributed-node guide + 本文）、`1d4f9e8`（final harness + evidence）。
> **边界（如实）**：F12 只测 Claude（Codex/DSH/Pi 未跑，Pi 外部阻塞）；远程验收为同一 Linux 主机单 runner（hub+5 nodes，fake runtime），该次未做跨机（跨机补验另见 2026-12-17 `M6.7-cross-machine.md`：Mac Hub ↔ `ssh cloud` Linux Node，SSH 反向隧道，C1–C5 ALL PASS 112.2s，fake runtime 仅远程）、未跑远程真实 claude；ack 丢失短路由 Go fake-WS 测试覆盖；TLS 反代/守护进程为文档示例，真实证书/安装器/token 轮换留 Stage 5；远程 tmp 跨机传输留 Stage 5；并发 E2E 建议单 runner。**M6+M7 于 2026-12-17 随 Stage 4 验收通过；Stage 4 已关闭，Stage 5 进行中；以上边界随验收接受、由 Stage 5 自举/发布处理（不视为已修复）。**

## 1. 收口前现状与 M6-F5–F12 差距（历史审计基线；2026-12-16 已全部收口，见顶部「执行结果」）

| Flow / 能力 | 现状（证据） | 缺什么 / 验收 |
|---|---|---|
| **F5** sleep/wake/session | `internal/node/executor.go` 无 idle timer/休眠状态；`handleDeliver` 对未运行 agent 直接 `Manager.SendWithRequestID` → `AGENT_NOT_RUNNING`；`hello.Agents` 仅 `agentId/status/sessionId`，Hub `NodeConnected`/`nodews.go` 只记 `len(hello.Agents)`；无 `processState/sessionState`；Manager 无持久 lastAppliedSeq | Node 侧 idle TTL（默认 10min、可配短值供测试）→ `Manager.Stop`；缓存 spec/session，deliver 时同 session `Spawn` 唤醒；Node 持久 `sessionId`；`node.agent.snapshot`/hello 上报 `processState`；Hub 投影 `processState/sessionState/nodeStatus`；F5 harness：sleep→同 session 唤醒回复 |
| **F6** Node 离线排队 | `delivery.go:deliverChunk` 同步 `sendWithRetry`；Node 离线时 `SendNodeFrame` 退避重试后 `FinalizeDelivery(failed)`，cursor 不前进；`recoverQueuedDeliveries` 只在 Hub 启动时扫 `status=queued` 并标 failed+重新 enqueue | 离线时 delivery 留 `pending`、不失败/不重试风暴；Node 重连 hello 后按 seq 重放；F6 harness：停 node→发消息→pending→起 node→按序回复一次 |
| **F7** Node 重启/ack 丢失 | `deliveries` 无 `seq` 列（`schema_v1.sql`），wire `Seq` 恒 0；Node `done` 为内存 512 条 commandId ack 缓存（`executor.go`），进程重启即失；`lastAppliedSeq` 恒 0；无 replay | schema v8 加 per-agent `seq`；Node 持久 `lastAppliedSeq`+session（node 数据目录 0600）；deliver `seq<=lastAppliedSeq` 直接重 ack 不重执行；ack 丢失/Node 重启补齐；ack 丢失用 Go fake-WS 测试 + F7 Node 重启 harness |
| **F8** Hub 重启 | 启动仅 `recoverQueuedDeliveries`；无 pending/dispatched 重放；旧 agent 无进程时 message 投递失败（E2E 09 已隔离规避）；`hello.Agents` 不 reconcile | 启动保留 pending/dispatched；hello 后按 agent 重放（先保证 agent 运行/唤醒，带 DB session）；site 不匹配的旧 pending 取消；cursor 修复；F8 harness：停 node→发消息→杀/重启 Hub→重启 node→恰好一次回复；旧 agent 可唤醒 |
| **F9** Node 撤销 | `app.RevokeNode` 发 `hub.node.revoked` 并关连接；Node `StopAll` 后退出且拒绝重连（`ws.go`/`cmd/node.go`）；**Hub 不更新该 node 上 agents 状态**，pending delivery 不处理 | Revoke 后 Hub 将 non-terminal agents 置 `stopped`（保留 session）、失败/取消其 pending、置 `processState`；F9 harness：revoke node2→node 进程退出/重连 401→agents stopped、node revoked |
| **F10** Hub-only 协作 | 所有 agent 间通信/工具只经 Hub MCP；Node 唯一出站目标为 Hub WSS；F3 已用 node2 leader + local niuma 跨节点经 Hub 回复 | 结构性已满足；F10 以 F3 跨节点证据 + 静态校验（nodewire 无 node↔node 地址/帧）记录，不新增通道 |
| **F11** 代码边界 | 运行目录已不在 Hub（`<hubData>/agents/<id>` 不存在）；但 `app/workspace.go`、`agents.go:ensureAgentWorkspaceForStart`、`agent_view.go` WorktreePath/`AG_AGENT_WORKTREE`/`dshDefaults`、`cmd/main.go` `Workspace: workspace.New`、`tools_work.go:RemoveProjectWorktrees` 仍在；工具 tmp 在 `<hubData>/tmp` | **M6.3b 必须**：移除 Hub workspace/repo/worktree 双轨与执行期 DSH 本机默认值；F11 断言建项目/设 defaultProjectId/start 后 Hub 无 `workspaces/`、无 worktree、无 `agents/<id>/` 运行目录；Node 仅本地 workspace |
| **F12** 真实 session resume | 仅 fake runtime 的 `test/distributed`；Node 真实 CLI 未跑；本机 4 CLI 均存在（dsh/codex/claude/pi），远端 Linux 仅 claude | 见 §4：本机 Node 上 ≥1 个有凭据的真实 runtime（优先 Claude/Codex）sleep→wake 同 session 召回 marker；DSH 视凭据；Pi 外部阻塞 |

**M6.3 余项核对（收口前历史记录）**：① UI 节点选择器**已存在**（`web/src/components/Onboarding.vue` `setup-node-select`+`leaderNodeId`、`CreateLeaderDialog.vue` `dialog-node-select`、`NiumaDialog.vue`、`api/agents.ts` 透传 `nodeId`）——M6/ROADMAP 文档仍写“未做”，需回写；② M6.3b 未做（上表 F11）；③ DSH 默认值：`agent_view.go:dshDefaults` 与 `StartAgent` 仍用 Hub 本机 `dshconfig` 并先填，Node `executor.go:runtimeSpec` 只兜底空值——远端 DSH 会错配，须移出 Hub；④ 工具大输出 tmp 仍 Hub 本地（`knowledge_tools.go:materializeOutput`），远端真实 runtime 读不到（fake/本地不受影响）；⑤ 真实 Claude/DSH/Codex/Pi Node smoke 未做。

## 2. 切片顺序与写集（M6.3b → M6.4 → M6.5 → M6.6 → M6.7）

依赖：M6.3b 可立即并行（只动 Hub 清理）；M6.4 → M6.5 顺序（M6.5 复用唤醒/状态）；M6.6 与 M6.5 可在协议冻结后部分并行（reconcile 依赖 seq/snapshot）；M6.7 最后跑远程。

### S0 — M6.3b 清理（Stage4 关闭必须；约 0.5d，独立可并行）— ✅ done（2026-12-16）
- 写集：`internal/app/{workspace.go,agents.go,agent_view.go,setup.go,tools_work.go,app.go}`、`cmd/agent-groups/main.go`、`internal/infra/workspace/**`（删包）、相关测试（`workspace_test.go`、`setup_test.go` 的 repo 断言、`server_test.go`）、`web/src/components/leader/TeamPanel.vue` 若保留空 workspace 展示；文档回写。
- 动作：`StartAgent` 不再 `ensureAgentWorkspaceForStart`；`buildAgentSpec` 不产出 WorktreePath/AG_AGENT_WORKTREE 与 Hub `dshDefaults`（DSH 缺省由 Node `dshconfig` 负责；`dshDefaults` 仅保留为创建表单预填提示或改为节点能力）；`project_create`/`createProjectRecord` 只落项目元数据，不 clone/init repo（D8 非目标：不管理代码来源/仓库/worktree）；`/meta` 不再以 Hub 本机 DSH 配置作为执行默认。
- 验收：F11（Hub 无 repo/worktree/agents 运行目录）；`make check`、E2E 29/29 单 runner、F1–F4。风险：`project_create` 的 repoUrl/默认分支从“真实 git 行为”降为元数据（需在 D3/guide 标注）；`workspace_test` 改写。
- 判定：**必须**（F11 是 M6 退出标准）；tmp 远程化不在 S0（见 §4 决策）。

### S1 — M6.4 sleep / wake / session（约 1–1.5d，无 schema 变更）— ✅ done（2026-12-16）
- 协议：`internal/nodewire` 扩展 `AgentSnapshot{ProcessState}` + `node.agent.snapshot`（Node→Hub 全量快照，D8 目标帧）；`Agent` JSON 增 `processState/sessionState/nodeStatus/nodeName`（投影，不入库）。
- Node：`internal/node/{executor.go,ws.go,node.go}`：Executor 缓存 per-agent `runtime.AgentSpec`+session；idle timer（默认 10min；`AG_NODE_IDLE_TTL_MS` 可配）在 turn 完成且无 pending 时启动，到期 `Stop`（runtime session 保留）并置 `sleeping`/发 snapshot；`deliver` 对 sleeping 用缓存 spec + 原 `SessionID` `Spawn` 唤醒后发送；`sessionId` 持久到 `<nodeDataDir>/agents/<id>/state.json`（0600，M6.5 加 lastAppliedSeq）；hello/snapshot 带 processState。
- Hub：`internal/app/{node_broker.go,nodes.go,agents.go,delivery.go,runtime_events.go}`：维护内存 projections（snapshot/hello/acks/events 更新）；`decorateAgent` 输出；`deliverChunk` 发现 `processState != active` 或 Node 报 `AGENT_NOT_RUNNING` → 用 DB 配置+`SessionID` 先 `hub.agent.start` 唤醒（不改变用户可见 idle/stopped 语义）再投递；新增 `WAKE_TIMEOUT`（start ack 超时映射）；`sessionState`：live（active+session）/resumable（sleep/stopped+session）/missing。
- 测试：`node/executor_test.go`（短 TTL→sleep→wake→同 session、停止后不 wake、待处理不 sleep）；`app/node_broker_test.go`（snapshot 投影、idle 唤醒、显式 stopped 不唤醒）；harness **F5**（node2 短 TTL：poll `processState=sleeping`、`status=idle`；发消息→wake→reply、`sessionId` 前后一致，Node 日志/单测证进程 stop）。
- 风险：idle timer 与在途 turn/ack 竞态（用 per-agent 队列 + 事件状态门控）；fake runtime session 恒定 `fake-<id>`，F5 只证“同 id 复用”；真实 resume 由 F12 证。

### S2 — M6.5 持久 seq / offline / replay（约 2–3d；**需要 schema v8**；最高风险）— ✅ done（2026-12-16）
- **schema v8（唯一必需迁移）**：`internal/infra/sqlite/schema_v8.sql` + `db.go` 的 `LatestVersion=8`、`migrations_test.go`：`ALTER TABLE deliveries ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;` 回填每 agent 按 rowid 序号；`CREATE UNIQUE INDEX idx_deliveries_agent_seq ON deliveries(agent_id, seq);` 不新增表/列（Node `lastAppliedSeq` 存 node 本地 state 文件，Hub 以 hello 快照为准；`processState` 仍为投影）。**无 v9 计划**。
- Store/域：`shared.Delivery.Seq`；`ports`/`internal/infra/sqlite/notices_delivery.go` 增 seq 写入、`NextDeliverySeq`（同事务）、`ListDeliveriesForReplay(agentID)`（status pending/dispatched ORDER BY seq）、状态更新（pending/dispatched/applied/failed）；旧 `queued` 测试与 `recoverQueuedDeliveries` 替换。
- Hub `internal/app/{delivery.go,node_broker.go,nodes.go,nodeconn.go,app.go}`：
  - 每个 batch 原子分配 per-agent seq 并 insert `pending`；每 agent 串行发送（per-agent 队列/互斥）；发送前 `dispatched`；ack 成功 `applied` + cursor 前进 + notice 标已投；传输类错误（NODE_OFFLINE/AGENT_NOT_RUNNING/NODE_ACK_TIMEOUT/WAKE_TIMEOUT）**保留 pending/dispatched 不 failed、不 publish delivery.failed**，留给重连 replay；终态错误才 failed。
  - `hello.Agents[].lastAppliedSeq` 驱动 reconcile：对 pending/dispatched 行，`seq<=lastAppliedSeq` → ack 丢失，直接 `applied` + 用 message_ids 推进 cursor/notice；`seq>lastAppliedSeq` 且 room==当前 site → 确保 agent 唤醒后按 seq 重放（同 deliveryId）；room!=当前 site → 标 failed(`site changed`) 不投递、不推 cursor（site 变化时同样取消旧 site pending；新 site backlog 仍由 `afterSiteChangeDelivery` 从 cursor 生成）。`enqueueBacklog`/replay 需按 message_id 对已有 pending 去重，避免双重投递。
  - 启动：不再把 pending 标 failed；加载等待 hello/replay；对 `applied` 行做 cursor 幂等修复（crash 在 ack 与 cursor 之间）；Hub 重启后旧 idle agent 由 replay 的 ensureAwake 用 DB session 唤醒。
  - Node `internal/node/executor.go`：`state.json` 增 `lastAppliedSeq`；`handleDeliver`：`seq>0 && seq<=lastAppliedSeq` → 直接 ack `AppliedMode` 不调用 Manager；成功 `SendWithRequestID` 后先持久 seq/session 再 ack；启动加载 state 并以持久记录填 hello `Agents`（即使 Manager 无进程，status=stopped/sleeping）；`Seq` 原样回 ack。M6.3 `done` 缓存保留用于 `seq=0` 兼容。
- 测试：`sqlite` 迁移 v7→v8/回填/唯一索引；`app/delivery_replay_test.go`：seq 单调、离线 pending、ack 丢失按 lastAppliedSeq 结算不重复、Node 重启 replay、旧 site pending 取消、crash cursor 修复、并发/串行；`internal/hub` 真 WS fake node 丢 ack 后重连测试；harness **F6**（停 node→pending→起 node→按序一次）、**F7**（Node 重启 + ack 丢失 Go 测试 + 无重复 turn）、**F8**（Hub 重启 + pending replay + 旧 agent 唤醒）。回归 F1–F5、E2E 29/29。
- 风险：site×seq 语义（取消行、cursor 不前进）、重放重建 envelope（不存 text：pending 行按 message_ids 重建；已 applied 靠 lastAppliedSeq 短路）、notice/pending_cards 时点、旧测试状态名 `queued`；建议先落 schema+store+Node state，再接 Hub 队列，最后 replay/故障测试。

### S3 — M6.6 reconcile / 安全 / 部署（约 1–1.5d；依赖 S1/S2 的 snapshot+seq）— ✅ done（2026-12-16）
- 写集：`internal/app/{nodeconn.go,node_broker.go,nodes.go,agents.go,delivery.go,app.go}`、`internal/hub/nodews.go`、`internal/node/{executor.go,ws.go}`（如 snapshot/stop 补齐）、部署文档 `docs/guide/operator.md`（+新 `docs/guide/distributed-node.md` 或同页）与 node 启动模板（systemd/launchd 示例，可后置 S4）。
- Hub：`NodeConnected`/hello 调 reconcile：更新 snapshot/session；按节点 DB agents 对比：`starting/running` 但 Node 无活跃进程 → `stalled`（保留 session，可比 error 更可恢复）；`idle` 不主动拉起（等消息）；清 `processState/sessionState` 为未知/离线的合理值；Node 上多报/非本 node agent → 忽略并告警。`node.ack`/`node.agent.event` 先查 `agents.node_id==nodeID` 再路由（ownership 校验）。Hub 启动时把上次 `starting/running` 无进程的 agent 标 `stalled` 等 reconcile。`RevokeNode` 收尾：该 node non-terminal agents → `stopped`（保留 session）+ 失败/取消其 pending（错误 `NODE_OFFLINE`/`node revoked`）；F9。
- Node：hello 带全量 `Agents`（含持久 sleeping/stopped + lastAppliedSeq/session）；`node.agent.snapshot` 在启动/休眠/唤醒/停止时发；revoked 停止全部并退出（现有 `StopAll`+`ErrNodeRevoked` 保留，补 harness 断言）。
- 错误码/安全：补 `WAKE_TIMEOUT`（`shared/errors.go`/HTTPStatus）；node token 撤销已有、轮换留 Stage5（除非快）；协议不匹配/错误 token 已有；WSS 生产经 TLS 终结（Hub 只监 loopback/反代，文档给 Caddy/Nginx 示例，Node 只出站）；Node 无 shell API（现有仅 agent 命令帧）；data dir/workspace 0700、token 0600 复核；审计/日志不泄 token。
- F10：以 F3 跨节点 + 代码事实（node 只连 Hub、无 node↔node 帧/地址）在验收记录/单测中固化，不新增通道。F11 依赖 S0。
- 测试：`hub/nodews_test.go`（hello reconcile、revoked agent 状态、ownership 拒绝）、`app/node_broker_test.go`/`placement_test.go`（stalled/stop 投影）；harness **F9**（revoke node2：agent stopped、node WS 退出/401、pending 处理）、**F11**（S0 后 Hub 无 repo/worktree）；F10 证据记录。
- 退出判定：M6.6 本片必须 = reconcile + 撤销/归属 + F9/F10/F11 证据 + 部署/TLS 文档；**可归 Stage5 发布前**：TLS 证书自动签发/反代实际部署、launchd/systemd 安装脚本、node token 轮换 UI/API、远程 CI runner、签名/公证、HA。

### S4 — M6.7 远程 Linux flow 验收（约 0.5–1d；依赖 S0–S3）— ✅ done（2026-12-16）
- **只读探测结果（2026-12-16，已执行）**：`ssh -o BatchMode=yes cloud` 可用（`cloud`=43.153.79.19 root, key `~/.ssh/id_ed25519_cloud_20260520`）；`x86_64` Linux（OpenCloudOS, kernel 6.6, 2 CPU, ~3.6GB RAM, `/tmp` 41G 可用）；**无 go**；有 `node`（fnm 路径）/`python3`/`sqlite3`/`git`；runtime CLI 仅 `claude` 存在（dsh/codex/pi 缺）；30000–39999 无监听；22/80/22067/22070 有既有服务勿碰。
- 远程现状：`/tmp/ag-s4`（旧 Mac Hub `http://127.0.0.1:46123` 的 node 数据+node.json）仍有两个旧 `agent-groups node run` 进程（`node.log` ~12MB 持续增大），`/tmp/ag-flow` 旧目录；**只读探测未改动**。需 lead/boss 许可后在新 `/tmp/ag-flow-<ts>/` 跑（或授权清理旧 `/tmp/ag-s4` 进程；不碰现有服务/目录）。
- 方案：本地 `GOOS=linux GOARCH=amd64 go build -o /tmp/ag-linux/agent-groups ./cmd/agent-groups`（modernc sqlite 纯 Go）；scp 二进制 + `test/distributed/{lib,run}.mjs` 到远程新临时目录；远程用同一 `run.mjs --bin <linux-bin> --flows F1,F2,F3,F4,F5,...,F11`（全 fake runtime；harness 全本地在远程跑，`node` 可用；F12 远程仅 claude 且凭据未知）。补充跨机（异地）证明：Mac Hub ↔ `cloud` Node 用 `ssh -R <P>:127.0.0.1:<P> cloud` 同端口转发跑 F1/F2/F4（Hub 端口与转发端口一致，Node 的 MCPUrl 才能同地址可达；可选，不强制）。验收记录写 `docs/stage4/evidence/`（或 M6 文档 as-built）：命令、日志、节点/交付/session 快照；F12 见 §4 本机 smoke。

## 3. 测试与回归门禁（每片）
- 每片：`gofmt`/`go vet`；`make check`；`go test ./... -count=1`（24 包基线）；受影响 targeted tests + race（`go test -race ./internal/node/... ./internal/app/...`）。
- `make e2e`：**单 runner**（并发两 runner 会 SQLite busy）；基线 **29/29 passed**，不得回归；涉及 UI 不改契约。
- `node test/distributed/run.mjs --bin bin/agent-groups`：现有 F1–F4 必绿；每片新增 F5/F6/F7/F8/F9/F11（建议同一 harness `flowDefs` 扩展；注意共享 office 回声/1KB tmp 截断/SQLite 单 runner 既有约定）；F10 证据化。
- 每片结束更新 M6/D8/D6/ROADMAP 的 as-built，不提前宣称；远程记录独立留存。时间预算合计约 5–7 人日实现 + 验证（S0 0.5、S1 1–1.5、S2 2–3、S3 1–1.5、S4 0.5–1）。

## 4. 收口前待拍板 / 推荐默认（均已按推荐默认执行）
1. **M6.3b 清理范围（已执行）**：删 Hub workspace/repo/worktree 与执行期 DSH 本机默认值（F11）；`project_create` 的 `repoUrl` 降为元数据、不再 clone（与 D8 非目标一致）；**远程 tmp 读取**建议本阶段不做跨机文件传输，作为已知限制记入文档（Stage4 远程用 fake；F12 本机/小输出），Stage5 再设计（推荐）。
2. **F12 真实 resume 验收口径（已按推荐执行）**：「≥1 个有凭据真实 runtime 在 Node 上完成 sleep→wake 同 session 续聊并召回 marker」→ **实际：Claude Code PASS**（[evidence/F12-real-runtime.md](evidence/F12-real-runtime.md)）；Codex/DSH/Pi 未跑（Pi 外部阻塞；DSH 凭据待补），4×真机 smoke 仍按 D6 为里程碑手工项、非 CI 门禁。
3. **远程验收许可/范围**：`cloud` 可 SSH（只读探测已证）；需许可是否清理旧 `/tmp/ag-s4` 进程/目录、是否只允许新 `/tmp/ag-flow-*`；推荐新目录跑、不碰既有服务，旧进程可留或经批准清理。
4. **部署/TLS 归属**：推荐 M6.6 只交可复现的部署/TLS/daemon 文档 + 反代示例，实际证书/安装器/签名/轮换留 Stage5；若要求远程 TLS 实测则需反代/域名/证书资源。
5. **Stage4 关闭判定**：M6.4–M6.7 全绿 + F1–F12 证据（F10/F11 为证据/清理项，F12 按上口径）+ `make check`/E2E 29/29/远程记录 + as-built 文档回写 + M7 boss 验收（W1–W11 已落、E2E 29/29）+ review 材料更新与 boss 确认；完成后才关闭 Stage4、启动 Stage5。可后置 Stage5：TLS 自动化/安装器/证书、token 轮换、远程 CI、签名/公证、Pi/DSH 凭据、并发 E2E SQLite、富文本/知识全文（已后置）。**实际结果（2026-12-17）**：boss 验收通过 Stage 4 并关闭（M6+M7 在范围内；2026-12-17 跨机 C1–C5 补验 ALL PASS）；review 23 篇未逐篇重写（以 as-built/evidence 为准）；遗留边界随验收接受，由 Stage 5 自举/发布处理。见 [acceptance.md](acceptance.md)。
