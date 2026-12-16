# Leader 页（秘书入口 + leader 列表 + 房间）

- 页面 ID：`leaders`
- 版本：v2.0（2026-12-15，CR-003：顶部固定秘书 tab、会议移出 leader 房间、leader room 三人成员、site 展示）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[secretary.md](secretary.md)（秘书 tab / 老板房 / site 规范）、[meetings.md](meetings.md)、[acceptance-room.md](acceptance-room.md)、[approval-card.md](approval-card.md)

## 1. 目标

在同一个页面回答：

1. 哪些 leader 现在需要我？秘书有没有给我带来新消息/汇报？
2. 我和某个 leader 的当前房间谈到哪了？

核心对象是 leader（+ 置顶的全局秘书入口）；交互载体是房间：**Leader 房间（leader room）** 与**验收房（acceptance room）**。**会议不再是 leader 的房间 tab**，统一在全局「会议」页（[meetings.md](meetings.md)）。

## 2. 入口

- 默认首页；
- 一级导航「Leader」；
- 深链：
  - `#/leaders`（列表）
  - `#/leaders/<leaderId>/direct`（Leader 房间）
  - `#/leaders/<leaderId>/acceptance`（验收房，若该 leader 有验收）
  - `#/leaders/<leaderId>/config`（Leader 配置）
  - 秘书 tab → `#/secretary`（老板房，见 [secretary.md](secretary.md)）
- 旧 `#/leaders/<leaderId>/meeting*` 链接不再打开 leader 会议：落到全局会议页 `#/meetings`。

## 3. 布局（桌面）

```
┌─ 顶栏：品牌 … 已连接 [site: Brave Alice room ▾] 搜索 主题 设置 ─────┐
│ Leader                                        ＋ 创建 leader             │
├──────────────────────────┬─────────────────────────────────────────────┤
│ [秘书] 全局唯一 · 未读点   │ Brave Alice · DSH · 忙碌                       │
│ Secretary · DSH · site:…  │ 成员：你 · Secretary · Brave Alice             │
│ 替你对接 leader、控会…     │ site: Brave Alice room                 │
│ ── Leaders 04 ──         │ [Leader 房间*] [验收]                       │
│ [Brave Alice] [会议请求] 忙碌│ 聊天时间线 / 审批卡 / 会议请求卡 / 验收     │
│ 收到，我把结论…           │                                             │
│ [Calm Oscar] [审批] 忙碌   │ [输入框 @成员…]                       [发送] │
│ [Quiet Hana] [验收] 空闲   │                                             │
│ [Sunny Leo] [知会] 空闲   │                                             │
└──────────────────────────┴─────────────────────────────────────────────┘
```

- 手机：Leader 列表（顶部秘书 tab 置顶 + leader 列表）→ 点击进入对应房间详情（隐藏底部 tab，顶部返回列表）。
- 721–900：Leader 页为页面栈，列表视图全宽；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`；不显示左右分栏，也不是列表在上、房间在下的堆叠。

## 4. 左侧列表：秘书 tab + leader 列表

### 4.1 固定「秘书」tab（最顶部）

- 位置：**所有 leader 之前**、列表容器最顶部；不是 leader row；
- 内容 / 状态 / 未读 / 点击行为 / 无秘书时的一次性创建入口：**详见 [secretary.md](secretary.md) §3–§6**；
- 桌面 >900：点击秘书行 → `#/secretary`，URL 跟随 Secretary，但**列表保持展开（右侧窄栏）**，不收起列表；点击右侧房间才展开（宽度动画）；721–900 / 手机进入老板房详情（721–900 顶部 `返回 Leader 列表`，手机为 contextbar 返回）；
- 不参与 leader 排序与计数（`Leaders 04` 只数 leader）；不出现在 leader 搜索；点击直接打开老板房 `#/secretary`。

### 4.2 leader 列表

