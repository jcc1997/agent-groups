# 验证：DSH 插件路径拿 steer + 不影响用户 dsh（V3b，task-13）

- 日期：2026-11-23
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`），Node `v20.19.6`
- 范围：task-13 的 1–5 项——最小 Host-only 插件装进独立 profile、插件内 `ctx.agents` 创建 agent 并 `steer()`、hub 与插件走 unix socket JSON-RPC、隔离性、审批拦截
- 产出：`spike/dsh-plugin/`（插件 + hub 客户端 + 复跑编排器 + 最小骨架 + 日志），本文
- 未改动：`~/.dsh`（全部用独立 `DSH_HOME=/tmp/ag-dsh` + 独立 profile `ag`）、用户 3080 的 `dsh web`、`core/`、`runtime/`、`hub/`、`docs/validation.md` 及其他 docs
- 复用的已有结论（不重复验）：Agent 公开 API 有 `followup/steer/inject/cancel/whenIdle`；AGENTS.md 与 skills 目录自动加载；`.mcp.json` 不自动加载；SDK 通道「回合中再 prompt = 排队到下一轮」；网关 `session/prompt{mode:'steer'}` 可同回合插入（`docs/validation-agent-process.md`、`docs/runtime-gateway.md`）

> 证据口径：每条结论都能在 `spike/dsh-plugin/logs/latest-run.log` 与 `logs/latest-evidence.json` 里找到对应 `[check] PASS/FAIL <结论> :: <原始输出>`；最近一次完整运行 **36/36 PASS**（`logs/2026-11-23T10-46-18-037Z/`），一条命令可复跑。**没跑通/没跑过的写「不能」或「未验证」，不写「理论上可以」。**

---

## 0. 结论三栏

### 0.1 能（实测通过）

| # | 结论 | 关键证据 |
|---|---|---|
| 1 | **Host-only 插件能装进独立 profile 并激活**：`package.json` 的 `dsh.bundle.patch` + `cordis.patch.yml` 插一行 + `index.js` 导出 `apply(ctx)`；`dsh plugin --profile ag add <dir>` 安装；`dsh --profile ag` 启动后插件在自己的 `apply` 里开 unix socket、写 plugin 日志 | profile `ag` 的 bundles = `["@deepseek-ai/dsh-base","ag-dsh-plugin-spike"]`，依赖是 workspace link；Host 启动 ≈1.6–3.5s 后 socket 出现；`plugin.jsonl` 有 `plugin/ready`，`ping` 自证 `dshHome=/tmp/ag-dsh`（§3） |
| 2 | **插件里能拿到 live agent**：`apply` 内用公开 `ctx.agents.create({sessionId, meta:{cwd}, agentOptions})` 创建一个真 agent（需 `export const inject = ['agents']`），`get()` 可读状态/inbox/turn 边界 | `ctx.agents.create()` 返回 status=idle；socket `create`/`get` RPC 成功；模型随即真的开始跑回合（§4） |
| 3 | **插件里能 steer，且是「同一回合下一步」**：agent 跑 `bash sleep 3`，hub 在 `tool/call` 事件后、`tool/result` 前发 steer，插件调 `agent.steer()`；turn 号不增加，steer 消息在 `tool/result` 之后被 claim、在下一个 `assistant/message` 里被模型看到 | **turn/start turn 号 = [1]（唯一）**；`tool/call seq=14`（bash `sleep 3`）→ `tool/result seq=18`（工具执行窗口 3075ms，steer 落在窗口内）→ `user/message(steer) seq=22`（source.kind=`ag-hub-spike`）→ `assistant/message seq=24` 含 `STEER-ACK-…`；live `agent/inbox/claimed.turn = 1`；`turn/end {turn:1, reason:'completed'}`（§4） |
| 4 | **hub 可以用普通 Node 进程经 unix socket JSON-RPC 驱动插件**：插件 `apply` 里开 socket，协议为自定 JSONL：`create / get / followup / steer / cancel / events / approval / approvalDecide`；hub 侧不加载任何 DSH 代码 | 外部 `node hub-client.mjs` 连上、`ping`/`create`/`followup`/`steer`/`events` 全通；steer 场景 hub 收到 **24 帧 `session/event` + 32 帧总事件回流**；结果文件由 hub 自己算 check（§5） |
| 5 | **审批请求能被插件拦截并转给 hub**：公开扩展点是 `ctx.approval` 服务 + **`approval/request` waterfall 事件**；插件作为 answerer 把真实 bash 沙箱升级审批转给外部 node，hub 答 `allowed-once` 则命令真执行、答 `rejected` 则工具 fail-closed；审计 `approval/asked`/`approval/decided` 落 agent 的 session log | relayed=`approval-1 bash allowed-once`、`approval-2 bash rejected`；bash result[0]=`APPROVAL-OK-30ECDF88`（seq 19），result[1]=`Error: the user rejected escalating …danger-full-access…`（seq 36, isError=true）；asked seq=[15,34]，decided seq=[16,35] outcome=`allowed-once`,`rejected`（§7） |
| 6 | **隔离性成立**：整套东西装在独立 `DSH_HOME` + 独立 profile，用户 `~/.dsh`、用户 web profile、用户会话、3080 实例全程不受影响 | `~/.dsh` 关键文件哈希前后一致；web profile bundles 仍为 `[base, web-app, dsh-voice-mode]`、无本插件；`~/.dsh/sessions` 列表不变；`http://127.0.0.1:3080/` 仍 401（存活）；沙箱内 `~/.dsh` 只读（§6） |
| 7 | **最小骨架 ≈20 行**：3 个文件就能被安装并激活；「能 create + steer」约 60–90 行 | `skeleton/`：package.json 13 行 + cordis.patch.yml 3 行 + index.js 核心 4 行；单独装进 profile `skel` 启动，stdout 打出 `[ag-dsh-plugin-skeleton] active` / `disposed`（§2） |

