# 24 · agents 领域（agent 生命周期 / 配置 / token / hub 内 runtime 层）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：本领域规则 `internal/domain/agents`；用例 `internal/app/agents.go`、`internal/app/runtime_events.go`；agent 命名 `internal/platform/names/**`；**hub 内 runtime 层** `internal/runtime/**`（manager / supervisor / driverproc / DSH 控制面 / in-process driver / fake）；HTTP `internal/hub/server.go:Handler` + `internal/hub/handlers.go` 的 agents 路由；SQL `internal/infra/sqlite/agents_rooms.go`；MCP `whoami`（`internal/app/tools.go`）；进程模型 = **hub 进程 + agent 进程**（v0.3，无 adapter 进程）；DSH 插件控制面（`plugins/dsh`，只读引用）。
- 相关表：`agents`、`agent_configs`、`agent_config_audits`、`access_tokens`（kind=agent）、`audit_log`；相关文件：`<data>/agents/<id>/{agent.json,work/,dsh-home/|codex-home/|pi-agent/,host.log,host.pid,agent.pid,ready.json,driver.log,adapter-config.json}`、`<data>/hub.sock`。
- 详细进程/重启/恢复过程见 [`flows/37-flow-runtime-lifecycle.md`](../flows/37-flow-runtime-lifecycle.md)。

## 1. 职责与边界

做什么：
- **agent 生命周期**：创建 leader（同时建常驻直聊房、agent token、agent config、审计、自动 git trigger）、启动（spawn runtime 并等 ready）、停止、列表/详情、配置 merge-patch；状态由 domain 状态机约束（`internal/domain/agents/agents.go:CanTransition`）。
- **agent 配置**：`agent_configs.config` JSON + 版本 + 变更审计（before/after）；default 含 `role/runtime/model/roleTemplate/permissions/language`（`agents.DefaultLeaderConfig`），PATCH 为 JSON merge-patch（`agents.MergeConfig`）。2026-12-14 已确认删除 roleTemplate 提示词层（待实现，兼容读取）。
- **提示词 / skill（Skills v2）**：统一 `skills` 仓库（DB v4，boss HTTP CRUD + leader MCP 工具）；agent config 存已选 skill id；app hydrate 后组合六层 `FinalInstructions`，runtime 落盘并注入（DSH `AGENTS.md`、Claude/Pi `--append-system-prompt`、Codex `developerInstructions`）。详见 [flows/38](../flows/38-flow-prompt-skill.md)。
- **agent token**：每 agent 一把 MCP token；DB 只存 SHA-256 哈希（`access_tokens.kind=agent`、`agent_id` 绑定），明文写入 `agents/<id>/agent.json`（0600）供启动时通过 env 注入 runtime（`internal/app/agents.go:writeAgentFile/readAgentToken`）。
- **hub 内 runtime 层**（v0.3 核心）：每 agent 一个 supervisor 管理 runtime 生命周期（spawn/ready/send/cancel/stop/事件归一化/退避重启/session resume/孤儿回收）；DSH 走 hub 内 unix socket 控制面 + `dsh` agent 进程内插件；codex/claude/pi 走 hub 内 driver goroutine（io.Pipe 帧）+ 外部 vendor CLI（agent 进程）；`fake` 为 dev/E2E 的进程内 runtime。
- **状态投影**：runtime 统一事件（ready/turn.started/turn.finished/status/fatal）→ `agents.StatusFromRuntimeEvent` → DB `agents.status`/`session_id` + SSE `agent.status`（`internal/app/runtime_events.go:handleRuntimeEvent`）。

不做什么：
- 不做原生 skill 发现/版本化：skill 来自共享 `skills` 仓库（boss HTTP + leader MCP 管理，app hydrate 后注入）；`customSkills` 仅为旧字段，不再渲染/生效；DSH 插件不注册 systemPrompt/skill（详见 §11）。
- 不做运行中配置热更：PATCH 只改 config/审计，下一回合仍用旧 AgentSpec，下次 spawn 生效。
- 不做 agent 删除/归档 API（`archived` 状态只有状态机定义）。
- 不直接写房间消息/投递（分别见 21 rooms、22 delivery）；不决定验收后需求关闭（34）。
- 不提供通用 shell/文件工具（工具面边界见 35 batch 文档；agent 的 cwd 边界 = `<data>/agents/<id>/work`）。

