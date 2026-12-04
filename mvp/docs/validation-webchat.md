# 验证：用「带 web UI 的 profile」起 Host，复用 `dsh web` 作为 leader 一对一聊天界面

- 日期：2026-11-24
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`（Node `v20.19.6`，pnpm `10.33.2`）
- 范围：只验「Host 用带 web UI 的 profile 启动、`dsh web` 直接当 leader 聊天界面」这条路径；
  不实现生产代码、不改 `driver/`、`hub/`
- 产出：`spike/webchat/`（`run-e2e.mjs` 39 项断言 + `logs/` + `evidence/`）+ 本文
- 未改动：用户 `~/.dsh`（只读取模型凭据）、用户正在跑的 3080、`driver/`、`hub/`、其他文档
- 关联：[`runtime-gateway.md`](runtime-gateway.md)（`dsh web` 的地址/token/cookie 与 `POST /api/...` 信封）、
  [`driver/README.md`](../driver/README.md)（插件与 hub 协议 v1）、[`spike/webchat/README.md`](../spike/webchat/README.md)（复跑）

## 0. 结论速览（三栏：能 / 不能 / 未验证）

### 能（本轮实测，39/39 断言通过）

| # | 结论 | 证据（命令 / 原始输出） |
|---|---|---|
| 1 | **`ag-web` profile 可以 = shipped `web` 模板 + 我们的 driver 插件**，`dsh --profile ag-web` 能 boot 展开的树同时含 web app / api gateway / `ag-driver-host` 三部分 | `dsh ag-web --from-default-profile web --dump-config` → exit 0；`dsh plugin --profile ag-web add driver/plugin` → exit 0；profile `package.json` bundles = `["@deepseek-ai/dsh-base","@deepseek-ai/dsh-web-app","ag-driver-host"]`；compose 树 `# == @deepseek-ai/dsh-web-app`（第 413 行）… `- id: ag-driver-host`（第 1289 行）。§2、`evidence/dump-config.txt`、`evidence/profile-package.json` |
| 2 | **一个 Host 进程同时是 web 应用**：启动后打印 `dsh web:` 地址 + 一次性 token，随机 loopback 端口 | `dsh --profile ag-web --no-open --host 127.0.0.1 --port 0`；`[check] PASS B.2 … url=http://127.0.0.1:58418/?token=<redacted> port=58418 tokenLen=43`。§3 |
| 3 | **插件在这个组合下正常激活**：真 Host 内 hello→ready（protocol=1、token 正确）、注册 5 个工具、创建 agent 会话、写 `ready.json` | `[check] PASS B.3 … hello={"type":"hello","protocol":1,"plugin":"ag-driver-host",…}`；`PASS B.4 … sessionId=ag-a_web-mwu32vsb-5a0b9d`；`PASS B.5 … tools=["room_read","room_say","thread_say","room_enter","room_leave"]`。§3、`evidence/plugin.jsonl` |
| 4 | **插件创建的会话在 web 的会话列表里可见**（`agentAvailable=true`，cwd 正确） | `PASS C.3 … found=true agentAvailable=true cwd=…/agents/a_web/work`；`session/list` 原始响应里 `{"sessionId":"ag-a_web-mwu32vsb-5a0b9d","agentAvailable":true,…}`。§4 |
| 5 | **token→浏览器 cookie 可登录，web UI 壳能加载**：`GET /?token=` → 303 + 30 天 HttpOnly/SameSite=Strict cookie；带 cookie `GET /` → 200 `text/html` 41,120 字节 | `PASS C.1 … status=303 cookie={"name":"dsh-auth-…","attributes":"Max-Age=2592000; … HttpOnly; SameSite=Strict"}`；`PASS C.1b … status=200 type=text/html; charset=utf-8 bytes=41120`；`PASS C.2 无 cookie 401`。§4 |
| 6 | **「用户在网页里打字」= agent 收到并回复**：网页侧 `session/prompt` 被接受，用户消息带 rpcId 进历史，模型回复出现在会话历史 | `PASS C.4 … accepted=true turnStarts=1 turnEnds=1`；`PASS C.5 … userRpcIdMatched=true lastAssistant="WEBOK"`。§4 |
| 7 | **平台 deliver(steer) 能插进「网页发起的回合」**：同一回合内注入、不重启回合、插入前输出保留、模型改口 | `PASS D.2 … deliver_result={"ok":true,"applied":"steer",…}`；`PASS D.3 turnStarts=1`；`PASS D.4 steerSourceKind=ag-hub`；`PASS D.5 lastAssistant="PLATFORM-STEERED"`；`PASS D.6 assistantCount=2 firstChars=491`。§5 |
| 8 | **反向也成立：平台 followup 起回合时，网页 steer 能插进同一个回合** | `PASS D.7 … {"ok":true,"applied":"followup"}`；`PASS D.9 turnStarts=1 webSteerSeen=true`；`PASS D.10 lastAssistant="WEB-STEERED"`；`PASS D.11 turn1Ends=[{"kind":"completed"}] turn2Ends=[{"kind":"completed"}]`。§5 |
| 9 | **两个 leader Host 互相隔离**：各自独立 `DSH_HOME`、独立端口、各自 `session/list` 只看到自己的会话 | `PASS E.1 portA=58418 portB=58454`；`PASS E.2 listB=["ag-b_web-…"] listA=["ag-a_web-…"]`。§6 |
| 10 | **不碰用户环境**：用户 `~/.dsh` profile 列表与 `web` profile `package.json` 哈希前后不变、无 `ag-web` 目录；用户 3080 前后都是 401 鉴权态 | `PASS E.3 profilesBefore=profilesAfter=[".DS_Store","demo","headless","node_modules","rescue","web"] hashSame=true`；`PASS E.4 3080 before=401 after=401 ourPorts=58418,58454`。§6 |
| 11 | **Host 重启后同一会话还在，网页列表仍能看到**；固定端口重启旧 token 失效但旧浏览器 cookie 仍有效（用户不用重新登录） | `PASS F.2 resumed=true before=after=ag-a_web-mwu32vsb-5a0b9d`；`PASS F.3 sessionIds=["ag-a_web-…"]`；`PASS F.4 oldToken=401 oldBrowserCookie=200`。§7 |
| 12 | **代价可量化且小**：每 leader 多 1 个 loopback 端口；启动比现在的 `ag` profile 热启动多约 0.7–1.2 s；RSS 约 +127 MB | `PASS F.6 agWeb cold=1991ms warm=2144ms \| ag cold=1414ms warm=1416ms \| delta(warm)=728ms`；基线 RSS 353 MB vs 带 web 480 MB。§8 |