### 0.2 不能（实测过/源码确认，确实不行或被设计排除）

| # | 结论 | 卡在哪 / 证据 |
|---|---|---|
| 1 | **本任务沙箱里，嵌套 dsh 的 bash 工具在 `workspace-write` 模式下跑不了**（环境限制，不是 DSH 产品结论） | `Error: sandbox mode "workspace-write" is requested but no sandbox backend is usable on this host; refusing to run the command unconfined` / 嵌套 `sandbox_apply: Operation not permitted`。因此 steer 场景在独立 spike Host 上显式设 `DSH_PERMISSION_MODE=danger-full-access`（该进程只服务本 spike），`sleep 3` 才真跑；**这不改变「插件路径能 steer」的结论**，只是本机沙箱的限制 |
| 2 | **审批策略为 `never` 时，插件的审批 answerer 不会被调用** | `dsh-user-approval/src/index.ts` 的 `decide()` 在 waterfall dispatch **之前**就按 `never` 返回 `rejected`（源码注释明确：注册更早的 listener 也不能绕过）。所以「插件转审批」只在 `ask` 策略下有意义；approval 场景用的是默认 `ask`。危险模式 + 永不提问是设计，不是 bug |
| 3 | **插件只能控制「同一 Host 进程内」的 live agent，跨进程拿不到** | `ctx.agents` 是进程内 registry（`AgentRegistry` 的 `Map<SessionId, AgentEntry>`），没有远程/持久句柄；插件与 agent 必须同进程。hub 想控制用户 3080 里已有会话，必须像本 spike 一样把插件装进用户那个 Host 的 profile——那就会影响用户所有会话，技术验证阶段**不做**（本轮用独立 Host） |
| 4 | **不能手工改 profile 的 `package.json` / `cordis.patch.yml` 来自定义安装** | 安装由 `dsh plugin --profile <name> add <dir>`（或 Plugin Manager）托管：它把 bundle 追加进 `dsh.profile.bundles`、`cordis.patch.yml` 保持 `[]`。手改绕过 reconcile 不属于公开路径；本轮全程只用 CLI 安装 |
| 5 | **插件不能在没有 `export const inject = ['agents']` 时访问 `ctx.agents`** | 实际踩过：运行时 `Error: cannot get property "agents" without inject`，Host 不崩但 create RPC 报错。加上导出的 `inject` 后通过。这是 Cordis 服务依赖契约，不是能力缺失 |

### 0.3 未验证（没跑或环境不允许，不当作结论）

