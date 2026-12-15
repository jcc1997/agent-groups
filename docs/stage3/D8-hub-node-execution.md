# D8：Hub–Node 分布式执行技术设计

- 版本：v1.1
- 状态：设计完成，待 Stage3 评审（S4/S5 已通过，2026-12-15）
- 上游：[Stage1 25](../../stage1/25-distributed-execution.md)、[ADR-0011](../stage2/decisions/ADR-0011-hub-node-execution.md)
- 关联：[D1](D1-architecture-overview.md)、[D2](D2-runtime-adapters.md)、[D3](D3-tools-api-contracts.md)、[D4](D4-storage-autogit.md)、[D5](D5-observability-security-packaging.md)、[D6](D6-testing-ci-frontend.md)

## 1. 目标与边界

### 1.1 目标

- Hub 部署远程服务器；
- 每台执行机器运行 `ag-node`，通过出站 WSS 注册；
- agent 可指定 Node 运行，使用该机器的 CLI/凭据/workspace；
- Hub 只做控制面；
- agent 进程可 idle 休眠，消息到达时用 runtime 原生 session resume；
- 单机也走 hub+node 两进程。

### 1.2 非目标

- 不管理代码来源、repo、clone、worktree、跨机文件同步；
- 不做 run/task claim 调度；
- 不做 agent 自动迁移/故障转移；
- 不做多租户/HA；
- 不做 Stage 4 兼容/旧数据迁移。

### 1.3 设计 vs 当前实现

| 能力 | 设计 | 当前 M6.1/M6.2 |
|---|---|---|
| Node 注册/token/心跳/能力 | 必需 | ✅ HTTP join + WSS hello/heartbeat |
| Node 管理 UI / Setup 自动本机 Node | 必需 | ✅ |
| Hub→Node 命令通道 | 必需 | ✅ 连接注册表 + frame 下发/ack 骨架 |
| agent 真正在 Node 执行 | 必需 | ⬜ 仍由 Hub runtime.Manager 执行 |
| placement/node_id 约束 | 必需 | ⬜ schema 已有 nullable 列，API 未接 |
| idle 休眠 / session resume | 必需 | ⬜ 设计已定，执行器未迁 |
| delivery seq/checkpoint/replay | 必需 | ⬜ |
| 安全/部署/远程验收 | 必需 | ⬜ 仅临时测试通道 |

Stage3 评审通过的是**目标设计**；未实现项由 Stage4 M6.3–M6.7 补齐。

## 2. 进程与职责

### 2.1 Hub

- Web/API/SQLite/MCP/SSE；
- agent 身份/config/prompt/skills；
- 团队/房间/消息/需求/任务/审批；
- Node 注册/心跳/能力/放置；
- delivery 持久化、排队、重试、replay；
- 组合 AgentSpec 并下发；
- 不执行 agent，不读取 Node 文件。

### 2.2 ag-node

- Node 注册/token/心跳/能力上报；
- 管理本机 runtime 进程；
- 管理 runtime session（本地持久化）和休眠/唤醒；
- 物化 native skills、prompt；
- 本地 CLI 凭据、DSH_HOME；
- workspace root：默认 `~/.agent-groups-workspace`，每个 agent 独立子目录；
- 回传 ready/turn/status/error，持久化 delivery `lastAppliedSeq`；
- 不拥有 agent 身份/配置/团队。

### 2.3 Node 与 runtime

Node 可承载多个 agent；runtime 是 Node 上的 CLI 能力（DSH/Codex/Claude/Pi）。Hub 的 `runtime` 选择必须是目标 Node 上可用的能力。

## 3. 总体架构

```mermaid
flowchart LR
  Browser -->|HTTPS/SSE| Hub
  Hub --> DB[(SQLite)]
  Hub <-->|WSS both directions| NodeA[Mac ag-node]
  Hub <-->|WSS| NodeB[Linux ag-node]
  NodeA --> CLI_A[DSH/Claude/Codex/Pi]
  NodeB --> CLI_B[DSH/Claude/Codex/Pi]
  CLI_A -->|HTTPS MCP| Hub
  CLI_B -->|HTTPS MCP| Hub
```

