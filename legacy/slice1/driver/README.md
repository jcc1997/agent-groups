# driver/ — slice-1 的 DSH Host 插件与启动器

把一个 DSH agent 接进 Agent Groups 平台的最小竖切实现，对应 `docs/slice-1.md`。
另支持 **web 模式**（ADR-0006）：同一个 Host 进程同时是 `dsh web`，leader 直接在原生 DSH web 界面
里和老板一对一聊天，平台通道（deliver/工具）照常工作，不需要自建 chatbox。

```
driver/
├─ plugin/                  Host-only DSH bundle（装进每个 agent 自己的 profile）
│  ├─ package.json          dsh.bundle.patch → cordis.patch.yml；无依赖、无构建
│  ├─ cordis.patch.yml      插入一行 ag-driver-host 插件
│  └─ index.js              apply(ctx)：拿 agent、注册 5 个工具、连 hub、投递/事件、清理
├─ launch.mjs               给 hub/cli 用的启动器：独立 DSH_HOME/profile + spawn dsh + 等 ready
│                           headless（ag）与 web（ag-web）两种模式
└─ test/
   ├─ fake-hub.mjs          真的 unix socket 假 hub（JSONL 协议 v1）
   ├─ fake-host.mjs         假 DSH Host（ctx.agents / ctx.tools / ctx.on / ctx.effect）
   ├─ fake-dsh.mjs          假 `dsh` 二进制（profile 管理 + web 启动行 + ready 标记），web 模式单测用
   ├─ run.mjs               联调测试（93 项，不需要真 dsh）
   └─ e2e-host.mjs          真 DSH Host 端到端（32 项，需要 dsh；不调模型）
```

## 一句话

插件跑在每个 agent 的**独立 DSH Host 进程**里（独立 `DSH_HOME` + 独立 profile，不碰用户 `~/.dsh`），
连 hub 的 unix socket；hub 用 `deliver` 把房间信封投给 agent（`steer` / `followup`），
agent 用插件注册的 `room_read` / `room_say` / `thread_say` / `room_enter` / `room_leave`
发工具调用，插件把调用原样转发给 hub 并把 hub 的结果/错误交回模型。

工具参数（插件只做透传，语义由 hub 定义）：

| 工具 | 参数 |
|---|---|
| `room_read` | `{afterSeq?, limit?, rootMessageId?, threadId?}`（后两个是 hub 支持的线程范围读取，可选；属于对本竖切工具面的**向后兼容补充**，slice-1 只写了 afterSeq/limit） |
| `room_say` | `{text, mentions?}` |
| `thread_say` | `{rootMessageId, text, mentions?}` |
| `room_enter` | `{roomId}` |
| `room_leave` | `{}` |

## 快速开始

hub/cli 侧（`ag agent add`）对每个 agent 调用一次，**launch 退出后 Host 继续常驻**：

```bash
node driver/launch.mjs \
  --agent-id a_A \
  --agent-name A \
  --agent-dir ~/.ag/agents/A \
  --hub-socket ~/.ag/hub.sock \
  --token <32 hex> \
  [--session-id <上次 ready 里记录的 sessionId>] \
  [--provider deepseek-official --model deepseek-flash] \
  [--cwd <session cwd>] [--permission-mode <mode>] [--dsh-bin <path>]
```

- 退出码 0 = 已 ready（stdout 一行一个 JSON：`spawned` → `ready`；失败是 `error`）。
- Host 以 detached + 文件 stdio 启动，**launch 进程退出后 Host 仍活着**（cli 后台起 launch 依赖这点）。
- 首启会在 `<agentDir>/dsh-home/` 里初始化独立 profile `ag` 并安装本 bundle（约 0.7s）；
  已装过则跳过（二次启动总耗时约 1–2s）。
- `<agentDir>/ready.json` 只在 **hub 回了 `ready_result {ok:true}` 之后**才写出；
  launch 等到它才 resolve。文件内容：`{agentId, agentName, sessionId, resumed, recovery, pid, hubSocket, dshHome, cwd, ts}`。
