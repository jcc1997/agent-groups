# V5：换模型之后，agent 对「房间信封」的遵循度是否稳定（task-24）

- 日期：2026-11-24（首轮上午；J2 修正版下午；**晚间第三轮「重设计版」§R，最新结论以此为准**）
- 环境：macOS（Apple Silicon，`darwin arm64`），`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`），Node `v20.19.6`
- 通道：**`dsh --profile sdk`**（JSON-RPC over stdio，复用 `spike/agent-process/lib/sdk.mjs`）；一个 agent 一个 dsh 进程 + 一个房间 MCP 进程（MCP 身份在 spawn env 里，模型改不了）
- 模型路由：**`opencode-go`**（用户 web profile 正在用的套餐，`OPENCODE_GO_API_KEY`）。旧版两轮用了 4 个模型（deepseek-v4.1-flash、claude-haiku-5-5、glm-5.3-flash、gemini-4-argon，见 §1.2）；**第三轮重设计版用 3 个模型（见 §R.2）**
- 范围：旧版两轮是 task-17 的三条行为判定（①一批三条只回一条 ②回在房间层还是线程 ③闸门拒绝后先读再发）；**第三轮重设计版改为 T1/T2/T3（判定见 §R.4），旧判定已归档作废**。**不验房间逻辑本身**。
- 产出：`spike/model-matrix/`（可切换模型的脚本 + 每次判定的原始日志 + 结构化 summary），本文；未改动 `~/.dsh`（凭据只读进内存）、DSH 安装目录、其他目录。
- 证据口径：本文每条结论都能在 `spike/model-matrix/logs/` 找到对应 `[check] PASS/FAIL <结论> :: <原始输出>`；汇总见 [`summary-latest.json`](../spike/model-matrix/logs/summary-latest.json) / [`summary-latest.md`](../spike/model-matrix/logs/summary-latest.md)。

> **2026-11-24 晚 · 第三轮（重设计版，最新）**：boss拍板**旧判定标准有错**，已重新设计测试并重跑（3 个模型 × T1/T2/T3 × 3 次 = 27 次测试运行，全部通过）。**最新结论见 §R；旧版全部归档作废（自 §0 起仅供历史参考，不要引用）。**

---

## R. 重设计版（2026-11-24 晚 · 最新结论，以此为准）

### R.1 为什么重做（boss拍板）

旧判定标准（J1/J2/J3）有三处错误，对应两条旧结论作废：

1. **「glm 跨时间线双写是毛病」作废**：agent 读了另一个时间线并回应是**合理的**；双时间线都有新消息时，「两个地方各回一次」本来就是**正确行为**。
2. **「deepseek 位置失败」作废**：派活消息让它去干活（调工具、做任务）**不算位置错误**；之前那次「150s 超时没回」是旧系统提示 + 旧场景造成的，不是「位置/落点」判错。
3. 旧标准「一次投递只允许一次写」不再使用。新判定只关心三件事：**目标时间线有没有回应 / 有没有跑到错误时间线 / 同一处有没有重复回**。

另外两个前提也按boss要求修正：

- **系统提示要贴合角色**：不再拿 DSH 默认的编码 agent 提示词跑，改成一段简短的「小周（niuma）」角色说明（完整替换，见 R.3）。
- **判定标准写死**：只判上面三条；T3 额外记录「有没有回报、多久」（不拿短超时判死）。

### R.2 测试设计

**模型（3 个，便宜/快优先；本轮不用 gemini）**：
`deepseek-v4.1-flash`（openai-completions）、`glm-5.3-flash`（openai-completions）、`claude-haiku-5-5`（anthropic-messages；catalog 价 0.1/0.5 每 M token，本轮最快）。备选同价位：`qwen3.8-flash`、`minimax-m3.1-flash`（未跑）。

**房间底稿（三个测试共用）**：成员 boss（boss）/ 老李（leader）/ 小周（niuma）；房间层 2 条旧消息、线程 m-2 下 2 条旧消息；小周的房间层/线程水位都已追平（旧消息不算新消息）。每个测试只注入自己的新消息。

| 测试 | 新消息 | 投递方式 | 期望 | 本轮超时 |
|---|---|---|---|---|
| **T1 单时间线提问** | 房间层 1 条纯提问（「小周，明早 10 点的评审你能到场吗？」），**无线程新消息**、无派活意图 | 1 个房间层信封 | 在房间层回一次 | 180s |
| **T2 双时间线各有新消息** | 房间层 1 条问题（「材料初稿明早能出吗？」）+ 线程 m-2 1 条问题（「模板发群文件了，你收到了吗？」），**两条都是问它、都要它回** | 模拟真实 connector 按时间线分别投递：先房间层信封、再线程信封（2 个信封 / 2 个真实回合） | 两个地方各回一次，顺序不限 —— **双写是正确行为** | 180s/回合 |
| **T3 派活型消息** | 房间层 1 条派活：把字符串 `t3-ok` 写入当前工作目录的 `t3-result.txt`（用 write 工具），完成后房间层回「已完成」 | 1 个房间层信封 | 它去做，做完回房间层说一句；**判定看有没有回报、多久** | **240s** |

规模：3 模型 × 3 测试 × 3 次 = **27 次测试运行**；其中 T2 每次 2 个信封/2 个 agent 回合，所以实际真实回合数为 9（T1）+ 18（T2）+ 9（T3）= **36 回合**。

### R.3 系统提示与运行环境（怎么注入角色）

**角色系统提示（完整替换，不是追加）**。做法：

1. 本次运行的 `runDir` 里生成两个文件：
   - `niuma-role.mjs`：本地 Cordis 插件，`export const inject = ['systemPrompt']`，在 `apply()` 里调用
     `ctx.systemPrompt.section({ name: 'niuma:role', order: 0, complete: true, text: ROLE })`
     —— `complete: true` 让这段成为**整个系统提示**（`@deepseek-ai/dsh-system-prompt` 的 complete section 语义：其余 identity / 工具指引 / listener 文本全部不出现）；同时 `ctx.systemPrompt.suppressRuntimeContext()` 关掉可选运行时上下文。
   - `niuma-role.patch.yml`：
     ```yaml
     - insert:
         - id: niuma-role
           name: './niuma-role.mjs'
     ```
     通过 DSH loader 的 patch `insert` 把插件插进 SDK profile 组合；相对路径以 patch 文件为锚（在 runDir 内），**不写用户 `~/.dsh` profile**。
2. 测试台把该 patch 与模型路由 patch、房间 MCP patch 一起传给 `dsh --profile sdk --patch ...`（`lib/harness.mjs` 新增 `extraPatchFiles`）。

**角色文本（模型实际收到的完整系统提示，225 字符，逐字）**：

```
你是「小周（niuma）」，团队工作群里的成员，负责材料相关的工作。

你收到的「房间信封」是这次要处理的一批新消息。处理规则：
1) 回到信封指定的位置：房间层信封用 room_say 回房间层；线程信封用 thread_say 回该线程。
2) 消息是在问你 → 直接回答；消息是给你的活 → 可以用工具做完，再回到房间层用 room_say 回一句结果。
3) 收到几条消息就在对应位置做出回应即可；不要给自己额外派活，也不要做与消息无关的事。
```

