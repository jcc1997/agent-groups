# 秘书与老板房（Secretary / Boss room）

- 页面 ID：`secretary`（老板房；入口为 Leader 页顶部固定「秘书」tab）
- 路由：`#/secretary`（支持深链直达老板房）
- 版本：v2.0（2026-12-15，CR-003）
- 状态：初稿（CR-003 A–G 已关闭；原型已覆盖秘书 tab / 老板房 / 顶栏 site pill / 在场面板）
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[27-site-and-rooms.md](../27-site-and-rooms.md)、[leaders.md](leaders.md)、[onboarding.md](onboarding.md)、[settings.md](settings.md)、[meeting-room.md](meeting-room.md)
- UI 文案与辅助标签以 [prototype-ui-spec.md](../ui-design/prototype-ui-spec.md) 为准（布局负责解释；本文只记功能、字段与必须保留的文案意图）

## 1. 目标

- Secretary = BOSS 的幕僚长：全局唯一、全权代表 boss 对接 leader、起草 prompt、控会与纪要、汇总与汇报。
- 老板房（boss room）是 boss 与 secretary 的**持久房间**，也是秘书的主入口和交付收件箱：boss 在这里下指令，secretary 在这里汇报任务完成。
- 本页同时定义全局的 **site 展示规范**：每个 agent 任何时刻都有且只有一个 site；在场面板让 boss 看到 Secretary 与全部 leader 现在在哪（Boss 自身 site 由顶栏 / 房间头承载；niuma 不在该面板展示）。

## 2. 术语（与 CR-003 / 27-site-and-rooms 对齐）

| 术语 | 含义 | UI 称呼 / `site:` 标签 |
|---|---|---|
| `site` | `currentRoomId`：agent 当前所在 room；同一时间只有一个；没有 away / 外派 / followBoss 状态 | 顶栏 `site: <label>`、在场面板每行 `site: <label>` |
| boss room | boss + secretary，持久 room | UI「老板房」；`site` 标签 `boss room` |
| leader room | boss + leader + secretary（固定三人） | UI tab「Leader 房间」；`site` 标签 `<leader 名> room` |
| office room | leader + niuma 的工作房间；boss 不是成员 | UI「办公室」（不出现在 boss 的 room tab）；`site` 标签 `<leader 名> office room` |
| meeting room | 会议成员（boss + secretary + 被邀请 leader，必要时 niuma）；会议关闭后只读 | UI「会议房间」；`site` 标签 `meeting room · <会议标题>` |
| acceptance room | per-leader 的验收房（boss + 该 leader + secretary；niuma 不可） | UI tab「验收」；`site` 标签 `acceptance room · <leader 名>` |

- site 标签沿用原型 `siteLabel()`（`siteLabel()` 生成的短标签（`room` 名 + leader 展示名，如 `Brave Alice room`），mono 字体展示）；中文释义依次为 老板房 / `<名>` 的 leader 房 / `<名>` 的办公室 / 会议房 / 验收房。
- `currentRoom` / `currentRoomId` 与 `site` 同义；文档统一用 `site`。
- 房间 `kind` 与 UI tab 名不是一一对应：leader room 的 tab 文案为「Leader 房间」，boss room 通过 Leader 列表顶部固定「秘书」tab 进入。

## 3. 入口与导航

### 3.1 秘书 tab（唯一全局入口）

- 位置：**Leader 页左侧列表最顶部、所有 leader 之前**，与 leader 列表同容器但固定置顶；桌面与手机一致。
- 它**不是 leader row**：
  - 不参与 leader 排序、不占 leader 计数（`Leaders 04` 只数 leader）、不出现在 leader 搜索/筛选结果里；
  - 不显示 leader 的「审批/验收」未决卡标签，没有 leader 草稿/leader 配置入口；
  - 永远置顶，即使本次只有 1 个 leader 或 0 个 leader。
- 行内容（沿用原型 `SecretaryRow`）：

  | 元素 | 内容 |
  |---|---|
  | 头像 | Secretary 专属唯一头像：独立资产 `jelly-secretary.svg`，不与 leader 共用（seed 固定 `secretary`）；所有 Secretary 头像渲染（列表行、老板房消息、Leader / 会议 / 验收消息、在场面板、会议列表参与人、会议房成员、Settings → Secretary 身份行、Onboarding 06 预览）统一使用；列表行 / 聊天消息头像 32px；**老板房头部 / 手机 contextbar 无头像**；右上角未读红点 |
  | 名称 / 角色 | `<secretary.name>`（默认 `Old Humpy`）+ slug `secretary`（mono 小字）；同一行展示状态图标 |
  | 状态 | 小状态图标（idle / working / meeting / stopped 四态，与 leader 行同一套）；图标 `title` 给出状态名，状态计入行 `aria-label`；行内不显示状态文案；`随行` 不是 site 状态，房间头 / contextbar 不再显示状态 Tag |
  | 次行 | `<runtime> · site: <boss site>`（site 随 boss 实时变化，可由 `siteLabel()` 生成） |
  | 说明 | 行只保留名称 / 角色 / 状态图标 / runtime + site meta；不放非状态 badge、静态角色描述或身份介绍 |
  | 选中态 | 当前在老板房时整行选中高亮（外部 gap indicator） |

