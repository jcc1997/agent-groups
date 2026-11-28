# 验证：Host 进程崩溃后的会话恢复与接管（插件形态）— task-14

> **结论一句话**：**能**。Host 进程被 SIGKILL 后，重启一个新的 Host，用公开的 `ctx.agents.resume({ resumeSessionId })` 能把原会话接回来：上下文、cwd 身份、进程级工具（含 `--patch` 挂的平台 MCP）都在，接回来之后 `agent.steer()` 仍在同一回合生效；`ctx.agents.get/list` 只是**本进程 live 注册表**，拿不到上一进程的 agent（这是设计，接管必须按 sessionId resume）。resume 本身不需要先发「初始输入」。
>
> 可复跑：`node spike/recovery/run.mjs --fresh` → `RESULT: PASS (55/55)`，日志 `spike/recovery/logs/2026-11-23T11-43-05-399Z/`（本文所有 `[check]` 原始行与 `zstd` 解压证据都来自这一次运行）。

被测形态：**Host-only DSH 插件**（`spike/recovery/plugin/`，独立 `DSH_HOME`、独立 profile），外部 hub 是普通 Node 进程走 unix socket 驱动。不是生产代码，只回答「公开扩展点能不能做到」。

---

## 0. 三栏判定速览

| 栏 | 结论 |
|---|---|
| **能** | ① SIGKILL 后重启按 sessionId `ctx.agents.resume()` 接回原会话（空闲态 16ms / 中断回合 24ms）；② 上下文在（答出崩溃前暗号）；③ 身份在（session header 恢复 cwd → cwd 的 `AGENTS.md` 重新生效）；④ 工具在（bash 真执行；平台 MCP 由 Host 启动时 `--patch` 重新挂载后可用）；⑤ resume 后 `agent.steer()` 同回合生效（`tool/result seq=80 → steer user/message seq=84 → assistant seq=86`，同一 turn 6）；⑥ 中断回合（bash 未返回时被杀）能 resume，并自动补齐 `tool/result(isError) + step/end + turn/end{reason:interrupted} + session/end-seed`；⑦ 接管**非本插件创建**的会话（headless profile 进程创建）也可以；⑧ 失败路径是稳定命名错误：`SessionPersistenceNotFoundError` / `SessionAlreadyOwnedError` / `SessionPersistenceCorruptionError`，且失败不留锁残留（还原文件后 resume 成功）。 |
| **不能** | ① 不能靠 `ctx.agents.get/list` 接管上一进程的 agent —— 它只是**同进程 live 注册表**，重启后为空（`list count=0`、`get` 报 `live agent ... not found in this process registry`）；公开路径只有「按 sessionId resume」。② 不能在原 owner 还活着时抢占会话（`SessionAlreadyOwnedError`，单写者 lease 设计），必须等它退出（包括崩溃）。 |
| **未验证** | ① 平台级「每 agent 身份」的动态工具/MCP 在 resume 时的重挂：`ResumeAgentOptions.setup(agentCtx)` 是文档化的重组合扩展点，但本轮只验了**进程级** `--patch` 挂 MCP，没有验 agent 级重挂；② 新格式/旧格式 session 的 `SessionFormatUnsupportedError` 形状；③ 连续多次崩溃、数小时长会话/大日志的恢复耗时统计；④ 同一 `DSH_HOME` 上两个 Host 进程并发写**不同**会话的稳定性（本轮只验证了同进程双会话 + 「同一会话被另一进程占用被拒」）；⑤ Windows（本机 macOS，且锁实现分 POSIX/Win32 两套）。 |

---

## 1. 环境与被测形态

