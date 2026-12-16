# M6：Hub–Node 分布式执行

- 状态：**进行中（2026-12-16）**；M6.1/M6.2 已落；**M6.3 第一片（2026-12-16）已实现并进入终验**：placement API、Hub nodeBroker、Node Executor、协议 v1、`test/distributed` F1–F4（共享 office 适配后 **F1–F4 ALL PASS**；Stage4 重构后 E2E 29/29 通过，待 boss 验收）；M6.3 余项（UI 节点选择器、M6.3b）与 M6.4–M6.7 未做；Stage 4 尚未关闭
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
- ✅ Setup 05 当前设备接入节点：**默认自动拉起本机 node 子进程**，无需手动命令；节点默认名取设备名（macOS ComputerName / Linux hostname / Windows COMPUTERNAME，`AG_NODE_NAME` 可覆盖）；失败时显示 token/命令兜底；下方可跳过；06 leader，07 项目；
- ✅ `ag node join/run/status`，node.json 0600，workspace root；
- ✅ WSS 帧/hello/welcome/heartbeat、node token 鉴权、断线重连（Node run 默认走 WSS；HTTP heartbeat 仅保留为 `--once` 调试）；
- ✅ Broker 连接注册表：Hub 可按 nodeId 下发命令，Node 回 ack；M6.3 第一片已接 Node 执行器（见 M6.3）；
- ✅ Node 在 `node.hello` 中上报当前 agent 快照（M6.3 第一片：`agents[]` = agentId/status/sessionId；Hub 目前仅记录，`lastAppliedSeq` 恒 0，reconcile 未做）。

退出：本机 Hub + 远程 Linux Node 可 online；WSS 连接/心跳/命令通道已通；agent 执行器已在 M6.3 第一片接入。

## M6.3 Agent 放置与执行（进行中：第一片已实现，2026-12-16）

第一片（2026-12-16；`make check` 绿、当时基线 Playwright E2E 21/21、`node test/distributed/run.mjs` F1–F4 ALL PASS；Stage4 重构后 E2E 为 29/29 passed）：

- ✅ Hub 控制面：`ag hub` 不再创建 `runtime.Manager`；`Deps.Runtime=nil` 时启用 Hub 侧 `nodeBroker`（实现 `runtime.Port`），`agent.start/deliver/stop/cancel` 经 WSS 下发到 Node；Hub 不 spawn CLI。
- ✅ Node 执行面：`internal/node/executor.go` 的 `Executor` 在 Node 本地持有 `runtime.Manager`；按 agent 串行执行 `hub.agent.start/deliver/stop/cancel`，回传 `node.ack` 与 `node.agent.event`（ready/turn.*/status/fatal）。workspace 为 `<workspaceRoot>/<agentId>`，runtime 状态/session 落 Node 数据目录；DSH 缺省 model/provider 在 Node 侧也可读 Node 本地 DSH 配置兜底（端到端默认值来源仍在 Hub，见 M6.3b）。
- ✅ Placement API（尚无 UI）：`POST /api/v1/agents` 与 `worker_spawn` 接受 `nodeId`；leader 默认本地 node、niuma 默认 leader 所在 node 并允许改选其他 node；`PATCH /api/v1/agents/{id}/config` 仅启动前可改 `nodeId`，启动后 `NODE_IMMUTABLE`（409）；启动校验 Node online + 能力（`NODE_OFFLINE` / `RUNTIME_UNAVAILABLE`），创建时允许先选离线 Node。`agents.node_id` 持久化并在 agent 详情/列表及 MCP compact agent 返回。
- ✅ 协议 v1（`internal/nodewire`）：`node.hello`/`node.welcome` 带 `protocol=1`，不匹配回 `PROTOCOL_MISMATCH` 并断开；双向 4 MiB read limit；`node.ack` 带 `appliedMode/sessionId/runtimeVersion/errorCode`；`hub.agent.start` 的 wire spec 不含 Hub 本地 `cwd/worktreePath/env`，仅允许 agent 自己的 MCP token 过线；`hub.node.revoked` 时 Node 停止全部 agent 且不再重连。
- ✅ fake runtime 能力：`AG_E2E_FAKE_RUNTIME=1` 时 Node 在能力上报中广告 `fake` runtime（供 headless harness / E2E），不设置不广告。
- ✅ headless flow harness：`test/distributed/run.mjs`（真实二进制 + 独立 Node 进程 + 临时目录）覆盖 **F1–F4**：F1 join/WSS online/能力/heartbeat/错误 token；F2 leader 默认落 local node、node 侧执行（Hub 无 runtime 目录）、deliver 回复；F3 leader→node2、niuma 默认继承/改选 local、启动后锁定；F4 start/deliver/turn 回传/stop+重启、离线 Node 与 runtime 不匹配拒绝。详见 [test/distributed/README.md](../../test/distributed/README.md)。
- ⬜ M6.3 余项：UI 节点选择器（创建/编辑 agent 仍无 nodeId 选择，只有 API / `worker_spawn` / `PATCH`）；M6.3b：Hub workspace 准备、DSH 默认值来源（Hub 仍读本机 DSH 配置并写入 `/meta`）、工具大输出 tmp 路径的远程化清理（现为 `<hubData>/tmp/<id>/.agent-groups/tmp`）。
- ⬜ 未做：真实 Claude/DSH/Codex/Pi 的 Node 端 smoke（本轮只走 fake runtime）；`cancel` 的 harness 断言；`agents.node_id` schema 仍 nullable（未改 migration；旧行首次 start 时固化到解析出的默认 node）；**M6.4–M6.7 未完成**（sleep/wake、持久 seq/replay/离线排队、reconcile、安全/部署、远程 Linux flow 验收）。