- 每个 leader 一行，五行信息（原型已按此实现；secretary 行与 leader 行共用同一个 `AgentRow` 组件，只有数据源不同）：
  1. **name**：leader 展示名；
  2. **name-slug**：紧邻 name 展示只读 `slug`（如 `brave-alice`），mono 小字；
  3. **runtime & node**：`runtime · 执行节点` 一行；
  4. **status**：右侧小状态图标（idle / working / meeting / stopped 四态）；`title` 与行 `aria-label` 给出状态，行内不显示英文状态文案；`meeting` 表示该 leader **当前真的在开放的 meeting room 里**（`site` 以 `meeting:` 开头），不是因为存在会议请求卡；`stopped` 用于无响应 / 已停止；
  5. **latest message preview**：固定展示最后一条消息；最后一条是卡时带标签 `会议请求` / `审批` / `验收请求` / `知会` + 标题；多张未决卡全部在 room 时间线展示，不在列表聚合；
- 未读：头像右上角红点；标签没有装饰点；排序按「有未决卡」优先，同组按最近消息；排序依据从消息/卡片派生，不依赖独立 todo 表；
- 「会议请求」不是房间 tab；点击 leader 打开其 Leader 房间，可看到请求卡并 `确认开会 →` / `暂不开`；
- leader 没有「会议」房间 tab、没有会议入口（会议在全局「会议」页）；
- 桌面 >900：点击 leader 行会**更新 URL 到该 leader**（默认 Leader 房间），列表保持展开（右侧窄栏），不展开右侧；点击/focus 右侧房间后右侧才展开（宽度动画）。收起只横向收窄：`Leaders 04` 标题块（含秘书行下与标题下的两条 1px hairline）与全部 leader 行保持与展开列表一致的纵向位置，不上移；图标栏在 avatar 下方显示 name、行右上角显示状态图标（不改 avatar / 行高；0.32s 渐显 / 渐隐，展开时前半程保持 opacity 1、后半程淡出，进入时前半程隐藏、后半程淡入）。从老板房左侧列表点击 leader 会切到该 Leader 房间，同样保持左侧展开，点右侧才展开；点击秘书行切到老板房（`#/secretary`），同样保持左侧展开（窄栏）、不收起列表；
- 721–900：Leader 页页面栈；列表视图全宽；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`；不显示列表 + 房间并排或上下堆叠；
- 手机 ≤720：点击 leader → 对应房间详情；
- 空列表：秘书 tab 仍置顶；下方显示空态 `还没有 leader。先创建一个 leader，或检查 runtime。` + 创建入口/设置入口。

## 5. 右侧房间

### 5.1 头部

- 房间头：名称、runtime、状态（`空闲 / 忙碌 / 无响应` 等）、`site:`；**无身份头像**（头像只在列表行、聊天消息、在场面板、设置、引导、会议成员行；列表行与聊天消息头像 32px）；
- 成员：`你 · Secretary · <leader>`（Leader 房间固定三人；验收房固定 `你 · Secretary · <leader>`）；
- `site: <boss 当前 site>`（与顶栏 pill 同源，见 [secretary.md](secretary.md) §5）；**显示的是 boss 当前 site，不是房间自身名字**——打开/切换房间不切 site，所以可能显示「别的房间」；
- 房间 tab：**`Leader 房间`**（`room=direct`，旧称直聊）、**`验收`**（有验收房时才显示，`room=acceptance`）；**无「会议」tab**；
- 验收 tab 可带待裁决/进行中标记；
- 右上角配置 icon → Leader 配置（`#/leaders/<id>/config`）。

### 5.2 房间内容

| 房间 | 内容 | 动作 |
|---|---|---|
| Leader 房间（leader room） | 聊天（boss / leader / secretary 三方）；审批卡、meeting request 卡、知会/通知作为消息卡 | 审批（同意/拒绝）、meeting request（暂不开 / 确认开会 →）、聊天、@ |
| 验收（acceptance room） | 聊天流；首条 leader 消息为验收卡（per-leader，沿用原流程） | 通过、打回（详见 [acceptance-room.md](acceptance-room.md)） |