与其他 domain 的交互：
- rooms：创建 leader 时建 direct 房与成员（`internal/app/agents.go:CreateLeader`）；`whoami` 返回直聊 roomId。
- todos/rooms：验收通过后 `internal/app/rooms.go:decide` → `agents.stopNiuma` 停 leader 名下 niuma（`internal/app/agents.go:stopNiuma`）。
- delivery：`internal/app/delivery.go:deliverBatch` 调 `runtime.Port.Send`；agent 状态到投递的“闸门”**未实现**（见第 9 节）。
- system：`/meta` runtime 检测（`internal/infra/detect`）供创建页选择 runtime；自动 git 记录 `agent.create`（`gitTrigger("onboarding")`）。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据/文件 | 对外接口 |
|---|---|---|---|
| 创建 leader（房/token/config/审计） | `internal/app/agents.go:CreateLeader`；`internal/domain/agents/agents.go:ValidateCreate/MergeConfig` | agents、rooms、room_members、agent_configs、access_tokens、audit_log；`agent.json` | `POST /api/v1/agents`（返回一次性 token + roomId） |
| agent 列表/详情 | `internal/app/agents.go:ListAgents/GetAgentDetail` | agents、agent_configs；`DirectRoomForAgent` 补 roomId | `GET /api/v1/agents`、`GET /api/v1/agents/{id}` |
| 启动 runtime | `internal/app/agents.go:StartAgent` → `runtime.Manager.Spawn` | agents.status=starting→idle、session_id；`agents/<id>/work`、pid/日志 | `POST /api/v1/agents/{id}/start` |
| 停止 runtime | `internal/app/agents.go:StopAgent` → `runtime.Manager.Stop` | agents.status=stopped | `POST /api/v1/agents/{id}/stop` |
| 配置 merge-patch | `internal/app/agents.go:UpdateAgentConfig`、`agents.MergeConfig` | agent_configs（version+1）、agent_config_audits、agents.runtime/model | `PATCH /api/v1/agents/{id}/config` |
| skill 仓库 / 选择 / 校验 | `internal/app/skills.go`；`internal/infra/sqlite/skills.go`；`internal/hub/handlers.go`；`internal/app/tools.go` | `skills` 表（v4）；config.skills | boss HTTP `/api/v1/skills*`；leader MCP `skill_*`；PATCH 校验 |
| 六层提示词组合 | `agents.FinalInstructions` + `internal/app/agent_view.go:buildAgentSpec` | `AgentSpec.SystemPrompt`；`AG_AGENT_SYSTEM_PROMPT/SKILLS` env | 内部（app 组合） |
| 注入与 prompt 产物 | `internal/runtime/prompt.go:syncPromptArtifacts/syncDSHInstructions`；`adapters/{claude,pi,codex}` | `<agentDir>/prompt/{system.md,skills.json,meta.json}`、`dsh-home/AGENTS.md` | 内部（runtime 注入） |
| Skills 编辑 UI | `web/src/components/settings/SkillsRepoSection.vue`、`components/ui/SkillChecklist.vue`、`LeaderConfigPanel.vue`、`CreateWorkerDialog.vue` | skills HTTP + config/worker PATCH | UI |
| 状态机规则 | `internal/domain/agents/agents.go:ValidStatus/CanTransition` | — | — |
| runtime 事件→状态 | `internal/app/runtime_events.go:consumeRuntimeEvents/handleRuntimeEvent` | agents.status/session_id；SSE `agent.status` | `GET /api/v1/events` |
| 统一 runtime 端口 | `internal/runtime/port.go`（Port/AgentSpec/Event/Mode） | — | 内部（app 调 Port） |
| manager：spawn/send/cancel/stop/close | `internal/runtime/manager.go:NewManager/Spawn/Send/Cancel/Stop/Close`；`Manager.SessionID/State` | `agents/<id>/`、`hub.sock` | 内部 |
| supervisor：状态机/重启/session/resume | `internal/runtime/supervisor.go:start/run/runOnce/waitReady/stop/sendDriver/cancelDriver` | 内存 pending/state；pid/log | 内部 |
| 进程内 driver（codex/claude/pi） | `internal/runtime/driverproc.go:runOnceDriver/prepareDriver/handleDriverFrame/shutdownDriver`；`internal/runtime/adapters/adapters.go:NewDriver`；`internal/runtime/adapters/{codex,claude,pi}` | `adapter-config.json`、`driver.log`、`agent.pid`、vendor CLI 自身 session/home | 内部 |
| DSH 控制面（socket/插件） | `internal/runtime/manager.go:startListener/acceptLoop/handleDSHConn/authenticateDSHHello`；`internal/runtime/dsh.go:prepareDSH/runOnceDSH/handleDSHFrame/sendDSH/cancelDSH` | `dsh-home/`、`host.log`、`host.pid`、`ready.json`、`hub.sock`；profile patch | 内部（插件连 socket） |
| fake runtime（E2E/dev） | `internal/runtime/fakeruntime.go:runOnceFake/sendFake` | 无外部进程；sessionId=`fake-<id>` | 内部（`AgentSpec.Runtime=fake`） |
| runtime 事件归一化 | `internal/runtime/supervisor.go:handleRuntimeEvent`（driver/DSH 共用）；`dsh.go:handleDSHFrame` | 内存事件通道 | 内部 |
| 错误模型 | `internal/runtime/errors.go`（D2 §1.4 code + retryable） | — | 映射为 `shared.Error` |
| 孤儿回收 | `internal/runtime/manager.go:cleanupOrphans`（`host.pid`/`agent.pid`/legacy `adapter.pid`） | pid 文件、`ready.json` | 启动时 |
| 优雅退出 | `internal/runtime/manager.go:Close`；`cmd/agent-groups/main.go:runHub` defer `manager.Close` | socket/pid 清理 | SIGTERM |
| runtime 检测（创建页） | `internal/infra/detect/detect.go:Detect` → `internal/app/app.go:Meta` | 无 | `GET /api/v1/meta` |
| MCP 身份 | `internal/app/tools.go:toolWhoami` | agents/room_members | MCP `whoami` |
| agent token 生成/替换 | `internal/platform/token/token.go:Generate/Hash`；`internal/app/agents.go:StartAgent`；`internal/infra/sqlite/agents_rooms.go:ReplaceAgentToken` | access_tokens、`agent.json` | 内部 |
| runtime 层自测 | `internal/runtime/manager_test.go`、`driver_integration_test.go`、`dsh_integration_test.go`；adapters 各包 `*_test.go` | — | `go test` |