> **一句话回答：能。** 让 Host 用 `ag-web`（shipped web 模板 + 我们的插件）启动，同一条 `dsh --profile ag-web …`
> 进程就同时是平台 Host 和 `dsh web`；把启动行里的 URL 交给 leader，用户在自己浏览器里就能和这个 agent 一对一聊天，
> 平台侧插件通道（deliver/steer/followup + 工具）照常工作，两边输入在同一会话里交错而不互相踢掉。
> 因此**不需要自己写 chatbox**，只需要给 `driver/launch.mjs` 加「web bundle + web 启动参数 + 解析 URL/token」三件事（§9）。

### 不能（本轮实测到的限制 / 失败）

| # | 不能 / 失败点 | 证据与性质 |
|---|---|---|
| 1 | **本机默认 `deepseek-official` 路由跑不了真实回合**：`DEEPSEEK_API_KEY` 被上游判 `402 Insufficient Balance`，所以默认路由下 5 条「模型回复」断言失败（34/39），其余 34 条全过 | `logs/run-2026-11-24T02-36-21-934Z.log`：`[check] FAIL D.11 … turn1Ends=[{"kind":"error","error":{"message":"Insufficient Balance (request_id: …)","code":"QUOTA","status":402}}]`，末尾 `HINT: DEEPSEEK_API_KEY 余额/配额不足（QUOTA/402）…换 --model-route opencode`。**是凭据环境问题，不是 profile 组合问题**；换 opencode-go 路由后同一脚本 39/39 |
| 2 | **端口变了，用户浏览器旧 cookie 就失效**：cookie 名里带 authority-hash（`dsh-auth-<authority-hash>`），Host 换端口重启后旧 cookie 读不到 → 401 | `PASS F.5 … oldPort=58418 newPort=58464 oldCookieOnNewPort=401`；固定端口重启时 `PASS F.4 … oldBrowserCookie=200`。**结论：想「用户不用重新登录」必须给每个 leader 固定端口**（或每次重启重发新 URL） |
| 3 | 已知边界（沿用 `docs/runtime-gateway.md` / 单写者锁结论，**本轮未重验**）：另一个进程的 `dsh web` 不能事后连上已在跑的会话；`dsh web` 没有 `session/close`、`session/delete` | 不是本组合的缺陷，正是「必须让 Host 本身是 web」的原因；本轮做法已经绕开它 |

### 未验证