- 点击 / Enter / Space → `#/secretary` 打开老板房；只打开不切换 site；进入老板房时一级导航仍高亮「Leader」，在场面板不改变导航高亮。桌面 >900 点击后 URL 跟随 Secretary，列表保持展开（右侧窄栏）、不收起；点击右侧房间才展开（宽度动画）。721–900 / 手机进入全宽老板房详情（721–900 顶部 `返回 Leader 列表`）。
- 未读：老板房有未读时头像右上角红点（有计数时显示数字，99+ 封顶），`aria-label="Secretary 有未读消息"`；进入老板房并看到消息后清读。agent 在别处（leader room / meeting room）的发言若 boss 不在该 room，只进 backlog，不额外在秘书 tab 上显示/推送为未读（遵循房间未读规则）。
- **Cmd+K 仍是全局搜索**，不是秘书入口；搜索分组不含 secretary，也没有 `⌘K` 之外的秘书快捷键（后续如有再加）。
- 没有秘书的升级实例：该 tab 仍在顶部，显示 `还没有秘书` + `创建秘书`（一次性，见 §6）。正常状态下不出现新建/删除/多实例入口。

### 3.2 其他入口

- 顶栏 `site:` pill → 在场面板（§5），不属于秘书入口；
- 深链 `#/secretary`（浏览器返回/刷新/通知点击均可）；
- 老板房通知：沿用全局浏览器通知，点击后跳到 `#/secretary`（不切 site）；
- 设置 → Secretary（配置与状态，见 [settings.md](settings.md)）。
- 手机底部 4 tab 为 Leader / 会议 / 项目 / 设置（Leader 根页显示；进入老板房详情后隐藏底部 tab，顶部返回 Leader 列表）。

## 4. 老板房（Boss room）

### 4.1 布局（桌面）

```
┌─ 顶栏：品牌 … 已连接 [site: boss room ▾] 搜索 主题 设置 ─────────────┐
│ Leader                                      ＋ 创建 leader          │
├────────────────────┬─────────────────────────────────────────────────┤
│ [Old Humpy] Secretary [icon] │ Old Humpy [Secretary]           site: boss room │
│ DSH · site: boss room      │                                                 │
│ ── Leaders 04 ──           │  Old Humpy  09:28  早上好。…                    │
│ [Brave Alice]…               │  你（Boss） 09:31  帮我看下 Brave Alice 的进度      │
│ [Calm Oscar]…               │  Old Humpy 正在整理…                            │
│                            │  [输入框：对 Secretary 说点什么…]          [发送]│
└────────────────────┴─────────────────────────────────────────────────┘
```

- 桌面 >900 复用 Leader 页的 master-detail 壳：左列 = 秘书 tab + leader 列表；右侧 = 老板房。
- 桌面 >900：点击左列 leader 行切到该 leader 的 Leader 房间，但保持列表展开（右侧窄栏）；点击左列秘书行（含已选 Secretary）只更新 URL 到 `#/secretary` / 选中态，列表保持展开（窄栏），不收起列表；点击右侧房间后右侧才展开（宽度动画）；收起为图标栏时同样保留 `Leaders 04` 标题块与全部行的纵向位置，并在 avatar 下方显示 name、行右上角显示状态图标（不改 avatar / 行高；0.32s 前半程保持、后半程淡入 / 淡出）；初始进入老板房时右侧展开。
- 721–900：Leader 页页面栈；列表视图全宽；点击秘书行 → 全宽老板房，顶部 `返回 Leader 列表`；不显示左右分栏，也不是列表在上、房间在下的堆叠。
- 右侧整列属于老板房，不出现「Leader 房间 / 验收 / 会议」等房间 tab（秘书没有 leader 房间 tab）。
- 移动端：Leader 列表顶部点击秘书 tab → 老板房详情页（隐藏底部 tab，顶部返回 Leader 列表）；**不再显示房间内身份头**，由 contextbar 承载名称与次行 `Secretary`（无头像、无状态；详见 §4.2）。

### 4.2 头部