| 项 | 值 |
|---|---|
| DSH | `/Users/jinchao.chen/.local/bin/dsh` · `0.2.2-rc.5` |
| Node | `v20.19.6`（run 脚本） / Host 由 dsh launcher 的 node 启动 |
| 平台 | macOS（darwin，本轮 `zstd` 用 `/opt/homebrew/bin/zstd`） |
| 独立 `DSH_HOME` | `/tmp/ag-recovery-dsh`（`--fresh` 每次重建；用户 `~/.dsh` 只读、全程未改） |
| 独立 profile | `ag` = `@deepseek-ai/dsh-base` + 本 spike bundle `ag-dsh-recovery-spike`（`link:` 安装） |
| Host 权限 | `DSH_PERMISSION_MODE=danger-full-access`（沙箱里嵌套 dsh 的 bash 工具不可用，绕开方式同 task-13） |
| 平台 MCP | `--patch spike/recovery/logs/<run>/platform-mcp.patch.yml` 插 `@deepseek-ai/dsh-mcp-client`（进程级，`serverName=platform`，env `AG_AGENT=recovery-mcp`） |
| 用户侧隔离 | `~/.dsh` 关键文件 sha256 前后一致、用户 sessions 列表不变、`http://127.0.0.1:3080/` 全程存活（实测 401 = 鉴权正常，X1–X5 PASS） |

本次运行的原始 check 行（`spike/recovery/logs/2026-11-23T11-43-05-399Z/run.log`）共 **55 条全 PASS**：

```console
$ node spike/recovery/run.mjs --fresh
[check] PASS I1 独立 profile 安装本 spike bundle（base + ag-dsh-recovery-spike） :: bundles=["@deepseek-ai/dsh-base","ag-dsh-recovery-spike"]
...
[check] PASS X5 所有 spike 会话都落在独立 DSH_HOME 下 :: spike sessions root=/tmp/ag-recovery-dsh/sessions
RESULT: PASS (55/55)
```

---

## 2. 三栏结论（每条带命令与原始输出）

> 本节所有 `[check] PASS ...` 行都由同一条命令产生：`node spike/recovery/run.mjs --fresh`（原始日志 `spike/recovery/logs/2026-11-23T11-43-05-399Z/run.log`，55/55 PASS）；标注 `$` 的代码块是直接解压落盘日志/抓插件日志的独立命令。日志目录里每一行都可复跑复现。

### 2.1 能

#### 能-1　SIGKILL 之后，新 Host 能按 sessionId 用 `ctx.agents.resume()` 接回原会话

被测插件用的是 DSH 安装版文档化的公开 API（`@deepseek-ai/dsh-agent` 的 `AgentRegistry.resume({ resumeSessionId })`，见安装目录 `node_modules/@deepseek-ai/dsh-agent/lib/types/index.d.ts:296`）。插件内部就一行调用：`ctx.agents.resume({ resumeSessionId })`（`spike/recovery/plugin/index.js` 的 `resume` RPC）。

原始输出（`[check]` + 插件自己的 `agent/resumed` 日志）：

```console
[check] PASS A7 新进程的 ctx.agents.list() 为空：注册表看不到上一进程的 agent :: listBefore={"count":0,"agents":[],"at":1795434193114}
[check] PASS A8 新进程里 ctx.agents.get(旧 sessionId) 拿不到（必须走 resume） :: getBefore.error={"name":"Error","message":"live agent \"ag-rec-A-01\" not found in this process registry",...}
[check] PASS A9 ctx.agents.resume({resumeSessionId}) 成功接回原会话（seq/turn 边界续上） :: resumeMs=16 status=idle sessionSeq=18 (kill 前 live seq=17) turn=1 (kill 前 turn=1) openTurnStartSeq=null header.cwd=.../agents/a
[check] PASS A11 resume 后 ctx.agents.get/list 能看到这个 live agent :: getAfter.sessionSeq=18 listAfter=[{"sessionId":"ag-rec-A-01","status":"idle","sessionSeq":18}]

$ grep agent/resumed spike/recovery/logs/2026-11-23T11-43-05-399Z/hosts/a1/plugin.jsonl | head -1
{"ts":1795434193131,...,"pid":78433,"kind":"agent/resumed","sessionId":"ag-rec-A-01","ms":16,"status":"idle","sessionSeq":18,"header":{"version":4,...,"cwd":".../agents/a","isSeeded":false},"turn":1,"openTurnStartSeq":null,"lastStepBoundary":{"kind":"end","seq":15},"model":{"provider":"deepseek-official","model":"deepseek-v4-flash"},"inbox":{"nextTurn":0,"nextStep":0}}
```

