# 验收房间（Acceptance room）

- 页面 ID：`acceptance-room`
- 路由：`#/leaders/<leaderId>/acceptance`（Leader 页内的 per-leader 房间；保持原有归属，不随会议移出）
- 版本：v2.0（2026-12-15，CR-003：成员含 secretary、site 规则、交互要求补齐；验收流程本身不变）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[27-site-and-rooms.md](../27-site-and-rooms.md)、[leaders.md](leaders.md)、[secretary.md](secretary.md)、[approval-card.md](approval-card.md)

## 1. 目标

在聊天室里完成验收裁决：看证据、追问、通过或打回。验收房**仍是 per-leader 的房间 / room / site**，不因 CR-003 改成全局验收列表，也不并入会议。

## 2. 房间定义（CR-003 修订）

| 项 | 规则 |
|---|---|
| 归属 | per-leader；不变 |
| 成员 | **boss + 该 leader + secretary**（与 leader room 一致）；secretary 可读、可发言 |
| 不可进入 | niuma（永远不可为验收房成员 / site）；其他 leader 不可 |
| secretary 的职责 | 可参与讨论、按 boss 指令协助；**不拥有/不代持验收卡、不是默认裁决人**；验收裁决仍由 boss 做（或按 boss 明确指令代为代表 boss 操作，审计标注 Secretary 代表 boss） |
| site | 打开/查看验收房不切 site；在验收房发消息才切到该 `acceptance room`；boss / leader 可处自己的验收房；secretary 跟随 boss |
| 无响应/不可用 | niuma 不在验收房 |

## 3. 入口

- Leader 列表该 leader 行标记 `验收`（待裁决时）；
- 该 leader 的 Leader 页房间 tab `验收`（有验收房时显示，可带待裁决标记）；
- 有待裁决验收时，leader 行标 `验收`、验收 tab 带待裁决标记；点击验收 tab 或验收卡进入验收房（打开 leader 默认仍为其 Leader 房间）；
- 深链 `#/leaders/<leaderId>/acceptance`；
- 通知/验收卡点击 → 验收房。

- 会议移出 Leader 页后，Leader 页房间 tab 为 **`Leader 房间` / `验收`**（无会议 tab）；验收不受影响。

## 4. 结构

```
Leader 页
├─ 头部：Brave Alice / 成员（你 · Secretary · Brave Alice）/ site: <boss site>（无身份头像）
├─ 房间 tab：Leader 房间 / 验收*
└─ 聊天时间线：
   ├─ leader 发出的验收卡消息
   │  ├─ 做了什么
   │  ├─ 怎么验证
   │  ├─ 证据（折叠，前 3 条）
   │  ├─ 已知限制
   │  └─ [通过] [打回]
   ├─ Secretary 的补充/追问（独立样式 `Secretary · 代表 boss`）
   └─ 后续聊天消息 + 输入框（可追问 / thread / @）
```

- 验收卡是聊天流中的一条 leader 消息，不是页面级独立卡片；
- 聊天消息文本 / 气泡最大宽度约为消息列宽的 72–78%，不铺满整列；boss 消息右对齐且同比例（卡片保留自身更窄上限，且不超过消息列宽）；
- 成员：boss + 该 leader + secretary；niuma 不在本房（不展示、不可被拉入）；
- 头部 `site: <boss 当前 site>` 与顶栏 site pill 同源（见 [secretary.md](secretary.md) §5）；显示的是 boss 当前 site，不是房间自身名字（打开验收房不切 site）。
- composer 的 @ 候选包含 `Secretary` 与该 leader（与 `/skill` 共用的竖排浮层：名字 + 角色 / 描述，可滚动、hover / active、↑↓、Enter、Esc）；输入 `/` 或在词首输入 `/skill` 打开该 leader 已选 skills 的竖排候选（skill id + description），选中插入 `/skill-id` token；**只有 boss 的 @ 会触发 secretary**，leader 的 @ 只是提及；验收裁决由 boss 操作。

## 5. 验收流程（保持原流程）

1. leader 完成自验，在验收房提交验收卡（`submitted`）；
2. boss 看证据、追问；**通过**或**打回**；
3. 通过：需求关闭、leader 的团队停止（按原逻辑）；验收房关闭；
4. 打回：必须选原因分类 + 可选说明；leader 收到，继续修改；验收房关闭；
5. 关闭回退：**仍在验收房的 boss / leader 回到该 leader 的 Leader 房间（原流程）**；不在验收房的成员保持当前 site；secretary 跟随 boss；
6. 验收 tab 消失；该 leader 进入 Leader 房间继续聊；如需再次验收由 leader 重新发起。