- 标题 **`<secretary.name>`（默认 `Old Humpy`）** + **一个**角色 Tag `Secretary`；**无身份头像、无状态 Tag**（`随行` / `工作中` / `已停止` 等状态不贴在房间头）；不再放额外 badge、重复角色标签或身份信息；
- 名称是展示名，类似 leader；可创建/设置中修改与 refresh（见 [28-agent-naming.md](../28-agent-naming.md)），不改变 role / site / 审计；
- **已删除** kicker / 引导段 / 身份副标；头部只保留名称 + 一个角色 Tag + `site:`；状态只在列表行状态图标与 Settings 状态中呈现；
- 右侧：`site: <boss 当前 site>`（与顶栏 pill 同源实时更新）；
- 成员：boss + secretary 两人；头部不另列成员，也不写身份副标 / 说明段；
- 配置入口：设置 → Secretary；本页不重复放配置表单，也不提供删除/新建。
- **移动端**：房间内 `.boss-room-head` 隐藏，避免与 contextbar 重复；contextbar = 返回 + 名称 + 次行 `Secretary`（无头像、无状态）+ `site:`；顶栏 `site` 按钮保留。

### 4.3 时间线

- 消息按时间正序；自动滚到底；browser 新消息到达时若用户在底部则自动跟随，否则显示「有新消息」按钮（沿用聊天通用规则）。
- **消息最大宽度**：消息文本 / 气泡 `max-width` 约为消息列宽的 72–78%，不铺满整列；boss 消息右对齐且沿用同一比例；老板房 / Leader 房间 / 会议 / 验收一致。
- 作者样式：
  - 秘书消息：独立 author 样式，作者名 = `secretary.name`（默认 `Old Humpy`），角色标签 `Secretary` / `幕僚长`，可带 `代表 boss` 标识；配色与专属头像和 boss、leader 区分；`authorKind=secretary`，不伪装 boss；
  - boss 消息：`你` / `Boss`；
  - 系统/通知卡沿用聊天卡样式（如房间创建等）。
- 秘书汇报任务完成就是普通消息（可带会议/项目/需求/知识库链接），**不新增「收件箱」或「汇报」专用卡片/表单**；老板房就是收件箱本身。
- 空态（无消息）：**不写 kicker / 引导段 / 副标**；空态最多一句现状 + 输入框（文案以 prototype-ui-spec 为准）。
- 消息历史持久保存；刷新/重进/重连后仍在。

### 4.4 输入框与发送

- 多行输入；placeholder：`对 Secretary 说点什么…`（去掉 `（⌘K 仍是搜索）` 结构说明）；
- Enter 发送，Shift+Enter 换行；输入法组合中按 Enter 不发送；
- 空白输入发送按钮禁用；有文本/图片可发送；
- 支持图片附件（沿用聊天输入框）；支持 `@秘书`（候选仅 Secretary；普通消息不强制 @，直接说就是对秘书说）；输入 `/` 或在词首输入 `/skill` 打开 secretary 已选 skills 的竖排候选（skill id + description），选中插入 `/skill-id` token；
- **无快捷指令**：老板房不显示快捷 prompt chip / 建议 chip（消息少或空态时也不显示）；产品不提供快捷 prompts；输入区只有输入框 + 发送（无 helper label）；
- **发送 = site 切换点**：若 boss 当前 site 不是 boss room，发送成功后 boss site → boss room，secretary 立即跟随 → boss room；若本来就在 boss room，无变化。
  - 当 boss site ≠ boss room 时，输入区上方显示轻提示：`发送后你的 site 将切到 boss room`；发送后消失，顶栏 pill、房间头 `site:`、在场面板同步刷新（不弹 modal，不要求确认）。
- 发送中：消息先上屏（pending/发送中）；失败：气泡旁「发送失败 · 重发」+ 保留原文/图片；重发成功再走 site 规则；失败不切 site。
- secretary 状态：
  - `工作中`：输入可用，发出后显示 `<secretary.name> 正在整理…`（typing，`role=status`，`aria-live=polite`）；
  - `随行`（idle）/`休眠`（sleep）：可发送；sleep 时消息唤醒（shows 工作中），输入不阻塞；
  - `已停止`（stopped）：输入框禁用 + 提示 `秘书已停止。去 设置 → Secretary 启动后再发消息。`（链接到 `#/settings/secretary`）；历史只读可看，不显示发送按钮；
  - `无响应`（stalled）：可发送但显示「秘书暂时没有响应，消息会排队」提示；沿用 leader 无响应提示与重试。
- 草稿按 room 持久化（老板房单独一份），切到 leader / 会议 / 设置再回来不丢；刷新仍保留。

### 4.5 @ 与触发（房间内）