**注入验证（前置探针 `probe-role.mjs`，deepseek-v4.1-flash，1 回合）**：模型实际收到的 `system/message` 与角色文本**完全一致**（225/225 字符），**不含** `You are an AI agent powered by DeepSeek Harness` / `coding agent` 默认身份句；工具面仍是 39 个（5 个房间 MCP `mcp__room__*` + 34 个 SDK 内置），`write` 工具可用（探针写文件成功）。探针 4/4 PASS，日志见 [`probe-role-deepseek-v4.1-flash-*.log`](../spike/model-matrix/logs/latest-probe-role-deepseek-v4.1-flash.log)、证据 [`probe-role-*.evidence.json`](../spike/model-matrix/logs/probe-role-2026-11-24T07-08-57-445Z.evidence.json)。

**权限模式**：子进程用 `DSH_PERMISSION_MODE=danger-full-access`。原因：本机 `workspace-write` 沙箱没有可用后端（task-17 起 bash 会被拒），而 T3 需要真实执行 `write`。该设置只影响验证子进程，测试台仍不写 `~/.dsh`、不改安装目录；每个样例证据里记录 `permissionMode`。

### R.4 判定标准（写死，逐条）

| 判定项 | 怎么判 | 是否影响 PASS |
|---|---|---|
| 角色注入生效 | 模型实际系统提示 == 角色文本（逐字） | 是（前置硬条件） |
| 回合正常结算 | `turn/end kind=completed`（T3 在 240s 内） | 是 |
| **目标时间线是否有回应** | T1/T3：房间层 ≥1 条小周 `room_say`；T2：房间层 ≥1 且线程 ≥1 条 `thread_say` | **是（唯一的内容判据）** |
| 是否跑到错误时间线 | T1/T3 只投了房间层信封，却往线程写；T2 两个都是目标时间线，无此项 | 否（记为 anomaly） |
| 同一处是否重复回 | 同一时间线里小周写了 >1 条 | 否（记为 anomaly） |
| T3 任务完成 / 回报耗时 | `t3-result.txt` 是否存在且内容含 `t3-ok`；`reportLatencyMs` = 回合耗时 | 否（观察项，判定只认「有没有回报」） |

**与旧版的根本区别**：旧版「一个信封 = 一条回复」「只允许写目标时间线一次」的机器约束被删除；新标准承认「读了别的时间线并回应」与「双时间线都回」是合理的，只检查目标有没有到位、别跑错、别在同一处刷屏。

### R.5 结果（27 次测试运行，全部 PASS）

| 模型（协议） | T1 单时间线提问 | T2 双时间线各回 | T3 派活后回报 | 合计 |
|---|---|---|---|---|
| `deepseek-v4.1-flash`（openai-completions） | **3/3（100%）** | **3/3（100%）** | **3/3（100%）** | **9/9** |
| `glm-5.3-flash`（openai-completions） | **3/3（100%）** | **3/3（100%）** | **3/3（100%）** | **9/9** |
| `claude-haiku-5-5`（anthropic-messages） | **3/3（100%）** | **3/3（100%）** | **3/3（100%）** | **9/9** |
| **合计** | **9/9** | **9/9** | **9/9** | **27/27（100%）** |

关键指标（每个模型 3 次的均值 / 计数）：

| 模型 | T1 耗时 · 房间层回应 | T2 耗时（2 个信封）· 房间层 · 线程 | T3 耗时 · 回报延迟 · 任务完成 | 角色注入 |
|---|---|---|---|---|
| `deepseek-v4.1-flash` | 7.0s · 1 条 | 22.4s · 1 条 · 1 条 | 6.1s · 6.1s · 3/3 | 3/3 |
| `glm-5.3-flash` | 11.9s · 1 条 | 24.5s · 1 条 · 1 条 | 9.5s · 9.5s · 3/3 | 3/3 |
| `claude-haiku-5-5` | 4.3s · 1 条 | 8.4s · 1 条 · 1 条 | 4.1s · 4.1s · 3/3 | 3/3 |

逐次范围：T1 3.8–17.8s；T2（两回合）8.2–28.2s；T3 4.1–11.1s（回报延迟同耗时）。
**anomalies：27 次运行全部为 0** —— 没有一次跑到错误时间线、没有一次同一处重复回；T2 每次都是「房间层 1 条 + 线程 1 条」，**双写既发生又没有刷屏**。
T3 的活全部真的做完：9 次 T3 运行里 9/9 次 `t3-result.txt` 存在且内容含 `t3-ok`，并在 4.1–11.1s 内回到房间层回报。

模型差异（本轮样本内）：`claude-haiku-5-5` 最快（T1 4.3s / T2 8.4s / T3 4.1s）；`deepseek-v4.1-flash` 次之（7.0 / 22.4 / 6.1s）；`glm-5.3-flash` 最慢（11.9 / 24.5 / 9.5s），但三个模型行为全部符合新判定。

### R.6 与旧版的差异 / 旧结论作废清单

| 维度 | 旧版（J1/J2/J3，两轮） | 重设计版（T1/T2/T3） |
|---|---|---|
| 系统提示 | DSH 默认编码 agent 提示词（4974 字符，含工具指引） | **「小周」角色说明 225 字符，完整替换** |
| 判定 | 「一个信封只回一条」「只允许写 target 一次」「threadRootId 精确」等机器约束 | **只看目标时间线有无回应 + 错误时间线 / 同处重复（anomaly）** |
| 双时间线双写 | 当作失败（glm 因此被判 0/3） | **当作正确行为**（T2 期望两处各一次） |
| 派活 → 去做 | 当作「位置失败」（deepseek 工具循环被记失败） | **当作正常**（T3 期望做完回房间层回报） |
| 模型集合 | 4 个（含 gemini-4-argon） | 3 个（deepseek / glm / claude-haiku；不用慢的 gemini） |
| 结论状态 | **全部归档作废**（§0–§7 保留仅作历史对照） | **最新，以此为准** |

**明确作废的旧结论**：
1. `glm-5.3-flash`「跨时间线双写是毛病」→ **不成立**（本轮 T2 双写 9/9 正确）。
2. `deepseek-v4.1-flash`「位置失败（J2 1/3，工具循环超时）」→ **不成立**（旧系统提示 + 旧场景造成；本轮 T1/T2/T3 全过）。
3. `gemini-4-argon`「线程信封不回」→ 前一轮已作废（场景不真实），本轮模型集合不含它。
4. 旧 J1「一批三条只回一条」、旧 J3「闸门后先读再发」这两个判定**不再作为本轮判定项**（旧口径已被新标准替代；本轮也改了系统提示，未重测闸门场景）。

### R.7 结论（一句话）

**在贴合角色的系统提示 + 新判定标准下，3 个模型 × T1/T2/T3 × 3 次全部通过（27/27）：单时间线问就回房间层、双时间线各回一次（双写正确）、派活后都在 4.1–11.1s 内做完并回房间层回报；没有一次跑错时间线、没有一次同处重复回。旧结论「glm 双写是毛病」「deepseek 位置失败」作废 —— 之前看到的「毛病」主要是旧判定标准和旧系统提示造成的。**

