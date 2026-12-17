# Runtime 接入标准（2026-12-17，boss 确认）

**适用范围**：所有现有与未来接入 Agent Groups 的 runtime（当前 Claude / Codex / Pi / DSH / OpenCode，以及以后新增的 runtime）。
**规矩**：runtime 一律按 **per-agent 常驻 driver** 接入；**不接受每 turn spawn 一次 one-shot CLI**，也不保留 one-shot fallback 路径（2026-12-17 boss 明确：OpenCode 直接删掉 `opencode run` 路径，只接受 persistent）。

## 必须满足

1. **长驻，不是每轮起进程**
   - 一个 agent 的 driver 维护**一个长驻 agent 进程**（或等价的常驻 server 连接），跨多轮复用。
   - 对照：Claude = `claude -p --input-format stream-json --output-format stream-json`；Codex = `codex app-server` JSON-RPC；Pi = `pi --mode rpc`；DSH = 长驻 Host / plugin unix socket。
2. **会话连续**
   - 同一 agent 多轮保持同一 session；stop→start / idle sleep→wake 能恢复同一 session（不能支持时要在能力里明确写，不静默）。
3. **统一的事件与流式**
   - driver 把 runtime 的事件映射到统一帧：turn start/end、文本/流式、工具调用/结束、错误/超时、cancel 结果。
   - 支持 followup 队列；支持 steer 的 runtime 要真实 steer（见 Claude/Codex），不支持要显式标记 degraded（不能无声降级成下一轮）。
   - 取消/超时要能杀掉或终止当前 turn，且不破坏后续 turn 的复用。
4. **Prompt / 上下文注入**
   - 平台组装好的 system prompt / instructions 必须注入（Claude/Codex/Pi/OpenCode 的 instructions 文件或等价方式）；skill 折叠逻辑与平台一致。
5. **MCP 与工具**
   - 平台 MCP endpoint 以 remote/MCP 配置接入，工具可被模型直接调用（不是靠 shell/curl 绕）。
   - Agent token / provider key **只走进程 env 或 0600 文件**；config、日志、manifest、截图与仓库里不得出现字面量。
6. **隔离与权限**
   - per-agent workspace、HOME/XDG、config 隔离；不读用户全局 auth/config（如需凭据，显式从受控环境注入）。
   - 权限不能无脑 `--auto` 全开；至少按平台权限模式收紧、限制 workspace 外读和敏感文件（hub.log、hub-data、env token 等）。安全边界要可验证。
7. **生命周期与故障**
   - 单 agent 同时只跑一个 turn（队列上限明确）；超时、崩溃、重启、resume 都有路径；停止时清理进程树，无孤儿。
8. **模型与成本**
   - model/provider 选择明确；空 model 不得静默 fallback 到付费模型；错误要可读（quota/auth/no-route/timeout 分开记）。
   - 尽量回传 token/cost；评测 manifest 记录实际 runtime/model/effort/凭据来源（不含 key）。
9. **接入面完整**
   - runtime enum / registry / detect / manager / Node capability / UI / docs / tests 一并接上；Node 有 CLI 才上报该 runtime。
10. **测试与证据**
    - fake long-lived CLI/server 单测：多轮同 session、cancel、timeout、重启、权限/隔离、MCP 配置。
    - 1 次真实 smoke：同 hub+node、2 个 turn 同 session、whoami / room_say、系统提示 marker、stop→start 恢复、事件/工具/Turn record；记录第二 turn 不冷启动的延迟。
    - 轻量接入测试即可，不拿大矩阵评测当接入测试。

## 当前状态（2026-12-17）

| Runtime | 进程模型 | 合规 |
|---|---|---|
| Claude | 长驻 `claude -p … stream-json` | ✅ |
| Codex | 长驻 `codex app-server` JSON-RPC | ✅ |
| Pi | 长驻 `pi --mode rpc` | ✅ |
| DSH | 长驻 Host + plugin socket | ✅ |
| **OpenCode** | **per-agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（v2 HTTP API + SSE）；`opencode run` one-shot 路径已删除，不保留 fallback（M10，`c8fbab9`）** | ✅ **已符合常驻标准（M10 收口，2026-12-17）** |

**OpenCode 整改结果（M10 已完成，2026-12-17）**：按上述要求改为 per-agent 常驻 driver（`opencode serve --stdio` v2 HTTP API + SSE；spike 见 [stage5/opencode-persistent-spike.md](stage5/opencode-persistent-spike.md)）；**`opencode run` one-shot 路径已删除，不保留 fallback**。真实 2-turn smoke 通过（同 session / 同常驻 server、MCP 工具、instructions marker、stop→start 恢复；证据与边界见 [stage5/m10-closeout.md](stage5/m10-closeout.md)），M10 收口条件已满足；现有 one-shot 评测数据仍只作 provisional，不作正式结论。

## 为什么（教训）

OpenCode one-shot 版暴露：每轮冷启动（PONG ~14s、真实任务 80s+、t1 240s 超时）；无法 steer；session 首轮假 quota；`--auto` 让模型能读 hub.log/env token；模型未直接看到 platform MCP 工具时转 shell/curl；token/cost 观测不全。以上都是常驻 driver 应当避免/控制的事项。

M10 常驻 driver 的对应处理：同一 agent 复用常驻 server 与 session（不再每轮冷启动）；steer 走 v2 中途注入；`--auto` 替换为显式 permission ruleset + `permission.asked` 审批（`workspace-write` 默认拒绝 bash/shell）；平台 MCP 直连挂载；空 model 仍默认免费模型。真实 mid-turn steer/cancel、`permission.asked`、敏感文件读取尚未真机实测（fake server 单测覆盖），见 [stage5/m10-closeout.md](stage5/m10-closeout.md)。

## 相关

- [runtime.md](runtime.md)（5 个 runtime 当前矩阵与 OpenCode 现状）
- [stage5/m10-closeout.md](stage5/m10-closeout.md)（M10 收口记录：OpenCode 常驻整改完成判定、smoke 证据与边界）
- [stage5/opencode-persistent-spike.md](stage5/opencode-persistent-spike.md)（常驻 spike 记录，内部）
- [stage5/opencode-runtime.md](stage5/opencode-runtime.md)（M8 接入记录与已知限制，历史）
- [README.md](../README.md)「当前状态与已知限制」、[ROADMAP.md](../ROADMAP.md) 决策日志