1. **真人浏览器点击操作**：本轮用 `POST /api/session/{prompt,state,events}` 等价模拟「在网页里打字」；UI 壳 200/41 KB 已验证，但前端渲染、滚动、输入框行为没做浏览器自动化。
2. **规模与长跑**：只测 2 个 leader Host 并发、单会话 3 个真实模型回合、单机约 30 秒；没测 10+/100+ leader、数小时常驻、cookie 30 天过期、多标签页并发输入与背压。
3. **审批 / question 交互**：`approval` / `question`（网页弹窗）链路没测；本轮提示词显式「不要调用任何工具」。
4. **网页回合里调用平台工具**（`room_say` 等 → `tool_call` → hub → `tool_result`）：工具注册已被真 Host 验证（B.5），插件侧工具调用语义由 `driver/test/` 覆盖；但「模型在网页回合里主动调平台工具再回房间」没在真模型上跑。
5. **非 loopback / TLS / 远程部署**、Windows。
6. **DSH 升级回归**：`dsh web` 是内部 Typert contract（`/api/session/*`、cookie 名、`dsh web:` 启动行、`--port` 参数），必须 pin `0.2.2-rc.5`；升级后要复跑本 spike。
7. **模型路由本身**：本轮用 opencode-go 路由拿到真实回复（见 §0 不能 #1、§11）；`deepseek-official` 路由真实回合在本机因余额不可验。

---

## 1. 问题与判断依据

平台原意（task-25）：**聊需求就在 leader 自己的客户端里聊（`dsh web`），平台只记录结论**，不要平台自己写 chatbox。

已知约束（`docs/runtime-gateway.md` §6、`driver/README.md`）：一个 DSH 会话有**单写者锁**——会话被某个 Host 进程持有后，
另一个进程的 `dsh web` 不能事后连上去；`dsh web` 也没有「把已有会话挂给另一个前端」的接口。
所以只有两种可能：

- ❌ Host 用现在的 `ag` profile（只有 base + 插件）启动，之后再开一个 `dsh web` 去看那个会话 —— 单写者锁不允许；
- ✅ **Host 进程本身就是 web 应用**（profile 里同时有 web app 和插件），前端和后端在同一个进程里 —— 本轮验证的就是这条。

机制上这件事是「profile 组合」问题，DSH 的 profile 就是一组 bundle 的 patch 叠加：

```console
$ dsh --help | head -12
dsh: boot a DeepSeek Harness profile — an ordered stack of plugin-bundle patch
layers under your own overrides.
  dsh web                                   boot the web profile (same as: dsh --profile web)
  dsh plugin --profile tui add <package>    install a plugin into the tui profile
```

shipped `web` 模板的 bundle 列表（安装目录 `@deepseek-ai/dsh-official-bundles`）：

```ts
web: { bundles: ['@deepseek-ai/dsh-base', '@deepseek-ai/dsh-web-app'] },
```

所以「web profile + 我们的插件」= `['@deepseek-ai/dsh-base', '@deepseek-ai/dsh-web-app', 'ag-driver-host']`。

---

## 2. 做法：造 `ag-web` profile（独立 `DSH_HOME`）

一键脚本干这三步（`spike/webchat/run-e2e.mjs` 的 `prepareAgWebProfile()`）：

```console
# 0) 独立 DSH_HOME（不碰用户 ~/.dsh）
$ export DSH_HOME=/tmp/agwebchat-XXXX/dsh-home-a
$ export DSH_AGENTS_HOME=$DSH_HOME/agents-home

# 1) 从 shipped web 模板初始化 profile（--dump-config 是 boot-free 的，会先落 profile 再打印组合树）
$ dsh ag-web --from-default-profile web --dump-config > /dev/null
$ cat $DSH_HOME/profiles/ag-web/package.json
{
  "name": "dsh-profile-ag-web",
  "private": true,
  "dependencies": {},
  "dsh": {
    "profile": {
      "bundles": [
        "@deepseek-ai/dsh-base",
        "@deepseek-ai/dsh-web-app"
      ]
    }
  }
}

# 2) 用与 driver/launch.mjs 完全相同的命令把我们的插件装进同一个 profile
$ dsh plugin --profile ag-web add <repo>/driver/plugin
dependencies:
+ ag-driver-host link:/…/agent-group/driver/plugin
Done in <N>ms using pnpm v10.33.2
$ cat $DSH_HOME/profiles/ag-web/package.json
{
  "name": "dsh-profile-ag-web",
  "private": true,
  "dependencies": { "ag-driver-host": "link:/…/agent-group/driver/plugin" },
  "dsh": { "profile": { "bundles": [
      "@deepseek-ai/dsh-base", "@deepseek-ai/dsh-web-app", "ag-driver-host"
  ] } }
}
```

验证组合树真的同时含三部分（`dsh --profile ag-web --dump-config`，详见 `evidence/dump-config.txt`）：