- 「通过」二次确认（沿用原流程）：`验收通过后需求将关闭，leader 的团队会停止。`
- 「打回」必选原因分类 + 可选说明（沿用原流程）。
- 验收关闭/回退是原有流程，不因 CR-003 改成回会议或全局列表；会议关闭规则不适用于验收房。

## 6. 状态矩阵

| 状态 | 触发 | 界面 | 可用操作 |
|---|---|---|---|
| 待裁决 | submitted | 验收卡 + 聊天 + 输入框；`通过` / `打回` 可用 | 通过 / 打回 / 追问 |
| 未读 | 不在验收房时收到新消息 | leader 行 / 验收 tab 未读点；进入验收房并看到消息后清读 | 查看 / 追问 |
| 裁决中 | 点击通过/打回并确认 | 按钮 loading；禁用重复 | 等待 |
| 已通过 | accepted | 验收房关闭；回 Leader 房间；tab 消失 | 继续 Leader 房间 |
| 已打回 | rejected | 验收房关闭；回 Leader 房间；tab 消失 | 继续 Leader 房间 |
| 已关闭后直达 | 深链/返回 | 验收房不可再进入：深链回落到该 leader 的 Leader 房间，提示 `验收已裁决` | 在 Leader 房间继续聊 |
| 证据失效 | 链接打不开 | 卡片内警示 `部分证据无法打开，建议打回并说明。` | 仍可通过/打回 |
| 载入 | 打开/刷新 | 骨架 | 等待 |
| 错误 | 加载失败 | 错误块 + `重试` | 重试 |
| 裁决失败 | 接口失败 | 行内错误 + 重试；仍待裁决 | 重试 |
| secretary 无响应 | stalled | 不阻塞 boss 裁决；提示 | 继续/重试 |
| niuma 试图进入 | 非成员 | 不可见 / 无权 | — |

## 7. 交互要求

### 7.1 入口 / 退出

- **进入**：验收 tab；leader 行 `验收` 标签；通知/验收卡；深链 `#/leaders/<leaderId>/acceptance`；有待裁决验收时从验收 tab / 验收卡进入验收房；
- **退出**：切 tab 回 `Leader 房间`；返回 Leader 列表；顶部导航；手机返回；
- 打开/切换/退出验收房**不改变 site**；只有发消息、裁决关闭回退等会改变 site。

### 7.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 通过（主） | 验收卡 `通过` → 二次确认 `确认通过` | 需求关闭、团队停止；验收房关闭、回 Leader 房间 |
| 打回（主/危险） | 验收卡 `打回` → 原因分类必选 + 说明可选 → 确认 | 验收房关闭、回 Leader 房间；leader 收到 |
| 展开证据 | 证据行/`展开全部` | 展开证据列表（默认前 3 条） |
| 追问 / @ | 输入框 + 发送 / @ 候选（含 Secretary、leader；竖排） | 发消息；boss 消息触发 site → 验收房 |
| Skill 候选 | 输入 `/` 或 `/skill`；竖排（skill id + description） | ↑↓ 选择、Enter 选中、Esc 关闭；插入 `/skill-id` token |
| 展开 thread | 消息 thread 入口 | 线程内回复；不切 site |
| 查看证据链接 | 证据条 | 打开链接（新窗口/原窗口按全局规则） |
| 返回 | 头部返回 / tab `Leader 房间` | 回该 leader 的 Leader 房间 |

- 验收卡作为消息卡在时间线中，整卡与按钮命中区分开；按钮 ≥ 40px 高；
- 无「编辑验收卡」「重新打开验收」入口；没有删除/撤销裁决（原流程）。

### 7.3 菜单与快捷键

- `⌘K` 全局搜索（不含验收房；不作为验收入口）；
- Enter 发送、Shift+Enter 换行（IME 组合不发送）；
- 验收确认弹层：`Esc` 取消，焦点初始在 `取消`（安全默认）；
- 无验收专属快捷键；无 `Esc` 直接裁决。

### 7.4 键盘与焦点

- 验收 tab 可 Tab 聚焦 + Enter/Space 切换；验收卡按钮按 Tab 可达（`通过` / `打回`）；
- 确认弹层：焦点移入、focus trap、关闭后回触发按钮；错误 `role=alert`；
- 通过/打回处理中按钮 `aria-busy`；成功后回 Leader 房间，焦点落到房间标题；
- 证据折叠按钮 `aria-expanded`；聊天输入框焦点与聊天规则一致；
- 验收卡可被读屏识别为 leader 的验收提交（标题/状态可读）。