补充：崩溃前空闲会话已完整落盘（`turn/end` 在盘上），resume 只追加 1 条 `session/end-seed`（`lastSeq 16 → sessionSeq 18`，即 17 条事件 + end-seed）。证据（`zstd` 直接解压落盘文件）：

```console
[check] PASS A4 会话 A 崩溃前已落盘（artifact 存在且事件数 > 0） :: artifact=/tmp/ag-recovery-dsh/sessions/.../ag-rec-A-01/session.v4.jsonl.zstd bytes=11070 events=18
[check] PASS A5 崩溃前落盘事件覆盖到本轮结束（turn/end 已落盘） :: turnEnds=[{"seq":16,"turn":1,"reason":"completed"}]

$ zstd -dcq /tmp/ag-recovery-dsh/sessions/.../ag-rec-A-01/session.v4.jsonl.zstd | ...filter seq 15..19...
{"seq":15,"type":"step/end","data":{"turn":1}}
{"seq":16,"type":"turn/end","data":{"turn":1,"reason":{"kind":"completed"}}}
{"seq":17,"type":"session/end-seed","data":{}}      ← resume 时补的（崩溃前不存在）
{"seq":18,"type":"agent/inbox/spliced","data":{}}   ← 以下 seq18/19 是恢复后第一条 followup 的正常事件
{"seq":19,"type":"turn/start","data":{"turn":2}}
```

#### 能-2　接回来之后上下文还在（崩溃前教的暗号能答出来）

A12：resume 后新发一条 followup 问暗号，模型答出崩溃进程里教的 `BANANA-RECOVERY-692742`。

```console
[check] PASS A12 上下文还在：恢复后模型答出崩溃前教的暗号 :: answer="[reasoning]\nBANANA-RECOVERY-692742"
```

#### 能-3　身份还在（会话 header 恢复 cwd，cwd 的 `AGENTS.md` 重新生效）

会话目录 `agents/a` 里放了 `AGENTS.md`（身份代码 `ID-A-777`）；resume 只恢复 header.cwd，不重新注入身份，身份由 cwd 上下文重新组装。A10/A13：

```console
[check] PASS A10 resume 后 header 里的 cwd 仍是原会话目录 :: header.cwd=.../agents/a expected=.../agents/a
[check] PASS A13 身份还在（会话 header 恢复 cwd → cwd 里的 AGENTS.md 身份重新生效） :: answer="[reasoning]\nID-A-777"
```

#### 能-4　工具还在（bash + 进程级平台 MCP）

A14（bash 真执行）、A15（MCP `whoami` 真调用），且 D5b 证明 MCP **不是**会话持久化带来的，是 Host 启动时组合（profile/patch）重新挂载的：

```console
[check] PASS A14 工具还在：恢复后的回合能调用 bash 并拿到真实输出 :: calls=[{"seq":44,"type":"tool/call","turn":4,"name":"bash","callId":"call_00_p2RVTABxu6TYk2KCCTFX7557"}] result="TOOL-RECOVERY-6B035F\n"
[check] PASS A15 平台 MCP 还在（进程级 patch 重启后重新挂载，恢复后的 agent 可调用） :: calls=[{"seq":61,"type":"tool/call","turn":5,"name":"mcp__platform__whoami"}] result="{\n  \"agent\": \"recovery-mcp\", \"agentDir\": \".../agents\", ..."
[check] PASS D5b MCP 工具不是会话持久化带来的：未挂 patch 的 Host 进程只有 bash、没有 mcp__platform__*（必须 Host 启动时重新挂载） :: {"bash":true,"mcp__platform__whoami":false}
```

#### 能-5　接回来之后 `agent.steer()` 仍能在**同一回合**生效

A16/A17：resume 后新开一个 turn（turn 6），让 agent `bash sleep 6`；hub 在 `tool/call` 之后、`tool/result` 之前发 `steer`（marker `STEER-AFTER-RECOVERY-77FAEC`），证据是**只有一个 turn/start**、`tool/result seq=80 < steer user/message seq=84 < assistant seq=86`、最终回复原样出现 marker：