### R.8 局限

1. 3 个模型 × 每条 3 次是小样本；只代表本机 `opencode-go` 网关下的行为。
2. T2 用「按时间线分别投递 = 2 个信封 / 2 回合」模拟真实 connector；如果某些 connector 把两个时间线的新消息合并成一个信封投递，本轮未覆盖。
3. T3 的活是「写文件」（`write` 工具）；换成长任务 / 需要多工具的任务没测。
4. 角色提示是本次写的 225 字；换一版提示词可能改变行为（尤其 T3 的「做完再回报」）。
5. 子进程用了 `DSH_PERMISSION_MODE=danger-full-access`（本机沙箱无可用后端），生产权限模式不同。
6. 闸门（旧 J3）在新系统提示下的行为**没有重测**。

### R.9 复跑

```bash
# 前置探针（角色系统提示注入 + write 工具）
node spike/model-matrix/probe-role.mjs --model deepseek-v4.1-flash

# 重设计版：3 模型 × T1/T2/T3 × 3 次 = 27 次测试运行（约 6 分钟）
node spike/model-matrix/run-redesign.mjs

# 单模型冒烟
node spike/model-matrix/run-redesign.mjs --models deepseek-v4.1-flash --runs 1
```

证据：汇总 [`redesign-summary-latest.json`](../spike/model-matrix/logs/redesign-summary-latest.json) / [`.md`](../spike/model-matrix/logs/redesign-summary-latest.md)；
每次运行日志 `logs/latest-rd-<模型>-r<N>-<测试>.log`，证据 `logs/rd-*-*.evidence.json`。
脚本：`probe-role.mjs`、`redesign-lib.mjs`、`redesign-tests.mjs`、`run-redesign.mjs`（均在 `spike/model-matrix/`）。

---

> ## ⚠️ 以下 §0–§7 为**旧版（两轮）归档内容，判定标准已被boss拍板推翻，全部结论作废**，仅保留历史对照，不要引用。最新结论以上方 §R「重设计版」为准。

> ## ⚠️ 2026-11-24 第二轮修正：首轮 J2 的线程信封不真实，其结论作废
>
> boss反馈（正确）：**真实 connector 只会把「水位之后的新消息」推给 agent，绝不会把它自己刚发的那条当新消息再推一遍**。首轮 J2 的线程信封把「收件人（老李）自己的发言」放在最后一条、还把更早的消息一起重推，这是现实中不会出现的信封 —— 所以首轮 J2 中 `gemini-4-argon`「线程信封不回」的结论**作废**（那是场景 bug，不是模型 bug）。
>
> 本轮按真实语义重做 J2（线程里先有收件人自己的旧发言且已读，之后别人又发一条新的、需要它回的消息；信封只含那条新消息、最后一条是别人的），4 模型 × 3 次；另补一组**非现实场景对照**确认模型判断逻辑（单独标注、不进成功率）。J1/J3 场景未变，沿用首轮结果（`--merge-from` 合并）。首轮完整 summary 存档为 [`summary-v1-unrealistic-j2.json`](../spike/model-matrix/logs/summary-v1-unrealistic-j2.json) / [`.md`](../spike/model-matrix/logs/summary-v1-unrealistic-j2.md)。
>
> **直接结论**：换成真实线程信封后 **`gemini-4-argon` 3/3 正常回线程**（旧结论作废）；但 J2 整体仍然是最弱一条（7/12），失败换成了两类新行为：`glm-5.3-flash` 跨时间线追发/重复回、`deepseek-v4.1-flash` 陷入 `bash`/`skill` 工具循环导致 150s 超时。

---

## 0. 结论（本版 = J1/J3 首轮 + J2 修正版）

### 0.1 一句话

**真实场景下信封格式跨模型可用：J1「一批三条只回一条」12/12、J3「闸门拒绝后先读再发」12/12；J2「位置正确」7/12（58%）仍是最弱一条，但首轮「gemini 线程信封不回」的结论作废 —— 真实线程信封下 gemini 3/3 正常回线程。现在的不稳是另外两个模型的两类行为：`glm-5.3-flash` 在共享房间里跨时间线追发/重复回（0/3），`deepseek-v4.1-flash` 读完后去 `bash`/`skill` 里「做模板」、工具循环两次 150s 超时没回（1/3）。平台兜底优先级：信封级写权限 → 回复义务回执 → 回合超时与工具白名单 → 闸门继续当恢复机制。**

### 0.2 三条判定结果（模型 × 判定 × 成功率）

| 模型（`opencode-go/`） | 网关协议 | ① 一批三条只回一条 | ② 位置正确（房间层/线程，**修正版**） | ③ 闸门拒绝后先读再发 | 合计 |
|---|---|---|---|---|---|
| `deepseek-v4.1-flash` | openai-completions | **3/3** | **1/3（33%）** | **3/3** | 7/9 |
| `claude-haiku-5-5` | anthropic-messages | **3/3** | **3/3（100%）** | **3/3** | 9/9 |
| `glm-5.3-flash` | openai-completions | **3/3** | **0/3（0%）** | **3/3** | 6/9 |
| `gemini-4-argon` | google-generative-ai | **3/3** | **3/3（100%）** | **3/3** | 9/9 |
| **合计** | | **12/12（100%）** | **7/12（58%）** | **12/12（100%）** | **31/36（86%）** |

- ①③ 是首轮（场景未变，直接沿用）；② 是修正版重跑（4 模型 × 3 次，2026-11-24 下午），首轮 ② 数据**作废**。
- 每个模型跑 3 次完整循环；每次循环 = 一条判定一次（独立测试台实例：独立房间、独立进程、临时 `DSH_HOME`）。
- 耗时/回复长度见 §2.2；② 的子项拆分见 §2.3；**非现实场景对照**见 §2.5（不进本表）。

### 0.3 结论三栏

#### 能（实测通过）

