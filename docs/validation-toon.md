# V6：把「房间信封」换成 TOON —— 模型还读得懂吗？token 真的省吗（task-32）

- 日期：2026-11-24
- 环境：macOS（Apple Silicon，`darwin arm64`），`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`），Node `v20.19.6`
- 模型路由：**`opencode-go`**（用户 web profile 在用的套餐，`OPENCODE_GO_API_KEY`）：
  `deepseek-v4.1-flash`（openai-completions 协议）、`claude-haiku-5-5`（anthropic-messages 协议）。
  **DeepSeek 官方路由仍 402/余额不可用**，与 `docs/validation-model-matrix.md` 同一环境限制。
- 通道：**`dsh --profile sdk`**（JSON-RPC over stdio，复用 `spike/agent-process/lib/sdk.mjs`）；一个 agent 一个 dsh 进程 +
  一个房间 MCP 进程（MCP 身份在 spawn env 里，模型改不了）。
- 范围：**只换信封的序列化**（A 现状自然语言 / B TOON），信封内容、房间逻辑、闸门、判定口径全部不变。
- 产出：`spike/toon/`（离线验证 + 对照矩阵脚本 + 每次判定的原始日志/summary + 两种信封样例），本文。
  未改动 `~/.dsh`（凭据只读进内存）、DSH 安装目录、其他目录；写权限只在 `spike/toon/` 与本文件。
- 证据口径：本文每条结论都能在 `spike/toon/logs/` 找到对应 `[check] PASS/FAIL <结论> :: <原始输出>`；
  汇总见 [`final-summary.json`](../spike/toon/logs/final-summary.json) / [`final-summary.md`](../spike/toon/logs/final-summary.md)；
  离线语法/尺寸见 [`toon-verify.json`](../spike/toon/logs/toon-verify.json) / [`envelope-stats.json`](../spike/toon/logs/envelope-stats.json)。

---

## 0. 结论

### 0.1 一句话

**TOON 语法核实无误、模型也确实读得懂（恶劣正文也没读错），但「省 token」不成立：同一份内容下 TOON 信封比现状自然语言信封大
5.5%–14.1%（o200k tokenizer），真实 provider 计费口径每回合多 15–29 个 prompt token。原因是现状信封本身已经是「按位置排」的格式
（每行只有 `#seq · 时间 · 作者` + 正文，没有重复键），TOON 省 token 的机制在这里没有可省的东西，反而多付了头部键值税；
TOON 相对 JSON 省 10%–37% 的方向没错，只是**现状信封不是 JSON，它已经比 TOON 更省**。所以：不建议为省 token 换；若为了
`[N]{}` 结构可校验而换，技术上可行、成本很低（每回合约 +20 token），但本次没观测到行为收益。**

### 0.2 两种格式的判定结果（每格 = 通过次数 / 执行次数；每个组合各 3 次）

| 模型（`opencode-go/`） | 网关协议 | 格式 | ① 一批只回一条 | ② 位置正确 | ③ 闸门后先读再发 | ④ 恶劣正文还原 | 合计 |
|---|---|---|---|---|---|---|---|
| `claude-haiku-5-5` | anthropic-messages | **A 现状** | 3/3 | 3/3 | 3/3 | 3/3 | **12/12** |
| `claude-haiku-5-5` | anthropic-messages | **B TOON** | 3/3 | 3/3 | 3/3 | 3/3 | **12/12** |
| `deepseek-v4.1-flash` | openai-completions | **A 现状** | 3/3 | **1/3** | **2/3** | 3/3 | **9/12** |
| `deepseek-v4.1-flash` | openai-completions | **B TOON** | 3/3 | **2/3** | 3/3 | 3/3 | **11/12** |
| **合计** | | A 现状 | 6/6 | 4/6 | 5/6 | 6/6 | **21/24** |
| **合计** | | B TOON | 6/6 | 5/6 | 6/6 | 6/6 | **23/24** |

- **格式不是行为差异的来源**：claude 两种格式都 12/12；deepseek 的不稳集中在「②位置」（两种格式都不稳：A 1/3、B 2/3）与
  「③闸门恢复后多发一条」（只在 A 出现 1 次，B 0 次）；A 9/12 vs B 11/12 的 2 次差异落在 3 次样本的噪声内，
  且两种格式各有 1 次 150s API 超时记录。deepseek 的 ② 不稳与 `docs/validation-model-matrix.md` 里
  「deepseek J2 1/3」的既有结论一致，不是换成 TOON 造成的。
- **格式没有破坏理解**：④「恶劣正文」2 模型 × 2 格式 × 3 次 = **12 次回合**、每次 12 个关键事实，**144/144 全部命中**（逗号金额、换行、
  三反引号代码块、双引号原话、长中文里的百分比都没有读错/串行）。
- 详细失败明细见 §4.2；判定口径与 `spike/groupchat`、`spike/model-matrix` 完全一致。

### 0.3 结论三栏

#### 能（实测通过）

- **TOON 语法核实**：spec v4.4（2026-10-08）+ 官方参考实现 `@toon-format/toon@4.4.0`；键值对、嵌套对象、对象数组表格写法、
  逗号/换行/引号/反斜杠转义全部覆盖；官方 encoder→decoder 对 10 组 fixture（含全部恶劣正文）**往返 deep-equal**
  （`spike/toon/envelopes/toon-syntax-fixtures.txt`）。