```console
A16 steer events seq: tool/call=76 tool/result=80 steer(user/message)=84 assistant=[86]
[check] PASS A16 恢复后 steer 仍能在同回合生效（一个 turn：tool/result → steer user/message → 下一个 assistant 带 marker） :: turnStarts=[6] toolResultSeq=80 steerSeq=84 assistantSeqs=[86]
[check] PASS A17 steer 标记出现在恢复后回合的最终回复里 :: assistant texts=["[reasoning]\nDONE-LONG-BF58FF\n\nSTEER-AFTER-RECOVERY-77FAEC"]
```

#### 能-6　resume 本身不需要「初始输入」；只发 steer 也能开下一个回合

D4：损坏会话还原后 resume 成功，**没有先发 followup**，直接 `steer("请只回复 IDLE-STEER-...")`，立刻结算出一个新回合并回复 marker：

```console
[check] PASS D3 还原损坏文件后 resume 恢复成功（失败路径没有留下占用/锁残留） :: resumeRestored=true ms=33 sessionSeq=18 (损坏前 lastSeq=16)
[check] PASS D4 resume 本身不需要先发初始输入：接回后只发 steer 也能开下一个回合并得到回复 :: turn=2 texts="[reasoning]\nIDLE-STEER-808A82"
```

#### 能-7　回合执行中（bash 未返回）被杀：resume 成功且自动补齐中断回合

B 组：让 agent `bash sleep 30`，在 `tool/call seq=15` 落盘后、工具返回前 SIGKILL；重启后 resume 成功（`resumeMs=24`，turn 边界回到被中断的 turn 1），新回合号 `2` 接着原有会话；落盘日志里出现自动修复的 4 条事件：

```console
[check] PASS B3 崩溃落盘日志停在回合中间（该 turn 没有 turn/end） :: interruptedTurn=1 turnEnds=[] lastEvents=[...,{"seq":14,"type":"assistant/message","turn":1,"step":1},{"seq":15,"type":"tool/call","turn":1,"step":1,"name":"bash"}]
[check] PASS B5 中断回合的会话能 resume（不需要先修复/清空日志），turn 边界恢复到被中断的回合 :: resumeMs=24 status=idle sessionSeq=20 turn=1 （崩溃时 turn=1） openTurnStartSeq=null
[check] PASS B7 新回合号接着原会话递增（不是从 1 开始的新会话） :: interruptedTurn=1 newTurn=2
[check] PASS B8 恢复时自动补齐了中断回合（持久化日志出现 turn/end reason=interrupted） :: repairs=[{"seq":18,"turn":1,"reason":"interrupted"}]
```

`zstd` 解压原始日志，resume 自动写回的 4 条事件（seq 16–19）：

```console
$ zstd -dcq /tmp/ag-recovery-dsh/sessions/.../ag-rec-B-01/session.v4.jsonl.zstd | ...seq 14..20...
{"seq":14,"type":"assistant/message","data":{"turn":1,"step":1,...}}
{"seq":15,"type":"tool/call","data":{"turn":1,"step":1,...}}
{"seq":16,"type":"tool/result","data":{"turn":1,"step":1,"isError":true,"toolCallId":"call_00_ET_PbbQsM6oAKbKJkW0eLEj9786","text":"[...\"The tool call was interrupted after it was recorded, but no result was durably recorded. Its outcome is unknown. Decide whether to retry ...\"]"}}
{"seq":17,"type":"step/end","data":{"turn":1,"step":1}}
{"seq":18,"type":"turn/end","data":{"turn":1,"reason":{"kind":"interrupted"}}}
{"seq":19,"type":"session/end-seed","data":{}}
```

#### 能-8　接管**不是本插件创建**的会话：另一 DSH 入口创建的会话也能 resume 接管

先用另一个入口（`dsh --profile headless "<prompt>"`，独立进程、非插件）创建会话（21 条落盘事件），再让插件 Host 接管：