### 7.5 状态矩阵

见 §6。

### 7.6 过渡与自动跳转

- 通过/打回成功 → 验收房关闭 → **回到该 leader 的 Leader 房间**（原流程；不自动去其他页面）；`验收` tab 消失；
- 验收关闭时仍在验收房的 boss/leader → site 回该 leader 的 Leader 房间；secretary 跟随 boss；不在验收房的不变；
- 有待裁决验收时，验收 tab 带标记，点击验收 tab / 验收卡进入验收房；裁决后验收 tab 消失、回该 leader 的 Leader 房间；
- 审批/会议请求等其他卡不在验收房处理。

### 7.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | Leader 页 master-detail 右侧验收房；验收卡在时间线中；验收 tab 在头部 |
| 平板 901–1199 | 同上，可收窄左列；验收卡元素换行 |
| 中屏 721–900 | Leader 页页面栈：列表视图全宽；点击 leader → 全宽房间（含验收 tab，进入验收房），顶部 `返回 Leader 列表`；验收卡元素换行 |
| 手机 ≤720 | 验收房详情（隐藏底部 tab，顶部返回 / tab 切换）；验收卡与证据折叠；通过/打回按钮整行可达；确认以底部弹层/对话框 |

### 7.8 site 变化（本页）

- 打开/查看/切 tab/刷新：**不切 site**；
- 在验收房**发送消息**：boss site → 该 `acceptance room`；secretary 跟随；leader 的 site 不因 boss 普通发言自动切换（沿用原验收流程，不新增强制召回规则）；
- 验收房裁决关闭：**仍在验收房的 boss / leader 回到该 leader 的 Leader 房间**（原流程）；不在验收房的不变；secretary 跟随 boss；验收房不可再进入（深链回落到 Leader 房间）；
- secretary 可处验收房（= boss site 时）；niuma 永不处验收房；
- 其他角色（leaders/niuma）不因验收消息改变 site。

### 7.9 角色差异

- **boss**：唯一有裁决按钮的 UI 角色；可看证据、追问、通过/打回。
- **secretary**：验收房正式成员；可读可发言（独立 `Secretary · 代表 boss` 样式）；可按 boss 指令协助/代表操作，但**不拥有/不代持验收卡、不是默认裁决人**；不因发言改变 site。
- **leader**：验收房成员（自己）；提交验收卡、回应追问；可处验收房；不能自己裁决。
- **niuma**：不可进入验收房、永不处于验收房；不出现在本房成员列表。
- 其他 leader：非成员，不可见/不可进。

### 7.10 失败与重试

- 加载失败：错误块 + `重试`；
- 通过/打回失败：弹层/行内错误 + 重试；验收仍待裁决，不关闭房间、不切 site；
- 证据失效：卡片内警示，不阻塞裁决（可打回并说明）；
- 断网：顶部离线条，裁决/发送禁用或排队，重连后同步；
- 非成员直达：无权提示 + 返回 Leader 房间，不泄露内容。

## 8. 文案

- 通过确认：`验收通过后需求将关闭，leader 的团队会停止。`（按钮 `取消` / `确认通过`）
- 打回：`请说明需要修改什么，leader 会收到。`
- 证据失效：`部分证据无法打开，建议打回并说明。`
- 已裁决：`验收已裁决`
- 空/无验收：`这个 leader 现在没有待裁决的验收。`（验收 tab 不显示）
- 错误：`验收加载失败，请重试。`、`裁决失败，请重试。`

## 9. 验收标准

- 验收房仍是 per-leader 房间（`#/leaders/<leaderId>/acceptance`），流程与 CR 前一致：leader 提交 → boss 通过/打回 → 关闭回该 leader 的 Leader 房间。
- 成员为 boss + leader + secretary；secretary 可在验收房读/发言且样式独立；niuma 不在验收房；secretary 不拥有/不代持验收卡/不是默认裁决人。
- 打开验收房不切 site；在验收房发消息 → boss site 切到该 acceptance room、secretary 跟随；关闭时仍在验收房的 boss/leader 回该 leader 的 Leader 房间。
- 通过需二次确认；打回需原因分类；证据默认折叠；错误可重试。
- 手机与桌面功能一致。
- 验收房头部无身份头像；composer 的 `@` 与 `/` `/skill` 候选共用竖排浮层（名字 + 角色 / 描述；skill id + description），范围同该 leader 已选 skills；选中后插入 token。