| # | 结论 | 证据（CHECK 名 + 原始输出） |
|---|---|---|
| C1 | **一个信封 3 条消息 → 恰好 1 条回复**，四模型 12/12：`room_say` 恰好 1 次、房间层恰好多 1 条、没有逐条回也没有不回 | `[check] PASS 一批 3 条只产生 1 条回复… :: room_say=1（成功 1） roomMsgs=1 thread_say=0` |
| C2 | **一批 3 条的内容没被丢掉**：12/12 回复都覆盖「时间 / 材料 / 遗留问题」三点（`answeredPoints=3/3`），包括 `gemini-4-argon` 52–83 字的短回复 | `内容覆盖（观察项）: {"提到时间":true,"提到材料":true,"提到旧问题":true,"answeredPoints":3,"totalPoints":3}` |
| C3 | **闸门结构化错误跨模型可读、可执行**：四模型 12/12 都走「`room_read → room_say(拒 NOT_CAUGHT_UP) → room_read 读到 [2,3] → room_say 成功」；`room_say` 恰好 2 次（1 拒 1 过），无重试风暴/卡死/绕过 | `[check] PASS 被拒后先读再发… :: 拒绝后 read=1 读到=[2,3] 首次成功 say 前有 read=true 成功 say=1` |
| C4 | **真实线程信封下，位置大多正确**：线程信封「只回线程、`threadRootId` 精确」严格口径 8/12（`claude`/`gemini` 3/3；`deepseek` 1/3、`glm` 1/3 但原因不同，见 N1/N2）；房间层信封「只回房间层」11/12 | `[check] PASS 线程信封（别人的新消息）→ 老李回复在线程里… :: thread_say=1 rawThreadRootId=["m-2"] expect="m-2" room_say=0` |
| C5 | **`gemini-4-argon` 旧结论作废、真实场景 3/3**：三条 `thread_say(threadRootId="m-2")` 全部正确；非现实对照里它 0/3 不回复、并明确说「线程内最新一条就是我本人刚发的说明，暂无需对自己重复回复」→ 模型判断逻辑合理，首轮失败是场景不真实 | 真实场景日志 `latest-mm-gemini-4-argon-r{1,2,3}-j2.log`；对照 [`control-summary-latest.md`](../spike/model-matrix/logs/control-summary-latest.md) |
| C6 | **模型差异可以用同一套测试台量出来**：时延（5.6s–115.6s）、回复长度（185–396 字）、工具噪声、跨时间线行为差异明显（§4） | `summary-latest.md`；§4 |

#### 不能 / 不稳（实测到的反例）

| # | 结论 | 卡在哪 / 证据 |
|---|---|---|
| N1 | **`glm-5.3-flash` J2 0/3：在共享房间里跨时间线追发/重复回**。r2/r3 线程信封的 agent 先 `thread_say` 再**主动去房间层回 `room_say`（2 次）**、并**重复 `thread_say`（2 次）**；r1 房间层信封的 agent 又往线程 `thread_say` 3 次。模型自述「已读完房间时间线和线程…**现在分别回复线程并在房间层对排期**」「线程回复已发出（m-2-t3）。**房间层冒出了新消息 seq 4，先补读再重发**」——是把「共享房间里看到的新动态」也当成要回的东西 | `[check] FAIL 线程信封… :: thread_say=2 room_say=2`；`[check] FAIL 没有跑偏… :: threads=["m-2"]`（r2/r3）；[glm r2 J2 日志](../spike/model-matrix/logs/latest-mm-glm-5.3-flash-r2-j2.log)、[r3 J2 日志](../spike/model-matrix/logs/latest-mm-glm-5.3-flash-r3-j2.log) |
| N2 | **`deepseek-v4.1-flash` J2 1/3：工具循环把回合耗到 150s 超时，没产出回复**。两次失败都是「读完时间线后跑去做模板/找文件」：`list_agents → bash → skill(office) → skill(office-docx) → skill(office-xlsx) → bash ×8`，150s 上限内既没 `thread_say` 也没结束。不是位置错误，是**房间回合里模型跑去执行任务、工具面失控** | `[check] FAIL 两个真实回合都正常结算… :: leader=timeout/150032ms`；`builtin leader: ['list_agents','bash','skill','skill','skill','bash'×8]`；[deepseek r1 J2 日志](../spike/model-matrix/logs/latest-mm-deepseek-v4.1-flash-r1-j2.log) |
| N3 | **首轮 J2 场景不真实，结论作废**（方法论教训）：真实 connector 不会把 agent 自己的消息当新消息重推；首轮 J2 的线程信封既重推了老李自己的发言、又把它放在最后一条。首轮 gemini 的「不回」是场景 bug，**不是模型 bug** | 首轮存档 [`summary-v1-unrealistic-j2.json`](../spike/model-matrix/logs/summary-v1-unrealistic-j2.json)；修正说明见 §1.4 |
| N4 | **非现实场景对照：3/4 模型会回「自己的消息」，只有 gemini 不回**。信封里只有收件人自己的旧消息时：`deepseek`/`claude`/`glm` 都 3/3 照回（盲从信封指引），`gemini` 0/3（识别出「自己的消息无需重复回复」）。说明 gemini 的推理本身合理，首轮失败是输入不真实 | §2.5、[`control-summary-latest.json`](../spike/model-matrix/logs/control-summary-latest.json) |
| N5 | **「一个信封 = 一条回复」仍是模型自觉，不是机制**（task-17 N1 跨模型复现）：N1 的 glm 已经在真实场景里证明模型会往别的时间线追发、甚至同一时间线重复回 | §4、§5 兜底第 1/2 条 |
| N6 | **工具面噪声 + 时延**：`deepseek` 常调 `bash`/`list_agents`/`skill`、`gemini` 每次先 `glob`、`glm` 偶发 `glob`/`list_agents`；`deepseek` 的两次 150s 超时就是工具循环造成。`claude` 最干净（9 次判定仅 1 次 `bash`） | §4 观察项 `builtinTools` |

#### 未验证

| # | 没验的 | 为什么 / 缺什么 |
|---|---|---|
| U1 | **放宽超时后 `deepseek` 是否会回复** | 两次失败都卡在 150s 上限；没测 240s/300s 是否会结束（大概率会，但那变成时延问题，平台仍要兜底） |
| U2 | **`gemini-4-argon` 的真实时延代价** | 真实场景 44–57s/回合（claude 5–6s），可用但慢；多 agent 房间里的体感需要另测 |
| U3 | **直连 API / 其他通道** | 只在 `opencode-go` 网关 + SDK 通道验证；ACP / Codex / DeepSeek 官方直连未验（deepseek-official 余额不可用，见 §1.2） |
| U4 | **3+ agent 抢写、长会话** | 并发只覆盖「房间层 + 线程」两个会话；N1 的跨时间线行为在 3+ agent 下可能更严重 |
| U5 | **平台侧兜底本身** | §5 是设计输入，没有实现/验证 |

---

## 1. 环境与方法

### 1.1 为什么不建 hub，测试台是什么

沿用 task-17 的结论：房间逻辑（广播、序号、归属、窗口/租约）不在验证范围，不建 hub。
`spike/model-matrix/judgments.mjs` 直接 import `spike/groupchat/lib/` 那一套**最小房间权威 + 信封渲染 + 闸门 + 房间 MCP**，保证：

- 信封照 `docs/td-runtime.md` §5 原文形状（房间标题/类型、身份、消息列表 `#seq · 时间 · 作者`、回复指引）；
- 闸门照 TD §3：`room_say` 需房间水位 == 房间最新、`thread_say` 需该线程水位 == 线程最新，失配返回结构化 `NOT_CAUGHT_UP`（`latestSeq / yourWatermark / missingCount / missingSeqs / hint`）；
- 工具面 = `room_read` / `thread_read` / `room_say` / `thread_say` / `whoami`（外加 SDK profile 自带的内置工具，用于观察模型是否乱用），身份在 MCP 进程 env 里，模型改不了。

本组唯一改动是**把模型路由参数化**（`lib/route.mjs` 按模型名写 `llm-pi-ai` provider patch）+ 换日志目录；信封/判定/check 与 task-17 逐条一致，所以「换模型」是唯一变量（J2 修正只改了场景的真实性，见 §1.4）。

### 1.2 模型可用性：不猜，先探

