# M6：Hub–Node 分布式执行

- 状态：**M6 已随 Stage 4 验收通过并关闭（2026-12-17；Stage 5 进行中，2026-12-17 启动）**；M6.1–M6.7 全部落地并验证：M6.3 第一片 → UI 节点选择器 + M6.3b 清理 → M6.4 sleep/wake → M6.5 schema **v8** seq/replay/离线排队 → M6.6 reconcile/revoke/安全部署文档 → M6.7 远程 Linux（`test/distributed` **F1–F11 本地 64.7s / 远程 49.7s ALL PASS，`--strict`**）+ F12 真实 Claude sleep→wake 同 session PASS；2026-12-17 跨机 Hub↔Node 补验（Mac Hub ↔ `ssh cloud` Linux Node，SSH 反向同端口隧道）**C1–C5 ALL PASS 112.2s**（`4ea91c5`）；`make check`/`go test ./... -count=1` 绿、E2E **29/29 passed**（schema v8 适配后）；证据见 [evidence/README.md](evidence/README.md)（[M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)、[M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)、[F12-real-runtime.md](evidence/F12-real-runtime.md)）；范围不变。**验收（2026-12-17）**：boss 验收通过 Stage 4（M6 在验收范围内）；已知边界随验收接受、由 Stage 5 自举/发布处理（见 [acceptance.md](acceptance.md)、[evidence/README.md](evidence/README.md)）。
- 前置：[Stage2 ADR-0011 + S4/S5](../stage2/decisions/ADR-0011-hub-node-execution.md)、[Stage3 D8](../stage3/D8-hub-node-execution.md)、[Stage1 25](../stage1/25-distributed-execution.md)
- 目标：Hub 纯控制面；每台执行机器 `ag-node`；agent 可跨机器运行；单机也走 hub+node 两进程
- 非目标：不做代码/仓库管理、不做 agent 迁移、不做 run 调度、不做 Stage4 旧数据兼容

> **CR-003 边界 note（2026-12-15）**：M6 范围不变（分布式执行）；CR-003 新增独立的 **M7 SECRETARY**（[M7-secretary.md](M7-secretary.md)），不混入 M6.3–M6.7。M7 依赖 M6 完成，顺序为 **M6 → M7 → Stage 5**；M6 完成后 Stage 4 仍不关闭，直到 M7 完成。M7 会把 onboarding 改为 8 步（05 节点 → 06 secretary → 07 leader 可选 → 08 项目可选）；本文件 M6.2 中“当前设备接入节点 / 06 leader / 07 项目”的描述是 M7 前的当前实现，M6 阶段不提前改；M6 flow 验收（F1–F12）不受 CR-003 影响。

## M6.1 契约与骨架

- 定稿协议帧/错误码/schema；
- Node token/join token；
- `nodes` 表、`agents.node_id`、delivery seq/checkpoint；
- `ag hub` / `ag node join` / `ag node run` 子命令骨架；
- 删除 Hub 内 `workspace.Manager` 与直连 `runtime.Manager` 路径（Stage4 未发布，直接替换）。

退出：单测覆盖 token/seq/状态机；D8 更新。

## M6.2 ag-node / 连接

- ✅ Node 注册、join token 换 node token；
- ✅ HTTP heartbeat、能力上报（本机 CLI 检测）；
- ✅ 节点撤销/重命名/能力 API；
- ✅ 设置 → 执行节点 UI（列表/状态/添加节点/join 命令/重命名/撤销/刷新/轮询）；
- ✅ Setup 05 当前设备接入节点：**默认自动拉起本机 node 子进程**，无需手动命令；节点默认名取设备名（macOS ComputerName / Linux hostname / Windows COMPUTERNAME，`AG_NODE_NAME` 可覆盖）；失败时显示 token/命令兜底；下方可跳过（M7 后为 8 步：05 节点 → 06 秘书必选 → 07 leader 可选 → 08 项目可选）；
- ✅ `ag node join/run/status`，node.json 0600，workspace root；
- ✅ WSS 帧/hello/welcome/heartbeat、node token 鉴权、断线重连（Node run 默认走 WSS；HTTP heartbeat 仅保留为 `--once` 调试）；
- ✅ Broker 连接注册表：Hub 可按 nodeId 下发命令，Node 回 ack；M6.3 第一片已接 Node 执行器（见 M6.3）；
- ✅ Node 在 `node.hello` 中上报当前 agent 快照（M6.3 第一片：`agents[]` = agentId/status/sessionId；M6.4–M6.6 已扩展为含 `processState/sessionState` 与持久 `lastAppliedSeq`，Hub 按快照投影并在 hello/`node.agent.snapshot` 时 reconcile——见后各节 As-built）。