## 3. 代码结构

- `internal/domain/agents/agents.go`：纯规则（校验 name/runtime/config JSON、状态合法性与迁移表、runtime 事件→status、JSON merge-patch）。
- `internal/app/agents.go`：用例编排（创建/列表/详情/启动/停止/配置更新/停 niuma）+ agent 文件与 token 管理（`agentFile`）。
- `internal/app/runtime_events.go`：消费 `runtime.Port.Events()`，用 `CanTransition` 把关后落库并发布会话状态；对 `SessionID(string)` 做可选类型断言以持久化 session。
- `internal/runtime/`（约 4.4k 行 + adapters 3.5k 行）：
  - `port.go`：端口与 DTO；`manager.go`：对外 API、per-agent map、events 通道（512 缓冲）、DSH socket server、孤儿清理、`Close` 有序停机；
  - `supervisor.go`：agent 生命周期状态机与 worker 循环（`run()` 退避重启；`runOnce()` 按 runtime 分派 dsh/driver/fake）；pending request↔reply、事件映射；
  - `driverproc.go`：进程内 driver 的 io.Pipe 帧通道、panic/hang 兜底、`agent.pid` 兜底 kill；
  - `dsh.go`：DSH 控制面（hello/ready/deliver/cancel/event/fatal、profile patch 与插件安装、env 注入、host 进程监管）；
  - `adapters/`：codex（app-server JSON-RPC）/claude（stream-json）/pi（rpc）三个 driver + `adapterutil`（帧编解码/ProcessEnv/pid）+ `testutil`（假 CLI 测试工具）；
  - `fakeruntime.go`：进程内确定性 runtime（E2E）；`detect.go`/`manager_internal.go`：runtime 检测与 DSH 二进制/插件定位。
- `internal/hub/server.go`：agents 路由与 auth（boss token）；`handlers.go`：薄 handler 调 app。
- `internal/infra/sqlite/agents_rooms.go`：agents/config/token 的 SQL（含 config 审计）。
- 进程模型：hub 进程内运行 HTTP/SSE/app/domain/store/runtime manager + per-agent driver goroutine；DSH 每 agent 1 个 `dsh --profile ag` agent 进程；codex/claude/pi 每 agent 1 个 vendor agent 进程；**无 adapter 进程**（`port.go` 包注释、`D2 v0.3 §1.1.1`）。

## 4. 数据模型