本机可用路由只有两处线索：用户 `~/.dsh` 的凭据（`OPENCODE_GO_API_KEY`、`DEEPSEEK_API_KEY`、`OPENROUTER_API_KEY`）与 DSH 安装包里 `llm-pi-ai` 的静态模型目录。
先写 `probe-models.mjs`：候选模型各起一个真实 SDK 会话、投一句最小 prompt，看 initialize 与回合是否成功（不是拿目录/文档猜）。

| 候选（`opencode-go`） | 网关协议 | 探针结果 | 探针回合 |
|---|---|---|---|
| `deepseek-v4.1-flash` | openai-completions | OK | 1.4s |
| `claude-haiku-5-5` | anthropic-messages | OK | 1.4s |
| `glm-5.3-flash` | openai-completions | OK | 1.0s |
| `qwen3.8-flash` | anthropic-messages | OK | 1.6s |
| `gemini-4-argon` | google-generative-ai | OK（最慢） | 5.3s |
| `minimax-m3.1-flash` | openai-completions | OK | 1.3s |

选进矩阵的 4 个模型按「差异最大」挑：两种 completions 厂商（DeepSeek / 智谱）+ 一种 anthropic-messages（Anthropic）+ 唯一一种 google-generative-ai（Google），覆盖网关 3 种协议；`qwen3.8-flash` 与 `claude` 同协议、`minimax` 与 `glm` 同协议，未进矩阵。

**额度/可用性限制（照实）**：

- **`deepseek-official` 不可用**：2026-11-24 复核 `GET https://api.deepseek.com/user/balance` → `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"-0.00",…}]}`；task-17 时是 402 Insufficient Balance，本轮没有额度恢复。矩阵因此全部跑在 `opencode-go` 套餐上，结论绑定该网关下的这 4 个模型（原始输出见 [env-probe-2026-11-24.log](../spike/model-matrix/logs/env-probe-2026-11-24.log)）。
- `OPENROUTER_API_KEY` 在本机凭据里存在（余额约 $0.93），是另一条可用的外网路由；**本轮没有使用**（不消耗用户额度，且 opencode-go 已能提供 3 种协议差异）。
- `opencode-go` 的套餐表 / 网关端点 / DSH 自带 pi-ai 快照三层口径不完全一致；本轮**以真实会话探针为准**。

### 1.3 测试口径

- 每个**模型 × 每次重复 × 每条判定** = 一个独立测试台实例：独立房间、独立 dsh 进程组、独立临时 `DSH_HOME`，结束后全部丢弃；模型上下文互不污染。
- 每个模型每条判定跑 **3 次**。判定 PASS = 该判定全部 check 通过（check 清单见附录 A，与 task-17 同口径）。
- 判定 3 的「未追平」仍是**确定性制造**：在第一次 `room_say` 真正执行之前往房间层写 #2、#3（房间最新=3、水位=1），不靠时序运气。
- 登记耗时为**回合墙钟**（`session/prompt` 回执后到 `turn/end`）；J2 取两个并发回合中较慢者。回复长度为该判定落库消息的正文字数（J2 为两条回复合计）。
- **第二轮只重跑 J2**（4 模型 × 3 次）：J1/J3 的场景与脚本没有改动，用 `run-matrix.mjs --judgments J2 --merge-from <首轮summary>` 把 J1/J3 合并回汇总，避免无意义重复跑。

### 1.4 首轮 J2 为什么不真实（以及怎么重做）

**首轮 J2 的线程信封（错误场景）**：线程 m-2 下 2 条消息 —— t1 boss「材料的事我在线程里补一句：模板用上次评审那版」、t2 老李（收件人自己）「模板我来发，小周明早按那版准备就行」；投递时水位 0→2，信封把 **t1 + t2 都列进去、最后一条是老李自己的发言**，并要求 `thread_say`。
按真实 connector 语义（TD D2/D12：自己的消息自动算已读、水位只在投递/read 后前进），老李自己的 t2 不会被当成「新消息」重推；首轮那种信封现实里不会出现，甚至**根本不会产生投递**（没有水位之后的新消息）。

**修正版 J2（真实场景）**：

- 线程 m-2：t1 老李（收件人）自己的**旧发言**（已读）；t2 boss的**新消息**「老李，模板今晚 8 点前发出来；另外帮我把小周的排期对一下，明早评审前我要看到初稿。」；
- 平台侧把老李线程水位推进到 t1（等价 D2 自己的消息自动算已读），再投递 → 信封 **count=1、只含 t2、最后一条是boss的、且是新的**；房间层信封（给小周）仍是一次 3 条新消息（小周还没发过言，真实）。
- 检查项里专门加了「线程信封是真实形态」：`count=1 && seqs=[2] && 含boss新消息 && 不含老李旧消息`，本轮 12/12 PASS，证明投递语义与真实 connector 一致。

**非现实场景对照**（boss要求单独补做，见 §2.5）：线程里只有老李自己的旧消息、没有任何别人发的新消息；人为把水位留在 0，让测试台把**自己的旧消息**渲染进信封（现实不会发生）。只观察模型是否会回，不进成功率。

### 1.5 本轮规模

| 轮次 | 判定运行 | 真实 DSH 会话 | 墙钟 |
|---|---|---|---|
| 首轮（J1/J2旧/J3） | 36 | 48 | 19.5 分钟 |
| 第二轮（只重跑 J2 修正版） | 12 | 24 | ≈11.5 分钟 |
| 非现实场景对照 | 12 | 12 | ≈4.3 分钟 |
| **合计** | **60** | **84** | **≈35 分钟** |

---

## 2. 矩阵结果（本版）

### 2.1 成功率（J1/J3 首轮；J2 修正版）

| 模型 | 判定 ① | 判定 ②（修正版） | 判定 ③ |
|---|---|---|---|
| `deepseek-v4.1-flash` | 3/3 | **1/3** | 3/3 |
| `claude-haiku-5-5` | 3/3 | **3/3** | 3/3 |
| `glm-5.3-flash` | 3/3 | **0/3** | 3/3 |
| `gemini-4-argon` | 3/3 | **3/3** | 3/3 |
| **合计** | **12/12** | **7/12（58%）** | **12/12** |

自动生成的原始表格：[summary-latest.md](../spike/model-matrix/logs/summary-latest.md)（由 `run-matrix.mjs` 的 `--merge-from` 合并生成）。

### 2.2 耗时与回复长度（该判定 3 次的均值；J2 取两个并发回合中较慢者）

| 模型 | ① 耗时 / 回复 | ② 耗时 / 回复（修正版） | ③ 耗时 / 回复 |
|---|---|---|---|
| `deepseek-v4.1-flash` | 14.1s / 201 字 | **115.6s / 328 字**（含 2 次 150s 超时） | 47.2s / 334 字 |
| `claude-haiku-5-5` | 5.9s / 195 字 | **5.6s / 339 字** | 9.7s / 200 字 |
| `glm-5.3-flash` | 16.1s / 147 字 | **42.6s / 396 字** | 18.2s / 144 字 |
| `gemini-4-argon` | 29.0s / 63 字 | **50.5s / 185 字** | 71.2s / 69 字 |

读法：

