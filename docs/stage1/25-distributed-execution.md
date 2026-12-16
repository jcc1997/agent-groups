# 异地部署与多执行节点（产品需求）

- 状态：已确认方向，已随 Stage 1 验收关闭（2026-12-16）；2026-12-15 按 CR-003 调整 setup 为 8 步，secretary 同样选 Node
- 上游：[`17-agent-configuration.md`](17-agent-configuration.md)、[`screens/leaders.md`](screens/leaders.md)、[`screens/settings.md`](screens/settings.md)
- 技术设计：[`../stage3/D8-hub-node-execution.md`](../stage3/D8-hub-node-execution.md)
- 决策：ADR-0011
- 变更索引：[`../changes/CR-001-distributed-execution.md`](../changes/CR-001-distributed-execution.md)

## 1. 背景与目标

AG 现在只能由 Hub 所在机器执行 agent。boss 的真实环境是：

- Hub 部署在远程服务器；
- Mac 笔记本作为执行资源；
- agent 可以在 Mac 本机运行，使用 Mac 的 CLI、登录凭据和本地文件；
- 以后可以接入更多机器（构建机、另一台服务器）。

产品目标：

1. Hub 可以远程部署，浏览器访问 Hub；
2. 每台执行机器安装 `ag-node`，主动连接 Hub；
3. 创建 leader 时选择执行节点；
4. leader 创建 niuma 时默认使用 leader 的节点，但允许选择其他节点；
5. agent 进程 idle 后可以休眠，消息到达再唤醒；
6. 单机也使用 `hub + node` 两进程。

## 2. 产品边界

### 2.1 AG 负责

- agent 身份、配置、prompt、skills；
- 房间、团队、需求、任务、审批、知会；
- Node 注册、状态、能力、放置；
- 消息排队、投递、重试、agent 唤醒；
- 协作内容（boss/agent 可见的消息、卡片）。

### 2.2 AG 不负责

- 代码托管、repo clone、worktree、分支同步；
- 跨机器文件共享；
- 自动迁移 agent；
- 多用户/多租户/HA；
- agent 之间的 Node 直连。

Node 本地的 working directory 由 Node daemon 管理，Hub 不读取、不展示、不管理代码内容。Project 只表示协作对象，不是代码仓库。

## 3. 角色和对象

| 对象 | 说明 |
|---|---|
| Hub | 远程控制面；唯一业务事实源 |
| Node | 一台执行机器 |
| ag-node | Node 上的执行 daemon |
| Runtime | Node 上可用的 CLI：DSH/Codex/Claude/Pi |
| Agent | secretary / leader / niuma 长期身份 |
| Process | Node 上可休眠的 agent 进程 |
| Session | runtime 原生 chat session，Node 本地持久化，可 resume |

### 3.1 agent 与进程

- agent 是长期身份，不等同于进程；
- secretary / leader / niuma 的 runtime session 持久化在 Node；
- 进程可以 idle 休眠，消息到达后 resume 同一 session；
- 不采用一次消息一个进程的 run 调度。

## 4. 用户流程

### 4.1 添加执行节点

1. boss 在 设置 → 执行节点 点击「添加节点」；
2. 生成一次性 join token + 命令；
3. 在目标机器运行 `ag node join --hub ... --token ...`；
4. Node 上线，显示平台、版本、runtime 能力、workspace root、idle 超时；
5. boss 可在列表中重命名或撤销节点。

### 4.2 创建秘书（引导第 06 步，必选）

1. 在已接入的执行节点上选择 runtime / model（来自节点能力）；
2. 填写 system prompt（默认即可）、skills 默认含 `secretary-duty`；
3. 创建后 secretary 固定在该 Node；之后在 Settings → Secretary 可查看 / 修改执行节点（按 §6 规则：启动后锁定）。

没有在线节点时不能创建 secretary → 引导停在第 06 步，需回 05 或重新检测（06 不可跳过）。

### 4.3 创建 leader

1. 选择执行节点；
2. 选择该节点可用的 runtime 和模型；
3. 填写专属 prompt、权限等；
4. 创建后 leader 固定在该 Node。

没有在线节点时不能创建 leader；可以跳过 setup 的 leader 步骤，后续补。

### 4.4 创建 niuma

1. leader 创建 niuma 时，Node 默认 = leader 当前 Node；
2. leader 可以改选其他在线 Node；
3. 选择后 runtime/model 按新 Node 能力刷新；
4. 创建后 niuma 固定在该 Node。