```console
$ dsh --profile ag-web --dump-config > dump-config.txt
$ grep -n "@deepseek-ai/dsh-web-app\|dsh-api-gateway\|id: ag-driver-host" dump-config.txt
28:  name: '@deepseek-ai/dsh-api-gateway'     # base 里的 /api 网关行
413:# == @deepseek-ai/dsh-web-app              # web app 这一层的开始
1289:- id: ag-driver-host                       # 我们插件这一层插入的行
```

对应断言（首次可复现耗时：init 91 ms + install 341 ms ≈ **0.52 s**）：

```console
[check] PASS P.1 `dsh ag-web --from-default-profile web --dump-config` 从 shipped web 模板建 profile :: exit=0 bundles=["@deepseek-ai/dsh-base","@deepseek-ai/dsh-web-app"]
[check] PASS P.2 `dsh plugin --profile ag-web add driver/plugin` 把插件装成同 profile 的额外 bundle :: exit=0 bundles=["@deepseek-ai/dsh-base","@deepseek-ai/dsh-web-app","ag-driver-host"] dependency=link:/…/driver/plugin
[check] PASS P.3 compose 出来的树同时有 web app / api gateway 和 ag-driver-host 插件行 :: webApp=true apiGateway=true driverRow=true dumpBytes=46434
```

> 注：`dsh plugin add` 会把 bundle 名自动追加进 `dsh.profile.bundles`（与现在 `ag` profile 的行为一致），
> 所以「插件 bundle」这一层不需要手改 `package.json`。但 `--from-default-profile` 会**先删掉同名 profile 再复制模板**
> （DSH 的语义就是「重建」），所以只能在 profile 不存在时执行；`ensureProfile()` 的幂等判断不能每次启动都跑第 1 步。

---

## 3. 启动：一条命令，一个进程，既是 Host 也是 web

```console
$ DSH_HOME=$DSH_HOME DSH_AGENTS_HOME=$DSH_HOME/agents-home \
  AG_HUB_SOCKET=$TMP/hub.sock AG_AGENT_ID=a_web AG_AGENT_TOKEN=… \
  AG_AGENT_DIR=$AGENT AG_CWD=$AGENT/work AG_PLUGIN_LOG=$AGENT/plugin.jsonl \
  AG_READY_FILE=$AGENT/ready.json AG_PROVIDER=opencode-go AG_MODEL=deepseek-v4.1-flash \
  OPENCODE_GO_API_KEY=… \
  dsh --profile ag-web --no-open --host 127.0.0.1 --port 0
```

同一个进程的 `host.log`（`evidence/host.log`，token 已脱敏）同时出现**插件日志**和**web 服务地址**：

```console
[ag-driver-host] starting agent=a_web hub=/tmp/agwebchat-XXXX/hub.sock dir=/tmp/agwebchat-XXXX/agents/a_web
[ag-driver-host] agent boot failed: AGENT_BOOT_FAILED: no agent factory registered (load an agent-loop plugin); retrying (attempt 1)
[ag-driver-host] connected to hub /tmp/agwebchat-XXXX/hub.sock
[ag-driver-host] created session ag-a_web-mwu32vsb-5a0b9d cwd=/tmp/agwebchat-XXXX/agents/a_web/work
[ag-driver-host] hub accepted ready session=ag-a_web-mwu32vsb-5a0b9d
dsh web: http://127.0.0.1:58418/?token=<redacted>
```

- 首行「no agent factory registered」是插件等 agent-loop 就绪的既有重试逻辑（`driver/README.md` §插件行为 1），1–2 s 内自愈；
- `dsh web:` 行是 web app 打印的**进程级一次性 token URL**（`--port 0` 时端口也只在行里）；
- 插件创建的会话 `ag-a_web-mwu32vsb-5a0b9d` 就是后续网页/平台共用的那个会话。

对应断言（同一份原始输出）：

```console
[check] PASS B.1 Host 进程存活，且是同一个进程同时提供 web 服务 :: pid=19940 alive=true url=http://127.0.0.1:58418/?token=<redacted>
[check] PASS B.2 web 服务打印地址 + 一次性 token（127.0.0.1 随机端口，不是 3080） :: port=58418 tokenLen=43
[check] PASS B.3 插件在同一个 Host 内连上 hub：hello 帧到达（protocol=1，token 正确） :: hello={"type":"hello","protocol":1,"plugin":"ag-driver-host","agentId":"a_web",…}
[check] PASS B.4 插件创建 agent 会话并上报 ready；ready.json 由 Host 写出 :: sessionId=ag-a_web-mwu32vsb-5a0b9d readyFrame.sessionId=ag-a_web-mwu32vsb-5a0b9d readyFileExists=true
[check] PASS B.5 插件在真 Host 里注册了 5 个工具（ctx.tools.register 全部接受） :: tools=["room_read","room_say","thread_say","room_enter","room_leave"]
[check] PASS B.6 插件与 hub 的 ready 握手完成（hub/hello-ok + hub/ready-ok + plugin 未 inactive）
```