- Node 只需出站；
- MCP 走 Hub HTTPS，agent token 鉴权；
- 本地文件/凭据留在 Node。

## 4. Node 注册与能力

### 4.1 join

1. boss 在 Hub 生成一次性 join token；
2. 目标机器执行 `ag node join --hub https://... --token ... --name ...`；
3. `node join` 通过 HTTPS `POST /api/v1/nodes/join` 消费 join token，拿到长期 node token；node token 以 0600 持久化在 node 数据目录；
4. `ag node run` 用 node token 建立出站 WSS `/api/v1/nodes/ws`，发送 `node.hello`（version/platform/arch/capabilities/agents）；
5. Hub 回 `node.welcome`；后续重连直接用 node token，不再需要 join token。

- join token 只用于初次注册，不进入 WSS；
- 当前实现：HTTP bootstrap + WSS 长连接；WSS 是长期控制通道。

### 4.2 心跳与状态

- 心跳 15s；
- 45s 无心跳 → offline；短暂断线先 recently_lost；
- 状态：online/recently_lost/offline/revoked；
- 节点撤销立即断开；运行中 agent 停止；
- 版本不匹配拒绝连接。

### 4.3 能力

Node 上报：

```json
{
  "version": "0.1.0",
  "platform": "darwin",
  "arch": "arm64",
  "capabilities": {
    "runtimes": [
      {"id":"dsh","version":"0.2.2-rc.5","models":["..."]},
      {"id":"claude","version":"2.1.333","models":["..."]}
    ]
  }
}
```

- Hub 创建/编辑 agent 时按 Node 能力过滤；
- DSH 默认 model/provider 从 Node 本地 DSH 配置读取；Hub 不再读自己机器的 DSH 配置。

## 5. Agent 放置

- `agents.node_id` 新建必填（目标；当前 schema 为 nullable，M6.3 切换）；
- 创建 leader 选择 Node；
- 创建 niuma 默认 leader Node，允许其他 Node；
- 启动后 Node 不可变：`NODE_IMMUTABLE`；
- Node 离线时禁止 start（`NODE_OFFLINE`），消息可排队；
- 所有 agent 交互只经 Hub；Node 无 agent 间直连；
- 跨 Node 不保证代码/文件共享。

当前：schema 已有 nullable `node_id`，API 尚未接入放置校验；M6.3 完成创建/启动约束。

## 6. 生命周期与休眠

### 6.1 状态

Hub `agents.status`: created/starting/idle/running/stalled/stopped/error/archived。

API 增加投影：

- `processState`: active/sleeping/waking；
- `nodeStatus`: online/recently_lost/offline/revoked；
- `sessionState`: live/resumable/missing。

### 6.2 启动

1. Hub 校验 Node online/runtime；
2. Hub 组合 SystemPrompt/skills；
3. 下发 `agent.start`；
4. Node 创建 agent 目录/DSH_HOME，物化 skills/prompt；
5. 启动 runtime；优先用已有 session id resume；
6. 上报 ready(sessionId/runtimeVersion)；
7. Hub idle。

### 6.3 idle 休眠

- turn 完成、无 pending delivery、无运行中 turn/审批时启动 idle timer；
- 默认 10 分钟（Node 配置可改）；
- 到期后 Node 关闭进程，保留 runtime session 数据和 session id；
- Hub `processState=sleeping`，agent 仍 idle；
- 新 delivery 到达时 Node 用 session id resume 后投递；
- 不自动启动 stopped/error agent。

### 6.4 进程崩溃/重启

- 崩溃有限重启 + resume；失败上报 error/stalled；
- Node/Hub 重启：hello 快照 + DB 期望状态 reconcile；
- 空闲 agent 不主动拉起，等消息唤醒；
- running 丢失进程标 stalled/error，保留可恢复 session。

## 7. Delivery 持久化与恢复

（本节是 Node 重启后 backlog 恢复的核心。）

### 7.1 Delivery 状态

