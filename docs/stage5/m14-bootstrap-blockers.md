# M14 自举首次实操：故障复盘与严重阻塞修复计划（2026-12-18）

> 状态：**复盘完成，待 boss 确认修复范围**。本页只覆盖会阻塞「用 Agent Groups 开发 Agent Groups」的严重问题；
> 18 条 open requirement 中其余非阻塞项留给自举团队自己做（作为自举验证的练习题），不在这里代修。

## 1. 背景

2026-12-17 晚 — 12-18 早，boss 在 `https://43-153-79-19.sslip.io` 上做 M14 自举第一次实操：

- 创建了 `Agent Groups` 项目 + secretary（Old Humpy）+ 4 个 leader（Fancy Nora / Funny Sam / Lucky Henry / Quick Sam）；
- 通过 hub 记录 bug 18 条（req_...134405 到 req_...163631，全部 open）；
- 实际阻碍：在非 hub 节点（Jinchao-Mac、chenmengnandeMacBook-Air）上创建/启动 leader 失败；leader 无法 shell、无法拉代码。

> 注：当前线上二进制是 `v1.0.0-4-gde59d76-mcpfix`（03:07 部署，`vcs.revision=de59d76`，version 带 `-mcpfix` 后缀）——
> **工作区改过的构建，未进 git**；另有一个 `20261218T082000Z-runtime-ui/agent-groups.gz` 停在 09:27 未启用。
> 这就是 boss 说的「部分已在最新代码修复」的承载物；必须先把它收回 git，否则不可复现、下一次发布就丢。

## 2. Hub 上的故障记录（证据）

### 2.1 全局

| 项 | 值 |
|---|---|
| 生产版本 | `v1.0.0-4-gde59d76-mcpfix`，started_at `2026-12-17T19:07:51Z`（03:07 CST） |
| 节点 | VM-0-6-opencloudos online（opencode v2.6.1）；Jinchao-Mac online（5 runtime）；chenmengnandeMacBook-Air **offline**（lastSeen `2026-12-18T01:27:29Z`） |
| requirements | 18 条 open（13:44Z–16:36Z 创建），其中直接阻塞 2 条（见 §3） |
| hub.log（12h） | 198 行：`delivery failed terminally` 9、`node snapshot entry ignored` **79**、node websocket connected **58**、`agent auto-woke` 6 |
| turn 记录 | proud-james 37 start / 23 completed / 14 no_reply；secretary 57/22；funny-sam 无 turn；lucky-henry 1 条（154ms no_reply）；lively-sara 1 条（170s 超时 no_reply） |

### 2.2 失败 1：Funny Sam（Jinchao-Mac，claude → opencode，多次转圈后 error）

| CST | 事件 |
|---|---|
| 21:30:53 | secretary 创建 leader（Jinchao-Mac，`runtime=claude`，`model=sonnet`）|
| 21:30:58 | start → idle，拿到 session `a8806287-2d50-4297-8b8f-06b1fed6e7f0`（**尚未有 turn**）|
| 21:35:24→27 | stop→start → `[claude-adapter] fatal RESUME_FAILED: No conversation found with session ID: a880…`；6 次退避重试（1/2/4/8/16s）→ `runtime giving up after restart limit` → **status=error** |
| 21:36–21:39 | 7 条消息投递 `delivery failed terminally … error "agent is error"`（delivery seq 1–7）|
| 21:40:39 | secretary `agent_update`：runtime claude→opencode，model→`opencode-go/subq-savant-1.4-free`（config audit 可查）|
| 21:40:41→44 | stop → 自动唤醒/重启 → `create opencode session: POST /api/session HTTP 400: Expected a string starting with "ses" at ["id"]`（旧 Claude UUID 被送给 OpenCode）；再 6 次重试 → error |
| 22:07–22:08 | 同样的 400 循环再来一遍；→ archive |
| 22:10:38 | archive（previousStatus=error）|

**关键代码路径**