`evidence/plugin.jsonl` 里是逐条原始日志（`tool/registered`×5、`agent/created`、`hub/hello-sent` / `hub/hello-ok` /
`hub/ready-sent` / `hub/ready-ok`、`deliver/applied`×2、`agent/resumed` 等）。

---

## 4. 复用 `dsh web` 当聊天界面

**注意：生产形态里这一步是「用户浏览器」完成的**，平台不需要自己调 web API。本轮没有浏览器自动化，
所以用与 UI 相同的 HTTP 通道等价模拟：先拿 token 换 cookie，再 `GET /` 取 UI 壳，再 `session/prompt` 打字。

### 4.1 token → cookie，UI 壳可加载

```console
$ curl -i "http://127.0.0.1:58418/?token=<token>"
HTTP/1.1 303 See Other
set-cookie: dsh-auth-<authority-hash>=…; Max-Age=2592000; Path=/; HttpOnly; SameSite=Strict

$ curl -s -D - -H "cookie: <上一步的 cookie>" "http://127.0.0.1:58418/" | head -3
HTTP/1.1 200 OK
content-type: text/html; charset=utf-8
…
$ # body: 41,120 字节，<!doctype html><html lang="en"> … （dsh web 的 SPA 壳）
```

```console
[check] PASS C.1 启动 URL 的 token 换到浏览器 cookie（303 + Set-Cookie，30 天持久）
[check] PASS C.1b 浏览器 cookie 能加载 dsh web 的 UI 壳（GET / → 200 text/html，可直接当 chatbox） :: status=200 type=text/html; charset=utf-8 bytes=41120
[check] PASS C.2 无 cookie 调 /api 被拒（401），web 网关鉴权生效
```

### 4.2 插件创建的会话在 web 会话列表里

```console
$ curl -s -X POST "http://127.0.0.1:58418/api/session/list" \
    -H 'content-type: application/json' -H "cookie: <cookie>" \
    -d '{"type":"client-request","rpcId":"r1","method":"session/list","payload":{"args":{"_request":{}}}}'
{"type":"server-response","rpcId":"r1","result":{"ok":true,"value":{"items":[
  {"sessionId":"ag-a_web-mwu32vsb-5a0b9d","agentAvailable":true,"formatStatus":"current",
   "running":false,"blank":true,"cwd":"/tmp/agwebchat-FCPAAu/agents/a_web/work",
   "projections":{…"permissions":{"currentValue":"workspace-write"}…}}]}}}
```
（`session/list` 返回还带 `projections`；这里是列表快照，所以 `blank:true` 是「还没有消息」而非「不可用」。）

```console
[check] PASS C.3 插件创建的 agent 会话出现在 web 的 session/list 里（且 agentAvailable=true） :: found=true agentAvailable=true cwd=/tmp/agwebchat-XXXX/agents/a_web/work
```

`agentAvailable=true` 是关键：插件通过 `ctx.agents.create()` 拿到的 agent 就是网页端要显示/驱动的那个 agent（同进程、无第二写者）。

### 4.3 网页发一条消息 → agent 回复

```console
$ curl -s -X POST "…/api/session/prompt" -H 'content-type: application/json' -H "cookie: <cookie>" \
  -d '{"type":"client-request","rpcId":"p1","method":"session/prompt","payload":{"args":{"request":{
       "requestId":"req-web-1","sessionId":"ag-a_web-mwu32vsb-5a0b9d","mode":"queue",
       "content":[{"type":"text","text":"只回复一个词：WEBOK。不要调用任何工具，不要解释。"}]}}}}'
{"type":"server-response","rpcId":"p1","result":{"ok":true,"value":{"accepted":true}}}
# 稍后 session/events：user/message（rpcId=req-web-1）→ assistant/message("WEBOK") → turn/end(completed)
```

```console
[check] PASS C.4 网页侧 session/prompt 被接受并跑完一个回合 :: accepted=true turnStarts=1 turnEnds=1
[check] PASS C.5 agent 收到网页消息并回复，回复在会话历史里可见 :: userRpcIdMatched=true lastAssistant="WEBOK"
```

---

## 5. 双通道共存：网页输入 + 平台 deliver 交错同一个 agent

这是「不做 chatbox」方案的关键：leader 在网页里聊，平台同时在同一个 agent 上发**结论/催办/插话**。
本轮两个方向都测了，并且用会话事件核对「注入没有重启回合、前面的工作没丢」。

### 5.1 网页发起回合，平台中途 `deliver(steer)`

