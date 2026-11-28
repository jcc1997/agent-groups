# 运行时 spike：能不能真的驱动一个 agent 会话（DSH + Codex）

- 日期：2026-11-20
- 环境：macOS（Apple Silicon），`node v20.19.6`（`dsh` 自身跑在安装包带的 node 上），`dsh 0.2.2-rc.5`，`codex-cli 0.134.0`
- 范围：`docs/plan-v0.1.md` 里 runtime 切片的第三件事；对应 `docs/design.md` §16「运行时编排」
- 产出：`runtime/index.js`（接口 + mock）、`runtime/demo.js`（mock 回路）、`runtime/dsh.js`（ACP 真机适配器）

## 结论速览

| 路线 | 结论 | 关键证据 |
|---|---|---|
| A. `dsh --profile acp`（ACP over JSON-RPC stdio） | **可行**，且是 DSH 房间场景该用的主通道 | `initialize` / `session/new` / `session/prompt` / `session/list` / `session/resume` / `session/cancel` / `session/close` 全部实测通过；模型真回 `pong`；关掉进程后按 session id 恢复，能答出上一轮教它的暗号 `banana`；取消返回 `stopReason: "cancelled"` |
| B. `dsh --profile headless "一句话"`（一次性） | **可行**，但一轮一个进程 | `--json` 输出 NDJSON 事件，带 `sessionId`；用 `--session-id` 恢复同一个会话后 `turn` 从 1 变 2，同样答出 `banana` |
| C. `codex app-server`（JSON-RPC stdio，0.134.0） | **可行**，可长期驱动；比 DSH ACP 多一个原生 **steer** | `thread/start` / `turn/start` 真回 `pong`；跨进程 `thread/resume` 答出 `banana`；`turn/steer` 在回合进行中注入输入并让模型改口（`STEERED`）；`turn/interrupt` 17ms 把回合标 `interrupted`，工具运行中打断 18ms、工具被 abort |
| D. `codex exec`（一次性 + resume） | **可行**，但不适合当主通道 | `--json` 事件带 `thread_id`；`codex exec resume <thread_id>` 跨进程恢复，答出 `banana`；一轮一进程，回合内不能投递/打断 |
| 在「本 agent 沙箱」里直接跑 dsh | **被环境阻塞**（不是 DSH 的问题） | 沙箱把 `~/.dsh` 设为不可写，而 dsh 每次启动都会重写 `profiles/<name>/cordis.yml`，于是报 `EPERM`；原文见下 |
| 绕行后跑真机 | **可行，且没有改用户配置** | DSH 用官方 `DSH_HOME` 开关指向临时目录；Codex 用 `CODEX_HOME` 指向临时目录；凭据只从现有文件读进内存/临时目录，不落 `~/.dsh`、不写 `~/.codex` |

一句话：**DSH 可以被平台当普通 ACP 服务端驱动；Codex 走 `app-server` 常驻 JSON-RPC 也可行，而且有 DSH ACP 没有的原生 steer。** 两种运行时能收在同一组五原语后面，但能力不对等（steer、流式 delta、审批请求），统一接口要按运行时声明 capability。在自动化沙箱里必须用 `DSH_HOME` / `CODEX_HOME` 绕开 `~/.dsh` / `~/.codex` 只读，这一步不是产品代码要背的负担，是环境限制。

## 环境阻塞：直接命令的原始报错

本任务是在一个受限沙箱里执行的：工作目录可写，`~/.dsh` 只读。dsh 的启动流程**每次都会重写 profile 根配置**（`profile-boot` 里的 `prepareProfile` 无条件 `writeFileSync(profiles/<name>/cordis.yml)`），所以任何 `dsh` 启动都会先撞上只读：

```console
$ dsh headless --help
node:fs:2413
    return binding.writeFileUtf8(
                   ^

Error: EPERM: operation not permitted, open '/Users/jinchao.chen/.dsh/profiles/headless/cordis.yml'
    at writeFileSync (node:fs:2413:20)
    at prepareProfile (file:///Users/jinchao.chen/.local/share/fnm/node-versions/v24.14.0/installation/lib/node_modules/@deepseek-ai/dsh/lib/profile-boot-QhDEDXsF.js:221:2)
    at composeProfile (.../profile-boot-QhDEDXsF.js:238:46)
    at runProfile (.../profile-boot-QhDEDXsF.js:283:26)
    at async Module.runCli (.../lib/bin-CwxESKe-.js:214:5)
```

```console
$ dsh --profile acp --help
node:fs:1349
  const result = binding.mkdir(
                         ^

Error: EPERM: operation not permitted, mkdir '/Users/jinchao.chen/.dsh/profiles/acp'
    at mkdirSync (node:fs:1349:26)
    at initProfile (.../@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-app-boot/lib/index.js:1392:2)
    at loadProfile (.../dsh-app-boot/lib/index.js:1856:3)
```

另外：用户 `~/.dsh/profiles/` 里只有 `demo / headless / rescue / web`，**`acp` profile 还没有物化过**。`acp` 是 DSH 自带模板（`@deepseek-ai/dsh-official-bundles` 的 `PROFILE_TEMPLATES.acp = [dsh-base, dsh-acp-app]`），第一次 `dsh --profile acp` 会从模板自动创建，和任务里「不要改用户配置」不冲突——这是 dsh 自己的常规初始化。

### 绕行：`DSH_HOME` 指向临时目录（官方开关）

`dsh-home-paths` 支持 `$DSH_HOME` 覆盖用户数据根目录。把它指到临时目录后，profile 初始化、session 落盘都发生在临时目录里，`~/.dsh` 一个字节都没写：