### 4.5 日常协作

- 所有 agent 交互只通过 Hub：boss room、leader room（Leader 房间）、office room、meeting room、acceptance room、任务。
- 同 Node 或跨 Node 都一样，Node 不提供绕过 Hub 的直连。
- Node 离线时 agent 显示 offline，消息在 Hub 排队。
- agent 休眠时显示 sleeping；消息到达后自动 waking，完成后恢复 idle。
- 显式 stopped 的 agent 不会因为收到消息自动启动；需要显式 start。

## 5. Node 状态

| 状态 | 含义 |
|---|---|
| online | Node 心跳正常，可执行 agent |
| recently_lost | 短暂断线，等待重连 |
| offline | 超过宽限，agent 投影 offline，消息排队 |
| revoked | boss 撤销，Node 不能重连，运行中 agent 停止 |

## 6. Agent 状态与放置约束

- secretary / leader / niuma 增加「执行节点」属性；
- Node 只在创建/启动前可改；启动后锁定；
- v1 不支持把 agent 迁移到其他 Node；
- Node 离线时不允许 start，但消息可以排队；
- secretary 的执行节点在 Settings → Secretary 配置（默认本地 / 自动）；
- niuma 的默认 Node 是 leader 的 Node，不限制选其他 Node；
- 所有 agent 的协作消息仍只经 Hub。

## 7. Setup 变化

- setup 为 **8 步**（CR-003）：
  - 01–04 介绍（品牌 / 角色 / 房间 / 注意力）；
  - 05「把当前设备接入为执行节点」：**单机默认自动拉起本机 node 进程并等待心跳**，用户不需要手敲命令；节点默认名取设备名（macOS ComputerName / Linux hostname / Windows COMPUTERNAME，`AG_NODE_NAME` 可覆盖）；自动启动失败时才显示一次性 token + join 命令作为兜底；
  - **06 创建秘书（必选，不能跳过）**：runtime / model 来自节点能力；system prompt 默认；skills 默认含 `secretary-duty`；无可用 runtime 不能继续；
  - 07 创建首个 leader（可选）：runtime 来自节点能力；
  - 08 创建首个项目（可选）；
  - 05 仍然提供「跳过节点接入」。
- 单机部署也先启动 Hub 和 Node 两个进程；
- 项目步骤仍是逻辑项目，不询问代码目录。

## 8. UI 要求

- 设置 → 执行节点：
  - 列表、状态、平台/arch、版本、能力、workspace root、idle 超时、agent 数；
  - 添加节点命令、复制、重命名、撤销；
- 创建 leader：
  - Node 选择器在 runtime 前；
  - 只有一个在线 Node 时默认选中；
  - 无在线 Node 时不能提交；
- leader 配置：
  - 基础区显示 Node；
  - 启动后只读；
- Settings → Secretary：
  - 显示当前执行节点与实际状态（running / idle / sleeping / stopped / error）；
  - 执行节点选择（默认本地 / 自动）；启动后锁定；
- niuma 创建/配置：
  - Node 选择器默认 leader Node；
  - 可改选其他 Node；
  - runtime/model 按 Node 刷新；
- 团队/leader 列表：
  - 显示 Node 标识和 offline/sleeping/waking 状态；
- 所有状态文案明确、不误导。

## 9. 验收标准

1. 远程 Hub + Mac Node 可以创建并运行 secretary / leader / niuma；
2. leader 创建 niuma 默认 leader Node，且允许选其他 Node；
3. agent 启动后 Node 不可改；
4. Node 离线消息排队，恢复后按序投递；
5. idle 后进程退出，消息到达用同一 runtime session 唤醒；
6. Node/Hub 重启后 backlog 不丢、不重复；
7. 所有 agent 只通过 Hub 交互；
8. Hub 不读取、不创建、不管理代码/仓库/worktree；
9. 单机 hub+node 双进程可用；
10. Node 撤销后不能重连，运行中 agent 停止。
11. 引导第 06 步（无可用节点 / runtime 时）不能创建秘书、不能跳过；05 接入节点后 06 可选择 runtime / model 并创建 secretary。

## 10. 不做兼容

Stage 4 尚未发布，本需求不保留旧的单进程执行路径、旧 workspace.Manager 或旧数据迁移；开发/测试数据可清空重建。
