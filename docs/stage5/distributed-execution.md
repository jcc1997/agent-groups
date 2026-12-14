# 异地部署与多执行节点方案（v1）

- 状态：方案草案，待 boss 确认；本文不含实现
- 日期：2026-12-14
- 关联：[AGENTS.md](../../AGENTS.md)、[D1](../stage3/D1-architecture-overview.md)、[D2](../stage3/D2-runtime-adapters.md)
- 参考：Multica 的 daemon/runtime 分离思路（仅参考连接与运行时组织，不照搬其 run/task 模型）

## 0. 一句话

把 AG 从“hub 自己执行 agent”改成：

> **远程 Hub 只做控制面；每台执行机器运行一个 Node Daemon，agent 的真实 CLI 进程、session、凭据和本地文件都留在执行机器上。**

agent 仍是长期存在的 leader/niuma 身份；节点只是它的物理执行位置。

---

## 1. 需求与边界

### 1.1 目标

1. Hub 可以部署在远程服务器，boss 用浏览器访问远程 Hub；
2. 执行机器（Mac 笔记本、服务器、构建机）通过 Node Daemon 接入 Hub；
3. agent 可以指定在哪台执行机器上运行；
4. 在 Mac 上运行的 agent 使用 Mac 本机的 CLI、登录凭据、文件和 CPU/GPU 等资源；
5. hub 重启、节点断线重连后状态可恢复；
6. 单机开发/使用也走 hub + node 两个进程，不保留 hub 内嵌执行路径；
7. agent 进程可以按 idle 超时休眠，消息到达时再唤醒；runtime 原生 session 不随进程退出而丢失。

### 1.2 明确不做

- **不做代码托管/仓库同步**：AG 不 clone 项目、不创建 worktree、不管理分支、不跨机同步代码；
- 不把 Mac 的文件上传到服务器，也不把服务器路径映射到 Mac；
- 不做 agent 自动迁移、故障转移；
- 不做旧版兼容层/数据迁移；
- 不做多用户、多租户、HA、分布式数据库；
- 不让 hub 远程执行任意 shell；Node 只接受执行 agent 的受控指令。

### 1.3 产品边界：代码来源不属于 AG

这是本方案最重要的边界：

- Project/Requirement/Task 仍是 **hub 上的协作对象**；
- agent 在 Node 上启动时使用的 working directory 由**Node 运营者本地配置**，AG 不管理 repo、clone、worktree、git remote；
- Hub 不展示/不选择代码目录，不做项目→仓库绑定；
- 服务器不需要能访问代码；
- 需要代码时，由 Node 运营者在本机准备好目录/仓库，agent 的 CLI 在该目录工作；
- 现有 hub 内的 `workspace.Manager` 和直连 `runtime.Manager` 不再保留：执行统一迁移到 node 进程；代码目录/仓库管理整体移出 AG 产品域。

因此本方案没有“本机代码来源”这一层。多台机器如果要协作同一份代码，是用户自己通过 git/共享存储解决，不属于 AG。

---

## 2. 术语

| 名称 | 含义 |
|---|---|
| Hub | 控制面：Web/API/SQLite/MCP/SSE、agent 身份与配置、房间/团队/任务 |
| Node | 一台可执行 agent 的机器（Mac、服务器、构建机） |
| Node Daemon / ag-node | 运行在 Node 上的执行守护进程；连接 Hub、管理本机 agent 进程 |
| Runtime | 某个 Node 上的具体 CLI 能力：DSH / Codex / Claude / Pi |
| Agent | 长期存在的 leader/niuma 身份；不是一次执行进程 |
| Session | runtime 原生对话 session（含 session id）；持久化在 Node，可跨进程 resume |
| Delivery | hub 向某个 agent 投递的一个回合/消息批次 |
| Room messages | Hub 保存 boss/agent 在房间里的协作消息、卡片和投递状态；这是协作数据，不是 runtime transcript |

### 2.1 daemon 到底是什么

Node Daemon 是 **machine-side execution manager**，不是 agent 身份管理器：

- 管理本机 agent **进程/session**（agent 的配置和团队关系仍由 hub 管）；
- 管理本机 runtime 能力（CLI 检测、版本、可用模型）；
- 执行 hub 下发的 `start/deliver/stop`；
- 提供本机 CLI 需要的凭据、DSH_HOME、MCP URL、工作目录；
- 上报 ready/turn/status/error。

它不拥有 agent，也不决定 agent 属于谁；同一个 Node 可以承载多个 agent。

---

## 3. 总体架构

```mermaid
flowchart LR
  Browser[browser] -->|HTTPS / SSE| Hub[Hub 控制面]
  Hub --> DB[(SQLite)]
  Hub -->|出站 WSS| NodeA[Mac Node Daemon]
  Hub -->|出站 WSS| NodeB[Server Node Daemon]
  Hub -->|HTTPS MCP| AgentA[agent CLI on Mac]
  Hub -->|HTTPS MCP| AgentB[agent CLI on server]
  NodeA --> AgentA
  NodeB --> AgentB
  AgentA -->|本地文件/CLI/凭据| MacRes[Mac resources]
  AgentB -->|本地文件/CLI/凭据| ServerRes[server resources]
```

