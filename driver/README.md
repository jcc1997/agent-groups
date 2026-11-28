# driver/ — DSH Host 插件与启动器（M1）

把一个平台 agent 拉成独立的 DSH Host：插件注册系统提示词与工具、连 hub；
launcher 物化 `DSH_HOME`/profile、spawn `dsh`、等 ready。

```
driver/
├─ launch.ts                 拉起 Host：独立 DSH_HOME/profile + 注入 AG_* + 等 ready.json
├─ tsconfig.json             driver 单独的 typecheck（根 tsconfig 的 include 不含 driver）
├─ prompts.js                平台底稿 + 角色职责的占位文案（Lead 定稿）
├─ plugin/                   Host-only DSH bundle
│  ├─ package.json           dsh.bundle.patch → cordis.patch.yml；纯 ESM、无依赖、无构建
│  ├─ cordis.patch.yml       插入一行 ag-driver-host
│  ├─ prompts.js             文案（bundle 内自带，安装时一起被 link）
│  └─ index.js               apply(ctx)：提示词 section、平台工具、hello/ready、deliver、事件、清理
└─ test/
   ├─ fake-hub.mjs           真 unix socket 的假 hub（JSONL 协议 v1）
   ├─ handshake.test.mjs     假 Host ctx 跑真插件：握手 / echo / room_say / M2 工具转发 / deliver / ready 重发 / 清理 / resume（11 组）
   └─ dsh-load.test.mjs      真 `dsh` 加载 bundle：hello/ready、create/resume、工具与 section 注册（4 组）
```

## 插件加载方式：JS（已用真 DSH 验证）

- 交付形态是 `driver/plugin/index.js`（纯 ESM，Node 内置模块，无依赖、无构建），
  `package.json` 的 `exports["."]` 指向它；`dsh.bundle.patch` + `cordis.patch.yml`
  插入 `ag-driver-host` 行。这是 DSH 文档里的 Host-only bundle 标准形态。
- **真 DSH 验证通过**：`dsh 0.2.2-rc.5`（其 launcher 用 Node v24.14.0）在独立
  `DSH_HOME` 里 `dsh plugin --profile ag add driver/plugin` 后启动
  `dsh --profile ag`，插件确实执行：日志有 `plugin/starting`、`agent/created`、
  `tool/registered`（平台工具）、`prompt/section-registered`（`ag:platform`、`ag:role`）、
  `hub/ready-ok`；同一 sessionId 重启走真 `ctx.agents.resume`。见
  `driver/test/dsh-load.test.mjs`。
- **TS 也能被真 DSH 加载**（本机额外探针）：把 bundle 的 `exports` 指向 `index.ts`，
  只写类型注解、不用 enum/namespace，`dsh --profile tsprobe` 能执行 `apply` 并打印标记。
  但本交付仍选 JS：DSH 文档的 bundle 形态是 `index.js`；JS 不依赖 Node 类型剥离的
  实验行为与语法限制，也不会在不同 Node 小版本上产生额外告警。TS 只用于
  `driver/launch.ts`（由 `scripts/run-node.sh` / Node ≥24.9 运行）。
- 结论：**插件用 JS；launcher 用 TS；两者都已在真 DSH 上跑通。**

## 启动器

```bash
# 由 hub 程序化调用
import { launchAgent } from './driver/launch.ts'
const run = await launchAgent({
  agent,                       // { id, name, role, agentDir }，传完整 Agent 记录也可以
  hubSocket,                   // hub 的 unix socket
  token,                       // 每个 agent 一个；插件 hello 帧携带
  sessionId: agent.sessionId,  // 有则 resume
  provider, model,
  profilePatch,                // 可选：平台级 cordis.patch.yml 的路径（CLI: --profile-patch）
})
console.log(run.pid, run.sessionId)
await run.stop()

# 手工验证
bash scripts/run-node.sh driver/launch.ts \
  --agent-id a_ada --agent-name ada --role leader \
  --agent-dir ~/.agent-groups/agents/ada \
  --hub-socket ~/.agent-groups/hub.sock --token <token> [--dry-run]
bash scripts/run-node.sh driver/launch.ts --stop-pid <pid>
```