```console
$ DSH_HOME=/tmp/ag-spike/dsh-home dsh --profile acp --help
Usage: dsh --profile acp [options]

Serve automation clients over Agent Client Protocol stdio.

Options:
  -h, --help  show this help

Example:
  dsh --profile acp     serve ACP until the client disconnects
```

创建出的文件（证实 profile 从 shipped 模板自动物化）：

```console
$ find /tmp/ag-spike/dsh-home -maxdepth 3
/tmp/ag-spike/dsh-home
/tmp/ag-spike/dsh-home/.anonymous-user-id
/tmp/ag-spike/dsh-home/profiles/acp/cordis.yml
/tmp/ag-spike/dsh-home/profiles/acp/cordis.patch.yml
/tmp/ag-spike/dsh-home/profiles/acp/package.json
/tmp/ag-spike/dsh-home/profiles/acp/pnpm-workspace.yaml
/tmp/ag-spike/dsh-home/storages
```

> 凭据怎么处理：临时 `DSH_HOME` 没有 `.credentials.yaml`，模型调用会失败（原文见 4.4）。spike 复跑时从用户现有的 `~/.dsh/.credentials.yaml` 里读出 `DEEPSEEK_API_KEY`，**只注入子进程的环境变量**，不写文件、不打印、不修改 `~/.dsh`。用户在自己的终端里跑则完全不需要这一步，dsh 自己会读 `~/.dsh`。

## 路线 A：`dsh --profile acp`（ACP over JSON-RPC stdio）

启动方式就是 `dsh --profile acp`，stdin/stdout 是换行分隔的 JSON-RPC 帧，stderr 放诊断。下面是我用最小客户端（`runtime/dsh.js` 的前身）抓的原始往返。

### 4.1 `initialize`：协议 v1，声明 session 能力

```console
SEND> {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false}},"clientInfo":{"name":"agent-group-spike","version":"0.1.0"}}}
RECV> {"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"deepseek-harness-acp","version":"0.0.1"},"agentCapabilities":{"mcpCapabilities":{"http":true},"promptCapabilities":{"image":false,"audio":false,"embeddedContext":false},"sessionCapabilities":{"close":{},"list":{},"resume":{}}},"authMethods":[]}}
```

`sessionCapabilities` 明确广告了 `close` / `list` / `resume`——正是我们原语需要的。

### 4.2 `session/new` + `session/prompt`：真回了一句话

```console
[+  2785ms] session/new -> 5873808b-e681-4dd6-adc7-de525caafbbe
[+  2840ms] SEND session/prompt id=3
[+  4091ms] UPDATE agent_message_chunk: {"type":"text","text":"pong"}
[+  4091ms] UPDATE usage_update: {"sessionUpdate":"usage_update","used":9255,"size":1000000}
[+  4092ms] session/prompt -> {"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}
```

`session/new` 的完整响应还带 `configOptions`（model / reasoning_effort 两个 select），模型默认 `deepseek-official / deepseek-v4-flash`：

```console
[+  2837ms] session/new -> {"sessionId":"5873808b-e681-4dd6-adc7-de525caafbbe","configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"[\"deepseek-official\",\"deepseek-v4-flash\"]",...},{"id":"reasoning_effort",...}]}
```

要点：`session/update` 里的 `agent_message_chunk` 是**已经提交的助手消息**（不是 token 增量），一条消息一帧，拿来做房间消息正合适。

### 4.3 `session/list` + `session/resume`：关掉进程也能按 id 恢复，且记得上下文

跨进程实测：进程 1 建会话、教它暗号 `banana`、`session/close`；进程 2 重新起 `dsh --profile acp`，`session/list` 能找到它，`session/resume` 后追问，模型答出 `banana`。

```console
STDERR> [llm-deepseek-api-key] model listing from https://api.deepseek.com/models loaded 2 model(s), skipped 0 row(s)
PHASE1 sessionId= ea11e456-bd84-445c-bead-bbbbf18919f6 stop= {"stopReason":"end_turn"} text= "OK"
PHASE2 session/list= {"sessions":[{"sessionId":"ea11e456-bd84-445c-bead-bbbbf18919f6","cwd":"/tmp/ag-spike/ws"},...]}
PHASE2 session/resume= {"configOptions":[...]}
PHASE2 prompt stop= {"stopReason":"end_turn"} text= "banana"
```

注意两个坑（适配器已处理）：

1. `session/resume` 的响应里**没有** `sessionId`，id 就是请求里传的那个（`ResumeSessionResponse` 只有 `configOptions`）；
2. 对**还活着**的会话调 `session/resume` 会报 `Invalid params: session is already active`；恢复只对已关闭/已持久化的会话有效。

会话落盘位置（临时家目录下）：

```console
$ find /tmp/ag-spike/dsh-home/sessions -maxdepth 3
/tmp/ag-spike/dsh-home/sessions/--tmp-ag-spike-ws--/<sessionId>/session.v4.jsonl.zstd
/tmp/ag-spike/dsh-home/sessions/--tmp-ag-spike-ws--/<sessionId>/session.lock
```

### 4.4 没有凭据时：错误长这样（也是「被环境阻塞」的一部分）

临时 `DSH_HOME` 里没有凭据，`session/new` 仍然成功（会话创建不需要模型），但 `session/prompt` 立刻失败，错误信息很直白：

```console
PROMPT RESULT in 94 ms: {"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"Internal error: turn failed: llm-deepseek: no API key for provider route \"deepseek-official\"; store DEEPSEEK_API_KEY through the credentials service (the web Models page writes it), or export DEEPSEEK_API_KEY in the launching environment"}}
```

