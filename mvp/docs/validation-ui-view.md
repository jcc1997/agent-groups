# 验证：boss在 `dsh web` 里跟 leader 聊天，肉眼看到的对话长什么样

- 日期：2026-11-24
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`、Node `v20.19.6`、Headless Chrome（CDP `--remote-debugging-pipe`）
- 范围：只验「boss打开 leader 的 dsh web，看到什么样」这个现象与可区分性；不实现生产代码、不改 DSH 前端/安装目录、不改 `driver/`、`hub/`
- 产出：`spike/ui-view/`（`run-view.mjs` + `cdp.mjs` + **16 张截图** + DOM/接口证据）+ 本文
- 未改动：用户 `~/.dsh`（只读 `.credentials.yaml` 取模型 key）、用户正在跑的 3080、DSH 安装目录
- 关联：[`validation-webchat.md`](validation-webchat.md)（Host 同进程开 web、token/cookie、`/api/session/*`）、
  [`spike/ui-view/README.md`](../spike/ui-view/README.md)（复跑）、[`spike/webchat/`](../spike/webchat/)（web 通道 39/39 验证）

## 0. 结论速览

### 能（本轮实测，8/8 断言通过）

| # | 结论 | 证据 |
|---|---|---|
| 1 | **boss自己打的字和 leader 的回复一眼能分开**：boss消息是右对齐浅蓝气泡（`#EDF3FE`、圆角 20px、14px、带时间+复制按钮）；leader 回复是左对齐 markdown 正文，上方一条灰色「已完成，用时 X 秒」 | `screenshots/08b-boss-question-and-leader-reply-clip.png`；A8 |
| 2 | **平台 steer 进去的内容不会冒充boss，也不会显示成普通用户消息**：DSH 按 `user/message.source.kind` 分类，凡 `source.kind !== 'user'` 一律渲染成「**上下文注入**」行；driver 插件投递时写的是 `source:{kind:'ag-hub'}` | `dom/ui-context-row-expanded.html`、`dom/ui-api-events.json`、`screenshots/05b-context-row-clip.png`；A6/A8 |
| 3 | **回合中投递的房间信封默认几乎不可见**：它是「上下文注入 · ag-hub」折叠行，且外面还套着「已完成，用时 X 秒」和「已调用工具」两层折叠 —— 默认 3 层全关，界面上完全看不到；要读全文需要点 3 次 | `dom/ui-default-state.json`（3 个 `hidden="until-found"` 祖先）、`screenshots/03b-turn2-default-envelope-hidden-clip.png` |
| 4 | **平台在 agent 空闲时投的内容（追平系统提示 / followup 信封）显示成一条灰色「收到执行请求」条**：标题和时刻默认可见，点一下展开「这条通知触发了本轮回复。」+ 原文 | `screenshots/04b-system-wake-trigger-expanded-clip.png`、`07b-platform-followup-trigger-expanded-clip.png`；A5 |
| 5 | **系统提示长什么样**：与 4 同款灰条；展开后正文就是平台投的原文（`【系统提示·追平】你在房间…`），带「这条通知触发了本轮回复。」说明；被 DSH 明确标注为「通知触发了本轮回复」，不会误读成boss发言 | 同上；`dom/ui-turn-trigger-expanded.html` |
| 6 | **boss想看平台到底塞了什么，有一个零改动的入口：左上「轨迹」页签**，平台注入全部以「上下文」行完整可见，和「用户」「助手」「工具」分开 | `screenshots/09-trajectory-tab.png`、`dom/ui-trajectory-text.txt` |
| 7 | **会话本身正常**：插件创建的会话出现在 web 会话列表（标题自动生成「boss询问今日进展」），点进去就是上述对话；平台注入不会打断/重启回合 | `dom/ui-capture-report.json`、`dom/ui-api-events.json` |

> **一句话回答：能区分，而且平台内容不会伪装成boss说话；但boss默认"看不见"平台塞的东西 ——**
> boss自己打的字 = 右对齐浅蓝气泡，leader 回复 = 左对齐 markdown，平台 steer 进去的房间信封 = 灰色的
> 「上下文注入 · ag-hub」折叠行（回合中投递时藏在「已完成」过程里，默认三层折叠、要 3 次点击才看得到全文），
> 平台在空闲时投的系统提示 = 灰色的「收到执行请求」条（点 1 次看全文）。
> 所以对话**不会显得混乱**（平台内容不抢戏、不冒充人），但**可发现性差**：boss不展开就不知道平台给 leader 喂了什么。

### 不能 / 限制（本轮实测到的）

| # | 不能 / 限制 | 证据与性质 |
|---|---|---|
| 1 | **回合中被平台 steer 的房间信封默认不可见**，且要 3 次点击才读到全文：展开「已完成，用时 X 秒」→ 展开「已调用工具」→ 展开「上下文注入 · ag-hub」 | 默认状态 DOM：`ag-msg-1` 带 3 个 `hidden="until-found"` 祖先（`dom/ui-default-state.json`）；`screenshots/03b` → `05b` → `06b` |
| 2 | **展开后也不是"聊天消息"的样子**：11px 等宽字体的灰色代码块，最大高度只有 **141px**（超出要在框内滚动），长信封读起来像日志 | `dom/ui-style-evidence.json`（`envelopeBody.fontSize=11px`、`fontFamily=SF Mono…`）；DSH 源码 `ContextInjectionRow.module.css` 的 `max-height:141px` |
| 3 | **行的标签是原始 `source.kind`：`ag-hub`**，不是「房间消息」。boss看到「上下文注入 · ag-hub」这种词并不好懂；不改前端无法把它换成中文名 | `screenshots/05b`；DSH 源码 `event-projection.ts` 的 `contextProducer()`：未知 producer 直接用 durable kind 当标签 |
| 4 | **平台内容无法以「聊天气泡」形式出现**，除非把 `source.kind` 写成 `'user'` —— 但那样它会和boss自己的发言**完全同款**（右对齐气泡），反而制造混淆。当前做法（`ag-hub`）是对的，别改（见 §5） | 见 §5 的 DSH 源码分类逻辑 |
| 5 | 空闲时投递的「收到执行请求」条**标题信息量低**：只写"收到执行请求"+时间，不写是谁/为什么；boss要点开才知道是房间消息还是追平提示 | `screenshots/01-first-screen-default.png`（两条灰条）、`04b` |

### 未验证

1. **真人鼠标/键盘**：本轮截图用真 headless Chrome + CDP 真实鼠标事件点击（不是假渲染），但「boss在输入框打字」仍用与浏览器相同的 `POST /api/session/prompt` 通道模拟。
2. **规模与长跑**：4 个真实模型回合、单会话、单 leader；没测几十轮后的折叠/惰性加载、多 leader、长时间挂机。
3. **DSH 前端版本漂移**：分类与样式属前端内部实现（`@deepseek-ai/dsh-client-ui-chat`），不是稳定契约；升级 DSH 后要复跑本 spike（截图 + 断言会兜底）。
4. **平台消息与boss消息真正相邻/交错的最坏情况**：本轮已覆盖"boss消息 → 平台信封 → leader 回复"同回合交错，但没覆盖"平台消息恰好在boss发送的同一秒插入"等极端时序。

---

## 1. 验证题与判断依据（DSH 前端怎么分类）

平台侧事实（来自 `driver/plugin/index.js`）：hub 的 `deliver` 帧被插件转成一条 **role=user** 的消息注入 agent：

```js
const message = { id: `ag-msg-${…}`, role: 'user', content: [{ type: 'text', text }], source: { kind: 'ag-hub' } }
runtime.agent[mode](message)   // mode = 'steer' | 'followup'
```

DSH web 前端（`@deepseek-ai/dsh-client-ui-chat/src/client/conversation-nodes/message.ts`）对 `user/message` 事件的分支是决定性的：

| 事件条件 | UI 归类 | 渲染组件 |
|---|---|---|
| `source.kind === 'user'` 且未被运行中回合 claim | `user` | 右对齐用户气泡（`MessageItem.tsx`） |
| `source.kind === 'user'` 且被运行中回合 claim（网页侧 steer） | `steering` | 同样右对齐气泡，视觉不可区分 |
| **`source.kind !== 'user'`**（`ag-hub` / `runtime-context` / `working-directory` …） | `context`（「上下文注入」） | 左侧灰色 disclosure 行（`ContextInjectionRow.tsx`） |
| 同上，且该消息**唤醒了一个新回合**（next-turn claim / idle steer） | `turn-trigger`（「收到执行请求」） | 灰色圆角条（`TurnTriggerNodeView.tsx`） |

即：**平台内容之所以"像系统消息"，不是我们做了定制，而是 DSH 把一切非 `source.kind='user'` 的消息都当成注入上下文。**
`source.kind='ag-hub'` 这个标签也直接显示在行头（未知 producer 用 durable kind 当 label，见 `event-projection.ts`）。

> 这同时说明另一种可能性及其风险：如果平台把 `source.kind` 改成 `'user'`，内容会渲染成和boss一样的右对齐气泡（跑在回合中时是 `steering` 气泡）——**看起来就像boss自己说的话**。当前实现没有这么做，这是对的。

本轮 dsh web 里实际观察到的 flow 类型统计（boss打开会话、什么都没点）：

```
{"user":2, "assistant-step":16, "tool-call":10, "context":4, "turn-process":4, "turn-trigger":2, "turn-tail":4}
```

其中 `context:4` = 2 条 DSH 自身 runtime-context + 1 条 working-directory + **1 条我们的房间信封**；`turn-trigger:2` = 我们的**系统提示** + **followup 信封**。

## 2. 环境与做法

### 2.1 起 Host（与boss实际场景一致）

- `driver/launch.mjs` 的 `--web` 路径：同一进程 = 平台 Host + `dsh web`（profile `ag-web` = shipped `web` 模板 + `driver/plugin`），绑定 `127.0.0.1:<随机端口>`（本轮 51131，**不是**用户 3080）。
- 独立 `DSH_HOME=/tmp/agui-*/dsh-home`；模型回合走 `opencode-go/deepseek-v4.1-flash`（key 只读自 `~/.dsh/.credentials.yaml`，只进子进程 env）。
- 假 hub（`driver/test/fake-hub.mjs`，真 unix socket / 真协议）代替平台 hub：插件 hello→ready→创建会话，会话出现在 web 的 `session/list`。
- token→cookie：`GET /?token=…` → 303 + cookie；headless Chrome 带着它打开页面（与boss点平台发的链接同一路径）。

### 2.2 造四类内容（都走真实通道）

| # | 内容 | 通道 | 具体做法 |
|---|---|---|---|
| 1 | **boss在网页上打字** | web `POST /api/session/prompt` | 自然提问一条；另发一条「把 1–90 数出来」的长任务，给中途 steer 留时间 |
| 2 | **平台「房间消息信封」** | hub → driver `deliver` 帧（真协议），文本用 `hub/connector.js` 的 **真函数 `renderEnvelope()`** 渲染 | 回合进行中投 `mode=steer`（applied=steer）；空闲时再投一条 `mode=followup` |
| 3 | **leader 回复** | 真模型回合 | 与 1/2 交错：boss提问 → leader 回；平台 steer → leader 改口/回应 |
| 4 | **系统提示（追平唤醒）** | 照抄 `hub/server.mjs _wakeCatchUp()` 原文，hub → driver `deliver(mode=steer)` | agent 空闲时投递 → 开启一个新回合（UI 渲染成 turn-trigger） |

插件日志（`plugin.jsonl`）证实投递生效：

```
{"kind":"deliver/applied","mode":"steer","inputId":"in_env_…","messageId":"ag-msg-1-…","textLength":217}
{"kind":"deliver/applied","mode":"steer","inputId":"in_wake_…","messageId":"ag-msg-2-…","textLength":170}
{"kind":"deliver/applied","mode":"followup","inputId":"in_fu_…","messageId":"ag-msg-3-…","textLength":70}
```

接口侧（`session/events`，`dom/ui-api-events.json`）里这 3 条都是 `user/message` + `source.kind='ag-hub'`；
boss自己的 2 条是 `source.kind='user'`（带 `rpcId`）。

### 2.3 截图与证据

- `spike/ui-view/cdp.mjs`：零依赖 CDP 客户端（`--remote-debugging-pipe`），因为仓库无 puppeteer/playwright。
- 截图 1440×1000 视口、2x（PNG 2880×1826），外加对话区裁剪图；证据同时抓 DOM 片段、`data-chat-*` 属性、计算样式、`session/events`。
- 全部断言（A1–A8）在脚本末尾打印：**8/8 PASS**。

| 断言 | 验什么 |
|---|---|
| A1 | 默认状态：界面正文里没有房间信封正文 |
| A2 | 默认状态：界面正文里没有 `ag-hub` 标签（上下文行是折叠的） |
| A3 | 默认状态：界面正文里有「收到执行请求」触发行（空闲投递可见） |
| A4 | 默认状态：boss自己的消息可见 |
| A5 | 点开「收到执行请求」一次后：追平系统提示正文可见 |
| A6 | 展开折叠层后：「上下文注入 · ag-hub」行可见 |
| A7 | 点开 ag-hub 上下文行后：房间信封全文可见（`fontSize=11px`） |
| A8 | boss消息是右对齐气泡，平台内容不是气泡（context 行） |

## 3. boss第一眼看到什么

boss点开链接 → token 换 cookie → 落到 web UI（首次有个「预览版说明」弹窗，点「继续」关掉）→ 侧边栏点开会话：

![boss打开会话的第一屏（默认状态，最新消息在底部）](../spike/ui-view/screenshots/01-first-screen-default.png)

- 右对齐浅蓝气泡 = boss自己打的字（这里是长任务那条）。
- 左对齐大段文字 = leader 回复（markdown 渲染），上方灰色「已完成，用时 X 秒」是这一回合的过程折叠条。
- 中间**灰色圆角条「收到执行请求 12:07」** = 平台在 agent 空闲时投递的内容（系统提示 / followup 信封）触发了新回合。**默认只看得到这一行摘要，看不到正文。**

再看会话顶部（第一轮问答，最"正常聊天"的样子）：

![boss提问 + leader 回复](../spike/ui-view/screenshots/08b-boss-question-and-leader-reply-clip.png)

## 4. 平台内容具体渲染成什么样

### 4.1 回合中 steer 的房间消息信封 →「上下文注入 · ag-hub」（默认看不见）

默认状态下（boss什么都没点），同一个回合区域长这样 —— **平台信封完全不可见**，只有boss的消息和「已完成，用时 X 秒」：

![默认状态：turn2 区域，平台信封不可见](../spike/ui-view/screenshots/03b-turn2-default-envelope-hidden-clip.png)

DOM 证据（`dom/ui-default-state.json`）：这条 `ag-hub` 消息对应的 flow item 自己带 `hidden="until-found"`，外面还有
**2 个** 带 `hidden="until-found"` 的祖先（「已完成」过程体、「已调用工具」工具组体）——**三层折叠全关**。
所以默认 `document.body.innerText` 里搜不到信封正文，也搜不到 `ag-hub`（控件不在屏内渲染正文）。

boss点开「已完成，用时 X 秒」和「已调用工具」之后，会看到一行灰色的折叠行：

![展开过程后：「上下文注入 · ag-hub」折叠行](../spike/ui-view/screenshots/05b-context-row-clip.png)

再点这一行，才看到房间信封全文：

![点开上下文行：房间信封全文（11px 等宽灰色代码块）](../spike/ui-view/screenshots/06b-platform-envelope-expanded-clip.png)

渲染细节（`dom/ui-style-evidence.json` + `dom/ui-context-row-expanded.html`）：

| 属性 | 值 |
|---|---|
| flow 类型 | `data-chat-flow-kind="context"`，`data-chat-node-key="13:input-messageag-msg-1-…"` |
| 行头 | 图标（context-injection）+「上下文注入」+ 分隔点 + 来源标签「**ag-hub**」，13px、`rgb(97,102,107)`、整行 24px、左对齐 |
| 展开体 | `<pre data-context-text>`：**11px/16px 等宽字体**（SF Mono/JetBrains Mono）、`white-space: pre-wrap`、浅灰底、`color: rgb(97,102,107)`、`max-height: 141px; overflow: auto`（DSH `ContextInjectionRow.module.css`） |
| 默认可见性 | 行本身折叠；且外层过程组/工具组也折叠（本会话 3 层 `hidden="until-found"`） |
| 点击成本 | 3 次点击（过程组 → 工具组 → 上下文行） |

### 4.2 空闲时投递的系统提示 / 信封 →「收到执行请求」灰条（1 次点击）

平台在 agent 空闲时投递（追平系统提示、followup 信封）会开启新回合，DSH 把它渲染成 turn-trigger：

![系统提示（追平唤醒）展开后](../spike/ui-view/screenshots/04b-system-wake-trigger-expanded-clip.png)

- 折叠时：一条 0.5px 描边、20px 圆角、`#F9FAFB` 底的灰条，左侧 context-injection 图标 +「**收到执行请求**」+ 时刻 + 展开箭头（`section[data-turn-trigger]`，`header` 按钮 14px，`color: rgb(129,133,140)`）。
- 展开后：先一行 12px 说明「**这条通知触发了本轮回复。**」，再是平台投的原文（本轮是 `【系统提示·追平】你在房间…`），内容区 `max-height: 240px; overflow: auto`、`pre-wrap`。
- 所以**系统提示长这样**：boss能看到"这里有东西触发了 leader 的一轮回复"，点一下就能看到平台原文，且 DSH 用文案把它和"boss说的话"明确区分开。