- 会议：**不在本页**。leader 在 Leader 房间里发出的 meeting request 以消息卡呈现；确认成功后会议出现在全局「会议」页，boss 自动跳到会议房（见 [meetings.md](meetings.md)）。
- 秘书消息：leader room 中 secretary 是正式成员，消息使用独立 author 样式 `Secretary · 代表 boss`；不新增「秘书」房间 tab。

### 5.3 聊天

- 所有房间共用同一套时间线和输入框；leader room 成员为 boss + leader + secretary；
- 系统卡片（需求已创建、验收提交等）插入时间线；
- **消息最大宽度**：消息文本 / 气泡 `max-width` 约为消息列宽的 72–78%，不铺满；boss 消息右对齐且同比例；Leader 房间与验收房一致；
- 聊天支持 thread、@成员（**候选含 Secretary**，竖排：名字 + 角色 / 描述）、`/` 或 `/skill` 的 skill 候选（同一竖排浮层：skill id + description）、白板节点 token（仅关联需求时/验收）、图片附件；
- 草稿按 `leader + room` 缓存，切换页面不丢；
- **@ 与召回**：
  - composer 的 @ 候选包含 `Secretary` 与 leader（以及验收/关系内的其他成员）；候选为与 skill 共用的竖排浮层（名称 + 角色 / 描述；可滚动、hover / active、↑↓、Enter、Esc）；
  - composer 输入 `/` 或在词首输入 `/skill` → 该 leader 已选 skills 的竖排候选（skill id + description）；↑↓ 选择、Enter 选中、Esc 关闭，选中插入 `/skill-id` token；验收房共用同一候选集；
  - **只有 boss 的 @ 会触发 secretary**；leader 的 @ 只作普通提及，不召唤 secretary；
  - **boss 在 Leader 房间发任何消息**（无论是否 @）→ 该 leader 被强制召回，site 切到本 Leader 房间；boss site 也切到本 Leader 房间；secretary 跟随 boss；
  - 只打开/浏览 Leader 房间不切 site，也不召回 leader；输入区轻提示：当 boss site ≠ 本房间时显示 `发送后你的 site 将切到 <label>，leader 也会被召回该房间`。
  - 秘书已停止时：@ 秘书不触发回复（消息可正常发出、进 backlog）；房间内显示轻提示 `秘书已停止，去 设置 → Secretary 启动`，不阻塞与 leader 的对话。

## 6. 状态矩阵

| 状态 | 触发 | 界面 | 可用操作 |
|---|---|---|---|
| 无 leader | 空数据 | 秘书 tab 置顶 + 列表空态；引导创建/设置 | 创建 leader / 去设置 |
| 有 leader 无未决卡 | 空闲 | 正常行（name / slug / runtime+node / 状态图标 idle / 最新消息） | 打开 Leader 房间聊天 |
| 有 meeting request | pending 请求卡 | 未决卡行 `会议请求` + 房间内请求卡；会议页 `待你确认` | 确认开会 / 暂不开 |
| 同一 leader 多张未决卡 | 会议请求 + 审批 / 验收等并存 | 列表只显示最后一条消息预览；房间时间线展示全部卡 | 逐张处理，互不影响 |
| 有待审批 | pending 审批卡 | 未决卡行 `审批` + 房间内审批卡 | 同意 / 拒绝 |
| 有待验收 | 验收 submitted | 未决卡行 `验收请求` + 验收 tab 标记 | 进入验收房裁决 |
| 仅知会 | 无未决卡、有知会 | 最新消息标签 `知会` + 摘要提示 | 继续聊 |
| leader 忙碌 | running | 状态图标 working | 消息排队 |
| leader 在会 | 在开放 meeting room | 状态图标 meeting（site 为 `meeting room · …`） | 去会议页查看 / 继续 Leader 房间聊天 |
| leader 无响应 | 心跳超时 | 状态图标 stopped + 头部警告 + 重试提示 | 重试 |
| 秘书未读 | 老板房有新消息 | 秘书 tab 红点（leader 列表不受影响） | 打开老板房清读 |
| 验收关闭 | 通过/打回 | 验收 tab 消失/回 Leader 房间 | 继续 Leader 房间聊天 |
| 连接断开 | 断网 | 顶部条 | 重连 |
| 发送失败 | 接口失败 | 消息错误 + 重发 | 重发 |
| 无权限/房间不存在 | 深链异常 | 错误页 + 返回 Leader 列表 | 返回 |

