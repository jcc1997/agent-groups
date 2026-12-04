# ADR-v2-002：agent runtime 接入方式（未决）

- 日期：2026-12-04 · 状态：未决（待 spike + boss 确认）
- 上游：Stage 2 架构与选型

## 先澄清

MVP 的 `ADR-0003` 曾为了 steer 选择 DSH Web 网关，但那是 **MVP 验证阶段的决定**，不是 v2 的产品/架构结论。

当前 Stage 2 尚未决定：

- DSH 是否作为首个适配 runtime；
- DSH 接入走 Web 网关、SDK stdio、ACP 还是其他通道；
- 是否保留多 runtime 的适配优先级。

因此本 ADR 只记录选项、证据和 spike 计划，不做决定。

## 背景

房间交互需要 queue / steer / interrupt 三种投递语义，同时要拿到事件流、回合状态、审批、恢复等能力。

现有证据：

- ACP 没有 steer；回合中再 prompt 会被拒；有 queue/interrupt；
- DSH Web 网关有 `session/prompt mode=queue|steer`，能长期驱动、多会话；但它是 Web UI 内部 API，鉴权是 token→cookie，没有 session close/delete；
- DSH SDK stdio 有完整事件流、resume、approval、非阻塞投递；但没有 steer/cancel/session-close，回合中再 prompt 是排队到下一轮；
- 以上证据来自 MVP 验证文档，需在 v2 版本上重跑，不能直接当 v2 结论。

## 选项矩阵

| 通道 | steer | queue | interrupt | 事件流 | resume | 风险 |
|---|---|---|---|---|---|---|
| DSH Web 网关 | 是 | 是 | 间接/待验 | 有（WS/SSE 未完整验） | 待验 | 内部 Web API、cookie、无 close、版本 pin |
| DSH SDK stdio | 否（排队） | 是 | 无 cancel/close | 有 | 有 | 无 steer、无取消 |
| ACP | 否 | 客户端排队 | 是 | 有 | 有 | 无 steer |
| 直接 CLI | 否 | 外部排队 | 进程级 | 需解析 stdout | 弱 | 不适合常驻房间 |

## 暂定原则（不是决定）

- AgentRuntime 必须是适配器抽象，房间域不能直接依赖任何一家通道；
- 每种 runtime 必须声明 `capabilities.delivery` 等能力；
- 不支持的模式必须返回结构化错误，平台显式降级并留痕；
- DSH 只是候选的第一个适配器，不是默认结论。

## 需要先做的 spike

1. 在 v2 环境重跑 DSH Web 网关：长期驱动、steer、多步工具回合、事件流、重启/过期恢复、没有 close 的清理策略；
2. 重跑 DSH SDK stdio：事件流、resume、approval、非阻塞投递、无 steer/取消的影响；
3. 对比同样房间场景下的实现复杂度、稳定性、升级成本；
4. 给出首适配 runtime 与通道的建议，再回到本 ADR 决定。

## 后果（暂不落定）

- 在 spike 结论出来前，不实现任何 runtime 适配器；
- 不把 MVP 的 gateway/cookie 方案直接搬进 v2；
- 不因为首版只做 DSH 就假设其他 runtime 可以后补而不设计能力模型。

## 未决

- 首个适配 runtime；
- DSH 接入通道；
- 多 runtime 的优先级；
- 是否接受 Web 网关的内部 API 风险。