followup 信封同理（`screenshots/07b-platform-followup-trigger-expanded-clip.png`）：

```
收到执行请求 12:07 ⌃
  这条通知触发了本轮回复。
  [房间 产品验证室 · 工作]
  （补投：boss在房间里又追了一句）
  #44 · 03:20 · boss
  那个登录页谁验收？@Leader 你定。
```

### 4.3 对照：DSH 自己的系统注入也是同款「上下文注入」行

`runtime-context`（会话环境提示）和 `working-directory`（工作目录变更）也是 `source.kind !== 'user'`，
在流里同样是「上下文注入 · runtime-context / working-directory」行（同样默认折叠）。
这说明**平台内容被归到的这一类，是 DSH 给"非人类输入"的通用位置**，不是给 Agent Groups 特制的坑。

## 5. 能不能区分？——能，且不会冒充boss

### 5.1 客观判据（同一会话内，boss消息 vs 平台信封）

| 维度 | boss网页输入（`source.kind='user'`） | 平台 steer（`source.kind='ag-hub'`） |
|---|---|---|
| UI 归类 | `data-chat-flow-kind="user"` | `data-chat-flow-kind="context"` |
| 对齐 | 右对齐，气泡中心比对话区中线右 **+136px** | 左对齐，行头与正文都靠左 |
| 外形 | 圆角气泡（`_bubble_1sgyj_1`，`#EDF3FE`、radius 20px、padding 10×16、14px） | 无气泡：24px 灰色 disclosure 行 + 展开后的灰色代码块 |
| 时间/操作 | 气泡右下有 HH:mm + 复制按钮 | 行头无时间；展开体是等宽原文 |
| 字号 | 14px 正文 | 行头 13px；展开体 11px 等宽 |
| 数据侧 | `source:{kind:'user', rpcId:'…'}` | `source:{kind:'ag-hub'}` |
| 默认可见 | 是 | 否（回合中投递：三层折叠；空闲投递：灰条标题可见） |