退出：Hub 不 spawn CLI；CLI 在 Node；消息经 Hub；放置规则可验证。第一片已覆盖 F1–F4；M6.3 待 UI/M6.3b 收尾并终验后方算完成。

## M6.4 休眠 / 唤醒 / session

- agent idle TTL；进程关闭；
- runtime session 数据/id 保留；
- 消息到达用同一 session id resume；
- `processState` / `sessionState`；
- session 丢失/不支持明确降级。

退出：fake runtime 完整 sleep/wake；真实 Claude/DSH resume smoke。

## M6.5 Delivery backlog / 重启

- 每 agent delivery seq；
- Node `lastAppliedSeq` 持久化；
- ack 丢失/重发/去重；
- Node 离线 pending、重连 replay；
- Hub 重启恢复；
- reconcile（期望状态 vs Node 快照）。

退出：Node 重启、Hub 重启、双重启、ack 丢失均不丢不重。

## M6.6 安全 / 部署

- WSS/TLS 终止；
- join token 一次性/过期；
- node token 撤销/轮换；
- Node 无 shell API；MCP agent token；
- Node 数据目录/workspace root 隔离；
- 部署脚本/`launchd`/systemd 文档（可后置到 M6.7）。

退出：错误 token、撤销、版本不匹配均拒绝；Hub 不访问 Node 文件。

## M6.7 远程 flow 验收

使用独立机器（本机 SSH config `cloud`，43.153.79.19）：

- 交叉编译 Linux `ag-hub`/`ag-node`，scp；
- 临时目录 `/tmp/ag-flow-*`，端口 30000–39999，不碰现有 Multica/nginx；
- 跑完整 flow（见下）；
- 记录命令、日志、delivery/session 快照。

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