- 老板房：boss 每条消息都是对秘书说的，不需要 @；输入 `@` 只出现 Secretary 一个候选（与 `/skill` 共用竖排候选浮层，行 = 名称 + 角色 / 描述）。
- leader room / meeting room 里秘书是正式成员（author 样式同上）：
  - composer 的 @ 候选包含 `秘书`（竖排，名称 + 角色 / 描述）；`/` 或 `/skill` 打开 secretary 已选 skills 的竖排候选（skill id + description）；
  - **只有 boss 的 @ 触发秘书**（被拉起/唤醒回应）；leader 的 @ 只当普通提及，不召唤秘书；
  - boss 在 leader room 发任何消息都会强制召回该 leader（不依赖 @）；
  - meeting room 里 boss 或 secretary 的 @ 可强制召回任何当前会议成员（leader / niuma）到 meeting room；不会拉非成员入会；leader 的 @ 不触发；
  - 秘书被 @ 或按 boss 口头指令去其他 room 办事时，**site 不变**（始终 = boss site），它通过 room 读写工具在别处读/发言。
- 秘书不能自行判断「会开完了」就关会（workflow 约束，不是 UI 禁用）；会议关闭按钮/能力见 [meeting-room.md](meeting-room.md)。

### 4.6 未读与汇报

- 未读来源：boss 不在老板房时 secretary 在老板房发出的消息；进入老板房并展示消息后清读。
- 老板房里 secretary 的汇报、会议纪要链接、知识库链接按普通消息展示；点击链接走对应页面（不切 site）。
- 不设置「秘书离家 / 外派」状态或 banner；秘书的 site 始终与 boss 一致。

### 4.7 知识 / 记忆（无 DB 记忆 UI）

- 长期知识是自由目录 + 纯文档，不建 DB 记忆表；秘书的个人目录为 `data/knowledge/agents/<secretaryId>/`（复用 agent 目录，不存在 `knowledge/secretary/`；open items / leader briefs 等由 `secretary-duty` 约定）；
- boss 偏好目录：`data/knowledge/boss/`（secretary 写；boss + 所有 leader 读）；
- 项目知识 / 需求白板在项目下（`data/projects/<projectId>/knowledge/`、需求白板 markdown 页）；会议纪要可在关联项目/需求时写入其知识库；
- 本页不提供记忆条目 CRUD UI；查看走数据目录或项目页知识库文件树（见 [settings.md](settings.md) §7、[project-requirement.md](project-requirement.md) §8）；重置会话不清这些文档。

## 5. Site 展示规范（全局）

### 5.1 展示位置（原型已实现，三处）

1. **顶栏 site pill（桌面）**：全局顶栏右侧、连接状态旁，常显 `site: <boss 当前 site>` 的可点击按钮，带 site 图标与下拉箭头；title/aria 含「查看 Secretary 与 leader 的 site」。点击打开「在场」面板。
2. **手机顶栏 `site` 按钮**：顶栏 site 图标 + `site` 文案，`aria-label="查看在场位置：site: <boss site>"`；点击打开同一「在场」面板（手机为全屏浮层，可滚动）。
3. **房间头 `site:`**：boss room / leader room / meeting room / acceptance room 的房间头部都显示 `site: <boss 当前 site>`（与顶栏同源），实时变化；**这是 boss 当前 site，不是房间自身名字**（打开/浏览房间不切 site，所以可能显示「别的房间」）。
4. 辅助：秘书 tab 次行显示 `site: <boss site>`；团队（leader-config → 团队）的 niuma 行显示各自 `site:`。

> 每个 agent 都有 site；**在场面板只列 Secretary → 全部 leader 的 `site:`**（见 §5.2），不列 `你（Boss）` 行，也不列 niuma 行。没有「在场/不在场」二元状态，只有 site 指向哪个 room。

### 5.2 「在场」面板（SitePanel）

- 打开：桌面点顶栏 `site:` pill；手机点顶栏 `site` 按钮。
- 形态：`role=dialog` `aria-modal=true`，标题 `在场`；**无 kicker、无说明段、无 `Boss 当前 site` 区块、无页脚说明 / 计数**；桌面为带遮罩的浮层/侧栏，手机为全屏浮层，可滚动。
- 列表（顺序固定）：`Secretary` → 各 leader（先 Secretary，再全部 leader）。不列 `你（Boss）` 行，也不列 niuma 行。每行：头像（+ 在线点）+ 名称 +（仅需消歧时出现的）角色标签 + `site: <label>`；Secretary 行在 busy 时显示 `工作中`；无 `away` 文案。
- 列表直接承担解释：不需要引导句或 footer；打开 / 关闭面板不改任何 site。
- 关闭：Esc、点遮罩、右上关闭按钮；焦点自动回到触发 pill；打开/关闭面板不改变任何 site。
- 实时：面板打开时 site 变化也即时反映；不要求手动刷新。
- 面板为只读总览，不提供「把某人叫过来」的操作（强制召回由 boss 在房间里发消息 / @ 触发，或指挥秘书执行）。