结论：**boss不可能把平台信封误认成自己说的话**——形态、对齐、字号、控件全不同；反过来boss自己的话也不会被误认成系统消息。
另外这个 `dsh web` 版本**没有头像机制**（用户行、助手行都没有头像/名字），所以"谁说的"完全靠上述版式区分——
这也意味着任何"把平台内容画成用户气泡"的想法都会更危险（少了一层可区分的视觉锚点）。

### 5.2 前提与风险：这个区分依赖 `source.kind`

- 区分完全来自 `source.kind !== 'user'` 这个分类（见 §1）。当前 `driver/plugin/index.js` 固定写 `kind:'ag-hub'`，**不要改**。
- 若把 `source.kind` 改成 `'user'`：内容会变成右对齐气泡（跑在回合中时是 steering 气泡），和boss自己的一模一样 —— boss会以为是自己说的。**不要这么做。**
- 若把 `source.kind` 改成 DSH 已知的 kind（如 `agent-message`/`team-message`）：灰条的标题/图标会更有语义（DSH `turn-trigger.ts` 按 kind 选标题），但这会改变 source 语义、且依赖内部映射表，属"可选优化"，不建议在验证阶段做（见 §6 建议 4）。

## 6. 平台插入的内容会不会让对话显得混乱？

**不会"混乱"，但会"神秘"。**