- `internal/app/agents.go:482`：`UpdateAgentConfigBy` 切 runtime 时**清过** `agents.session_id`（DB 层没问题）。
- 但 **多个缓存层还在回填旧 session**：
  - `internal/app/node_broker.go:419/627/678` 写入内存 `b.sessions[agentID]`；`autoWakeAgent`（`node_broker.go:833-837`）在 spec.SessionID 为空时用 `a.broker.SessionID(agentID)` **回填** → 于是旧 UUID 又进入新的 opencode 启动。
  - `internal/node/executor.go:660-665` 的 `handleStart`：spec.SessionID 为空时用 node 侧 `st.sessionID` 回填。
  - `internal/node/executor.go:959+` `loadPersistedStates`：node 从 `state.json` 恢复 sessionId。
  - 同理，2026-12-17 晚的 `reset-session` 实测也清不掉（DB 清零、旧 session 仍被 node 回填）——同一个 bug 的另一表现。
- `internal/runtime/adapters/opencode/opencode.go:866-869`：`createSession` 把 `model` 只在建 session 时传一次；已有 session 的 model **不会**因 config 改变而变（实测 session_v2.model 仍是旧模型）。OpenCode 有 `POST /api/session/{id}/model`（session.switchModel）可改已有 session 的 model（昨晚对 Old Humpy 已手工用这个切成功）。
- 失败恢复：`supervisor.go` 把 `RESUME_FAILED` 当普通 crash 重试 6 次后给 up，没有「这个 session 坏了，换新 session」的恢复路径。

### 2.3 失败 2：Lucky Henry（同 Jinchao-Mac，opencode，1 轮后 error）

- 22:08:25 创建（opencode + opencode-go/subq-savant-1.4-free）；22:08:39 start idle（session `ses_d7baa9…` 正常）。
- 22:08:44 收一条消息 → **154ms** 后 turn end outcome=**no_reply** → `turn.no_reply_reminder`。
- 22:10:38 被 archive，previousStatus=**error**。
- 但 node 侧 driver 日志**没有任何 ERROR**，turn 记录里也没有 error 字段 —— **hub 的失败记录无法解释它为什么变成 error**（现有可观测性不足）。
- 无 hub.log 对应行。

### 2.4 失败 3：Quick Sam（新节点 chenmengnandeMacBook-Air，opencode，model 为空）

- 23:39:51 新节点上线（chenmengnandeMacBook-Air，claude 2.1.143 / pi / opencode 2.6.1）。
- 23:52:51 **boss** 创建 leader：`runtime=opencode`，`nodeId=node_20261217T153858_c141536f`，**`model=""`**（audit detail 可查）。
- 23:52:58 delivery seq1 → turn 跑了 **170,018ms**（2m50s = turn idle timeout）→ outcome `no_reply`（no_reply_reminder 23:55:50）→ 随后 **status=error**。
- 之后 23:52:59 起多次 `delivery failed terminally … "agent is error"`；节点在 01:27:29Z 后离线。
- 这台节点上的具体日志拿不到（不在我们手上），hub 只能看到 "agent is error"。

### 2.5 权限 / 拉代码

- leader `proud-james`（Fancy Nora）在 22:13–22:16 CST 明确回报：
  - 「本地没有 agent-groups 源码 checkout；只有发布版二进制」；
  - 「我这个 session 的 shell 被运行配置层面禁用（**workspace-write 模式**），连 git 命令都执行不了」；
  - 「配置放开后我就能拉代码、跑测试了」。
- 实测 `adapter-config.json` 里 `permissionMode: "workspace-write"`。
- `permissionMode` 没有任何 UI / config 字段能设（`agents.Config` 无此字段；web 无输入）→ 永远落到 `internal/runtime/manager.go:491-493` 的默认 `workspace-write`。
- OpenCode `buildPermissionRules` 在 workspace-write 下拒绝 bash/shell（M10 设计如此：OpenCode bash 无沙箱，默认拒绝）；因此 leader 的 shell/git 全部不可用。
- 需求 `req_20261217T141539_c1f967ad`：leader 默认应有全部工具权限（含 shell），无需逐次审核；被降级要有提示与原因。
- 另有需求 `req_20261217T134405_a2d7f4e6`：选择非 hub 节点时 runtime 下拉不可用。