- Node 到 Hub：**主动出站** WebSocket，不需要 Mac 开放端口；
- 浏览器只访问 Hub；
- agent CLI 走 Hub 的 HTTPS MCP 端点，Bearer agent token；
- Hub 不读取 Node 的文件；Node 不上传工作目录。

---

## 4. 控制面 / 执行面职责

| 能力 | Hub | Node Daemon |
|---|---|---|
| agent 身份、名字、role | ✅ | ❌ |
| agent 配置、prompt、skills | ✅（组合最终文本） | 接收 spec / 物化本机 skills |
| 团队、房间、消息、需求、任务 | ✅ | ❌ |
| 审批、权限、审计 | ✅ | 执行结果回传 |
| 节点注册、心跳、能力 | 记录/展示 | ✅ 上报 |
| CLI 进程/session | ❌ | ✅ |
| CLI 凭据、DSH_HOME | ❌ | ✅ |
| 本地 working directory | ❌ | ✅（Node 侧配置） |
| MCP 工具 | ✅ | agent 通过 HTTPS 调用 |
| 消息排队/重试 | ✅ | 收到后 ack/执行 |
| 本地 Docker/GPU/文件 | ❌ | 由 CLI 使用 |

---

## 5. Node 模型

### 5.1 Node 身份

- 每个 Node 安装一次 `ag-node`；
- boss 在 Hub UI 生成一次性 join token；
- Node 以 `wss://<hub>/api/v1/nodes/ws` 主动连接；
- 首次握手用 join token，成功后 Hub 发放长期 node token（只存 hash）；
- Node 持久化 node id + token 到本地 0600 文件；
- Hub UI 可重命名、查看、撤销节点。

### 5.2 Node 状态

- `online`：WS 在线且有最近心跳；
- `recently_lost`：短暂断线，给重连宽限；
- `offline`：超过宽限未心跳；
- `revoked`：boss 撤销；
- 心跳建议 15s，45s 未心跳转 offline（可配置）。

### 5.3 Node 能力

Node 启动时和心跳中上报：

```json
{
  "version": "0.1.0",
  "platform": "darwin",
  "arch": "arm64",
  "runtimes": [
    { "id": "dsh", "version": "0.2.2-rc.5", "models": ["..."] },
    { "id": "claude", "version": "2.1.333", "models": ["..."] }
  ]
}
```

- 新安装/升级 CLI 后，Node 刷新能力；
- Hub 创建/编辑 agent 时，只展示该 Node 上可用的 runtime/model；
- DSH 默认 model/provider 从 **Node 本机** DSH 配置读取，Hub 不再使用自己机器上的 DSH 配置；
- CLI 登录/凭据始终留在 Node，不上传 Hub。

### 5.4 本机工作目录（由 Node daemon 管理）

- Node daemon 启动时使用默认 workspace root：
  ```
  ~/.agent-groups-workspace
  ```
- Node 配置可覆盖 `workspaceRoot`；这是 Node 本地配置，不进入 Hub/项目模型；
- 每个 agent 默认使用 root 下的独立目录：
  ```
  <workspaceRoot>/<agent-id>/
  ```
  daemon 负责创建、权限、清理；Hub 不读取内容；
- Hub 不发送 repo 路径，不做 clone/worktree/分支同步；
- 如果运营者要让 agent 处理某个本地代码目录，由其在 Node 上准备/链接到该位置；
- Node 的 workspace 是“执行目录”，不是 AG 的项目代码来源模型。

---

## 6. Agent 放置

- `agents` 增加 `node_id`；
- `nodeId` 必填；仅剩一个在线节点时 UI 可自动选中，但不做隐式 local node；
- 创建 leader 时选择 Node；
- **leader 创建 niuma 时默认选择 leader 当前 Node，但允许选择其他 Node**；
- runtime 选择受所选 Node 能力约束；
- v1 **agent 一旦启动过，不允许直接改 node**；要换机器只能停止后重新创建（v1 不实现迁移）；
- **所有 agent 之间的交互都只通过 Hub**：房间消息、任务、审批、知会无论同 Node 还是跨 Node 一律走 Hub，Node 不提供 agent 间直连通道；
- Node 位置只决定执行资源；不保证代码/文件共享。agent 之间通过本机或 git 协作，是后续在 boss 许可下另行设计的能力；
- Node 离线时该 Node 上的 agent 显示 `offline`，消息在 Hub 排队，不自动切到其他 Node。

---

## 7. Agent 生命周期（会话持久、进程可休眠）

保持 AG 现有语义：leader/niuma 是长期 agent，不是一次 run；runtime 原生 session 持久存在，进程可以休眠/唤醒。

