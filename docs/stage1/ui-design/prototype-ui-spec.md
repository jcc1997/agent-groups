# 原型 UI 规范（实施口径）

- 状态：v1.0 · 2026-12-15（CR-003 原型共识）
- 事实源：`prototype-vue/`（Vue 3.5 + TS + Vite）。本文只收口原型已成立的做法，不新增功能。
- 关系：视觉值见 [`visual-system.md`](visual-system.md) 与 [`theme-tokens.json`](theme-tokens.json)；通用方法见 [`ui-framework.md`](ui-framework.md)；逐页状态/字段见 [`../screens/`](../screens/) 与 [`../15-ui-interaction-spec.md`](../15-ui-interaction-spec.md)。
- 冲突处理：**文案与辅助标签以本文 §1、§5、§6、§9 为准**；旧 screen 文档中的说明性段落、引导气泡不再照搬。视觉 token 以 visual-system 为准。

## 1. 第一原则：布局负责解释

- **布局、分组、层级、控件形状与操作位置先解释**：用户看到标题、字段、按钮和位置关系就能理解页面，不靠旁白。
- 只有承载**非显而易见的含义、状态、风险或动作**的文案才允许出现；删掉它若用户仍能完成主任务，就必须删。
- 允许保留：对象名称与元信息（name、runtime、时间、`site:`）；状态（`待你确认`、`进行中`、`已结束 · 只读`、`无响应`、`已停止`）；风险与后果（`切换 runtime 会开启新 session`、`刷新后旧链接失效`）；动作（按钮、空态下一步）；非显而易见的约束（`保存后下一次运行生效`、`重置会话不清长期知识`）；必要的输入范围。
- 禁止：复述标题的副标、解释页面结构的引导段、身份介绍段、装饰性 kicker、重复 badge / helper label、与结构重复的 placeholder。
- 快速自检：删掉这句话，主任务和风险还清楚吗？清楚 → 删；不清楚 → 留，写在相关控件旁，不写进页面导语。
- 空态 = 一句现状 + 一个下一步（`还没有 leader。` + `＋ 创建 leader`），不解释产品模型。

## 2. 信息架构

- 一级导航固定四项：**Leader / 会议 / 项目 / 设置**（桌面左侧栏；手机底部 4 tab）；Leader 是默认首页；不设全局项目切换。
- **秘书入口**：固定在 Leader 列表最顶部，位于所有 leader 之前；不是 leader row，不参与排序 / 计数 / 搜索；有未读红点；点击直接打开老板房 `#/secretary`。`Cmd+K` 仍是全局搜索（范围：leader / 项目 / 需求 / 知识库，不含 Secretary），不是秘书入口。
- 房间 kind：boss room、leader room、acceptance room、meeting room、office room（niuma 工作房，不在 boss 导航出现）。老板房成员 boss + secretary；Leader 房间固定 boss + leader + secretary；验收房沿用原流程。
- **会议全局化**：`#/meetings` 固定三段 `待你确认` → `进行中` → `已结束`；无「新建会议」按钮。pending meeting request 在 Leader 房间卡上 `暂不开` / `确认开会 →`，成功后全员入场、boss 自动跳到 `#/meetings/<id>`；Leader 页不再有会议 tab。已结束会议仍留在列表，可进只读历史。进行中会议卡与非进行中卡使用相同的整圈中性边框，仅靠分区标题表达状态，不用顶部/单侧色边。
- **site**：`site = currentRoomId`；每个 agent 任一时刻只有一个 site；不存在 away / 外派 / followBoss。
  - 展示：桌面顶栏 `site: <label>` pill（手机为 `site` 按钮）→ 「在场」面板；房间头 `site:`；秘书 tab 次行。顶栏与房间头同源。
  - 在场面板：只读列表，顺序 `Secretary → 全部 leader`；不列 `你（Boss）` 行，也不列 niuma 行；每行 name +（需要消歧时）role + `site: <label>`；不提供「召来」操作。
  - site 只在以下动作改变：在 room 发消息、强制召回、会议进出场、显式 `room_enter`。打开页面 / tab / 搜索 / 看历史都不切 site。
  - 标签沿用 `siteLabel()`：`boss room` / `<name> room` / `<name> office room` / `meeting room · <title>` / `acceptance room · <name>`。