- `agents`：id、role(leader|niuma)、name、leader_id（niuma 归属）、status（created|starting|idle|running|stalled|stopped|error|archived）、runtime、model、session_id、created_at、updated_at、archived_at。
- `agent_configs`：agent_id(PK/FK)、config(JSON)、version、updated_at；`agent_config_audits`：id、agent_id、changed_by、before、after、created_at。
- `access_tokens`：id、token_hash(UNIQUE)、kind(boss|agent)、agent_id、created_at、revoked_at、rotated_from（agent token 行只存哈希）。
- Go DTO：`shared.Agent`、`shared.AgentDetail`、`shared.CreateAgentInput/Result`；runtime 侧 `runtime.AgentSpec`、`runtime.Event`、`runtime.State`（spawning/ready/running/idle/stopping/stopped/crashed）。
- 文件：`agents/<id>/agent.json`（身份 + 明文 MCP token，0600）；`work/`（runtime cwd）；`dsh-home/`（DSH 隔离 home + profile `ag` + 插件 patch）；`codex-home/`/`pi-agent/`（driver env 指定的隔离 home）；`adapter-config.json`（D2 §4，0600；`Env` 为 `json:"-"` 不落盘）；`host.log`/`driver.log`/`host.pid`/`agent.pid`/`ready.json`。
- DSH profile patch（`internal/runtime/dsh.go:writeDSHProfilePatch`）：manager 管理的 `cordis.patch.yml`，按 spec 写 `agent-default-model`、`llm-pi-ai.providers.<provider>.apiKeyEnv`、平台 MCP client（streamable-http + `Bearer ${AG_AGENT_TOKEN}` 的 `!!js` 引用，不落 token 明文）。

## 5. 对外接口

- Boss HTTP（`internal/hub/server.go:Handler`，均 boss token）：
  - `GET /api/v1/agents` → `{agents:[Agent]}`（leader 带 roomId）；
  - `POST /api/v1/agents` `{name,runtime,model?,config?}` → `{agent,token,roomId}`（token 只返回一次）；
  - `GET /api/v1/agents/{id}` → `{agent,config,roomId}`；
  - `POST /api/v1/agents/{id}/start` → `{agent}`（Spawn 失败返回结构化错误并置 agent=error）；
  - `POST /api/v1/agents/{id}/stop` → `{agent}`（runtime stop 失败仅日志，仍置 stopped）；
  - `PATCH /api/v1/agents/{id}/config`（JSON merge-patch）→ `{agent,config,roomId}`。
- SSE：`agent.status{agent,reason}`（创建/启停/运行时状态变化）。
- MCP：`whoami`（身份/角色/直聊 roomId），无 `worker_*`（第 9 节）。
- 内部端口：`runtime.Port`（Spawn/Send/Cancel/Stop/Events）；manager 扩展 `SessionID/State/Agents/Close/Err/SocketPath`；runtime→agent 进程的 env 契约：`AG_AGENT_ID/AG_AGENT_TOKEN/AG_AGENT_DIR/AG_CWD/AG_PROTOCOL/AG_READY_FILE/AG_PLUGIN_LOG`、可选 `AG_SESSION_ID/AG_MODEL/AG_PROVIDER/DSH_PERMISSION_MODE`、DSH 的 `DSH_HOME/DSH_AGENTS_HOME/AG_HUB_SOCKET`。

## 6. 状态机与不变量

```mermaid
stateDiagram-v2
  [*] --> created: CreateLeader
  created --> starting: start
  starting --> idle: runtime ready
  idle --> running: turn.started
  running --> idle: turn.finished
  idle --> stalled: status(stalled)（当前无写入者）
  running --> stalled: status(stalled)（当前无写入者）
  starting --> error: spawn 失败/fatal
  idle --> error: fatal
  running --> error: fatal
  stopped --> starting: start
  error --> starting: start
  created --> archived / stopped --> archived / error --> archived: （无 API）
```

- DB 侧迁移表：`internal/domain/agents/agents.go:CanTransition`；`created→starting|stopped|archived`、`starting→idle|running|error|stopped`、`idle/running↔stalled` 等；同状态允许。
- runtime supervisor 状态（与 DB 状态不同轴）：`spawning → ready(→idle/running) → stopping → stopped`，崩溃重启用 `spawning`，超限 `crashed` 并 emit `fatal`（`internal/runtime/manager.go:State*`、`supervisor.go:run`）。
- 事件投影：`ready→idle`、`turn.started→running`、`turn.finished→idle`、`fatal→error`、`status{status}` 仅当 status 是合法 agent 状态时生效（`domain/agents:StatusFromRuntimeEvent`；manager 的 `status=restarting/ready/disconnected` 等不会落库）。
- 不变量：
  - 一个 agent 目录一个 runtime 进程组；同一 agent 同时最多一个 active turn（supervisor 单 pending 通道 + 单 writer）；
  - agent token 1:1（DB 哈希 + agent.json 明文一致；start 时缺失会重新生成并覆盖）；
  - `session_id` 只由非空 runtime 事件覆盖，保证 resume 输入稳定；
  - config 每次 PATCH 必 version+1 并写 before/after 审计；
  - 每 agent 的 runtime cwd 固定为 `agents/<id>/work`（工具/命令边界）。
- 启动幂等：`StartAgent` 对 `idle/running` 直接返回；archived 拒绝；其余状态（created/starting/stopped/error）都会走 Spawn；runtime manager 对已 alive 的 supervisor 返回 `waitReady`（`Manager.Spawn`）。