```mermaid
stateDiagram-v2
  [*] --> created: 创建 agent / 指定 node
  created --> starting: hub 下发 agent.start
  starting --> idle: node 上报 ready
  idle --> running: delivery
  running --> idle: turn 完成
  idle --> sleeping: idle TTL / 进程回收
  sleeping --> waking: delivery
  waking --> running: ready + delivery
  waking --> idle: ready 且无待投递
  running --> stalled: 超时/进程异常
  idle --> stopped: hub 下发 stop
  starting --> error: node 启动失败
  stopped --> starting: 再次 start
  error --> starting: 修复后重试
  idle --> offline: node 离线
  offline --> idle: node 恢复并 reconcile 成功
```

### 7.1 start

1. Hub 校验 node 在线、runtime 可用；
2. Hub 组合 SystemPrompt/skills（不变），生成 AgentSpec；
3. Hub 通过 WS 下发 `agent.start{commandId, spec}`；
4. Node 创建 per-agent DSH_HOME/运行目录，物化 native skills，写入 prompt；
5. Node 启动 CLI/runtime，等待 ready；
6. Node 上报 ready(sessionId, runtimeVersion)；
7. Hub 将 agent 标记 `idle`，广播 SSE。

### 7.2 deliver

1. Hub 的 delivery 记录持久化（现有 deliveries 表）；
2. Hub 找到 agent 的 node，若在线：发 `agent.deliver{deliveryId, text, mode}`；Node 内部保证进程存在：
   - 进程 active：直接投递；
   - 进程 sleeping：Node 先 resume，再投递；
3. Node 将消息送入对应 runtime，返回 ack；
4. Node 上报 turn.started / turn.finished / status；
5. Hub 更新 delivery/turn metadata（状态、时间、usage），不保存 runtime transcript；

### 7.3 stop / 重启

- `agent.stop` 由 Hub 下发，Node 优雅停止进程并 ack；
- Node 崩溃/重启：Hub 心跳超时标记 offline；Node 重连后上报运行中 agent 快照；
- Hub 以「agent 期望状态 + Node 快照」做 reconcile：
  - Hub 期望运行但 Node 没有：标记 stopped/error（不自动反复拉起，避免崩溃循环；可配置一次自动重启）；
  - Node 有但 Hub 期望停止：下发 stop；
  - session id 以 Node 上报为准。

### 7.4 进程模型：会话持久 + 可休眠进程

这里不是“进程永不退出”，也不是“每条消息起一个新进程”，而是：

- **continuity 来自 runtime 原生 session**：DSH/Codex/Claude/Pi 自己持久化 chat session，并提供 session id；
- Node 保存每个 agent 的 runtime session id 和该 runtime 的本地 home/session 数据；进程关闭后 session 仍在；
- Hub 只保存房间协作消息（boss/agent 可见的 room_say、卡片、投递状态），用于 UI、审计和协作；**不保存 runtime transcript**，也不用它恢复 runtime context；
- Node daemon 启动 agent 进程后，可以在 **idle 超时** 后主动关闭它，释放内存/进程/CLI 资源；
- 有新消息时，Node daemon **先唤醒/重启进程**，用同一 session id resume，再投递消息；
- 如果 runtime 无法 resume（session 被清理/版本不兼容），进程可以启动新 session，但这是明确的降级，需要上报状态；不保证从 Hub 房间消息自动重建 runtime 上下文；
- Node daemon 自身仍是常驻系统服务；agent 进程是弹性子进程。

对比：

| 模型 | 进程生命周期 | 适用 |
|---|---|---|
| 常驻进程 | 跨消息/turn 一直存活，直到 stop/crash | 简单，但长期占用资源 |
| 可休眠进程（本方案） | idle 超时后退出；消息到达再启动 | 长期团队 + 资源节约 |
| 每消息新进程（Multica 风格） | 每个 run 结束就退出，不保持进程 | 弹性执行，但会话/启动开销更大 |

默认 idle 超时：**10 分钟**（Node 配置可改；运行中的 turn、待唤醒消息、进行中的审批/会议不触发休眠）。唤醒延迟预计来自 CLI/resume，UI 显示 `waking`。

### 7.5 休眠 / 唤醒语义

- `idle` 且超过 TTL：Node 结束进程，**runtime session id 与本地 session 数据保留**；
- 新 delivery 到达：Hub 将消息入队，Node `agent.wake` -> 用 session id resume -> ready -> deliver；
- 多条消息在唤醒期间到达：按 delivery 顺序排队，不丢；
- 进程 sleep 不是 agent stop：Hub 的 desired state 仍是 idle，不把 agent 标记 stopped；
- 只有显式 `agent.stop`、崩溃、节点撤销才改变 desired state；
- Node daemon 重启/机器重启后，agent 进程丢失，但本地 session 数据仍在；新消息按需 resume；
- runtime session 被清理或版本不兼容时，标记 degraded/wake-failed，由 boss 决定是否新开会话；
- session 清理策略由 Node 配置（默认不主动清理；runtime 自身 TTL 除外）。