退出：本机 Hub + 远程 Linux Node 可 online；WSS 连接/心跳/命令通道已通；agent 执行器已在 M6.3 第一片接入。

## M6.3 Agent 放置与执行（完成：第一片 2026-12-16 落地，余项随 M6.3b/M6.4 收口）

> **As-built（2026-12-16）**：第一片 + 余项均已完成：① UI 节点选择器随 Stage 4 重构落地（`Onboarding.vue` `setup-node-select`、`CreateLeaderDialog.vue` `dialog-node-select`、`NiumaDialog.vue`、`worker_spawn`、`PATCH /agents/{id}/config` 启动前 `nodeId`）；② **M6.3b 清理完成**：移除 Hub `workspace`/repo clone/worktree 双轨与执行期 Hub `dshDefaults`，`project_create` 的 `repoUrl/default_branch` 仅作元数据，DSH 默认值由 Node 本地配置提供（F11 验证 Hub 无 `workspaces/`/nested `.git`/`agents/<id>/` 运行目录）；③ 远程 tmp 跨机传输未做，留 Stage 5（本地/远程 fake runtime 与 F12 本机 Claude 均不受影响，MCP 大输出以 tmp 路径回传需本机读）。证据：F1–F11 见 [evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)、F12 见 [evidence/F12-real-runtime.md](evidence/F12-real-runtime.md)。

第一片（2026-12-16；当时 `make check` 绿、基线 Playwright E2E 21/21、`node test/distributed/run.mjs` F1–F4 ALL PASS）：

