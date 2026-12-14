# 31 Flow：创建并启动第一个 agent

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 入口：`POST /api/v1/agents` → `POST /api/v1/agents/{id}/start`（前端 `/setup` 一次调用两者）
- 结果：DB 有 agent + 直聊房间 + agent token；runtime manager spawn 对应 agent 进程并 ready；UI 进入直聊

## 1. 触发

前端 `SetupPage` → `agents.createLeader`（`web/src/api/agents.ts`）→ boss API；成功后 `agents.start`。

## 2. 时序图

```mermaid
sequenceDiagram
  participant UI as Web SetupPage
  participant H as hub.Server
  participant APP as app.App
  participant DB as sqlite.Store
  participant RT as runtime.Manager
  participant AG as agent 进程
  UI->>H: POST /api/v1/agents {name?,runtime,model?}
  H->>APP: CreateLeader
  APP->>DB: WithTx(CreateAgent, CreateRoom+members, ReplaceAgentToken, InsertAudit)
  APP->>APP: writeAgentFile(agent.json, raw token, 0600)
  APP-->>H: {agent, token(仅此一次), roomId}
  H-->>UI: 200 + publish agent.status(created) + gitTrigger(onboarding)
  UI->>H: POST /api/v1/agents/{id}/start
  H->>APP: StartAgent
  APP->>DB: UpdateAgentStatus(starting)
  APP->>RT: Spawn(AgentSpec{runtime,model,provider,cwd,MCPURL,token env,sessionId,...})
  RT->>AG: spawn agent 进程（DSH Host / codex / claude / pi）
  AG-->>RT: ready(sessionId)（经 driver/DSH 控制面）
  RT-->>APP: Spawn 返回（ready）
  APP->>DB: UpdateAgentStatus(idle, sessionId)
  APP-->>H: publish agent.status(started)
  H-->>UI: 200 {agent}
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 创建入口 | `hub.handleCreateAgent` → `app.CreateLeader` | 参数校验 `agents.ValidateCreate`（name 可空）；生成 slug id（`brave-otter`），空 name 派生展示名（`Brave Otter`）；默认 config merge |
| 事务写 | `app.CreateLeader` → `store.WithTx`（`CreateAgent`/`CreateRoom`+members/`ReplaceAgentToken`/`InsertAudit`） | agent、直聊房间（boss+leader 成员）、token 哈希、审计在同一事务 |
| token 文件 | `app.writeAgentFile` → `<data>/agents/<id>/agent.json`（0600） | 明文 token 供后续启动注入；自动 git 的 `agents/` 被 ignore |
| 响应/事件 | `CreateLeader` → `publish("agent.status")` + `gitTrigger("onboarding")` | 返回 `token`（唯一一次）与 `roomId` |
| 启动入口 | `hub.handleStartAgent` → `app.StartAgent` | 已 idle/running 直接返回（幂等） |
| 准备 | `StartAgent` → `os.MkdirAll(workDir)`、`readAgentToken`（缺失则重建）、`UpdateAgentStatus(starting)` | `AgentSpec` 来自 agent 行 + `agent_configs`（permissionMode/provider）+ mcpURL + env token |
| spawn | `StartAgent` → `runtime.Manager.Spawn`（`internal/runtime/manager.go`） | 非 DSH：`driverproc.go` 建 io.Pipe + `go driver.Run`，driver spawn vendor CLI；DSH：`dsh.go` 起 Host + 装插件 + socket 握手；Spawn 等待 ready（含 READY_TIMEOUT） |
| ready 事件 | runtime 事件 → `app.consumeRuntimeEvents` → `handleRuntimeEvent` | `agents.StatusFromRuntimeEvent` → `UpdateAgentStatus` + `SessionID()` → publish `agent.status` |
| 成功落状态 | `StartAgent` 尾部 | `UpdateAgentStatus(idle)` + `publishAgentStatus("started")` |
| 失败 | `Spawn` 失败 | `UpdateAgentStatus(error)` + `publishAgentStatus("spawn failed")`；返回 `RUNTIME_UNAVAILABLE` 或结构化错误 |
| 停止 | `hub.handleStopAgent` → `app.StopAgent` → `runtime.Stop` + `UpdateAgentStatus(stopped)` | 幂等；不删 DB |

## 4. 数据变更

- DB：`agents`、`rooms`+`room_members`、`access_tokens`、`audit_log`、`agent_configs`；
- 文件：`<data>/agents/<id>/agent.json`、`work/`、DSH 的 `dsh-home/`/`host.log`/`ready.json`/`host.pid`，或 driver 的 `driver.log`/`agent.pid`；
- 事件：`agent.status`（created/started 等）；自动 git 触发 `onboarding`。

## 5. 错误与边界

| 情况 | 错误/行为 |
|---|---|
| runtime 不支持/未安装 | create 时 `agents.ValidateCreate`（runtime 白名单）；start 时 `RUNTIME_UNAVAILABLE` 或 `READY_TIMEOUT` |
| runtime 未登录/缺 key | agent 进程启动后 fatal/退出 → `handleRuntimeEvent` 标 error；错误码来自 runtime |
| 启动超时 | manager READY_TIMEOUT：kill agent 进程 → `Spawn` 返回错误 → agent error |
| 重复 start | 已 idle/running 直接返回 |
| token 文件丢失 | `readAgentToken` 失败则重新生成（DB ReplaceAgentToken + 重写 agent.json） |
| `runtime:"fake"` | 仅在 `AG_E2E_FAKE_RUNTIME=1` 时 `/meta` 暴露，进程内 fake（E2E 用） |

## 6. 并发/事务/锁

- 创建是单事务；token 文件写在事务之外（若写失败，DB 已有 agent 但无 token 文件，下次 start 重建）；
- 启动/停止对同一 agent 无显式锁：并发 start 可能双 spawn（review 关注）；
- `Spawn` 内部按 agent 串行；manager 有 per-agent supervisor 状态机（见 flows/37）。

## 7. 测试

- `internal/app/agents` 相关单测 + `internal/hub/server_test.go`（HTTP create/start）；E2E `01-setup-and-chat.spec.mjs`（UI 创建 fake leader 并进入直聊）。

## 8. 设计偏差 / review 疑点

- D1/D3 的 niuma 创建工具已实现（`worker_spawn`/`CreateNiuma`，见 24 与整改更新）；`CreateLeader` 只创建 leader；
- 2026-12-12 Skills v2：leader 创建 niuma 时从**统一 skill 仓库**选择该 niuma 的 skills；`worker_spawn`/`worker_config` 校验仓库 id，`EffectiveNiuma` 不继承 leader skills（见 [flows/38](38-flow-prompt-skill.md)）；
- D3 说创建 agent 应返回 MCP token，实现是 leader 创建时生成（一致）；token 明文写 `agent.json` 是设计的（0600、非 git）；
- 疑点：并发 start 幂等、agent.json 与 DB token 哈希的一致性、`provider` 只能通过 PATCH config 设置（UI 未暴露）、fake runtime 环境变量在生产勿开。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- 创建：`POST /agents` 支持 `role:"niuma"+leaderId`（默认 leader 路径不变）；leader 默认配置写 permissions/roleTemplate/language/provider（roleTemplate 已确认删除，待实现兼容读取）；`CreateLeader`/`CreateNiuma` 一个事务建 agent+房间+token+审计，写 agent.json（仅 token）；
- 启动：`StartAgent` 解析 effectiveConfig（重构前继承：niuma>leader>角色模板>平台默认；目标为 niuma>leader>平台默认；**skills 不继承，按各自仓库选择 hydrate**）→ 组合 `SystemPrompt`（当前六层；目标 4 层 + 硬规则）→ 若有默认项目 ensure repo + worktree（cwd=worktree/branch agent/<id>）→ `runtime.Spawn(AgentSpec{..., SystemPrompt, WorktreePath, Branch, Role, LeaderID, ...})`；提示词六层与 skill 管理细节见 [flows/38](38-flow-prompt-skill.md)；
- DSH：缺 model/provider → `RUNTIME_CONFIG_REQUIRED` fail-fast（提示 PATCH config + provider key）；codex/claude/pi 空 model 用 CLI 默认；
- 团队：niuma 创建后立即启动，team room kind=work（boss 非成员），`worker_list` 见状态/当前任务/workspace；acceptance approved → 停全部 niuma（stopped）。
