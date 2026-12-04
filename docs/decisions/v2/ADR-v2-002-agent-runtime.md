# ADR-v2-002：DSH runtime 接入方式（提议中）

- 日期：2026-12-04 · 状态：提议（基于 MVP 实证，待 v2 spike）
- 上游：Stage 2 架构与选型

## 先澄清事实

- **MVP 实现不是 DSH Web 网关**；
- MVP 用的是 **Host-only DSH 插件**：插件随独立 DSH profile 启动，通过 **unix socket JSONL 帧**连接 hub（`driver/plugin/`、`platform/runtime-client.ts`）；
- `docs/validation.md` 明确记录：steer 只有插件路径能拿到；**网关虽然能 steer，但已否决**；
- `docs/decisions/ADR-0003` 是 MVP 历史决策，不能作为 v2 结论。

## 背景

房间交互需要 queue / steer / interrupt，同时要事件流、恢复、审批。MVP 已验证插件路径可用，但 v2 仍需重新确认版本、安装方式、并发和恢复边界。

## 选项

1. **Host-only DSH 插件 + unix socket JSONL（MVP 实证）**
   - 能拿原生 `agent.steer()` / `followup()` / 事件 / 审批；
   - 需要独立 DSH_HOST/profile；插件只能控制同 Host 进程内的 agent；
   - 已有 driver/plugin 与 hub client 实现可作为参考，但 v2 要重写。
2. **DSH SDK stdio**
   - 有事件流、resume、approval；
   - 没有 steer/cancel/session-close，回合中 prompt 是排队。
3. **ACP**
   - 标准协议，但没有 steer；MVP 已否决。
4. **DSH Web 网关**
   - 能 steer，但 MVP 已否决：内部 Web API、cookie、无 session close、版本风险。

## 当前提议

- DSH 适配**优先沿用 MVP 验证过的 Host-only 插件路径**（unix socket JSONL），不把 Web 网关作为主通道；
- 先做 DSH，其他 runtime 后续适配；
- `AgentRuntime` 仍是抽象，房间域不直接依赖 DSH 插件；
- 适配器必须声明 delivery capabilities，不支持的模式显式报错/降级留痕；
- 该提议需在 v2 当前 DSH 版本上重跑后再定。

## 证据

- `driver/plugin/index.js`、`driver/plugin/package.json`：Host-only bundle；
- `platform/runtime-client.ts`：hub ↔ agent unix socket JSONL 帧；
- `hub/agent-manager.ts`：hub 侧帧处理；
- `docs/validation-dsh-plugin.md`：插件 steer/审批/隔离 36/36；
- `docs/validation.md`：steer 只有插件；网关已否决；
- `docs/decisions/ADR-0003-dsh-gateway.md`：仅 MVP 历史背景，不是 v2 决定。

## Spike 必须验证

1. 当前 DSH 版本下 Host-only 插件安装、steer、followup、cancel、恢复；
2. unix socket 的鉴权、断线重连、半包、背压、并发；
3. 多 agent 一个 Host vs 一 agent 一 Host 的隔离/成本；
4. 插件升级/DSH 版本 pin 的 contract 回归；
5. 与 SDK 路径的能力/维护成本对比（仅作为备选）。

## 未决

- DSH 是否首适配 runtime；
- 插件路径能否在 v2 的 Windows/Linux/桌面壳下稳定；
- 是否还需要 SDK fallback；
- 其他 runtime 的优先级。