### 7.6 与 Multica run 的区别

- 不采用 task queue/claim/run 作为调度单位；
- leader/niuma 身份和 runtime session 长期存在；进程可按 idle 超时休眠、消息到达再唤醒；
- 可以保留现有 turns 日志作为观测/成本元数据，但不保存 runtime transcript，turn 也不是身份/调度单位；
- 不实现每消息新建进程的 run 调度。

---

## 8. 生命周期补充流程图

以下流程都是 Node/Hub 状态机的一部分；图中的 `sleeping/waking` 是 `processState` 投影，不改变 Hub 的 `agents.status`（仍然是 idle）。

### 8.1 新消息到达：active / sleeping / stopped

```mermaid
flowchart TD
  A[Boss/agent 发消息] --> B{Hub: node online?}
  B -- 否 --> Q[delivery 保持 pending<br/>agent 投影 offline]
  B -- 是 --> C{Hub: agent 进程状态?}
  C -- active --> D[Hub 下发 agent.deliver]
  C -- sleeping --> E[Hub 下发 agent.deliver<br/>Node 检测到进程不在]
  C -- stopped/error --> R[返回 AGENT_NOT_RUNNING<br/>消息保留 pending<br/>需显式 start]
  E --> H[Node 用 session id resume]
  H --> I{resume 成功?}
  I -- 是 --> D
  I -- 否 --> J[Node 上报 sessionState=missing<br/>degraded/error]
  D --> L[Node 投递并回 ack]
  L --> M[turn.started → running]
```

原则：**deliver 命令本身触发唤醒**，不需要 Hub 额外发 wake 命令；多条消息在唤醒期间排队，按 delivery 顺序投递。

### 8.2 turn 完成后的 idle 休眠

```mermaid
flowchart TD
  A[turn.finished] --> B[Hub: running → idle]
  B --> C{仍有待投递 delivery?}
  C -- 是 --> D[保持进程 active]
  C -- 否 --> E[Node 启动 idle 计时器]
  E --> F{TTL 到期?}
  F -- 否 --> E
  F -- 是 --> G[Node 停止 agent 进程]
  G --> H[保留 runtime session 数据 + session id]
  H --> I[Hub 投影 processState=sleeping]
  I --> J[新消息到达 → 8.1 唤醒]
```

不触发休眠：当前 turn 运行中、有 pending delivery、审批/会议正在等待当前回合、Node 正在关闭/升级。

### 8.3 Node 断线与重连

```mermaid
flowchart TD
  A[Node 心跳/WS 丢失] --> B[Hub: recently_lost]
  B --> C{重连宽限内?}
  C -- 是 --> D[等待 Node hello]
  C -- 否 --> E[Hub: offline<br/>该 Node 上 agent 投影 offline]
  E --> F[新 delivery 在 Hub 排队<br/>不自动迁移]
  D --> G[Node hello + agent 快照<br/>含 lastAppliedSeq/sessionId]
  F --> G
  G --> H[Hub reconcile]
  H --> I[更新 agent 状态/session/processState]
  I --> J[按 seq replay 未 ack delivery]
  J --> K[正常投递/唤醒]
```

关键：Hub 不因为短暂断线就把 agent 标记 stopped；Node 上进程可能仍在运行，重连后以快照为准。

### 8.4 Agent 进程崩溃

```mermaid
flowchart TD
  A[Node 检测到 agent 进程退出] --> B{是主动 stop?}
  B -- 是 --> C[上报 stopped<br/>保留 session]
  B -- 否 --> D{重启预算内?}
  D -- 是 --> E[Node 重启进程<br/>用 session id resume]
  E --> F{ready?}
  F -- 是 --> G[上报 ready<br/>Hub 保持 idle]
  F -- 否 --> H[上报 error]
  D -- 否 --> H
  H --> I[Hub: error/stalled<br/>消息保留 pending]
  I --> J[由 boss/leader 显式重试]
```

崩溃恢复只做有限次重启，避免崩溃循环；不自动在别的 Node 上重建。

### 8.5 Node 重启 / Hub 重启后的 reconcile

```mermaid
flowchart TD
  A[Node 或 Hub 重启] --> B[Node 重新 hello<br/>携带运行中 agent 快照<br/>+ 每 agent lastAppliedSeq]
  B --> C[Hub 读 DB: agent 期望状态 + pending delivery]
  C --> D{期望 idle/sleeping}
  D -- 是 --> E[Node 无进程：标 sleeping<br/>不主动拉起，等消息]
  D --> F{期望 running}
  F -- 是 --> G{Node 有运行中进程?}
  G -- 是 --> H[adopt session/status<br/>继续]
  G -- 否 --> I[标 stalled/error<br/>保留可恢复 session]
  C --> J{期望 stopped}
  J -- 是 --> K[Node 停止残留进程]
  E --> L{有 pending delivery?}
  I --> L
  L -- 是 --> M[按 seq 逐条 replay]
  L -- 否 --> N[结束 reconcile]
  M --> O[wake/resume session<br/>deliver → ack]
```