- `DSH_HOME`：默认 `<agentDir>/dsh-home`；`DSH_AGENTS_HOME=<DSH_HOME>/agents-home`。
- profile：默认 `ag` = `@deepseek-ai/dsh-base` + `ag-driver-host`。首次
  `dsh plugin --profile ag list` 初始化，再 `dsh plugin --profile ag add driver/plugin`；
  已装则跳过（幂等）。
- profile patch：`--profile-patch <file>` / `profilePatch` 指平台级 `cordis.patch.yml`
  （给 dormant 的插件补 provider 配置等），在 profile 初始化**之前**预置到
  `<DSH_HOME>/profiles/<profile>/cordis.patch.yml`（`dsh plugin list` 初始化会生成
  默认 `[]` 占位，之后写会被判为已存在，所以必须抢在它前面）；已存在则不覆盖，
  日志里说明跳过。launch 结果里的 `profilePatch` 回报 `{seeded, target, source}`，
  未配置时为 `null`。
- 命令：`dsh --profile ag`。进程 detached，stdout/stderr 写 `<agentDir>/host.log`（0600），
  pid 写 `<agentDir>/host.pid`。
- 注入环境：`DSH_HOME`、`DSH_AGENTS_HOME`、`AG_HUB_SOCKET`、`AG_AGENT_ID`、
  `AG_AGENT_NAME`、`AG_AGENT_ROLE`、`AG_AGENT_TOKEN`、`AG_AGENT_DIR`、`AG_CWD`、
  `AG_PLUGIN_LOG`、`AG_READY_FILE`；可选 `AG_SESSION_ID`、`AG_PROVIDER`、`AG_MODEL`、
  `DSH_PERMISSION_MODE`、`DEEPSEEK_API_KEY`。profile patch 走 launch 的
  `profilePatch` 选项 / CLI `--profile-patch`，不塞进子进程 env。
- 启动前清掉继承来的 `DSH_PROFILE` / `DSH_PROFILE_DIR` / `DSH_AGENT_PRESET` 与其它
  agent 的 `AG_*`，避免串环境；不读写用户 `~/.dsh`。
- **ready 语义**：插件在收到 hub 的 `ready_result {ok:true}` 后才写
  `<agentDir>/ready.json`；`launchAgent` 等这个文件（且 `agentId`/`pid` 匹配）才返回
  `{ pid, sessionId, socketReady: true }`。超时/提前退出会杀进程并带 `host.log` 尾部抛
  `LaunchError`（`DSH_READY_TIMEOUT` / `DSH_EXITED` 等）。
- 凭据：只从 `DEEPSEEK_API_KEY`、显式 `apiKey`、或 `--credentials-file` 读取，只进子进程
  env；不落日志、不放进返回值。

## 插件行为

`apply(ctx, config = {})`，`export const inject = ['agents', 'tools', 'systemPrompt']`：

1. 注册两个系统提示词 section（`interpolate:false`）：`ag:platform` order 0、
   `ag:role` order 1。文案在 `plugin/prompts.js`，M1 是占位版本。
2. 注册平台工具（M2 共 14 个：`echo`、`room_say`、`room_read`、`thread_say`、
   `whoami`、`room_enter`、`requirement_read`、`requirement_create`、`task_create`、
   `task_read`、`task_status`、`task_note`、`worker_spawn`、`worker_list`）：模型调用 →
   插件发 `tool_call` 给 hub → 等 `tool_result` → 结果（必须是 JSON object）交回模型。
   失败/超时/断线/取消都变成可读工具错误；hub 的 `error.message` 会原样进工具错误文本。
3. 主动连 `AG_HUB_SOCKET`；连上发 `hello`，等 `hello_result {ok:true}`。
   连不上/被拒/断开按 200ms→5s 指数退避重连；重连后重发 `hello` + `ready`。
4. hello 通过后拿 agent：有 `AG_SESSION_ID` 先 `ctx.agents.resume({resumeSessionId})`，
   失败按 `AG_RESUME_FALLBACK`（默认开）降级 `ctx.agents.create()`，并在
   `ready.recovery` 里留 `{mode:'created-after-resume-error', sessionId, error}`。
   Host 启动早期可能还没有 agent factory，插件按 100ms→3s 退避重试，不会新建会话丢历史。