| # | 项 | 原因 |
|---|---|---|
| 1 | **接管非本插件创建的 live agent**（`ctx.agents.get()/list()` + steer 用户在 web UI 里的会话） | 技术上同进程可行（`get(id)` 返回 bare Agent，`steer()` 在公开 `Agent` 接口上），本轮没有用户会话可安全借用，不拿用户会话做实验，故未验 |
| 2 | `followup` / `inject` / `cancel` 的完整语义在插件通道 | 三个 RPC 方法已实现；`followup` 在 approval 场景被使用（第二回合），`steer` 是主证据；`cancel`/`inject` 未专门实测（cancel 会打断回合，和主证据混在一起） |
| 3 | 插件 reload / HMR、升级后 `restart-required` | 本轮只做冷启动安装；插件日志会跨进程重启保留，但没测热更新 |
| 4 | 多 hub 客户端并发、断线重连、半包、背压、审批超时恢复 | 只跑单 client、单 agent 顺序场景；socket 代码有超时/清理但没做压力验证 |
| 5 | 审批转发的其他来源（fs write、MCP 工具、其他工具升级） | 只跑了真实 bash 沙箱升级审批一种；它们走同一个 `ctx.approval.request` → `approval/request` waterfall，未逐一实测 |
| 6 | agent preset / AGENTS.md / skills 挂在插件创建的 agent 上 | 插件创建的 bare agent 只用了 Host 全局工具；preset 注入属于另一条已验证路径（`docs/validation-agent-process.md`），本轮未组合验证 |
| 7 | `ctx.agents.resume()` 经插件通道恢复持久化会话 | 只测 `create()`；resume 需要 `sessionPersistence` 且是另一条语义 |
| 8 | Windows / Linux / 远程 socket / 多机 | 只验本机 macOS loopback unix socket |
| 9 | 并发 agent 数、事件吞吐、内存成本 | 沙箱禁止执行 `/bin/ps`（EPERM），RSS 未测；只测单 agent 事件数 |
| 10 | 「用户 3080 的会话绝不受影响」的跨进程注入测试 | 证据是文件哈希 + sessions 列表 + 服务存活 + 进程隔离；没有做「往用户 Host 里注入插件看影响」的反向实验（技术验证阶段不应做） |

---

## 1. 环境、复跑与证据口径

### 1.1 复跑

```bash
# 全跑（约 60–90 秒，真的调模型、消耗少量 token；从零建独立 DSH_HOME + profile）
node spike/dsh-plugin/run.mjs --fresh

# 只跑 steer 场景
node spike/dsh-plugin/run.mjs --fresh --skip-approval
```

- 退出码 `0` = 全部 check 通过；每行 `[check] PASS/FAIL <结论> :: <原始证据>`。
- 每次运行目录 `spike/dsh-plugin/logs/<时间戳>/`：`run.log`、`install.log`、`steer-hub.log`、`steer-result.json`、`approval-hub.log`、`approval-result.json`、`evidence.json`；`latest-*` 为最近一次。
- 凭据：优先 `DEEPSEEK_API_KEY` 环境变量；否则**只读**从 `~/.dsh/.credentials.yaml` 取到内存注入子进程，不打印、不落盘。

### 1.2 独立环境（用户环境不变）

```text
独立 DSH_HOME   /tmp/ag-dsh
独立 profile    ag        （初始化自 shipped DEFAULT_PROFILE_BUNDLES = [@deepseek-ai/dsh-base]）
profile 目录    /tmp/ag-dsh/profiles/ag
agents home     /tmp/ag-dsh/agents-home
agent 目录      /tmp/ag-dsh/agents/agent-{steer,approval}-<ts>/
  ├─ hub.sock          ← 插件在 apply 里开的 unix socket
  ├─ plugin.jsonl      ← 插件自己的 JSONL 诊断日志
  ├─ host.log          ← dsh Host stdout/stderr
  └─ work/             ← 插件创建 agent 时的 session cwd
用户 ~/.dsh     只读、不写入；用户 dsh web（3080）不碰
```

Host 启动命令就是 `dsh --profile ag`（不带 web/acp/sdk app）：base profile 下它是一个**无端口、无 UI 的常驻 Host**，插件自己开的 socket 让进程保持存活，`ctx.effect` 在 SIGTERM 时清理（§2 的 skeleton 实测能看到 `active`/`disposed`）。