```console
$ # 1) 网页发一个长回合（数 1..150）
$ curl … session/prompt {mode:"queue", content:"请从 1 数到 150，每行一个数字，不要调用任何工具，不要解释。"}
$ # 2) 轮询 session/state 确认 running=true
$ # 3) 平台经 hub 通道 deliver：{inputId, text:"停止数数。只回复一个词：PLATFORM-STEERED，不要解释。", mode:"steer"}
[check] PASS D.1 网页发起回合时回合确实在跑 :: state={"cursor":19,"active":true,"running":true,…}
[check] PASS D.2 平台侧 deliver(steer) 被插件接受并注入同一回合（applied=steer） :: deliver_result={"ok":true,"applied":"steer","messageId":"ag-msg-1-…"}
[check] PASS D.3 平台 steer 没有重启回合（window 内只有 1 个 turn/start） :: turnStarts=1
[check] PASS D.4 平台 steer 的内容真的进入同一回合历史（user/message，source.kind=ag-hub） :: steerSourceKind=ag-hub
[check] PASS D.5 模型改口输出 PLATFORM-STEERED（平台注入生效） :: lastAssistant="PLATFORM-STEERED"
[check] PASS D.6 注入前的部分输出保留在历史里（工作没丢） :: assistantCount=2 firstChars=491
```

同一 window 的会话事件里，`user/message` 的 `source.kind` 分别是：
`"user"`（网页那条，rpcId 对得上）和 `"ag-hub"`（平台 steer 那条）——两个通道写的是**同一个会话历史**：

```json
userTexts=[{"text":"请从 1 数到 150，每行一个数字，不要调用任何工具，不要解释。","sourceKind":"user"},
           {"text":"停止数数。只回复一个词：PLATFORM-STEERED，不要解释。","sourceKind":"ag-hub"}]
assistantTexts=["1\n2\n3…43", "PLATFORM-STEERED"]   // 1 个 turn/start, turn/end completed
```

### 5.2 平台 `deliver(followup)` 起回合，网页中途 `prompt(mode:"steer")`

```console
[check] PASS D.7 平台侧 deliver(followup) 被接受并真的起了一个回合 :: deliver_result={"ok":true,"applied":"followup"}
[check] PASS D.8 网页侧 session/prompt(mode=steer) 在平台回合进行中被接受 :: accepted=true
[check] PASS D.9 网页 steer 注入同一回合、没有重启（window 内 1 个 turn/start） :: turnStarts=1 webSteerSeen=true
[check] PASS D.10 模型改口输出 WEB-STEERED（网页注入生效）且平台 followup 输入也在历史里 :: lastAssistant="WEB-STEERED"
[check] PASS D.11 两边输入交错后没有互相踢掉：回合都正常 completed、会话仍 idle :: turn1Ends=[{"kind":"completed"}] turn2Ends=[{"kind":"completed"}]
[check] PASS D.12 交错输入后会话仍是同一个、idle、网页继续可读 :: state={"cursor":45,"active":true,"running":false,…}
```

结论：**两边输入交错不会互相踢掉、不会丢**；网页侧不需要知道平台侧存在，平台侧继续用原有 deliver 协议即可。
（`docs/runtime-gateway.md` 已验证 `session/prompt(mode:"steer")` 对 web 自己的会话有效；本轮补充证明它对**插件创建的会话**同样有效。）

---

## 6. 隔离

### 6.1 两个 leader Host：独立 `DSH_HOME`、独立端口、会话不串

```console
[check] PASS E.1 第二个 leader Host 独立 DSH_HOME 启动成功，且端口与第一个不同 :: portA=58418 portB=58454 dshHomeB=/tmp/agwebchat-XXXX/dsh-home-b
[check] PASS E.2 两个 Host 的 web 会话互相隔离（各自的 session/list 只看到自己的会话） :: listB=["ag-b_web-mwu337ai-4e21bc"] listA=["ag-a_web-mwu32vsb-5a0b9d"]
```

每个 leader 的 profile 都是各自 `DSH_HOME` 里装一次（冷启动 ≈0.5 s，见 §8），互不共享 session store / web 端口。

### 6.2 用户 `~/.dsh` 与 3080 不受影响

```console
[check] PASS E.3 没有往用户 ~/.dsh 写 profile（无 ag-web 目录、用户 web profile package.json 未变）
        :: profilesBefore=[".DS_Store","demo","headless","node_modules","rescue","web"] profilesAfter=[同] hashSame=true
[check] PASS E.4 用户正在跑的 3080 不受影响（前后状态一致，仍是 401 鉴权态） :: 3080 before=401 after=401 ourPorts=58418,58454
```

