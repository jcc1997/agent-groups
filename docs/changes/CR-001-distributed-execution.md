# CR-001：Hub–Node 分布式执行

- 日期：2026-12-14
- 状态：方向已确认；S4/S5 与 D8 已通过并随 Stage 2–3 验收关闭（2026-12-16）；**M6 实现+验证完成（2026-12-16），已随 Stage 4 验收通过（2026-12-17）；Stage 4 已关闭，Stage 5 进行中**
- 触发：Hub 要部署到远程服务器，agent 要能运行在 Mac/其他机器上，并使用本机 CLI/凭据/文件

## 变更内容

- Hub 纯控制面；
- 每台执行机器 `ag-node`，出站 WSS；
- agent 选择 Node；niuma 默认 leader Node、允许其他 Node；启动后不换；
- agent 长期身份 + runtime 原生 session；进程可 idle 休眠，消息到达 resume；
- delivery 持久化、按 seq replay、Node `lastAppliedSeq` checkpoint；
- 所有 agent 交互只经 Hub；
- AG 不管理代码来源/repo/worktree；Node 本地 workspace root；
- 不做 Stage 4 兼容/旧数据迁移。

## 文档落点

| 内容 | 文件 |
|---|---|
| 产品需求 | [stage1/25-distributed-execution.md](../stage1/25-distributed-execution.md) |
| Node 页面 | [stage1/screens/nodes.md](../stage1/screens/nodes.md) |
| 架构决策 | [stage2/decisions/ADR-0011-hub-node-execution.md](../stage2/decisions/ADR-0011-hub-node-execution.md) |
| Transport spike | [stage2/spikes/S4-node-transport.md](../stage2/spikes/S4-node-transport.md) |
| Session spike | [stage2/spikes/S5-session-sleep-resume.md](../stage2/spikes/S5-session-sleep-resume.md) |
| 技术设计 | [stage3/D8-hub-node-execution.md](../stage3/D8-hub-node-execution.md) |
| 实施里程碑 | [stage4/M6-distributed-execution.md](../stage4/M6-distributed-execution.md) |

## 影响

- Stage 1：新增 Node 管理、placement、setup、prototype；
- Stage 2：重新打开，ADR-0011 + S4/S5；
- Stage 3：新增 D8，更新 D1–D7；
- Stage 4：新增 M6；完成前 Stage4 不关闭、Stage5 不开始；
- 代码：Hub 移除 runtime/workspace 直连执行；新增 ag-node/Broker/Node registry/delivery seq；
- 测试：新增 headless 分布式 flow；UI 不作为分布式门禁。

## 未决（已关闭）

- [x] S4/S5 证据：已通过（2026-12-15；见 [S4](../stage2/spikes/S4-node-transport.md)、[S5](../stage2/spikes/S5-session-sleep-resume.md)）。
- [x] D8 协议/数据评审：设计完成并随 Stage 3 验收通过（2026-12-16；见 [D8](../stage3/D8-hub-node-execution.md)）。
- [x] Node 管理模块导航位置：Stage 1 原型已确认（2026-12-16；见 [screens/nodes.md](../stage1/screens/nodes.md)）。
- 实施进度见 [ROADMAP](../../ROADMAP.md) / [M6](../stage4/M6-distributed-execution.md)：**M6 收口完成（2026-12-16）**——M6.3b 清理、UI 节点选择器、M6.4 sleep/wake、M6.5 schema v8 seq/replay/离线排队、M6.6 reconcile/revoke、M6.7 远程 Linux 均落地并验证；`test/distributed` F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS，F12 真实 Claude PASS；2026-12-17 跨机 Hub↔Node 补验 C1–C5 ALL PASS（`4ea91c5`）；证据见 [evidence/README.md](../stage4/evidence/README.md) / [acceptance.md](../stage4/acceptance.md)。**M6+M7 已随 Stage 4 于 2026-12-17 验收通过；Stage 4 已关闭，Stage 5 进行中**。