```text
pending      Hub 已创建，不因 Node 离线失败
dispatched   Hub 已发，等待 ack
applied      Node 已接受到 runtime，或按 seq 去重
failed       显式终止/不可恢复错误
```

### 7.2 seq / checkpoint

- Hub 为每个 agent 分配单调 `deliverySeq`；
- Node 本地持久化每个 agent 的 `lastAppliedSeq` + sessionId；
- Hub 在 ack 后标记 applied 并推进 room cursor；
- Node hello 上报 lastAppliedSeq；
- Hub 只 replay `seq > lastAppliedSeq`；
- `seq <= lastAppliedSeq` 的未决记录视为 ack 丢失，直接 applied；
- 重复 delivery 由 Node 按 seq 幂等；
- 同一 agent 串行，不并发插入。

### 7.3 Node 重启流程

1. Node 重连 hello；
2. Hub reconcile agent 状态；
3. Hub 查询该 Node pending/dispatched；
4. 按 agent seq 排序；
5. 无进程 → resume；stopped → pending；
6. deliver → ack → applied → cursor；
7. 循环直到 backlog 清空。

Hub 重启按同一逻辑：启动加载 pending，等 Node hello 后 flush。

## 8. 协议

### 8.1 帧

当前已实现（`internal/nodewire`）：

```text
node.hello                 Node → Hub 注册/重连（version/platform/arch/capabilities/agents[]）
node.heartbeat             Node → Hub 心跳
node.ack                   Node → Hub 命令/投递 ack 骨架
node.agent.event           Node → Hub turn/status/log（预留，M6.3 接）
node.welcome               Hub → Node 连接确认

hub.agent.start            Hub → Node 启动 agent（预留）
hub.agent.deliver          Hub → Node 投递（预留）
hub.agent.cancel           Hub → Node 取消当前 turn（预留）
hub.agent.stop             Hub → Node 停止（预留）
```

目标补帧（M6.3–M6.5）：

```text
node.agent.ready           Node → Hub 启动完成（sessionId）
node.agent.snapshot        Node → Hub 当前运行 agent/快照
node.delivery.ack          Node → Hub deliveryId/seq
```

### 8.2 语义

- 帧 = `{id, type, payload}`（JSON）；`ts` 可由实现附加，不作为路由依据；
- node token 鉴权在 WSS handshake；
- commandId/deliveryId 幂等（目标；执行器实现时补）；
- at-least-once；按 seq 去重（目标）；
- WSS + TLS；Node 全出站；
- 协议版本协商（目标，M6.3 补）。

## 9. 数据模型

已实现（schema v5）：

```sql
CREATE TABLE nodes (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  version TEXT NOT NULL DEFAULT '',
  platform TEXT NOT NULL DEFAULT '',
  arch TEXT NOT NULL DEFAULT '',
  capabilities TEXT NOT NULL DEFAULT '{}',
  last_seen_at TEXT,
  created_at TEXT NOT NULL,
  revoked_at TEXT
);

CREATE TABLE node_join_tokens (
  token_hash TEXT PRIMARY KEY,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  used_at TEXT
);

ALTER TABLE agents ADD COLUMN node_id TEXT; -- nullable until M6.3 placement
```

目标（M6.3–M6.5）：

- `agents.node_id` 对新建 agent 必填；旧行不回填；
- `deliveries` 增加 per-agent `seq`、`status`（pending/dispatched/applied/failed）、`attempts/lastError`；
- Node 本地持久化 `lastAppliedSeq` + runtime session id；Hub 的 `agents.session_id` 只是投影；
- 不新增 repo/worktree/project_node_binding/run 表。

## 10. Hub 后端

### 10.1 Broker

已实现连接层：

```go
func (a *App) RegisterNodeConnection(nodeID string, conn NodeConnection)
func (a *App) UnregisterNodeConnection(nodeID string, conn NodeConnection)
func (a *App) SendNodeFrame(ctx, nodeID string, frame nodewire.Frame) error
func (a *App) NodeConnected(ctx, nodeID string, hello nodewire.Hello) (shared.Node, error)
```