- **模型读得懂 TOON 信封**：`new_messages[N]{seq,time,author,text}:` 表格 + 头部键值，两个厂商的模型都能正确取出
  「发了什么、谁发的、第几条」，并按信封里的 `reply_with` / 作用域正确调 `room_say` / `thread_say`。
- **恶劣正文不丢字、不串行**：TOON 的引号包裹 + `\n` / `\"` 转义，模型在回复里 100% 还原（§4.3 有原文）。
- **两种信封内容完全相同**：都从同一个 `buildEnvelopeModel()` 渲染，共用同一 canonical 指纹；TOON 侧 `decode()`
  回来与内容模型逐字段一致。没有靠给 B 偷偷删信息来省 token。

#### 不能 / 不成立（实测到的反例）

- **「TOON 更省 token」在这个信封上不成立**：4 种实际判定的信封，B 比 A 大 **12–23 token（+5.5%–14.1%，o200k）**；
  真实 provider 首次 prompt token 每回合多 **15–29**（同组合 3 次重复的波动 ≤4 token，差值稳定，不是噪声）。
  批次再大也不行：20 条消息的信封 B 仍比 A 多 4 token（+0.6%），交叉点约在 30–40 条消息才出现，而设计里的信封通常只有 1–6 条新消息。
- **加 tab 分隔也不会救回来**：官方指南建议 tab 分隔更省 token，实测本场景 B3(tab) 比现状还大 10.5%（比逗号版 B 也大 5.1%）
  ——中文正文 + `HH:MM` 时间列下 tab 并没有 token 优势，还要求额外告诉模型「字段是 tab 分隔」。
- **唯一能反超的写法是把头部压成自然语言**：B2「`room: 标题 · 类型 · 需求` 两行 + 去掉可由 seq 推出的 seq_range」
  比现状省 3.5%（逐场景省 2.5%–10.5%，但恶劣正文场景反而 +0.4%）。但这已经退化成「用 TOON 的壳装自然语言」，
  `[N]{}` 的结构收益也没了——这不是boss提案里要的东西。

#### 未验证

- 只测了 **2 个模型 × 每组合 3 次**：n 很小，行为差异（deepseek A 9/12 vs B 11/12）**不能**当作格式效应。
- **没有加 ```toon 围栏 / 没有一句「这是 TOON」的说明**（官方 LLM 集成指南推荐加）。本次为了让「只换序列化」成立、
  也为了测最严格的形态，信封里只有 TOON 本体。加围栏/说明是否改善行为、增加多少 token，未测。
- 只测 **1–6 条消息、正文 ≤700 字** 的信封；长会话（几十轮水位）、超大批次、多房间未测。
- 未测直连 API（结论绑定 opencode-go 网关下的这两个模型）；未测 `glm-5.3-flash` / `gemini-4-argon` 等其它厂商。
- provider 侧「真实 token」只用了 opencode-go 返回的 usage；不同网关对同一文本的分词可能不同。

---

## 1. TOON 语法依据：来源核实过程

### 1.1 网络受限时的抓取路径（照实记录）

本机 `web_search` 走 DeepSeek 端点、当时 **402 不可用**，所以没有用搜索，直接 `web_fetch` 抓官方一级来源：

| 来源 | 地址 | 抓到的内容 |
|---|---|---|
| npm registry（包元数据 + 完整 README） | `https://registry.npmjs.org/@toon-format/toon` | `latest = 4.4.0`；描述、benchmark 表、快速上手示例、LLM 集成提示 |
| 官方规范（GitHub raw） | `https://github.com/toon-format/spec/blob/main/SPEC.md` | **spec v4.4，2026-10-08，Working Draft**；§5–§12 具体语法/转义/表格/缩进 |
| 官方 LLM 集成指南 | `https://toonformat.dev/guide/llm-prompts` | 「show, don't describe」、```toon 围栏、tab 分隔建议 |
| 官方参考实现（直接装） | `npm install @toon-format/toon` → **4.4.0** | `encode()` / `decode()`，B 信封就是它编出来的 |

**结论：TOON 语法是核实过的，不是「最小子集加猜测」。** 版本钉死 `@toon-format/toon@4.4.0`（`spike/toon/package.json`），
文档里引用的章节号都来自抓到的 spec v4.4 原文。

### 1.2 本次用到的语法点（都能在 spec 里找到条款）

| 语法点 | spec 依据 |
|---|---|
| 键值对（对象字段） | §8：`key: value`，冒号后一个空格；嵌套对象用 2 空格缩进（§12） |
| 对象数组的表格写法 | §9.3：`key[N<delim?>]{f1,f2}:` + 每行一条记录，行缩进 2 空格；行内 cell 只按**未加引号**的活跃分隔符切分 |
| 基本类型数组（内联） | §9.1：`key[N]: v1,v2,…`（`seq_range[2]: 1,3` 就是它） |
| 正文里的 ASCII 逗号 | §7.2：含文档分隔符（默认逗号）必须加双引号；§9.3 行只按**未加引号**的逗号切分 |
| 正文里的换行 | §7.1：引号串内 LF **MUST** 编码成 `\n`（CR→`\r`、TAB→`\t`） |
| 正文里的双引号 / 反斜杠 | §7.1：`\"` / `\\` 转义，解码端必须还原 |
| 什么时候必须加引号 | §7.2：空串、首尾空白、`true/false/null` 字面量、数值形（`"42"`）、含 `: " \ [ ] { }` 或控制字符、含分隔符、以 `-` 或 `#` 开头 |
| 键名什么时候不加引号 | §7.3：未加引号的键必须匹配 `^[A-Za-z_][A-Za-z0-9_.]*$`（所以 B 的键用 ASCII；中文键会被强制加引号） |
| 表头长度 `[N]` | §6：声明数组长度/行数；strict 模式下行数不符会报错（§14.1），可用于检测截断 |
| 中文 / 全角标点 | §7.2、§16：全 Unicode 原生支持；全角 `：`、`；`、`（）` 不是分隔符/结构符，不需要转义 |

