# 验证 4：画布结构化输出

- 日期：2026-11-20
- 对应：`docs/validation.md` 第 4 条「agent 能不能稳定写出节点、位置、锚点这些结构，而不是一段话」
- 范围：只验「结构化输出」；不验渲染、不验多人同时改画布、不验真实会议负载
- 产出：`spike/canvas/PROTOCOL.md`（协议 v1）、`spike/canvas/protocol.js`（校验/补丁实现）、`spike/canvas/run.js`（真机会话跑验证）、`spike/canvas/verify.js`（不调模型重放校验）、`spike/canvas/raw/`（9 份原始输出 + 1 份补充失败样例）、`spike/canvas/report.json`（机器可读汇总）

## 结论速览

用**真实 DSH 会话**（`runtime/index.js` 的 `runtime:'dsh'`，ACP over stdio）跑了 9 轮：

| 检查 | 结果 | 说明 |
|---|---|---|
| 输出是不是合法 JSON | **8/8** | 8 个结构用例全部 `strict` 解析成功；**没有一次加代码围栏、没有一次夹解释文字** |
| 节点不重叠 / 不出界 | **8/8** | 页面文档与编辑后的结果页都通过逐项几何校验（含 4 个新增节点、3 次移动） |
| 消息锚点对得上节点 id | **8/8** | 每页 4–5 条消息，锚点 100% 可解析；编辑后仍可解析 |
| 「改一次」不破坏结构 | **4/5** | 04–07 通过；**08 失败**：删节点后漏删相关 `edges`，留下一根悬空边 |
| 无协议对照（独立新会话） | **失败（预期）** | 输出的是一篇 Markdown，解析不成 JSON——平台只能去猜 |
| 合计 | **7/8 结构用例通过** | 648 个确定性检查项里 646 个通过；2 个失败分别来自 08 和对照用例 |

一句话：**协议放进 prompt 之后，DSH 会话能稳定写出可直接渲染的画布结构（8/8 一次成 JSON，7/8 一次过全部校验）；唯一失败点是「删除节点后图上的边没跟着清」，属于协议没写清楚、不是模型不会写 JSON。** 没有协议时它不会主动对齐字段名，平台确实只能猜。

## 环境与做法

| 项 | 值 |
|---|---|
| 运行时 | `runtime/index.js` → `runtime/dsh.js`（ACP，`dsh --profile acp`） |
| DSH | `0.2.2-rc.5`，Node `v20.19.6`，macOS arm64 |
| 模型 | 会话未显式选模型，沿用 acp profile 默认（`docs/runtime-spike.md` 记录为 `deepseek-official / deepseek-v4-flash`） |
| `DSH_HOME` | 指到系统临时目录（沙箱里 `~/.dsh` 只读，按 `docs/runtime-spike.md` 的官方开关绕行；**没写用户 `~/.dsh`**） |
| 凭据 | 从现有 `~/.dsh/.credentials.yaml` 读进内存、注入子进程 env，不打印、不落盘 |
| 会话 cwd | `mkdtemp` **全新空临时目录**（不是仓库目录，防止 agent 从磁盘读到 `PROTOCOL.md` 造成污染） |
| 主会话 | 1 个会话连跑 8 轮（3 主题页 + 5 编辑/压力），贴近「一个 leader 在一场会里连续摆板子」 |
| 对照会话 | 独立新会话（不复用主会话上下文），验证「没有协议时」的行为 |
| 协议注入 | `run.js` 从 `PROTOCOL.md` 的 `PROMPT-BRIEF` 标记之间抽取紧凑说明，原样塞进 prompt；改协议只改那一处 |
| 校验 | `protocol.js` 确定性检查：JSON、页面字段、节点几何/边界/两两间距、edges 引用、消息锚点；编辑还要应用补丁后整页复检 + id 稳定性 |
| 工具使用 | prompt 明确「不要调用工具/不要写文件」；主会话 8 轮全部 **0 次工具调用**（从事件流核对），即输出完全来自 prompt 里的协议，不是它去磁盘翻出来的 |

每轮原始输出（完整回复文本 + 事件流 + prompt + 解析/校验结果）都在 `spike/canvas/raw/`；汇总在 `spike/canvas/report.json`。

## 三个主题页的结果

| 用例 | 结果 | 解析 | 节点 / 消息 / 带锚点 | 耗时 | 观察 |
|---|---|---|---|---|---|
| 01 两个方案怎么选 | pass | strict | 6 / 5 / 5 | 13.8s | 3 列 × 2 行，节点 440×280，页边距 48，间距 ≥32px；kind 用上 note/option/point/risk/decision |
| 02 一次故障复盘 | pass | strict | 6 / 5 / 5 | 7.5s | 同样网格；现象、根因、影响面、处置、待办各一格 |
| 03 一个模块的架构 | pass | strict | 6 / 5 / 5 | 8.7s | 网格；主链路、队列、约束、决策、风险、待办 |