- 不会混乱的原因：平台内容从不占用"人"的位置——不显示成boss气泡，也不会插入到boss正在打的字里；它只出现在灰色上下文行/灰条里，最坏情况也只是让boss奇怪"这条灰条是什么"。
- 会神秘的原因：
  1. 回合中被 steer 的房间信封**默认完全看不到**，boss无法感知"平台刚给 leader 塞了房间消息"；
  2. 空闲投递的灰条只写「收到执行请求」，不写"来自房间 X / boss @ 你"，boss必须点开；
  3. 展开后是 11px 等宽、141px 高的灰色代码块，长信封要在小框里滚动——适合"查证"，不适合"阅读"。
- 从"boss要的是和 leader 聊天"角度看，这个默认行为其实是合理的：平台内容是 leader 的工作输入，不是boss的聊天内容；不打扰boss。**代价是：boss想审计平台给 leader 喂了什么，只能在对话里深挖或换页签。**

## 7. 建议（不做前端改造的前提下，怎么最清楚）

1. **保持 `source.kind='ag-hub'` 不变**（当前已是）。这是"平台内容不冒充boss"的根基；不要为了让它"像消息"而改成 `'user'`。
2. **告诉boss看「轨迹」页签**（零改造、信息最全）：左上「对话 | 轨迹」，轨迹里平台注入全部是「上下文」行、完整展开，且与「用户/助手/工具」分栏。本轮截图 `screenshots/09-trajectory-tab.png`；boss想看"平台到底塞了什么"就切这里，比在对话里点三层折叠清楚得多。
3. **信封第一行改成一眼能认的中文标记**：`renderEnvelope()` 目前第一行是 `[房间 产品验证室 · 工作]`；建议改成类似
   `【房间消息】产品验证室 · 3 条新消息（boss @你）` 的固定前缀。这样无论是在对话里展开、还是在轨迹页里，boss第一眼就知道这是房间消息而不是报错/日志。