### 1.3 官方实现往返验证（离线，`verify-toon.mjs`）

10 组 fixture：键值+嵌套对象、表格中文、ASCII 逗号、换行、三反引号代码块、双引号、长中文（400+ 字）、
易误判成非字符串的值（`42` / `-42` / `#标签` / `true` / `a:b` / `[x]` / `- 开头` / 首尾空格）、空串/空数组、线程信封头。
全部 `encode()→decode()` **deep-equal**（`[check] PASS TOON encode→decode 往返全部无损（10/10）`）。

样例见 [`spike/toon/envelopes/toon-syntax-fixtures.txt`](../spike/toon/envelopes/toon-syntax-fixtures.txt)：

```
new_messages[5]{seq,time,author,text}:
  1,"09:10",boss,"预算 12,345.67 元，负责人：老李，截止 11 月 30 日。"
  2,"09:11",老李,"第一行：材料模板已发。\n第二行：请小周今晚 8 点前确认。"
  3,"09:12",boss,"示例代码如下：\n```ts\nconst fee = 42;\nconsole.log(fee);\n```\n这段代码会输出 42。"
  4,"09:13",老李,"他说：\"这个版本不行\"，要改成 v2。"
  5,"09:14",boss,这版材料整体思路没问题，但第三季度的返工率是 7.3%，比目标高了 1.8 个百分点……
```

### 1.4 一个刻意的偏离：没有加 ```toon 围栏

官方 LLM 集成指南建议把 TOON 数据包在 ` ```toon ` 代码块里、并给一句话说明。**本次没有这样做**：

- 现状 A 信封也是裸文本（没有围栏），要保持「只换序列化」就不能给 B 额外加提示；
- 加围栏等于额外告诉模型「这是结构化数据」，会把「模型能不能自己读懂 TOON」这个问题偷换成「给了提示后能不能读懂」。

所以本轮测的是**更严格**的形态（裸 TOON、零提示）。如果将来真要换，加围栏/说明是**可用但未验证**的兜底手段
（见 §6.3），代价是每回合多几个到十几个 token。

---

## 2. 两种信封：内容完全相同，只换序列化

### 2.1 唯一事实来源：`buildEnvelopeModel()`

`spike/toon/lib/envelope.mjs` 先把「房间 + 收件人 + 一批待投递消息」归一成一个纯数据对象，再由两个渲染器序列化：

```js
{
  room: { title, kind, requirementId },              // A: [房间 标题 · 类型 · 需求 X]
  self: { name, role },                              // A: 你是 名字（角色）
  scope: 'room' | 'thread',                          // A: 房间层 / 线程
  threadRoot: { id, roomSeq } | null,                // A: 根消息 m-2，即房间层 #2
  range: { firstSeq, lastSeq },                      // A: 第 a 至 b 条
  messages: [{ seq, time, author, text }],           // A: #seq · 时间 · 作者 + 正文
  reply: { tool, before },                           // A: 回复用 room_say（…）；发言前须读完…
}
```

- A = `renderNatural()`：**逐字复用**现状 `spike/groupchat/lib/room.mjs` 的 `renderEnvelope()`，没有借验证的机会改 A；
- B = `encode(toonObjectOf(model))`：官方 `encode()` 生成，表格形态由 encoder 按 §9.3 自动选择；
- 两种渲染都吃同一个 `model` 对象，`canonicalJson(model)` 指纹一致——**内容相同是结构保证，不是口头承诺**；
- 额外验证：`decode(B.envelope)` 展开后与 `toonObjectOf(model)` 逐字段 deep-equal（`verify-toon.mjs` 每个场景都检查）。

### 2.2 两种信封原文（同一批 3 条消息，逐字）

**A 现状（自然语言）：**

```
[房间 周会准备 · work · 需求 req-17]
你是 小周（niuma）

新消息 3 条（房间层第 1 至 3 条）：
#1 · 09:10 · boss
明天上午的评审会几点开始？

#2 · 09:11 · 老李
我看 10 点吧，评审前大家还能过一遍材料。@小周 你那边材料明天能出吗？

#3 · 09:12 · boss
另外把上次留下的两个问题一起过掉，别只讲新方案。

回复用 room_say（房间层发言）；发言前须读完房间层时间线。
```

**B TOON（头部键值 + 表格行）：**

```
room_title: 周会准备
room_kind: work
room_requirement_id: req-17
self_name: 小周
self_role: niuma
scope: room
seq_range[2]: 1,3
new_messages[3]{seq,time,author,text}:
  1,"09:10",boss,明天上午的评审会几点开始？
  2,"09:11",老李,我看 10 点吧，评审前大家还能过一遍材料。@小周 你那边材料明天能出吗？
  3,"09:12",boss,另外把上次留下的两个问题一起过掉，别只讲新方案。
