# ADR-0003：hub ↔ agent adapter 传输（未决）

- 日期：2026-12-04 · 状态：未决（待 spike）
- 上游：Stage 2 架构与选型

## 需要你拍板

**hub 与 adapter 用哪种本地传输？**

- unix socket + JSONL 帧（MVP 已实现，DSH 插件要求）；
- stdio + JSON-RPC（更适合独立 adapter 子进程）；
- HTTP/SSE（更适合远程，但首版增加端口/鉴权复杂度）。

建议：首版沿用 unix socket + JSONL；为后续 adapter 预留协议版本，不要同时维护两套。

## 参考

MVP 验证证据见 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)；本 ADR 只记录 Stage 2 决策，不复述 MVP 实现。

## 选项

1. **Unix socket + JSONL 自定义帧（MVP 实证）**
   - hub 监听 socket，插件/agent 连接；帧类型 hello/ready/deliver/tool_call/event；
   - 适合本地单机、进程隔离清晰；
   - 自定义契约需要版本化和兼容测试。
2. **stdio + JSON-RPC 2.0**
   - 子进程 stdin/stdout 请求响应，易调试；
   - 适合 adapter 子进程模型，但 DSH 插件本身是 Host 内插件，不能直接 stdio 到 hub。
3. **HTTP / SSE**
   - 适合远程/多机，但首版本地单机增加端口、鉴权和生命周期复杂度。
4. **各 runtime 原生协议直连**
   - 会把差异泄漏进房间域，不选。

## 暂定原则（不是决定）

- 协议边界必须稳定、可版本协商；
- 房间域不直接依赖 runtime 协议；
- 消息/事件要有幂等键；
- 取消、恢复、能力声明必须在协议内表达；
- 远程/多机不属于首版。

## Spike 必须验证

1. 在新 hub 中复刻 unix socket JSONL 通道（DSH 插件）；
2. 对比 stdio JSON-RPC 的 adapter 模型（Codex/Pi 等）；
3. 断线重连、半包、背压、重复投递、版本不匹配；
4. 插件运行在独立 Host 时的 socket 生命周期与孤儿回收。

## 未决

- 是否沿用 unix socket JSONL；
- 是否为非 DSH runtime 增加 stdio JSON-RPC adapter；
- 协议版本与兼容策略；
- 远程/多机后续方案。