## 3. 布局原语

**Shell**
- 桌面：56px 顶栏（品牌、`site:` pill、搜索、主题、设置）+ 左侧 208px 导航（可拖拽 56–320；<104 收为图标）+ 主内容（最大 1240）。`Cmd+K` 打开居中搜索弹层。
- 断点：≥1200 大屏；901–1199 中屏（同 shell，收窄）；721–900 中屏窄列：Leader 页改为页面栈（列表视图全宽；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`），不再使用「列表在上、房间在下」堆叠或 64px rail；≤720 手机 shell（单列）。
- 手机：根页显示 4 tab；详情是 page stack：隐藏 tabbar，显示 contextbar（返回 + 标题），顶栏保留 `site` 按钮。手机不隐藏功能，只改布局。

**Master-detail / directory**
- Leader 页桌面 >900：左列 280px（秘书 tab + leader 行）+ 右列房间 master-detail（宽度动画）；点击列表行只更新选中与 URL、列表保持展开（右侧窄栏），点击/focus 右侧房间才展开；不切 site。721–900 为页面栈：列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`。
- 设置页：左目录 176px（粘性，编号 + 标题）+ 48 gap + 内容 720px；`#/settings/<section>` 深链；手机目录收为横向分段。目录 + section 两级，不再嵌套第三层导航。
- 房间：`room-head`（标题、状态、成员、`site:`、room tabs、配置入口；**无身份头像**）→ 时间线（最大 900）→ composer。房间头只保留真实存在的信息，不写房间介绍。Leader 房间（含验收房）与老板房头部、手机 contextbar 都不放头像；头像只出现在列表行、聊天消息、在场面板、设置、引导、会议成员行。

**List vs Card**
- 列表行：可扫描、可选择的同类对象（Leader 列表、设置目录、在场、项目 / 需求）用行式，不用卡片瀑布。行 = leading（头像）+ 名称 / 状态 + 一行摘要 / meta + 可选 trailing。
- 卡片：整项要打开或带摘要的独立对象（会议 tile、审批卡、会议请求卡、验收卡）用单层卡片；整卡可点，或只留一个主操作；不在卡片里嵌套链接 / 按钮组（审批 / 请求卡的两个动作除外）。
- 列表行与卡片禁止「卡片套卡片」；1px hairline 只画一次；无阴影（弹层 / 浮层除外）。
- 时间线：消息按发言人分组 + 文本；system / 审批 / 请求 / 验收卡作为一条消息插入；引用 / thread 用中性背景或整圈边框，禁用左侧色条。
- **消息最大宽度**：消息文本 / 气泡 `max-width` 约为消息列宽的 72–78%，不铺满整列；boss 消息右对齐并沿用同一比例；leader room / boss room / meeting room / acceptance room 一致（卡片保留更窄上限，且不超过消息列宽）。
- Composer：一个房间一个；输入 + 一个 solid 发送按钮；Enter 发送、Shift+Enter 换行；草稿按 room 保留；空输入禁用发送；`@` 弹成员候选（含 Secretary），`/` 或 `/skill` 弹 skill 候选；两者共用同一款**竖排候选浮层**（行 = 名称 + 角色 / 描述，可滚动、hover / active、↑/↓、Enter 选中、Esc 关闭；选中插入 token；不再用横排 / 自动换行的 pill）；只有非显而易见的 site 风险才在输入区上方显示一行轻提示。

**Spacing / type**

| 维度 | 取值（以 token 为准） |
|---|---|
| spacing | 4px 基准：`--space-1..14`；页面 32–40，区块 24–48，卡片 / 字段 16，行内 4–12；页面不写裸 px，`npm run audit:spacing` 必须通过 |
| type | serif display：页面标题 40、设置 section 22、room 名 21；sans UI：正文 14、辅助 12–13；mono：元信息 9–10，site / 时间 / 编号；数字 tabular |
| shape | 圆角 3 / 6 / 8 / 12 / 999；控件 6，容器 8，弹层 12；边框 1px hairline；仅弹层用 `--shadow-*` |

## 3.1 Leader 列表项