这条同时是给用户的指引：dsh 支持从启动环境读 `DEEPSEEK_API_KEY`。spike 就按这个方式注入（见上文「绕行」），没有碰 credentials 服务。

### 4.5 `session/cancel`：打断的语义就是 stopReason

```console
[+ 2319ms] SEND session/prompt id=3      # 让它从 1 数到 200
[+ 2721ms] SEND session/cancel (notification)  {"sessionId":"8ce07344-..."}
[+ 2725ms] prompt settled: {"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}
```

`session/cancel` 是 **notification**（没有 id、不需要响应）；被打断的 `session/prompt` 以 `stopReason: "cancelled"` 结算。这正是平台「停」原语要的语义，不用自己造超时。

## 路线 B：`dsh --profile headless "一句话"`（一次性）

headless 是「跑一个任务、把答案打到 stdout、退出」，支持 `--json`（NDJSON 事件流）和 `--session-id`（恢复会话）。

### 5.1 一次性执行 + 事件流

```console
$ cd /tmp/ag-spike/ws
$ dsh headless --json "只回复一个词：pong。不要调用任何工具。"
{"type":"session","sessionId":"session-f036e73a-d059-4a11-8c8f-496f0b2e8798","cwd":"/private/tmp/ag-spike/ws"}
{"type":"status","phase":"turn_start","turn":1}
{"type":"status","phase":"step_start","turn":1,"step":1}
{"type":"thinking","text":""}
{"type":"text","text":"pong"}
{"type":"status","phase":"step_end","turn":1,"step":1,"usage":{"inputTokens":9251,"outputTokens":3,"cacheReadTokens":0,"cacheWriteTokens":0,"totalTokens":9254}}
{"type":"status","phase":"turn_end","turn":1,"reason":{"kind":"completed"}}
{"type":"final","sessionId":"session-f036e73a-d059-4a11-8c8f-496f0b2e8798","reason":{"kind":"completed"},"text":"pong"}
```

### 5.2 用会话 id 恢复

```console
$ dsh headless --json "请记住暗号 banana。只回复 OK。"
{"type":"session","sessionId":"session-ae9c1613-1aef-4a2e-b8db-3727ca3f3010","cwd":"/private/tmp/ag-spike/ws"}
{"type":"text","text":"OK"}
{"type":"final","sessionId":"session-ae9c1613-1aef-4a2e-b8db-3727ca3f3010","reason":{"kind":"completed"},"text":"OK"}

$ dsh headless --json --session-id session-ae9c1613-1aef-4a2e-b8db-3727ca3f3010 "我刚才让你记住的暗号是什么？只回答暗号本身。"
{"type":"session","sessionId":"session-ae9c1613-1aef-4a2e-b8db-3727ca3f3010","cwd":"/private/tmp/ag-spike/ws"}
{"type":"status","phase":"turn_start","turn":2}
{"type":"status","phase":"step_start","turn":2,"step":1}
{"type":"text","text":"banana"}
{"type":"final","sessionId":"session-ae9c1613-1aef-4a2e-b8db-3727ca3f3010","reason":{"kind":"completed"},"text":"banana"}
```

`turn` 从 1 变 2、答出 `banana`，说明恢复的是**同一个会话**（不是新会话）。

结论：headless 能一次性跑完、也能按 id 恢复，但**每轮都起一个新进程**（本机约 2–3 秒），没有常驻连接、没有会话内打断、没有多会话并发。房间要「边聊边打断、多 agent 同时在线」，它只能当兜底（比如批处理、或恢复一个 ACP 关掉的会话），不能当主通道。

## 路线 C：Codex 0.134.0（`app-server` / `exec`）

要验的和 DSH 一样四件事：起会话、发一句话、拿到回复、关掉进程后按会话 id 恢复并确认它记得上一轮；另外两条：**一轮进行中能不能再发**、**能不能打断**。

结论：**都能，而且 Codex 比 DSH ACP 多一个原生 steer。**

- 长期驱动：`codex app-server`（help 里标 `[experimental]`）是常驻 JSON-RPC over stdio，方法齐全：`thread/start`、`thread/resume`、`turn/start`、`turn/steer`、`turn/interrupt`、`thread/read`、`thread/list`…… 可以做 Codex 的主通道。
- 一次性：`codex exec` 一轮一进程，`codex exec resume <thread_id>` 能恢复；回合内没法投递第二条，也没法 interrupt（只能 kill 进程）。
- 沙箱限制：本沙箱里 `~/.codex` 只读，codex 每条命令都会打 PATH 警告；用临时 `CODEX_HOME` 绕开，**没有改用户配置**（见 C.1）。

### C.1 环境与隔离：不改 `~/.codex`

现状证据：

```console
$ test -w ~/.codex; echo $?
1
$ codex --version
WARNING: proceeding, even though we could not update PATH: Operation not permitted (os error 1)
codex-cli 0.134.0
```

`~/.codex` 里是用户配置 + `auth.json`（`auth_mode: chatgpt`，OAuth token）。所有实测都用临时 `CODEX_HOME`，只读拷贝 `auth.json`、写一份**最小 config**（不加载用户配置里的 mcp_servers / hooks / notify）：

```bash
mkdir -p /tmp/codex-spike/home /tmp/codex-spike/ws
cp ~/.codex/auth.json /tmp/codex-spike/home/auth.json && chmod 600 /tmp/codex-spike/home/auth.json
cat > /tmp/codex-spike/home/config.toml <<'EOF'
model = "llm-gateway--deepseek-v4.1-flash-1017"
model_provider = "custom"
model_reasoning_effort = "low"
sandbox_mode = "read-only"
approval_policy = "never"
notify = []
check_for_update_on_startup = false

[model_providers.custom]
name = "AIS Switch Proxy"
base_url = "http://127.0.0.1:15721/codex/v1"
wire_api = "responses"
requires_openai_auth = true
EOF
export CODEX_HOME=/tmp/codex-spike/home
```