- ✅ Hub 控制面：`ag hub` 不再创建 `runtime.Manager`；`Deps.Runtime=nil` 时启用 Hub 侧 `nodeBroker`（实现 `runtime.Port`），`agent.start/deliver/stop/cancel` 经 WSS 下发到 Node；Hub 不 spawn CLI。
- ✅ Node 执行面：`internal/node/executor.go` 的 `Executor` 在 Node 本地持有 `runtime.Manager`；按 agent 串行执行 `hub.agent.start/deliver/stop/cancel`，回传 `node.ack` 与 `node.agent.event`（ready/turn.*/status/fatal）。workspace 为 `<workspaceRoot>/<agentId>`，runtime 状态/session 落 Node 数据目录；DSH 缺省 model/provider 由 Node 本地 DSH 配置提供（M6.3b 已移除执行期 Hub `dshDefaults`；Hub 仅保留创建表单预填提示）。
- ✅ Placement API + UI 节点选择器：`POST /api/v1/agents` 与 `worker_spawn` 接受 `nodeId`；UI 在 Onboarding/CreateLeaderDialog/NiumaDialog 可选节点；leader 默认本地 node、niuma 默认 leader 所在 node 并允许改选其他 node；`PATCH /api/v1/agents/{id}/config` 仅启动前可改 `nodeId`，启动后 `NODE_IMMUTABLE`（409）；启动校验 Node online + 能力（`NODE_OFFLINE` / `RUNTIME_UNAVAILABLE`），创建时允许先选离线 Node。`agents.node_id` 持久化并在 agent 详情/列表及 MCP compact agent 返回。
- ✅ 协议 v1（`internal/nodewire`）：`node.hello`/`node.welcome` 带 `protocol=1`，不匹配回 `PROTOCOL_MISMATCH` 并断开；双向 4 MiB read limit；`node.ack` 带 `appliedMode/sessionId/runtimeVersion/errorCode`；`hub.agent.start` 的 wire spec 不含 Hub 本地 `cwd/worktreePath/env`，仅允许 agent 自己的 MCP token 过线；`hub.node.revoked` 时 Node 停止全部 agent 且不再重连。
- ✅ fake runtime 能力：`AG_E2E_FAKE_RUNTIME=1` 时 Node 在能力上报中广告 `fake` runtime（供 headless harness / E2E），不设置不广告。
- ✅ headless flow harness：`test/distributed/run.mjs`（真实二进制 + 独立 Node 进程 + 临时目录）覆盖 **F1–F4**：F1 join/WSS online/能力/heartbeat/错误 token；F2 leader 默认落 local node、node 侧执行（Hub 无 runtime 目录）、deliver 回复；F3 leader→node2、niuma 默认继承/改选 local、启动后锁定；F4 start/deliver/turn 回传/stop+重启、离线 Node 与 runtime 不匹配拒绝。详见 [test/distributed/README.md](../../test/distributed/README.md)。
- ✅ M6.3 余项（2026-12-16 收口）：UI 节点选择器已落（Onboarding/CreateLeaderDialog/NiumaDialog/`worker_spawn`/`PATCH`）；M6.3b 已清理 Hub workspace/repo/worktree 与执行期 Hub `dshDefaults`，`agents.node_id` 旧行首启固化、schema 仍 nullable；远程 tmp 跨机传输明确留 Stage 5。
- 已知边界 / 未做：`cancel` 帧 harness 未单独断言（单测覆盖）；15s WSS heartbeat 周期单测覆盖、harness 走 HTTP heartbeat；真实 Node 端 smoke 只做 Claude（F12；Codex/DSH/Pi 未跑，Pi 外部阻塞）。

退出：Hub 不 spawn CLI；CLI 在 Node；消息经 Hub；放置规则可验证——**M6.3 已满足**（F1–F11 本地/远程 ALL PASS）。

## M6.4 休眠 / 唤醒 / session

- agent idle TTL；进程关闭；
- runtime session 数据/id 保留；
- 消息到达用同一 session id resume；
- `processState` / `sessionState`；
- session 丢失/不支持明确降级。

**As-built（✅ 2026-12-16 完成）**：
- Node `Executor` 缓存 per-agent `AgentSpec`+session；idle TTL（默认 10min，`AG_NODE_IDLE_TTL_MS` 可配）到期休眠并持久 `state.json`（0600）；Hub 投影 `processState/sessionState` 与 `nodeStatus/nodeName`（`GET /agents` 等）；`node.hello`/`node.agent.snapshot` 上报快照；deliver 对 sleeping agent 用同 `sessionId` 唤醒后投递；显式 stopped 不自动唤醒。
- 证据：F5（fake runtime：`processState=sleeping`、`status=idle`、`sessionState=resumable`，消息唤醒同 session 回复，显式 stop 后不再唤醒）见 [test/distributed/README.md](../../test/distributed/README.md)；**F12 真实 Claude Code** 本机真实 ag-node sleep→wake 同 session 并召回上一轮 marker PASS，见 [evidence/F12-real-runtime.md](evidence/F12-real-runtime.md)。仅 Claude；Codex/DSH/Pi 未跑。

退出：fake runtime 完整 sleep/wake ✅；真实 Claude resume smoke ✅（F12；DSH 未做，凭据待补）。

## M6.5 Delivery backlog / 重启

- 每 agent delivery seq；
- Node `lastAppliedSeq` 持久化；
- ack 丢失/重发/去重；
- Node 离线 pending、重连 replay；
- Hub 重启恢复；
- reconcile（期望状态 vs Node 快照）。