这条流程确保：

- Hub 重启不会丢掉 agent 的期望状态；
- Node 重启不会让空闲 agent 全部被拉起；
- running 中的 agent 若进程真的丢失，不会被假装“仍在运行”；
- 所有待投递消息在 reconcile 后继续。

### 8.6 Node 重启后如何恢复积压 delivery

```mermaid
sequenceDiagram
  participant Hub
  participant Node
  participant RT as runtime/session

  Note over Hub: delivery 持久化<br/>status=pending/dispatched<br/>每 agent 单调 seq
  Node->>Hub: node.hello(nodeId, token)<br/>agents[{agentId, sessionId, lastAppliedSeq, status}]
  Hub->>Hub: 标记 node online
  Hub->>Hub: reconcile agent 状态
  Hub->>Hub: 查 deliveries WHERE status<applied<br/>且 seq > lastAppliedSeq
  alt agent 无进程（sleeping）
    Hub->>Node: agent.deliver(deliveryId, seq, text, mode)
    Node->>RT: resume(sessionId)
    RT-->>Node: ready
    Node->>RT: send(text)
    Node->>Node: 持久化 lastAppliedSeq=seq
    Node-->>Hub: delivery.ack(deliveryId, seq)
  else agent 正在 running
    Hub->>Node: 按 seq 排队投递，不并发插入
    Node-->>Hub: delivery.ack(...)
  end
  Hub->>Hub: 标记 delivery applied<br/>推进 agent cursor
  loop 下一条 pending
    Hub->>Node: 下一条 delivery（严格 seq 顺序）
  end
```

恢复规则：

1. **Hub 是 delivery 的持久事实源**：delivery 在 Hub SQLite，不依赖 Node 是否在线；
2. **Node 重启不丢 session**：runtime session 数据在 Node 本地磁盘；重启后 hello 上报 sessionId + lastAppliedSeq；
3. **Node 也持久化 ack 进度**：每个 agent 保存 `lastAppliedSeq`（以及必要的 session id），避免 Hub 已 ack、Node 重启后重复投递；
4. **按 seq replay**：Hub 只重放 `seq > lastAppliedSeq` 的 delivery；如果 Hub 没收到 ack，会重发，Node 按 seq 去重；
5. **先 wake 再投递**：进程不在时，`agent.deliver` 触发 Node resume，ready 后才真正 send；
6. **串行**：同一 agent 同一时间只有一个 active delivery，后续按 seq 排队；
7. **不会因为 Node 离线而把 delivery 标 failed**：Node 离线时保持 pending，超过业务截止时间才由显式策略失败；
8. **Hub 重启**：启动后加载 pending/dispatched delivery，等 Node hello 后按同一套规则 replay；
9. **hello 的 lastAppliedSeq 是权威 checkpoint**：Hub 先把 `seq <= lastAppliedSeq` 但仍是 dispatched 的记录标为 applied（说明 ack 丢了），只 replay `seq > lastAppliedSeq`；
10. **seq 由 Hub 分配**：每个 agent 一条单调递增序列；Node 只负责持久化和上报，不自行生成。

#### delivery 状态

```text
pending      Hub 已创建，尚未发送/已发送等待 ack
dispatched   Hub 已发给 Node，等待 Node ack
applied      Node 已接收并送入 runtime（或已按 seq 去重）
failed       只有显式终止/不可恢复错误才进入
```

- Node 离线：delivery 留在 `pending`，不消耗重试次数；
- 发送超时/断线：保持 `dispatched`，重连后按 seq 重发；
- Node ack：Hub 标记 `applied` 并推进 agent 的 room cursor；
- 没有 ack：重发；Node 用 `lastAppliedSeq` 幂等去重。

#### 为什么要 Node 持久化 lastAppliedSeq

只靠 Hub 的 `delivery` 状态无法区分：

- Hub 已发送但 ack 丢失；
- Node 已执行但 Hub DB 尚未更新；
- Node 重启后到底处理到了哪一条。

所以 Node 对每个 agent 保存一个单调递增的已应用序号；hello 时上报，Hub 用它决定从哪里 replay。它是 **delivery 恢复的 checkpoint**，不是 runtime session 的替代品。


---

## 9. Hub ↔ Node 协议

### 9.1 连接与鉴权

- WSS + TLS；Node 全出站；
- 首次 `node.hello{joinToken, nodeId?, version, capabilities}`；
- Hub 验证 one-time join token，返回 nodeToken；
- 后续重连 `node.hello{nodeToken, version, capabilities, runningAgents[]}`；
- 所有帧带 `id`/`ts`/`type`，命令带幂等 `commandId`；
- 协议版本不匹配：拒绝连接并提示升级。