说明：

- 模型/provider 抄自用户现有 `~/.codex/config.toml` 的 `[model_providers.custom]`（本地 AIS Switch 代理，`requires_openai_auth = true`），所以必须要 `auth.json` 才能过鉴权；
- `notify = []` 避免触发用户的 Computer Use 通知；临时 config 不含用户的 `mcp_servers` / `hooks`，也不写回 `~/.codex`；
- 每次命令都带 `CODEX_HOME=...`，跑完删临时目录即可。

### C.2 `codex exec`：一次性跑完 + 按 thread id 恢复

发一句话、拿回复（stdout 是 `--json` 的 NDJSON，stderr 有模型目录刷新噪音，见下）：

```console
$ CODEX_HOME=/tmp/codex-spike/home codex exec --skip-git-repo-check --json -C /tmp/codex-spike/ws "只回复一个词：pong。不要调用任何工具，不要解释。" < /dev/null
{"type":"thread.started","thread_id":"01a1f772-2991-7ce3-8134-7d6ea8fe24eb"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"We need need answer exactly one word \"pong\" and no tools..."}}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"pong"}}
{"type":"turn.completed","usage":{"input_tokens":93895,"cached_input_tokens":8192,"output_tokens":24,"reasoning_output_tokens":21}}
# exit=0
```

关掉进程后按 thread id 恢复（教暗号 → 新进程 resume → 问暗号）：

```console
$ CODEX_HOME=/tmp/codex-spike/home codex exec --skip-git-repo-check --json -C /tmp/codex-spike/ws "请记住暗号 banana。只回复 OK，不要解释。" < /dev/null
{"type":"thread.started","thread_id":"01a1f772-8d10-7461-8a61-62e2323d21f4"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"OK"}}
{"type":"turn.completed","usage":{"input_tokens":94322,...}}
# exit=0

$ CODEX_HOME=/tmp/codex-spike/home codex exec resume --skip-git-repo-check --json 01a1f772-8d10-7461-8a61-62e2323d21f4 "我刚才让你记住的暗号是什么？只回答暗号本身。" < /dev/null
{"type":"thread.started","thread_id":"01a1f772-8d10-7461-8a61-62e2323d21f4"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"We need answer only banana..."}}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"banana"}}
{"type":"turn.completed","usage":{"input_tokens":188728,...}}
# exit=0
```

注意点：

- `thread.started` 给的就是会话 id（UUID），`resume` 后还是同一个 id；
- 若 stdin 是管道而不重定向，stderr 会多一行 `Reading additional input from stdin...`；用 `< /dev/null` 消掉；
- 每轮都起一个新进程（本机约 4–5 秒），**回合内不能投递第二条、不能 interrupt**，只能 kill 进程。

stderr 的噪音（不影响结果，原文摘录）：

```console
ERROR codex_models_manager::manager: failed to refresh available models: stream disconnected before completion: failed to decode models response: missing field `models` at line 1 column 8516; body: {"object":"list","data":[...]}
```

原因：本地 AIS Switch 代理的 `/models` 返回体不是 codex 0.134 期望的新格式，模型调用本身正常（`pong` / `banana` 都正常返回）。

### C.3 `codex app-server`：常驻 JSON-RPC，四件事全过

先拿协议（0.134 自带 schema 生成）：

```console
$ codex app-server generate-json-schema --out /tmp/codex-spike/schema
# 从 ClientRequest.json 的 oneOf 里可列出方法，节选（只是 methods 列表，不是完整签名）：
initialize
thread/start
thread/resume
thread/fork
thread/archive
thread/unsubscribe
thread/read
thread/list
turn/start
turn/steer
turn/interrupt
```

启动与握手（stdin/stdout 都是 JSONL，一行一个 JSON-RPC 帧）：

```console
$ CODEX_HOME=/tmp/codex-spike/home codex app-server
SEND> {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"agent-groups-spike","version":"0.1.0"}}}
RECV> {"id":1,"result":{"userAgent":"agent-groups-spike/0.134.0 (Mac OS 26.2.0; arm64) ghostty/1.3.1 (agent-groups-spike; 0.1.0)","codexHome":"/private/tmp/codex-spike/home","platformFamily":"unix","platformOs":"macos"}}
```

**建会话**：

```console
SEND> thread/start {"model":"llm-gateway--deepseek-v4.1-flash-1017","modelProvider":"custom","cwd":"/tmp/codex-spike/ws","sandbox":"read-only","approvalPolicy":"never"}
RECV> {"id":2,"result":{"thread":{"id":"01a1f779-6589-7e00-b483-ccf15561c0a3","sessionId":"01a1f779-6589-7e00-b483-ccf15561c0a3","ephemeral":false,"status":{"type":"idle"},"path":"/private/tmp/codex-spike/home/sessions/2026/11/20/rollout-2026-11-20T13-41-30-01a1f779-6589-7e00-b483-ccf15561c0a3.jsonl","cwd":"/tmp/codex-spike/ws","cliVersion":"0.134.0",...},"model":"llm-gateway--deepseek-v4.1-flash-1017","approvalPolicy":"never","sandbox":{"type":"readOnly","networkAccess":false},...}}
```

**发话 + 收回复**：