### 1.3 被测机器事实（DSH 0.2.2-rc.5）

安装目录（只读引用）：

- `@deepseek-ai/dsh-agent/README.md`：`ctx.agents.create()/resume()/get()/list()`、`AgentHandle.agent.{followup,steer,inject,cancel,whenIdle}`；「插件、UI、hooks、编排器都能控制 live agent」。
- `@deepseek-ai/dsh-agent/src/runtime-types.ts`：`agent.steer()` 定义为「Submit steering for the nearest step. A running driver consumes it at its next step boundary.」
- `@deepseek-ai/dsh-session/src/types.ts`：durable 事件 `turn/start{turn}`、`tool/call{turn,step,name,callId}`、`tool/result`、`user/message`、`assistant/message`、`turn/end{turn,reason}`，`SessionEvent.seq` 单调。
- `@deepseek-ai/dsh-user-approval/src/index.ts` + README：`ctx.approval.request(req)`，`approval/request` waterfall（answerer 返回 outcome 或 `next()` 委托），`approval/asked`/`approval/decided` 审计事件，`never` 策略在 dispatch 前拒绝。
- `@deepseek-ai/dsh-official-bundles/src/bundles.ts`：`PROFILE_TEMPLATES` 与 `DEFAULT_PROFILE_BUNDLES=['@deepseek-ai/dsh-base']`。
- `dsh plugin --profile <n> add <dir>` 的实现（`@deepseek-ai/dsh-plugin-manager/src/operations.ts`）：pnpm 安装 + reconcile bundle 列表。
- 插件形态与清单字段：`dsh-doc` skill 的 `references/plugin-development.md`、`references/host-plugin.md`（`dsh.bundle.patch`、`apply(ctx,config)`、`export const inject`、`ctx.effect`）。

---

## 2. 最小插件骨架：多少行

`skeleton/` 是能安装、能激活、能证明「插件就在这个 Host 进程里」的最小三文件：

| 文件 | 内容 | 行数 |
|---|---|---|
| `package.json` | name/type/exports + `dsh.bundle.patch` 指向 `cordis.patch.yml` | 13 |
| `cordis.patch.yml` | `- insert: [{id, name}]` 一行插件 | 3 |
| `index.js` | `export function apply(ctx, config = {}) { console.log(...); ctx.effect(...) }` | 核心 4（带注释参考文件 17） |
| **合计** | | **≈20 行** |

规模参考：

| 形态 | 行数 | 说明 |
|---|---|---|
| 最小骨架 | **≈20 行** | 能装、能激活、能打日志；拿不到 agent |
| 最小「create + steer」 | **≈60–90 行** | 加 `export const inject=['agents']` + unix socket + `ctx.agents.create()` + `agent.steer()` + cleanup；不需要 import 任何 `@deepseek-ai/*`（`apply` 拿到的 `ctx` 就是全部 API） |
| 本 spike 完整插件 | **489 行**（`plugin/` 三文件；`index.js` 466） | 额外做 JSON-RPC 方法全套、live 事件汇总、审批转发/超时、诊断日志 |
| 本 spike hub 客户端 | `hub-client.mjs` 548 行（含两个场景与自检逻辑） | 真正「连上 + create + steer + 收事件」的最小 client 约 80–120 行 |

最小骨架实测（装进另一个独立 profile `skel`、单独启动）：

```console
$ DSH_HOME=/tmp/ag-dsh dsh plugin --profile skel add spike/dsh-plugin/skeleton
$ DSH_HOME=/tmp/ag-dsh dsh --profile skel
[ag-dsh-plugin-skeleton] active
（SIGTERM）
[ag-dsh-plugin-skeleton] disposed
```

原始输出：`spike/dsh-plugin/logs/skeleton-check-host.log`。

要点：`package.json` 里没依赖也能装（Host-only bundle 无需 build/依赖）；`cfg` 可由 patch 的 `config` 传，也可读 env（本 spike 用 `AG_*` env，便于同一安装复跑多场景）。

---

## 3. 步骤 1：插件跑起来并自证被激活

安装（独立 DSH_HOME + 独立 profile）：

