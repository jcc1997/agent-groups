# 验证 2：leader 拉起并管理下属（真机端到端）

- 日期：2026-11-20
- 环境：macOS（Apple Silicon），`node v20.19.6`（controller），`dsh 0.2.2-rc.5`（子进程），模型 `deepseek-v4-flash`
- 范围：验证清单第 2 条「leader 能不能通过我们的平台拉起并管理下属」
- 产出：`spike/nested/`（可运行脚本 + 本次运行的完整日志）、本文
- 未改动：`runtime/`、`hub/`、`web/`、`prototype/`（只读引用 `runtime/index.js`、`runtime/dsh.js`）

## 结论速览

**跑通了。** 一个真实 DSH 会话（leader）通过一个属于我们自己的 MCP stdio 工具，真的建了另一个
DSH 会话（下属）、把任务派过去、收回下属的正式回复、再关掉它；全程没有用 DSH 原生 subagent。
失败路径也跑了一遍：给不存在的下属派话会被平台拒绝，leader 能把错误如实回给用户。

一次真实运行（`AG_RUN_ID=final`）的关键数字：

| 指标 | 结果 |
|---|---|
| 检查项 | **19/19 通过**（`RESULT: PASS`） |
| leader 会话 | `83271733-76e1-44e4-86b9-69e5c336700b`（真实 ACP session） |
| 下属会话 | `56b3d860-ad88-4a8c-a86b-b64852a62c8d`（另一个真实 ACP session，≠ leader） |
| 端到端耗时 | ~30s（建 leader ~2s；建下属 ~2.2s；下属干活 ~13.5s） |
| 用到的工具 | 只有 `mcp__agent_groups__create_worker / send_to_worker / wait_for_worker_reply / close_worker` |
| 原生委派工具 | 临时 profile 里全部 `disabled: true`；leader transcript 的 73 个工具定义中一个原生委派工具都没有 |
| `~/.dsh` 写入 | 0 字节（`DSH_HOME` 指到临时目录，凭据只走子进程 env） |

结论一句话：**「leader 通过平台起下属并管理它」在 DSH ACP 上成立，且不需要 DSH 原生 subagent；
真正的平台缺口在 `runtime/dsh.js` 不接受 per-agent 的 MCP 工具声明，本次在 spike 层补丁绕过，
进 hub 之前要把这个注入口补上（见文末「卡点」）。**

## 架构：谁在管理谁

```
controller（spike/nested/run-e2e.js，node v20）
  └─ dsh --profile acp（leader 会话，runtime/dsh.js 拉起）
       └─ node spike/nested/mcp-server.js（leader 的「平台工具」，MCP stdio）
            └─ runtime/index.js -> dsh --profile acp（下属会话，可多个 session 共用一条连接）
```

- leader 是我们自己的一个 ACP 会话，工具面 = DSH 基础工具 + **我们注入的 MCP 工具**。
- MCP server 不是 DSH 内置的，它是平台给 leader 的「管理下属」通道；它内部再通过
  `runtime/index.js` 的适配器起下属 DSH 会话。所以这是「平台管平台」，不是 DSH 自己嵌套 subagent。

工具映射（DSH 会给 MCP 工具加 `mcp__<serverName>__` 命名空间）：

| 平台能力 | leader 侧工具名 | MCP server 内部动作 |
|---|---|---|
| 建下属 | `mcp__agent_groups__create_worker` | `runtime.createAgent({runtime:'dsh'})` -> `session/new` |
| 派话 | `mcp__agent_groups__send_to_worker` | `runtime.send` -> `session/prompt`（排队语义） |
| 收回复 | `mcp__agent_groups__wait_for_worker_reply` | 听 `onEvent` 的 `message` + `idle` |
| 关下属 | `mcp__agent_groups__close_worker` | `runtime.close` -> `session/close` |
| 看列表 | `mcp__agent_groups__list_workers` | 内存里的下属表 |

## 怎么复跑

```bash
cd /Users/jinchao.chen/Desktop/agent/agent-group
./spike/nested/run-e2e.sh                 # 推荐：带 tee，console 输出也留档
# 或
node spike/nested/run-e2e.js

# 换 run id（日志文件名前缀）
AG_RUN_ID=my-run ./spike/nested/run-e2e.sh
```