## 7. 相关流程

- 创建/启动主线：[`flows/31-flow-agent-create-start.md`](../flows/31-flow-agent-create-start.md)（E1 setup 创建 leader → 自动 start → idle）。
- 完整 runtime 生命周期（spawn/ready/崩溃重启/孤儿回收/resume/stop/停机）：[`flows/37-flow-runtime-lifecycle.md`](../flows/37-flow-runtime-lifecycle.md)。
- 一轮对话：boss 消息 → delivery → `runtime.Port.Send` → runtime turn → `room_say`：见 32。
- 验收通过停 niuma：34（本域只提供 `stopNiuma`）。
- 启动装配：30（`app.Deps.Runtime=manager`、`cmd` 的 defer `manager.Close`）。

## 8. 测试

- `internal/hub/server_test.go`：
  - `TestCreateLeaderCreatesTokenAndDirectRoom`：创建返回一次性 token、direct 房与成员、token 哈希入库、明文不在 DB/docs；
  - `TestAgentStartStopSpawnsRuntimePort`：start 走 runtime Port（spy 检查 AgentSpec.Cwd=`agents/<id>/work`、MCPURL、TokenEnv、AG_AGENT_TOKEN env、work dir 创建）、状态 idle/stopped、config PATCH 回写 runtime/model。
- `internal/app/tools_test.go:TestAgentStatusFromRuntimeEvents`：fake runtime Port 事件（turn.started/finished）→ DB status idle/running/idle。
- `internal/runtime/manager_test.go`（18 个）：fake runtime、DSH 控制面（socket/hello/ready/deliver/cancel/event/fatal/重连）、真实 Node 假插件跨语言、in-process driver 三 runtime 生命周期、idle steer 拒绝、崩溃退避重启+session 稳定、panic/hang 兜底、孤儿清理+陈旧 socket、无效 spec、Close/事件关闭、Detect。
- `internal/runtime/adapters/{codex,claude,pi}/*_test.go`：驱动契约（ready/send/steer/cancel/stop、resume、缺失二进制、UNSUPPORTED_MODE 等）。
- 环境门控真机测试：`TestRealDSHControlPlaneAndMCP`、`TestRealDriverClaude`、`TestRealDriverCodex`（默认 skip）。
- E2E：`test/e2e/tests/01-setup-and-chat.spec.mjs`（E1 创建 leader 并自动 start）、`09-restart.spec.mjs`（重启后 schema/数据完好；agent 仍存在但未见 resume 断言）。
- Skills v2：`internal/app/skills_test.go`（仓库 CRUD/权限/默认/无继承/删除跳过/热更）、`internal/hub/skills_test.go`（HTTP + MCP tools）、`internal/infra/sqlite/migrations_test.go`（v4 seed + 修复）、`internal/runtime/reload_test.go`（Prompt 重写）、E2E `16-skills.spec.mjs`（API + Settings/Leader UI）。
- 缺口：worker 生命周期、`archived` 无专项测试（`archived` 未使用）；runtime 事件通道丢弃/背压下状态漂移无测试。

## 9. 设计 vs 实现偏差