**As-built（✅ 2026-12-16 完成）**：
- **schema v8**（`schema_v8.sql`，`LatestVersion=8`）：`deliveries.seq` + 每 agent 回填 + `UNIQUE(agent_id, seq)`；delivery 状态 `pending/dispatched/applied/failed`；每 agent 串行发送；传输类错误保留 pending 等待重连重放，终态错误才 failed；site 变更取消旧 site pending。
- Node `agents/<id>/state.json` 持久 `lastAppliedSeq/lastAppliedMode`；`seq <= lastAppliedSeq` 直接重 ack 不重复执行；`hello.agents[]` 上报持久 seq 驱动 replay/reconcile；Hub 启动保留 pending/dispatched 并在 Node 重连后按 seq 重放；旧 idle agent 可由 replay 用 DB session 唤醒。
- 证据：F6（Node 离线 pending → 重连按序恰好一次）、F7（Node 重启：已应用不重放，`lastAppliedSeq=3`，离线 pending 补齐）、F8（Hub 硬杀重启：pending 保留 → 重连 replay → 旧 idle 同 session 唤醒）本地/远程 ALL PASS；ack 丢失短路由 Go fake-WS 测试覆盖。详见 [evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)。

退出：Node 重启、Hub 重启、双重启、ack 丢失均不丢不重 ✅。

## M6.6 安全 / 部署

- WSS/TLS 终止；
- join token 一次性/过期；
- node token 撤销/轮换；
- Node 无 shell API；MCP agent token；
- Node 数据目录/workspace root 隔离；
- 部署脚本/`launchd`/systemd 文档（可后置到 M6.7）。

**As-built（✅ 2026-12-16 完成）**：
- reconcile：启动/hello/`node.agent.snapshot` 以 Node 快照校准 DB；`starting/running` 无进程 → `stalled`（保留 session，可 auto-wake）；idle 不主动拉起；Node 上多报/非本 node agent 忽略并告警；ack/event 先校验 ownership（`agents.node_id`）。
- 撤销：`RevokeNode` → Node 停全部 agent 并退出、token 401 不再重连；该 node agents → `stopped`（保留 session/`sessionState=resumable`）；pending → failed 且不再 replay；写审计。
- 安全/部署：协议 v1 版本拒绝、错误/撤销 token 401、4 MiB frame limit、token/state 0600 已落并有测试；可复制部署文档 `docs/guide/distributed-node.md`（Caddy/Nginx TLS 终止反代、systemd/launchd、join/run、目录权限、升级/撤销、排障）；真实证书自动签发/安装器/token 轮换/HA 留 Stage 5。
- 证据：F9（revoke）、F10（静态帧边界 + 跨 node leader↔niuma 经 Hub 回复）、F11（Hub 无 repo/worktree/agent 运行目录）ALL PASS；见 [evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)。

退出：错误 token、撤销、版本不匹配均拒绝；Hub 不访问 Node 文件 ✅。

## M6.7 远程 flow 验收

使用独立机器（本机 SSH config `cloud`，43.153.79.19）：

- 交叉编译 Linux `ag-hub`/`ag-node`，scp；
- 临时目录 `/tmp/ag-flow-*`，端口 30000–39999，不碰现有 Multica/nginx；
- 跑完整 flow（见下）；
- 记录命令、日志、delivery/session 快照。

**As-built（✅ 2026-12-16 完成）**：远程 `ssh cloud`（43.153.79.19，OpenCloudOS 9.4 x86_64，2 CPU）新目录 `/tmp/ag-flow-m67-20261216-1858`，交叉编译 Linux 二进制与 harness；远程单 runner（同一 Linux 主机 hub + 5 nodes，fake runtime）**F1–F11 ALL PASS，49.7s，`--strict`，leftover processes none**；本地 **F1–F11 ALL PASS，64.7s**。首跑远程 F6 18ms 失败为 harness 竞态（`missing sessionId`：立即 idle 但 ready 事件未到），改 `waitAgentReadySession` 后全绿（test-side，非产品缺陷；最终 `run.mjs` sha256 前缀 `f58cd83d…` 本地=远程）。旧 `/tmp/ag-s4`、`/tmp/ag-flow` 只读未触碰。完整记录见 [evidence/M6.7-remote-linux.md](evidence/M6.7-remote-linux.md)。范围边界：同机单 runner，未做跨机 Hub↔Node（2026-12-17 另行跨机补验，见下）；远程未跑真实 claude；TLS 反代/守护进程为文档示例（留 Stage 5）。