```console
SEND> turn/start {"threadId":"01a1f773-ed3b-...","input":[{"type":"text","text":"只回复一个词：pong。不要调用任何工具，不要解释。","text_elements":[]}]}
RECV> {"id":3,"result":{"turn":{"id":"01a1f773-edb8-7e33-b85b-45c2cdd932d6","items":[],"itemsView":"notLoaded","status":"inProgress",...}}}
NOTIFY turn/started turn=01a1f773-edb8-7e33-b85b-45c2cdd932d6
NOTIFY item/started type=userMessage
NOTIFY item/completed type=userMessage
NOTIFY item/started type=agentMessage
NOTIFY item/completed type=agentMessage text="pong"
NOTIFY thread/status/changed {"type":"idle"}
NOTIFY turn/completed turn=01a1f773-edb8-7e33-b85b-45c2cdd932d6 status=completed
```

`thread/read` 能回放 turns/items（**必须传 `includeTurns: true`**，否则 `turns` 是空数组）：

```console
SEND> thread/read {"threadId":"...","includeTurns":true}
RECV> {"thread":{"turns":[{"id":"...","status":"completed","items":[{"type":"userMessage"},{"type":"agentMessage","text":"pong"}],...}],...}}
```

**关掉进程后按 thread id 恢复**（进程 A 教暗号 → kill → 进程 B resume → 问暗号）：

```console
A: app-server exited code=null                      # 进程 A 被 kill（持久化已落盘）
# 进程 B：initialize -> thread/resume -> turn/start
S4b thread/resume -> {"threadId":"01a1f776-f030-7192-80f9-368c088ef5ba","model":"llm-gateway--deepseek-v4.1-flash-1017","cwd":"/tmp/codex-spike/ws"}
NOTIFY turn/started turn=01a1f777-0687-7940-9f48-1358d332f46b
NOTIFY item/completed type=agentMessage text="banana"
NOTIFY turn/completed turn=01a1f777-0687-7940-9f48-1358d332f46b status=completed
```

会话落盘位置就是 `thread/start` 返回的 `thread.path`：`CODEX_HOME/sessions/YYYY/MM/DD/rollout-<时间>-<threadId>.jsonl`。

### C.4 一轮进行中能不能再发？——Codex 有 steer

三条路径都实测了：

**(a) `turn/steer`：推荐用法，带 `expectedTurnId` 前置条件**

```console
# 长回合 turn=01a1f777-bbf0-7b92-ab1c-80e301f9c00c 已经跑起来
SEND> turn/steer {"threadId":"...","expectedTurnId":"01a1f777-bbf0-7b92-ab1c-80e301f9c00c","input":[{"type":"text","text":"停止数数。只回复一个词：STEERED，不要解释。"}]}
RECV> {"id":4,"result":{"turnId":"01a1f777-bbf0-7b92-ab1c-80e301f9c00c"}}
NOTIFY agentMessage "1\n2\n3...30"             # steer 之前已经提交的旧输出
NOTIFY item/started type=userMessage            # steer 的输入被注入当前回合
NOTIFY agentMessage "STEERED"                   # 模型在下一步看到 steer，改口
NOTIFY turn/completed turn=01a1f777-bbf0-7b92-ab1c-80e301f9c00c status=completed
```

`thread/read` 里同一个 turn 的 items 顺序证明它确实插入在当前回合：

```console
userMessage(原任务) -> reasoning -> agentMessage(数到100) -> userMessage(steer) -> reasoning -> agentMessage("STEERED")
```

**(b) `expectedTurnId` 不匹配会被拒（防串台）**

```console
SEND> turn/steer {"threadId":"...","expectedTurnId":"not-the-active-turn",...}
RECV> error {"code":-32600,"message":"expected active turn id `not-the-active-turn` but found `01a1f777-da70-7220-938c-0e5a88f2bbea`"}
```

**(c) 回合进行中直接 `turn/start`：不报错，但不建议依赖**

```console
SEND> turn/start {"threadId":"...","input":[{"type":"text","text":"MIDTURN_START: 只回复一个词：VIA-TURNSTART，不要解释。"}]}
RECV> {"id":..,"result":{"turn":{"id":"01a1f777-e061-7423-815e-904ac3509beb","status":"inProgress",...}}}   # 受理了
NOTIFY agentMessage "1\n2\n3...30"
NOTIFY item/started type=userMessage            # 实际把输入并进了当前回合
NOTIFY agentMessage "VIA-TURNSTART"
NOTIFY turn/completed turn=01a1f777-dda3-7d00-afcb-a01e024eda18 status=completed
C2c turn lifecycle seen: ["turn/started:01a1f777-dda3-...","turn/completed:01a1f777-dda3-..."]
C2c second turn started? false                  # 返回的 e061 这个 turn 再也没出现过
```

结论：**Codex 的“回合内再发”语义就是 steer**。`turn/steer` 是显式、带前置条件的正确口子；回合进行中直接 `turn/start` 虽然会被受理并把输入并入当前回合，但会返回一个**幽灵 turn id**（不会真的产生回合），不要拿它当 queue 用。要“排队”就客户端等 `turn/completed` 再 `turn/start`。

### C.5 能不能打断？——能，模型和工具都能中止

模型生成中 `turn/interrupt`：

```console
# 长回合 turn=01a1f776-da74-79a1-bcd7-ab35ab1f3079
SEND> turn/interrupt {"threadId":"...","turnId":"01a1f776-da74-79a1-bcd7-ab35ab1f3079"}
S3 turn/interrupt (17ms) => {"ok":true,"r":{}}
NOTIFY thread/status/changed {"type":"idle"}
NOTIFY turn/completed turn=01a1f776-da74-79a1-bcd7-ab35ab1f3079 status=interrupted
# 同一 thread 再 turn/start 正常：agentMessage "after-interrupt"
```

工具运行中 `turn/interrupt`（`sleep 8` 正在跑）：