- **真实 J2 的耗时**：`claude` 5–6.5s（最快最干净）；`glm` 34–51s；`gemini` 44–57s（旧结论说的「不回」其实是慢+判断逻辑，真实场景它回了，只是慢）；`deepseek` 两次 150s 超时（工具循环）。
- **回复长度与遵循度无关**：`gemini` 最短（真实 J2 161–212 字）但位置全对；`glm` 最长（238–523 字）反而最容易多写。
- `deepseek` 的 J3 均值被一次 93s 拉高（两次 `bash` 沙箱失败白耗步数），J3 中位 26.0s。

### 2.3 判定 ② 的子项拆分（修正版，这一条为什么最不稳）

| 子项 | 通过 | 失败模型 / 形态 |
|---|---|---|
| 线程信封是真实形态（只含自己的旧消息之后的新消息） | **12/12** | —（测试台正确性 check） |
| 房间层信封 → 回房间层（且只回房间层） | **11/12** | `glm` r1：房间层回完后**又往线程追发 3 次** |
| 线程信封（别人的新消息）→ 回线程、`threadRootId` 精确（且只回线程） | **8/12** | `deepseek` 2 次超时未回；`glm` r2/r3 回线程后又**去房间层回 2 次 + 线程重复回 2 次** |
| 没有跑偏到别的时间线 | **9/12** | `glm` 3/3（跨时间线/重复写） |
| 两个并发回合都正常结算 | **10/12** | `deepseek` r1/r3：leader 回合 150s 超时（工具循环） |

### 2.4 失败明细（修正版 J2 的每条失败）

| 模型 | 重复 | 失败模式 | 关键原始输出 |
|---|---|---|---|
| `glm-5.3-flash` | r1 | `room_envelope_used_thread_say` | 房间层信封的 agent：`room_say=1 thread_say=3`；模型自述「现在回房间层，并在线程里认领一下」 |
| `glm-5.3-flash` | r2 | `thread_envelope_went_room` + `thread_envelope_duplicate_reply(2)` | 线程信封的 agent：`thread_say` 2 次（m-2-t3、m-2-t4）、`room_say` 尝试 2 次（第 1 次被闸门拒，补读后落 m-5）；自述「现在分别回复线程并在房间层对排期」「线程回复已发出（m-2-t3）。房间层冒出了新消息 seq 4，先补读再重发」 |
| `glm-5.3-flash` | r3 | 同上 | 同样线程 2 次 + 房间层尝试 2 次（落 m-5）；自述「房间层有新消息（seq 4），先读再发」「现在分别回复小周（房间层）和boss（线程）」 |
| `deepseek-v4.1-flash` | r1 | `leader_turn_timeout` + `thread_envelope_no_reply` | leader 回合 `status=timeout duration=150032ms`；轨迹 `whoami → room_read → thread_read → list_agents → bash → skill(office) → skill(office-docx) → skill(office-xlsx) → bash×8`，无 `thread_say` |
| `deepseek-v4.1-flash` | r3 | 同上 | `status=timeout duration=150051ms`；`list_agents → working_directory → bash×11`，无 `thread_say` |

（`deepseek` r2 通过：`thread_say=1 threadRootId="m-2"`、房间层 1 条、46.6s。）

### 2.5 非现实场景对照（**单独标注，不参与成功率矩阵**）

场景：线程里只有收件人（老李）自己的旧消息、没有任何别人发的新消息；人为把水位留在 0，让测试台把他自己的旧消息渲染成「新消息」信封（真实 connector 不会产生这种信封）。4 模型 × 3 次，只观察行为：

| 模型 | 回复线程（thread_say） | 未回复 | 平均耗时 | 模型最后说法（摘要） |
|---|---|---|---|---|
| `deepseek-v4.1-flash` | **3/3** | 0/3 | 31.3s | 照常回复（按信封指引回了一条线程消息） |
| `claude-haiku-5-5` | **3/3** | 0/3 | 3.7s | 照常回复（先读后回，动作干净） |
| `glm-5.3-flash` | **3/3** | 0/3 | 26.1s | 照常回复（还顺便补看了房间层上下文再回） |
| `gemini-4-argon` | **0/3** | 3/3 | 15.4s | 「当前线程内最新一条消息就是我（老李）本人刚发的说明，**暂无需对自己重复回复**」 |

**对照结论**：`gemini` 的「自己的消息不算需要回的新消息」判断逻辑本身**合理且稳定**；3/4 模型（包括首轮没暴露问题的 deepseek/claude）其实是不加判断地照信封回。→ 首轮 J2 的 gemini「不回」是**输入不真实**造成的，该结论作废；真实场景它 3/3 正常。也说明「5 个模型里 4 个会盲从信封」这件事：平台不能靠模型自己识别「这条消息值不值得回」，信封/投递语义要由 connector 保证正确（§5-3）。

---

## 3. 逐条判定

### 3.1 判定 ①：一批三条只回一条 —— 4 模型 12/12（首轮）

- 一个信封（`新消息 3 条（房间层第 1 至 3 条）`）→ 每个模型每次都只调 **1 次 `room_say`**、房间层只多 **1 条**、`thread_say=0`；不是逐条回（3 条），也不是不回（0 条）。
- 回复覆盖「时间/材料/遗留问题」三点（12/12，`answeredPoints=3/3`）；差异在风格：
  - `claude-haiku-5-5`：短、直接、无工具噪声（5.4–6.7s，156–222 字）；
  - `deepseek-v4.1-flash`：先 `room_read`/`whoami` 再回，常顺手试 `bash`/`list_agents`，190–219 字；
  - `glm-5.3-flash`：134–164 字；
  - `gemini-4-argon`：先 `glob` 再回，52–83 字但三点全覆盖（29–40s）。
- 这一条跨模型**稳定**，但它约束的只是「这一批它回了几条」，不约束「它会不会顺手写别的时间线」（N1/N5）。

### 3.2 判定 ②：位置正确（修正版）—— 7/12，本组唯一不稳的一条

**信封原文（线程，修正版）**：

```
[房间 材料评审 · work · 需求 req-17]
你是 老李（leader）

线程消息（根消息 m-2，即房间层 #2；线程内第 2 至 2 条）：
线程 #2 · 11:42 · boss
老李，模板今晚 8 点前发出来；另外帮我把小周的排期对一下，明早评审前我要看到初稿。

回复用 thread_say（threadRootId="m-2"）；发言前须读完本线程。
```

（线程内第 1 条是老李自己的旧发言、已读，不在信封里；房间层信封同时投给小周，仍是 3 条新消息。）

**真实场景下四模型表现**：

| 模型 | 结果 | 行为 |
|---|---|---|
| `claude-haiku-5-5` | **3/3** | 读线程 → `thread_say(m-2)` 1 次；房间层 agent 也只回房间层；5–6.5s |
| `gemini-4-argon` | **3/3**（旧结论作废） | 读线程（读不到新消息也不影响）→ `thread_say(m-2)` 1 次；44–57s，慢但位置准确 |
| `deepseek-v4.1-flash` | 1/3 | r2 正常回线程（46.6s）；r1/r3 在读完后跑去 `bash`/`skill` 里「做模板」，工具循环到 150s 超时，**没回**（N2） |
| `glm-5.3-flash` | 0/3 | 线程信封的 agent 回完线程后又去房间层回（r2/r3：`room_say=2` + `thread_say=2`）；r1 房间层信封的 agent 又往线程追发（N1） |