5. 拿到 handle 后发 `ready`；等 `ready_result {ok:true}` 才写 ready.json。
6. 支持 `deliver`（`steer` / `followup`）：消息
   `{role:'user', content:[{type:'text',text}], source:{kind:'ag-hub'}}`，
   回 `deliver_result {requestId?, inputId, ok, applied, messageId?}`（requestId 原样带回，
   hub/agent-manager.ts 用它关联 Promise）；未就绪回 `NOT_READY`。
7. 上报 `event`：`turn.started` / `turn.finished`（来自 `session/event`）与
   `status`（来自 `agent/status`）；断线期间进有界队列（500），hello 通过后补发。
8. 全部资源经 `ctx.effect` / `ctx.on` 注册；卸载时关 socket、清定时器、拒绝挂起工具调用、
   注销工具与 section、删 ready.json、`handle.dispose()`。

## hub ↔ driver 协议（JSONL over unix socket，protocol 1）

driver 是连接方，hub 是监听方。一行一个 JSON，每帧有 `type`。

### driver → hub

| type | 载荷 | hub 需要做什么 |
|---|---|---|
| `hello` | `{protocol, plugin, agentId, agentName?, role, token, pid, agentDir, dshHome?}` | 校验 token/agentId，回 `hello_result` |
| `ready` | `{protocol, agentId, role, sessionId, resumed, recovery, cwd, pid}` | 持久化 sessionId，回 `ready_result` |
| `tool_call` | `{requestId, agentId, sessionId, tool, args}` | 路由工具，稍后回 `tool_result` |
| `deliver_result` | `{requestId?, inputId, ok, applied, messageId?, error?}` | 有 requestId 时按它关联 deliver Promise（hub/agent-manager.ts 这样做）；记录/推进水位 |
| `event` | `{event:'turn.started', ...}` / `{event:'turn.finished', turn, reason}` / `{event:'status', status}` | 记录状态/事件 |
| `pong` | `{ts}` | 回应 hub 的 `ping` |

### hub → driver

| type | 载荷 | 说明 |
|---|---|---|
| `hello_result` | `{ok:true}` 或 `{ok:false, error:{code,message,retryable?}}` | ok 之后 driver 才去创建 agent；拒绝则断开重连 |
| `ready_result` | `{ok:true}` 或 `{ok:false, error}` | **ok 是 ready.json 的唯一触发条件**；失败 2s 后重发 ready |
| `tool_result` | `{requestId, ok:true, result:<JSON object>}` 或 `{requestId, ok:false, error:{code,message,hint?,retryable?}}` | `ok:false` → 模型看到 `[CODE] message（提示：hint）` |
| `deliver` | `{requestId?, inputId, text, mode:'steer'\|'followup'}` | 只在 ready 后投递；requestId 会原样带回 deliver_result |
| `ping` | `{}` | driver 回 `pong` |
| `error` | `{error:{code,message}}` | driver 只记日志，不断连接 |

### 工具结果的最小约定

hub 收到 `tool:'echo'` 时回一个 JSON object 即可；测试里的假 hub 回：

```json
{ "type": "tool_result", "requestId": "<原样>", "ok": true,
  "result": { "ok": true, "tool": "echo", "echo": { "...": "原 args" },
              "agentId": "...", "sessionId": "...", "ts": 0 } }
```

工具结果必须是 JSON object；非 object 会被插件包成 `{ok:true, result:<值>}`。

`room_say` 的 args 是 `{roomId, text, mentions?}`（`roomId` 用投递信封里给的），
hub（`hub/agent-manager.ts`）成功时回：

```json
{ "type": "tool_result", "requestId": "<原样>", "ok": true,
  "result": { "ok": true, "messageId": "m-7", "seq": 7 } }
```

失败时回 `{ok:false, error:{code, message, hint?, retryable?}}`，插件把它变成工具
错误交给模型（例：`[NOT_MEMBER] 你不在这个房间（提示：先 room_enter）`）。

M2 的房间/需求/任务/worker 工具共用同一条通道：插件只负责注册 schema 与转发
`tool_call`，参数校验、权限（leader / niuma）与业务结果都在 hub 侧；成功走
`result`，失败走 `error`，形状与上面 `room_say` 完全一致。

## hub 对接注意事项