**跨机补验（2026-12-17，task-86）**：boss 要求单独验证不同机器上的 Hub↔Node —— `test/distributed/cross-machine.mjs` 启 Mac 本机 Hub + 远程 `ssh cloud` Linux Node，经 `ssh -N -R 46321:127.0.0.1:46321 cloud` 同端口反向隧道（真实 WSS；MCP URL 同 loopback）跑 **C1–C5 ALL PASS，112.2s**：远程 Node join/online（linux/amd64，runtimes `[claude, fake]`）→ 显式放置 leader 在远端执行、boss 消息→Hub→远端 fake→MCP 经隧道回 Hub→回复落库/delivery applied → stop/restart 同 session → idle sleep/wake 同 session（TTL 1500ms）→ revoke 后 Node 退出/agent stopped/session 保留/旧 token 重连 401；Hub/本机无该 agent runtime 目录；旧 `/tmp/ag-s4` 未触碰。证据 [evidence/M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)。仍存边界：SSH 隧道承载≠公网直连 TLS/WSS 证书验证；跨机仅 fake runtime；未做跨机 F6–F8 故障注入。

## M6.8 清理延期能力：容器 / 镜像 / exec（CR-002）

- 容器/镜像/exec 已移出 v1，转入 [Stage Extra](../stage-extra/container-delivery.md)；
- 已完成清理（2026-12-15）：
  - [x] 移除容器/镜像 MCP 工具注册与 handler（9 个工具；工具面 61→52）；
  - [x] 移除 dockerRunner/docker 包、App 依赖、配置；
  - [x] schema v6 删除 `images/containers/container_execs` 与 `projects.container_config`；
  - [x] 移除 Leader 配置“容器操作”权限/UI 与后端权限字段；
  - [x] 移除容器单测（E7/container tests）与 fake docker；
  - [x] 清理 guide/文档中的容器使用说明。
- 清理后 `make check` 通过，E2E 21/21 通过。
- 清理完成前，不得把容器能力写入 v1 发布说明或验收。

## Flow 验收矩阵（不跑 UI）

| ID | Flow | 通过标准 | 结果 / 证据（2026-12-16） |
|---|---|---|---|
| M6-F1 | Node join/心跳/能力 | 远程 Node online，能力正确，错误 token 拒绝 | ✅ 本地+远程 harness（F1） |
| M6-F2 | leader 放置 | 指定 Node 执行，Hub 本机无 CLI | ✅ 本地+远程 harness（F2） |
| M6-F3 | niuma 默认/其他 Node | 默认 leader Node；可改选；启动后锁定 | ✅ 本地+远程 harness（F3；含共享 office） |
| M6-F4 | start/deliver/stop | 消息到 Node，turn 回传，ack applied | ✅ 本地+远程 harness（F4） |
| M6-F5 | idle sleep/wake | 进程退出；session id 不变；消息唤醒 | ✅ F5（fake）+ F12 真实 Claude（[evidence](evidence/F12-real-runtime.md)） |
| M6-F6 | Node 离线排队 | pending；恢复后按序 | ✅ 本地+远程 harness（F6；远程首跑 harness 竞态已修） |
| M6-F7 | Node 重启/ack 丢失 | lastAppliedSeq 对齐；不丢不重 | ✅ F7（harness）+ ack 丢失 Go fake-WS 测试 |
| M6-F8 | Hub 重启 | pending/Node 重连/状态恢复 | ✅ 本地+远程 harness（F8；旧 idle 同 session 唤醒） |
| M6-F9 | Node 撤销 | 停止 agent，不能重连 | ✅ 本地+远程 harness（F9） |
| M6-F10 | Hub-only 协作 | 同/跨 Node 都经 Hub；阻断 Node 间网络不影响 | ✅ F10（静态帧边界 + 跨 node leader↔niuma） |
| M6-F11 | 代码边界 | Hub 无 repo/worktree；Node 只用本地 workspace | ✅ 本地+远程 harness（F11；M6.3b 清理） |
| M6-F12 | 真实 session resume | Claude/DSH 可用时休眠后继续原会话 | ✅ F12 真实 Claude Code（仅 Claude；[evidence](evidence/F12-real-runtime.md)） |