- 停 Host：`node driver/launch.mjs --stop-pid <pid>`（SIGTERM，10s 不退则 SIGKILL）。
- 调试：`--dry-run` 打印解析后的命令与环境（token/API key 打码），`--foreground` 前台守护。

程序化使用：

```js
import { launch, stopHost } from './driver/launch.mjs'
const run = await launch({ agentId, agentDir, hubSocket, token, sessionId })
console.log(run.pid, run.sessionId, run.resumed)
await run.stop()
```

### web 模式（ADR-0006）

给 leader 加 `--web`，同一个 Host 进程就同时是 `dsh web`：

```bash
node driver/launch.mjs   --agent-id a_leader --agent-name A   --agent-dir ~/.ag/agents/A   --hub-socket ~/.ag/hub.sock --token <32 hex>   --web [--web-port 58418] [--session-id <旧 sessionId>]
```

- profile 自动换成 `ag-web` = `@deepseek-ai/dsh-base` + `@deepseek-ai/dsh-web-app` + `ag-driver-host`：
  **仅当该 profile 不存在时**用 shipped `web` 模板物化（`dsh ag-web --from-default-profile web --dump-config`），
  再 `dsh plugin --profile ag-web add driver/plugin`；已存在且 bundles 齐全时跳过（幂等）。
  若 profile 存在但不是 web profile（缺 `dsh-web-app`），launch 直接报错而不是静默重建。
- 启动命令：`dsh --profile ag-web --no-open --host 127.0.0.1 --port <port>`（不弹浏览器、只绑 loopback）。
- 从 Host 输出（`host.log`）解析 `dsh web: http://127.0.0.1:<port>/?token=<token>`，把
  `{web: true, webUrl, webPort, webToken}` **合并进 `<agentDir>/ready.json`**，并放进 CLI 的 `ready` 事件；
  CLI 退出码/常驻语义与 headless 完全一致。hub/cli 只要读 ready 事件（或 ready.json）里的 `webUrl` 交给用户即可。
- 端口：`--web-port <n>` 显式固定；否则读 `<agentDir>/agent.json` 里上次的 `webPort`；都没有就 `--port 0`
  随机，启动成功后把实际端口写回 `agent.json`（0600）。**重启复用同一端口**，浏览器 30 天 auth cookie
  （名字带 authority hash）才能继续有效，用户不用重新登录。
- 权限：`<agentDir>` 0700；`ready.json` / `host.log` / `host.pid` / `agent.json` / `plugin.jsonl` 0600
  （web token 会出现在 host.log 里）。
- token 去向：只出现在 **ready.json、CLI `ready` 事件、host.log（0600）**；launcher stderr 与 plugin.jsonl
  都不含 token（launcher 对错误日志里的 `token=`/`sk-*` 做脱敏）。插件在 hub 重连重写 ready.json 时会保留
  launcher 合并的 web 字段。
- 环境变量入口：`AG_WEB=1`、`AG_WEB_PORT`、`AG_WEB_PROFILE` 等价于对应 flag。
- CLI 若把 launch 的 stdout 落盘成日志（hub/cli 的 `$AG_HOME/logs/<agent>.log`），注意 `ready` 事件里
  有明文 `webToken`：该日志应 0600 或先脱敏；更稳妥的做法是 CLI 只从 `ready.json`（0600）读 web 字段。
- 依赖 shipped `@deepseek-ai/dsh-web-app` 与 `dsh web` 的内部契约（`dsh web:` 启动行、cookie 名、
  `/api/session/*`）；**必须 pin DSH 版本**（本机 0.2.2-rc.5 验证），升级后要复跑
  `node driver/test/e2e-host.mjs`。细节与证据见 `docs/validation-webchat.md`。