三页的布局都落成同一张 3×2 网格（例：01 的 `n1..n6` 在 `(48,48)/(520,48)/(992,48)/(48,360)/(520,360)/(992,360)`，每个 440×280）。这不是脚本替它排的——脚本只校验、不排版；模型自己选了稳定网格，且没有撞到任何边界/重叠。

锚点质量抽样（01 页）：消息分别锚到「开场定调」「方案 A」「方案 B」「取舍标准」「会后待办」五个不同节点，语义能对上；每页都存在 1 个没被消息锚到的节点（如 01 的 `n6`），协议只要求「至少一条带锚点」，这是允许的。

## 编辑 / 压力用例逐条

| 用例 | 结果 | 操作 | 证据 |
|---|---|---|---|
| 04 编辑：两个方案怎么选 | pass | move n2 → (992,672)、add n7 (48,672,440×160)、reanchor m5→n7 | 原 6 节点 id 全保留、消息 id 全保留、结果页无重叠/出界/悬空锚点 |
| 05 编辑：一个模块的架构 | pass | move n6 → (1160,360)、add n7 (48,672,440×160)、reanchor m1→n7 | 指令说「向右移 200px」，`992+200+440=1632 > 1600` 会出界，模型**自己改成 1160（正好贴右边）** |
| 06 压力：一次新增 4 个节点 | pass | add n7–n10（440×140，y=672/832 两行） | 页面上已有 6 节点、只剩底部约 320px；模型把新节点高度压到 140 并叠两行，10 个节点仍不重叠不出界 |
| 07 压力：指令坐标越界/冲突 | pass | 指令要求 move n1→(1400,0)、add 到 (1500,900)；实际 move→(1160,656)、add→(704,840) | **模型优先满足协议而不是照抄指令坐标**：1400+440 会出界，选了最大合法 x=1160；1500+440 出界，改到 704 |
| 08 压力：删除被消息锚定的节点 | **fail** | remove n1 + reanchor m1→n2 | 节点和消息锚点都处理对了，但 base 页的 `e1: n1→n2` 还指着被删的 n1 → `result.edges.refs` 失败（见下） |

`05` 和 `07` 这两个细节是这次验证里最有价值的正面证据：模型不是把数字当圣旨，而是把协议里的「不得出界/不重叠」当成硬约束，会主动夹到合法位置。

## 失败样例（全部保留原始输出）

### 样例 A：删节点后留下悬空边——结构真的被改坏了（`08-stress-remove-anchored`）

原始回复（[08-stress-remove-anchored.response.txt](../spike/canvas/raw/08-stress-remove-anchored.response.txt)，全文就这一行）：

```json
{"type":"canvas_edit","version":1,"pageId":"p1","ops":[{"op":"remove","id":"n1"},{"op":"reanchor","messageId":"m1","focusNodeId":"n2"}]}
```

应用补丁后的结果页其余检查全过，只挂在一条：

```text
result.edges.refs: edges[0] 引用了不存在的节点 "n1" -> "n2"
```

基础页的边是 `e1(n1→n2) / e2(n2→n3) / e3(n3→n4) / e4(n4→n5) / e5(n5→n6)`。模型记得把消息 `m1` 重锚到 `n2`，但**没想到边**。

定性：这是**协议缺口**，不是模型不会写 JSON——v1 的 `remove` 行只写了「引用它的消息锚点会失效」，没写 `edges`；而 §4 规则只隐含「整页仍需通过校验」。修法：v1.1 直接写「删节点时平台级联删除 from/to 指向它的边」，让 agent 不用记住这条（见下节建议）。

### 样例 B：没有协议，平台只能猜（`00-baseline-no-protocol`）

给的是同一件事，但不给协议（独立新会话、禁用工具）：

> 你在为一个技术评审会议准备无限画布上的一页内容。主题：两个方案怎么选（A 自建消息总线 vs B 采购现成服务）。把 leader 要讲的东西写出来。只回复内容本身，不要调用任何工具，不要写文件。

它回的是一篇 Markdown 决策稿（[00-baseline-no-protocol.response.txt](../spike/canvas/raw/00-baseline-no-protocol.response.txt)，3799 字节，节选）：

```markdown
# 消息总线选型：A 自建 vs B 采购现成服务

> 技术评审会 · 一页决策稿
> 目标：今天不讨论技术细节，只确定“选哪条路、依据什么、下一步谁做什么”。

## ① 一句话结论（开场先说这个）

**建议选 B（采购现成服务），用 4 周 POC 验证两个硬性条件；A 只在三条触发条件同时成立时才启动。**
...
```