## 3. 严重阻塞的根因（只列会挡住自举的）

| # | 根因 | 直接后果 | 对应记录 |
|---|---|---|---|
| **R1** | **session 跨层残留**：DB 清了 session 但 hub nodeBroker 内存、node executor 内存、state.json 仍回填旧 id；旧 runtime 的 id（UUID）被新 runtime 当 session id；无「resume 失败→换新 session」自愈；OpenCode 已有 session 的 model 不会随配置变 | 任何 stop/start、切 runtime、reset-session 都可能永久把 agent 打到 error | 上面 Funny Sam 时间线、`reset-session` 实测 |
| **R2** | **非 hub 节点创建 leader 的 runtime 选项不对**：`CreateLeaderDialog.vue` 的 runtime 来自 hub 全局 `metaStore.runtimes`（`props.runtimes`），不按所选 node 的 `capabilities.runtimes`；node 与 runtime 的组合不做校验；空 model 也照建 | 非 hub 节点选不了/选错 runtime，建出 model 为空的 leader（Quick Sam） | `req_…a2d7f4e6`、lively-sara 的 model="" |
| **R3** | **权限默认挡住 leader 干活**：`permissionMode` 无入口，默认 `workspace-write` → OpenCode 拒绝 shell → 不能 git clone / 跑测试 | 自举第一步「拉代码」就做不了 | `req_…c1f967ad`、proud-james 回报 |
| **R4** | **故障不可见**：delivery last_error 只有 `agent is error`；hub 只有 hub.log，node 侧 driver 错误在另一台机器；没有 per-agent last error/原因；archive 前 error 原因不可查（Lucky Henry）| 用户/agent 只能看到「error」，没法自己诊断；老板要 ssh 到 Mac 看日志 | 9 条 delivery failed、Lucky Henry 无解、79 条重复 snapshot 警告 |

补充：`node snapshot entry ignored: agent not owned by node or unknown/archived` 在 archive 后仍每 ~20 分钟出现 2 条（12h 79 条）——
节点不知道 agent 已 archive；这属于噪声（不是阻塞，但建议修）。

## 4. 为什么 Stage 4 的测试没有发现（反思）

1. **测的不是同一条路。** `make check` 是单测；`make e2e`（32/32）用 `AG_E2E_FAKE_RUNTIME=1` + fake runtime + 干净数据；
   distributed F1–F11 也是 fake runtime 走真实 WS。真实 runtime smoke 只有 M10 的 OpenCode 单机 happy path
   （2 个 turn、同 session、不切 runtime）。**从未测试**「真实节点 + UI 创建 leader + 给活干 + shell 拉代码跑测试」这条完整旅程。
2. **只验「字段」，没验「跨层状态」。** 单测能证明 `UpdateAgentConfig` 清了 DB sessionId——但
   `nodeBroker.sessions`、node `st.sessionID`、`state.json`、OpenCode 自己 `session_v2.model` 都没测。
   fake runtime 的 session 永远可 resume，所以永远看不到 `RESUME_FAILED`。
3. **安全默认 vs 产品需求的冲突没有变成测试。** 单测/文档把「workspace-write 拒 shell」当正确行为；
   没人写「leader 必须能执行 shell」的测试——因为这条需求到 22:15 才由 boss 现场提出来。
4. **节点能力 UI 没被测。** E2E 只有 hub 自动拉起的本机节点；`capabilities.runtimes` 有数据，但从没有测试
   断言「选 non-hub node 时 runtime 列表跟 node 走」——所以这个 bug 一直活着。