### 9.2 帧类型（v1）

```text
node.hello                 Node → Hub 注册/重连（含 agents[] + lastAppliedSeq）
node.heartbeat             Node → Hub 心跳 + 负载
node.agent.ready           Node → Hub 启动完成（含 sessionId）
node.agent.event           Node → Hub turn/status/log
node.agent.snapshot        Node → Hub 当前运行 agent 列表
node.delivery.ack          Node → Hub 投递 ack（deliveryId, seq）

hub.agent.start            Hub → Node 启动 agent
hub.agent.deliver          Hub → Node 交付消息
hub.agent.cancel           Hub → Node 取消当前 turn
hub.agent.stop             Hub → Node 停止 agent
hub.node.revoke            Hub → Node 撤销/断开
```

### 9.3 传输语义

- 同一 agent 的消息按 delivery 顺序串行；
- 命令至少一次，Node 通过 commandId 去重；
- delivery 至少一次，Node 通过 deliveryId 去重；
- Hub 维护持久 deliveries；Node ack 前不删除；
- Node 离线时 Hub 只入队，不丢消息；
- 重连后 Hub 先 reconcile，再 flush 未 ack delivery。

---

## 10. 数据模型

### 10.1 新增 `nodes`

```sql
CREATE TABLE nodes (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  token_hash    TEXT NOT NULL,
  status        TEXT NOT NULL,          -- 可缓存；真实状态由 last_seen 推导
  version       TEXT NOT NULL DEFAULT '',
  platform      TEXT NOT NULL DEFAULT '',
  arch          TEXT NOT NULL DEFAULT '',
  capabilities  TEXT NOT NULL DEFAULT '{}',
  last_seen_at  TEXT,
  created_at    TEXT NOT NULL,
  revoked_at    TEXT
);
```

### 10.2 `agents.node_id`

- 新 schema 直接 `node_id TEXT NOT NULL`；没有 built-in local node，也不做旧表回填；开发数据可清空。
- v1 不改 node_id after start（API 校验）；
- `GET /agents` 增加 `nodeId/nodeName/nodeStatus` 投影。

### 10.3 Session 与 Delivery

- `agents.session_id` 保留为“最后一次已知 runtime session id”（Hub 侧投影/希望 resume 的指针）；真正的 session 数据在 Node；
- Node 在 ready/每次 session 变化时上报 session id；Hub 只做展示和 reconcile；
- 复用现有 `deliveries` 表，增加/使用：
  - `agent_delivery_seq`：每个 agent 单调递增，Node 恢复时按它 replay；
  - `status`：pending/dispatched/applied/failed；
  - `last_error` / `attempts`：网络问题不消耗失败次数；
- Node 本地持久化每个 agent 的 `lastAppliedSeq`（和 session id），hello 时上报；
- 节点离线时 delivery 保持 pending，worker 只在 node online 时发；
- 重连 reconcile 后按 seq replay。

### 10.4 不新增

- 不新增 project_node_binding；
- 不新增 repo/worktree 表；
- 不新增 run 表；turn 只保留观测/成本元数据（如已有），不保存 runtime transcript。

---

## 11. Hub 后端改造

### 11.1 抽出 Broker

新增接口：

```go
type Broker interface {
    Spawn(ctx context.Context, nodeID string, spec AgentSpec) error
    Send(ctx context.Context, nodeID, agentID, text string, mode Mode) (Mode, error)
    Cancel(ctx context.Context, nodeID, agentID string) error
    Stop(ctx context.Context, nodeID, agentID string) error
    Events() <-chan NodeEvent
}
```

- `NodeBroker`：每个 Node 一个 WS client；
- App 的 StartAgent/Send/Stop 只依赖 Broker；
- Hub 进程内不再保留 `runtime.Manager` 或直连执行路径；
- 同机开发也启动一个真实 node 进程，通过同一协议连接。

### 11.2 Node registry

- 管理 join token、node token hash、心跳、能力缓存、SSE 事件；
- 节点上线/离线触发 agent 状态投影；
- `/meta` 的 runtimes/dshDefaults 改为选中 Node 的投影。

### 11.3 状态归一

- DB `agents.status` 仍是 agent 生命周期；
- API 增加 `processState` 投影：`active | sleeping | waking`；`idle` + processState=sleeping 表示进程已回收但 runtime session 仍在；
- API 增加 `sessionState` 投影：`live | resumable | missing`，用于显示会话是否可恢复；
- Node 离线不强行改 DB 状态，API 投影 `nodeStatus`；UI 显示 offline；
- start 前校验 node online；离线返回明确 `NODE_OFFLINE` 错误，不自动排队启动（消息可排队）；
- 消息可以触发 sleeping agent 自动唤醒；
- 错误码增加 `NODE_OFFLINE` / `NODE_VERSION_MISMATCH` / `WAKE_TIMEOUT`。