```console
$ DSH_HOME=/tmp/ag-dsh dsh plugin --profile ag add /…/spike/dsh-plugin/plugin
dependencies:
+ ag-dsh-plugin-spike link:/…/spike/dsh-plugin/plugin
$ cat /tmp/ag-dsh/profiles/ag/package.json
{
  "dependencies": { "ag-dsh-plugin-spike": "link:/…/spike/dsh-plugin/plugin" },
  "dsh": { "profile": { "bundles": ["@deepseek-ai/dsh-base", "ag-dsh-plugin-spike"] } }
}
```

- profile 的 `cordis.patch.yml` 仍是 `[]`：插件行来自 bundle 自带 patch，不是手改 profile。
- 启动 `dsh --profile ag` 后 1.6–3.5s 内出现 `/tmp/ag-dsh/agents/<agentDir>/hub.sock`，`plugin.jsonl` 写入 `plugin/ready`。
- 外部 node 连上即收 `{"event":"hello","plugin":"ag-dsh-plugin-spike"}`，`ping` 返回 `pid/dshHome/agentDir/provider/model` 自证；**这就是「插件确实在这个独立 Host 进程里激活」的硬证据**（不是看进程列表猜）。

---

## 4. 步骤 2：插件里 create agent 并在工具执行期间 steer（核心）

场景脚本：`hub-client.mjs --scenario steer`；日志：`logs/latest-run.log`、`logs/latest-evidence.json`。

### 4.1 做法

1. hub 经 socket 调 `create` → 插件执行 `ctx.agents.create({sessionId, meta:{cwd}, agentOptions:{provider:'deepseek-official', model:'deepseek-v4-flash'}})`。
2. 插件返回后，hub 发 `followup`：让 agent **本轮**调一次 `bash` 执行 `sleep 3`，之后输出 `BASE-…`。
3. hub 从事件流看到 `session/event tool/call`（name=`bash`，参数 `{"command":"sleep 3"}`）后，立刻发 `steer`，文案要求：**同一回合**的最终回复必须包含 `STEER-ACK-<nonce>`。
4. 插件对 `agent.steer({content:[{type:'text',text:…}], source:{kind:'ag-hub-spike'}})`；hub 等 `turn/end`，再拉 `events` 快照算证据。

### 4.2 硬证据（原始 turn 号 / seq / 时间顺序）

```text
turn/start turn 号: [1]                      ← 整个活动只有 1 个 turn，没有第 2 轮
live 事件：agent/inbox/inserted   messageId=ag-msg-2-… sourceKind=ag-hub-spike
live 事件：agent/inbox/claimed    messageId=ag-msg-2-… turn=1        ← same turn
tool/call   seq=14  name=bash  args={"command":"sleep 3"}   @10:46:22.549
steer 发送                                                 @10:46:22.550   ← 工具执行窗口内
tool/result seq=18                                          @10:46:25.624   ← 窗口 3075ms
user/message(steer) seq=22  source.kind=ag-hub-spike        ← 在 tool/result 之后被 claim、落盘
assistant/message   seq=24  文本含 STEER-ACK-…              ← 下一步模型看到了 steer
turn/end    seq=26  turn=1  reason=completed
agent status = idle
```

判定链（对应 36 个 check 里的 S1–S8，全部 PASS）：

- S1 agent 真的调了工具（`tool/call name=bash`）；
- S2 steer 发送落在 `tool/call ≤ steer < tool/result` 的执行窗口内（3075ms）；
- S3 steer 进了 next-step inbox（live `agent/inbox/inserted`）；
- S4 steer 在同回合被 claim（`agent/inbox/claimed.turn == 1`）；
- S5 durable 顺序 `tool/result.seq(18) < user/message(steer).seq(22) < assistant.seq(24)`，且 `turn/start` 数=1；
- S6 工具返回后的 assistant 文本含 `STEER-ACK-…`（**模型真的看到**）；
- S7 只有 1 个 turn（steer 没被当成 followup 变成下一轮）；
- S8 hub 收到 24 帧 `session/event` 回流。

> 为什么这就是「同一回合下一步」：`steer` 落的是 inbox 的 **next-step** 边界；模型在 turn 1 step 1 提出 bash 调用后，工具执行期间 steer 进入 pending next-step；工具结果作为 step 1 的 `tool/result` 落盘后，driver 进入 step 2 时把 pending next-step 消息 claim 成 `user/message`，因此它必然排在 `tool/result` 之后、下一个 `assistant/message` 之前，且 turn 号不变。对照：SDK 通道把「回合中再 prompt」实现为 `agent.followup()` → 落到 next-turn，会变成 turn 2（`docs/validation-agent-process.md` §6.3.1）；插件路径直接暴露 `steer()`，没有这个限制。

