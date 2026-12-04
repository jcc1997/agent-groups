# ADR-v2-003：hub ↔ agent adapter 用 JSON-RPC over stdio

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 上游：Stage 2 架构与选型

## 背景

hub 要驱动不同 runtime，但每个 runtime 的传输不同：DSH 网关是 HTTP + cookie，Codex/Claude Code/Pi 可能是 CLI/API/stdio。需要一条稳定的内部协议，避免 hub 直接绑死每个 runtime 的细节。

## 选项

1. **JSON-RPC 2.0 over stdio**：本地子进程、请求/响应/通知、易调试、跨语言；
2. **HTTP/SSE**：适合远程，但首版本地单机，进程生命周期和端口管理更复杂；
3. **Unix domain socket**：本地性能好，但跨平台（Windows）和调试麻烦；
4. **直接复用各 runtime 原生协议**：会把差异泄漏进房间域。

## 提议决定

选 **JSON-RPC 2.0 over stdio** 作为 hub ↔ agent adapter 的边界协议。

- hub spawn 本地 adapter 进程；
- adapter 为每个 runtime 做翻译；
- DSH adapter 内部可以继续调用 DSH Web 网关（HTTP），但 hub 只看到统一 JSON-RPC；
- 事件用 JSON-RPC notification（turn/start、message、tool、turn/end、error、approval）；
- 取消、恢复、能力声明进协议；
- 消息带 idempotency key，重连可重放。

## 为什么不是直接 HTTP

首版是本地单机，stdio 子进程天然解决“谁负责启动/回收”和端口分配；代价是远程/多机留到未来。DSH 网关仍是 adapter 内部实现细节。

## Spike 必须验证

1. Go hub spawn Node fake adapter，stdio JSON-RPC 握手、事件、取消；
2. 真实 DSH adapter 通过 gateway 完成一个回合 + steer；
3. adapter 崩溃/重启后 hub 的恢复与幂等；
4. backpressure：高频事件下 stdio 不阻塞房间；
5. 版本协商与 capability 不匹配的结构化错误。

## 后果

- 需要维护 adapter SDK / contract；
- 远程 runtime 不是首版范围；
- 每条 runtime 适配器都要实现事件映射。

## 未决

- stdio 上再包 HTTP 是否必要；
- 多机/远程 runtime 的后续协议（HTTP/WS）；
- adapter 的部署形态（内嵌 hub 还是外部可执行）。