- 会议关闭不在本页处理：会议在全局「会议」页，关闭后仍可在列表进入只读会议房；leader 页无「会议已结束」状态。

## 7. 交互要求

### 7.1 入口 / 退出

- **进入**：默认首页；顶部导航「Leader」；深链 `#/leaders/<id>/direct` / `/acceptance`；从搜索/项目/通知跳转到某个 leader 房间（只打开，不切 site）；
- **退出**：切换顶部导航（会议/项目/设置）；点击另一个 leader；手机返回 Leader 列表；关闭浏览器/刷新（保留 site 与草稿）；
- 点击秘书行 → 老板房（`#/secretary`），再点 leader 行 → Leader 房间（不改变 site）；桌面 >900 两次点击都只更新 URL 与选中、列表保持展开（窄栏），点右侧房间才展开；
- 从会议请求确认自动跳到会议房后，浏览器返回回 Leader 房间（草稿保留）。

### 7.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 打开秘书 tab（主） | 置顶秘书行整行（≥44px 高） | 打开老板房；清秘书未读；桌面 >900 更新 URL 到 `#/secretary`、列表保持展开（窄栏），不收起；721–900 / 手机进入全宽详情 |
| 选择/打开 leader | leader 行整行（桌面 >900 点击行选中并更新 URL、列表保持展开；点击右侧房间才展开；721–900 / 手机直接进全宽详情） | 打开该 leader 的 Leader 房间（默认）或最近房间 |
| 切换房间 tab | `Leader 房间` / `验收` tab | 切换；草稿不丢；不切 site |
| 发送消息（主） | 输入框 + `发送`；Enter | 发送；boss site → 本 Leader 房间；leader 被强制召回 |
| @ 成员 | 输入 `@` / @ 工具 | 候选含 Secretary 与成员；仅 boss 的 @ 触发 secretary |
| Skill 候选 | 输入 `/` 或 `/skill` | 竖排候选（skill id + description）；↑↓ 选择、Enter 选中、Esc 关闭；选中插入 `/skill-id` token |
| 审批卡操作 | 卡片上 `同意` / `拒绝`（见 [approval-card.md](approval-card.md)） | 处理审批；不新建房间 |
| 会议请求卡操作 | 卡片上 `暂不开` / `确认开会 →`（见 [meetings.md](meetings.md)） | 确认后创建会议 + 自动跳转；暂缓不创建 |
| 打开验收 | `验收` tab | 进入验收房（不改 site） |
| 进入 Leader 配置 | 头部配置 icon | `#/leaders/<id>/config` |
| 创建 leader | 右上角 `＋ 创建 leader` | 打开创建流程（[create-leader.md](create-leader.md)） |
| 重发消息 | 失败气泡 `重发` | 重发 |
| 查看 site 全景 | 顶栏 `site:` pill / 手机 `site` 按钮 | 打开「在场」面板（不切 site） |

- 没有「会议」tab / 会议入口（除 meeting request 卡）；没有删 leader 的入口；没有「新建秘书」入口。

### 7.3 菜单与快捷键

- `⌘K` / `Ctrl+K`：全局搜索（搜 leader / 项目 / 需求 / 知识库；不含 secretary；不作为秘书入口）；
- Enter 发送、Shift+Enter 换行（IME 组合中不发送）；
- Esc 关闭弹层/搜索；不关闭会话；
- 房间 tab 支持 Tab 聚焦 + Enter/Space 切换；
- 无 leader 专属快捷键。