**模型凭据**：launch 只透传它自己环境里的 `DEEPSEEK_API_KEY`，或从显式的 `--credentials-file` /
`AG_CREDENTIALS_FILE` 读取（YAML / JSON 形状都兼容，key 只进子进程 env、不落日志）；
**从不主动读写用户 `~/.dsh`**。因此 hub/cli 起 launch 时要在环境里带上 key，否则真模型回合会因缺凭据失败。

## 插件行为

`apply(ctx, config = {})`（`export const inject = ['agents', 'tools']`）：

1. **拿 agent**：有 `AG_SESSION_ID` → `ctx.agents.resume({ resumeSessionId })`；没有 → `ctx.agents.create({...})`。
   - resume 失败时：只有明确的会话持久化错误（`SessionPersistenceNotFoundError` /
    `SessionPersistenceCorruptionError` / `SessionFormatUnsupportedError` / `SessionAlreadyOwnedError`）
    才立即降级 create 新会话；其他错误（典型是 Host 启动期 `no agent factory registered`）视为瞬时错误，
    重新走 acquire（快速退避），避免把「还没准备好」误判成「会话没了」而丢掉历史。
    降级时在 `ready.recovery` 里带
     `{mode:'created-after-resume-error', sessionId, error:{code,message}}`；`AG_RESUME_FALLBACK=0` 可关掉降级。
   - DSH Host 启动时插件 apply 早于 `dsh-agent-loop` 注册 agent factory（首次 create 会报
     `no agent factory registered`），插件自动快速重试（100/200/400/800ms…，上限 `AG_AGENT_RETRY_MS`，
     默认 3000ms）；实测首启 1–2s 内 ready。
   - agent 启动彻底失败时上报 `event status=error` 并继续重试，Host 不崩；期间 deliver 回 `NOT_READY`。
2. **连 hub**：主动连 `AG_HUB_SOCKET`；连不上/断开时按指数退避重连（200ms→5s 封顶；
   `AG_RECONNECT_MIN_MS/AG_RECONNECT_MAX_MS` 可调）。hub 后起也没关系。
3. **注册工具**：5 个工具全局注册进本 Host（一个 Host 只服务一个 agent，所以全局即等于该 agent 的）。
   - 工具参数 schema 是 DSH 支持的 JSON Schema 子集；`execute` 把 `{requestId, tool, args}` 作为
     `tool_call` 发给 hub，等 `tool_result`。
   - `ok:true` → `result` 原样作为工具返回值（必须是 JSON object）；`ok:false` → 抛工具错误，
     模型看到 `Error: [CODE] message（提示：hint）`（不会重复加 "Error:" 前缀）。
   - 超时（默认 120s）、连接断开、hub 未就绪、插件卸载都会让工具调用**以可读错误结束**，不会挂死；
     断线时错误文案明确「是否生效未知，重试前先 room_read 核对」。
   - 注意：插件用裸 `ToolDefinition` 注册（不 import `@deepseek-ai/dsh-tools`，避免把 DSH 包变成
     bundle 依赖），因此**参数校验由 hub 负责**（返回 `BAD_ARG` 等），DSH 不会在调用前校验参数。
4. **deliver**：`mode:'steer'` → `agent.steer(message)`；`mode:'followup'` → `agent.followup(message)`；
   消息 `{role:'user', content:[{type:'text',text}], source:{kind:'ag-hub'}}`。
   回 `{type:'deliver_result', inputId, ok:true, applied:'steer'|'followup', messageId}`。
   - agent 未就绪 → `{ok:false, applied:null, error:{code:'NOT_READY'}}`
   - 非法 mode → `BAD_MODE`；空文本 → `EMPTY_TEXT`。