目标业务接口：

```go
type Broker interface {
    Start(ctx, nodeID, spec) error
    Send(ctx, nodeID, agentID, text, mode) (Mode, error)
    Cancel(ctx, nodeID, agentID) error
    Stop(ctx, nodeID, agentID) error
    Events() <-chan NodeEvent
}
```

- 每个 Node 一个 WSS 连接；
- Hub app 当前仍用 runtime.Manager 执行；M6.3 后切到 Broker；
- runtime.Manager 移到 ag-node。

### 10.2 状态/API

- Node registry 管理 token/心跳/能力；
- agent start 校验 Node；
- delivery worker 在 Node online 时发送，否则保持 pending；
- SSE 增加 node/agent processState 事件；
- 新错误码：NODE_OFFLINE/NODE_IMMUTABLE/WAKE_TIMEOUT/AGENT_NOT_RUNNING/NODE_VERSION_MISMATCH。

## 11. API（技术契约见 D3）

```text
GET    /api/v1/nodes
POST   /api/v1/nodes/join-token
PATCH  /api/v1/nodes/{id}
DELETE /api/v1/nodes/{id}
GET    /api/v1/nodes/{id}/capabilities
GET    /api/v1/nodes/join-command
POST   /api/v1/nodes/join      （join token bootstrap）
POST   /api/v1/nodes/{id}/heartbeat（HTTP fallback/--once）
GET    /api/v1/nodes/ws        （node token WSS）

POST   /agents                + nodeId（M6.3）
PATCH  /agents/{id}/config    nodeId（仅启动前）
GET    /agents                + node projections
```

## 12. 安全与部署

- WSS/TLS；Node 出站；Hub 由 Caddy/Nginx 终止 TLS；
- join token 一次性、短期；node token 可撤销/轮换；
- Node 只接受受控 agent 指令，无 shell API；
- agent token 隔离；MCP HTTPS；
- Node 凭据、session、workspace 不上传 Hub；
- Node 数据目录独立 `~/.agent-groups-node`，workspace root `~/.agent-groups-workspace`；
- 一个二进制支持 `hub` / `node join` / `node run`；
- 单机/远程同协议；
- 单机部署默认由 Hub 自动拉起本机 `ag-node` 子进程（共享同一二进制；Hub 仍是控制面，node 数据目录在 `<hub-data>-node`），用户无需手敲 join 命令；Node 默认名取设备名（macOS ComputerName / Linux hostname / Windows COMPUTERNAME，`AG_NODE_NAME` 可覆盖）；启动失败时仍可用 join token 兜底。

## 13. 失败与恢复

| 场景 | 行为 |
|---|---|
| Node 断线 | agent offline，delivery pending |
| Node 重连 | hello snapshot + reconcile，按 seq replay |
| Node 重启 | session 数据保留；空闲不拉起；backlog 恢复 |
| Hub 重启 | 加载 pending；Node 重连；继续 |
| Agent 进程崩溃 | 有限 restart/resume；失败 error |
| session 丢失 | sessionState=missing；明确降级 |
| 重复 delivery | seq/lastAppliedSeq 去重 |
| Node 撤销 | 停止 agent，不能重连 |

## 14. 测试

测试策略见 [D6](D6-testing-ci-frontend.md) + [Stage4 M6](../stage4/M6-distributed-execution.md)。核心 flow 不走 UI：

- Node join/心跳/能力/撤销；
- 放置/default/locked；
- start/deliver/stop；
- idle 休眠/resume；
- Node 重启 backlog/ack 丢失；
- Hub 重启；
- Node-only 协作边界；
- 真实 runtime session resume。

当前证据：
- `TestNodeWebSocketHelloAndHeartbeat`（WSS hello/broker/close）；
- Node API 测试（join/heartbeat/rename/revoke，错误 token）；
- `make e2e` 22/22（含 N1 节点管理）；
- Stage2 S4/S5 真实 Claude/Codex/远程 Linux Node 证据。

## 15. 实施

Stage 4 M6 分阶段：