- 退出码 `0` = 19 项断言全过；输出末尾有 `RESULT: PASS/FAIL` 和每条 `[check]`。
- 需要 PATH 里有 `dsh`（真机）、`zstd`（只用于解 leader transcript 取证；没有会跳过取证，不影响平台结论）。
- 真机跑会消耗少量 token，一次约 30 秒。
- 幂等：每次运行自动建新的临时 `DSH_HOME`（`$TMPDIR/ag-nested-<run_id>/dsh-home`），不会碰 `~/.dsh`。
  只有显式设 `AG_USE_EXISTING_DSH_HOME=1` 才会复用现有 `DSH_HOME`。

### 环境限制与绕法（必读）

本任务跑在受限沙箱里，**`~/.dsh` 只读**，而 dsh 每次启动都会重写 `profiles/<name>/cordis.yml`，直接跑必然 `EPERM`。
绕法（全部在脚本里自动做，没有改用户配置）：

1. **`DSH_HOME` 指到临时目录**（dsh 官方开关）。`~/.dsh` 一个字节不写，profile 从自带模板物化到临时目录。
   注意：在 DSH 自己拉起的 agent 沙箱里，父进程会带一个 `DSH_HOME=~/.dsh`，所以脚本默认**覆盖**它，
   日志里会打 `父进程带了 DSH_HOME=...，覆盖为本次临时目录`。
2. **凭据只在内存里流转**：从 `~/.dsh/.credentials.yaml` 读出 `DEEPSEEK_API_KEY`，
   只注入子进程环境变量（leader dsh、MCP server、下属 dsh 都从 env 继承），不落盘、不打印。
3. 临时 profile 里额外禁用了 DSH 原生委派工具（见下一节），同样只改临时目录。

## 关键实现点

### 1. leader 怎么拿到我们的工具（MCP stdio + 一个 runtime 缺口）

ACP `session/new` 原生支持 `mcpServers` 声明，DSH 会把每个 server 挂成该会话的 Agent 级 MCP client，
工具以 `mcp__<serverName>__<rawName>` 暴露给模型。本次声明：

```js
mcpServers: [{
  name: 'agent_groups',
  command: process.execPath,                       // 必须绝对路径（DSH 校验）
  args: ['/.../spike/nested/mcp-server.js'],
  env: [                                           // 必须显式传：DSH 会 scrub DSH_*/凭据形状变量
    {name:'DSH_HOME', value:'...'}, {name:'DEEPSEEK_API_KEY', value:'...'},
    {name:'AG_WORKSPACE', value:'...'}, {name:'AG_LOG_FILE', value:'...'},
    {name:'HOME', value:'...'}, {name:'PATH', value:'...'},
  ],
}]
```

**缺口**：`runtime/dsh.js` 的 `_startSession()` 目前把 `mcpServers` 写死成 `[]`，`runtime/index.js` 的
`createAgent({name,runtime,cwd})` 也没有这个字段，所以**平台现在没法给某个会话挂工具**。
本次在 spike 层用最小补丁绕过（不改 `runtime/`）：给 `AcpConnection.request` 包一层，
只对 `session/new` / `session/resume` 注入 `mcpServers`：

```js
connection.request = (method, params, timeoutMs) => {
  if (method === 'session/new' || method === 'session/resume')
    return originalRequest(method, { ...params, mcpServers }, timeoutMs);
  if (method === 'session/prompt') return originalRequest(method, params, 240_000); // 见卡点 2
  return originalRequest(method, params, timeoutMs);
};
```

建议进 hub 前把 `createAgent` 的 spec 扩成 `{name, runtime, cwd, mcpServers}`，并透传到
`session/new` 和 `session/resume`（两处都要，否则 resume 之后工具会丢）。

### 2. MCP server 本身（`spike/nested/mcp-server.js`）

- 只用 Node 标准库实现 MCP stdio：一行一条 JSON-RPC；`initialize` 原样回客户端版本
  （本次 `2025-11-25`），**`capabilities.tools` 必须声明**，否则 DSH 的 MCP client 不会 `tools/list`。
- 兼容新版 SDK 的 era 探测：DSH 用 `@modelcontextprotocol/client 2.2.0`，连接前会先在一个
  **一次性 sibling 进程**里发 `server/discover`。我们的 server 对未知方法回 `-32601`，
  SDK 回落到 2025 `initialize` 握手。日志里能直接看到「server_start → SIGTERM → server_start → initialize」
  两次进程（见证据日志），所以 MCP server 启动阶段必须无状态、不能import 时就拉子进程。