5. **事件**：只上报本 agent 的
   - `turn.started {turn, ts}`（来自 durable `session/event` 的 `turn/start`）
   - `turn.finished {turn, reason, ts}`（`turn/end`，reason 取 `reason.kind`：`completed/aborted/error/...`）
   - `status {status:'idle'|'running', ts}`（`agent/status` 变化时，重复状态去重；ready 后补发一次
     `{reason:'bootstrap'}` 初始状态；启动失败发 `{status:'error', error}`）
   - 断线期间事件进有界内存队列（500 条，满了丢最旧），重连 ready 后按序补发。
6. **清理**：全部资源用 `ctx.effect` / `ctx.on` 注册；卸载时关闭 socket、停重连/重试定时器、
   拒绝挂起工具调用、注销监听与工具、删除 `ready.json`、`handle.dispose()`。
7. **安全**：token 只在 `hello` 帧里出现，永不写日志；文件权限/日志里没有凭据。

## hub ↔ driver 协议 v1（JSONL over unix socket）

一行一个 JSON；每帧都有 `type`。协议号 `protocol: 1`。driver 是**连接方**，hub 是监听方。

### driver → hub

| type | 载荷 | 期望回应 |
|---|---|---|
| `hello` | `{protocol, plugin, agentId, agentName?, token, pid, agentDir, dshHome?}` | `hello_result` |
| `ready` | `{protocol, agentId, sessionId, resumed, recovery, cwd, pid}` | `ready_result` |
| `tool_call` | `{requestId, agentId, sessionId, tool, args}` | 稍后的 `tool_result` |
| `deliver_result` | `{inputId, ok, applied, messageId?, error?}` | 无 |
| `event` | `{event:'turn.started', agentId, sessionId, turn, ts}` / `{event:'turn.finished', …, reason}` / `{event:'status', …, status, error?}` | 无 |
| `pong` | `{ts}` | 无（回应 hub 的 `ping`） |

### hub → driver

| type | 载荷 | 说明 |
|---|---|---|
| `hello_result` | `{ok:true}` 或 `{ok:false, error:{code, message}}` | `UNAUTHORIZED`/`UNKNOWN_AGENT` 时 driver 断开重试（退避），Host 不退出 |
| `ready_result` | `{ok:true}` 或 `{ok:false, error}` | ok 后 driver 才写 `ready.json`；失败会 2s 后重发 ready |
| `tool_result` | `{requestId, ok:true, result:<JSON object>}` 或 `{requestId, ok:false, error:{code, message, hint?, retryable?}}` | 失败 → 工具错误；`message` 请写成模型可读中文，不要带 "Error:" 前缀 |
| `deliver` | `{inputId, text, mode:'steer'\|'followup'}` | 只应在收到 ready 之后投递 |
| `ping` | `{}` | driver 回 `pong`（可选） |
| `error` | `{error:{code, message}}` | driver 只记日志，不断连接 |

规则约定（与 slice-hub 对齐）：

- `tool_result.result` **必须是 JSON object**；建议带 `ok:true`。非 object 会被 driver 包成
  `{ok:true, result:<原值>, note}`（不推荐）。
- `deliver` 失败（`NOT_READY`/`DELIVER_FAILED` 等）时 hub **水位不要前进**，换新 `inputId` 重试同一批即可。
- 重连后 driver 会重发 `hello` + `ready`（sessionId 不变），hub 应把新连接重新绑定到同一 agent。
- `ready` 里的 sessionId 是 hub 必须持久化的值；下次启动该 agent 时用 `--session-id` 传回。
- 启动失败阶段可能先收到 `event status=error`（此时还没有 ready，`sessionId:null`），hub 记日志即可。
- 未知 `type`：driver 忽略并记日志（向前兼容）。

### 与 `docs/slice-1.md` 协议表的对应关系

slice-1 表定义方法名与载荷；本文档把「返回怎么带回来」定死（slice-1 写的是 `{ok}` / `由 hub 回 tool_result`）：