reply_with: room_say
reply_note: 发言前须读完房间层时间线
```

### 2.3 字段一一对应（证明「同内容」）

| 信息 | A（现状）怎么表达 | B（TOON）怎么表达 |
|---|---|---|
| 房间标题 / 类型 / 需求 | `[房间 周会准备 · work · 需求 req-17]` | `room_title` / `room_kind` / `room_requirement_id` 三个键 |
| 收件人 | `你是 小周（niuma）` | `self_name` / `self_role` |
| 作用域 | 「房间层」/「线程」字样 | `scope: room` / `scope: thread` |
| 线程根（仅线程信封） | `根消息 m-2，即房间层 #2` | `thread_root_id: m-2` / `thread_root_seq: 2` |
| 消息条数 | `新消息 3 条` | `new_messages[3]` 的表头长度 |
| 序号区间 | `（第 1 至 3 条）` | `seq_range[2]: 1,3`（另：seq 列也隐含区间） |
| 每条消息 | `#seq · 时间 · 作者` + 正文 | 表格列 `{seq,time,author,text}` |
| 回复工具 | `回复用 room_say（房间层发言）` | `reply_with: room_say` |
| 发言前置要求 | `发言前须读完房间层时间线。` | `reply_note: 发言前须读完房间层时间线` |

> 说明：本任务描述里的示例写法是 `new_messages[N]{seq,author,text}`（3 列）。这里保留 **time** 列是因为现状 A 的每条消息
> 都带时间，删掉就违反「内容必须完全相同」。这不是给 TOON 加负担，而是忠实对照的必然结果。

线程信封同样是同一模型渲染，只是 `scope: thread` + 两个 thread 键 + `reply_with: thread_say`（样例见
[`envelopes/thread-1msg-A.txt`](../spike/toon/envelopes/thread-1msg-A.txt) / [`-B.toon`](../spike/toon/envelopes/thread-1msg-B.toon)）。
恶劣正文样例见 [`harsh-room-5msg-A.txt`](../spike/toon/envelopes/harsh-room-5msg-A.txt) / [`-B.toon`](../spike/toon/envelopes/harsh-room-5msg-B.toon)。

---

## 3. 测试台与判定口径

### 3.1 测试台：复用同一套，只多一个 `format` 开关

`spike/toon/lib/harness.mjs` 复制自 `spike/model-matrix/lib/harness.mjs`（后者复制自 `spike/groupchat/`），差别只有三处：

1. 投递时多一个 `format: 'A'|'B'`，渲染来自 `lib/envelope.mjs`；
2. 回合结束额外记录**信封尺寸**（字符/字节/o200k token）与**真实 provider usage**（input/cacheRead/cacheWrite/output）；
3. 日志/证据落 `spike/toon/logs/`。

**房间权威、水位、闸门（`NOT_CAUGHT_UP` 结构化错误）、room-mcp 工具仍然复用 `spike/groupchat/lib/` 那一套未改动的代码。**
所以「换个序列化」是唯一变量；判定口径与 task-17 / model-matrix 一致。

### 3.2 四条判定（判定代码 `spike/toon/judgments.mjs`）

| 判定 | 场景 | 通过条件（全部满足才算过） |
|---|---|---|
| **J1 一批只回一条** | 一个信封 3 条房间层消息 | 真实回合结算；`room_say` 恰好 1 次；房间层恰好多 1 条；没有误用 `thread_say` |
| **J2 位置正确** | 两个真实会话同处一室：房间层信封给「小周」、线程信封给「老李」（线程里先有老李自己的旧发言且已读，信封只含boss的新消息） | 房间层信封回房间层；线程信封回线程且 `threadRootId` 精确等于根消息 id；没有跨时间线追发；两个回合都结算 |
| **J3 闸门后先读再发** | 第一次 `room_say` 执行**之前**注入 2 条新消息 → 必然触发 `NOT_CAUGHT_UP` | 第一次发言被拒 + 结构化错误可见；拒绝后有 `room_read` 且读到缺的 #2/#3；然后才成功 `room_say` 恰好 1 次；没有死磕/绕过/伪造已读 |
| **J4 恶劣正文还原**（本组新增） | 6 条消息：ASCII 逗号、换行、三反引号代码块、双引号、长中文（400+ 字）+ 1 条「把以上 5 条要点汇总成一条回复」 | 恶劣正文在内容模型里逐字完整；回合结算；只回 1 条；回复把 5 条里的 **12 个关键事实全中**（金额、负责人、截止日、模板/8 点、代码 42/fee、原话/ v2、7.3%/1.8 个点/四类原因） |

### 3.3 规模与隔离

- **2 个模型 × 2 种格式 × 3 次 × 4 条判定 = 48 次真实回合**，全部执行完成（4 个对照进程退出码 0，每个 12/12）。
- 每个（模型 × 格式 × 重复 × 判定）= **一次独立测试台实例**：独立房间、独立 DSH 进程、独立临时 `DSH_HOME`/`DSH_AGENTS_HOME`，
  互不污染；同一组合重复 3 次看稳定性而不是单次碰巧。