- 下属会话用的是 `runtime/index.js` 的 `createRuntime()`（不是门面单例），
  一个 MCP server 进程里只建一次 `DshRuntime`：**一条 dsh ACP 连接承载多个下属 session**。
- `wait_for_worker_reply` 的语义：记录本轮 `message` 起点，等「出现新 message」且「状态回 idle」，
  再把这一轮消息拼起来返回；不是轮询模型。

### 3. 怎么保证「全程不用原生 subagent」

分三层取证，而不是只靠一句提示词：

1. **配置层**：临时 DSH_HOME 的 `profiles/acp/cordis.patch.yml` 把原生委派工具行关掉
   （`tool-subagent` / `tool-subagent-fork` / `tool-subagent-control` / `tool-agent-team` / `tool-workflow`）。
   `dsh --profile acp --dump-config` 的合成配置里这 5 行都是 `disabled: true`（对照
   `--dump-default-config` 里它们本来存在）。
2. **模型工具面**：从 leader 自己的会话落盘（`session.v4.jsonl.zstd`，`zstd -dc` 解开）提取工具定义，
   73 个工具里 11 个原生委派工具名（`subagent`、`subagent_fork`、`workflow`、`team_task_*`、
   `send_message`、`wait_agent`、`list_agents`、`interrupt_agent`）**一个都没有**；
   同时 5 个 `mcp__agent_groups__*` 工具都在。
3. **行为层**：leader 事件流里的 `tool_call` 序列只有我们 4 个工具（+ 失败路径里的 1 次 `send_to_worker`），
   没有原生委派工具调用。

### 4. 投递语义（沿用 task-3 的结论）

- `send_to_worker` = 排队投递（ACP 每会话一次一个 prompt，`runtime/dsh.js` 内部 FIFO）；
- `wait_for_worker_reply` = 等事件流，不阻塞 ACP 连接，也不要求下属「说完才算一个回合」；
- 没有 steer/插入：本轮验证不需要它，v0.1 的「排队默认 + 打断显式」不变。

## 真实运行日志（关键段）

完整日志在 `spike/nested/logs/`，下面是 `AG_RUN_ID=final` 的原文摘录。

### 环境与准备（`logs/e2e-final.log`）

```console
[+     2ms] env: 父进程带了 DSH_HOME=/Users/jinchao.chen/.dsh，覆盖为本次临时目录（沙箱里 ~/.dsh 只读）
[+     3ms] env: DSH_HOME=/var/folders/.../T/ag-nested-final/dsh-home
[+     3ms] env: DEEPSEEK_API_KEY=已注入（长度 35，不打印）
[+   108ms] dsh --version = 0.2.2-rc.5
[+  2393ms] acp profile 已就绪：Usage: dsh --profile acp [options]
[+  2393ms] acp profile patch: 已写入 .../profiles/acp/cordis.patch.yml（禁用 tool-subagent / ... / tool-workflow）
[+  2622ms] --dump-config: composed -> spike/nested/logs/composed-profile-final.yml（400 行），default -> .../default-profile-final.yml
[+  2622ms] [check] PASS 临时 profile 的合成配置里原生委派工具行全部 disabled
[+  2622ms] [check] PASS 对照：不带用户 patch 的默认 profile 里这些工具行是存在的
[+  2622ms] mcpServers 声明: name=agent_groups command=.../node args=[.../spike/nested/mcp-server.js]
[+  2622ms] mcpServers env 显式注入: DSH_HOME, DEEPSEEK_API_KEY, AG_WORKSPACE, AG_WORKER_CWD, AG_LOG_FILE, HOME, PATH
[+  2623ms] [patch] 已给 AcpConnection.request 打补丁：session/new->mcpServers、session/prompt->240s
[+  2625ms] [1] createAgent -> d_1
[+  4684ms] [patch] session/new 注入 mcpServers=[agent_groups]
[+  4801ms] [event] status   d_1  status=idle  idle
[+  4801ms] [1] leader 就绪 id=d_1 sessionId=83271733-76e1-44e4-86b9-69e5c336700b
```

### 用户一句话 -> leader 派人 -> 拿回复 -> 关人

用户输入（`[2] prompt`）：