---

## 12. API / UI

### 12.1 API

```text
GET    /api/v1/nodes
POST   /api/v1/nodes/join-token
PATCH  /api/v1/nodes/{id}          rename
DELETE /api/v1/nodes/{id}          revoke
GET    /api/v1/nodes/{id}/capabilities
GET    /api/v1/nodes/ws            Node daemon WS（token 握手）
```

- `POST /agents`、`PATCH /agents/{id}/config` 增加 `nodeId`；
- `/agents` 返回节点投影；
- setup 的 runtime 检测改为查节点能力；
- `/meta` 不再代表全局机器能力，只返回 Hub 信息和可选节点摘要。

### 12.2 UI 模块

#### 执行节点管理

新增「设置 → 执行节点」（或独立 Nodes 模块，原型阶段定；默认放设置内，避免主导航膨胀）：

- 列表列：名称、状态（online/recently lost/offline/revoked）、平台/架构、daemon 版本、可用 runtime/版本、当前 agent 数、最近心跳；
- 行操作：重命名、撤销、复制节点 ID；
- 顶部「添加节点」：
  - 生成一次性 join token；
  - 展示 `ag node join --hub ... --token ... --name ...` 命令 + 复制；
  - 监听节点上线，成功后关闭；
- 节点配置摘要：workspace root、idle 超时、最大并发 agent 数；
- 空状态：显示添加节点命令；没有节点时不能创建/启动 agent；
- 撤销节点：确认框说明会停止该节点上的运行中 agent。

#### Leader 创建 / 配置

- 创建 leader 基础区先选 Node，再选 runtime/model；
- runtime/model 选项来自该 Node 能力，不在线/不可用的 runtime 禁用；
- 只有一个在线 Node 时默认选中；
- 已启动的 leader Node 只读，显示锁定说明；未启动前可改；
- Leader 列表/配置页显示 Node 名称与小状态点。

#### niuma 创建 / 团队

- leader 创建 niuma 时，Node 默认 = leader 当前 Node；
- 允许 leader 选择其他在线 Node（产品允许，不限制）；
- 选择其他 Node 后 runtime/model 按新 Node 能力刷新；
- niuma 创建成功后 Node 只读；
- 团队列表显示每个 niuma 的 Node；不同 Node 的 niuma 仍只通过 Hub 房间协作；
- Node 离线时行显示 offline，启动按钮禁用，消息可排队；
- `sleeping` 显示为“休眠”（进程已回收，runtime session 可恢复，消息到达会自动唤醒）；`waking` 显示“唤醒中”；
- `sessionState=missing` 时显示会话不可恢复，需 boss 决定是否开新会话。

#### Setup

- 原 05 步改为「选择执行机」：
  - 无节点：显示添加节点命令 + 跳过；
  - 有节点：选择 Node、检测 runtime、创建 leader；
  - 没有节点时不能创建 leader，但可以跳过进入产品；
- Leader 创建后自动把该 Node 写入 agent；
- 项目步骤仍只创建逻辑项目，不询问代码目录。

#### 状态与文案

- Node offline：`该执行节点离线，启动需等待节点恢复；消息会排队。`
- 无节点：`还没有执行节点。先在 Mac/服务器上运行 ag node。`
- Node 锁定：`agent 启动后不能再换执行节点。`
- 撤销节点：`撤销后该节点上的运行中 agent 会停止，未投递消息保留在 Hub。`

---

## 13. 部署与安全

### 13.1 部署

- 一个二进制两种角色：
  - `ag hub --data-dir ~/.agent-groups --listen :4517 --public-url https://...`
  - `ag node join --hub https://... --token <join-token> --name mac-laptop`
  - `ag node run --data-dir ~/.agent-groups-node --workspace-root ~/.agent-groups-workspace`
- Hub 前面放 Caddy/Nginx 提供 TLS + WSS；
- 只有 Hub 需要公网/内网可达；Node 全出站；
- Mac Node 可用 launchd 常驻（可选），Linux systemd；
- Node 数据目录独立，绝不与 Hub 的 `~/.agent-groups` 混用；
- Hub SQLite 备份即完整控制面；Node 不持有业务 DB。

### 13.2 安全

- join token 一次性、短有效期；node token 可撤销/轮换；
- Node 只接受已注册 Hub 的受控 agent 指令，不暴露 shell API；
- agent token 按 agent 隔离；MCP 仅 HTTPS；
- Node 凭据/CLI 登录不上传 Hub、不写日志；
- Hub 记录节点加入/撤销/agent 放置审计；
- 单 boss 场景下仍保留 node 撤销入口，防丢失设备。

---

## 14. 失败与恢复