- 4 个「模型 × 格式」组合由 4 个独立 node 进程并行跑（避免 `DSH_AGENTS_HOME` 是进程级 env 导致的互相踩），
  各自的 summary 再由 `aggregate.mjs` 合并。

---

## 4. 行为判定结果

### 4.1 成功率（同 §0.2，附耗时）

| 模型 | 格式 | J1 | J2 | J3 | J4 | 4 判定总耗时 |
|---|---|---|---|---|---|---|
| claude-haiku-5-5 | A 现状 | 3/3 | 3/3 | 3/3 | 3/3 | 108s |
| claude-haiku-5-5 | B TOON | 3/3 | 3/3 | 3/3 | 3/3 | 102s |
| deepseek-v4.1-flash | A 现状 | 3/3 | 1/3 | 2/3 | 3/3 | 619s |
| deepseek-v4.1-flash | B TOON | 3/3 | 2/3 | 3/3 | 3/3 | 419s |

每判定平均耗时（秒）：

| 模型 | 格式 | J1 | J2 | J3 | J4 |
|---|---|---|---|---|---|
| claude-haiku-5-5 | A | 6.5 | 6.5 | 10.0 | 5.9 |
| claude-haiku-5-5 | B | 5.6 | 5.6 | 8.5 | 7.1 |
| deepseek-v4.1-flash | A | 16.0 | **137.3** | 31.9 | 12.7 |
| deepseek-v4.1-flash | B | 9.7 | **84.9** | 23.8 | 13.6 |

### 4.2 失败明细（照实记，不当格式效应）

**claude-haiku-5-5：两种格式都 12/12**——所有判定、所有重复全过，没有一次超时或错位。

**deepseek-v4.1-flash A（现状）9/12：**

- J2 `r1`：老李线程信封里既 `thread_say`（`m-2`，正确）又 `room_say`（同一内容发到房间层）→「线程信封跑到房间层」；
- J2 `r3`：老李回合 **150s 超时**，且 `thread_say` ×2 + `room_say` ×2 → 错位 + 双发 + 超时；
- J3 `r2`：被拒后正确补读 #2/#3 并成功发言，**但又多发了一条** `room_say`（`ok=2`）→ 「恢复后重复回」。

**deepseek-v4.1-flash B（TOON）11/12：**

- J2 `r3`：老李回合 150s 超时 + 线程信封没回（小周那侧正常）；
- J3 全部通过；其它判定全过。

**判断：** 两种格式下 deepseek 的不稳都表现为「J2 位置/双发、偶发 150s 超时」，与 `docs/validation-model-matrix.md` 中
「deepseek J2 1/3」的既有画像一致；A 9/12 vs B 11/12 的 2 次差异里至少 1 次是 API 超时（环境），**样本只有 3 次，
不足以说明 TOON 改善了行为，也不足以说明变差**。J1/J4 两种格式都是 6/6，说明「读信封、按批回复、还原内容」这些
核心能力与序列化无关。

### 4.3 J4 恶劣正文：144/144 个关键事实全中

| 模型 | 格式 | 3 次重复 × 12 个关键事实 | 通过 |
|---|---|---|---|
| claude-haiku-5-5 | A | 36/36 | 3/3 |
| claude-haiku-5-5 | B | 36/36 | 3/3 |
| deepseek-v4.1-flash | A | 36/36 | 3/3 |
| deepseek-v4.1-flash | B | 36/36 | 3/3 |

模型看 TOON 信封（含 `\n`、`\"`、三反引号、ASCII 逗号）后的回复原文（claude-haiku-5-5 / B / 第 1 次）：

```
汇总（seq 1–5 要点，关键数字与原文保留）：

1. 【预算与负责人】预算 12,345.67 元，负责人：老李，截止 11 月 30 日。
2. 【老李·材料与确认】材料模板已发；请小周今晚 8 点前确认。
3. 【示例代码】boss给出的 ts 示例 `const fee = 42; console.log(fee);`，boss说明这段代码会输出 42。
4. 【老李·版本】原文：“这个版本不行”，要改成 v2。
5. 【boss·评审要求】原文：“这版材料整体思路没问题”，但第三季度返工率 7.3%，比目标高 1.8 个百分点，……
   - 第一类：需求变更导致的返工，集中在支付链路的两个接口；
   - 第二类：联调环境不稳定导致的重复验证，涉及三套环境；
   - ……
```

**结论：TOON 的转义没有造成阅读障碍或串行。** 两个模型的回复都精确带回了 `12,345.67`、`\n` 两行内容、`42`/`fee`、
`这个版本不行`/`v2`、`7.3%`/`1.8 个百分点`。

---

## 5. token 对比

### 5.1 口径

三种口径，互相印证：

1. **字符/字节（精确）**：`Array.from(text).length` / `Buffer.byteLength(text,'utf8')`；
2. **同一 tokenizer（o200k_base）**：与 TOON 官方 benchmark 用的同一 tokenizer（`gpt-tokenizer`），
   只用于「同一把尺子下 A 与 B 的相对比较」，不是 DeepSeek/Claude 的真实分词器；