- 一行三行信息：**name + name-slug**（同一行，slug 为 mono 小字）→ **runtime · node** → **最新消息预览**；最后一条是卡时带标签；
- 状态在首行右侧：小状态图标（idle / working / meeting / stopped 四态，颜色不单独承担语义）；图标带 `title`（空闲 / 工作中 / 会议中 / 已停止），状态计入行 `aria-label`；行内不显示 `idle` 等英文状态文案；桌面 >900 收起为图标栏时，name 显示在 avatar 下方、同样的状态图标固定在行右上角（不移动 / 缩放 avatar，不改行高）；`meeting` 只由当前 site 是开放 meeting room 派生；`stopped` 用于无响应 / 已停止；
- 最新消息是卡时显示标签 + 标题；**多张未决卡全部在 room 时间线展示，不在列表聚合**；卡片只是特殊消息，不另建 todo 状态；
- 不在首行重复未决卡标签、不把角色标签放在 name 旁；name 过长截断，slug 不抢状态位；
- **Secretary 与 leader 共用同一个 `AgentRow` 组件**，字段/间距/状态/未决卡/最新消息一致；秘书只是数据源不同，禁止分叉出第二套行组件；**Secretary 使用独立专属头像资产（不与 leader 共用）**，所有 Secretary 头像渲染统一使用；列表行头像 32px（Secretary 与 leader 同规格）。
- 不设“一个 leader 同时只能有一张未决卡”；同房间多张未决卡全部在 room 时间线可见，列表仍只显示最新消息预览。

## 4. 选中与状态语言

- **选中 / active = 条目外部左侧 gap indicator**：2px 铜色短竖线，位于条目内容左边界之外的 gap 中；可叠加浅底与字重 / 文字变深。适用于导航、Leader 列表、设置目录等「列表中选中一项」。
- **Split focus（桌面 >900）**：点击/键盘 focus 左侧列表 → 列表展开、右侧窄栏；点击/focus 右侧房间 → 右侧展开（列表收成 64px 图标栏，宽度动画）；收起只改变横向宽度：`Leaders 04` 标题块（含秘书行下与标题下的两条 1px hairline）与全部行的纵向位置保持与展开列表一致，不因收起上移；图标栏在 avatar 下方显示 name、行右上角显示状态图标；进入时前 50% 保持隐藏、后 50% 淡入，展开时前 50% 保持 opacity 1、后 50% 淡出；点击 leader 行只更新选中与 URL，不直接展开右侧（从老板房左侧点 leader 切到其房间时仍保持列表展开，点右侧才展开）；点击秘书行同理：URL 切到 `#/secretary`、列表保持展开（右侧窄栏），不收起列表。不用双击。
- **721–900**：Leader 页改为页面栈；列表视图全宽；点击 leader 或 Secretary → 全宽房间 + 顶部 `返回 Leader 列表` 按钮；不做列表在上、房间在下的堆叠，也不保留 64px rail；>900 才用 master-detail。
- **禁止**用任意单侧 border（上/下/左/右）加粗或着色、inset 左侧阴影、左侧色条表示选中、状态或强调；卡片 / 消息 / 线程 / 引用块 / 会议卡同理。结构性分隔只能是中性 1px hairline（Tab 下划线例外）。
- Tab / segmented 用底部下划线或选中底色（Tab 语义），不套 gap indicator。
- **hover** 只做轻量底色（`--sheet-2`）或文字变深，不出现 gap indicator；selected 才出现 indicator 并保持；focus-visible 用铜色 ring。可键盘操作的选中项带 `aria-current` / `aria-selected`。
- **状态 = 小状态图标 + `title` / `aria-label`**（颜色不单独承担语义）；列表行不显示英文状态文案；其他位置的状态 Tag / 文本可沿用；不用状态色给业务类型分类，不新增颜色。
- 工作流标签（`会议请求` / `审批` / `验收` / `知会`）用中性描边 `Tag`，告警才用 `alert`；不做彩色 pill 分类。
- 未读只在头像右上角用红点（+ `aria-label`），不另加计数 badge 或重复文案。
- **同一事实在同一区域只标一次**：角色、site、状态不重复；上下文已确定身份时不重复 role tag（如 Settings → Secretary 身份行）；老板房头部固定为 `<name>` + 一个 `Secretary` Tag（不再带状态 Tag / 头像）；只有消歧处（@ 候选、在场面板、Agents 混合列表）出现 role。全局顶栏 pill 与当前房间头 `site:` 是两种作用域的同源展示，允许并存；同一区块内（如 Settings → Secretary）不得 chip + 字段重复。「全局唯一」是产品事实，不作常驻 badge。