```console
[check] PASS C1 另一入口（headless）创建并持久化了会话 :: sessionId=session-fc7a5101-d5d9-45aa-8590-7ed2ca3f0b61 artifact=.../session.v4.jsonl.zstd events=21 exit={"code":0,"signal":null}
[check] PASS C2 另一入口创建的会话不在本插件 Host 的 live 注册表里（list 看不到 / get 拿不到） :: listBefore={"count":1,"agents":[{"sessionId":"ag-rec-A-01",...}]} getError={"message":"live agent \"session-fc7a5101-...\" not found in this process registry",...}
[check] PASS C3 按 sessionId resume 能接管另一入口创建的会话 :: resumeMs=9 sessionSeq=21 header.cwd=.../agents/headless
[check] PASS C4 接管后上下文还在（答出 headless 进程教的暗号） :: answer="[reasoning]\nHEADLESS-RECOVERY-AFC720"
[check] PASS C5 接管后身份还在（cwd=原会话目录，AGENTS.md 身份重新生效） :: answer="[reasoning]\nID-HL-333"
```

#### 能-9　失败路径的错误是稳定命名错误，且失败后可恢复

见第 4 节；D1/D2/D3/D6 全 PASS：不存在 → `SessionPersistenceNotFoundError`；损坏 → `SessionPersistenceCorruptionError`（不创建替代会话）；被另一活进程占用 → `SessionAlreadyOwnedError`；还原文件后 resume 成功（失败路径不留锁残留）。

---

### 2.2 不能

#### 不能-1　不能通过 `ctx.agents.get/list` 接管上一进程的 agent

`ctx.agents` 是**同进程 live 注册表**：新 Host 进程里 `list()` 返回空，`get(旧 id)` 报 live 注册表不存在（这是设计语义，不是 bug）。公开 API 里没有「跨进程找回 live agent」的入口，恢复只有「按 sessionId resume」这一条路。

```console
[check] PASS A7 新进程的 ctx.agents.list() 为空：注册表看不到上一进程的 agent :: listBefore={"count":0,"agents":[],"at":1795434193114}
[check] PASS A8 新进程里 ctx.agents.get(旧 sessionId) 拿不到（必须走 resume） :: getBefore.error={"name":"Error","message":"live agent \"ag-rec-A-01\" not found in this process registry",...}
```

**缺什么公开扩展点**：不需要新扩展点 —— 这就是 `ctx.agents.resume` 的设计分工。如果平台连 sessionId 都没有持久化，本轮**未验证**用 `ctx.sessionPersistence.list()`（安装版文档里的持久化 capability seam）枚举已落盘会话；本轮平台侧应由 hub 自己持久化 sessionId。

#### 不能-2　不能抢占被另一个活进程持有的会话

同一 `DSH_HOME` 上另起一个 Host（不同插件 socket）尝试 resume 正在被 Host#2 持有的 session A，被单写者 lease 拒绝：

```console
[check] PASS D6 会话被另一个活进程占用：resume 报 SessionAlreadyOwnedError "already owned by an active write handle" :: error={"name":"SessionAlreadyOwnedError","message":"session \"ag-rec-A-01\" is already owned by an active write handle",...}
```

**缺什么公开扩展点**：不需要 —— 单写者是保护（乱抢会撕裂日志）。接管的前提是原 owner 进程已退出（崩溃即内核自动释放 flock，见 §3 与安装版 `dsh-session-persistence-jsonl/src/lease.ts` 注释「the kernel releases the lock when the holder's descriptor … closes, including on any process death」）。

---

### 2.3 未验证（不要当结论用）

1. **平台级 per-agent 动态工具/MCP 的重挂**：本轮只验证了进程级 `--patch` 挂 MCP（`whoami` 返回同一个静态 env 身份 `recovery-mcp`）。若平台需要「每个 agent 一份 MCP 身份」，要在 `resume({ setup })` 的 `agentCtx` 里做 agent 级重组合（`ResumeAgentOptions.setup` 是安装版类型声明里文档化的扩展点，见 `dsh-agent/lib/types/index.d.ts` 的 `ResumeAgentOptions`）；本轮**没有**做这个 agent 级端到端实验，不能声称已通。
2. **`SessionFormatUnsupportedError`（日志完好但格式版本不支持）的错误形状**：本轮只造了「文件损坏」，没造「新版本格式」。
3. **多次连续崩溃 / 数小时长会话 / 大日志（几十 MB）的恢复耗时**：本轮的会话是 18–31 条事件、约 10KB 级，耗时不代表长会话。
4. **同一 DSH_HOME 上多个 Host 并发写不同会话的稳定性**：本轮只做了「Host#2 持有 A + 另一入口创建 headless 会话」和「Host#3 抢 A 被拒」，没有压测多会话并发写。
5. **Windows**：macOS 实测；DSH 的写锁 POSIX/Win32 实现不同。