### 7.4 键盘与焦点

- leader 行可 Tab 聚焦；Enter/Space 选择（桌面）或进入（手机）；
- 桌面 >900 master-detail：点击 leader / Secretary 行选中并更新 URL（保持窄栏）；Tab/点击右侧房间时展开（宽度动画）；`aria-current` 标记当前行；721–900 页面栈：列表全宽，点击行进入全宽房间，顶部 `返回 Leader 列表`；
- 进入 Leader 房间后焦点在房间标题或保持触发状态；消息时间线可键盘滚动；输入框可 Tab 到达；
- 列表未读点/标签用 `aria-label`（如 `Brave Alice 有未读消息`、`待确认会议请求`）；
- 会议请求卡/审批卡按钮焦点顺序：次操作（暂不开/拒绝）→ 主操作（确认开会/同意）；确认后自动跳转会议房；
- 失败提示 `role=alert`；无响应/连接断开为状态文本可被读屏读取。

### 7.5 状态矩阵

见 §6。

### 7.6 过渡与自动跳转

- 桌面 >900：点击 leader / Secretary 行 → 选中态 + 更新 URL + 列表保持展开（窄栏），不展开右侧；focus/点击右侧房间 → 展开（宽度动画，不切 site）；721–900 点击行 → 全宽房间 + 顶部 `返回 Leader 列表`；
- 点击秘书行 → 打开老板房（`#/secretary`）；桌面 >900 列表保持展开 / 窄栏，721–900 为全宽详情；
- 会议请求 `确认开会 →` 成功 → boss 自动跳到 `#/meetings/<id>`（见 [meetings.md](meetings.md) §5.2）；失败留原页；
- 验收通过/打回 → 验收房关闭，回该 leader 的 Leader 房间（原流程）；`验收` tab 消失；
- 审批处理 → 卡片只读，不跳转、不新建房间；
- 来自「需要你处理」的入口 → 打开对应房间（会议请求/审批 → Leader 房间，验收 → 验收房）；
- 手机列表 → 房间详情 → 返回列表。

