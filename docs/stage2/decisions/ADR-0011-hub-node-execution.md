# ADR-0011：Hub–Node 分布式执行

- 日期：2026-12-14
- 状态：**已定（boss 方向 2026-12-14；S4/S5 证据 2026-12-15）**
- 决策人：boss
- 关联：[Stage1 25分布式需求](../../stage1/25-distributed-execution.md)、[D8 技术设计](../../stage3/D8-hub-node-execution.md)
- 取代/修订：ADR-0003 的“远端 / 多机不做”限定；ADR-0001 的单机进程模型

## 决策问题

Hub 部署到远程服务器后，agent 如何运行在其他机器（Mac/构建机/服务器），同时保持 AG 的 leader/niuma 长期团队语义？

## 方案对比

### A. 保持 Hub 内执行（现状）

Hub 进程直接 spawn runtime；远程浏览器只能操作远程 Hub 所在机器的 agent。

- 优点：简单，无新进程；
- 缺点：无法使用 Mac 本机 CLI/凭据/文件；不满足需求；
- 结论：淘汰。

### B. Hub + Node Daemon（选中）

每台执行机器运行 `ag-node`，主动通过 WSS 连接 Hub；Hub 只做控制面，Node 管理本机 runtime 进程/session/workspace。

- 优点：全出站、无入站端口；本机资源留在本机；多机可扩展；
- 代价：新增协议、节点注册、断线重连、delivery replay、安全边界；
- 结论：采用。

### C. Hub 通过 SSH 远程启动 agent

Hub 用 SSH 登录目标机器运行 CLI。

- 优点：无需 daemon；
- 缺点：依赖 SSH/凭证、无进程状态/重连/心跳、无统一能力上报，不适合产品化；
- 结论：淘汰。

### D. Multica 式 run/task claim

Server 把每个 turn/task 排队，daemon claim run，run 结束进程退出。

- 优点：弹性、故障转移简单；
- 缺点：与 AG 的 leader/niuma 长期身份、房间 presence、原生 chat session 语义不匹配；
- 结论：不采用；只借鉴 daemon 连接/心跳/能力上报。

## 决策

1. **Hub 纯控制面**：Web/API/SQLite/MCP/SSE、agent 身份/config/prompt/skills、团队/房间/任务；不再执行 agent。
2. **Node Daemon 执行面**：注册/心跳/能力上报、agent 进程/session、CLI 凭据、native skills、workspace root。
3. **传输**：Node 主动出站 WSS 到 Hub；Node 不需要公网入站。
4. **Agent 长期身份 + 原生 session**：leader/niuma 是长期身份；runtime 自己持久化 chat session，提供 session id；进程可 idle 休眠，消息到达 resume。
5. **不做 run 调度**：message/delivery 是调度单位；常驻身份，不每消息起进程。
6. **放置**：agent 有 `nodeId`；创建 leader 选择 Node；niuma 默认 leader Node，允许其他 Node；启动后不换。
7. **协作**：所有 agent 间交互只通过 Hub，Node 不提供直连。
8. **代码边界**：AG 不管理 repo/clone/worktree/代码同步；Node daemon 管理本机 `~/.agent-groups-workspace/<agent-id>`，Hub 不读取。
9. **单机**：hub + node 两进程，不做 hub 内嵌执行兼容路径。
10. **不做 Stage 4 兼容/旧数据迁移**（Stage 4 尚未发布）。

## 备选/未采纳

- 远程 SSH 执行；
- Hub 内嵌远程执行；
- run/task claim 调度；
- 跨 Node 文件同步或自动 agent 迁移。

## Spike 结果

- **S4 通过**：本机/远程 Linux Node 均可通过出站 WSS 注册、心跳、重连；Broker 连接注册表与命令 ack 骨架可用；重复 commandId/版本协商列为 M6.3 进入条件。证据：[S4](../spikes/S4-node-transport.md)。
- **S5 通过（Claude 实测）**：Claude session 跨进程 resume 返回原上下文；session 缺失明确报错。DSH 真实 Host 拿到 session id；DSH 模型回合、Codex/Pi 真机受凭据/环境限制，fake adapter 覆盖 resume 行为。证据：[S5](../spikes/S5-session-sleep-resume.md)。

### S4：Node transport

- WSS 注册、token 鉴权、心跳、能力上报；
- 断线重连、重复命令、版本不匹配；
- Node 全出站、TLS/反向代理；
- 通过后确定 D8 协议（已通过）。

### S5：Session sleep / resume

- 真实 DSH/Claude/Codex/Pi 的 session 在进程退出后是否可 resume；
- 进程 idle 关闭、新消息唤醒、session id 是否稳定；
- session 缺失时的降级行为；
- 通过后确定休眠 TTL/状态语义（已通过 Claude；DSH/Codex/Pi 按环境补）。

## 后果

- 新增 Node 注册/心跳/能力、WSS 协议、Broker、delivery replay；
- Hub 不再直接依赖 runtime.Manager；
- 数据模型增加 nodes、agent.node_id、delivery seq/checkpoint；
- 测试新增多进程/故障注入/远程 Node flow；
- Stage 4 新增 M6 里程碑。

## 回退条件

- 若 S4 证明 WSS 在目标网络/代理下不可用：回退为 HTTP long-poll + HTTPS command/event；
- 若 S5 证明某 runtime session 无法跨进程 resume：该 runtime 明确标记 `sessionState=unsupported`，禁用休眠或强制显式重启，不伪造连续性。