详细测试策略见 [D6 D8 增量](../stage3/D6-testing-ci-frontend.md) 和 [D8 §14](../stage3/D8-hub-node-execution.md)。

**覆盖结论（2026-12-16 最终）**：M6-F1–F11 由 `node test/distributed/run.mjs`（headless，真实二进制 + 独立 Node 进程 + 临时目录，fake runtime）覆盖，**本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**；M6-F12 由本机真实 Claude Code smoke 覆盖 PASS（[evidence/F12-real-runtime.md](evidence/F12-real-runtime.md)）。已知边界：远程 F1–F11 验收为同一 Linux 主机单 runner（hub+5 nodes）；跨机 Hub↔Node 已由 `cross-machine.mjs` 补验 C1–C5 PASS（SSH 隧道 + fake runtime，见 [evidence/M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)），公网直连 TLS/WSS 证书验证、跨机真实模型、跨机 F6–F8 故障注入仍未做；远程未跑真实模型；Codex/DSH/Pi 真实 Node smoke 未跑（Pi 外部阻塞）；ack 丢失短路由 Go fake-WS 覆盖；`cancel` 帧 harness 未单独断言；15s WSS heartbeat 周期单测覆盖。

## 当前进度

- 2026-12-14：schema v5（nodes/node_join_tokens/agents.node_id）、Node API、`ag node` join/heartbeat/status、node token、能力检测已提交 `d754f03`；
- 2026-12-15：WSS node channel + Broker connection registry + node ack skeleton；Node run 默认 WSS，测试 `TestNodeWebSocketHelloAndHeartbeat`；
- 已在 Mac 本机 + 远程 Linux（SSH tunnel）验证 join/heartbeat/list/capabilities；Settings 执行节点 UI 已接真实 API，E2E N1 覆盖；
- 2026-12-16：**M6.3 第一片**——Hub 去掉 `runtime.Manager`（`nodeBroker` → WSS 下发 start/deliver/stop/cancel）；placement API（`nodeId`、默认本地/leader node、启动校验、启动后锁定）；Node `Executor` + `runtime.Manager` 执行并回 ack/event；协议 v1（protocol 校验、4 MiB read limit、ack/event/revoked）；`AG_E2E_FAKE_RUNTIME` 在 Node 广告 `fake`；`test/distributed` F1–F4 ALL PASS，Playwright E2E 21/21（重构前基线；Stage4 重构后 29/29），`make check` 绿；
- 2026-12-16：**共享 office（M7）适配**——`test/distributed` harness 随共享 office 调整（同 roomId、boss 403、leader 先 `room_read` 追平再 `room_say`、一次广播两 niuma 回复、二次发言回归）；**F1–F4 ALL PASS（连续 4 次）**；见 [test/distributed/README.md](../../test/distributed/README.md)；
- 2026-12-16 路径变更：Hub agent token 文件 `agents/<id>/agent.json` → `agents/<id>.json`；工具大输出 tmp → `<hubData>/tmp/<id>/.agent-groups/tmp`；自动拉起的本机 node 数据目录 → `<hubDataDir>-node`（workspace 默认 `~/.agent-groups-workspace`，`AG_NODE_WORKSPACE_ROOT` 可覆盖）；
- 2026-12-16：**M6 收口（M6.3b–M6.6）**——提交 `247d5f7`：M6.3b 清理（Hub 无 workspace/repo/worktree、无执行期 Hub dshDefaults、project repoUrl 元数据）；M6.4 idle sleep/wake + session/`processState`/`sessionState`/`nodeStatus`/`nodeName` + snapshot/hello 投影；M6.5 **schema v8** `deliveries.seq`/唯一索引 + Node `state.json` `lastAppliedSeq/lastAppliedMode` + 离线 pending/hello replay/ack 丢失/Hub 重启/site cancel；M6.6 startup/hello reconcile、ownership fence、RevokeNode 收尾与审计、`docs/guide/distributed-node.md` 部署/TLS 示例；
- 2026-12-16：E2E 随 schema v8 适配（`6652b3b`），**29/29 passed**（23 spec 文件 / 29 tests，单 runner，1.2m，exit 0）；
- 2026-12-16：**最终 distributed 验收**（`1d4f9e8`）——本地 **F1–F11 ALL PASS（64.7s）**、远程 Linux OpenCloudOS **F1–F11 ALL PASS（49.7s，`--strict`）**；**F12 真实 Claude Code sleep→wake 同 session PASS**（本机真实 ag-node）；证据 [evidence/README.md](evidence/README.md)；
- 2026-12-17：**跨机 Hub↔Node 补验**（`test/distributed/cross-machine.mjs`，SSH 反向同端口隧道 46321）：Mac 本机 Hub ↔ `ssh cloud` Linux Node **C1–C5 ALL PASS（112.2s）**（对齐 F1/F2/F4/F5/F9；fake runtime 仅远程；join/online → 远端执行/回复落库 → stop/restart 同 session → idle sleep/wake 同 session → revoke 退出/旧 token 401）；证据 [evidence/M6.7-cross-machine.md](evidence/M6.7-cross-machine.md)；
- 下一步：**M6 已随 Stage 4 验收通过（2026-12-17）；Stage 4 已关闭，Stage 5 进行中**。遗留边界见 [acceptance.md](acceptance.md)「已知边界」、[README.md](README.md) 与 [evidence/README.md](evidence/README.md)，由 Stage 5 自举/发布处理。