5. **真实环境的差距被记成 backlog。** Stage 4 验收当时接受了「跨机真实模型 / F6–F8 等未覆盖，留给 M14」——
   M14 的第一次真实用户路径就是第一次遇到它们（这正是 M14 存在的意义，但也说明 Stage 4 的「全绿」不代表可自举）。
6. **错误可观测性没进验收。** `agent is error` 就当作已知状态，没有「用户能知道为什么」的验收项；
   所以「错误在另一台机器上」这种事到用户来问才暴露。
7. **只测干净起点。** 没有「做过一轮 → 改配置 → 重启 → 切 runtime → 继续」的序贯/脏状态场景；
   没有测试复用同一 agent 的旧 session、旧 state、旧 error。

结论：Stage 4 的测试证明的是「我们测过的组件在受控条件下是对的」，**不是**「自举旅程可走通」。
真正能挡住这类问题的是一个**以用户旅程为单位的真实节点验收**（见 §5.5），而不是继续加单测。

## 5. 修复计划（只修严重阻塞）

**范围**：R1–R4 + 回收线上 hotfix。固定不做：18 条 requirement 中其余 UI/移动端/分页/PWA/图片上传/sidebar 等；
secretary 权限（req_…49a55eb4）也不阻塞 leader 自举（leader 可代建需求）→ 留给自举团队。
**留给自举验证**：其余 14 条（列表见 `docs/stage5/README.md` 的 requirements 记录或线上 `/api/v1/requirements`）。

### Step 0：先收口现场（0.5d）

- 把 `v1.0.0-4-gde59d76-mcpfix` 的改动找回并提交（谁改的、改了啥写清）；删/清掉半上传的 `runtime-ui`；
  重新用可从 git 复现的构建部署（临时 tag 或 revert）。之后所有修复都从同一基线出发。
- 确认 18 条 requirement 的现状；不动它们的 open 状态。

### Step 1：R1 — session 生命周期收口（最优先）

1. **单一「清 session」语义**：`UpdateAgentConfigBy`（runtime 变化）/ `ResetAgentSession` 时同时清掉
   `nodeBroker.sessions[agentID]`（新增方法），并让 node 侧不再回填：
   - `AgentSpec` 加 `resetSession`（或 `freshSession`）标志；hub 在「清过 session 的 start」里明确带上；
   - `internal/node/executor.go:660-665` 仅在**明确 resume**（spec.sessionId 非空）时用 session；
   - `loadPersistedStates` 的 sessionId 在收到 reset 后失效；
   - 或者更简单：**删掉** `autoWakeAgent` 和 node `handleStart` 的 `"" → 缓存回填` 两个 fallback
     （hub 重启还靠 DB sessionId，不靠内存缓存；正常路径不会丢）。
2. **resume 失败自愈**：`RESUME_FAILED: No conversation found`（Claude）或 `POST /api/session` 400 由旧 id 引起时，
   清 session 并**自动以新 session 重试一次**（不是 6 次 crash 退避后 error）；事件里写明「session 重建」。
   避免「创建后没聊过 → 第一次 restart 就死」。
3. **model 切换对已有 session 生效**：在 adapter 里对已有 OpenCode session 调用
   `POST /api/session/{id}/model`（`session.switchModel`）——或 config 变更时清 session（更粗暴；
   推荐 switchModel 保上下文）。`agent.model` 变更即生效，不必手工调。
4. 回归测试：
   - 单测：runtime 切换后 `broker.SessionID` 也为空；node executor 在 spec 空 + 缓存有 session 时**不**回填；
   - 集成/fake：切 runtime → start → 用新 session；stop/start before first turn 不 error；
   - 真实节点：claude 建 leader（不聊）→ restart → 不 error；claude→opencode 切换 → 能聊。
5. 顺手：把 `gen` / 「state.json 覆盖」在 3 处统一交给一个 store 调用，避免再出现第 4 层缓存。

### Step 2：R2 — 按节点选 runtime / 不建空 model（0.5d）