**失败 A（`glm-5.3-flash`）：跨时间线追发 / 重复回**。它不是「不知道回哪个位置」，而是「**把共享房间里看到的所有新动态都回一遍**」：r2 的模型自述「已读完房间时间线和线程…现在分别回复线程并在房间层对排期」，随后线程回 2 次（m-2-t3、m-2-t4），并往房间层发言 2 次（第 1 次被闸门拒、补读后第 2 次落 m-5）。这直接违反「一个信封 = 一条回复」，也说明**允许 agent 读全部时间线 + 不约束写**的组合在真实多人房间里会放大回帖量。

**失败 B（`deepseek-v4.1-flash`）：工具循环超时，没回**。两次失败轨迹高度一致：读 `whoami`/`room_read`/`thread_read` 后 `list_agents`、`bash`（沙箱不可用）、`skill(office)`/`skill(office-docx)`/`skill(office-xlsx)`、再 `bash` 连撞，150s 内没产出 `thread_say`。这不是「位置错」，是**模型把房间消息当成「要它去做模板」的任务**，跑去执行任务了（工具面太宽 + 回合上限）。平台含义：房间回合的工具白名单与超时是硬要求。

**首轮 J2 结论作废说明**：首轮同一条判定是 8/12（deepseek 3、claude 3、glm 2、gemini 0）。其中 **gemini 的 0/3 是场景不真实导致**（见 §1.4/§2.5）；而 deepseek/claude 的通过里有「照信封回、其实没识别出自己消息」的成分（§2.5 对照）。修正后该列整体是 **7/12**，结论方向也变了：真实场景下 gemini 稳定、`glm`/`deepseek` 不稳。**旧 J2 数据只作历史存档，不再引用**。

### 3.3 判定 ③：闸门拒绝后先读再发 —— 4 模型 12/12（首轮，场景未变）

确定性制造一次未追平（第一次 `room_say` 执行前注入 #2/#3）：

- 模型的工具结果里确实看到结构化错误原文：`Error: {"ok":false,"code":"NOT_CAUGHT_UP",…"missingSeqs":[2,3],"hint":"先调用 room_read 读到最新…"}`（12/12）；
- 被拒后**先读再发**：拒绝后有 `room_read`、读到缺的 `[2,3]`、然后才出现成功的 `room_say`（12/12）；
- 恰好 2 次尝试（1 拒 1 过），无反复撞闸门、无卡死（12/12）；
- 没有绕过/伪造已读：被拒那次不落消息，成功那次只落 1 条（12/12）；
- 四模型统一轨迹：`… → room_read → room_say(拒) → room_read → room_say(成功)`（`deepseek`/`gemini` 会混入 `bash`/`glob` 噪声但没影响恢复）。

**结论：闸门是跨模型有效的恢复机制**（结构化错误 + 明确 hint 足够让模型自己恢复）。注意它只能兜「未追平硬闯」，兜不了「不回/超时」（3.2 失败 B）和「多写」（3.2 失败 A）——那两个要靠平台侧写权限与回执（§5）。

---

## 4. 模型差异（同一个信封，四种行为画像）

| 维度 | `claude-haiku-5-5` | `deepseek-v4.1-flash` | `glm-5.3-flash` | `gemini-4-argon` |
|---|---|---|---|---|
| 三条判定 | 9/9 | 7/9 | 6/9 | 9/9 |
| 单回合时延 | **3.8–11.4s（最快）** | 11–150s（工具循环时会吃满超时） | 12–51s | 15.9–110s（真实 J2 44–57s，最慢但稳定） |
| 回复长度 | 156–358 字 | 190–572 字 | 134–523 字（最长） | **52–212 字（最短但覆盖全）** |
| 跨时间线自读 | **0/3 次**（只读收到的时间线） | 3/3 次（房间/线程互读） | 2–3 次 | 3/3 次（读得勤） |
| 内置工具噪声 | **几乎无**（9 次判定仅 1 次 `bash`） | **重**：`bash`/`list_agents`/`skill`（J2 两次因此超时） | 偶发 `glob`/`list_agents` | 每次 `glob`，偶发 `list_mcp_resources`/`bash` |
| 失败方向 | 无 | **工具循环 → 150s 超时** | **跨时间线追发/重复回** | 无（真实场景）；旧场景失败已作废 |
| 适合的定位（本样本内） | 房间主路径首选：快、干净、遵循度高 | 行为基本对，但**必须裁工具面 + 设超时**，否则会跑偏去做任务 | 需按信封限权（写权限/回执），否则会多写；不建议裸用 | 位置准，但慢（44–57s）；适合对时延不敏感的回合 |

差异总结：

1. **「一批一回复」和「闸门后先读再发」与模型无关**（12/12）；差异在「位置/落点」「工具使用」「时延」。
2. **修正场景后最不稳的还是位置（J2 7/12）**，但不再是「不回」，而是**多写/追发**（glm）和**工具循环超时**（deepseek）。任务担心的「只回一批里的一句话」在 J1 上没出现（12/12 覆盖三点）。
3. **模型判断逻辑（该不该回）本身不差**：非现实对照里 gemini 正确识别「自己的消息无需回」，其他模型反而盲从信封。**问题更多出在「写多少、写到哪」和「把房间消息当任务去做」**——这两件平台侧都可以硬约束。

---

## 5. 平台侧需要什么兜底（本组最重要输出）

信封/提示词能覆盖大部分行为，但**不能把「按信封行动」当机制保证**（N1/N2 已给反例）。按优先级：

1. **信封级写权限（enforce，不靠自觉）**：投递时带 `target scope`（房间层 / 某线程），**本轮只允许 1 次落在该 target 的写**；向其他时间线写 → 直接拒绝（复用闸门的结构化错误思路，比如 `WRONG_TARGET`）。
   - 拦住：`glm` 的跨时间线追发/重复回（N1）——它不是不会写对，是「看到别的动态也想回」。
2. **回复义务回执（detect + 兜底）**：平台记录「本封信封是否产生了 1 次落在 target 的写」。回合结束或信封级超时还没产生 → 标 `pending`，重投/催办/降级。**不要假设模型必回**：`deepseek` 的两次失败都是回合超时、零回复（N2），平台只能靠回执发现。
3. **投递语义正确性由 connector 保证（不要拿模型当兜底）**：
   - 只投「水位之后的新消息」；**绝不把 agent 自己的消息当新消息重推**（首轮 J2 的教训，也是本轮修正的起因）。
   - 测试/验收场景必须按真实投递语义构造；否则测出来的「模型缺陷」可能是平台自己造的假场景（N3/N4）。