```text
派个人去看一下 runtime/dsh.js。

必须用我们平台的工具完成，按顺序调用：
1) mcp__agent_groups__create_worker 建一个下属；
2) mcp__agent_groups__send_to_worker 把任务派给它，让它回答「runtime/dsh.js 一共多少行、主要负责什么」；
3) mcp__agent_groups__wait_for_worker_reply 收它的回复；
4) mcp__agent_groups__close_worker 关掉它。
不要用 subagent / workflow / agent-team 之类的原生委派工具（这台机器上已经关掉了）。
拿到下属回复后，用两三句话把结论回给我，并说明你派的是哪个下属会话。
```

事件流（时间戳相对 controller 启动）：

```console
[+  5980ms] [event] status   d_1  工具调用：mcp__agent_groups__create_worker
[+  8213ms] [event] status   d_1  工具completed：call_00_ET_UcPVq7E50imgDdRPJORc3325
[+  9459ms] [event] status   d_1  工具调用：mcp__agent_groups__send_to_worker
[+  9476ms] [event] status   d_1  工具completed：call_00_ET_ast8HNFcsqSJYNQanEqC6464
[+ 10461ms] [event] status   d_1  工具调用：mcp__agent_groups__wait_for_worker_reply
[+ 24027ms] [event] status   d_1  工具completed：call_00_ET_cI2kagSevuYpIvXQaoRK7757
[+ 25364ms] [event] status   d_1  工具调用：mcp__agent_groups__close_worker
[+ 25392ms] [event] status   d_1  工具completed：call_00_hh3fVWoIueRPMhT2pPxg0997
[+ 27686ms] [event] message  d_1  "我派出的下属会话是 dsh-inspector（worker_id `d_1`，session_id `56b3d860-...`），
                                    按顺序完成了建会话 → 派任务 → 收回复 → 关闭的流程，该下属已关闭。
                                    结论：`runtime/dsh.js` 共 717 行 ..."
[+ 27687ms] [2] leader 工具调用序列: ["mcp__agent_groups__create_worker","mcp__agent_groups__send_to_worker",
                                     "mcp__agent_groups__wait_for_worker_reply","mcp__agent_groups__close_worker"]
[+ 27687ms] [2] leader 回合结束：2 条 message，状态序列 running > idle
```

### 失败路径（第二个回合）

```console
[+ 27687ms] [2b] 用户发话（失败路径）：给不存在的 ghost-404 派话
[+ 28754ms] [event] status   d_1  工具调用：mcp__agent_groups__send_to_worker
[+ 28774ms] [event] status   d_1  工具failed：call_00_mm3pEYZJPdyuh9jlsyLG6949
[+ 29961ms] [event] message  d_1  "我按要求只调用了一次 send_to_worker，worker_id 为 ghost-404，没有新建下属，也没有重试。
                                    该工具返回的原文如下：
                                    Error: 工具 send_to_worker 失败：未知下属 "ghost-404"；当前在线：（空）；已关闭：d_1"
```

### MCP server 侧日志（`logs/mcp-server-final.jsonl`，节选）

```console
{"kind":"server_start","pid":89198,...}                         # era 探测的一次性 sibling 进程
{"kind":"server_shutdown","reason":"SIGTERM","workers":[]}
{"kind":"server_start","pid":89201,...}                         # 真正干活的进程
{"kind":"mcp_initialize","protocolVersion":"2025-11-25","clientInfo":{"name":"dsh-mcp-client","version":"0.0.1"}}
{"kind":"tool_call","tool":"create_worker","args":{"name":"dsh-inspector",...}}
{"kind":"worker_created","worker_id":"d_1","session_id":"56b3d860-ad88-4a8c-a86b-b64852a62c8d",...}
{"kind":"tool_call","tool":"send_to_worker","args":{"worker_id":"d_1","text":"请查看当前工作目录下的 runtime/dsh.js ..."}}
{"kind":"worker_status","workerId":"d_1","status":"running"}
{"kind":"tool_call","tool":"wait_for_worker_reply","args":{"worker_id":"d_1","timeout_ms":55000}}
{"kind":"worker_status","workerId":"d_1","status":"idle"}
{"kind":"tool_result","tool":"wait_for_worker_reply","result":{"worker_status":"idle","reply":"我已实际读取完整个文件（分为 1–120、121–420、421–717 三段读完）..."}}
{"kind":"tool_call","tool":"close_worker","args":{"worker_id":"d_1"}}
{"kind":"tool_result","tool":"close_worker","result":{"closed":true,"session_id":"56b3d860-..."}}
{"kind":"tool_call","tool":"send_to_worker","args":{"worker_id":"ghost-404",...}}
{"kind":"tool_error","tool":"send_to_worker","error":"未知下属 \"ghost-404\"；当前在线：（空）；已关闭：d_1"}
{"kind":"server_shutdown","reason":"stdin closed","workers":["d_1"]}
```