---

## 3. 恢复的可行路径（推荐接线）

插件形态下的冷恢复只有一条路，步骤和实测数字如下：

1. **持久化根与组合必须一致**：同一个 `DSH_HOME`（sessions 在 `$DSH_HOME/sessions/<mangled-cwd>/<sessionId>/session.v4.jsonl.zstd`，旁边 `session.lock`）；同一个/兼容的 profile；Host 启动参数原样重放（`--patch` 之类**进程级**组合必须在重启时再挂一遍，否则 MCP 等进程级工具不在 —— D5b 反证）。
2. **等 Host 与插件就绪**：unix socket 能连上（注意 SIGKILL 会留下 stale socket 文件，必须用「connect 成功」而不是「文件存在」判断就绪；本 spike 的 `lib/env.mjs` 就是这么做的）。
3. **按 sessionId resume**：插件里 `const handle = await ctx.agents.resume({ resumeSessionId })`。返回时 agent 已 registered、`status=idle`、`turn/openTurnStartSeq/sessionSeq` 正确，**不要求也不发送任何初始输入**。
4. **继续驱动**：`agent.followup()` / `agent.steer()` / `agent.inject()` 与崩溃前一致；hub 只需用 sessionId 继续。`ctx.agents.get(id)` 在 resume 之后才可见。

不需要的步骤（本轮实测）：
- ❌ 不需要重新 `ctx.agents.create()`（会新建一个会话、上下文不会来自旧日志；用旧 sessionId 去 create 会落到 `SessionAlreadyExistsError` 路径 —— 本条未实测，属持久化语义推断）。
- ❌ 不需要先发一条「初始输入」或「身份/工具声明」——身份走 session header 的 cwd + cwd 里的 `AGENTS.md`，基础工具走 Host 组合；只有进程级 MCP 等要在第 1 步重新挂载。
- ❌ 不需要手工修日志：空闲会话 resume 只补 1 条 `session/end-seed`；中断回合 resume 自动补 4 条（`tool/result(isError) + step/end + turn/end{reason:interrupted} + session/end-seed`），turn 号连续。
- ❌ 不需要在崩溃后清 stale socket（插件启动时自己删，实测同一 socket 路径重启成功）。

**恢复耗时（本轮实测，`run.log` 的「恢复耗时」段）**：

| 环节 | 实测 |
|---|---|
| Host#1 启动 → 插件 socket 可连 | **1015 ms** |
| SIGKILL 后 Host#2 启动 → socket 可连 | **1014 ms**（~1.0 s，与冷启动同级） |
| `resume` RPC（空闲态会话，18 事件） | **16 ms**（插件日志 `ms:16`；RPC 往返 16–17ms） |
| resume 后第一个回合（问暗号，含模型） | **932 ms** |
| 接管另一入口创建的会话（21 事件） | resume RPC **9 ms** |
| 中断回合会话 resume（含自动修复写回） | **24 ms**；随后首个回合 **1031 ms** |
| 损坏文件还原后的 resume | **33 ms** |

口径：resume RPC 是插件内 `performance` 级计时（`agent/resumed` 的 `ms`），不含模型；「第一个回合」是从 hub 发 followup 到该 turn `turn/end` + idle 的墙钟，包含模型调用。结论：**恢复本身的固定成本是「重启 Host ~1s + resume 10–35ms」**，剩下的都是正常回合的模型耗时。

```console
## 恢复耗时（实测）
- Host#1 启动到插件 socket 就绪: 1015ms
- SIGKILL 后 Host#2 启动到 socket 就绪: 1014ms
- resume RPC（session A，空闲态会话）: 16ms
- resume 后第一个回合（问暗号）: 932ms
- 接管 headless 会话的 resume RPC: 9ms
- 中断回合会话 resume RPC: 24ms，随后首个回合: 1031ms
- 损坏会话还原后 resume: 33ms
```

