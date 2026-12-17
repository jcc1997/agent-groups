# M10 收口记录：OpenCode 常驻整改（2026-12-17）

- 状态：**M10 已完成（工程侧收口）**；OpenCode 已由 one-shot `opencode run` 改为 per-agent 常驻 driver，并通过真实 2-turn smoke。
- 收口条件：**常驻 adapter 通过 2-turn smoke**（同一常驻 server / 同一 session 连续两轮 + stop→start 恢复，MCP 工具与 instructions marker 生效、process 清理干净）——**已满足**。
- 范围：OpenCode 常驻整改（task-121，commit `c8fbab9`）。M10 首轮 prompt/skill pilot（`frame-v0-pilot-subq`）已在整改前 one-shot adapter 上收尾，裁决 `inconclusive` 且 boss 已决定暂停深度测评（见 [report.md](evals/frame-v0-pilot-subq/report.md)）；该 provisional 结果不阻塞本收口，也不作正式结论。
- 标准与决策：2026-12-17 boss 明确**只接受 per-agent 常驻 driver；直接删除 `opencode run` one-shot 路径，不保留 fallback**；标准见 [runtime-integration-standard.md](../runtime-integration-standard.md)。
- 关联：[opencode-runtime.md](opencode-runtime.md)（M8 历史记录）、[opencode-persistent-spike.md](opencode-persistent-spike.md)（整改前 spike）、[runtime.md](../runtime.md)、[test/spike/opencode-persistent/README.md](../../test/spike/opencode-persistent/README.md)。

## 1. 交付

- **Commit**：`c8fbab9`（`feat(opencode): replace one-shot run with persistent serve --stdio driver`）。
- **Adapter 行为**（`internal/runtime/adapters/opencode`）：
  - 每 agent 长驻一个 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（OpenCode v2 HTTP API + SSE）；从 stdout 首行取 loopback URL，HTTP Basic `opencode:<随机 OPENCODE_PASSWORD>`；stdin 关闭即退出；每 agent 随机端口，避免多 agent 端口冲突。
  - 同一 agent 跨 turn 复用同一 server 与同一 session；`stop → start` 以持久化的 session id 调 `POST /api/session` 恢复同 session。
  - **`opencode run` 路径已从 adapter 删除，不保留 fallback**；启动 argv 无 `--auto`、无 `opencode run`。
  - Prompt/instructions：平台最终 `SystemPrompt` 写入 `<agentDir>/opencode/instructions.md`（0600），经隔离 config 的 `instructions` 注入；平台 MCP 以 remote MCP `platform` 挂载（`protocol:"legacy"`、`codemode:false`），鉴权引用 `{env:AG_AGENT_TOKEN}`，config 无 token 字面量。
  - 隔离：每 agent 私有 `opencode-home`（HOME/XDG）+ `opencode/opencode.json`；`OPENCODE_DISABLE_PROJECT_CONFIG=1`、`PWD=agentDir`；不读写用户全局 `~/.config/opencode` / `auth.json`；provider 凭据只经子进程 env。
  - 权限：不再使用 `--auto`；`POST /api/session` 携带显式 permission ruleset，`permission.asked` 由 driver 自动应答（`permissionDecision`）。
    - 默认 `workspace-write`：允许平台 MCP 工具、workspace 内读写与 webfetch/网络读；拒绝敏感读取（`hub.log`、`hub-data`、`~/.agent-groups`、`auth.json`、`opencode.db`、`.ssh`、`id_rsa`、`id_ed25519`、`.env`）与 workspace 外读/写；**拒绝 bash/shell**（OpenCode v2 bash 无 OS sandbox，server env 含 MCP token）。
    - `read-only`：拒绝 edit/write/patch/bash/shell/delete 等变更操作（平台 MCP 仍可用）。
    - `danger-full-access`：显式 opt-in，批准通常操作；敏感读取 deny 仍生效。
  - 队列/steer/cancel/timeout：同一 agent 同时只跑一个 turn；进行中 send 入队；进行中 steer 走 `delivery:"steer"` 真实中途注入；idle steer 显式标记 `degraded=true` 并降级为 followup；cancel → `POST /interrupt`；超时、provider 错误映射、server crash（报 `RUNTIME_EXIT` 并由 supervisor 重启）与 session resume 均有路径。
  - 空 model 默认免费模型 `opencode/deepseek-v4.1-flash-free`，不静默回退到付费模型。
- **单测**（fake 常驻 server，`go test ./internal/runtime/adapters/opencode/`）覆盖：
  - 常驻多轮同 server/同 session、事件与 usage、argv/env 隔离、permission ruleset 下发与无 `--auto`；
  - 队列 + 中途 steer（idle steer 标记 degraded）、cancel → interrupt → 同 server/session 恢复；
  - turn timeout 可恢复、provider 错误映射（quota/auth/rate/free-limit/model-not-found 等）、server crash 致命退出、stop→start session resume；
  - `permission.asked` 策略与 `buildPermissionRules` / `permissionDecision`（MCP 允许、敏感读取拒绝、workspace 外拒绝、workspace-write 拒绝 shell、read-only 拒绝变更、danger-full-access 显式放行）；
  - `instructions`/MCP config 渲染与凭据脱敏（无 token 字面量、文件 0600/目录 0700、缺失 binary、无效 send）。
- **门禁**：`make check` 通过（gofmt / go vet / 单元测试 / 前端 typecheck）。

## 2. 真实 2-turn smoke 证据摘要