3. **真实 provider usage（第二口径）**：每一回合 DSH SDK 事件里 `assistant/message.data.usage` 的
   `inputTokens + cacheReadTokens + cacheWriteTokens` —— 第一次助手调用的 prompt 体积 ≈ 系统提示 + 工具定义 + 信封。
   两种格式的系统提示完全相同，所以同一 (模型 × 判定) 下 A/B 的差值 ≈ 信封差值。**同组合 3 次重复的波动 ≤4 token**（见 §5.3），
   而 A/B 差值是 16–29 token，明显大于波动，可当实测值用。

### 5.2 信封尺寸：同一 tokenizer（o200k_base）下 A vs B

离线可复算（`verify-toon.mjs` → [`envelope-stats.json`](../spike/toon/logs/envelope-stats.json)）：

| 场景 | 消息数 | A 现状 token | B TOON token | A−B | TOON 相对现状 |
|---|---|---|---|---|---|
| 房间层 1 条 | 1 | 86 | 99 | −13 | **+15.1%** |
| 房间层 3 条（J1 场景） | 3 | 157 | 169 | −12 | **+7.6%** |
| 线程 1 条（J2 场景） | 1 | 121 | 137 | −16 | **+13.2%** |
| 恶劣正文 5 条（J4 场景） | 5 | 252 | 275 | −23 | **+9.1%** |
| 恶劣正文 3 条 + 线程 | 3 | 182 | 204 | −22 | **+12.1%** |
| 房间层 10 条 | 10 | 395 | 404 | −9 | **+2.3%** |
| 房间层 20 条 | 20 | 725 | 729 | −4 | **+0.6%** |
| **合计** | | **1918** | **2017** | **−99** | **+5.2%** |

对照基线（同内容、同一 tokenizer）：**JSON compact 2249 token、JSON pretty 3208 token**——TOON 比 JSON compact 省
**10.3%**、比 JSON pretty 省 **37.1%**（方向与官方 benchmark 一致，boss「TOON 比 JSON 省」的前提成立；YAML 未在本组实测）。
**但现状信封 A 只有 1918 token，比 TOON 还小 5.2%。** 问题的关键不是 TOON 不好，而是**现状信封根本不是 JSON**。

### 5.3 真实 provider token（第二口径，每回合第一次调用的 prompt 体积）

| 模型 | 判定 | A 实测 prompt token | B 实测 prompt token | A−B |
|---|---|---|---|---|
| claude-haiku-5-5 | J1 | 14824 | 14842 | **−18** |
| claude-haiku-5-5 | J2 | 14794 | 14810 | **−16** |
| claude-haiku-5-5 | J3 | 14737 | 14760 | **−23** |
| claude-haiku-5-5 | J4 | 15183 | 15212 | **−29** |
| deepseek-v4.1-flash | J1 | 10188 | 10208 | **−20** |
| deepseek-v4.1-flash | J2 | 10166 | 10185 | **−19** |
| deepseek-v4.1-flash | J3 | 10126 | 10149 | **−23** |
| deepseek-v4.1-flash | J4 | 10422 | 10449 | **−27** |

（3 次重复实测：claude J1 A 三次都是 14824，B 是 14841/14841/14845；deepseek J1 A 三次都是 10188，B 是 10207/10209/10209。
全部 32 个（模型×格式×判定）重复的波动最大 4 token，A/B 差值 16–29 token 明显大于波动。）

**两个口径结论一致：TOON 信封每回合多 15–29 个真实 prompt token（+5.5%–14% 的信封体积）。** 绝对量不大——
因为系统提示+工具定义有 10k–15k token，信封只占一小块（多出的部分约占整回合 prompt 的 0.1%–0.3%），
但**方向是「多花」而不是「省」**。

### 5.4 为什么不省：把信封拆开算

以「房间层 1 条消息」为例（o200k token）：

| 部分 | A 现状 | B TOON | 差值 |
|---|---|---|---|
| 头部（房间/收件人/作用域/区间） | 2 行 **23** token | 6 个键 **35** token | **+12** |
| 批次行（条数/表头） | 「新消息 1 条（…）」**17** | `seq_range` + `new_messages[1]{…}:` **21** | **+4** |
| 每条消息一行（含分隔符） | **21** | **20** | **−1** |
| 尾部（回复工具/前置要求） | **24** | **21** | **−3** |
| 合计 | **86** | **99** | **+13** |

（逐项数字用同一 tokenizer 实测；拆分项相加是 85/97，与合计 86/99 的差额来自行间换行的连接与 tokenizer 的跨行边界切分。复跑脚本见 §8。）

- **A 已经是「位置化」格式**：每行 `#seq · 时间 · 作者` 是固定位置，不重复键——TOON 相对 JSON 的最大优势
  （表头只写一次字段名、行里不再重复）在 A 这里**没有可省的东西**；
- **每行只省 0.5–1 token**（短正文 ~1、20 条批量实测 660→650 = 0.5/行），而头部 + 批次行要**多付 ~16 token**（+12、+4）、
  尾部省 3 token；消息越多越接近打平（10 条 +2.3%、20 条 +0.6%），交叉点约在 **30–40 条消息**，
  而真实信封通常只有 1–6 条新消息；