## 交付物

- 代码：hub/node 子命令、Node broker/protocol、node runtime manager、delivery seq/replay；
- DB migration；
- API/Node management；
- headless flow harness `test/distributed/`；
- 远程验收记录；
- review：`review/` 23 篇为较早基线（M0–M5）；M6/M7 增量未另补 review 篇，当前 as-built/证据以本文件、[M6-completion-plan.md](M6-completion-plan.md)、[M7-secretary.md](M7-secretary.md)、[evidence/](evidence/README.md) 与 [review/README.md](review/README.md) 顶部说明为准；
- 文档 as-built 更新 D1–D8、Stage1 状态、ROADMAP。

## 退出标准

- M6.1–M6.7 全部完成；
- M6-F1–F12 有自动化或明确人工证据；
- `make check` 绿；
- 分布式 flow harness 绿；
- 单机 hub+node 和远程 Node 都通过；
- review 材料完成并 boss 确认；
- Stage 4 才能重新标记完成，Stage 5 才可开始。

**退出判定（2026-12-16；2026-12-17 跨机补验）**：M6.1–M6.7 实现+验证完成；F1–F12 证据齐（F1–F11 本地/远程 ALL PASS；F12 Claude PASS；跨机 Hub↔Node C1–C5 ALL PASS，fake runtime/SSH 隧道）；`make check` 绿、`go test ./... -count=1` 全绿、E2E 29/29 passed、单机 hub+node 与远程 Linux Node 均通过；review 材料未另补（以 as-built/evidence 为准）；**2026-12-17 boss 验收通过 Stage 4，Stage 4 已关闭，Stage 5 已启动（2026-12-17）**；遗留边界随验收接受、由 Stage 5 处理（见 [acceptance.md](acceptance.md)）。