| 场景 | 行为 |
|---|---|
| Hub 启动 | 等待 node 主动重连；Hub 本身不执行 agent |
| Node 断开 | 节点 offline；agent 投影 offline；消息排队 |
| Node 重连 | hello 带 runningAgents 快照，Hub reconcile |
| Agent 进程崩溃 | Node 重启/上报 error；Hub 显示 error，等待人工重试 |
| Hub 重启 | 所有 node 重连；DB 中的 agent/消息不丢 |
| 重复 delivery | deliveryId 去重 |
| Node 被撤销 | 断开并停止该 node 上运行的 agent；标记 revoked |
| Node 版本不兼容 | 拒绝连接，UI 提示升级 |

---

## 15. 切换策略（不做兼容）

Stage 4 尚未发布，因此本方案不做兼容层、不做旧数据回填：

- 删除 Hub 内的执行路径（`runtime.Manager` 直连、`workspace.Manager`）；
- Hub 只保留控制面；单机使用 = hub + node 两个进程；
- 开发/测试数据可以清空重建，不做旧 agent→node 的回填；
- 现有本地 repo/worktree 逻辑不作为产品能力保留；需要代码时由 node 运营者自行准备目录；
- 如后续确实需要旧数据迁移，另行评估，不在本方案内。

---

## 16. 测试与验收

### 16.1 单元/集成

- Node registry：join token、token hash、心跳状态、撤销；
- Broker：Node 断开/重连/命令幂等；
- 协议：重连、重复命令、重复 delivery、乱序防护；
- reconcile：Hub 期望/Node 快照各组合；
- delivery 离线排队/恢复 flush；
- Node 版本不兼容。

### 16.2 E2E

1. Hub + 同机 node 进程：核心流程 E2E 全过；
2. Hub + 外部 ag-node 进程（同机）：创建 leader 指定 node、启动、聊天、停止；
3. 断开 node 再恢复：消息不丢、agent 状态恢复；
4. Hub 重启：node 自动重连、agent 列表正确；
5. 两个 node：两个 agent 分别放置，互不影响；
6. 安全：错误 token 无法加入、撤销后无法重连。

### 16.3 验收标准

- 远程 Hub + Mac node 可以让 agent 在 Mac 启动并聊天；
- Mac 上 CLI 凭据/文件被使用，Hub 不读取；
- 节点断线期间 boss 消息排队，恢复后投递；
- sleeping agent 收到消息后用同一 runtime session id 唤醒并继续对话；
- runtime session 丢失时唤醒降级行为明确可见；
- 单机 hub+node 组合仍可完整使用；
- 所有操作有明确状态/错误提示。

---

## 17. 实施阶段

### Phase 0：契约与原型

- 定稿本文、API/协议、schema；
- 更新 setup/节点页原型；
- 不写生产代码。

### Phase 1：Node 进程 + Broker

- 把 runtime manager/workspace manager 从 hub 进程移除；
- 新建 `ag-node` 进程，直接承载现有 runtime/adapter；
- Hub 只通过 NodeBroker 下发；
- 单机开发用 hub+node 两进程，E2E 重建。

### Phase 2：外部 ag-node

- 二进制 node 模式；
- join token / WSS / 心跳 / 能力上报；
- 节点管理 UI；
- 只支持节点在线，不执行远程 agent。

### Phase 3：远程 agent

- `agents.node_id`；
- start/deliver/stop/event 全链路；
- 按节点能力选 runtime；
- idle 休眠与消息唤醒；
- 节点 offline 投影与错误码。

### Phase 4：恢复与硬化

- 持久 delivery flush；
- reconcile；
- 撤销/轮换/版本校验；
- 两节点/断网/重启 E2E；
- 部署文档与安装脚本。

---

## 18. 需要确认的产品决策

1. 是否提供 `ag up` 之类的开发便捷命令同时拉起 hub+node（不是兼容执行路径）；
2. agent 采用“会话持久 + idle 休眠”：默认 10 分钟，可配置；
3. Node workspace root 默认 `~/.agent-groups-workspace`，由 daemon 管理：已确认；
4. v1 禁止 agent 启动后换 node：已确认；
5. 所有 agent 交互只走 Hub；Node 位置只决定执行资源；代码/文件共享不保证：已确认；
6. MCP 直接访问 Hub HTTPS：已确认；
7. Phase 1 直接删掉 workspace.Manager/repo 字段：已确认；
8. Node 管理模块默认放「设置 → 执行节点」：待原型确认；
9. `sleeping/waking` 是 UI 新状态，是否需要改变 Leader 列表的 presence 显示：待原型确认。

---

## 19. 结论

这套方案保留 AG 的核心产品模型（leader/niuma 长期团队、房间、任务、prompt/skills），把执行完全拆到 Node：

- Hub 管身份/协作/配置，不再执行 agent；
- Node 管本机 agent 进程、session、CLI 资源和本地目录；
- 不把 AG 做成代码托管或工作区同步系统；
- 单机与远程都走同一套 hub+node 协议，不做兼容执行路径。

确认后进入 Phase 0：更新需求、技术设计、API 契约和原型。