1. **niuma 管理工具已实现（原偏差关闭，B8）**：`internal/app/team.go` 提供 `worker_spawn/worker_list/worker_stop/worker_config`，niuma 创建后立即启动、团队房间隔离、验收通过统一停止。仍无 agent 删除/归档 API（见 #5）。
2. **提示词/skills 已实现（原偏差关闭，B1–B3）**：`agents.FinalInstructions` 六层组合；skill 正文来自 DB `skills` 仓库（app hydrate），runtime 注入（DSH `AGENTS.md`、Claude/Pi `--append-system-prompt`、Codex `developerInstructions`）。剩余边界是“不做原生 skill 发现/版本化”（D2 as-built 已登记；详见 §11 与 [flows/38](../flows/38-flow-prompt-skill.md)）。
3. **配置继承已实现（原偏差关闭，B1/B3）**：`agents.EffectiveLeader/EffectiveNiuma`（平台默认 → 角色模板 → leader → niuma）+ app 的 `inheritedFlags` 投影；一般字段同字段覆盖；**skills 不参与继承**（leader/niuma 各自选择）。
4. **配置生效时机**：leader 的 config/skills 变更下一次对话生效；niuma 的 `skills` 变更由 app 对运行中 niuma 执行 Stop→Start 热更（保留 session），不需要手动重启；其它 niuma 配置仍下一次 start 生效。
5. **`stalled`/`archived` 事实未使用**：状态机与 DDL 有，但无写入者/无归档 API；`ListAgents` 不隐藏 archived。
6. **READY_TIMEOUT 语义与 D2 §1.2 规则 5 有差异**：Spawn 超时返回 `READY_TIMEOUT` 并 stop supervisor（由 app 置 error），不会在 manager 内部“kill+重试 N 次”；退避重启只发生在 `runOnce` 返回（agent 进程退出/driver 失败）之后（`supervisor.go:run`）。D2 §2 的“READY_TIMEOUT kill+retry；超限 error”目前只对进程退出路径成立。
7. **D2 §2 观测/背压部分未落地**：无 OTel span（runtime.spawn/ready/send/turn/cancel）与 metrics（D5）；events 通道 512 缓冲且**非阻塞丢弃**（`manager.go:emit` 打印 warn），消费慢时 agent 状态可能漂移。
8. **hub 重启后的 agent 状态无 reconciliation**：`app.Start` 只 `RecoverAsyncState`（images/execs），不会把 DB 中残留 idle/running/starting 的 agent 置 stopped/error，也不会自动 resume；agent 的 resume 只在再次 `StartAgent` 时发生（session_id 从 DB 带入 AgentSpec）。孤儿**进程**由 `runtime.Manager.cleanupOrphans` 清理，但 DB 状态需人工/前端重新 start。
9. **delivery 闸门未实现**：D1 §3.4 的 agents→delivery “状态变化→投递闸门”在代码中不存在；`deliverBatch` 只按队列投递，agent 未 ready 时由 `runtime.Send` 返回错误并标 `deliveries.status=failed`（见 22）。
10. **runtime 检测重复实现**：`internal/runtime/detect.go:Detect`（含 PATH+常见安装目录探测）与 `internal/infra/detect`（仅 PATH，30s 缓存）功能重复；hub 只用后者，`runtime.DetectRuntimes` 无调用者（`待核对`是否删除）。
11. **agent token 无法单独轮换**：只有 boss token 轮换（28）；agent token 只在 start 时缺失才重新生成；无 agent token rotate HTTP API（D3 未要求，记录现状）。
12. **DSH 停止方式**：hub→插件无 stop 帧，停 agent 靠 SIGTERM 进程组（`supervisor.go:stop`）；插件侧只做 dispose 清理，D2 §3.1 未定义 stop 帧，行为一致但依赖进程信号。
13. **进程模型已按 v0.3 落地（非偏差）**：无 adapter 子进程/adapter 子命令/AdapterCommand；driver 在 hub 内 goroutine，manager↔driver 走 io.Pipe；每 agent 只有 1 个外部 agent 进程。
14. **Skills v2 已实现（2026-12-12，原 #14–#18 关闭）**：统一 `skills` 仓库（boss HTTP CRUD、leader MCP `skill_list/get/create/update/delete`、审计）；leader 的已选 skills 由人配置且相互独立；niuma 创建/`worker_config` 从共享仓库选择，运行中 niuma 变更走 Stop→Start 热更；删除/停用条目在 hydration 时跳过；创建 leader 默认取 `default_selected`。剩余边界：原生 skill 发现、版本/来源、文件导入（B2/B3）与“热更会重建 runtime 会话”这一实现语义。

## 10. review 关注点 / 风险

- **启动/停止竞态**：`StartAgent` 先置 starting 再 Spawn；若并发 start/stop 或 runtime 事件在 Spawn 返回后乱序到达，`CanTransition` 会把部分事件丢弃（尤其 stopped→idle 不允许），状态需以 start 返回值兜底（`StartAgent` 在 Spawn 成功后强制写 idle）。
- **Stop 永远置 stopped**：`StopAgent` 忽略 `runtime.Stop` 错误并写 stopped；若 stop 实际失败（driver 卡住被兜底 kill），DB 与真实进程可能短暂不一致。
- **event 丢弃**：events 通道非阻塞丢弃；若 SSE/DB 消费慢（如 DB 锁），agent 状态可能与 runtime 真实状态不一致——建议改为有界队列+丢弃计数指标或阻塞短超时。
- **agent.json 明文 token**：0600 + 0700 目录，但 hub 进程被读即泄露；token 无轮换/吊销 API（agent 维度）。
- **配置 PATCH 与运行中 turn 的竞态**：改 runtime/model 不重启，下一回合仍用旧值；若同时点 stop/start，可能出现配置与 AgentSpec 不一致。
- **重启循环**：`RestartMax=5` 后置 crashed+`fatal` 事件 → app 置 error；消息投递侧只看到 send 失败，需要 boss 重新 start；无自动 stalled 标记（`stalled` 未使用）。
- **孤儿清理范围**：只按 `host.pid`/`agent.pid`（及 legacy `adapter.pid`）杀进程；若 pid 被复用可能误杀（README 未记录风险）；socket 陈旧文件有存在性/dial 校验。
- **DSH 首次启动成本**：插件安装/`dsh plugin add` 在 ready 前执行，首次可能数十秒并受 pnpm/网络影响；失败会进入退避重启，最终 error（需要明确的操作指引）。
- **fake runtime 仅 E2E**：`AG_E2E_FAKE_RUNTIME=1` 才在 `/meta` 暴露 fake；生产误设可创建假 agent，需在发布文档中强调（见 30 review 疑点）。