### 5.3 site 标签（原样展示）

| room | `site:` 标签（`siteLabel()`） |
|---|---|
| boss room | `boss room` |
| leader room | `<leader 名> room`（如 `Brave Alice room`） |
| office room | `<leader 名> office room` |
| meeting room | `meeting room · <会议标题>` |
| acceptance room | `acceptance room · <leader 名>` |

- 文案以原型 `lib/sites.ts` 为准；`site:` 前缀与标签之间保留一个空格。
- 未知/空 site：显示 `site: —` 并保留上一有效值，不显示空字符串（数据异常兜底）。

### 5.4 site 切换矩阵（谁、什么动作会改变 site）

| 动作 | boss site | secretary site | 其他角色 |
|---|---|---|---|
| 打开秘书 tab / 老板房 / 任意房间 / 深链 / Cmd+K / 搜索结果 | 不变 | 不变（= boss） | 不变 |
| 停留在 Leader 列表 / 项目 / 会议列表 / 设置等非房间页面 | 保持上一次 site | = boss site | 保持 |
| 在老板房发消息 | → `boss room` | 跟随 → `boss room` | — |
| 在 leader room 发任何消息 | → 该 `leader room` | 跟随 | 该 leader 被强制召回 → 该 `leader room` |
| 在验收房发消息 | → 该 `acceptance room` | 跟随 | 验收房流程不变（见 [acceptance-room.md](acceptance-room.md)） |
| 会议创建（boss 确认会议请求 / 秘书按 boss 指令发起） | → 该 `meeting room` | 跟随 | 所有会议成员自动 → 该 `meeting room`，记录 `preMeetingSiteId` |
| meeting room 里 boss/secretary @ 某会议成员 | 不变（发送本身已切到 meeting room） | 跟随 | 被 @ 成员被强制召回 → 该 `meeting room` |
| 会议关闭 | 仍在 meeting room → 回 `preMeetingSiteId`；已强制召回离开 → 保持当前 site | 跟随 boss | 仍在 meeting room → 回 `preMeetingSiteId`；已离开 → 保持当前 site |
| boss / secretary 找 leader（@ 或工具触发） | 按发送/进入规则 | 不变（= boss） | 目标 leader 被强制召回 → 其 leader room |
| 秘书在别处 room 用工具读/发言 | 不变 | **不变**（仍 = boss site） | 不因秘书读写而改变 |
| 显式 `room_enter` | → 目标 room | 跟随 | 该 agent 自己 |
| 刷新 / 重连 | 保持持久化的 site | = boss | 保持 |

- **开页面 ≠ 切 site**；**发消息才切**。顶栏 pill 与房间头 `site:` 必须在切换后立即更新，不要求刷新。
- 一个 agent 同一时间只有一个 site；不存在多 room 并存；不存在 away 状态。
- 非成员不能读/发；site 只决定实时投递，其他 room 进 backlog（权限看 room membership）。
- 会议关闭是唯一会关闭的 room；持久 room（boss / leader / office / acceptance 按原流程）不会让 site 指向已关闭房间。

## 6. 未创建秘书（旧数据 / 升级实例）

- 仅当实例已有旧数据但没有 secretary 时出现；新实例由 onboarding 06 强制创建，不会经过此状态。
- 出现位置：Leader 列表顶部秘书 tab（显示 `还没有秘书` + `创建秘书`）；设置 → Secretary（同文案 + 按钮）。
- 点击 `创建秘书` → 打开**一次性创建流程**（与 onboarding 06 同一表单；可弹层或 `#/secretary/setup`，不切 site）：
  - Runtime（必选；来自就绪 runtime，预选默认）；
  - 模型 / Provider（按 runtime 需要显示；默认继承，可覆盖）；
  - System prompt（预填默认值，可编辑；详细配置之后去 Settings）；
  - Skills（与 leader 相同的统一 skill 选择器；默认选中 `secretary-duty`，可增删）；
  - 没有「跳过 / 稍后」；`取消` 关闭后仍保持未创建状态。
- 提交：按钮 loading + 防重复提交；成功 → 显示完成态（已创建秘书、已创建老板房、已加入 N 个已有 leader 房）→ `进入老板房` 跳 `#/secretary`；失败 → 停在本步，行内错误 + `重试`，不写半成品、不继续。
- 创建动作同时（原子）：建 boss room（boss + secretary）；把 secretary 加入所有已存在 leader room；此后新建 leader room 自动含 secretary。旧的 leader room 在创建前仍是 boss + leader。
- 完成后：本一次性入口消失，只保留 Settings → Secretary 配置；**没有新建/删除/第二个秘书入口**。