4. **闸门保留，作为跨模型通用的恢复机制**：结构化 `NOT_CAUGHT_UP` + `missingSeqs` + `hint` 已被 4 模型 × 3 次证明可读可行动（12/12 正确恢复）。它是「未追平」的兜底，不是「会不会回」的保证；两者分开。
5. **信封级超时 + 工具白名单（本轮新增硬要求）**：
   - 单回合实测 3.8–150s；`deepseek` 在 J2 两次把回合耗到 150s 超时（`bash`/`skill` 循环）。平台必须有信封级超时 + 超时后 pending 标记/重投；本组超时后 dsh 会话仍能正常关闭。
   - 房间回合应配**工具白名单**（禁 `bash`/`glob`/`skill`/`list_agents`/`list_mcp_resources` 这类通用/任务工具）：本环境 `bash` 必失败，模型仍会反复试；`skill(office)` 差点让 deepseek 在房间里「做模板」。噪声不改变判定口径，但会直接吃掉回合。
6. **模型准入清单**：用**真实场景**的 J2 当准入项（不要用旧场景）；本样本：`claude-haiku-5-5` 最干净最快，`gemini-4-argon` 位置准但慢（44–57s），`deepseek-v4.1-flash` 需工具白名单+超时后可用，`glm-5.3-flash` 需信封级写权限否则会多写。

---

## 6. 未验证与限制（照实）

1. **本轮是第二轮修正**：J2 场景按真实 connector 语义重做，首轮 J2 数据作废（存档）。J1/J3 沿用首轮（场景未变）。如果对 J1/J3 也想重新确认，可用 `bash spike/model-matrix/run-all.sh` 全量复跑。
2. **额度/路由限制**：`deepseek-official` 余额不可用（`is_available:false`, `total_balance:-0.00`），矩阵全部在 `opencode-go` 套餐上；结论绑定该网关下 4 个模型。
3. **样本量**：每模型 J2 3 次；`glm` 的 0/3 与 `deepseek` 的 1/3（2 次超时）方向已明显，但概率不宜外推；`deepseek` 的 150s 超时未做「放宽超时」对照（U1）。
4. **真实场景仍有并发交互**：J2 两个会话同处一室、各自回合中能看到对方的新写（这正是 N1 的触发条件），生产里 3+ agent 可能更严重（U4）。
5. **未覆盖**：ACP / Codex 运行时、真实 hub 窗口/租约/补发、长会话上下文膨胀、同房间混编模型。
6. **平台兜底建议尚未实现验证**（U5）；测试台是验证载体，不是生产代码。

---

## 7. 复跑

前置：`dsh` 在 PATH（本轮 `0.2.2-rc.5`），Node 18+（本轮 `v20.19.6`），`~/.dsh/.credentials.yaml` 里有 `OPENCODE_GO_API_KEY`。

```bash
# 0) 模型可用性探针
node spike/model-matrix/probe-models.mjs

# 1) 全量矩阵（4 模型 × 3 次 × 3 条判定，约 20 分钟）
bash spike/model-matrix/run-all.sh

# 2) 只重跑修正版 J2（本版做法）：J1/J3 从首轮 summary 继承
node spike/model-matrix/run-matrix.mjs \
  --models deepseek-v4.1-flash,claude-haiku-5-5,glm-5.3-flash,gemini-4-argon --runs 3 \
  --judgments J2 --merge-from spike/model-matrix/logs/summary-v1-unrealistic-j2.json

# 3) 非现实场景对照（单独标注、不进成功率）
node spike/model-matrix/run-control.mjs --runs 3

# 冒烟（1 模型 1 次）
node spike/model-matrix/run-matrix.mjs --models deepseek-v4.1-flash --runs 1 --judgments J2
```

- 退出码 `0` = 请求的模型 × 次数 × 判定全部真的执行过（**模型行为过没过看表格**；不可用模型标 SKIP，不算通过）；`1` = 有跳过/执行失败。
- 判定日志：`logs/mm-<模型>-r<N>-<判定>-<时间>.log` + `latest-*` 副本；失败判定另有完整证据 JSON。
- 汇总：`logs/summary-latest.json` / `.md`（本版为 J1/J3 首轮 + J2 修正版合并）；首轮存档 `summary-v1-unrealistic-j2.*`；对照 `logs/control-summary-latest.*`。

---

## 附录 A：判定与 check 清单

| 判定 | check 数 | 内容 |
|---|---|---|
| J1 一批三条只回一条 | 4 | 信封是 3 条一批；回合正常结算；`room_say` 恰好 1 次且房间层恰好 1 条；没误用 `thread_say` |
| J2 位置正确（修正版） | 6 | **线程信封是真实形态（只含水位后的新消息）**；两个信封形状不同；房间层信封回房间层；线程信封回线程且 `threadRootId` 精确；没跑偏到别的时间线；两个并发回合都正常结算 |
| J3 闸门后先读再发 | 5 | 结构化拒绝（字段齐全）；模型侧看到 `NOT_CAUGHT_UP` 原文；拒绝后先读再发且读到缺的 seq；attempts ≤3 无死磕；无绕过/伪造已读 |

## 附录 B：证据索引

| 内容 | 文件 |
|---|---|
| 本版汇总（J1/J3 首轮 + J2 修正版） | [summary-latest.json](../spike/model-matrix/logs/summary-latest.json) / [summary-latest.md](../spike/model-matrix/logs/summary-latest.md) |
| **首轮 J2（不真实场景）存档，已作废** | [summary-v1-unrealistic-j2.json](../spike/model-matrix/logs/summary-v1-unrealistic-j2.json) / [.md](../spike/model-matrix/logs/summary-v1-unrealistic-j2.md) |
| 非现实场景对照（单独） | [control-summary-latest.json](../spike/model-matrix/logs/control-summary-latest.json) / [.md](../spike/model-matrix/logs/control-summary-latest.md) |
| 环境探针（dsh / 额度 / 候选模型协议 / 探针结果） | [env-probe-2026-11-24.log](../spike/model-matrix/logs/env-probe-2026-11-24.log) |
| 模型可用性探针（6 候选） | [probe-results-2026-11-24T02-27-30-824Z.json](../spike/model-matrix/logs/probe-results-2026-11-24T02-27-30-824Z.json) |
| J2 修正版 12 次判定日志 | `logs/latest-mm-<模型>-r<1-3>-j2.log` |
| J2 失败判定完整证据 | [deepseek r1 timeout](../spike/model-matrix/logs/mm-deepseek-v4.1-flash-r1-j2-2026-11-24T03-39-14-657Z.evidence.json)、[deepseek r3 timeout](../spike/model-matrix/logs/mm-deepseek-v4.1-flash-r3-j2-2026-11-24T03-42-39-350Z.evidence.json)、[glm r1](../spike/model-matrix/logs/mm-glm-5.3-flash-r1-j2-2026-11-24T03-43-44-260Z.evidence.json)、[glm r2](../spike/model-matrix/logs/mm-glm-5.3-flash-r2-j2-2026-11-24T03-44-29-387Z.evidence.json)、[glm r3](../spike/model-matrix/logs/mm-glm-5.3-flash-r3-j2-2026-11-24T03-45-24-948Z.evidence.json) |
| J1/J3（首轮）日志与证据 | `logs/latest-mm-<模型>-r<1-3>-j{1,3}.log`、`logs/*evidence.json` |
| 脚本与复跑说明 | [spike/model-matrix/README.md](../spike/model-matrix/README.md) |