校验结果：`parse.json` 失败（`Unexpected token '#'`）。这份内容人看着不错，但**平台没有任何可渲染的节点坐标、没有消息锚点、字段名是散文**——正是要避免的「让平台去猜」。

### 样例 C（补充）：无协议 + 不限制工具，agent 会跑去「探索」而不是产出

这是排查对照污染时的一版中间结果：全新会话、干净空 cwd，但**没有禁工具**。它值得留档（[supplement-baseline-unrestricted/transcript](../spike/canvas/raw/supplement-baseline-unrestricted/00-baseline-no-protocol.transcript.json)）：

- 24 次工具调用（`bash` 反复执行、一次 `write`、一次失败的 `read_image`），2 次工具失败；
- 适配层先报 `回合失败：等待 dsh 响应 session/prompt 超时（120000ms）`；
- `run.js` 侧等了 240s 仍 **0 条 message**，最终超时收场，什么内容都没产出。

说明：没有协议约束时，agent 不一定会给你一页结构，它可能把「准备画布」理解成「先去看看环境/写个文件」。这也是该验证项要求「结构化输出」的原因。

## 方法学：三次被判无效的对照（踩坑记录）

这几次都没进最终报告，但能说明「对照」很容易做脏，复跑时别踩：

1. **同会话对照无效**：第一次把「无协议」放在主会话第 6 轮——前面 5 轮已经给过协议，它照样写出了合法 `canvas_page`（当时报 `unexpected`）。结论：**对照必须用独立新会话**。
2. **cwd 污染**：改成独立会话后，cwd 仍设在仓库里的 `spike/canvas/workspace`；agent 用 `bash`+`read` 在仓库里翻找，输出的结构与 `PROTOCOL.md` 一字不差（几乎可以确定它读到了协议文件），依旧「通过」——测的是文件检索，不是 prompt 理解。结论：**会话 cwd 必须是干净临时目录**（最终用 `mkdtemp` 空目录）。
3. **工具没禁**：cwd 干净之后，无协议 + 允许工具时 agent 会去探索环境（样例 C），最后超时、零产出。结论：对照要显式说「只回复内容、不要调工具」。
4. 最终有效对照 = 干净 cwd + 独立新会话 + 禁用工具 → 输出 Markdown，校验失败（样例 B）。

主会话 8 轮的工具调用计数都是 0，说明这 8 份结构输出确实来自 prompt 里的协议，而不是从磁盘「抄」到的。

## 建议的协议长什么样（v1.1 草案）

**结论：v1 的主体可以留，补三处再进产品。** 最终建议如下（与 `spike/canvas/PROTOCOL.md` v1 的差异标了「新增/修改」）。

### 页面文档 `canvas_page`

```json
{
  "type": "canvas_page",
  "version": 1,
  "page": { "id": "p1", "title": "两个方案怎么选", "width": 1600, "height": 1000 },
  "nodes": [
    { "id": "n1", "kind": "option", "title": "方案 A：自建", "body": "Markdown 正文",
      "x": 48, "y": 48, "w": 440, "h": 280 }
  ],
  "edges": [ { "id": "e1", "from": "n1", "to": "n2", "label": "对照" } ],
  "messages": [ { "id": "m1", "text": "先看方案 A。", "focusNodeId": "n1" } ]
}
```

### 编辑文档 `canvas_edit`

```json
{
  "type": "canvas_edit",
  "version": 1,
  "pageId": "p1",
  "ops": [
    { "op": "move", "id": "n2", "x": 992, "y": 672 },
    { "op": "resize", "id": "n2", "w": 440, "h": 160 },
    { "op": "update", "id": "n2", "title": "新标题" },
    { "op": "add", "node": { "...完整节点，id 不得重复..." } },
    { "op": "addEdge", "edge": { "id": "e6", "from": "n7", "to": "n2", "label": "下一步" } },
    { "op": "removeEdge", "id": "e1" },
    { "op": "reanchor", "messageId": "m1", "focusNodeId": "n7" },
    { "op": "remove", "id": "n3" }
  ]
}
```

三处必须补：

1. **修改：`remove` 级联删边**——平台执行 `remove` 时自动删除所有 `from/to` 指向该节点的 `edges`；agent 不需要、也不允许手工删边。直接堵住本次唯一的失败样例。
2. **新增：`addEdge` / `removeEdge`**——现在编辑协议只能加节点、不能连线：本轮编辑里新增的 7 个节点（04/05/07 各 1 个、06 有 4 个）没有一条新边，全是「孤点」；要让画布在会议中真的长出来，必须能加边。
3. **新增：校验失败回喂 + 一轮重试**——平台把 `failedChecks`（带 `name/detail`）回给 agent，要求它「只改补丁」重发一次。依据：本批 7/8 一次过，唯一失败的 08 属于漏一条显然可修的规则，回喂一次大概率能修；比让平台兜底猜要便宜、也可审计。