1. `CreateLeaderDialog.vue`（以及 `CreateWorkerDialog.vue`）的 runtime 选项改为来自**所选 node** 的
   `capabilities.runtimes`（map 到 RuntimeInfo），而不是 `metaStore.runtimes`；切换 node 时重置/校验 runtime。
   节点无 runtime → 明确提示（而不是静默禁用/为空）。
2. 服务端 `POST /api/v1/agents` 校验 `nodeId` 的 `capabilities.runtimes` 包含该 runtime；不满足 → 400 带可读错误
   （`NODE_RUNTIME_UNAVAILABLE`）。
3. model 空值：对 opencode 显式落默认（`opencode/deepseek-v4.1-flash-free`），或在表单里要求选；
   禁止 `model=""` 落库（Quick Sam 的坑）。
4. 回归：组件/E2E 测试「切换 node → runtime 选项变化」；API 测试「node 无该 runtime → 拒绝」。

### Step 3：R3 — leader 的权限默认（0.5d）

1. 把 `permissionMode` 变成 config 的一部分（可设、可审计、出现在 effectiveConfig / UI），给**角色默认**：
   - leader 默认 = 完整工具权限（等价 danger-full-access，**无需逐次审核**）——boss 的明确要求；
   - niuma 继承 leader 设定；workspace-write 仍保留为可选降级。
2. 不能设/降级时必须给出视觉提示与原因（req 的验收 2/3）。
3. 保证自举所需环境：node PATH 里 git 存在（`/usr/bin/git` 已有）；
   **workspace 里没有 agent-groups 源码** → 在项目知识/skill/文档中写清 clone 地址与放码方式
   （或由 node 预置 workspace 的 repo 路径）。
4. 真实验收：leader 在 Jinchao-Mac 上能 `git clone <agent-groups-repo>` + `go test ./...`。
5. 单测：leader 默认 full；niuma 继承；显式降级生效且报错可读；不影响原有 sandbox 边界（不能读 hub 凭据等）。

### Step 4：R4 — 故障可见（0.5d）

1. `GET /api/v1/agents/{id}` 返回 `lastError`（代码/消息/时间，参考 fine）：spawn 失败、turn 失败、resume 失败都写；
   UI 展示错误原因而不是只有 status=error。
2. `deliveries.last_error` 写**原因码**（`AGENT_ERROR` + 上一条 lastError），不只 `agent is error`。
3. hub 的 WARN/ERROR 写明 spawn/ready 失败原因（目前只在 node 日志里）；`node snapshot ignored` 对 archived agent 静默。
4. 验收：三个失败场景都能在 hub API/UI 里看到原因（不需要 ssh 到 Mac）。

### Step 5：验证 / 回归（0.5d，必须在生产或等价真实环境）

- 新构建部署 → 生产跑「真实自举 smoke」（写成脚本/清单，不入 mock）：
  1. UI 在 **Jinchao-Mac**（非 hub 节点）创建 opencode leader → runtime/model 正确 → 发消息有回复；
  2. 让它用 shell 执行 `git clone` / `ls` / `go test`（验证权限）；
  3. stop → start；切 claude→opencode→再切回 → 发消息仍然活；
  4. 没聊过就 stop/start → 不 error；`reset-session` 确实新 session；切 model 后下一轮用新 model；
  5. 故意制造 error → hub 能看到原因 → 修复后恢复。
- 加 1 个自动化 E2E：使用真实 node-capabilities fixture（非 fake runtime）+ 切 node 的 UI 断言；
- 把 `make check` / E2E / distributed 全部重新跑绿，再发布（tag）。

**验收判据（一句话）**：boss 当新用户，用 UI 在非 hub 节点上创建一个 leader，能派活、能 shell 拉代码并跑测试；
任意 stop/start、切 runtime/model、`reset-session` 都不会把 agent 打到不可恢复的 error。

## 6. 不修 / 留给自举团队的内容（非阻塞）