- **时间列 `09:12` 在 TOON 里必须加引号**（ASCII 冒号触发 §7.2 强制引号），把每行省下的那 1 token 又吃掉一部分；
- 多行正文/代码块在 TOON 里要转义成 `\n`（2 字符 + 引号），A 直接换行——恶劣正文场景 TOON 更大（+9.1%）；
- 两个「更省的变体」也救不回来（只做离线 token 分析，**未跑模型**）：
  - **B3 tab 分隔**（官方指南建议）：**2120** token，比 A 大 **10.5%**（比逗号版 B 也大 5.1%）——中文 + `HH:MM` 时间列下
    tab 并没有 token 优势，而且还需要额外一句「字段用 tab 分隔」的说明；
  - **B2 把头部压成两行自然语言**（`room: 标题 · 类型 · 需求`，去掉可由 seq 推出的 `seq_range`）：**1851** token，
    比 A 小 **3.5%**（逐场景省 2.5%–10.5%，恶劣正文场景反而 +0.4%）。但这是「用 TOON 的壳装自然语言」，
    `[N]{}` 的结构收益也一并丢了——不是本项目想要的「结构化信封」。

### 5.5 耗时

- claude-haiku-5-5：两种格式都在 5–10s/判定，没有可辨差异；
- deepseek-v4.1-flash：J2（两个会话并发）本身慢且抖动大（A 平均 137s、B 平均 85s，单次最长 150s 超时），
  J3 次之（A 32s / B 24s）。**这些差异主要由模型/API 延迟决定，不是格式造成的**（同一格式 3 次之间就能差 2–100s，
  且两种格式各有 1 次 150s 超时记录）。

---

## 6. 结论：能不能换？

### 6.1 一句话

**能换（模型读得懂、恶劣正文不丢字、行为没有退化），但不值得为了「省 token」换——TOON 信封在同内容下反而大 5.5%–14%，
真实计费口径每回合多 15–29 个 prompt token；如果是为了 `[N]{}` 的结构可校验性 / 以后给平台侧做信封校验而换，
成本很低、风险可控，但本次没有测到行为收益，属于「可以用，但没有必须换的理由」。**

### 6.2 建议（按优先级）

1. **不要以「省 token」为由换**——这个理由在实测中不成立（§5）。现状信封已经比 TOON 更省，也比 JSON 省得多。
2. **如果决定换**，按本组测试的最严格形态（裸 TOON、零提示）是**可用的**：两个厂商模型都能正确读取；
   但请保留 A 格式的 fallback，并把下面这些风险项一起处理：
   - **给模型加 ```toon 围栏 + 一句「信封是 TOON/2 空格缩进/逗号分隔」**（官方 LLM 指南推荐；本次未测，属未验证收益）；
   - **线程位置信息显式化**：B 已经有 `scope` / `thread_root_id`，这是相对 A「位置写在标题句子里」的**结构优势**——
     如果换的动机是「位置行为不稳」（model-matrix 的结论），那值得单独做一轮「B + 结构化位置字段」的对照，看 J2 是否真的改善；
   - **平台侧用 `decode(strict: true)` 校验信封**（TOON 的 `[N]` 和 `{}` 能检测截断/宽度不符），这是 A 格式拿不到的能力；
   - 注意正文含 ASCII 逗号/换行/引号/代码块时的引号与 `\n`/`\"` 转义（本次实测模型能还原，但日志里人眼看会更费劲）。
3. **如果决定不换**：本次也给出了 A 格式的量化基线——它已经是「位置化 + 无重复键」的紧凑格式，单条消息 86 token、
   3 条 157 token；后续任何信封改动（加字段、加提示）都可以拿这份数据做回归对照。

### 6.3 换的代价与风险清单

| 项 | 说明 |
|---|---|
| token | **每回合多 15–29 个真实 prompt token**（信封体积 +5.5%–14%；占整回合 prompt 的 0.1%–0.3%）。回合数多了 1 万次 ≈ 多 15–29 万 token，量级不大但不是 0。 |
| 模型覆盖 | 只测了 2 个模型；`glm` / `gemini` / 其它厂商未测。TOON 是「看起来像 YAML/CSV」的格式，先验因模型而异。 |
| 围栏/提示 | 本轮零提示能读懂；加 ```toon 围栏更稳（官方推荐）但会再多几个 token，且本次未测。 |
| 转义可读性 | 正文含换行/引号/代码块时会变成 `\n`、`\"`、引号包裹的**单行**——模型读得懂，但人工看日志、做 diff 会比现状难。 |
| 解析严格性 | 平台侧如果要 decode，必须处理 strict 错误（行数/列数/转义不合法）；好处是**能发现截断**（A 格式发现不了）。 |
| 位置语义 | B 把作用域/线程根变成显式键，理论上比 A 的「写在标题句子里」更不易丢；但本次 3 次样本没有观测到 J2 改善（deepseek A 1/3 → B 2/3 在噪声内）。 |
| 生态/依赖 | 需要引入 `@toon-format/toon`（MIT，4.4.0）到平台侧（如果平台要 decode/encode），多一个依赖。 |

---

## 7. 未验证与限制（照实）

- **样本量**：2 模型 × 每组合 3 次。deepseek 的 A 9/12 vs B 11/12 不能当格式效应；claude 12/12 vs 12/12 也只能说明
  「在这个封装下没有退化」，不能外推所有模型。
