# 信息架构

> 版本：v1.16（2026-12-15，CR-003 后目标结构）。[`diagrams/product-map.svg`](diagrams/product-map.svg) / `product-map.png` 已按 CR-003 重绘（Leader / 会议 / 项目 / 设置、秘书入口、boss room、site、全局会议、文档知识）；细节以本文与 [27-site-and-rooms.md](27-site-and-rooms.md) 为准。

*图：一级入口为 Leader、会议、项目、设置；交互发生在房间里，秘书是 boss 的固定入口。*

## 1. 核心模型

- **角色**：boss / secretary / leader / niuma。boss 通过 **SECRETARY** 对接所有 leader（[26-secretary-role.md](26-secretary-role.md)）。
- **核心对象是 leader**：boss 按 leader 组织需求与验收；会议按全局会议组织（可以多 leader）。
- **需求级白板**：一个需求一块白板，所有会议共享；多页（范围/方案/风险/待讨论），代表当前最新决议。
- **交互载体是房间**：boss room、leader room（Leader 房间，旧称直聊）、office room、meeting room、acceptance room 都是房间，共用同一套聊天界面：
  - leader room（Leader 房间）：boss + leader + secretary；审批 / 知会仍是时间线里的消息卡；
  - meeting room：讨论 +（仅当会议关联需求时）该需求白板；无关联需求只讨论；
  - acceptance room：首条 leader 消息即验收卡；
  - 可执行的动作不同（白板节点操作、通过 / 打回验收、会议 close）。
- **每个 agent 都有 site（当前所在房间）**：site 只决定实时投递；读 / 写权限看 room membership（[27-site-and-rooms.md](27-site-and-rooms.md)）。

## 2. 一级导航

```
Leader（默认首页）
会议
项目
设置
```

- 手机底部 4 个 tab：Leader / 会议 / 项目 / 设置；
- 没有独立的「未决卡」页面或「聊天」页面；没有通知中心；
- **Cmd+K 仍是全局搜索**，不与秘书入口冲突；
- 秘书不使用 Cmd+K 入口，固定在 Leader 列表顶部（所有 leader 之前）。

## 3. Leader 页

### 左侧列表

自上而下：

1. **秘书 tab**（固定，所有 leader 之前）：打开 boss room（`#/secretary`）；有未读点；不是 leader row，不参与排序，不需要搜索；手机同样在列表顶部；
2. 每个 leader 一行：name / name-slug / runtime & node / 小状态图标（idle / working / meeting / stopped；`title` + 行 `aria-label` 承载状态，行内不显示英文状态文案）/ 最后一条消息预览（最后一条是卡则带标签）；`meeting` 只表示真的在开放 meeting room；
   - 有未决卡的 leader 在前；room 时间线展示全部未决卡；列表只显示最新一条预览；只有知会也显示；
   - 桌面 >900：点击 leader / Secretary 行只更新选中与 URL、列表保持展开（右侧窄栏）；点击 / focus 右侧房间才展开（宽度动画）；721–900：页面栈，列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`；mobile：点击进入房间详情。

### 右侧：房间

顶部：

- 房间头部：对象（leader 或 boss room）名称、runtime、状态；成员 / `site` 行；
- **房间切换**：Leader 房间（`#/leaders/<leaderId>/direct`）/ 验收（`#/leaders/<leaderId>/acceptance`，有验收时）；验收进行中时有标记；
- 会议不再出现在 leader 页；从全局「会议」导航进入。

中部：

| 房间 | 内容 | 动作 |
|---|---|---|
| boss room | boss + secretary 持久对话；秘书汇报与交付收件箱 | 发消息、@secretary、查看历史 |
| Leader 房间（leader room） | boss + leader + secretary 三人聊天；审批 / 知会作为消息卡 | 同意 / 拒绝审批；@secretary |
| 验收（acceptance room） | 聊天流；首条 leader 消息是验收卡 | 通过 / 打回 |

下部：**同一个聊天时间线 + 输入框**，所有房间共用。

### 房间生命周期

- boss room / leader room / office room：持久，不关闭；
- Leader 房间（leader room）：创建 leader 时即存在，成员 boss + leader + secretary；
- 会议：leader 在 Leader 房间发起 meeting request → boss 确认 → 创建 meeting room → 全局会议列表出现 → 全员自动进入（boss 前端自动跳转 `#/meetings/<meetingId>`）→ boss / secretary 结束 → 房间只读保留；不挂在 leader 页；
- 验收：leader 提交 → 出现在该 leader 的「验收」tab → boss 裁决 → 通过 / 打回 → 房间关闭，回到 Leader 房间；
- 验收关闭后深链回落到该 leader 的 Leader 房间。

## 4. 会议页（全局）

- 一级导航「会议」（`#/meetings`）：所有会议列表（可多 leader），分 `待你确认` / `进行中` / `已结束` 三段：
  - `待你确认`：pending meeting request 卡片，按钮去对应 leader 的 Leader 房间确认；
  - `进行中`：open 的会议；
  - `已结束`：closed 的会议（只读历史）；