## 11. 提示词与 skill 管理（Skills v2，2026-12-12）

### 11.1 统一 skill 仓库

- 表：`skills(id PK, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)`；`schema_v4.sql`、`LatestVersion=4`；
- seed：fresh DB 到 v4 后从 `agents.BuiltinSkills`/`SkillContent` 写 8 条平台 skill；`platformSkillNames` 给中文 name（平台模型、老板对齐、团队交付、任务执行、Git 工作流、需求设计、团队角色、评审实践），id 保持 slug；默认选中 5 条；对旧数据中 `created_by_kind='platform' AND name=id` 的行做幂等修复，boss 改名不覆盖；
- boss HTTP：`GET /api/v1/skills?q=&includeDisabled=`、`POST /skills`、`GET|PATCH|DELETE /skills/{id}`；slug 正则 `^[a-z0-9]+(-[a-z0-9]+)*$`、name/body 必填、重复 409；PATCH `{slug}` 可重命名 id，事务内同步 agent 配置引用 + `skill.rename` 审计；
- leader MCP：`skill_list`（紧凑：id/name/enabled/defaultSelected，适配 1KB inline 上限）、`skill_get{id}`（全量）、`skill_create`、`skill_update`、`skill_delete`；leader 只能改/删 `created_by_kind=leader && created_by=自己`，niuma 调用 → `TOOL_FORBIDDEN`；工具面 56→61；
- 删除为硬删除，不级联 agent config；audit 写 `skill.create|update|delete`（actor boss/leader id）。

### 11.2 选择、校验与隔离

- 每个 leader 的 `config.skills` 是该 leader 独立的已选集合；由 boss 通过 `PATCH /agents/{id}/config` 配置；仓库共享，但改 A 不影响 B；
- niuma 的 `skills` 由 leader 在 `worker_spawn` 选择、`worker_config` 修改；不继承 leader；
- app 用 `validateSkillSelection` 校验新选择：未知/停用 → `BAD_ARG`；PATCH 只在请求包含 `skills` 时校验，避免旧 stale id 阻塞其它字段；
- `effectiveConfigFor` 调 `hydrateEffectiveSkills`：按 id 从仓库取 name/body，跳过删除/停用项；`EffectiveNiuma` 只继承 leader 的非 skill 字段；
- 新建 leader 未显式传 skills → 取 `default_selected=1 AND enabled=1`；创建 niuma 未传 → 空集（leader 显式选择）。

### 11.3 编辑通道、生效与热更

- UI：设置 → Skills 仓库（列表/搜索/详情、Markdown 编辑/预览、启用/默认/删除）；Leader 配置 → Skills（共享仓库 checkbox，仅保存 `skills`）；创建 leader/niuma 从仓库选择；niuma 配置可改 skills；
- `PATCH /agents/{id}/config` 与 `worker_config` 的响应带 `hotReloaded`/`warning`；
- niuma skills 变更且状态为 idle/running/starting/stalled：app 执行 Stop→Start（保留 session），runtime 在 `supervisor.start` 用新 `AgentSpec` 重写 `prompt/{system.md,skills.json,meta.json}`（所有 runtime 含 fake）；失败返回 warning，配置已保存；
- leader 的 skills 变更不热更，下一次对话/下次启动使用新配置。

### 11.4 六层提示词

`agents.FinalInstructions` 当前顺序（重构前）：平台底稿 → 角色模板 → 个人说明 → skills 块 → 角色 guidance → 硬规则。2026-12-14 已确认目标 4 层 + 硬规则，见 `stage4/remediation/prompt-skill-refactor.md`。skills 块由 hydrated `Skill.Title`（仓库 name）和 `Content`（Markdown body）组成；不再渲染 `customSkills`。

### 11.5 边界与风险

- 原生 skill 发现、版本/来源、文件导入不做（B2/B3 仍待确认）；
- 热更是 app 层 Stop→Start，会重建 runtime 会话（保留 session id），不是进程内 prompt patch；文档/UI 不称“无重启”；
- 删除/停用只影响 prompt 解析，不清理 agent config 中的 stale id（UI 标“将跳过”）；
- `skill_list` 为 1KB 上限只给摘要，读正文需 `skill_get`；
- seed 名称修复只针对平台行，避免覆盖 boss 改名。