| slice-1 表项 | 本实现 |
|---|---|
| `hello {agentId, token}` → `{ok}` | `hello` 帧 + `hello_result {ok,...}`（多带 protocol/pid/agentDir 等诊断字段） |
| `ready {sessionId}` → `{ok}` | `ready` 帧 + `ready_result {ok,...}`（多带 resumed/recovery/cwd/pid） |
| `tool_call {requestId, tool, args}` → 由 hub 回 `tool_result` | `tool_call` 帧；hub 回 `tool_result {requestId, ok, result|error}` |
| `event {type:'turn.started'|'turn.finished'|'status', ...}` | 同名 `event` 帧，字段见上（driver 用 `event` 字段而不是 `type` 表示事件名，`type` 固定为 `'event'`） |
| `deliver {inputId, text, mode}` → `{ok, applied}` | `deliver` 帧 → `deliver_result {inputId, ok, applied, ...}` |

## 测试

```bash
# 插件联调（假 Host + 真 unix socket 假 hub，不依赖 dsh，约 8s）
node driver/test/run.mjs

# 上述 + 真 DSH Host 端到端（需要 dsh 在 PATH；不调模型、不用 API key，约 25s）
node driver/test/run.mjs --e2e
# 或者单独跑真机 e2e
node driver/test/e2e-host.mjs
```

最近一次结果（本机 macOS arm64，`dsh 0.2.2-rc.5`，Node `v20.19.6`）：

```
node driver/test/run.mjs          → RESULT: PASS (93/93)
node driver/test/e2e-host.mjs     → RESULT: PASS (32/32)
node driver/test/run.mjs --e2e    → RESULT: PASS (125/125)
```

覆盖点：

- 联调套件（93）：hello→ready、ready 标记时机、token 不落日志；hello 被拒后自动恢复；
  5 个工具注册/参数 schema/`tool_call` 转发/`tool_result` 原样返回/工具错误可读；
  deliver→followup、deliver→steer、`applied`、BAD_MODE/EMPTY_TEXT/NOT_READY；
  turn.status 事件映射与去重、过滤非本 agent 事件；断线重连（重发 hello+ready、事件补发、工具恢复、
  挂起调用不泄漏）；卸载清理（socket/timer/监听/工具/agent/ready.json、不再重连）；
  resume 成功 / resume 失败降级 / **resume 瞬时失败（agent factory 未就绪）重试而不是误建新会话** /
  create 失败重试后恢复；乱帧/坏 JSON/孤儿 tool_result 健壮性；
  hub 后起；hello 未确认时工具快速失败并可在补确认后恢复；
  launch 配置/环境契约（路径、AG_*/DSH_* 注入、不继承调用方 profile、凭据文件 YAML/JSON 与
  `AG_CREDENTIALS_FILE` 两种入口）；**web 模式**（假 `dsh` 二进制）：`dsh web:` 启动行解析/脱敏、
  端口优先级（flag > agent.json > 随机）与非法端口、`ag-web` profile 物化、ready.json web 字段合并、
  0700/0600 权限位、token 不泄露、固定端口重启复用 + 旧 cookie 仍 200、`--web-port` 覆盖、
  固定端口被占用快速失败、hub 重连重写 ready.json 后 web 字段保留、headless argv/ready 形状不变。
- 真机 e2e（32，不调模型）：`launch.mjs` 装独立 profile（base + `ag-driver-host` link 安装）、
  spawn 真 Host、插件在真 Host 内 hello→ready、**真 DSH `ctx.tools.register()` 接受全部 5 个工具**、
  真 `ctx.agents.create()`、ready 标记由 Host 写出、SIGTERM 干净退出并清理 ready 标记、
  用 `--session-id` 重启 → 真 `ctx.agents.resume()`（同一 sessionId、`resumed:true`、日志有 `agent/resumed`）、
  CLI 模式（退出码 0 + Host 存活 + `--stop-pid`）、用户 `~/.dsh` profile 未被写入；
  **真 web 模式**：`ag-web` profile（base+web-app+driver）物化、真 `dsh web` 端口可达、
  token URL→303+cookie→无 cookie 401→带 cookie 200（真 UI 壳 41KB）、插件同进程 hello→ready 且 5 工具注册、
  固定端口重启后旧 cookie 仍 200、同一 sessionId resume、CLI `--web` 的 ready 事件带 web 三字段且 token 不进 stderr/plugin.jsonl。