- 列表字段：标题、参与人、状态（open / closed）、创建时间、关联项目（可选）；
- 点击进入 meeting room（`#/meetings/<meetingId>`）；关闭的会议仍保留可查看历史（只读）；
- 会议房间结构：讨论时间线 + 输入框；关联需求时显示该需求共享白板；无关联需求只有讨论；
- 关闭入口只对 boss 显示 / 开放（leader 不显示）；leader 只能在 Leader 房间里发起 meeting request；
- 从 leader 的 Leader 房间确认会议成功后 boss 前端自动跳转到会议房间；
- 详细见 [`screens/meetings.md`](screens/meetings.md)、[`screens/meeting-room.md`](screens/meeting-room.md)。

## 5. 页面地图

```
Leader（默认）
├─ 秘书 tab → boss room（#/secretary）
└─ 选中 leader
   ├─ 房间切换（Leader 房间 / 验收）
   ├─ 房间内容（白板 / 验收卡 / 消息卡）
   └─ 聊天时间线 + 输入框
会议（#/meetings）
├─ 待你确认（meeting request）
├─ 进行中
├─ 已结束
└─ 会议房间（#/meetings/<meetingId>：讨论 + 关联需求白板）
项目
├─ 项目列表
└─ 项目详情
   ├─ 需求列表（桌面 tree / mobile 卡片）
   ├─ 需求详情
   ├─ 需求白板
   └─ 知识库文件树 / 文件阅读
设置
├─ SECRETARY（runtime / model / provider / system prompt / skills / 状态 / 重置会话 / site / 执行节点）
├─ 访问（token）
├─ Agent 运行时
├─ Agents
├─ 执行节点
├─ 提示词（平台介绍 / leader / niuma / secretary 通用职责）
├─ Skills 仓库
├─ 通知
├─ 外观 / 语言
└─ 关于 / 版本
```

### 页面职责

| 页面 | 回答什么问题 | 默认看到什么 |
|---|---|---|
| Leader | 秘书有什么汇报？哪些 leader 需要我？当前房间谈到哪了？ | 秘书 tab + leader 列表 + 房间（聊天为主线） |
| 会议 | 有哪些会议？哪场要进？ | 全局会议列表（待确认 / 进行中 / 已结束） |
| 项目 | 这个项目做到哪了 | 项目 / 需求状态、知识库 |
| 设置 | 实例怎么配 | Secretary、token、runtime、通知、外观、风格 |

## 6. 导航与深链

- 秘书 / boss room：`#/secretary`；
- Leader 房间：`#/leaders/<leaderId>/direct`、`#/leaders/<leaderId>/acceptance`；会议不再有 per-leader 深链；
- 会议：`#/meetings`、`#/meetings/<meetingId>`；
- 需求详情：mobile 使用 `#/projects/<projectId>/requirement/<requirementId>`；PC 桌面为右侧面板状态（刷新回概览，暂未做桌面深链）；
- 知识库文件：`#/projects/<projectId>/knowledge/<fileId>`；
- 验收关闭后深链回落到该 leader 的 Leader 房间；会议关闭后仍可从会议列表打开（只读）；
- 无 token / 失效 token 跳访问页。

## 7. 响应式

- 手机与桌面功能完全一致；
- 桌面 >900：全局左导航 + leader 列表 / 房间 master-detail；点击 leader / Secretary 更新 URL 并保持列表展开（窄栏），点击/focus 右侧才展开（宽度动画）；
- 721–900：Leader 页页面栈（列表全宽 → 点击 leader / Secretary 全宽房间 + 顶部 `返回 Leader 列表`）；其余页面沿用桌面 shell；
- 手机：页面栈；列表 → 房间详情（contextbar 返回）；底部 4 tab：Leader / 会议 / 项目 / 设置；
- 会议按宽度三套：≥1200 分栏、721–1199 浮层、≤720 页面栈 + tabs；
- 秘书 tab 在桌面与手机列表最顶部；
- site：桌面顶栏 `site: <boss site>` pill、手机顶栏 `site` 图标 → 「在场」面板；房间头 `site: <boss site>`（[`screens/secretary.md`](screens/secretary.md)）。

## 8. 主题、语言、PWA、风格

- 暗色模式（跟随系统 + 手动）；
- 中文 / 英文；
- PWA；
- 浏览器通知默认开启（不做通知中心）；
- UI 风格已收敛为「简报台」，不再提供风格切换。

## 9. 已定交互

- 多项目切换只在「项目」页内进行，顶部不设全局项目切换；
- 知会-only leader 默认显示；
- 手机底部 4 tab；
- 未决卡不是独立页面，而是 leader 房间列表里由卡片消息派生的状态；
- 会议不挂在 leader 页；全局会议导航；
- 秘书固定在 Leader 列表顶部（非 Cmd+K）；
- 打开 / 查看 / 搜索都不切 site，发消息才切；site 可处与切换规则见 [27-site-and-rooms.md](27-site-and-rooms.md)。