4. **需要boss"一定注意到"的信息，别指望对话流**：让 leader 在自己回复里转述（本轮模型已自然做到：boss问进度，leader 的回复里带出了 #41–#43 的内容），或者由平台另走通知；也可以给 leader 的系统约束加一句"平台投递的房间消息要点向boss复述"。这比改 UI 便宜且稳定。
5. **可选（先不做）**：若产品上确认要让灰条更可读，可以评估把投递消息的 `source.kind` 换成 DSH 已知、语义贴近的 kind（如 `agent-message`），标题/图标会变成"收到 agent 消息"之类；但这依赖 DSH 内部映射表、并会改变 source 语义，**属于需要单独决策的改动**，验证阶段不建议动。
6. **boss侧的交付方式沿用 `validation-webchat.md` 的结论**：固定端口 + 把启动行 URL 交给boss；宿主重启换端口会让旧 cookie 失效（要重新发 URL）。

## 8. 证据索引

| 证据 | 文件 |
|---|---|
| 截图（2x，1440×1000 视口） | `spike/ui-view/screenshots/01…09*.png`（16 张，见下表） |
| 默认状态：三层 `hidden="until-found"`、flow 类型统计 | `spike/ui-view/dom/ui-default-state.json` |
| 样式测量（对齐/背景/字号/字体/圆角） | `spike/ui-view/dom/ui-style-evidence.json` |
| DOM 片段：boss气泡 | `spike/ui-view/dom/ui-user-bubble.html` |
| DOM 片段：平台上下文行（展开） | `spike/ui-view/dom/ui-context-row-expanded.html` |
| DOM 片段：触发行（展开，系统提示） | `spike/ui-view/dom/ui-turn-trigger-expanded.html` |
| 整段对话 DOM（展开态） | `spike/ui-view/dom/ui-transcript-expanded.html` |
| 接口事件（`source.kind` 证据） | `spike/ui-view/dom/ui-api-events.json` |
| 轨迹页文本 | `spike/ui-view/dom/ui-trajectory-text.txt` |
| 会话默认正文（boss默认能读到的文字） | `spike/ui-view/dom/ui-body-text-default.txt` |
| 全量机器可读报告（断言/样式/DOM 摘要） | `spike/ui-view/dom/ui-capture-report.json` |