- 本 spike 的 profile / session / 日志全在 `/tmp/agwebchat-*`，跑完删除（`--keep-temp` 才保留）；
- 用户 `~/.dsh` 只被**只读**用于从 `.credentials.yaml` 取模型 key（值与 `docs/runtime-gateway.md` 的做法一致：只进子进程 env，不打印不落盘）；
- 用户 3080 的 `dsh web` 与本次实例是两个独立进程、两个独立 `DSH_HOME`、不同端口。

---

## 7. Host 重启：聊天记录跟着会话走

```console
[check] PASS F.1 SIGTERM 能干净停掉 Host（ready 标记清理，进程退出） :: stop=sigterm readyFileRemoved=true
[check] PASS F.2 同一 DSH_HOME 重启 Host 用 --session-id 恢复同一会话（resumed=true） :: resumed=true before=after=ag-a_web-mwu32vsb-5a0b9d resumedLog=true
[check] PASS F.3 重启后 web 会话列表仍能看到同一会话（聊天记录跟着 Host 走） :: sessionIds=["ag-a_web-mwu32vsb-5a0b9d"]
[check] PASS F.4 固定端口重启：旧 token 失效（401），用户浏览器旧 cookie 仍有效（不用重新登录） :: port=58418(same=true) oldToken=401 oldBrowserCookie=200
[check] PASS F.5 随机端口重启：端口变了旧浏览器 cookie 失效（cookie 名绑定 authority，需要换/重发 URL） :: oldPort=58418 newPort=58464 oldCookieOnNewPort=401
```

运营含义：

- Host 重启后 `ready.sessionId` 不变（插件 `agent/resumed`），**审计/结论绑定 sessionId 不受重启影响**；
- token 每进程一次性、启动重发；**浏览器 cookie 是 30 天持久 cookie**，只要端口固定就继续有效 —— 用户不用重新登录；
- 如果平台每次随机端口重启，用户旧页面会 401，需要平台把新 URL（新 token）再发一次。

---

## 8. 代价

取最近一次 PASS 运行（`logs/latest.log`，2026-11-24T02:37:08Z）与同机基线对照：

| 代价项 | 数值 | 说明 |
|---|---|---|
| 额外端口 | **每 leader +1 个 `127.0.0.1:<随机>` 端口** | 本轮实例 58418（leader A）/ 58454（leader B）；插件↔hub 仍是 unix socket，不占端口。可用 `--port 0` 随机、也可平台固定（固定才能让浏览器 cookie 跨重启有效） |
| token 怎么给用户 | **启动行一次性 token**：`dsh web: http://127.0.0.1:<port>/?token=<43 字符>` | 平台解析 stdout 这一行，把 URL 交给 leader；浏览器首次访问换 30 天 HttpOnly cookie，之后不需要 token。token 失效（重启即换），cookie 固定端口下仍有效 |
| 冷启动（新 leader 第一次） | profile 初始化 **0.52 s**（init 91 ms + `plugin add` 341 ms）+ Host 起到 ready **≈2.0–3.2 s**（多次运行：1.99 / 2.3 / 3.2 / 3.4 s，有波动） | 每个 leader 一个独立 `DSH_HOME` 时才有 profile 初始化 |
| 热启动（profile 已存在） | 到 web URL **1.99 s**，到 ready **2.14 s** | 与 `ready.json` 口径一致 |
| 基线 `dsh --profile ag`（无 web） | 冷到 ready **1.41 s**（含 profile 冷总 2.06 s）/ 热 **1.42 s** | 同一台机器、同一 fake hub、同样 `--provider/--model` 注入方式 |
| **启动增量** | **≈ +0.7–1.2 s**（热启动到 ready；多次运行 728 ms / 830 ms / 1187 ms） | 主要是 web app 的插件行 + HTTP server 起来 |
| 常驻内存 | 带 web 的 Host **≈480 MB RSS** vs 基线 **≈353 MB**（单次采样，+≈127 MB） | 未做多轮统计；web 前端/网关在本进程内 |
| 注册依赖 | profile 里多一个 shipped bundle `@deepseek-ai/dsh-web-app` | 随 DSH 安装提供，不需要额外 npm 安装 |
| 协议风险 | 依赖 `dsh web` 的内部 Typert contract 与启动行格式 | **必须 pin DSH 版本**（本轮 0.2.2-rc.5）并做 contract 回归；`docs/runtime-gateway.md` 已列同样的风险 |

**判断：代价小、可接受。** 相比自研 chatbox（前端 + 消息流 + 鉴权 + 与 DSH 会话同步，且仍要解决单写者锁），
这里每个 leader 只多 1 个 loopback 端口、~0.5–1.2 s 启动和 ~127 MB 内存，换来的是 DSH 官方 GUI 的完整能力（历史、工具卡片、审批弹窗等）。