### 7.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 左侧列表（约 300px，可调宽）+ 右侧房间，master-detail；秘书 tab 置顶；房间头部显示成员 + site + tab；顶部 site pill |
| 平板 901–1199 | 同一 master-detail，左列可收窄；房间内容自适应；site 面板浮层 |
| 中屏 721–900 | Leader 页页面栈：列表视图全宽（秘书 tab + leader 行）；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`；不再列表上方堆叠 / 64px rail；site 面板浮层 |
| 手机 ≤720 | 列表页（秘书 tab 置顶 + leader 列表，底部 Leader/会议/项目/设置 4 tab）→ 房间详情（隐藏底部 tab，顶部返回，`site` 按钮，房间 tab 分段）；验收 tab 可横向滚动；顶栏 site 图标 |

- 手机与桌面功能一致（秘书 tab、Leader 房间、验收、审批/会议请求卡、@）。

### 7.8 site 变化（本页）

- **打开/切换房间、点击 leader / Secretary 行、切 tab、刷新、Cmd+K：不改变 site**；
- 在 Leader 房间**发送任意消息**：boss site → 该 `leader room`；secretary 跟随；该 leader 被强制召回 → 该 `leader room`；
- 在验收房发送消息：boss site → 该 `acceptance room`；secretary 跟随；验收房按原流程（见 [acceptance-room.md](acceptance-room.md)）；
- 审批/会议请求卡上的按钮、暂不开、暂缓：不切 site（确认会议成功由创建规则切到 meeting room 并跳转）；
- 秘书在 Leader 房间发言（被 @ 或指令触发）不改变 site（始终 = boss site）；
- 关闭/退出页面不改变 site（下次进入仍在原 site；非房间页面保留上次 site）。

### 7.9 角色差异

- **boss**：本页 UI 唯一操作者；可看全部 leader + 秘书 tab；发送消息触发 leader 强制召回；@ 触发 secretary；可确认会议请求、裁决验收。
- **secretary**：Leader 房间/验收房的正式成员；独立消息样式；可读可发言；不占 leader 行；不在 leader 列表/搜索中；不因发言改变 site；不拥有/不代持验收卡、不是默认裁决人。
- **leader**：own Leader 房间成员（+ 自己验收房）；@ 不触发 secretary；不能直接开/关会议（只能发 request）；可被 boss 消息强制召回。
- **niuma**：不在 Leader 房间 / 验收房（office 与 meeting 才有）；不可为验收房 site。
- 非成员不可读/发；site 只影响实时投递，其他 room 进入 backlog。

### 7.10 失败与重试

- 列表/房间加载失败：错误块 + `重试`；保留页面壳；
- 发送失败：气泡错误 + `重发`，失败不切 site、不召回 leader（以服务端成功为准）；
- 审批/会议请求操作失败：卡片内错误 + 重试；会议创建失败不跳转（见 [meetings.md](meetings.md)）；
- 验收裁决失败：行内错误 + 重试（见 [acceptance-room.md](acceptance-room.md)）；
- 断网：顶部离线条，发送禁用/排队，重连后自动同步；
- 无响应：头部警告 + 可重试/重发；不静默丢弃消息。

## 8. 文案

- 空：`还没有 leader。先创建一个 leader，或检查 runtime。`
- 无未决卡：`这个 leader 暂时不需要你处理。`
- 忙碌：`leader 正在处理，消息会排队。`
- 无响应：`leader 暂时没有响应。可以重试。`
- 房间 tab：`Leader 房间`、`验收`
- 成员：`你 · Secretary · <leader 名>`
- 发送 site 提示：`发送后你的 site 将切到 <label>，leader 也会被召回该房间`
- 验收关闭：`验收已裁决`
- 会议请求（标签/卡片）：`会议请求`、`MEETING REQUEST`、`等待你确认`、`暂不开`、`确认开会 →`
- 列表计数：`Leaders 04`（只计 leader）

## 9. 埋点

- `leaders.view`
- `leaders.select`（leaderId、room）
- `leaders.room.switch`
- `leaders.secretary.open`
- `chat.message.send`
- `meeting_request.confirm`（result）
- `leaders.retry`

## 10. 验收标准

- 左侧列表顶部固定「秘书」tab，位于所有 leader 之前、不是 leader row、不计入 leader 数量；点击打开老板房；有未读红点；Cmd+K 仍只做搜索。
- leader 列表不再有会议 tab/会议房间类型；列表行只显示最后一条消息预览（最后一条是卡则带标签），对应 Leader 房间里的 request 卡；确认后走全局会议 + 自动跳转。
- Leader 房间固定成员为 boss + leader + secretary；秘书消息样式 `Secretary · 代表 boss`；@ 候选含秘书（竖排）；只有 boss @ 触发秘书；`/` 或 `/skill` 打开该 leader 已选 skills 的竖排候选。
- 打开/切换房间不切 site；在 Leader 房间发消息 → boss site 切到该 Leader 房间、leader 被强制召回、secretary 跟随；顶栏/头部/在场面板同步。
- 验收仍是 per-leader 的房间，仅 boss/leader/secretary 可处；验收关闭回该 leader 的 Leader 房间。
- Leader / Secretary 列表行状态用小状态图标（idle / working / meeting / stopped），`title` + 行 `aria-label` 承载状态，行内不显示英文状态文案；Secretary 使用专属唯一头像（不与 leader 共用）。
- 桌面 >900 点击 leader / Secretary 行只更新选中与 URL、列表保持展开（窄栏），点击右侧房间才展开（宽度动画）；721–900 为页面栈：列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`。
- 聊天消息文本 / 气泡最大宽度约为消息列宽 72–78%，boss 消息右对齐且同比例。
- 移动端顶部秘书 tab、Leader 房间、验收、审批/会议请求卡与桌面功能一致。