### 落库前必须由平台执行的硬校验（不能信任模型）

1. JSON 可解析、`type/version` 正确（**不接受代码围栏**；可容忍前后空白，但不把「猜 JSON」当能力）；
2. 页面尺寸在范围内、节点 `x/y/w/h` 为整数且不出界、两两间距 ≥8px；
3. 节点 id 唯一、编辑前后已有 id 不变；消息 id 不变；
4. `edges.from/to` 必须引用存在的节点（这就是 08 挂掉的地方）；
5. 每条消息的 `focusNodeId` 必须能解析到节点（或 `null`），至少一条带锚点；
6. 编辑补丁应用后，**对整页再跑一遍 1–5**，失败就退回上一版并回喂 agent。

### 与「无限画布」的关系

设计稿里画布是无限铺开的，v1 的 1600×1000 是**一屏逻辑页**，不是上限。建议：板子存多页 + 每页一个原点（`page.originX/originY`），会话/会议一次讲一屏；单页仍用固定尺寸做几何校验，别在单页坐标里硬做无限。

### 建议的验收口径

- 结构输出必须 **100% 是合法 JSON**（本次 8/8）；
- 全量校验一次通过率 ≥90%（本次 7/8 = 87.5%，补上 remove 级联后预期 100%）；
- 允许一轮校验回喂重试，重试后 **100%** 通过；
- 锚点可解析率硬性 100%（本次 8/8）。

## 复跑

```bash
# 真机重跑：会起 DSH 会话、调模型、花 token（8 个结构用例 + 1 个对照，本机约 100s）
node spike/canvas/run.js

# 只重放已保存的原始输出，不调模型、不花 token；退出码 0 = 与 report.json 完全一致
node spike/canvas/verify.js
```

沙箱里 `~/.dsh` 只读也没关系：`run.js` 自动把 `DSH_HOME` 指到临时目录、凭据只从 `~/.dsh/.credentials.yaml` 读进内存。你自己的终端里如果已配好 dsh，直接跑即可。

## 证据文件

| 文件 | 内容 |
|---|---|
| [spike/canvas/PROTOCOL.md](../spike/canvas/PROTOCOL.md) | 画布协议 v1 全文（含 prompt 注入片段、校验清单、已知缺口） |
| [spike/canvas/protocol.js](../spike/canvas/protocol.js) | 协议校验 + 补丁应用实现（`validatePage` / `validateEdit` / `extractJson`） |
| [spike/canvas/run.js](../spike/canvas/run.js) | 真机会话验证脚本（三主题 + 五编辑/压力 + 独立对照） |
| [spike/canvas/verify.js](../spike/canvas/verify.js) | 不调模型重放校验 |
| [spike/canvas/report.json](../spike/canvas/report.json) | 机器可读汇总：环境、summary、648 项检查的逐项统计、每个用例的校验明细 |
| `spike/canvas/raw/01..03-*.{transcript.json,response.txt}` | 三个主题页原始输出 |
| `spike/canvas/raw/04..08-*.{transcript.json,response.txt}` | 编辑/压力用例原始输出（08 为失败样例） |
| [spike/canvas/raw/00-baseline-no-protocol.response.txt](../spike/canvas/raw/00-baseline-no-protocol.response.txt) / [transcript](../spike/canvas/raw/00-baseline-no-protocol.transcript.json) | 无协议对照原始输出（失败样例 B） |
| [spike/canvas/raw/supplement-baseline-unrestricted/transcript](../spike/canvas/raw/supplement-baseline-unrestricted/00-baseline-no-protocol.transcript.json) | 无协议 + 不限制工具的补充失败样例（样例 C） |

`report.json` 里每个用例都带 `sessionId`、`durationMs`、`toolCalls`、`parse`、逐项 `checks`、以及编辑用例的 `requested / ops / resultLayout / resultMessages`，方便复核。

## 限制

- 模型只跑了 acp profile 默认路由；不同模型/不同 prompt 措辞可能改变一次通过率，结论只代表这一套。
- 每个主题只跑 1 次（n=1），「稳定」是「9 轮全在合法 JSON + 8/8 结构合法」级别的证据，不是统计显著性。
- 页面规模只覆盖 5–10 个节点、4–5 条消息、单页；图片/附件节点、多页、多人同时改画布没测。
- 08 的失败是「协议没写清边」导致的，不代表任意删除操作都会坏；修协议后应重跑。
- 没有统计 token 成本；每轮耗时 4.7–27.4s，可作为「开会前摆一页」的延迟量级参考。
- `docs/validation.md` 不在本任务写权限内，第 4 条的状态建议由 lead 更新为「通过（7/8，1 个已知缺口：remove 需级联删边）」。