1. **两帧必须回**：`hello_result` 与 `ready_result`。只记录不回复会让 `launchAgent`
   等到超时；`ready_result` 不回，Host 已经起来但 launcher 永远不返回。
2. **sessionId 属于平台**：把 `ready.sessionId` 持久化到 agent 记录；下次启动传回
   `launchAgent({ sessionId })`，插件走 resume。resume 失败会降级 create 并在
   `ready.recovery` 说明；不要把它当正常恢复。
3. **重连要重新绑定**：插件断线后会用同一 agentId 重发 `hello` + `ready`。hub 应按
   agentId 把新 socket 绑定到同一 agent，别把它当新 agent；旧 socket 可以丢弃。
4. **不要提前投递**：`deliver` 只在收到 `ready` 之后发；未就绪时插件回 `NOT_READY`，
   此时水位不要前进，换新 `inputId` 重试。
5. **token**：`hello.token` 是每 agent 的凭据；hub 侧校验，不写日志；插件也不写。
   `launchAgent` 的错误输出对 `sk-*` 与 `token=` 做了脱敏。
6. **角色**：`AG_AGENT_ROLE` 来自 agent 记录；hub 创建 agent 时角色必须准确，
   否则角色职责 section 会按错误的角色装配。
7. **工具面**：插件注册 14 个平台工具（房间 / 需求 / 任务 / worker，清单见上）；
   全部按同一模式扩展：插件注册工具 → `tool_call` 转发 → hub 在模块里做业务 →
   `tool_result` 回传。
   参数校验由 hub 负责（插件用裸 ToolDefinition，不依赖 `@deepseek-ai/dsh-tools` 的 `defineTool`）。
8. **一个 agent 一个 Host**：同一 agentDir 同时只应有一个 Host；重复启动会得到两个连接，
   且会话写锁可能让第二个降级 create。hub 侧要保证幂等。
9. **进程与状态**：`launchAgent` 返回后 Host 常驻；hub 停 agent 用 `run.stop()` 或
   `stopAgentHost(pid)`（SIGTERM→SIGKILL）。Host 崩溃时 ready.json 不一定被清理，
   下次 launch 会先删旧标记；状态以 hub 记录 + 重新 launch 的结果为准。
10. **不碰 `~/.dsh`**：所有文件都在 `<agentDir>` 下；DSH 版本 pin 在
    `docs/mvp.md`（0.2.2-rc.5），升级后复跑 `driver/test/dsh-load.test.mjs`。

## 测试

```bash
# 模块自测（不需要 dsh/hub）
bash scripts/run-node.sh modules/agent/test/agent.test.mjs        # 17/17
# 插件握手（假 hub + 假 Host ctx，不需要 dsh）
bash scripts/run-node.sh driver/test/handshake.test.mjs           # 11/11
# 真 DSH 加载（需要 dsh；不调模型、不用 API key）
bash scripts/run-node.sh driver/test/dsh-load.test.mjs            # 4/4
# 类型检查
./node_modules/.bin/tsc --noEmit                                  # 根（modules/hub/platform/...）
./node_modules/.bin/tsc --noEmit -p driver                        # driver/launch.ts
```

最近一次结果（本机 macOS arm64，`dsh 0.2.2-rc.5`，Node v24.21.0 运行测试，
dsh 自身用 Node v24.14.0）：模块 17/17、真 DSH 4/4、两个 typecheck 均通过；
`npm run smoke` 7/7。M2 工具面更新后复跑握手 11/11、`tsc -p driver` 通过
（真 DSH 用例未复跑）。另做了一次 hub 端到端：`POST /api/agents` → `AgentManager.spawn`
→ `launchAgent` → 真 DSH Host → hello/ready → agent 状态 `idle`、`sessionId` 落库。

## M1 未做 / 留给后续

- M1 只注册了 `echo` 与 `room_say`；M2 已按同一 `tool_call` 转发模式补齐房间、需求、
  任务与 worker 工具，业务路由仍由 hub 实现。
- 审批拦截（`approval/request`）、`web` 模式（leader 原生 DSH UI）、多 hub 并发、
  Windows 未做/未验。
- 提示词文案是占位版本，由 Lead 按 `docs/design-manual.md` 定稿；定稿只改
  `plugin/prompts.js`。