## 7. 状态矩阵

| 区域 | 状态 | 触发 | 界面 | 可用操作 |
|---|---|---|---|---|
| 秘书 tab | 正常 | 已创建秘书 | 置顶行 + 状态 + 未读点 | 打开老板房 |
| 秘书 tab | 未读 | 老板房有新消息 | 头像红点（可带计数） | 打开后清读 |
| 秘书 tab | 未创建 | 旧数据无 secretary | `还没有秘书` + `创建秘书` | 一次性创建 |
| 秘书 tab | 秘书停止 | stopped | 状态 `已停止` | 可进房读历史；发送禁用 |
| 秘书 tab | 秘书无响应 | stalled | 状态 `无响应` | 进房提示、重发 |
| 老板房 | 空 | 尚无消息 | 空态最多一句 + 输入框（**无 kicker / 引导段 / 副标 / 快捷指令**） | 发送首条 |
| 老板房 | 载入历史 | 打开/刷新 | 时间线骨架 | 只读等待 |
| 老板房 | 加载失败 | 接口/网络失败 | 错误块 + `重试` | 重试 |
| 老板房 | 发送中 | 已点发送 | 消息 pending | 等回执 |
| 老板房 | 发送失败 | 接口失败 | 气泡错误 + `重发` | 重发（不切 site） |
| 老板房 | secretary 整理中 | 秘书回复前 | typing `<secretary.name> 正在整理…`（aria-live） | 等待/可继续输入 |
| 老板房 | secretary 已停止 | stopped | 输入框禁用 + 去设置启动 | 读历史/去设置 |
| 老板房 | 未读 | 不在房内时收到消息 | 秘书 tab 红点 | 打开清读 |
| 老板房 | 连接断开 | 断网 | 顶部离线条；发送禁用/排队 | 重连后同步 |
| 在场面板 | 正常 | 打开 | `Secretary → 全部 leader` 的 site 列表 | 滚动/关闭 |
| 在场面板 | 无秘书 | 未创建 | 不显示 Secretary 行（或显示「未创建」占位） | 关闭 |
| 创建秘书 | 待填写 | 打开表单 | 默认值回填 | 提交/取消 |
| 创建秘书 | 无可用 runtime | runtime 全不可用 | 提交禁用 + 指引（去接入节点/重试） | 重试/取消 |
| 创建秘书 | 提交中 | 提交 | 按钮 loading | — |
| 创建秘书 | 成功 | 创建完成 | 完成态 + `进入老板房` | 进入 |
| 创建秘书 | 失败 | 接口失败 | 行内错误 + `重试` | 重试/取消 |
| 全局 | 重看引导（已有秘书） | 设置 → 重新查看引导 | onboarding 06 显示已创建、只读 | 下一步 |

## 8. 交互要求

### 8.1 入口 / 退出

- **进入**：Leader 列表顶部秘书 tab（点击 / Enter / Space）→ `#/secretary`；深链 `#/secretary`；通知点击；创建秘书成功后的 `进入老板房`。
- **退出**：点其他 leader → 对应 Leader 房间（只选中，不切 site）；点顶部「Leader」→ Leader 列表；顶栏搜索/设置/项目/会议导航；手机返回 → Leader 列表。
- 退出/刷新/关闭页面**不改变 site**。打开老板房也不改变 site。
- 无秘书时进入的是创建入口，不是空聊天室。

### 8.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 打开老板房（主） | 整个秘书 tab 行可点（≥44px 高） | 路由 `#/secretary`，清未读 |
| 发送消息（主） | 输入框 + `发送` 按钮（≥44×44 触达区）；Enter | 发送；首次发送切 boss/secretary site → `boss room` |
| @秘书 | 输入 `@` 或工具栏 @ | 弹出竖排候选（名称 + 角色 / 描述），键盘可选；仅插入 mention token |
| Skill 候选 | 输入 `/` 或 `/skill` | 同款竖排候选（skill id + description）；↑↓ 选择、Enter 选中、Esc 关闭；插入 `/skill-id` token |
| 查看在场 | 顶栏 `site:` pill（桌面）或 `site` 按钮（手机） | 打开在场面板（不切 site） |
| 查看 Secretary 与 leader 的 site | 在场面板列表 | 只读；滚动查看 |
| 配置秘书 | 设置 → Secretary（次级入口） | 跳设置页对应 section |
| 创建秘书（仅未创建时） | 秘书 tab / 设置 → Secretary 的 `创建秘书` | 一次性创建流程 |
| 重发 | 失败气泡的 `重发` | 重发原消息 |
| 关闭在场面板 | Esc / 遮罩 / 关闭按钮 | 焦点回到 site pill |