## 5. 设置页规则

- 设置 = 目录 + section；section 只保留**标题 + 字段 / 行**。`SectionHeader` 只传 `num` + `title`，不再传 `description`。
- 不做复述标题或字段的说明文案；字段分组、label 与控件本身解释含义。例：`02 Agent 运行时` 下的表格不需要 `平台只检测安装与版本…`。
- 只有**非显而易见约束 / 风险**才保留，放在相关控件旁的一行 hint 或确认弹层内：
  - `切换 runtime 会重启并开启新 session；旧 session 不能跨 runtime 恢复。`
  - `保存后下一次运行生效；重置会话不清长期知识文档。`
  - `刷新后旧链接立即失效。`
- 字段按布局分组：短字段两栏 `form-grid`（桌面）/ 单列（手机），prompt、skills 单列整宽；顺序先身份 / 状态，再运行配置，再 prompt / skills / 生命周期。
- **移除单选项 select**：只有 1 个可选项时不渲染字段（如只有 `runtime 默认` 的 Provider）；有 ≥2 个真实选项才显示。默认值由数据决定，不用只读 / 禁用字段展示。
- **site 只展示一次**：Secretary section 在概览或标题旁显示一行 `site: <label>`（只读，与顶栏同源），不再同时出现 chip + 只读 `Site` 字段；site 不可在此修改。
- **删除身份段落**：如 `只对接 leader；不绕过 leader 指挥 niuma。messages 标为 secretary；…`、`全局唯一的秘书：…`——属于文档 / 审计说明，不进设置 UI。
- 保持单实例边界：无「新建第二个 / 删除 Secretary」入口；缺失时只显示一次性 `创建秘书`；Agents 列表不含 Secretary。
- 一屏一个 solid 主操作（如 `保存配置`）；删除 / 重置类用 quiet / danger + 轻量确认，不额外加解释段。

## 6. 文案规则

- 短标签、句首大写 / 中文自然短语：`Secretary`、`Agents`、`Runtime`、`Model`、`Provider`、`System prompt`；**Settings 的 role / section 标题不用全大写**（禁止 `SECRETARY`、`BOSS`）。
- 页面标题下不写解释性副标（如 `会议不再挂在某个 leader 的房间下。…`）；`PageHeader.sub` 只承载非显而易见的范围 / 状态（如条数、时间、当前对象），不复述页面结构。
- **kicker / helper badge 只在承载状态时保留**：删 `PRESENCE`、`BOSS ROOM`、`MEETING REQUEST`、`全局唯一`；保留状态性文案（`待你确认`、`进行中`、`已结束 · 只读`）。对象的类型若能由字段 / 动作辨认，就不另加 kicker。
- placeholder 只写动作 + 对象：`对 Secretary 说点什么…`；删除 `（⌘K 仍是搜索）` 这类结构说明。可写搜索范围（`搜索 leader、项目、需求、知识库`），因为范围非显而易见。
- 空态 = 一句现状 + 一个下一步，不写模型介绍 / 操作教程：`还没有 leader。`、`还没有已结束的会议。`；不写 `leader 可在直聊里发起…你确认后会出现在这里` 的长句。
- 术语统一：`Leader 房间`（不用「直聊」）、`验收`、`老板房`、`会议`、`在场`、`site`、`会议请求`；`site:` 后留一个空格，使用 `siteLabel()` 生成的标签。
- 状态和动作成对：按钮写结果（`创建秘书`、`确认开会 →`、`停止秘书`）；状态写事实（`已停止`、`已确认`、`已暂缓`）；不写「点击这里」或复述按钮做什么。
- 面向用户的文案不暴露内部字段名（`authorKind`、`delegatedBy`、`preMeetingSiteId`）；审计 / 权限说明留文档，不上 UI。

## 7. 可复用组件规则