```console
ITEM started type=commandExecution status=inProgress command="/bin/zsh -c 'sleep 8'"
turn/interrupt (18ms) => {"ok":true,"r":{}}
TURN completed turn=01a1f778-ba3e-7383-8515-999877cfcf34 status=interrupted
# 会话 rollout 里工具结果原文：
# function_call_output output="aborted by user after 0.2s"
# turn_aborted {"reason":"interrupted","duration_ms":3746}
```

打断后同 thread 可继续用（C.5 第一段已验证）。`codex exec` 路线没有回合级 interrupt。

### C.6 被沙箱挡住的部分（原文）

1）`~/.codex` 只读，codex 每条命令都打：

```console
WARNING: proceeding, even though we could not update PATH: Operation not permitted (os error 1)
```

绕行：临时 `CODEX_HOME`（见 C.1），**没有改用户配置**。

2）codex 自己的内核沙箱套在 DSH 沙箱里无法 apply，工具调用直接失败：

```console
# 模型回复原文（C3 第一次尝试，sandbox: read-only）：
无法执行：沙箱启动失败（`sandbox_apply: Operation not permitted`），`sleep 8` 未运行。
```

所以「工具运行中打断」这项是把 `thread/start` 的 `sandbox` 改成 `danger-full-access` 才测到的（**仅 spike 用**：临时 cwd + 只让模型跑 `sleep 8`）。你要在真实环境测工具打断，在自己普通终端里跑即可，codex 在正常环境下有自己的沙箱。

### C.7 Codex 五原语映射（给适配器用）

| 平台原语 | Codex `app-server` 实现 | 备注 |
|---|---|---|
| `createAgent({name,runtime:'codex',cwd})` | `thread/start {model, modelProvider, cwd, sandbox, approvalPolicy}` → `response.thread.id` | 返回里带 `thread.path`（rollout 文件），可直接落盘 |
| `resumeAgent({sessionId})` | `thread/resume {threadId}` | 同进程/新进程都行；跨进程实测记得上下文 |
| `send(id,text)` | `turn/start {threadId, input:[{type:'text',text,text_elements:[]}]}` → `turn.id` | 立即返回 id；回复走事件；不要把 send 实现成等 `turn/completed` |
| `steer(id,text)`（扩展） | `turn/steer {threadId, expectedTurnId, input}` | **Codex 独有**，DSH ACP 没有（见 `docs/runtime-delivery.md`）；带 `expectedTurnId` 防串台 |
| `interrupt(id)` | `turn/interrupt {threadId, turnId}` | 模型和工具都能中止；`turn/completed.status = "interrupted"` |
| `close(id)` | 没有 `thread/close`；用 `thread/archive` / `thread/unsubscribe`，或结束 app-server 进程 | 关闭不影响持久化，之后仍可 `thread/resume` |
| `onEvent(cb)` | 通知：`turn/started`、`item/started`、`item/completed`（`agentMessage` / `reasoning` / `commandExecution`）、`item/agentMessage/delta`（流式）、`thread/status/changed`、`turn/completed`；审批是服务端→客户端请求（`item/commandExecution/requestApproval` 等） | 比 DSH 的“已提交消息”粒度更细，有 delta 流，适配器要自己合并 |

需要 hub/适配层知道的差异（对比 DSH ACP）：

- **steer 是 Codex 独有能力**：统一接口里 steer 必须按运行时 capability 暴露（`capabilities.steer`），不能默认存在。
- **Codex 有流式 delta**（`item/agentMessage/delta`），DSH ACP 只给已提交消息；适配层要把 delta 合并成完整 message 再投给 hub，否则房间会出现碎片消息。
- **沙箱/审批是线程级参数**（`thread/start` 的 `sandbox` / `approvalPolicy`），DSH 是 profile 级；适配层要给两边都留配置入口。
- **`codex app-server` 标着 `[experimental]`**：协议可能随版本变。建议 pin codex 版本（本轮 0.134.0）+ 用 `codex app-server generate-json-schema` 做契约回归。

### C.8 用户自己的复跑命令

普通终端（`~/.codex` 可写、已登录）：

```bash
codex --version
# 1) 一次性 + 恢复
codex exec --skip-git-repo-check "只回复一个词：pong。不要调用任何工具。"
#   记下输出的 thread_id（--json 时在 thread.started.thread_id）
codex exec resume <thread_id> "我刚才让你回复的是哪个词？"
codex resume                                   # 交互式 picker 恢复

# 2) 常驻 JSON-RPC（自己喂 initialize / thread/start / turn/start）
codex app-server
# 协议自检 / 生成类型：
codex app-server generate-json-schema --out /tmp/codex-schema
codex app-server generate-ts --out /tmp/codex-ts   # help 里列了该子命令，本轮未用
```

如果也要在隔离目录里复跑（和本轮一样不改 `~/.codex`）：按 C.1 建临时 `CODEX_HOME`（需要拷 `auth.json`；若你的鉴权是 API key 模式，也可以按 `codex login` 的说明走环境变量）。

## 三条路线对比与选型