### 原生委派工具确实被关掉（`logs/composed-profile-final.yml`，节选）

```console
# == @deepseek-ai/dsh-base, patched by .../profiles/acp/cordis.patch.yml
- id: tool-agent-team
  name: '@deepseek-ai/dsh-tool-agent-team'
  disabled: true
- id: tool-subagent-control
  ...
  disabled: true
- id: tool-subagent
  name: '@deepseek-ai/dsh-tool-subagent'
  config: {provider: spawn, toolName: subagent}
  disabled: true
- id: tool-subagent-fork
  ...
  disabled: true
# == @deepseek-ai/dsh-base, patched by .../profiles/acp/cordis.patch.yml
- id: tool-workflow
  name: '@deepseek-ai/dsh-tool-workflow'
  disabled: true
```

### 最终断言（`RESULT: PASS`，19/19）

```console
RESULT: PASS（leader 通过我们的平台工具建下属/派话/收回复/关下属，未用原生 subagent）
  ✅ 临时 profile 的合成配置里原生委派工具行全部 disabled
  ✅ 对照：不带用户 patch 的默认 profile 里这些工具行是存在的
  ✅ leader 会话创建成功
  ✅ leader 真的建了下属会话
  ✅ 下属会话 ≠ leader 会话（是独立的真实 DSH 会话）
  ✅ leader 通过我们的 MCP 工具完成四个动作
  ✅ leader 的事件流里看到四个 mcp__agent_groups__* 工具调用
  ✅ 下属真的回了一句话
  ✅ leader 把结果回给了用户
  ✅ leader 收完回复后关掉了下属
  ✅ 失败路径：给不存在的下属派话会被平台拒绝并如实报错
  ✅ 失败路径：leader 把工具错误回给了用户（没有崩、没有假装成功）
  ✅ 失败路径：没有因为报错而多建下属
  ✅ 失败路径：leader 只调了 send_to_worker，没有退回原生委派
  ✅ 全程没有调用 DSH 原生委派工具
  ✅ 两个会话都持久化在 DSH_HOME/sessions 下
  ✅ leader transcript 里能解析出工具清单（zstd -dc）
  ✅ leader 的工具清单里没有任何 DSH 原生委派工具
  ✅ leader 的工具清单里挂着我们的 mcp__agent_groups__* 工具
```

## 证据文件与产物

`spike/nested/`：

| 文件 | 用途 |
|---|---|
| `mcp-server.js` | 给 leader 的平台工具（MCP stdio server，5 个工具） |
| `run-e2e.js` | e2e 控制器：环境准备、profile patch、起 leader、两轮对话、断言、取证 |
| `run-e2e.sh` | 一键复跑（console 输出落 `logs/console-*`） |
| `README.md` | 快速上手与架构说明 |
| `logs/e2e-final.log`、`console-final.log` | 本次完整运行日志 |
| `logs/events-final.jsonl` | leader 事件流（`runtime/dsh.js` 归一化后） |
| `logs/mcp-server-final.jsonl` | MCP server 全量日志（工具调用、下属事件、原始回复） |
| `logs/composed-profile-final.yml`、`default-profile-final.yml` | 合成配置 vs 默认配置（原生委派工具 disabled 的硬证据） |
| `logs/leader-transcript-final.jsonl` | leader 会话落盘解压（含它实际拿到的 73 个工具定义） |
| `logs/leader-tool-list-final.json` | 从 transcript 提取的工具清单 + 原生委派工具检查结果 |

复跑后这些文件按 `AG_RUN_ID` 重新生成。

## 卡点、限制与给平台的建议

### 卡点（必须进 hub / runtime 才能解决的）