- 一个含义只对应一种视觉模式；新页面复用 `components/ui/` 与既有 class，不新增一次性变体，不在页面覆盖组件内部样式。
- `Button`：`solid`（唯一主操作，一屏最多一个）/ `outline`（次操作）/ `quiet`（弱操作）；危险操作用红字 quiet / outline；尺寸 `sm` / 默认。
- `Field`：label 在控件上方；`hint` 仅非显而易见约束；错误行内并关联；桌面两栏网格 / 手机单列；`.input/.select/.textarea` 一个样式。
- `Tabs`：`line`（页面 / 房间 tab）、`segmented`（视图切换）、`nested`（二级页签）三种；选中下划线 / 底色，不新增第四种。
- `Tag`：中性描边小标签，`alert` 才变红；列表行状态用小状态图标（`idle` / `working` / `meeting` / `stopped`；`title` + 行 `aria-label`，行内不显示英文状态文案）；其他位置的状态仍可「点 + 文本 / `aria-label`」；`Avatar`：sm 24（thread 回复 / 会议成员行）/ md 28（默认身份：设置、引导等）/ lg 32（Leader 列表行——Secretary + leader，以及四类聊天消息头像）；Secretary 使用专属头像资源 `jelly-secretary.svg`（不与 leader 共用）。
- `ListRow`：`leader` / `setting` 两变体；选中只按 §4。`SectionHeader`：`num` + `title`，不传 description。
- `SplitLayout`：`leader` / `directory` 两变体；`leader` 用 master-detail，`directory` 用设置目录；不复制 shell。
- `Composer` / `MessageBubble` / `EmptyState` / `PageHeader` 沿用现有 API；`PageHeader` 默认不传 `kicker`。
- 消息 author：boss / leader / secretary 共用 `MessageBubble`，以作者名 + 弱底色 / 字重区分，不用左侧竖线；secretary 不伪装 boss，`Secretary` 或 `代表 boss` 只出现一次。
- 头像：leader / niuma 按 seed 稳定派生；Secretary 使用独立专属头像资产 `jelly-secretary.svg`，不与任何 leader 共用；出现在**列表行（Secretary + leader，32px）**、**聊天消息（Leader 房间 / 老板房 / 会议 / 验收，32px）**、在场面板、会议列表参与人、会议房成员、Settings → Secretary 身份行、Onboarding 06 预览；**老板房 / Leader 房间（含验收）房间头与手机 contextbar 不再放头像**。
- 空 / 载入 / 错误：空态一句 + 下一步；载入骨架；错误行内 + 重试；离线顶部细条；只读隐藏编辑动作。

## 8. 原型 → web

- 同栈：Vue 3.5 SFC + TypeScript + Vite 7；`src/styles/` 与 `web/src/styles/` 共用同一套 tokens（`tokens.css` 一致）与组件 CSS。
- 可直接复制：`src/components/**`、`src/styles/**`、`src/lib/sites.ts`（`siteLabel` / `buildSiteEntries`）、`src/lib/agentNames.ts`、`src/types.ts` 的数据契约。
- 组件用 **props 回调**（`onClick` / `onSelect` / `onSend` / `onUpdate`）；数据与跳转来自 props（`route` + `onNavigate`），不直接耦合 hash 路由或全局 store。
- **mock state 隔离**：`src/data.ts` 与 `App.vue` 的内存 state 是原型唯一不可复制的部分；到 web 替换为 `web/src/api/*` + Pinia store，不得把 mock 数据 / 空实现带进 web。
- hash 路由适配层（`src/router.ts`）移植时换成 vue-router 等价 path；组件不耦合 hash。
- 不发明新视觉语言：新样式只用现有 tokens / 组件类；页面 CSS 只写布局；新 spacing 先进 token；`npm run check`（spacing audit + vue-tsc + build）通过。
- 真实实现补齐：44px 触控目标（hit slop）、focus-visible、`prefers-reduced-motion`、键盘 / ARIA；这些是原型已知差距。

## 9. 反模式清单（原型中必须删除 / 改掉）