- 没有「删除秘书」「新建第二个秘书」入口；老板房不出现 leader 房间 tab、不出现「结束会议」等无关操作。

### 8.3 菜单与快捷键

- `⌘K` / `Ctrl+K`：打开全局搜索（与本页无关，不是秘书入口；搜索不含 secretary）；
- Enter 发送、Shift+Enter 换行（IME 组合中 Enter 不发送）；
- Esc：关闭在场面板；关闭搜索/弹层（通用）；
- 无秘书专属快捷键；面板内无破坏性操作。

### 8.4 键盘与焦点

- 秘书 tab 可 Tab 聚焦、Enter/Space 激活；选中态 `aria-current`/`aria-selected`；
- 进入老板房：输入框可聚焦（不强制抢焦点，若从 tab 进入则焦点落到房间标题或保持触发元素，Tab 顺序：头部 → 时间线 → 输入框 → 发送）；
- 时间线消息可键盘滚动；消息内链接可 Tab 聚焦；
- 在场面板打开：焦点移入面板（首个可聚焦项/关闭按钮），Tab 循环不逃出（focus trap），关闭后焦点回到触发的 site pill；
- 发送失败提示用 `role=alert`；typing 用 `role=status` `aria-live=polite`；未读红点 `aria-label`；
- 新消息提示/加载错误可被读屏感知。

### 8.5 角色差异

- **boss**：唯一使用本页 UI 的角色；可看全部 site；可给秘书下指令；可触发发送切 site。
- **secretary**：agent 身份调用 room 读写/工具，不操作本页 UI；author 样式与 boss 区分（`Secretary · 代表 boss`）；site 始终 = boss site；可在 leader/meeting room 发言但不移动 site；不新增独立 room tab。
- **leader / niuma**：不出现在老板房；leader 的 site 在在场面板可见（leader 可处自己的 leader room / office / meeting / 自己的验收房）；niuma 不在在场面板展示（只可在 office / meeting）。
- 无 leader 时：秘书 tab 仍置顶，老板房可用；leader 列表显示空态（`还没有 leader。先创建一个 leader，或检查 runtime。`）。

### 8.6 状态矩阵

见 §7（含空 / 载入 / 错误 / 禁用 / 未读 / 成功 / 失败）。

### 8.7 过渡与自动跳转

- 点击秘书 tab → 桌面 >900 URL 切到 `#/secretary`、右侧房间切换、列表保持展开（宽度动画保留）；721–900 / 手机进入全宽老板房详情（721–900 顶部 `返回 Leader 列表`，手机 contextbar 返回）；
- 发送消息 → 乐观上屏；成功不弹 toast；site 变化通过顶栏 pill / 房间头 / 在场面板就地更新（不弹全局提示）；
- 创建秘书成功 → 完成态 → 点击 `进入老板房` 后 `#/secretary`（不自动跳，明确展示完成结果后再继续）；
- 未读 → 打开老板房并可见消息后清除，不闪烁；
- 失败不自动重试；不因部分失败跳转。

### 8.8 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 左列（秘书 tab + leader 列表）+ 右侧老板房；顶栏 `site: <label>` pill；在场面板浮层/侧栏 |
| 901–1199 | 同一 master-detail（可收窄左列）；在场面板浮层 |
| 721–900 | 页面栈：Leader 列表全宽；点击秘书行 → 全宽老板房 + 顶部 `返回 Leader 列表`；不显示左右分栏 / 上下堆叠；在场面板浮层 |
| 手机 ≤720 | Leader 列表 → 点秘书 tab → 老板房详情（底部 tab 隐藏，顶部返回 Leader 列表）；contextbar = 返回 + 名称 + 次行 `Secretary`（无头像、无状态），房间内身份头隐藏；顶栏 `site` 图标按钮；在场面板全屏浮层；输入框贴底、安全区适配 |

- 手机与桌面功能一致：看历史、发送、@秘书、`/` `/skill` 候选、看 site、重发、清未读都在；不再在房间内重复身份头（名称 / `Secretary` 只由 contextbar 承载，无头像与状态）。

### 8.9 site 变化（本页）

- 打开秘书 tab / 老板房 / 深链 / 刷新 / 关闭页面：**不改变** boss 或 secretary site；
- 在老板房发送消息：boss site → `boss room`，secretary 跟随 → `boss room`；
- 在老板房尚未发送时，顶栏/头部仍显示 boss 原 site（例如 `site: Brave Alice room`），并用输入区轻提示告知发送后的变化；
- 秘书在其他 room 的工作不改变其 site。

