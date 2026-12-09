# ADR-0003：hub ↔ runtime 传输（提议）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：分层传输**；**2026-12-09 修订：进程边界**——只有 hub 进程 + agent 进程两类，取消 adapter 子进程（见文末修订）
- S2 证据：[`../spikes/S2-adapter-matrix.md`](../spikes/S2-adapter-matrix.md)
- 决策人：boss
- 依据：MVP `platform/runtime-client.ts`（unix socket JSONL 实证）；Codex / Pi 真机验证（原生协议）

## 决策问题

hub 与 adapter/runtime 之间用什么传输；协议边界怎么定。

## 方案对比

### 方案 A（推荐）：分层传输

- hub ↔ DSH Host 插件：沿用 unix socket + JSONL 自定义帧（hello/ready/deliver/tool_call/event），MVP 已验证；
- 其他 runtime：由 adapter 进程驱动其原生协议（Codex app-server JSON-RPC / Pi rpc JSONL），hub 不直连；
- 帧带协议版本，不匹配给结构化错误；房间域不依赖 runtime 协议。

好处：复用已验证通道；DSH 插件不改；其他 runtime 用原生协议最省。
代价/问题：多套协议并存要维护；版本 / 幂等 / 重连语义要定义。

### 方案 B：统一 stdio JSON-RPC（或统一 HTTP + SSE）

- 好处：一种协议、易调试。
- 问题：DSH 插件是 Host 内插件，不能 stdio 到 hub；HTTP 增加端口 / 鉴权复杂度；与 MVP 实证不符。远程 / 多机首版不做。

## 已确认口径

- 本地单机；远程 / 多机不做；
- 取消、恢复、能力声明必须在协议内；
- 消息 / 事件要有幂等键；断线重连、半包、重复投递要有确定行为。

## 尚不明确 / 需要 spike（S2）

1. 在新 hub 中复刻 unix socket JSONL 通道（DSH 插件）；
2. 断线重连、半包、背压、重复投递、版本不匹配；
3. adapter 进程模型：stdio JSON-RPC vs 原生协议；谁拉起、孤儿回收；
4. 协议版本字段与兼容策略。

## 确认规则

- S2 通过 → 采用分层传输；
- 若分层被证明不可维护 → 统一 stdio JSON-RPC adapter 层（DSH 仍走插件）。

## 决策

- S2（2026-12-07）已验证分层传输：hub ↔ adapter 走 stdio JSONL；adapter ↔ 各 runtime 用原生协议（DSH headless、Codex app-server、Claude stream-json、Pi rpc）。4 种 runtime 均跑通真实回合。
- 已定；DSH 生产路径仍应回到 Host 插件 + unix socket（MVP 已验证，Stage 3 接）。

### 进程边界修订（2026-12-09，boss review）

**原记录的缺口**：上面的决策比较的是"传输协议"（分层传输 vs 统一 stdio JSON-RPC），但把"adapter 是一个独立进程"当成了前置假设，没有把**进程边界**作为决策单独披露方案与取舍（S2 待查项 3 只提了一句"adapter 进程模型：谁拉起、孤儿回收"）。这是 Stage 3 技术方案的披露缺口。

**修订结论**

- **命名统一**：只有两类进程——**hub 进程**（本平台）与 **agent 进程**（runtime 本体：dsh Host / codex app-server / claude / pi）。没有第三种进程。
- **adapter 层保留，但不再是进程**：磨平 4 家差异的 driver 代码在 hub 进程内实现（库 + 每 agent 一个 goroutine）：
  - DSH：hub 内控制面（unix socket server）+ dsh（agent 进程）内的 Node 插件，协议不变；
  - codex / claude / pi：hub 内 driver goroutine 直接 spawn/驱动各自的 agent 进程，用原生协议；**取消 adapter 子进程与 `agent-groups adapter` 子命令**；
  - manager ↔ driver 的统一帧协议保留（进程内 `io.Pipe`），保证可测试与统一事件模型。
- **理由**：原方案每 agent 多一个 Go 进程（~15–20MB，非 DSH agent 的进程数近翻倍），换来的故障隔离对"本地单用户、个位数 agent"价值低；driver 是纯 Go 库代码，可用 recover + 单回合超时 + 有界帧读取 + kill agent 进程兜底。
- **风险与回退**：driver 无进程隔离，其 bug/泄漏会影响 hub；若未来 agent 数量明显变大（如 >10）或需要按 runtime 独立升级/资源隔离，回退到"每 agent 一个 adapter 进程"——driver 已是库代码，加进程壳即可，帧协议与 supervisor 语义不变。
- **落点**：D2 v0.3 §1.1/§1.1.1/§1.2、D1 §5.1 进程树、D7 §2 系统组成。