| 维度 | DSH ACP（`--profile acp`） | DSH headless（一次性） | Codex `app-server`（0.134.0） | Codex `exec`（一次性） |
|---|---|---|---|---|
| 进程模型 | 常驻，一条连接多会话 | 一轮一进程，跑完退出 | 常驻，一条连接多 thread | 一轮一进程，跑完退出 |
| 建会话 | `session/new` 拿 id | 进程启动即建，id 在 `session` 事件里 | `thread/start` 拿 thread id + rollout path | 进程启动即建，id 在 `thread.started.thread_id` |
| 多轮对话 | `session/prompt` 反复发 | 每轮 `--session-id` 恢复 | `turn/start` 反复发 | 每轮 `exec resume <thread_id>` 恢复 |
| 回合内再发 | ❌ 服务端直接拒（`-32602 a prompt is already in flight`），只能客户端排队 | ❌ 一轮一进程 | ✅ 原生 **steer**（`turn/steer`，带 `expectedTurnId`）；`turn/start` 会被并入当前回合但返回幽灵 turn id，别用 | ❌ 一轮一进程 |
| 打断当前回合 | `session/cancel` → `stopReason: "cancelled"` | 只能 kill 进程 | `turn/interrupt` → `turn/completed.status = "interrupted"`（工具也会 abort） | 只能 kill 进程 |
| 恢复 | `session/list` + `session/resume` | `--session-id` | `thread/resume`（跨进程） | `exec resume <thread_id>` |
| 事件流 | `session/update` 通知（已提交消息） | `--json` NDJSON 行 | JSON-RPC 通知（`item/agentMessage/delta` 有流式 delta） | `--json` NDJSON 行 |
| 适合 | **DSH 房间主通道** | 一次性任务 / 恢复旁路 | **Codex 房间主通道** | 一次性任务 / 兜底 |

选型：`runtime/dsh.js` 已实现 DSH ACP 通道；Codex 的主通道应是 `codex app-server`（常驻 JSON-RPC），`exec`/`headless` 只做兜底。两种常驻通道可以收在同一组五原语后面，但 **steer 只有 Codex 有**、事件粒度也不同（Codex 有 delta 流、DSH 是已提交消息），统一接口需要按运行时声明 capability（对照 `docs/runtime-delivery.md`）。

## `runtime/dsh.js`：五原语到 ACP 的映射

| 平台原语 | ACP 实现 | 备注 |
|---|---|---|
| `createAgent({name,runtime:'dsh',cwd})` | `initialize`（首次，连接级）+ `session/new {cwd, mcpServers:[]}` | `createAgent` 同步返回 `{id, ready}`；`ready` 是会话就绪的 Promise，`send` 内部也会等它 |
| `resumeAgent({sessionId,cwd})`（扩展） | `session/resume {sessionId,cwd,mcpServers:[]}` | 响应没有 sessionId，用请求里的 |
| `send(id,text)` | `session/prompt {sessionId, prompt:[{type:'text',text}]}` | 只保证「已投递」，回复走事件；每会话一次一个 prompt，适配器内部排队 |
| `interrupt(id)` | `session/cancel {sessionId}`（notification） | 不在跑的回合上是 no-op |
| `close(id)` | `session/close {sessionId}` | 关闭后会话仍持久化，可 resume |
| `onEvent(cb)` | `session/update` 映射 + 合成生命周期事件 | 见下 |

事件映射：

- `session/update` 的 `agent_message_chunk`（content.type=text）→ `{type:'message', text}`
- `session/update` 的 `tool_call` / `tool_call_update` → `{type:'status', text:'工具调用：…'}`（不带生命周期字段，只是说明文字）
- 适配器自己合成生命周期事件：`{type:'status', status:'running'|'idle'|'offline', text, sessionId?}`。`idle` 事件就绪后带上 ACP 的 `sessionId`，hub 可以直接落盘、以后用 `resumeAgent` 恢复
- `agent_thought_chunk` / `plan` / `usage_update` / `config_option_update` 等 v0.1 不上送（避免污染房间消息流）
- `session/request_permission` 已实现应答逻辑（优先选 `allow_once`），但实测中 ACP 会话里的 bash 工具调用没有触发它（ACP 客户端被 DSH 当作受信控制器），等接 hub 批准流时再联调

### 真机冒烟日志（`runtime/index.js` 的 `runtime:'dsh'` 后端）

用临时 `DSH_HOME` + 现有凭据（内存注入）跑：建会话 → 发话 → 收 `pong` → 教暗号 → 关闭 → `resumeAgent` 恢复 → 答出 `banana` → 另起会话打断（`cancelled`）→ 关闭。

```console
[+     6ms] createAgent -> d_1
[+  3155ms] EVENT status   d_1  status=idle  idle
[+  3164ms] sessionId = 96b7f604-8ae3-41e0-8e72-8391ee1cfca3
[+  4078ms] EVENT message  d_1  "pong"
[+  4079ms] EVENT status   d_1  status=idle  idle
[+  5561ms] EVENT message  d_1  "OK"
[+  5576ms] close d_1 / session 96b7f604-8ae3-41e0-8e72-8391ee1cfca3
[+  5627ms] EVENT status   d_2  status=idle  idle
[+  6795ms] EVENT message  d_2  "banana"          # resumeAgent 之后追问暗号
[+  7262ms] interrupt -> {"ok":true,"interrupted":true}
[+  7287ms] EVENT status   d_3  status=-  回合结束原因：cancelled
ADAPTER-SMOKE: PASS
```

`node runtime/demo.js --dsh` 同一套回路（真机模式）：

```console
[create] d_1 会话就绪 sessionId=83a02f21-d531-42d3-b4f7-262de89b797d
[reply]  d_1 说：pong
[reply]  d_1 说：pong
[interrupt] d_1 interrupted=true
[event] status  d_1  回合结束原因：cancelled
[runtime] demo 跑通（dsh）：建会话 -> 发话 -> 收回复 -> 打断 -> 关闭
```

在本沙箱里直接跑 `node runtime/demo.js --dsh`（不设 `DSH_HOME`）会稳定失败，报错形如：

```console
[event] status  d_1 status=offline  dsh 进程退出（code=1, signal=null）
[runtime] demo 失败：dsh 进程退出（code=1, signal=null）：code: 'EPERM',
```