截图清单（`spike/ui-view/screenshots/`）：

| 文件 | 内容 |
|---|---|
| `01-first-screen-default.png` | boss打开会话第一屏（默认状态，最新消息在底部） |
| `02-transcript-top-default.png` / `02b-…-clip.png` | 对话顶部默认状态（boss提问 + leader 回复） |
| `03-turn2-default-envelope-hidden.png` / `03b-…-clip.png` | turn2 区域默认状态：平台信封不可见 |
| `04-system-wake-trigger-expanded.png` / `04b-…-clip.png` | 「收到执行请求」展开：系统提示（追平）全文 |
| `05-all-expanded-context-row-visible.png` / `05b-…-clip.png` | 展开过程组后：「上下文注入 · ag-hub」折叠行可见 |
| `06-platform-envelope-expanded.png` / `06b-…-clip.png` | 点开上下文行：房间信封全文（11px 等宽灰框） |
| `07-platform-followup-trigger-expanded.png` / `07b-…-clip.png` | followup 信封的「收到执行请求」展开态 |
| `08-boss-question-and-leader-reply.png` / `08b-…-clip.png` | boss气泡 vs leader 回复对照 |
| `09-trajectory-tab.png` | 「轨迹」页签：平台注入 = 「上下文」行（零改造查看入口） |