---

## 4. 失败路径的错误形状（原始输出）

| 场景 | 错误类型（`name`） | 原始 `message` |
|---|---|---|
| 会话 id 不存在 | `SessionPersistenceNotFoundError` | `session "ag-rec-missing-B73695" not found` |
| 会话日志损坏（zstd 帧被破坏） | `SessionPersistenceCorruptionError`（`cause: Error: corrupt Zstandard session log: invalid frame magic at byte 0`） | `session "ag-rec-C-01": stored log is corrupt: Error: corrupt Zstandard session log: invalid frame magic at byte 0 (raw log: /tmp/ag-recovery-dsh/sessions/.../ag-rec-C-01/session.v4.jsonl.zstd)` |
| 被另一活进程占用 | `SessionAlreadyOwnedError` | `session "ag-rec-A-01" is already owned by an active write handle` |
| （对照）live 注册表里没有该 agent | `Error`（本 spike 插件自己抛的，非 DSH 持久化错误） | `live agent "ag-rec-A-01" not found in this process registry` |

原始 `[check]` 行：

```console
[check] PASS D1 会话 id 不存在：resume 报 SessionPersistenceNotFoundError "not found" :: error={"name":"SessionPersistenceNotFoundError","message":"session \"ag-rec-missing-B73695\" not found",...}
[check] PASS D2 会话损坏：resume 被拒绝并给出损坏错误（不创建替代会话） :: error={"name":"SessionPersistenceCorruptionError","message":"session \"ag-rec-C-01\": stored log is corrupt: Error: corrupt Zstandard session log: invalid frame magic at byte 0 (raw log: .../ag-rec-C-01/session.v4.jsonl.zstd)","rpc":{...,"cause":{"name":"Error","message":"corrupt Zstandard session log: invalid frame magic at byte 0"},...}}
[check] PASS D3 还原损坏文件后 resume 恢复成功（失败路径没有留下占用/锁残留） :: resumeRestored=true ms=33 sessionSeq=18 (损坏前 lastSeq=16)
[check] PASS D6 会话被另一个活进程占用：resume 报 SessionAlreadyOwnedError "already owned by an active write handle" :: error={"name":"SessionAlreadyOwnedError","message":"session \"ag-rec-A-01\" is already owned by an active write handle",...}
```

失败形状要点（给 hub 的接线用）：
- 三个错误都是**可判别的 `name` + 稳定 message**，可以直接映射为平台错误码：`NOT_FOUND` / `CORRUPTED` / `OCCUPIED`；`message` 里带 sessionId，损坏场景还带 raw log 绝对路径。
- 损坏是**硬失败**：不截断、不重建、不创建替代会话；还原原始文件后 resume 成功（说明失败路径没有残留写锁）。
- 占用是**保护性失败**：等 owner 进程退出（包括崩溃）后即可 resume；POSIX 下 flock 随进程死亡由内核释放（本轮 SIGKILL 后 24/16ms 内 resume 成功即为实证）。

---

## 5. 本轮用到的公开扩展点（没有自造接口）

| 扩展点 | 用途 | 出处 |
|---|---|---|
| `ctx.agents.create({ sessionId, meta, agentOptions })` | 建 live agent（崩溃前） | 安装版 `dsh-agent` 类型声明 |
| **`ctx.agents.resume({ resumeSessionId, agentOptions?, setup? })`** | **崩溃后接回原会话（核心）** | 同上，`ResumeAgentOptions` |
| `ctx.agents.get(id)` / `ctx.agents.list()` | 观察 live 注册表语义（证明拿不到上一进程 agent） | 同上 |
| `ctx.agents.turnBoundaryOf(session)` | 读 `lastTurn` / `openTurnStartSeq` / `lastStepBoundary`（判断是否中断回合） | 同上，`TurnBoundaryProjection` |
| `agent.followup()/steer()/inject()/cancel()/whenIdle()`、`agent.status/session/inbox/model` | 恢复后继续驱动 | `dsh-agent-loop` 的 `Agent` |
| `session/event` / `agent/status` 事件 | hub 侧事件回流（steer 同回合证据） | 安装版 `docs/agent-lifecycle.md` |
| `ctx.sessionPersistence`（create/open/stat/list） | 持久化 seam；本轮只用其落盘副作用，未直接调用 | 安装版 `docs/subsystems/persistence.md` |
| `ResumeAgentOptions.setup(agentCtx)` | resume 时重组合 agent 级世界（**本轮未实测**，见 §2.3） | 安装版 `dsh-agent` 类型声明 |
| `--patch`（进程级 overlay） | 重启后重新挂平台 MCP | `dsh --help` |

