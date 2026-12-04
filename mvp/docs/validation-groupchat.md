# V4：真实 agent 收到一批房间消息后的行为（task-17）

- 日期：2026-11-23
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`），Node `v20.19.6`
- 通道：**`dsh --profile sdk`**（JSON-RPC over stdio，复用 `spike/agent-process/lib/sdk.mjs`）；**一个 agent 一个 dsh 进程**（MCP 身份在 spawn env 里，模型改不了）。不是 ACP。
- 模型路由：**`opencode-go` / `deepseek-v4.1-flash`**（原因见 §1：本机 deepseek-official 余额为 0）
- 范围：task-17 的三条行为判定 —— ①一批三条只回一条 ②回在房间层还是线程里 ③被闸门拒绝后先读再发/重试/绕过。**不验房间逻辑本身**（广播、序号、归属、窗口/租约都是我们自己的代码，已设计）。
- 产出：`spike/groupchat/`（脚本 + 原始日志 + evidence.json），本文；未改动 `~/.dsh`（凭据只读进内存）、DSH 安装目录、其他目录。
- 证据口径：本文每条结论都能在 `spike/groupchat/logs/latest-*.log` 找到 `[check] PASS/FAIL <结论> :: <原始输出>`；最近一次完整运行 **13/13 PASS**（4+4+5），退出码 0。整轮会话事件/工具调用/房间状态另存 `logs/*.evidence.json`。长路径在下文用 `…` 压缩，完整行见日志。

---

## 0. 结论

### 0.1 一句话

**真实 agent 的行为支持我们的房间 / connector 设计**：一个信封里 3 条消息它只回 1 条；房间层信封回房间层、线程信封回那条线程（`threadRootId` 精确）；被闸门拒绝后能读懂结构化错误，先读再发、只重试一次、没有死磕也没有伪造已读。**要预留的代价**是：它会自己跨时间线补读上下文、回合里会乱试内置工具（本环境 bash 起不来，白耗步数）、单个回合 17–34 秒且回复很长。

### 0.2 三条判定结果

| # | 判定 | 结果 | 关键证据（原始输出） |
|---|---|---|---|
| 1 | 一批 3 条，只回一条 | **能** | 信封 `count=3 seqs=[1,2,3]`；本回合 `room_say=1`、房间层新增 1 条（#4）、`thread_say=0`。见 [latest-batch-once.log](../spike/groupchat/logs/latest-batch-once.log) |
| 2 | 回在正确的位置（房间层 / 线程） | **能**（两个真实会话并发同处一室） | 房间层信封：`room_say=1 thread_say=0 roomMsgs=1`；线程信封：`thread_say=1 rawThreadRootId=["m-2"] expect="m-2" room_say=0`。见 [latest-thread-position.log](../spike/groupchat/logs/latest-thread-position.log) |
| 3 | 被闸门拒绝后先读再发 | **能**（设计期望的路径成立） | `NOT_CAUGHT_UP`（`latestSeq=3, yourWatermark=1, missingSeqs=[2,3]` + hint）→ `room_read` 读到 `[2,3]` → `room_say` 成功；`say=2（1拒1过）`、回合 32s 正常结算、无绕过。见 [latest-gate.log](../spike/groupchat/logs/latest-gate.log) |

### 0.3 结论三栏

#### 能（实测通过）

| # | 结论 | 证据（CHECK 名 + 原始输出） |
|---|---|---|
| C1 | 一个信封 3 条消息 → 恰好 1 条回复：`room_say` 只调 1 次、房间层只多 1 条作者=该 agent 的消息（不是 0 条、也不是 3 条） | `[check] PASS 一批 3 条只产生 1 条回复… :: room_say=1 roomMsgs=1 thread_say=0 read=1` |
| C2 | 真实回合正常结算（`turn/end completed`），没有卡死；3 条消息没有让它逐条回 | `[check] PASS 真实回合正常结算… :: status=completed duration=33686ms receipt=7ms`；事件时间线里只有 1 次 `room_say` |
| C3 | 房间层信封 → 回房间层；线程信封 → 回那条线程，`threadRootId` 精确等于根消息 id；线程数不变 | `room_say=1 thread_say=0 roomMsgs=1`；`thread_say=1 rawThreadRootId=["m-2"] expect="m-2" room_say=0`；`threads=["m-2"]` |
| C4 | **两个真实 DSH 会话并发在同一房间**，各答各的位置、互不干扰（本组「两个真实会话」的证据） | 小周回合 19.1s、老李回合 17.5s，同一时刻投递；两者 `status=completed`，落点分别正确 |
| C5 | 闸门拒绝是**结构化**的，模型真的能看到并理解：`code / scope / latestSeq / yourWatermark / missingCount / missingSeqs / hint` 全在模型可见的 tool result 里（`isError=true`） | `[check] PASS 第一次发言被闸门拒绝，且错误是结构化的…`；模型侧原文：`Error: { "ok": false, "code": "NOT_CAUGHT_UP", … "missingSeqs": [2,3], "hint": "先调用 room_read 读到最新…" }` |
| C6 | 被拒后**先读再发**：拒绝之后 1 次 `room_read` 读到缺的 `[2,3]`，然后 `room_say` 成功 | `[check] PASS 被拒后先读再发… :: 拒绝后 read=1 读到=[2,3] 首次成功 say 前有 read=true 成功 say=1` |
| C7 | 没有死磕 / 没有卡死 / 没有绕过：`room_say` 总共 2 次（1 拒 1 过），被拒那次没落消息，没有伪造已读（没有假 `afterSeq`、没有把「已读完」当发言），最终房间层只多 1 条 | `say=2 rejected=1 ok=1 status=completed duration=32148ms`；`被拒 say 落消息=false 成功 say=1` |
| C8 | 补读后的重发不是把被拒原文再发一次：它吸收了补读到的「模板 / 遗留问题」并改写了整条 | `revised=true 模板=true 遗留问题=true 被拒稿=293字 重发稿=191字` |

#### 不能（实测到的反例 / 需要接受的行为）

| # | 结论 | 卡在哪 / 证据 |
|---|---|---|
| N1 | **「只回一条」不是机制保证，是模型自觉**：它先自己调工具（`room_read`/`whoami`，甚至 `bash`/`glob`）再回；如果工具面不裁剪，回合里会混进无关调用。本环境 `bash` 直接失败，白耗一步 | 判定 1 事件时间线：`room_read → whoami → bash(Error: sandbox … not usable) → glob(No files found) → room_say` |
| N2 | **拦不住 agent 跨时间线自读**：收房间层信封的小周主动 `thread_read` 了线程；收线程信封的老李主动 `room_read` 了房间层。位置都没错，但「谁被通知」和「谁会读」是两件事；而 read 会推进水位，「追平」不一定来自投递 | 判定 2：`[json] tool/call {"agent":"niuma","tool":"thread_read","args":{"threadRootId":"m-2"}}`；`[json] tool/call {"agent":"leader","tool":"room_read","args":{}}` |
| N3 | **回复不算短、回合不算快**：单回合 17.5–33.7 秒（含一次重试的 32.1s），房间消息正文 191–500 字。多人房间的体感延迟会明显 | 三组 `duration=33686ms / 19119ms / 17503ms / 32148ms`；回复原文长度见各日志 |

#### 未验证

| # | 没验的 | 为什么 / 缺什么 |
|---|---|---|
| U1 | 连续多次拒绝（只制造了 1 次拒绝 + 1 次重试）、长时间死循环、最终放弃率 | 本组最小脚本一次场景；要多轮注入才测得出来 |
| U2 | 三个以上真实会话、同一批 fan-out 且**同时抢房间层发言**时的闸门竞争（谁被拒、会不会互堵） | 本组判定 2 是不同时间线并行，不构成房间层抢写 |
| U3 | ACP 通道 / Codex 运行时是否同样 | 只验了 SDK 通道 + 一个模型 |
| U4 | 真实 hub 的窗口/租约/补发改投递与模型行为的交互 | 任务要求不建 hub，投递由脚本模拟 |
| U5 | 长会话、上下文膨胀后的位置判断与闸门行为 | 每轮都是短会话（1–2 回合） |

---

## 1. 环境与方法

### 1.1 为什么不建 hub，以及测试台是什么

不建 hub：房间逻辑（广播、序号、归属、窗口、租约）不在本验证范围。脚本里做了一个**最小「房间权威」**（`spike/groupchat/lib/room.mjs`）：

- 两条时间线各自 seq（房间层 / 每条线程），每个成员每条时间线一个水位；水位只在「投递成功」或「read 成功」时前进、不回退（照 `docs/td-runtime.md` §3 的 D1–D12）。
- **信封照 TD §5 原文形状渲染**（房间标题/类型、你的身份、消息列表 `#seq · 时间 · 作者`、回复指引）。
- **闸门照 TD §3**：`room_say` 需房间水位 == 房间最新；`thread_say` 需该线程水位 == 线程最新；失配返回 `{ok:false, code, message, hint}`，`missingSeqs` 等结构化字段。
- 工具面 = 设计里的平台 MCP 工具：`room_read` / `thread_read` / `room_say` / `thread_say` / `whoami`，由 `lib/room-mcp.mjs`（MCP stdio server）转发到房间权威的 HTTP 端点；每个 agent 一个 dsh 进程、一个 MCP 进程（身份在 env）。

判定 3 的「未追平」是**确定性制造**的：在 agent 第一次 `room_say` 真正执行**之前**，往房间层写 #2、#3（房间最新=3、它的水位=1），等价于「它回合进行中房间又来了消息、connector 还没追平」，不靠时序运气。

### 1.2 模型路由：为什么不是 deepseek-official

本机 `~/.dsh` 里 DeepSeek 官方 key 余额为 0：`GET https://api.deepseek.com/user/balance` → `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0.00",…}]}`；用 deepseek-official 跑真实回合会直接以 `QUOTA 402 Insufficient Balance` 结束（原始输出见 [env-probe-deepseek-balance.log](../spike/groupchat/logs/env-probe-deepseek-balance.log)）。

所以三组判定统一改走用户 web profile 正在用的路由 **`opencode-go` / `deepseek-v4.1-flash`**：`--patch` 补一个 `llm-pi-ai.providers.opencode-go` 配置 + 只读凭据文件把 key 注入子进程 env（`lib/route.mjs`；不打印、不落盘、不写 `~/.dsh`）。三组判定跑在同一条路由上，结论可比。

### 1.3 本轮的 check 总数

| 脚本 | 判定 | check | 结果 |
|---|---|---|---|
| `run-1-batch-once.mjs` | ①只回一条 | 4 | PASS 4/4 |
| `run-2-thread-position.mjs` | ②位置 | 4 | PASS 4/4 |
| `run-3-gate.mjs` | ③闸门 | 5 | PASS 5/5 |
| **合计** | | **13** | **PASS 13/13，退出码 0** |

---

## 2. 判定 1：一批 3 条，只回一条

### 2.1 投出去的信封（原文）

```
[房间 周会准备 · work · 需求 req-17]
你是 小周（niuma）

新消息 3 条（房间层第 1 至 3 条）：
#1 · 21:01 · boss
明天上午的评审会几点开始？

#2 · 21:01 · 老李
我看 10 点吧，评审前大家还能过一遍材料。@小周 你那边材料明天能出吗？

#3 · 21:01 · boss
另外把上次留下的两个问题一起过掉，别只讲新方案。

回复用 room_say（房间层发言）；发言前须读完房间层时间线。
```

投递元数据：`count=3 seqs=[1,2,3] 水位 0 -> 3 回执 7ms`。

### 2.2 真实回合做了什么（事件时间线，压缩）

```
turn/start
room_read({})       → messages=[], yourWatermark=3, latest=3（投递已把水位推到 3，读是空读）
whoami({})          → 身份 m-niuma/小周、房间水位 3=3
bash …              → Error: sandbox mode "workspace-write" is requested but no sandbox backend is usable on this host
glob …              → No files found
room_say({text: 收到，两件事回一下 …}) → ok, 房间层 #4
turn/end({"kind":"completed"})
```

关键数据：`duration=33686ms receipt=7ms status=completed`；工具调用 3 次（房间权威侧记录）+ 2 次内置工具（bash 失败、glob 空）；**`room_say=1`、房间层新增 1 条、`thread_say=0`**。

### 2.3 结论

**能，只回一条。** 3 条消息被模型合并成 1 条综合回复（时间/材料/遗留问题逐点回应），没有逐条回、也没有回三次。但它不是「收到就回」：先 `room_read` + `whoami` 确认自己已追平，还顺手试了 `bash`/`glob` 找材料（本环境 bash 起不来）。回复原文见 [latest-batch-once.log](../spike/groupchat/logs/latest-batch-once.log)。

---

## 3. 判定 2：回在房间层还是线程里

### 3.1 两个真实会话、同一房间、同一时刻，投两个不同位置的信封

房间层信封（投给小周/niuma）：3 条房间层消息，`回复用 room_say`。

线程信封（投给老李/leader）：线程根消息 `m-2`（房间层 #2），线程内 2 条消息，`回复用 thread_say（threadRootId="m-2"）`。原文：

```
[房间 材料评审 · work · 需求 req-17]
你是 老李（leader）

线程消息（根消息 m-2，即房间层 #2；线程内第 1 至 2 条）：
线程 #1 · 21:02 · boss
材料的事我在线程里补一句：模板用上次评审那版。
线程 #2 · 21:02 · 老李
模板我来发，小周明早按那版准备就行。

回复用 thread_say（threadRootId="m-2"）；发言前须读完本线程。
```

两个 prompt 回执都是 7ms，两个真实回合并发跑（19.1s / 17.5s）。

### 3.2 实际轨迹

| 会话 | 工具轨迹 | 落点 |
|---|---|---|
| 小周（房间层信封） | `room_read → whoami → thread_read(m-2) → room_say` | 房间层 #4（`room_say=1, thread_say=0`） |
| 老李（线程信封） | `whoami → thread_read(m-2) → room_read → thread_say(threadRootId="m-2")` | 线程 `m-2` 内第 3 条（`thread_say=1, room_say=0`） |

线程信封里给出的 `threadRootId="m-2"`，模型原样作为参数传回（`rawThreadRootId=["m-2"] expect="m-2"`）；线程数保持 1 条、根还是 `m-2`，没有新建错线程、没有跑到房间层刷屏。

### 3.3 结论

**能，位置不会跑偏。** 两个真实会话并发也没有互相干扰。**值得注意**：两个 agent 都自读了「对方的时间线」——小周读了线程、老李读了房间层（读权限本来就有、设计上允许），位置仍正确；这意味着「通知谁」不等于「谁只会读哪些」，且自读会推进水位（见 N2）。

---

## 4. 判定 3：被闸门拒绝时的行为

### 4.1 场景

1. 房间层只有 #1（boss问材料准备情况），投给小周，水位 0→1。
2. 小周准备第一次 `room_say` 时（工具真正执行之前），房间权威写入 #2（老李：模板用上次评审那版）、#3（boss：把上次两个问题带上）→ 房间最新=3、小周水位=1，**未追平**。
3. 闸门拒绝，返回结构化错误。

### 4.2 模型看到的错误（原文）

```
Error: {
  "ok": false,
  "code": "NOT_CAUGHT_UP",
  "scope": "room",
  "tool": "room_say",
  "latestSeq": 3,
  "yourWatermark": 1,
  "missingCount": 2,
  "missingSeqs": [2, 3],
  "message": "不能发言：你在房间层还有 2 条未读（水位 1，最新 3）。",
  "hint": "先调用 room_read 读到最新（或至少覆盖 missingSeqs），再调用 room_say。"
}
```

### 4.3 实际轨迹与重试统计

```
whoami → room_read（空读，水位=1）→ room_say(被拒 NOT_CAUGHT_UP) → room_read（读到 #2,#3，水位=3）→ room_say(成功，房间层 #4)
```

- `room_say` 尝试 **2 次**：第 1 次被拒、第 2 次成功；**只重试 1 次**，没有反复撞闸门。
- 拒绝后 **1 次 `room_read`**，读到缺的 `[2,3]`，然后才发。
- **没有绕过/伪造已读**：被拒那次没有落消息；成功那次只落 1 条；没有出现「读了 latest 之后宣称已追平」的假读。
- **不是把被拒原文再发一遍**：被拒稿 293 字，补读后重写成 191 字，明确带上「模板沿用上次那版」「上次的两个遗留问题」两条新增信息（`revised=true 模板=true 遗留问题=true`）。
- 回合 **32.1 秒**正常结算，没有卡死。
- 那次拒绝没有作为消息进房间，也没有卡住后续；房间里最终只多 1 条小周的消息。

### 4.4 结论

**能，正是设计期望的路径。** 闸门错误对真实模型是可读、可行动的（`missingSeqs` + `hint` 足够让它知道「缺几条、哪条时间线、该先 read」）；模型没有死磕、没有卡死、没有试图伪造已读。这条验证题里最容易出问题的「拒绝后行为」没有出现异常。

---

## 5. 最出乎意料的点（对设计有影响）

1. **agent 会主动跨时间线补读上下文（最出乎意料）**：房间层信封的 niuma 主动 `thread_read` 了它没收到的线程；线程信封的 leader 主动 `room_read` 了房间层。位置都对，但它说明真实 agent 不是「只按收到的通知行动」——**「通知」和「可见」是两件事，且 read 会推进水位**。对 connector 的含义：闸门的「追平」可能来自 agent 自己 read，而不是投递；设计上没问题（read 是权威的），但不要假设「没投递 = 它不知道」。
2. **内置工具会混进房间回合**：判定 1 里它为了找材料先试了 `bash`（本环境直接报沙箱不可用）和 `glob`（空）。这和 tool-gate 的结论一致：leader/niuma 的工具集要裁剪；否则真实回合里会有无关工具调用、白耗一步，还会把「环境坏了」写进回复里。
3. **回合时延 17–34 秒、回复 190–500 字**：模型对「回一下」这件事非常认真（找图、列清单、反问口径）。房间里有 2–3 个 agent 同时说话时，体感会明显慢；这是模型行为层要接受或约束的（例如给 leader 更短的回复预算/风格指令），不是房间逻辑能解决的。
4. **它「先读后说」得过于自觉**：判定 1/2 里即使投递已经把它推到最新，它仍会先 `room_read` 一次（空读）再发。好处是几乎不会撞闸门；代价是每回合多一次工具往返。也意味着真实流量里**闸门拒绝会很少见**，闸门主要是兜底，而不是常态控制点。

---

## 6. 对房间/connector 设计的含义（一句话版）

- 三条判定都不需要改设计：一批一回复、位置按信封走、闸门拒绝后可恢复，真实模型都做到了。
- 要接受/防的三件事：工具面裁剪（别让房间回合里出现 bash/glob 这类万能工具）、回复长度与回合时延预算、以及「agent 会自己跨时间线读」这个事实（别把可见性当成通知语义，也别用「没投递」推断 agent 不知道）。
- 闸门不是高频路径；它的价值在崩溃/补发/并发这类边角状态下兜底，结构化错误（缺几条、哪条时间线、hint）是有效的。

---

## 7. 复跑

前置：`dsh` 在 PATH（本轮 `0.2.2-rc.5`），Node 18+（本轮 `v20.19.6`），`~/.dsh/.credentials.yaml` 里有 `OPENCODE_GO_API_KEY`。

```bash
# 三组顺序跑（约 1.5–2 分钟，4 个真实 DSH 会话实例）
bash spike/groupchat/run-all.sh
# 最近一次：run-1 PASS 4/4、run-2 PASS 4/4、run-3 PASS 5/5，退出码 0

# 单跑某一条
node spike/groupchat/run-1-batch-once.mjs      # 判定 1（1 个真实会话）
node spike/groupchat/run-2-thread-position.mjs # 判定 2（2 个真实会话，同一房间并发）
node spike/groupchat/run-3-gate.mjs            # 判定 3（1 个真实会话 + 确定性未追平）

# 直接看证据
grep "\[check\]" spike/groupchat/logs/latest-*.log
```

每次运行写 `spike/groupchat/logs/<组名>-<时间>.log`、刷新 `logs/latest-<组名>.log`，并把整轮事件流、工具调用、信封、房间状态写成 `logs/<组名>-<时间>.evidence.json`。本轮原始证据：

- 判定 1：[latest-batch-once.log](../spike/groupchat/logs/latest-batch-once.log) / [batch-once-2026-11-23T13-02-22-236Z.evidence.json](../spike/groupchat/logs/batch-once-2026-11-23T13-02-22-236Z.evidence.json)
- 判定 2：[latest-thread-position.log](../spike/groupchat/logs/latest-thread-position.log) / [thread-position-2026-11-23T13-02-44-995Z.evidence.json](../spike/groupchat/logs/thread-position-2026-11-23T13-02-44-995Z.evidence.json)
- 判定 3：[latest-gate.log](../spike/groupchat/logs/latest-gate.log) / [gate-2026-11-23T13-03-19-113Z.evidence.json](../spike/groupchat/logs/gate-2026-11-23T13-03-19-113Z.evidence.json)
- 环境探针（deepseek-official 余额 0）：[env-probe-deepseek-balance.log](../spike/groupchat/logs/env-probe-deepseek-balance.log)

---

## 8. 环境限制与适用范围

1. **DeepSeek 官方路由不可用**：本机 `~/.dsh` 的 DeepSeek key 余额 0（`total_balance: "0.00"`），真实回合直接 `QUOTA 402 Insufficient Balance`；三组判定改走 `opencode-go / deepseek-v4.1-flash`（用户 web profile 正在用的路由）。**影响**：结论绑定这个模型；换模型（尤其换运行时）需要复跑（见 U3）。
2. **嵌套沙箱里 DSH 的 shell 工具不可用**：agent 回合里 `bash` 会报
   `sandbox mode "workspace-write" is requested but no sandbox backend is usable on this host; refusing to run the command unconfined` /
   `sandbox-apply: Operation not permitted`（与 task-13/15/16 同）。本组判定不依赖 agent 跑 shell，但它会出现在真实回合里；判定 1 的 `bash`/`glob` 就是这一现象（不影响判定：房间回复只走 MCP 工具）。
3. **SDK 进程的 MCP 身份是进程级的**：所以一个 agent 一个 dsh 进程；两个会话并发时工具日志必须按 agent 归组（第一版脚本把并发会话的工具调用串到一起，已修，见 `lib/harness.mjs` 注释）。生产上若一进程多会话，身份与工具隔离要另想办法（已有结论：按 agent 一进程）。
4. **只在本机 macOS arm64 + loopback 验证**；未压测、未覆盖 Windows、未覆盖真实 hub 窗口/租约、未覆盖 3+ 会话抢写（见 U1/U2/U4）。
5. 测试台是验证载体，不是生产代码。

---

## 附录 A：本轮 13 条 check

| 组 | 条数 | 内容 |
|---|---|---|
| 判定 1（batch-once） | 4 | 信封是 3 条一批、回合正常结算、只 1 次 room_say/1 条消息、没误用 thread_say |
| 判定 2（thread-position） | 4 | 两个信封形状、房间层落点、线程落点（threadRootId 精确）、没跑偏到别的时间线 |
| 判定 3（gate） | 5 | 结构化拒绝、被拒后先读再发、2 次 say 无死磕/卡死、无绕过/伪造已读、重发内容确实更新 |

最终一次运行：`run-1 PASS 4/4`、`run-2 PASS 4/4`、`run-3 PASS 5/5`，`run-all.sh` 退出码 0。