---

## 9. 接进 `driver/launch.mjs` 需要改的三处（建议，本轮未改 driver/）

1. **profile**：`ensureProfile()` 的目标 profile 用 `ag-web`：
   - **仅当 profile 目录不存在时**，先从 shipped web 模板初始化（boot-free）：
     `dsh ag-web --from-default-profile web --dump-config`（它会把同名 profile 删掉重建，不能每次启动都跑）；
   - 再照旧 `dsh plugin --profile ag-web add <driver/plugin>`（会自动把 `ag-driver-host` 追加进 bundles）；
   - 幂等判断可以继续用「`dsh.profile.bundles` 是否含 `ag-driver-host`」，但要额外确认含 `@deepseek-ai/dsh-web-app`。
2. **启动参数**：`args = ['--profile','ag-web','--no-open','--host','127.0.0.1','--port', String(port)]`
   （`port` 由平台按 leader 分配并持久化；`--port 0` 也可，但重启会换端口、浏览器 cookie 失效）。
3. **ready 之后**：Host stdout 里解析 `/dsh web: (http:\/\/127\.0\.0\.1:\d+\/?\?token=[A-Za-z0-9_-]+)/`，
   把 URL 作为「leader 的聊天入口」交给用户/平台 UI。`ready.json` 的写法和内容都不用变；
   `--session-id` 重启恢复不变；`deliver` 协议不变。
   注意 Host stdout 会落到 `host.log`（token 在内），agentDir 权限要收紧（0700），token 不要外泄到 hub 日志。

平台侧**不需要**去调 `dsh web` 的 `/api`（那是浏览器做的）；本 spike 用 `/api` 只是因为不能自动化真人浏览器，
它同时证明了「插件创建的会话就是网页显示/驱动的那个会话」。

---

## 10. 复跑与产物

```console
# 一键 PASS（39 项断言；本机用 opencode-go 路由拿真实回复）
$ node spike/webchat/run-e2e.mjs --model-route opencode
…
RESULT: PASS (39/39) in 27482ms
logs: spike/webchat/logs/run-2026-11-24T02-37-08-447Z.log

# 默认 deepseek 路由（本机余额 402）：34/39，只有 5 条「模型回复」断言失败 + HINT；其余全过
$ node spike/webchat/run-e2e.mjs
RESULT: FAIL (34/39) in 16908ms
HINT: DEEPSEEK_API_KEY 余额/配额不足（QUOTA/402），真实回合无法验证；换 --model-route opencode 或提供可用凭据后复跑

# 保留临时 DSH_HOME 排查
$ node spike/webchat/run-e2e.mjs --model-route opencode --keep-temp
```

产物：

- `spike/webchat/logs/latest.log` / `latest-summary.json`：最近一次 PASS 39/39（含每项断言的原始响应体、`modelTurnErrors`、启动耗时）
- `spike/webchat/logs/run-2026-11-24T02-36-21-934Z.log`：默认 deepseek 路由的 402 环境限制证据
- `spike/webchat/evidence/`：`host.log`、`plugin.jsonl`、profile `package.json`、`dump-config.txt`、模型路由 patch
- `driver/test/fake-hub.mjs`：只读复用的假 hub（真 unix socket、真协议 v1）

---

## 11. 环境与沙箱说明

- 本任务全程在**独立 `DSH_HOME`（`/tmp/agwebchat-*`）** 里跑：profile、session、日志、host 输出都在临时目录，跑完删除；
  用户 `~/.dsh` 唯一访问是从 `.credentials.yaml` 只读取模型 key，结束后校验 profile 列表与哈希未变（E.3）。
- 用户正在跑的 `dsh web`（3080）没被重启/写入；验证实例 `--no-open --host 127.0.0.1 --port 0`，前后 3080 都是 401 鉴权态（E.4）。
- **模型凭据**：本机 `DEEPSEEK_API_KEY` 被上游判 `402 Insufficient Balance`（无法验证真实回复）；
  因此 PASS 运行用 `--model-route opencode`（pi-ai 的 opencode-go 路由，凭据 `OPENCODE_GO_API_KEY`），
  实现方式只是启动时多一层 launcher `--patch`（把 `llm-pi-ai.providers.opencode-go.apiKeyEnv` 指到该 env），
  **`ag-web` profile 本身仍是 shipped web 模板 + 插件**，组合形态与生产一致。默认路由的失败原始输出保留在 §0 不能 #1。
- 耗时/内存是单次或少量样本（没有做多轮统计、没有压测）；真实模型回合 3 个，token 消耗很小。
- 本轮没有改 DSH 安装目录、`driver/`、`hub/` 或其他文档；写权限只用了 `spike/webchat/` 与本文。