关键源码/文档依据（只读安装目录）：
- `.../@deepseek-ai/dsh-agent/lib/types/index.d.ts:296` — `AgentRegistry.resume(options: ResumeAgentOptions): Promise<AgentHandle>`。
- `.../@deepseek-ai/dsh-session-persistence-jsonl/src/lease.ts` — 跨进程写 lease 用 `flock(2)`；注释明确「the kernel releases the lock when the holder's descriptor or last object handle closes, including on any process death, so a crashed holder never blocks a successor」。
- 安装版 `docs/subsystems/persistence.md` — 崩溃恢复不截断；中断回合由 resume 侧补 `interruptedTurnClosers`（missed tool errors → step/end → `turn/end {reason:{kind:'interrupted'}}`），与本轮 seq 16–19 的实测完全对应。

---

## 6. 限制与未验证项（照实记录）

- **沙箱限制**：本任务沙箱里嵌套 dsh 的 bash 工具在 workspace-write 下不可用，所以 spike Host 用 `DSH_PERMISSION_MODE=danger-full-access` 绕开；`~/.dsh` 在沙箱内只读，因此全部用独立 `DSH_HOME`/profile。结论不依赖这两个限制本身（用户 `~/.dsh` 与 3080 全程未被改动，X1–X5）。
- **`latest-*` 与运行目录**：每次运行写 `spike/recovery/logs/<时间戳>/`（`run.log`、`hosts/<label>/{host.log,plugin.jsonl}`、`phases/*.json`、`artifacts/*.snapshot.json`、`evidence.json`），并刷新 `logs/latest-recovery.log`、`logs/latest-evidence.json`。
- 本 spike 的插件是**技术验证插件**，JSON-RPC 方法面（`create/resume/get/list/followup/steer/...`）只覆盖验证需要的部分，不是平台 API 设计。
- 详见 §2.3 的未验证清单（agent 级 MCP 重挂、格式不支持错误、长会话、并发、Windows）。

---

## 7. 复跑

```bash
# 全跑（本轮实测约 36 秒；真的调模型、消耗少量 token）→ 退出码 0 = 55/55 PASS
node spike/recovery/run.mjs --fresh

# 不探测平台 MCP（不需要 --patch / MCP server；本轮也跑通，52/52，少 3 条 MCP 相关 check）
node spike/recovery/run.mjs --fresh --skip-mcp
```

前置：`dsh` 在 PATH（本轮 `0.2.2-rc.5`）、Node 18+、系统有 `zstd` CLI、本机 `~/.dsh/.credentials.yaml` 里有 `DEEPSEEK_API_KEY`（脚本只读进子进程 env，不打印、不落盘）。

复跑后看证据：

```bash
# 结论行
grep '^\[check\]' spike/recovery/logs/latest-recovery.log

# 插件侧 resume 原始日志（ms/sessionSeq/turn/header.cwd）
grep agent/resumed spike/recovery/logs/<时间戳>/hosts/a1/plugin.jsonl

# 中断回合自动修复的 4 条事件
zstd -dcq /tmp/ag-recovery-dsh/sessions/*ag-rec-B-01*/ag-rec-B-01/session.v4.jsonl.zstd | tail -n +15

# 失败路径错误原文
cat spike/recovery/logs/<时间戳>/phases/D-missing.json
cat spike/recovery/logs/<时间戳>/phases/D-corrupt.json
cat spike/recovery/logs/<时间戳>/phases/D-occupied.json
```
