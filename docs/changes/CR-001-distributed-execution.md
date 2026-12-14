# CR-001：Hub–Node 分布式执行

- 日期：2026-12-14
- 状态：方向已确认；文档拆入 Stage 1–4，待 S4/S5/D8 评审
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

## 未决

- S4/S5 证据；
- D8 协议/数据最终评审；
- Node 管理模块最终放设置还是一级导航（原型确认）。