证据：[real-smoke-evidence.json](../../test/spike/opencode-persistent/real-smoke-evidence.json)（2026-12-17，`ok: true`；原始 run 根目录 `/tmp/ag-opencode-persistent-final/run-MXRI1E2Z`）；驱动与复跑方法见 [test/spike/opencode-persistent/README.md](../../test/spike/opencode-persistent/README.md)。

环境：macOS arm64，真实 hub + 自动 local node + 真实 OpenCode **v2.6.0**（`/opt/homebrew/bin/opencode`），模型 `opencode-go/subq-savant-1.4-free`（free via Go，凭据经 env 注入）。

| 项 | 实测结果 |
|---|---|
| turn 1 | `whoami` + `room_say` 两个平台 MCP 工具均 `ok`；回复含 agentId、系统提示口令与 turn marker；**12574ms**；session `ses_d7c27cd40ffe5u13F0qdWGsfBw` |
| stop → start | stop 后 server 进程无残留；重启后新 server 进程以持久 session id 恢复**同一 session**（`sameSession: true`） |
| turn 2 | 回忆 turn 1 唯一 marker 并再次 `room_say` 成功；**7778ms**；仍为同一 session |
| 常驻进程 | 运行期间始终 1 个 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（turn1 前后同 pid；stop 后 `servers: []` 且 `runs: []`；重启后新 pid）；**无 `opencode run` 进程** |
| argv | 含 `serve --stdio`、`--port 0`、`--hostname 127.0.0.1`；**无 `--auto`** |
| 注入 | `prompt/system.md` 与 `opencode/instructions.md` 均含系统提示 marker（`systemPrompt.containsSysMarker=true`、`instructionsContainSysMarker=true`）；`opencode.json` 0600、MCP 用 `{env:AG_AGENT_TOKEN}`、无 token 字面量 |
| 权限 ruleset | 真实 session 持久化的 ruleset 共 **20 条 = 4 allow + 8 ask + 8 deny**：allow 为 `*/*`、`platform_*`、`mcp__platform__*`、`platform.*`；ask 为 `.env`/`.env.*` 读取、edit/write/patch/bash/shell/webfetch；deny 为 hub.log、hub-data、`.agent-groups`、auth.json、opencode.db、`.ssh/*`、id_rsa、id_ed25519 的读取 |

## 3. 已知边界与未真机验证项

- **未真机实测**（由 fake server 单测/策略单测覆盖）：真实 mid-turn steer、真实 mid-turn cancel、真实 `permission.asked` 往返、真实敏感文件读取被拒。真实 smoke 只跑 2 个正常 turn（`whoami`/`room_say`）。
- **权限边界**：`workspace-write` 默认拒绝 bash/shell（OpenCode v2 bash 无 OS sandbox）；需要 shell 必须显式 `danger-full-access`（敏感读取 deny 仍保留）。`read-only` 拒绝变更。
- **SSE**：idle 期间 SSE 断线后按 300ms 退避重连 `/api/event`，**不重放已错过的事件**（无 Last-Event-ID/断点续传）。
- **版本**：OpenCode **v2.6.0**；M8 文档的 v2.0.32 行为与限制不适用于当前常驻实现。
- **空 model**：默认免费 `opencode/deepseek-v4.1-flash-free`；免费模型可用性随 OpenCode 上架/地区变化；不自动切换模型。
- **本地 API 明文回显**：OpenCode v2 `GET /api/config` 会解析 env 并以明文回显（含 MCP token / provider key 等）。因此本地 API URL 与随机 password 只在 driver 内使用，不暴露给模型、hub UI 或日志；该注意事项同样适用于任何未来代理/调试端点。
- **真实 smoke 范围**：单机 hub + 自动 local node + 本机 OpenCode；未做远程 Linux 节点/跨机真实模型 smoke。
- **评测**：M10 首轮 pilot 在整改前 one-shot adapter 上进行，`inconclusive` 且已暂停；不构成常驻 adapter 上的 prompt/skill 结论。如需复验，按标准另开预注册版本（见 [report.md](evals/frame-v0-pilot-subq/report.md)）。

## 4. 完成判定

- **收口条件已满足**：真实 2-turn smoke `ok: true`——同一常驻 server/session 跨两轮复用、`whoami`/`room_say` 可用、系统提示与 instructions marker 生效、stop→start 恢复同 session、单常驻进程、stop 后无残留、无 `opencode run`、无 `--auto`。
- **对照 [runtime-integration-standard.md](../runtime-integration-standard.md) 的 10 条**：长驻进程、会话连续、流式事件/队列/steer/cancel 路径、prompt/instructions 注入、MCP 直连与凭据只走 env、隔离与权限收紧、生命周期与进程清理、空 model 免费默认、接入面与单测、真实 2-turn smoke 均有落地与证据；其中真实 mid-turn steer/cancel、`permission.asked`、敏感读取仅单测覆盖，列为已知边界，不阻塞 M10 收口。
- **结论**：M10 工程侧完成；OpenCode 自 `c8fbab9` 起为**已符合常驻标准的正式 runtime**，`opencode run` one-shot 路径已删除且无 fallback。历史 one-shot 接入与评测只作 M8/整改前历史记录。
- 后续（不阻塞收口）：如需把上述未真机验证项升级为真机验收，可在常驻 adapter 上补真实 steer/cancel/permission 冒烟；prompt/skill 若需复验，按 `frame-v0` 方法另开预注册版本。
