# 验证：DSH 网关（`dsh web`）能不能被外部程序长期驱动、并拿到 steer

- 日期：2026-11-22
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`，外部驱动脚本跑在 `node v20.19.6`
- 范围：只验 `dsh web` 的 Typert API Gateway（不是 ACP），问题见下
- 产出：`spike/gateway/`（`run-e2e.mjs`、`mcp-server.js`、`logs/`）+ 本文
- 未改动：`~/.dsh`、`hub/`、`web/`、`runtime/`、其他文档

## 0. 结论速览

| # | 验证项 | 结论 | 证据 |
|---|---|---|---|
| 1 | 网关能不能被外部进程连上、长期驱动 | **能**。`dsh web --no-open` 后，外部进程用「启动 URL 的 token → cookie」走 HTTP JSON-RPC；一次启动后可反复建会话/发回合；浏览器 cookie 是同 `DSH_HOME` 下的 30 天持久 cookie | §2、§6；`logs/latest.log` A/E 段 |
| 2 | 建会话 → 发一轮 → 回合中 steer → 收改口输出 → 正常结束 | **能**。`session/prompt` 原生支持 `mode:"steer"`；实测注入项进入当前回合（queue 显示 `placement:"steering"`），同一回合内模型从数数改口 `STEERED`，`turn/start` 仍只有 1 个，之前的数字输出保留在历史 | §4；`logs/latest.log` B 段；38/38 断言 |
| 3 | 同一网关多会话 + 事件流区分会话 | **能**（HTTP 路径）。两个会话并发分别回 `alpha` / `beta`；`session/list` 同时列出；`session/events` 按 sessionId 隔离。WS `/api/remote.mux` 握手/鉴权已验证，但完整 `session/follow` 流帧未跑 | §5；`logs/latest.log` C 段 |
| 4 | 能不能按会话挂平台 MCP 工具 | **没有 per-create 的 `mcpServers` 入口**；但**可以按会话通过 `agentPreset` 挂**：给平台 profile 里注册一个带 `dsh-mcp-client` 的 preset，`session/create` 选该 preset，实测 `minimal`（已挂）能调 `mcp__platform__ping`，`standard`（未挂）没有该工具。平台需要自带 web profile/preset | §6；`logs/latest.log` D 段 |
| 5 | 鉴权怎么走 | 启动时打印的 URL 带**一次性进程 token**；`GET /?token=`（浏览器）或 `GET /connect?token=&interactions=none`（API）换成 **签名 cookie**；之后所有 `/api` 和 WS 都用 cookie。**不支持 Authorization 头**，跨站 Origin 403。浏览器 cookie 30 天、同 `DSH_HOME` 下跨进程重启有效；`/connect` 的 API cookie 绑定 Peer/socket，重启失效；重启后 token 也失效 | §2、§6；`logs/latest.log` A/E 段 |

**一句话结论：DSH 的 Web 网关可以当外部驱动通道，而且它是目前唯一能拿到 steer 的 DSH 口子（ACP 没有）。** 代价是它绑定 `dsh web` 这个应用、用的是 DSH 内部生成的 Typert 契约（不是 ACP 标准），鉴权是 token/cookie，MCP 要提前做进 profile/preset。详见 §8 的取舍与建议。

---

## 1. 网关是什么、接口长什么样

`dsh web` 是 DSH 的浏览器 GUI。它的 Host 侧有一个 **Typert API Gateway**，把业务服务标记为 `@Remote` 的方法暴露成 `/api` 上的调用；文档在安装目录：

```console
$ DSH=/Users/jinchao.chen/.local/share/fnm/node-versions/v24.14.0/installation/lib/node_modules/@deepseek-ai/dsh
$ ls "$DSH/docs/api-gateway.md"
.../docs/api-gateway.md
```

要点（`docs/api-gateway.md` 原文归纳）：

- 端点：`POST /api/<namespace>/<method>`，body 是 Connection RPC 信封（见下）；
- 流式方法（如 `session/follow`）走 `/api/remote.mux` 的 WebSocket；
- 每个请求都要先过浏览器信任（Host/Origin）和 cookie 鉴权。

协议不是手写的，而是从 Host 源码生成到各包的 `lib/typert.host.js`（strict codec 也在这里）。驱动方必须按这份 contract 构造请求；本轮用到的 `session/*` 方法都可以从下面这个文件里核对：

```console
$ F=$DSH/node_modules/@deepseek-ai/dsh-api-session-controller/lib/typert.host.js
$ grep -o "'session/[a-zA-Z]*'" "$F" | sort -u
'session/attachment'
'session/cancel'
'session/canOpenWorkspacePath'
'session/control'
'session/create'
'session/events'
'session/follow'
'session/fork'
'session/initializeDefaultModel'
'session/list'
'session/modelCatalog'
'session/observeEvent'
'session/observeProjections'
'session/observeState'
'session/openWorkspacePath'
'session/page'
'session/projections'
'session/prompt'
'session/rename'
'session/search'
'session/selectModel'
'session/state'
'session/title'
'session/updateQueue'
'session/wait'
'session/workspacePathApplications'
```

（注意：**没有 `session/close` / `session/delete`**；关闭只能是平台不再使用该会话，或结束 `dsh web` 进程。）

### 1.1 请求信封

`POST /api/<method>` 的 body（`type` 必须是 `client-request`，`rpcId` 由调用方生成，`payload` 里再包一层 `args`）：

```json
{
  "type": "client-request",
  "rpcId": "<uuid>",
  "method": "session/create",
  "payload": { "args": { "request": {} } }
}
```

成功响应：

```json
{ "type": "server-response", "rpcId": "<同一个 uuid>",
  "result": { "ok": true, "value": { ... } } }
```

失败响应里是 `{ok:false, error:{code,message,details}}`。

### 1.2 关键方法的参数 contract（从 `typert.host.js` 提取，原文见 `spike/gateway/logs/descriptor-snippets.txt`）

`session/prompt` 的 `mode` 原生支持 `queue | steer`：

```console
jsonSchema: {"type":"object","properties":{"requestId":{"type":"string",...},"sessionId":{"type":"string"},
  "mode":{"type":"string","enum":["queue","steer"]},
  "content":{"type":"array",...}},"required":["requestId","sessionId","mode","content"],...}
```

`session/create` 只有四个字段（**没有 `mcpServers`**）：

```console
jsonSchema: {"type":"object","properties":{"workspaceId":{...},"cwd":{...},
  "sessionId":{...},"agentPreset":{...}},"required":[],"additionalProperties":true}
```

`session/state` 的 queue item 会标 `placement: queued | steering | context`：

```console
jsonSchema: {... "queue":{"oneOf":[{"type":"null"},{"type":"array","items":{"type":"object",
  "properties":{"id":{"type":"string"},"placement":{"type":"string","enum":["queued","steering","context"]},...
```

`session/follow` 是 `mode: 'stream'` 的每会话事件流（完整流帧本轮未跑，只验证了 WS 可达+鉴权）。

---

## 2. 启动与鉴权（对应验证项 1、5）

### 2.1 启动一个隔离实例

不碰用户 `~/.dsh`：`DSH_HOME` 指向临时目录；`DEEPSEEK_API_KEY` 从环境变量或用户现有凭据文件读进内存注入（不落盘）。

```console
$ DSH_HOME=$(mktemp -d) DEEPSEEK_API_KEY=sk-... \
    dsh web --no-open --host 127.0.0.1 --port 0
dsh web: http://127.0.0.1:<port>/?token=<REDACTED>
```

- 启动行里那串 token 是**进程级一次性 token**，只在启动时打印；
- `--no-open` 不弹浏览器；`--port 0` 由 OS 选空闲端口；
- 外部进程不需要 TTY、不需要浏览器，普通 `fetch` 即可。

### 2.2 token → cookie

浏览器路径（结果是 30 天持久 cookie）：

```console
$ curl -i "http://127.0.0.1:<port>/?token=<TOKEN>"
HTTP/1.1 303 See Other
location: ./
set-cookie: dsh-auth-<authority-hash>=v1.<base64-payload>.<signature>; Max-Age=2592000; Path=/; HttpOnly; SameSite=Strict
```

API 路径（`/connect` 还给 mux 目的地，同样下发 cookie）：

```console
$ curl -i "http://127.0.0.1:<port>/connect?token=<TOKEN>&interactions=none"
HTTP/1.1 302 Found
location: ./api/remote.mux
set-cookie: dsh-auth-<authority-hash>=v2.<base64-payload>.<signature>; Max-Age=2592000; Path=/; HttpOnly; SameSite=Strict
```

两种 cookie 的差别（实测）：

| cookie | 用途 | 跨进程重启 |
|---|---|---|
| 浏览器 cookie（`/` 或 `/?token=` 换） | 可调所有 `/api`（脚本实测 `session/list` 200） | **有效**（同一 `DSH_HOME`：签名密钥持久化在临时 home 的 `.credentials.yaml`） |
| API cookie（`/connect?token=` 换） | 可调所有 `/api`；绑定一个 API Peer/socket | **失效**（Peer 随进程结束；重启后 401） |

这解释了两条实际使用方式：

- 长期驱动：拿到浏览器 cookie 后持久化它，重启 `dsh web` 后继续用（但 **token 换了**，cookie 还在；cookie 过期或换 `DSH_HOME` 才需要新 token）；
- 一次性脚本：用 token 走 `/connect`，进程内用完即弃。

### 2.3 认证/信任的硬规则（脚本实测）

| 请求 | 结果 |
|---|---|
| 无 cookie 调 `/api/session/list` | `401` |
| 只有 `Authorization: Bearer ...`、无 cookie | `401`（**不支持 Authorization 头换 token**） |
| 带 cookie，但 `Origin: http://evil.example` | `403`（浏览器信任 fence） |
| 带 cookie，正常 loopback Host | `200` |
| WS `/api/remote.mux` 带 cookie | `HTTP/1.1 101 Switching Protocols` |
| WS `/api/remote.mux` 无 cookie | `HTTP/1.1 401 Unauthorized` |

---

## 3. 怎样把「回合进行中插话」跑出来

一条独立的回合需要：

1. `session/create`（建会话；可带 `cwd` 和 `agentPreset`）；
2. `session/prompt`（`mode:'queue'`，返回 `{accepted:true}`，**不等回合结束**）；
3. 回合运行中再 `session/prompt`（`mode:'steer'`，返回 `{accepted:true}`）；
4. `session/state` 能看到注入项 `placement:'steering'`；
5. `session/wait` 等到 `reason:'idle'`，`session/events` 回放整轮事件。

本轮用 `spike/gateway/run-e2e.mjs` 把这套流程和另外 4 组验证一起跑：**38/38 断言通过**（`RESULT: PASS`）。命令：

```console
$ node spike/gateway/run-e2e.mjs
...
RESULT: PASS (38/38)
logs: spike/gateway/logs/run-<timestamp>.log  # 本轮已冻结为 logs/latest.log
```

关键原始日志（`spike/gateway/logs/latest.log` B 段）：

```console
[check] PASS session/create 拿到 sessionId :: <session-id>
[check] PASS session/prompt(queue) 返回 accepted=true :: {"accepted":true}
[check] PASS 回合真的在跑（session/state.running=true） :: {"cursor":5,"active":true,"running":true,"queue":[],"pendingInput":[]}
[check] PASS session/prompt(mode=steer) 返回 accepted=true :: {"accepted":true}
[check] PASS 注入项在队列里标记 placement=steering :: [{"id":"a3342c17-...","placement":"steering","rpcId":"144f2995-...","content":[{"type":"text","text":"停止数数。只回复一个词：STEERED，不要解释。"}]}]
[check] PASS 回合正常结束（wait.reason=idle） :: reason=idle
[check] PASS steer 输入真的进入同一回合（user/message 且 rpcId 对应）
[check] PASS 插入后仍只有一个 turn（没有重启回合） :: turnStarts=1
[check] PASS 插入前的部分工作保留在历史里（第一段数字输出仍在） :: chars=291
[check] PASS 模型改口输出 STEERED :: "STEERED"
[check] PASS 回合正常结束（turn/end completed） :: [{"kind":"completed"}]
```

### 3.1 为什么能说「插入生效且工作没丢」

从 `session/events` 的同一条回合记录（不是靠模型自述）核对：

- `turn/start` 整个会话只有 **1 个**，注入没有重启回合；
- 注入的 user message 的 `source.rpcId` 与 steer 请求的 `requestId` 完全一致（证明是同一请求进了同一回合，不是重发/新回合）；
- 回合内 assistant 消息有 **2 条**：第一条是注入前的数字输出（291 字符，`1\n2\n3...` 保留在历史），第二条是改口后的 `STEERED`；
- `turn/end` 的 reason 是 `{kind:"completed"}`，正常结束。

对应 `session/wait` 的返回：`reason:"idle"`，最后一条 assistant 文本是 `"STEERED"`。

---

## 4. 多会话与事件区分（验证项 3）

`run-e2e.mjs` C 段原文：

```console
[check] PASS 两个会话创建成功且 id 不同 :: <session-A> / <session-B>
[check] PASS 会话 A 输出 alpha :: ["alpha"]
[check] PASS 会话 B 输出 beta :: ["beta"]
[check] PASS session/list 同时列出两个会话 :: items=4
[check] PASS 事件流按会话区分（A 不含 beta，B 不含 alpha）
```

补充：

- 两个会话是**并发**发 `session/prompt` 的（同一条 `dsH web` 进程），互不阻塞；
- `session/events` 的参数是 `address:{kind:'session', sessionId}`，返回的记录只属于该会话；
- 实时流式版本是 `session/follow`（`mode:'stream'`，每会话一条），走 `/api/remote.mux` WebSocket。本轮只验证了 mux 的握手（有 cookie 101 / 无 cookie 401）和该方法的 descriptor，**完整流帧协议未验证**——外部驱动用 `session/events` + `session/wait` 轮询已经够用（本轮 steer 验证就是这么做的）。

---

## 5. 按会话挂平台 MCP（验证项 4）

### 5.1 结论：没有 per-create 的 `mcpServers`，要按会话挂就做 preset

证据（脚本 B 段）：

```console
[check] PASS session/create 的请求 schema 没有 mcpServers 字段 :: descriptor checked
[check] PASS 传 mcpServers 会被忽略（请求成功但响应里没有 MCP 配置） :: {... "value":{"sessionId":"session-<id>","agentPreset":"standard"}}
```

即 `session/create` 只有 `workspaceId/cwd/sessionId/agentPreset`；多传的 `mcpServers` 会被非 strict codec 吃掉，不会生效。

可行的「按会话」挂法是：**把平台 MCP 做成一个 agent preset 的插件行**，创建会话时用 `agentPreset` 选它。`validation-nested.md` 已经证明 `@deepseek-ai/dsh-mcp-client` 这个行可以把 stdio MCP 的工具挂进 Agent；本轮在临时 profile 里把 shipped 的 `minimal` preset 复制一份并追加 MCP 行（不改用户配置）：

```yaml
# 临时 DSH_HOME/profiles/web/cordis.patch.yml（脚本自动生成）
- id: preset-minimal
  config:
    id: minimal
    order: 3
    plugins:
      # ...（shipped minimal.patch.yml 的全部 plugins）
      - id: mcp-platform
        name: '@deepseek-ai/dsh-mcp-client'
        config:
          serverName: platform
          transport: stdio
          command: <node>
          args: ['<repo>/spike/gateway/mcp-server.js']
          env:
            AG_MCP_LOG: <临时目录>/mcp.log
```

实测（`run-e2e.mjs` D 段）：

```console
[check] PASS minimal preset 会话能调到平台 MCP（最后回复 pong） :: "pong-from-platform-mcp"
[check] PASS MCP server 侧真的收到 tools/call ping :: [{"event":"initialize",...},{"event":"tools/list"},{"event":"tools/call","name":"ping","arguments":{}}]
[check] PASS standard preset 会话没有该 MCP 工具（最后回复不含 pong） :: "工具 `mcp__platform__ping` 在本会话的工具列表中不存在..."
```

**给平台的含义**：平台要自己带一个 DSH web profile（或 profile patch），里面预注册「带平台 MCP 的 preset」；leader/worker 会话用 `session/create {agentPreset:"<平台 preset>"}` 创建。这样 MCP 是**按会话**的（不同 preset 的会话工具面不同），但不能在 create 时动态声明任意 MCP server。

> 另一条路是 `mcp-manager` 的全局配置（影响所有会话，见 DSH `dsh-mcp-manager` README）；它不满足「按会话」，且本轮自动脚本没有覆盖，标为**未验证**。

---

## 6. 长跑能力：进程重启后的 cookie 与会话（验证项 1 的延伸）

`run-e2e.mjs` E 段实测（同一 `DSH_HOME`、同一端口重启 `dsh web`）：

```console
[check] PASS 重启前同会话记得上一轮（答 pong-from-platform-mcp）
-- 已停止 dsh web，重新启动（同一 DSH_HOME / 同一端口）--
[check] PASS 重启后旧 token 失效（401）
[check] PASS 重启后浏览器 cookie 仍可用（同一 DSH_HOME，签名密钥持久化） :: status=200
[check] PASS 重启后 /connect 的 API cookie 失效（Peer/socket 已随进程结束） :: status=401
[check] PASS 重启后新 token 能换新浏览器 cookie :: status=303
[check] PASS 重启后会话恢复并记得上一轮（答 pong-from-platform-mcp）
```

推论与边界：

- **长期驱动可以这样做**：启动时抓一次 token → 换浏览器 cookie → 持久化 cookie；之后反复 `session/create` / `session/prompt` / `session/state` / `session/events`。`dsh web` 重启后 cookie 继续可用（只要 `DSH_HOME` 不变），会话冷启动时 `session/prompt` 会自动把它拉起来（实测重启后 prompt 冷会话能答出上一轮）。
- **token 是每进程的**：重启后旧 token 401；要拿到新 token 只能读新进程的启动输出（或日志）。如果丢失 cookie 且拿不到启动 token，就回不去了（没有别的换 cookie 接口）。
- **只有约 20 秒的验证**：没有做数小时压测、没有测 4+ 会话并发、没有测 token/cookie 过期（30 天）——**未验证**。

---

## 7. 与 `dsh --profile acp` 的对比（给选通道用）

| 维度 | ACP（`dsh --profile acp`） | 网关（`dsh web`） |
|---|---|---|
| steer（回合内插入） | ❌ `session/steer` `-32601`；in-flight 再 prompt `-32602`（`docs/runtime-delivery.md §A`） | ✅ `session/prompt {mode:"steer"}`，实测生效 |
| 协议性质 | ACP v1（标准形状，DSH 官方适配） | `dsh web` 内部 Typert API，contract 由 DSH 版本生成 |
| 进程模型 | 一个 `dsh --profile acp` 子进程，stdio JSON-RPC | 启动整个 `dsh web`（含 UI/前端），外部走 HTTP/WS |
| 鉴权 | 本地 stdio，无鉴权 | token → cookie（Host/Origin 信任 fence；cookie 30 天） |
| 建会话 | `session/new {cwd, mcpServers}`，**可直接按会话声明 MCP** | `session/create {cwd, agentPreset}`；MCP 要预设进 profile/preset |
| 发/收 | `session/prompt` + `session/update` 通知 | `session/prompt` + `session/events`/`session/wait`（实时用 `session/follow` WS） |
| 打断 | `session/cancel`（`cancelled` 结算） | `session/cancel`（同样可用） |
| 恢复 | `session/resume` | 冷会话 `session/prompt` 自动拉起（无独立 resume 方法） |
| 关闭 | `session/close` | **无 close/delete**；只能弃用或结束进程 |
| 稳定性风险 | 低（标准协议，已在本项目验证） | pin DSH 版本；Typert contract 随版本变；web profile 组合要平台维护 |

### 建议

1. **如果产品接受「DSH 只排队/打断、不做 steer」**：继续用 ACP。它更标准、更轻、已经有 `runtime/dsh.js` 的完整实现，MCP 还能按会话直接声明。
2. **如果 DSH 也必须能 steer**（例如boss在房间里要立刻插话、又不想中断当前工作）：**网关是唯一已暴露的路径，本轮验证可行**。建议按下面的方式接入，而不是把 hub 直接拼到 DSH 内部 API 上：
   - 在 hub 侧新增一个 `dsh-gateway` RuntimeAdapter（与现有 `dsh` ACP adapter 同级），实现既有的五原语：`createSession→session/create`、`send→session/prompt(mode)`、`interrupt→session/cancel`、`status→session/state`、事件→`session/events`/`session/wait`（可选 WS `session/follow`）；
   - steer 能力在 capability 里声明为 `true`（ACP adapter 仍为 `false`）；
   - 平台自带 DSH web profile/preset，把平台 MCP 行预注册进去；
   - 启动时抓 token、换 cookie 并持久化（cookie 30 天；token 仅启动可用）；
   - **pin DSH 版本**（本轮 0.2.2-rc.5），把 `typert.host.js` 的 `session/*` contract 加入回归测试；升级 DSH 时先跑 `spike/gateway/run-e2e.mjs`。
3. 不建议把网关当作唯一通道：ACP 更干净，且已经验证过 leader/worker/画布等链路；可以让网关作为 **DSH 的「steer 模式」驱动**，与 ACP 并存、按会话/房间需要选择，等网关适配器稳定后再评估是否统一。

---

## 8. 环境与沙箱说明

- 本任务在受限沙箱里跑：`~/.dsh` 只读，因此**所有验证都用临时 `DSH_HOME`**；没有写入用户的 profile/session/credentials（`spike/gateway/run-e2e.mjs` 会把临时目录建在 `$TMPDIR`，默认跑完删除）。
- 凭据：优先读 `DEEPSEEK_API_KEY` 环境变量；没有就**只读**从 `~/.dsh/.credentials.yaml` 取到内存、注入子进程 env（不打印、不落盘）。`~/.dsh/.credentials.yaml` 的 mtime 未被本任务改变。
- 没有碰用户正在跑的 `dsh web`（默认 3080）；验证实例用随机端口（见 `logs/latest.log`）。
- **未验证**：网关在非 loopback/TLS/远程部署下的行为（`docs/api-gateway.md` 与 web-app README 有路径，但本轮只测本机 loopback）；完整 `session/follow` WebSocket 流帧；4+ 会话并发；审批（approval）链路；数小时长跑与 cookie 过期。
- 沙箱里 DSH 的 shell 工具本身会撞嵌套沙箱（`sandbox_apply: Operation not permitted`），所以验证都用模型对白 + 平台 MCP 完成，没有依赖 agent 跑 shell。这不影响网关本身。

---

## 9. 复跑命令

```bash
# 一键跑全部 38 项（约 15–20 秒，花少量 token）
node spike/gateway/run-e2e.mjs
# 或：
DEEPSEEK_API_KEY=sk-... node spike/gateway/run-e2e.mjs
# 保留临时 DSH_HOME 排查：
node spike/gateway/run-e2e.mjs --keep-temp
```

日志与汇总：

- `spike/gateway/logs/latest.log`：最近一次完整 console 原文
- `spike/gateway/logs/latest-summary.json`：38 项断言 + 每项的原始响应体（token/cookie 值已脱敏）
- `spike/gateway/logs/descriptor-snippets.txt`：从安装目录提取的 `session/*` contract 片段
- `spike/gateway/README.md`：脚本用法、隔离方式与已知限制

如果只想手工确认 auth：

```bash
DSH_HOME=$(mktemp -d) DEEPSEEK_API_KEY=sk-... dsh web --no-open --host 127.0.0.1 --port 0
# 从输出取 http://127.0.0.1:<port>/?token=<TOKEN>
curl -i "http://127.0.0.1:<port>/?token=<TOKEN>"          # 303 + Set-Cookie（浏览器 cookie）
curl -i "http://127.0.0.1:<port>/connect?token=<TOKEN>&interactions=none"  # 302 ./api/remote.mux
curl -H "Cookie: <上面的 cookie>" -H 'Content-Type: application/json' \
  -d '{"type":"client-request","rpcId":"1","method":"session/list","payload":{"args":{"_request":{}}}}' \
  "http://127.0.0.1:<port>/api/session/list"
```