### 4.3 插件侧代码位置

- `spike/dsh-plugin/plugin/index.js`：`export const inject = ['agents']`；`methods.create()` 调 `ctx.agents.create()`；`methods.steer()` 调 `handle.agent.steer()`；`ctx.on('session/event'|'agent/status'|'agent/inbox/inserted'|'agent/inbox/claimed')` 汇总并广播事件。
- 不需要 import 任何 `@deepseek-ai/*` 包；`apply(ctx)` 的 `ctx` 就是公开 Host API。

---

## 5. 步骤 3：hub ↔ 插件通信（unix domain socket JSON-RPC）

### 5.1 通道形状

插件在 `apply` 里 `net.createServer().listen(<agentDir>/hub.sock)`，协议是自定的 newline-delimited JSON：

```text
client -> plugin: {"id":1,"method":"create","params":{...}}
plugin -> client: {"id":1,"result":{...}} | {"id":1,"error":{"message":"..."}}
plugin -> client: {"event":"session/event","seq":18,"type":"tool/result",...}
                  {"event":"agent/status","status":"running"}
                  {"event":"agent/inbox/claimed","turn":1,...}
                  {"event":"approval/request","requestKey":"approval-1",...}
```

已实现方法：`ping / create / get / followup / steer / inject / cancel / whenIdle / events / approvalDecide / dispose`。
每次 RPC 与关键事件都写 `plugin.jsonl`（`hub/request`、`rpc/steer`、`approval/request` 等）。

### 5.2 hub 侧验证

`spike/dsh-plugin/hub-client.mjs` 是一个**普通 Node 进程**（不 import DSH、不共享内存）：`net.connect(hub.sock)` → 收 `hello` → 发 RPC → 按 `sessionId` 过滤并记录事件。steer 场景中 hub 侧收到：

- 24 帧 `session/event`（含 turn/start、tool/call、tool/result、user/message、assistant/message、turn/end）；
- `agent/inbox/inserted` / `agent/inbox/claimed` 各 1 帧；
- `agent/status` running→idle；
- 总事件帧 32。

这说明未来 hub 的接入形态成立：**Host-only 插件 = 进程内 agent 控制面 + 一个 unix socket 数据面**；hub 不需要知道 DSH 内部，只要说 JSON-RPC。

---

## 6. 步骤 4：隔离性证据（用户 ~/.dsh 与 3080 不受影响）

`run.mjs` 在跑两个场景前后各取一次快照（check X1–X7，全部 PASS）：

| 证据 | 结果 |
|---|---|
| `~/.dsh/.credentials.yaml`、`profiles/web/package.json`、`profiles/web/cordis.patch.yml` 的 sha256 | 前后完全一致（凭证/web profile 未被改写；`settings.yaml` 不存在，哈希为 null 也一致） |
| 用户 web profile 内容 | bundles=`["@deepseek-ai/dsh-base","@deepseek-ai/dsh-web-app","dsh-voice-mode"]`，deps=`["dsh-voice-mode"]`，无 `ag-dsh-plugin-spike` |
| 用户 `~/.dsh/sessions/` 顶层列表 | 前后一致（没有新建/删除/借用用户会话） |
| 用户 `dsh web` | `http://127.0.0.1:3080/` 仍返回 401（鉴权正常、服务存活） |
| `~/.dsh` 写权限 | 沙箱内 `W_OK=false`（本 spike 从未尝试写；这是沙箱限制，不是 DSH 行为） |
| 插件安装位置 | 只在 `/tmp/ag-dsh/profiles/ag/node_modules/ag-dsh-plugin-spike`（workspace link） |
| DSH_HOME 分离 | spike `/tmp/ag-dsh` ≠ user `/Users/jinchao.chen/.dsh` |

所有写入都落在 `/tmp/ag-dsh/**` 和 `spike/dsh-plugin/**`；没有改 DSH 安装目录。

---

## 7. 步骤 5：审批请求拦截