## 12. Agent slug / 展示名（2026-12-12）

- `agents.id` 就是 slug（如 `brave-otter`），全局唯一、不可变；用于 URL/API/文件目录/FK；
- `agents.name` 是展示名（如 `Brave Otter`），可 PATCH 修改；
- 生成器：MVP `mvp/platform/names.ts` + compadre v4.0.0 词表移植到 Go `internal/platform/names`（MIT notice）；创建 leader/niuma 时若 name 为空，生成 slug 并派生 title-case 展示名；
- `CreateLeader`/`CreateNiuma` 不再使用 `id.New("ag")`；旧 `ag_...` 测试数据已清空，不做迁移；
- 前端删除硬编码 `NAMES`，创建表单名字可留空；URL `?leader=<slug>`、配置/团队 API 全部用 `agent.id`。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- **AgentSpec 增补**（`internal/runtime/port.go`，Port 不变）：`Role/LeaderID/RoleTemplate/ProjectID/MaxNiuma/WorktreePath/Branch/SystemPrompt/Skills[]/Guidance/TurnTimeoutMs/FollowupQueueMax`；env fallback 键（`AG_AGENT_*`）供 app 尚未接线时使用。
- **提示词注入**（`internal/runtime/prompt.go`）：app 组合的 `SystemPrompt`+skills 写入 `<agentDir>/prompt/{system.md,skills.json,meta.json}`（0600）并按 runtime 注入：DSH per-agent `AGENTS.md`（marker-owned、resume 幂等）、Claude/Pi `--append-system-prompt`、Codex thread/resume `developerInstructions`；prompt 不写入 adapter-config.json。
- **worktree cwd**：`WorktreePath` 必须存在（否则 INVALID_ARGUMENT），runtime 不创建/clone；driver 以 worktree 为 cwd；`Branch` 传入。
- **可靠性**：`Manager.SendWithRequestID` + supervisor 有界 requestId 去重（last 256，重发不产生第二回合）；DSH 断线投递队列（bounded，超限 BUSY，重连 grace 后 DELIVER_TIMEOUT+stalled）；DSH 版本 minor pin（不兼容 fail-fast `RUNTIME_VERSION_UNSUPPORTED`）；runtimeVersion 记录并随事件上报。
- **观测**：`runtime.send` span hook（`ManagerDeps.Tracer` 由 hub 注入 OTel）；帧/事件携带 traceparent；driver/DSH 日志路径 `logs/adapter-<id>.log` / `logs/dsh-<id>.log`。
- **真机**（[`real-smoke.md`](../../remediation/real-smoke.md)）：Claude/Codex 真实回合 PASS（需 Claude MCP allowlist、Codex `default_tools_approval_mode=approve`）；DSH 真机需 model/provider + provider key（缺省 start 返回 RUNTIME_CONFIG_REQUIRED）；Pi 无 CLI/凭据（外部阻塞）。
- **提示词/skill 文档补齐（2026-12-11）**：修正本篇“未实现提示词/skills”的旧结论（B1–B3 已落地）；新增 §11 与 [flows/38](../flows/38-flow-prompt-skill.md)；补 `internal/domain/agents/config_test.go`。
- **Skills v2（2026-12-12）**：DB v4 `skills` 表 + 8 条中文 name seed；boss HTTP 仓库 CRUD + 5 个 leader MCP 工具（工具面 61）；leader/niuma skills 无继承、各自选择；创建 leader 默认 `default_selected`、niuma 由 leader `worker_spawn` 选；删除/停用 hydration 跳过；
- **热更**：运行中 niuma 的 skills PATCH/`worker_config` 触发 Stop→Start（保留 session），prompt artifacts 在 `supervisor.start` 同步重写；失败返回 warning；leader 不热更；
- **前端**：设置 → Skills 仓库（列表/搜索/Markdown 编辑/预览/启用/默认/删除）、Leader 配置 checkbox、创建 leader/niuma 选择、niuma 配置 + 热更提示；E2E 新增 `16-skills` 两个用例；
- **测试**：app/hub/sqlite/domain/runtime 单测 + `make check` + E2E 19/19；详见 [D3 §11.8](../../../stage3/D3-tools-api-contracts.md)、[D4 §7.7](../../../stage3/D4-storage-autogit.md)、[D2 §12](../../../stage3/D2-runtime-adapters.md)、[D6 §13/§14](../../../stage3/D6-testing-ci-frontend.md)。
- **Agent 命名（2026-12-12）**：`agents.id=slug`、`agents.name=展示名`；MVP compadre 词表移植 + 生成器；前端留空自动生成；E2E `17-agent-names`。