| ID | Flow | 通过标准 |
|---|---|---|
| M6-F1 | Node join/心跳/能力 | 远程 Node online，能力正确，错误 token 拒绝 |
| M6-F2 | leader 放置 | 指定 Node 执行，Hub 本机无 CLI |
| M6-F3 | niuma 默认/其他 Node | 默认 leader Node；可改选；启动后锁定 |
| M6-F4 | start/deliver/stop | 消息到 Node，turn 回传，ack applied |
| M6-F5 | idle sleep/wake | 进程退出；session id 不变；消息唤醒 |
| M6-F6 | Node 离线排队 | pending；恢复后按序 |
| M6-F7 | Node 重启/ack 丢失 | lastAppliedSeq 对齐；不丢不重 |
| M6-F8 | Hub 重启 | pending/Node 重连/状态恢复 |
| M6-F9 | Node 撤销 | 停止 agent，不能重连 |
| M6-F10 | Hub-only 协作 | 同/跨 Node 都经 Hub；阻断 Node 间网络不影响 |
| M6-F11 | 代码边界 | Hub 无 repo/worktree；Node 只用本地 workspace |
| M6-F12 | 真实 session resume | Claude/DSH 可用时休眠后继续原会话 |

详细测试策略见 [D6 D8 增量](../stage3/D6-testing-ci-frontend.md) 和 [D8 §14](../stage3/D8-hub-node-execution.md)。

**当前覆盖（2026-12-16）**：M6-F1–F4 已由 `node test/distributed/run.mjs`（headless，真实二进制 + 独立 Node 进程，fake runtime）覆盖并通过；M6-F5–F12 与远程 Linux flow（M6.7）未覆盖，保留为后续里程碑验收。

## 当前进度

- 2026-12-14：schema v5（nodes/node_join_tokens/agents.node_id）、Node API、`ag node` join/heartbeat/status、node token、能力检测已提交 `d754f03`；
- 2026-12-15：WSS node channel + Broker connection registry + node ack skeleton；Node run 默认 WSS，测试 `TestNodeWebSocketHelloAndHeartbeat`；
- 已在 Mac 本机 + 远程 Linux（SSH tunnel）验证 join/heartbeat/list/capabilities；Settings 执行节点 UI 已接真实 API，E2E N1 覆盖；
- 2026-12-16：**M6.3 第一片**——Hub 去掉 `runtime.Manager`（`nodeBroker` → WSS 下发 start/deliver/stop/cancel）；placement API（`nodeId`、默认本地/leader node、启动校验、启动后锁定）；Node `Executor` + `runtime.Manager` 执行并回 ack/event；协议 v1（protocol 校验、4 MiB read limit、ack/event/revoked）；`AG_E2E_FAKE_RUNTIME` 在 Node 广告 `fake`；`test/distributed` F1–F4 ALL PASS，Playwright E2E 21/21（重构前基线；Stage4 重构后 29/29），`make check` 绿；
- 2026-12-16：**共享 office（M7）适配**——`test/distributed` harness 随共享 office 调整（同 roomId、boss 403、leader 先 `room_read` 追平再 `room_say`、一次广播两 niuma 回复、二次发言回归）；**F1–F4 ALL PASS（连续 4 次）**；见 [test/distributed/README.md](../../test/distributed/README.md)；
- 2026-12-16 路径变更：Hub agent token 文件 `agents/<id>/agent.json` → `agents/<id>.json`；工具大输出 tmp → `<hubData>/tmp/<id>/.agent-groups/tmp`；自动拉起的本机 node 数据目录 → `<hubDataDir>-node`（workspace 默认 `~/.agent-groups-workspace`，`AG_NODE_WORKSPACE_ROOT` 可覆盖）；
- 下一步：M6.3 余项（UI 节点选择器、M6.3b 清理、终验）→ M6.4 → M6.5 → M6.6 → M6.7；F5–F12 待覆盖。

## 交付物

- 代码：hub/node 子命令、Node broker/protocol、node runtime manager、delivery seq/replay；
- DB migration；
- API/Node management；
- headless flow harness `test/distributed/`；
- 远程验收记录；
- review：`review/flows/40–45`、`review/domains/nodes.md`（实现完成后生成）；
- 文档 as-built 更新 D1–D8、Stage1 状态、ROADMAP。

## 退出标准

- M6.1–M6.7 全部完成；
- M6-F1–F12 有自动化或明确人工证据；
- `make check` 绿；
- 分布式 flow harness 绿；
- 单机 hub+node 和远程 Node 都通过；
- review 材料完成并 boss 确认；
- Stage 4 才能重新标记完成，Stage 5 才可开始。
