# ADR-0011：运行时适配器契约（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](MVP-BASELINE.md)

## 需要你拍板

这不是让你决定“DSH 插件怎么写”，而是要定四条产品级运行时策略：

1. v1 支持哪些 runtime：只 DSH / DSH + Codex / 四个全做；
2. agent 创建后能否换 runtime：不允许热换（换 = 新 agent/新会话）/ 允许热换；
3. runtime 能力不足（例如没有 steer）怎么处理：显式报错 / 平台降级并标记；
4. 适配器契约：沿用 `AgentRuntime`/`AgentHandle` 原生原语，还是改成统一 `send(mode)`。

建议：v1 先 DSH + 稳定适配器契约；不支持热换 runtime；能力不足显式标记；沿用原生原语。

## 先澄清概念

“runtime”不是某个具体产品，也不是平台领域对象。按既有架构：

- 平台只有「agent」一层；
- **runtime 是接入层**，负责把 agent 的目标/上下文/工具交给具体执行环境；
- 任意 agent 可以选择任意已检测可用的 runtime；
- 换 runtime 只换适配器，房间、线程、水位、投递规则不动。

所以本 ADR 决定的是 **AgentRuntime 适配器契约和能力模型**，不是“DSH runtime 用什么”。

## MVP 架构事实

`docs/td-runtime.md` 已经定义了运行时接口：

```ts
interface AgentRuntime {
  spawn(spec: AgentSpec): Promise<AgentHandle>
  attach(spec: AgentSpec): Promise<AgentHandle>
}
interface AgentHandle {
  followup(input): Promise<void>
  steer(input): Promise<void>
  cancel(opts?): Promise<void>
  decideApproval(requestId, outcome): Promise<void>
  status(): 'starting'|'idle'|'running'|'offline'|'error'
  onEvent(cb): () => void
  stop(): Promise<void>
}
```

设计原则（MVP 文档）：

- 和运行时原生原语对齐，不把三种投递折叠成一个 `send(mode)`；
- 适配器显式声明能力，不支持就报错，不静默降级；
- 房间域只依赖端口，不依赖具体 runtime；
- DSH 插件适配器、Codex app-server、Pi RPC 都是这个端口的实现；
- DSH Host-only 插件是**已实现的一个适配器**，不是 runtime 架构本身。

证据：`docs/td-runtime.md` §4、`docs/decisions/ADR-0001`、`ADR-0002`、`driver/plugin/`、`docs/validation-pi-agent.md`。

## 选项

1. **采用 AgentRuntime/AgentHandle 端口 + 适配器实现**（MVP 设计目标）
   - 领域稳定，换 runtime 不动房间；
   - 需要定义能力协商、事件归一化、恢复语义。
2. 在 hub 内直接为每个 runtime 写分支
   - 初期快；会把差异泄漏进房间域，不选。
3. 只做 DSH 单 runtime
   - 与「任意 agent 可选任意 runtime」的产品定义冲突，不选。

## 提议

- 采用 MVP 已定义的 `AgentRuntime` / `AgentHandle` 作为稳定端口；
- 每个适配器声明 `capabilities`（delivery / resume / approval / cancellation / events）；
- 事件归一化为统一 `AgentEvent`；
- DSH 适配器先实现，但只作为第一个适配器，不在领域层出现 DSH 概念；
- 运行时不可用/能力不支持时结构化报错，平台显式降级并留痕；
- 适配器进程边界/传输另见 ADR-0012。

## Spike 必须验证

1. FakeRuntime + 真实 DSH 适配器跑通同一套端口；
2. 能力不匹配时房间层的行为；
3. 运行时切换（同 agent 换 runtime）是否需要迁移会话；
4. 事件归一化、错误恢复、审批回执；
5. Codex/Pi 适配器能否复用同一契约，不出现 runtime 特判。

## 未决

- 适配器是进程内还是独立进程（ADR-0012）；
- 是否保留多 runtime 同时运行；
- 恢复与能力协商的具体字段；
- DSH 插件之外的其他适配器优先级。