- 移动端布局（android/ios）系列：room tab、输入框遮挡、长按头像、设置页间距、下拉字号；
- 聊天室消息分页、thinking 流式输出、PWA、图片上传；
- leader 房间 thread 限制、leader 房/已归档 leader 列表、sidebar 溢出、删除项目入口、左下角状态栏、settings 的 Agent 运行时 section；
- secretary 的项目类权限（req_…49a55eb4）——当前 leader 可代建，非阻塞；
- `node snapshot` 噪声（可顺手修）。

这些留着正好作为自举团队的第一批真实任务；本页不代做。

## 7. 实施记录（2026-12-18，commit 见 git）

已按 §5 的 P0 范围落地代码（未纳入非阻塞 14 条）：

- **R1 session 生命周期**
  - `internal/app/node_broker.go`：新增 `ForgetSession(agentID)`；删除 `autoWakeAgent` 里「spec.SessionID 为空 → 用 broker 缓存回填」的兜底。
  - `internal/app/agents.go` / `m7_agents.go`：切 runtime（清 session 的同一事务后）与 `reset-session` 时同时清 broker 缓存。
  - `internal/node/executor.go`：`handleStart` 不再用 `st.sessionID` 回填空的 `spec.SessionID`（hub 的 `agents.session_id` 为单一真源；node 重启的 resume 依赖 hub spec 携带 session）。
  - `internal/runtime/adapters/claude/claude.go`：`useResume` 改为 `persisted || transcriptExists()`（刚用 `--session-id` 建、还没跑过 turn 的「空 session」不再被 `--resume` 打成 `RESUME_FAILED`）；启动期 `RESUME_FAILED` 会**换新 UUID 的 fresh session 重试一次**（不再 6 次 crash 退避 → error）；`Ready.Resumed` 改为实际是否 resume。
  - `internal/runtime/adapters/opencode/opencode.go`：resume 已有 session 后调用 `POST /api/session/{id}/model`（session.switchModel），让改 model 对已有 session 生效（不再只有新建 session 才用新 model）；fake server 增加该路由。
  - 改测试：node 的「重启后从 state.json 恢复 session」改为「hub spec 带 session」；新增 `TestExecutorStartEmptySessionDoesNotReuseCachedSession`、Claude fresh/resume-fallback 两个用例、OpenCode resume 断言 `session_model_switch`。
- **R2 节点 runtime**
  - `web/src/components/leader/CreateLeaderDialog.vue`：runtime 选项改为所选 node 的 `capabilities.runtimes`（保留无 nodes 时的旧回退）；节点无 runtime / 无在线节点有明确提示；切 node/runtime 时清空 model。
  - `internal/app/agents.go`（CreateLeaderBy）与 `team.go`（CreateNiuma）：node 必须上报该 runtime，否则创建时直接 `RUNTIME_UNAVAILABLE`（fly fast，不再建出永远起不来的 agent）。
  - 改 `placement_test`：创建期即拒；保留「offline node 可创建、start 才拒」。
- **R3 权限默认**
  - `internal/domain/agents/config.go`：`Config.PermissionMode` / `Effective.PermissionMode`（`workspace-write|danger-full-access|read-only`，可显式配置，带校验）；`platformDefaults` 对 **leader 与 niuma 默认 `danger-full-access`**，**secretary 仍 `workspace-write`**；`buildAgentSpec` 用 effective 值；`effectiveConfigJSON` 带 `permissionMode`；新增 `TestPermissionModeDefaults`。
  - 说明：`permissionMode` 已经是 config 字段，可通过 `PATCH /api/v1/agents/{id}/config` 设置/降级；UI 的权限模式切换与「被降级提示」未做（非阻塞，后续）。