## 9. 复跑

```bash
# 一条命令：起带 web 的 Host（真模型）→ 造四类内容 → headless Chrome 截图 + 抓 DOM → 停 Host/清临时目录
node spike/ui-view/run-view.mjs --phase all

# 分步（Host 常驻，方便反复截图）
node spike/ui-view/run-view.mjs --phase host
node spike/ui-view/run-view.mjs --phase capture
node spike/ui-view/run-view.mjs --phase stop
```

- 前置：`dsh 0.2.2-rc.5` 在 PATH、Node 18+、`~/.dsh/.credentials.yaml` 有 `OPENCODE_GO_API_KEY`、本机 Chrome。
- 每轮约 2–3 分钟；结束打印 8 条 `[check] PASS/FAIL`（本轮 **8/8 PASS**）。
- 全程不写 `~/.dsh`、不碰 3080、不改 DSH 安装目录；`DSH_HOME` 在 `/tmp/agui-*`，跑完删除（`--keep-temp` 保留）。

## 10. 边界与后续

- 本轮只回答"boss看到什么/能否区分"，**不评估**平台是否应该把房间消息显性展示给boss（产品决策）。
- 截图/断言绑定 DSH 前端内部实现（`data-chat-flow-kind`、上下文行结构、`source.kind` 分类），**升级 DSH 后必须复跑**；断言会直接指出哪条渲染假设变了。
- 若未来给 leader 的 Host 加 client plugin 定制 UI，注意：`conversation.chat.user.before` 槽位只对 `kind='user'` 的行派发，对 `context`/`turn-trigger` 行无效；要改平台内容呈现得替换 context 行的 renderer（属前端改造，不在本轮范围）。