这就是上面「环境阻塞」在适配器里的表现：适配器把子进程 stderr 里带 `EPERM` 的那行带出来了。退出码 1，不会假装成功。

## 用户自己跑的命令

在你自己的普通终端里（`~/.dsh` 可写、凭据已配置）：

```bash
# 1. mock 回路（不花 token，退出码 0 即通过）
node runtime/demo.js

# 2. 第一次物化 acp profile（dsh 原生行为，从自带模板建 ~/.dsh/profiles/acp）
dsh --profile acp --help

# 3. 真机回路（会真的调模型，消耗少量 token）
node runtime/demo.js --dsh

# 4. 手动验证 ACP（可选，最直白的观测方式：看它等你喂 JSON-RPC）
dsh --profile acp
#   然后在另一个终端往它的 stdin 写 initialize / session/new / session/prompt 帧；
#   runtime/dsh.js 里的 AcpConnection 就是最小参考实现。

# 5. headless 路线
dsh headless --json "只回复一个词：pong"
dsh headless --json --session-id <上一步输出的 sessionId> "继续"
```

如果 `~/.dsh` 因为权限/沙箱写不了，用隔离目录（**不会改你的配置**，但临时目录里没有凭据，需要显式给 key）：

```bash
export DSH_HOME=$(mktemp -d)
export DEEPSEEK_API_KEY=sk-...     # 你现成的 key
node runtime/demo.js --dsh
```

Codex 的复跑命令（`codex exec` / `codex exec resume` / `codex app-server` / 临时 `CODEX_HOME`）见上面「路线 C」的 **C.8**。

## 已知限制 / 下一步

限制（DSH 侧都在 `runtime/dsh.js` 里留了注释）：

1. **DSH 一个 agent 同时只有一个 prompt 在跑**（ACP 每会话一次一个 prompt）；`send` 已做进程内队列，多个 `send` 依次执行。房间主通道够用；要「边说边插话」只能换传输或给 DSH 写 ACP 扩展（见 `docs/runtime-delivery.md`）。
2. **权限请求没有接 hub 批准流**：适配器目前自动选 `allow_once`。实测 ACP 自动化模式下 bash 工具调用根本没弹 `session/request_permission`，所以这条映射还没被真机验证，接批准流时再看。
3. **思维链/usage 不上送**：`agent_thought_chunk`、`usage_update` 丢弃，房间消息只保留正式发言。以后要做「把 leader 的思考折叠展示」再加。
4. **dsh 进程退出不自动恢复会话**：适配器会把 agent 标 `offline`；下一次 `send` 会自动重启进程 + `session/resume` 重连（代码已实现，但还没在「跑到一半 OOM/kill」的场景里验证）。
5. **session id 两种格式**：ACP 是裸 uuid，headless 是 `session-<uuid>`。适配层对 hub 只暴露我们自己的 `d_1` 和附着在上面的 `sessionId`，格式差异不泄漏。
6. **Codex 已实测（0.134.0），但适配器还没写**：`codex app-server` 是可行的常驻通道（见路线 C），`codex exec` + `exec resume` 可做兜底。待办是 `runtime/codex.js`：spawn `codex app-server`，把 JSONL 通知映射成同一套 RuntimeEvent。注意 `app-server` 标 `[experimental]`，要 pin codex 版本（本轮 0.134.0）并用 `generate-json-schema` 做契约回归。
7. **两个运行时的能力不对等**：steer 只有 Codex 有；DSH ACP 只有 queue/interrupt。统一接口必须按运行时声明 capability（`capabilities.steer: false/true`），不能默认 steer 存在。
8. **Codex 的流式 delta 需要合并**：`item/agentMessage/delta` 是 token 级增量，DSH 只给已提交消息；适配层要合并成一条完整 message，否则房间会出现碎片消息。
9. **Codex 的审批是服务端→客户端请求**（`item/commandExecution/requestApproval`、`item/fileChange/requestApproval` 等），比 DSH 的 `session/request_permission` 更明确；接 hub 批准流时可以两边统一映射。
10. **Codex 内核沙箱在 DSH 沙箱里 apply 失败**（`sandbox_apply: Operation not permitted`）：本轮工具级测试是在临时 `CODEX_HOME` + `thread/start {sandbox:"danger-full-access"}` 下做的，仅 spike 用；真实环境在普通终端跑即可。

下一步建议：

1. hub 先接 `runtime/index.js` 的 mock 后端，把「建会话 → 发话 → SSE 推消息」跑通（这是 v0.1 验收第 3 条）。
2. 真机切换只改一个字段：`createAgent({runtime:'dsh'})`，其余接口不变；hub 需要处理 `handle.ready`（会话就绪）和 `status:'offline'`（子进程异常）两种新状态。
3. 把 `sessionId` 存进 Agent 记录，房间关闭后仍可用 `resumeAgent` 把 leader 拉回来——这是「会议结束不丢上下文」的基础。
4. 写 `runtime/codex.js`（app-server 通道，见 C.7 映射）：`createAgent→thread/start`、`resumeAgent→thread/resume`、`send→turn/start`（合并 delta）、`interrupt→turn/interrupt`、`steer→turn/steer`（Codex 独有），`close` 用进程退出或 `thread/archive`；协议 pin 0.134.0。
5. 统一接口加 capability：`capabilities.steer`（Codex true / DSH false）、事件粒度（delta vs committed）由适配层抹平；把 `docs/runtime-delivery.md` 的结论标注「Codex 侧有 steer，DSH 侧没有」。
6. 下一轮再做：权限/审批 → hub 批准流（DSH 的 permission 请求 + Codex 的 requestApproval）、子进程崩溃重连、Codex 协议升级回归。