1. **`runtime/dsh.js` 没有 per-agent MCP 工具注入口**（本次最大的真实缺口）。
   `_startSession` 写死 `mcpServers: []`，`runtime/index.js` 的 `createAgent` 也没有该字段。
   本次靠 spike 层给 `AcpConnection.request` 打补丁绕过。**建议**：把
   `createAgent({name,runtime,cwd,mcpServers})` 和 `resumeAgent` 的 spec 补上，
   并同时透传给 `session/new` **和** `session/resume`（否则 resume 后工具丢失）。
2. **`session/prompt` 的 120s 等待上限是单会话一轮的硬顶**。leader 的一轮里可能串行跑
   建下属 + 等下属干活 + 关下属，实测一轮 20–28s，离 120s 不远；如果下属慢（读大文件/多步工具）
   就可能顶到。本次在 spike 层把它调到 240s。**建议**：适配器把它做成可配置，
   或让 `send` 的语义与「回合结算」解耦（这属于 task-3 的接口边界，需要 hub 一起定）。
3. **MCP 单次工具调用 60s 上限**（DSH `dsh-mcp-client` 的 `toolCallTimeoutMs` 默认 6e4）。
   `wait_for_worker_reply` 默认 45s、最大夹到 55s；下属任务超过这个时间就必然超时。
   本次任务 ~13.5s，够用；但「让下属跑几分钟」的用法会撞墙。**建议**：v0.2 把
   「等回复」改成异步（先返回 `pending`，回复到了由平台推一条消息/事件给 leader），
   不要用一个长阻塞的 MCP 调用扛。

### 架构层面值得先定的事

4. **下属会话归谁所有**：本次模型是「每个 leader 的 MCP server 里再跑一个 `DshRuntime`」，
   下属会话由 MCP server 进程持有，controller/hub **看不到**下属的事件、session id 和状态，
   只能通过 MCP 工具的返回值间接知道。这能跑通、也简单，但它把会话所有权拆成了两份。
   进 hub 前建议二选一：
   - **推荐**：MCP server 只做薄 RPC（stdio <-> hub 的本地 HTTP/UDS），建/发/等/关都转给 hub，
     会话统一归 hub，事件流只有一条；
   - 或者明确接受「嵌套运行时」模型，但 hub 要把 leader 的 MCP server 生命周期一起管（重启、回收、成本归属）。
5. **凭据与 profile 的边界**：MCP server 的 env 里必须显式带 `DEEPSEEK_API_KEY`（DSH 会 scrub 父进程
   凭据变量），也就是说 key 会出现在 ACP `session/new` 的 `mcpServers` 声明里、并存在于 leader 的
   工具子进程。这是本地 stdio、不落盘，但**不符合「凭据由 hub 独占」的长期方向**。同上：让 MCP server
   做一个不持凭据的薄客户端，由 hub 起下属会话，更干净。
6. **原生工具面的保证依赖 profile 层**：本次在临时 `DSH_HOME` 的 acp profile 里禁用原生委派工具，
   这是沙箱级保证，不是产品级保证。平台上线时应自带自己的 DSH profile（或 per-session 工具策略），
   把「leader 只能用平台工具管理下属」变成配置保证，而不是靠提示词。

### 本次没覆盖的（下一步）

7. **失败面只覆盖了「未知下属」**：没覆盖下属进程崩溃/offline、下属回合失败（模型错误）、
   下属超时（55s 上限）、leader 在等回复时被打断（`session/cancel` 会中止正在跑的 MCP 工具调用，
   下属会留着）。这些属于验证清单第 2 条「处理失败」的完整版，建议单独排一轮。
8. **未测多 leader / 多下属并发**：本次是 1 leader + 1 下属；成本、并发、进程数留给验证清单第 6 条。
9. **未测 close 后 resume**：`session/close` 后下属会话仍持久化（本次两个 session 都在
   `DSH_HOME/sessions/...` 下落盘），理论上可以 `resumeAgent` 接回来，但 MCP 工具面没有暴露 resume，
   本次没有验证。

## 一句话给决策

「leader 通过平台建下属、派话、收回复、关下属」这条链路**技术上已跑通并有真机日志**；
把它接进 hub 之前，需要先补 **runtime 的 mcpServers 注入口** 和 **一轮对话的等待上限** 两个洞，
并在「下属会话归 hub 还是归 leader 的 MCP server」上做一次架构选择（推荐归 hub）。