- **R4 故障可见**
  - `internal/app/last_error.go`（新）：per-agent 内存 `lastError`（事件报错的 message + at）；`runtime_events.go` 的 `status=error` 事件 / `StartAgent` spawn 失败时记录并 `log.Warn`；`ready/idle` 清除；`decorateAgent` → `shared.Agent.LastError`（`GET /api/v1/agents/{id}` 可见）；delivery 失败文字带原因（`agent is error: <lastError>`）。
  - 说明：内存态（hub 重启清空），不在 DB；够定位即可，未新增 schema v10。
- **门禁**：`make check` → PR gate OK（R1–R4 全部单测绿）；更新后的 app/node/claude/opencode 测试均过。
- **未做 / 待 boss**：`v1.0.0-4-gde59d76-mcpfix` 的源码改动还在 chenmengnan 那台机器上（未 push），我们无法取回；部署时会以下列基线决定（见下）。`runtime-ui` 半截 gz 未处理。

### 7.1 后续修复：OpenCode 空闲超时 + error 下保留 lastError（2026-12-18）

生产证据（§2.1/§2.4 的 proud-james、swift-harry）：编码 turn 内工具调用全部正常完成、持续有进展，但仍在 170s 被
`TURN_TIMEOUT: opencode turn did not finish within 2m50s` 打断；agent 转 `status=error` 后，`turn.finished`→idle 的无效转换
又把 `lastError` 清空，`GET /api/v1/agents/{id}` 只剩 error 没有原因。

- **OpenCode 空闲计时**（`internal/runtime/adapters/opencode/opencode.go`）：turn 超时从 start 起一次性 wall-clock 改为
  **空闲计时**。活跃 turn 所属 session 的进展事件（text delta、`tool.input.started`/`called`/`success`/`failed`、
  `usage.updated`、`execution.started`、`permission.asked`）重置计时；其他 session、超时/取消后的迟到事件、未知事件不重置。
  每次 arm 产生新 generation，已停止/被替代 timer 的迟到回调被丢弃；cancel/finish/cleanup 停止 timer，空闲期不残留。
  取消/超时后启动的下一轮在收到自己的 `session.execution.started` 前，进展事件不重置计时（旧执行的迟到事件不能续命）。
  默认空闲预算 `DefaultTurnTimeout = 10m`，显式配置上限 `MaxTurnTimeout = 30m`；真正静默超时仍 interrupt +
  `TURN_TIMEOUT`（`code`/`message`/`retryable` 形状不变，同一常驻 server 可继续下一轮）。
- **配置传递**（`internal/runtime/driverproc.go`、`internal/runtime/manager.go`）：仅对 OpenCode 传默认
  `Limits.TurnIdleTimeoutMs = 600000`（不再注入 170000），manager 对 OpenCode 的显式覆盖按 `[30s, 30m]` 校验，
  >175s 的显式值不再被截断；其他 runtime 的 170s 默认与 `[30s, 175s]` 校验保持不变。
- **lastError 与持久化状态一致**（`internal/app/runtime_events.go`）：`setLastError`/`clearLastError` 移到
  `UpdateAgentStatusFrom` 成功之后。error 事件真正持久化为 error 才 set；`turn.finished`→idle 被拒绝（agent 仍 error）时保留
  原 `lastError`；真正成功转换到 running/idle（含 recovery 的 `error → starting → idle`）才清除。
- **测试**：OpenCode `TestTurnIdleTimeoutResetsOnProgress`（text/tool/usage/permission 四类进展；turn 实际 800ms > timeout 300ms 仍正常 `end_turn` 且 0 次 interrupt）、`TestForeignSessionProgressDoesNotExtendIdleTimeout`（其他 session 持续进展仍 300ms 静默超时、interrupt、下一轮可恢复）、`TestIdleTimerStopsAfterTurnEndAndCancel`、既有 `TestTurnTimeoutIsReportedAndRecoverable`、`TestTurnTimeoutDefaultsAndCeiling`；runtime `TestTurnTimeoutSpecClampPerRuntime`、`TestDriverConfigTurnIdleTimeout`；app `TestLastErrorKeptWhileErrorSurvivesTurnFinishedAndClearedOnRecovery`。