> 真机 e2e 刻意**不发任何 deliver**（那会触发模型调用）；「投递 → 真实模型回合 → room_say」
> 的语义由 fake-host 套件逐字节验证协议 + slice1 smoke 在真实模型上验行为。

## 与真 hub 的联调（一次性交叉验证，2026-11-23）

除了假 hub，driver 还与 slice-hub 的**真 `hub/server.mjs`** 做过一次离线交叉验证（临时 `AG_HOME`，
未调模型）13/13 PASS：

- 真 hub 启动 → CLI 注册 leader `A`（`agent.add`）→ 建会议房 `r1`；
- `driver/launch.mjs` 起真 DSH Host，真 hub 收到 `hello`→`ready`，`agents.json` 落库 `sessionId`（冷启 ≈2.1s）；
- boss 在房间层 `@A` 发言 → hub connector `deliver.sent(mode=followup)` → 插件 `agent.followup()` →
  `deliver.applied(applied=followup)` → 插件上报 `turn.started` → （本机环境无 `DEEPSEEK_API_KEY`，
  模型回合按预期以 `turn.finished(reason=error)` 结束）→ agent 回 idle；
- SIGTERM 后 hub 把 agent 置离线；用 `--session-id` 重启走真 `ctx.agents.resume`，同一 sessionId。

结论：帧形状与 `hub/server.mjs` 完全对齐；唯一环境依赖是 **hub/cli 起 launch 时要把 `DEEPSEEK_API_KEY`
放进子进程环境**（driver 不读 `~/.dsh`），否则真模型回合会像上面一样立即 `turn.finished(error)`。
完整「模型 → room_say → 消息落库」由 hub/cli 的 `scripts/slice1-smoke.sh` 在真实模型上验证。

## 已知限制 / 未验证

- **没跑真实模型回合**：driver 只保证协议与生命周期正确；模型真的调 `room_say` 回到房间由
  `scripts/slice1-smoke.sh`（hub+cli 侧）验证。
- 工具参数不在 DSH 侧校验（裸 ToolDefinition），依赖 hub 的 `BAD_ARG`；如要 DSH 侧严格校验，
  需改成 import `@deepseek-ai/dsh-tools` 的 `defineTool`，那会给 bundle 增加 DSH 包依赖，本期不做。
- 一个 agent 目录同时只应有一个 Host（重复启动会得到两个连接；会话写锁会阻止两个 Host resume
  同一 sessionId，第二个会降级 create 新会话）。hub/cli 应保证幂等。
- 未做：多 hub 客户端并发、背压、事件吞吐压测；Windows（unix socket / 进程组语义未验）。
- Host 崩溃后重启：插件靠 `AG_SESSION_ID` → `ctx.agents.resume()` 接回（真机 e2e 已验证），
  但「回合中途崩」的恢复语义见 `docs/validation-recovery.md`；driver 不额外做会话修复。

## 隔离性

- 每个 agent 一个独立 `DSH_HOME = <agentDir>/dsh-home`、独立 `DSH_AGENTS_HOME`、独立 profile `ag`；
  插件以 `link:` 装进该 profile，不装进用户 `~/.dsh`。
- 启动前会删掉继承来的 `DSH_PROFILE` / `DSH_PROFILE_DIR` / `DSH_AGENT_PRESET` / `AG_*`，避免串环境。
- 真机 e2e 检查了用户 `~/.dsh/profiles/*/package.json` 均不含 `ag-driver-host`（E2E.6）。
- 插件日志/ready 标记/host 日志都在 `<agentDir>/` 下；token 不落盘。