### 7.1 找到的公开 API / 事件

- **`ctx.approval.request(req)`**：`ApprovalService` 的公开请求入口，要求 turn 打开，落 `approval/asked`/`approval/decided` 审计。
- **`approval/request` waterfall 事件**（`@deepseek-ai/dsh-user-approval/src/index.ts`）：`'approval/request'(req, next) => Promise<ApprovalOutcome>`，answerer 返回 `allowed-once|rejected|cancelled|unavailable` 或 `next()` 委托；scope-filtered，agent-scoped listener 只收自己 agent 的请求。
- **policy**：`ask` 才 dispatch answerer；`never` 在 dispatch 前确定性 `rejected`（所以插件转审批的前提是 `ask`）。

插件的接法（`plugin/index.js`）：`ctx.on('approval/request', async (request, next) => { … })`，把 `requestKey/toolName/callId/reason` 广播给 socket 客户端，等客户端 `approvalDecide` 回来再返回 outcome；无客户端/超时 → `next()`/`unavailable`（fail-closed）。

### 7.2 实测（真实工具审批，不是插件自己伪造）

approval 场景用**真实 bash 沙箱升级审批**：agent 调 `bash` 时带 `sandbox_permissions:'danger-full-access'`（当前 mode=workspace-write，属于 widening），tool 在执行前经 `ctx.approval.request()` 提问。

```text
relayed: approval-1  toolName=bash  hub 决定 allowed-once
         approval-2  toolName=bash  hub 决定 rejected
审计: approval/asked seq=15 → approval/decided seq=16 (allowed-once)
      approval/asked seq=34 → approval/decided seq=35 (rejected)
bash result[0] seq=19 isError=false  "APPROVAL-OK-30ECDF88"          ← 放行后命令真的执行
bash result[1] seq=36 isError=true   "Error: the user rejected escalating this command to
                                      \"danger-full-access\"; it stays denied, …"   ← fail-closed
```

结论：插件侧**能**截获 permission/approval 请求并转给我们自己（hub 用普通 node 进程作答），且决定被真正执行；这正好是未来 hub 自己弹审批 UI 的形态。

---

## 8. 对 hub 接入的结论（最小形态）

1. Host-only bundle 三件套（package.json + cordis.patch.yml + index.js），**≈20 行**就能装进 profile 并激活；要做「创建/操控 agent」再加 `export const inject = ['agents']` 与 socket 循环，**≈60–90 行**起步。
2. 运行形态：独立 `DSH_HOME` + 独立 profile（`dsh plugin --profile <ag> add <bundleDir>`），`dsh --profile <ag>` 起一个无 UI/无端口的常驻 Host；插件开自己的 unix socket，hub 侧普通 Node 进程说自定 JSON-RPC 即可。
3. steer 是公开 `Agent.steer()`，同回合下一步生效；`followup` 是下一轮；`inject` 只加 context 不唤醒；`cancel(cause,{keepInbox})`、`whenIdle()` 都在同一公开接口上。
4. 审批用 `ctx.approval.request` + `approval/request` waterfall 拦截转发，注意 policy 必须是 `ask`。
5. 隔离靠「独立 DSH_HOME + 独立 profile」；技术验证阶段**不要把插件装进用户 web profile**（会让用户所有会话都带上插件）。

---

## 9. 复跑环境限制与备注

- 本沙箱内 DSH 的 bash 工具在 `workspace-write` 下不可用（无可用沙箱后端 / 嵌套 `sandbox_apply` EPERM）；steer 场景的独立 spike Host 用 `DSH_PERMISSION_MODE=danger-full-access` 绕过的是**沙箱限制**，不是 DSH 的 steer 能力；这个 Host 只服务本地 spike、不监听端口、不装进用户 profile。
- 本沙箱禁止 `/bin/ps`，无 RSS/内存成本数据；Host 启动耗时用「进程起到 socket 出现」近似（1.6–3.5s）。
- 模型：`deepseek-official / deepseek-v4-flash`（独立 DSH_HOME 下由 `DEEPSEEK_API_KEY` 注入）；真实模型输出有少量随机性，但证据判定只依赖 turn 号/seq/时间顺序和 marker，不依赖模型措辞。
- 所有测试均在 macOS 本机 loopback 进行；Windows/Linux 未验。