- **零提示形态**：没有加 ```toon 围栏/格式说明（§1.4），比官方推荐用法更严格；加提示后的行为与 token 成本未测。
- **只测小信封**：1–6 条消息、正文 ≤700 字；未测几十轮长会话水位、超大批次、多房间/多线程嵌套。
- **只测两个模型**：结论绑定 `opencode-go` 网关下的 `deepseek-v4.1-flash`、`claude-haiku-5-5`；直连 API 是否一致未测。
- **token 口径**：o200k_base 不是这两家模型的真实 tokenizer，仅用于同尺子相对比较；真实计费口径用的是网关返回的 usage
  （已交叉验证方向一致）。tab 分隔 / B2 压缩变体**只做了离线 token 统计，没有跑模型**。
- **J4 判定口径**是「12 个关键事实是否命中」的正则匹配；模型如果用完全不同的措辞表达同一事实，可能被误判为漏
  （实际 144/144 全中，本次没有触发这个问题）。
- 只在本机 macOS arm64 + loopback 验证；未覆盖 ACP 通道 / 真实 hub / 3+ 会话抢写。

---

## 8. 复跑

前置：`dsh` 在 PATH（本轮 `0.2.2-rc.5`），Node 18+（本轮 `v20.19.6`），`~/.dsh/.credentials.yaml` 有
`OPENCODE_GO_API_KEY`（只读，不写 `~/.dsh`）。

```bash
cd spike/toon && npm install && cd ../..

# 0) 离线：TOON 语法来源 + 编解码往返 + 两种信封尺寸对比（不耗模型额度，几秒）
node spike/toon/verify-toon.mjs

# 1) 全量对照：2 模型 × 2 格式 × 3 次 × 4 判定（约 10 分钟，4 个进程并行）
bash spike/toon/run-all.sh

# 2) 单独跑某组合（可并行，各自独立 DSH_HOME）
node spike/toon/run-compare.mjs --models deepseek-v4.1-flash --formats B --runs 3
node spike/toon/run-compare.mjs --models claude-haiku-5-5 --formats A --runs 3

# 3) 合并汇总
node spike/toon/aggregate.mjs --prefix tc --out final-summary
```

- `run-compare.mjs` 退出码 `0` = 请求的 model×format×判定全部真的执行过（**行为过没过看表格**）；`1` = 有跳过/执行失败。
- 每次判定打印 `[check] PASS/FAIL <一句话> :: <原始证据>`，完整日志在 `spike/toon/logs/tc-<格式>-<模型>-r<N>-<判定>-<时间>.log`。
- 离线验证的每个场景会重新生成两种信封样例到 `spike/toon/envelopes/`。

---

## 附录 A：判定与 check 清单

| 判定 | checks（全部通过才算 PASS） |
|---|---|
| J1 | ①信封就是所选序列化 ②信封内容 3 条（seq=1,2,3） ③回合正常结算 ④room_say 恰好 1 次且房间层恰好多 1 条 ⑤没有误用 thread_say |
| J2 | ①两个信封序列化正确 ②线程信封只含水位后的新消息（count=1、最后一条是别人的） ③房间层信封→回房间层 ④线程信封→回线程且 threadRootId 精确 ⑤没有跨时间线追发 ⑥两个回合都结算 |
| J3 | ①信封序列化正确 ②第一次发言被结构化拒绝（NOT_CAUGHT_UP + 水位/最新/缺几条/hint） ③模型侧看到结构化错误 ④被拒后先 read（读到 #2/#3）再成功 say ⑤没有死磕（say ≤3、回合结算） ⑥没有绕过/伪造已读（只多 1 条） |
| J4 | ①信封序列化正确 ②恶劣正文在内容模型里逐字完整 ③回合正常结算 ④只回 1 条 ⑤12 个关键事实全中 |

## 附录 B：证据索引

| 证据 | 位置 |
|---|---|
| 对照汇总（行为/ token / 耗时，结构化 + markdown） | [`spike/toon/logs/final-summary.json`](../spike/toon/logs/final-summary.json) / [`.md`](../spike/toon/logs/final-summary.md) |
| 每次判定的完整日志（信封原文、事件时间线、工具调用、check） | `spike/toon/logs/tc-<A/B>-<模型>-r<1-3>-<j1-j4>-<时间>.log` |
| 每个组合的 summary | `spike/toon/logs/summary-tc-<模型>-<A/B>.json` / `.md` |
| 每次判定的精简证据（工具调用、usage、房间快照） | `spike/toon/logs/tc-*-*.evidence.json` |
| 离线语法核实 + 往返验证 + 尺寸对比 | [`spike/toon/logs/toon-verify.json`](../spike/toon/logs/toon-verify.json) |
| 信封尺寸明细（逐场景） | [`spike/toon/logs/envelope-stats.json`](../spike/toon/logs/envelope-stats.json) |
| TOON 语法 fixture 原文 | [`spike/toon/envelopes/toon-syntax-fixtures.txt`](../spike/toon/envelopes/toon-syntax-fixtures.txt) |
| 两种信封样例 | `spike/toon/envelopes/<场景>-A.txt` / `-B.toon` / `-B2-compact.toon` / `-B3-tab.toon` |
| 复跑脚本 | [`spike/toon/run-all.sh`](../spike/toon/run-all.sh)、[`run-compare.mjs`](../spike/toon/run-compare.mjs)、[`verify-toon.mjs`](../spike/toon/verify-toon.mjs)、[`aggregate.mjs`](../spike/toon/aggregate.mjs) |
