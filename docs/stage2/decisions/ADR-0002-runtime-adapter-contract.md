# ADR-0002：runtime 适配器契约（提议）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：4 种 runtime + 统一 adapter 契约**；followup/steer/resume/cancel 为契约硬要求（不做 capabilities 声明）
- S2 证据：[`../spikes/S2-adapter-matrix.md`](../spikes/S2-adapter-matrix.md)
- 决策人：boss
- 已定范围：DSH / Codex / Claude Code / Pi（4 种）；最便宜模型冒烟见 [`../spikes/S2-runtime-cheapest-matrix.md`](../spikes/S2-runtime-cheapest-matrix.md)
- 依据：Stage 1 `03-install-and-runtime.md` / `09-agent-behavior.md` / `17-agent-configuration.md`；MVP 运行验证（DSH / Codex / Pi）

## 决策问题

hub 用什么契约接入 runtime；v1 支持哪些 runtime；agent 创建后能否换 runtime。

## 方案对比

### 方案 A（推荐）：统一适配器端口（契约硬要求）

端口按 MVP 已验证原语重新定义（MVP 最终代码里没有现成的 `AgentRuntime/AgentHandle` 实现，不能写"沿用"）：

- `spawn(agent) / resume(sessionId) / send(text, mode=steer|followup) / cancel() / onEvent(status,turn,tool)`
- **契约硬要求**：每个 adapter 必须实现 followup、steer、resume、cancel；不满足即视为不支持该 runtime（不进入 v1）
- 工具面统一走平台 MCP（4 runtime 均挂同一个 HTTP MCP endpoint；DSH 用 profile patch 配置）
- 房间域只依赖端口，不出现 runtime 概念

好处：与产品"任意 agent 可选任意 runtime"一致；换 runtime 不动房间；MVP 已分别验证三种接法。
代价/问题：端口是重新设计；4 种 runtime 都要按契约实现；工具面统一为 MCP 是主要工作量。

### 方案 B（不推荐）：hub 内按 runtime 写分支 / 只做 DSH 单 runtime

- 好处：初期快。
- 问题：差异泄漏进房间域；与产品定义冲突；接第二种 runtime 要改房间层。

## 已确认的产品口径（不可动）

- 平台只有「agent」一层，runtime 是接入层；
- 任意 agent 可选择任意已检测可用的 runtime；不可用时显式报错，不自动降级/重试；
- 投递三模式（排队/插入/打断）+ 降级必须标记，不静默（MVP-ADR-0002）；
- agent 配置变更只影响下一次对话；换 runtime 不改变 boss 看到的产品行为。

## 尚不明确

### 已定（boss，2026-12-07）

**v1 runtime 范围 = 4 种**：DSH / Codex / Claude Code / Pi。
证据基线：DSH 已产品化验证；Codex 真机验证（MCP 工具 / 原生 steer / 审批回执 / 混合房间）；Pi 真机验证 79/79；Claude Code 本次原生 CLI 冒烟通过（haiku）；4 种都已用各自最便宜模型跑通一条真实回合（[S2 矩阵](../spikes/S2-runtime-cheapest-matrix.md)）。
待 S2 验证的是**统一契约**和 4 种 runtime 的接入，不是“要不要支持”。

### 需要 spike（S2）

0. 4 种 runtime 各一个 adapter：DSH（Host 插件 + socket）、Codex（app-server JSON-RPC）、Claude Code（stream-json）、Pi（rpc JSONL）；
1. FakeRuntime + 真实 DSH 插件跑同一套端口；
2. 断线重连 / 恢复；
3. 工具面两种形态（插件内注册 vs MCP）映射到同一契约；
4. Codex / Pi 用已有验证证据做契约映射，不重跑真机；
5. 换 runtime 是否需要迁移会话（产品口径：不热换，换 = 新 agent/新会话）。

## 确认规则

- S2 通过 → 采用统一端口；v1 runtime 范围按你拍板执行。
- S2 不通过（例如无法同时容纳两种工具面）→ 回退"单 runtime 先做 DSH + 最小端口"，多 runtime 推到后续版本。

## 决策

- 已定（boss，2026-12-07）：v1 支持 DSH / Codex / Claude Code / Pi 4 种 runtime；不热换；followup/steer/resume/cancel 为契约硬要求。
- **2026-12-07 修订**：取消 capabilities 声明——4 种 runtime 都必须实现这 4 项，不做运行时能力声明/降级；未来若有 runtime 不满足，不接入 v1，回本 ADR 重议。
- S2 已验证（2026-12-07）：统一 stdio JSONL adapter 契约可包住 4 种原生协议；4 种 runtime 各用最便宜模型跑通真实回合。

### S2 接入矩阵（4 项能力均为契约要求）

| runtime | 驱动 | 结论 |
|---|---|---|
| DSH | Host 插件 + socket（产品路径）；S2 spike 用 headless | 插件路径支持 steer/resume/cancel（MVP 已验证）；S2 headless 只验回合，插件路径 Stage 4 回归 |
| Codex | app-server | followup / steer / resume / cancel 均已实测 |
| Claude Code | stream-json | followup / steer（下一步边界插入）/ resume / cancel 均已实测 |
| Pi | rpc | followup / steer / resume / cancel 均已实测 |

- 待 Stage 4 工程化：adapter 进程生命周期/孤儿回收、工具面（共享 HTTP MCP）、并发与崩溃恢复。

### 审批不在 adapter 契约内（2026-12-07）

- 审批**不在 adapter 契约内**，adapter 不实现 hub↔adapter 审批回执通道；
- v1 机制（2026-12-07 修订，见 D3 v0.2）：审批/知会是 **`room_say` 的房间消息卡**，boss 裁决是 `decision` 消息；没有 approvalId/异步句柄/独立审批工具族；
- adapter 只负责把平台 MCP 配置挂到 runtime（DSH profile patch / Codex `mcp_servers` / Pi MCP / Claude `--mcp-config`）。