1. Node 进程 + Broker，移除 Hub runtime.Manager/workspace.Manager（M6.1/M6.2 连接层已完成）；
2. ag-node 注册/WSS/心跳/能力（✅）；
3. remote start/deliver/stop（⬜ M6.3）；
4. idle 休眠/唤醒（⬜ M6.4）；
5. delivery seq/checkpoint/replay（⬜ M6.5）；
6. reconcile/故障注入（⬜ M6.6）；
7. 安全/部署/远程验收（⬜ M6.7）。

## 16. 镜像 / 容器 / exec 的执行位置

### 16.1 原则

- **镜像字节不在 Hub**：镜像存在目标 Node 的本地 Docker daemon；
- **Hub 只存控制面记录**：`imageId/nodeId/dockerId|tag/status/agentId/projectId/createdAt`，不存镜像层；
- **容器在 Node 本机**：`container_create/start/exec/logs/stop` 都由该 agent 所在 Node 的 daemon 调本地 Docker；
- **agent 不直连 daemon**：agent 调 Hub MCP 容器工具 → Hub ToolExecutor → NodeBroker → Node daemon → Docker；
- **不跨 Node 共享**：Node A 构建的镜像在 Node A 本地，Node B 看不到；v1 不做镜像仓库/分发；
- **挂载路径只用 Node 本地路径**：agent workspace / Node 目录；Hub 路径不进入 Docker mount；
- **没有 Docker 的 Node**：`node.hello` 能力上报 `docker: unavailable`，容器工具返回 `CONTAINER_UNAVAILABLE`。

```mermaid
sequenceDiagram
  participant A as agent runtime（Node 上）
  participant H as Hub MCP tool
  participant BR as NodeBroker
  participant N as ag-node
  participant D as Node Docker
  A->>H: image_build / container_create / container_exec
  H->>BR: route by agent.nodeId
  BR->>N: WSS tool command
  N->>D: docker build / create / exec
  D-->>N: id/status/output
  N-->>BR: tool result / event
  BR-->>H: result
  H-->>A: MCP result（imageId/containerId/execId）
```

### 16.2 各工具

| 工具 | 执行位置 | 说明 |
|---|---|---|
| `image_build` | Node Docker | 从 agent workspace 内 Dockerfile/context 构建；Hub 记 imageId/status；返回后镜像只在 Node 本地 |
| `image_list` | Node Docker | 查询当前 Node 的镜像；Hub 记录只做索引/审计 |
| `image_remove` | Node Docker | 删除 Node 本地镜像 |
| `container_create` | Node Docker | 基于该 Node 的 image/tag；mount 只允许 Node 本地路径 |
| `container_start/stop/remove` | Node Docker | 作用于 Node 上 containerId |
| `container_exec` | Node Docker | async；在 Node 容器内执行；结果仍用 `container_logs` 查 |
| `container_logs` | Node Docker | 读 Node 容器日志/exec 输出 |

### 16.3 失败与离线

- Node 离线：sync 工具返回 `NODE_OFFLINE`；async 记录标 `unknown`，容器可能仍在 Node 上运行；
- Node 重启：Docker 容器可能仍在；daemon 按 dockerId 重新挂接，`container_list` 以 Docker 实际状态为准；无法挂接标 `unknown`；
- Hub 重启：从 DB 恢复记录；Node 重连后 reconcile；
- v1 不做容器自动迁移/镜像同步。

### 16.4 当前 as-built

当前容器工具仍由 Hub 本机 Docker 执行（`internal/app` + `dockerRunner`），未按 Node 路由；M6.3 完成 runtime 迁移时一起改为 Node daemon 执行，Hub 只保留记录与工具入口。

## 17. 待办

- 协议帧/错误码最终评审（Stage4 M6.3 进入条件）；
- Node workspace root/session 清理策略；
- 真实 DSH/Pi 模型回合（Stage2 S5 已记录余额/凭据阻塞）；
- `agents.node_id` 从 nullable 切到新建必填；
- delivery seq/checkpoint/replay；
- D1–D7 的 as-built 偏差在 Stage4 实现后回写。