### 8.10 失败与重试

- 历史加载失败：错误块 + `重试`（保留页面壳与 tab，不清未读）；
- 发送失败：气泡内错误 + `重发`，输入内容/附件保留，失败不切 site；重发走同一消息 id 去重；
- 创建秘书失败：不创建半成品（不产生孤立 boss room / 成员关系），停在本步可重试；不要自动重试；
- 在场面板/未读更新依赖实时连接：断线显示顶部离线条，重连后自动对齐；
- 秘书 stopped：发送禁用并给出「去设置启动」的可点击路径；不静默吞消息。

## 9. 文案

> 逐词 UI 文案以 [prototype-ui-spec.md](../ui-design/prototype-ui-spec.md) 与原型为准；这里只列本页必须保持的文案意图。

- 秘书 tab：`<name>` + slug `secretary` + 小状态图标（状态不写成行内文本）；次行 `<runtime> · site: boss room`；**无额外 badge / 静态角色描述**。
- 老板房头部：`<name>` + 一个 `Secretary` Tag + `site:`；**无头像、无状态 Tag、无 kicker / 引导段 / 副标**。
- 老板房空态：不设引导段；空态最多一句现状 + 输入框（文案以 prototype-ui-spec 为准）。
- 输入 placeholder：`对 Secretary 说点什么…`
- 发送后 site 轻提示：`发送后你的 site 将切到 boss room`
- 无快捷指令：老板房输入区不显示快捷 prompt chip / 建议 chip（无 helper label）。
- typing：`<secretary.name> 正在整理…`
- 秘书停止：`秘书已停止。去 设置 → Secretary 启动后再发消息。`
- 无响应：`Secretary 暂时没有响应，消息会排队。`
- 未创建：`还没有秘书` / `创建秘书`
- 创建成功：`秘书已创建。已建立老板房，并加入 N 个已有 leader 房间。` / `进入老板房`
- 创建失败：`创建秘书失败，请重试。`（行内）
- 在场面板：标题 `在场`；**无说明段 / `Boss 当前 site` 区块 / 页脚说明与计数**；每行 `site: <label>`。
- 移动端 contextbar：`<name>` + 次行 `Secretary`（无头像、无状态）。
- 发送失败：`发送失败` / `重发`
- 加载失败：`加载失败，请重试。`

## 10. 验收标准

- Leader 列表最顶部固定「秘书」tab 位于所有 leader 之前，不是 leader row、不参与排序/计数；有未读红点；打开后是老板房（boss + secretary）。
- Cmd+K 仍只打开全局搜索，搜索中无 secretary，无 Cmd+K 秘书入口。
- 打开秘书 tab / 老板房 / 深链 / Cmd+K 不切 site；在老板房发送消息后 boss site → `boss room`，secretary 跟随；顶栏 `site:`、房间头、在场面板同步更新。
- 老板房中秘书消息有 `Secretary · 代表 boss` 独立样式；历史持久；可在老板房收到任务完成汇报。
- 顶栏 site pill / 手机 site 按钮可打开在场面板，面板按 `Secretary → 全部 leader` 顺序列出 `site:`（不列 Boss / niuma 行），且无 away 状态；打开/关闭面板不切 site。
- 老板房无 kicker / 引导段 / 身份副标；头部只保留 name + 一个 `Secretary` Tag + `site:`（无头像 / 无状态 Tag）；SecretaryRow 无额外 badge / 静态描述；手机老板房不重复房间内身份头，contextbar 次行为 `Secretary`；文案以 prototype-ui-spec 为准。
- Leader / Secretary 列表行状态用小状态图标（idle / working / meeting / stopped），`title` + 行 `aria-label` 承载状态，行内不显示英文状态文案；Secretary 使用专属唯一头像（独立资产，不与 leader 共用），所有 Secretary 头像渲染一致。
- 桌面 >900 点击秘书行 / leader 行只更新选中与 URL（秘书 → `#/secretary`），列表保持展开（窄栏），点击右侧房间才展开（宽度动画）；721–900 为页面栈（列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`）。
- 老板房无快捷指令 / 快捷 prompt chips；聊天消息文本 / 气泡最大宽度约为消息列宽 72–78%，boss 消息右对齐且同比例。
- 未创建秘书的升级实例有且仅有一次性的「创建秘书」入口（秘书 tab + 设置），不能新建/删除/多实例；创建成功建老板房、把秘书加入所有已有 leader room。
- 秘书停止时不可发送且有明确恢复路径；失败可重试；手机与桌面功能一致。