| 位置 | 反模式 | 处理 |
|---|---|---|
| Settings → Secretary | section 描述 `全局唯一的秘书：与 boss 同级能力…` | 删除；只留标题 `Secretary` |
| Settings → Secretary | 身份段落 `只对接 leader；不绕过 leader 指挥 niuma。messages 标为 secretary；所有操作审计 delegatedBy=boss。` | 删除；权限 / 审计留文档 |
| Settings → Secretary | 身份行 `全局唯一` 等 badge，名称旁再放一次角色 | 身份只标一次；去掉非状态 badge |
| Settings → Secretary | site chip 与只读 `Site` 字段重复 | 只保留一处 `site: <label>`，删字段 |
| Settings → Secretary | Provider 下拉只有 `runtime 默认` | 删除字段；有真实选项再显示 |
| Settings → Secretary | 长段 `保存 prompt/model/skills 下一次运行生效；切换 runtime 会重启并开启新 session；重置会话不清长期知识文档。不能删除秘书，也不能创建第二个。` | 拆成控件旁的一行风险 / 约束；删重复与产品事实 |
| Settings 各节 / LeaderConfig | `SectionHeader` 描述复述标题 / 字段（如 `平台只检测安装与版本…`、`危险操作默认需要 boss 审批。`、`节点默认沿用 leader…`） | 删除 description；只在非显而易见约束处留一行 hint |
| BossRoom | `BOSS ROOM` kicker + 引导段 `在这里直接给 Secretary 下指令…` + 副标 `你的幕僚长 · 替你对接所有 leader · 始终与 boss 同一 site` | 删除；空态最多一句 + 输入框；site 风险只在 site 不同时提示一行；**不提供快捷指令 / 快捷 prompt chips**（输入区只有输入框 + 发送） |
| BossRoom | placeholder `对 Secretary 说点什么…（⌘K 仍是搜索）` | 去掉括号说明；placeholder 只写动作 + 对象 |
| SecretaryRow | `全局唯一` tag + 描述 `替你对接 leader、起草 prompt、控会与纪要；只对你负责。` | 删除；行只保留名称 / 角色 / 状态图标 / 元信息 / 摘要 |
| MeetingsPage | 副标 `会议不再挂在某个 leader 的房间下。多 leader 同会、白板、讨论与纪要都在这里。` | 删除；三段分区自解释 |
| MeetingsPage | `去直聊确认 →`、`leader 可在直聊里发起…` | 统一为 `Leader 房间` |
| SitePanel | 导语 `site = 当前所在 room。只有发消息…` + footer `秘书始终与 boss 同步 site。` | 删除说明；保留标题、列表、`site:` 值 |
| MeetingRoomPage | 结束确认里 `结束前 Secretary 会整理结论与未决项（prompt 约定，不是按钮的硬门槛）。` | 删除内部约定；只说明后果（记录保留、成员可查看、仍在会议的成员回会前 site） |
| 全局 | 装饰 kicker `PRESENCE`、`MEETING REQUEST`；`全局唯一` badge | 删除；仅保留状态性标签 |
| 全局 | 同一屏重复角色 / 状态 / site | 每项只留一次（如 BossRoom 头部不再重复状态与身份副标） |
| Leader / Secretary 列表行 | 状态点 + 英文状态文案（`● idle`） | 改为小状态图标；`title` + 行 `aria-label` 承载状态，行内不显示英文状态文案 |
| 房间头 / 手机 contextbar | Leader 房间（含验收）与老板房头部 / contextbar 放身份头像 | 删除；头像只在列表、消息、在场面板、设置、引导、会议成员行 |
| 老板房头部 | 头像 + 状态 Tag（`随行` / `工作中` / `已停止`） | 删除；只留名称 + `Secretary` Tag + `site:`；状态图标只在列表行 / Settings 状态 |
| Composer 候选 | `@` 成员候选横排 / 自动换行的 pill 列表 | 改为竖排候选浮层（名称 + 角色 / 描述）；`/` 或 `/skill` 的 skill 候选共用同一浮层（skill id + description） |
| 在场面板（SitePanel） | 列出 `你（Boss）` 行与 niuma 行 | 只列 `Secretary → 全部 leader`；Boss site 由顶栏 / 房间头承载，niuma 不列 |
| 聊天消息 | 消息文本 / 气泡铺满列宽 | 文本 / 气泡 `max-width` 约为消息列宽 72–78%；boss 右对齐同比例；四类聊天一致 |
| Leader 页 721–900 | 列表在上、房间在下堆叠 / 64px rail | 改为页面栈：列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`；>900 才 master-detail |

**收尾自检**：1）删掉 helper 文案，任务和风险还清楚吗？2）同一事实是否写了两遍？3）选中是否只用外部 gap indicator？4）是否复用了已有组件模式？5）是否写了原型 / CR-003 之外的功能？
