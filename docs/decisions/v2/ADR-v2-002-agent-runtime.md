# ADR-v2-002：agent runtime 先做 DSH，接入优先走 DSH 网关

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 上游：Stage 2 架构与选型

## 背景

产品首版支持 DSH / Codex / Claude Code / Pi，但房间交互需要 queue / steer / interrupt 三种投递语义。MVP 已验证：

- ACP 没有 steer，回合中再 prompt 会被拒；
- DSH Web 网关有 `session/prompt mode=queue|steer`，能长期驱动、多会话；
- DSH SDK stdio 有完整事件流、resume、approval，但没有 steer/cancel/session-close；
- 网关是 DSH 内部 API，需要 pin 版本和 contract 回归。

## 选项

1. **DSH 网关优先**：拿到 steer，代价是内部 API/鉴权 cookie/无 session close；
2. **DSH SDK stdio 优先**：进程和事件更规整，但没有 steer，不能满足房间的插入语义；
3. **ACP**：标准，但缺少 steer，已被 MVP 否决；
4. 同时维护三套：成本高。

## 提议决定

- 先做 **DSH 第一适配器**；
- 对需要 steer 的房间，走 **DSH Web 网关**（pin 0.2.2-rc.5 或明确的版本区间）；
- 适配器必须声明 `capabilities.delivery`，不支持的模式返回结构化错误，允许平台显式降级并留痕（沿用 ADR-0002 的原则）；
- 其他 runtime 放到后续适配器，不阻塞首版；
- AgentRuntime 抽象保留，不能让房间域直接依赖 DSH 网关。

## 证据与依据

- `docs/runtime-gateway.md`：网关可长期外部驱动、steer 实测通过、多会话隔离；
- `docs/validation-agent-process.md`：SDK 有事件流/复用/审批，但 steer 是排队到下一轮，不能替代网关；
- `docs/decisions/ADR-0003-dsh-gateway.md`：MVP 已选网关而非 ACP；
- 首版不需要同时打穿四家 runtime；先把最重要的 DSH 跑稳。

## Spike 必须验证

1. 网关 token→cookie 的长期驱动、重启/过期后的恢复；
2. `session/prompt` 的 queue / steer 在真实多步工具回合中可复现；
3. 事件流（SSE/WS）在 hub 断线重连、重复投递下幂等；
4. gateway 没有 close/delete 的后果：session 生命周期与 hub 清理策略；
5. pin 版本后 contract fixture 能检测 breaking change；
6. SDK 作为 DSH 的无 steer fallback 是否值得保留（若保留，需明确能力差异）。

## 后果

- 升级 DSH 需要 contract 回归，不能随便跟最新版；
- 网关鉴权 cookie 让 hub 必须以同一个 DSH_HOME/进程上下文运行；
- 非 DSH runtime 的适配留到后续 ADR/阶段，首版范围需要明确。

## 未决

- 是否把 SDK 作为 DSH fallback，还是首版只做网关；
- gateway 的 session 清理/重启策略；
- Codex / Claude Code / Pi 的适配优先级。
