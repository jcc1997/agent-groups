# Site 与房间模型

- 版本：v1.0（2026-12-15，CR-003）
- 状态：产品定义（已验收关闭，2026-12-16）
- 关联：[26-secretary-role.md](26-secretary-role.md) · [16-object-model-and-lifecycle.md](16-object-model-and-lifecycle.md) · [15-ui-interaction-spec.md](15-ui-interaction-spec.md) · [`screens/secretary.md`](screens/secretary.md) · [`screens/leaders.md`](screens/leaders.md) · [`screens/meetings.md`](screens/meetings.md) · [`screens/meeting-room.md`](screens/meeting-room.md) · [`screens/acceptance-room.md`](screens/acceptance-room.md)
- 依据：[`../changes/CR-003-secretary-role.md`](../changes/CR-003-secretary-role.md) §A / §D / §E

## 1. 核心概念

- **site = 当前所在 room = `currentRoomId`**。每个 agent（boss / secretary / leader / niuma）在任何时刻都恰好有一个 site；不存在“不在任何 room”“不订阅”状态。
- **一个 agent 同一时间只在一个 room**；不存在多 room 并存，也不存在嵌套会议。meeting room 只是 room 的一个 kind。
- **site 只决定实时投递**：当前 room 的消息实时投递给 agent；其他 room 的消息进入 backlog。
- **读 / 写权限看 room membership，不看 site**：不是成员不能读 / 发；是成员但不在该 room，仍可读 backlog、可发言；读 / 发言不改变 site。
- **没有 away / 外派 / followBoss 状态**：不设“离开”状态，也不做“跟着 boss 订阅所有房间”。secretary 的跟随只有一个含义——site 与 boss 相同。
- 每个 agent 都有 site；UI 展示见 §6（顶栏 `site:` pill、房间头；在场面板只列 `Secretary → 全部 leader`）。

## 2. 房间类型

五种 room kind；除 meeting room / acceptance room 外都是持久 room：

| kind | 成员 | 用途 | 创建 / 关闭 | 默认入口 |
|---|---|---|---|---|
| **boss room** | boss + secretary | secretary 主入口 / boss 的交付收件箱；历史持久保存 | 创建 secretary 时建立（含已有实例的一次性创建）；永不关闭 | Leader 列表顶部「秘书」tab → 打开 boss room；是否另在 room 列表展示原型定 |
| **leader room**（UI tab 名「Leader 房间」，旧称直聊） | boss + leader + secretary | boss 与 leader 的一对一沟通；审批 / 知会卡片在时间线里；**替代原 direct room（原只有 boss + leader）** | 创建 leader 时建立；新建 leader room 自动包含 secretary；永不关闭 | Leader 列表点击 leader → 「Leader 房间」tab |
| **office room** | leader + 其 niuma | leader 与 niuma 的办公室；niuma 默认 site | leader 创建时保证存在；**必须先有 office room 才能创建 niuma**；永不关闭 | 原型阶段定（不占 leader 页的会议 tab） |
| **meeting room** | 会议成员：v1 固定含 boss + secretary，加被邀请 leader（可多 leader），需要时可含 niuma | 多 leader 会议；讨论 + 关联需求时的需求白板；纪要与历史 | boss 确认 meeting request 后创建；只有 boss / secretary（按 boss 指令）可 close；关闭后只读保留 | 全局「会议」导航 → 会议列表 → 点击进入；`#/meetings/<meetingId>` |
| **acceptance room** | boss + 该 leader + secretary（secretary 可读可发言，无验收卡、不是默认裁决人）；niuma 不可 | 单 leader 验收：验收卡 + 追问 + 通过 / 打回 | 沿用现有验收流程：leader 提交验收时建立；boss 裁决（通过 / 打回）后关闭 | Leader 列表该 leader → 「验收」tab（验收进行中时显示） |

补充：

- leader 页的房间 tab 只有「Leader 房间 / 验收」；**会议不再挂在某个 leader 的 room 列表下**（会议可能有多个 leader）。验收仍是 per-leader 房间，暂不改为全局列表。
- office room 是 leader 与其 niuma 的内部工作房间；boss 不是成员（不默认旁听）；入口形态原型阶段定。
- meeting room 关闭后仍保留在全局会议列表，成员可打开查看历史（只读）。
- 不是成员的 room 不可读 / 发言；site 不授予权限。
- acceptance 关闭 / 回退沿用原流程（见 §5.4）：裁决后关闭，回到该 leader 的 leader room（Leader 房间）。

## 3. 各角色的 site 范围

| 角色 | 可处 site | 默认 / 规则 |
|---|---|---|
| boss | boss room；任一 leader room；自己参加的 meeting room；自己 leader 的 acceptance room | 首次进入默认 boss room；在非房间页面保留上一个 site |
| leader | 自己的 leader room；自己的 office room；自己参加的 meeting room；自己的 acceptance room | 创建时默认 leader room；之后不自动变 |
| niuma | 自己的 office room；被拉入的 meeting room | 创建时默认 office room；**不可处于 acceptance room** |
| secretary | **始终与 boss 相同** | 不单独选择 site；boss site 变化立即跟随；可远程到有 membership 的 room 工作但不改 site |

说明：

- boss 只可进入“自己的 leader / 验收”范围（即其管理的 leader 的 leader room / acceptance room）；
- boss 打开某个 leader room / 选中 leader **不会**切换 leader 的 site；
- secretary 的“远程工作”= 在有 membership 的 room 用 `room_read` / `room_say`；目标 leader 可被“找”强制召回（§5.1）；不因此改变 secretary 或 boss 的 site。

## 4. site 切换规则

**只有以下四类事件会改变任何 agent 的 site：**

| 触发 | 规则 |
|---|---|
| 1. 在某个 room 发消息 | 发送者 site 变为该 room（只改发送者；secretary 跟随 boss 的 site 变化）。读消息、打开 room 不算 |
| 2. 强制召回 | 见 §5.1；被召回者 site 立即变为指定 room |
| 3. 会议创建 / 关闭的自动入场、出场 | 见 §5.2 / §5.3 |
| 4. 显式 `room_enter` | agent 主动切到有 membership 的某 room；secretary 不通过 `room_enter` 单独改 site（始终随 boss） |

**不算切换（明确不做）：**

- 打开 room / 点击 leader / 查看房间 / 查看历史 / 打开秘书 tab / 打开会议列表 / Cmd+K 搜索 / 切换路由；
- 在项目、设置、Leader 列表等**非房间页面**停留：boss 保留上一个 room 的 site，不变成“无 room”；
- 关闭页面、刷新、断线重连：按服务端 site 恢复，不回退；
- boss 进入 leader room 但未发言：leader site 不变；
- 读 backlog / 读消息 / 读知识库；
- 被 @ 但未触发强制召回（如 leader @ leader、leader @ secretary 不算召唤）。

**初始与默认：**

- 创建 secretary 时建立 boss room，boss 初始 site = boss room，secretary 跟随；
- 创建 leader：leader 初始 site = 自己的 leader room（secretary 是成员；不在该 site 也可读 / 发 backlog）；
- 创建 niuma 前必须已有 office room；niuma 初始 site = office room；
- 所有 agent 任何时候都有 site；room 关闭只发生在 meeting room / acceptance room，且关闭时按 §5 回退，不留下指向已关闭 room 的 site。

## 5. 强制召回与会议出入场

### 5.1 强制召回

“强制召回”= 把目标 agent 的 site 立即切到发起召回的那个 room（不要求目标当时在场；不改变其他人的 site）。

| 触发 | 目标 | 结果 |
|---|---|---|
| boss 在某个 leader room 发任何消息 | 该 leader | leader site → 该 leader room（即使它人在 office / 别的 room） |
| 会议中：boss 或 secretary 在 meeting room `@` 某个**当前会议成员** | 该成员（leader 或 niuma） | 该成员 site → meeting room；**不会**把非会议成员拉进会议 |
| boss / secretary “找”某个 leader：在双方都有 membership 的 room 中 @ 或明确点名 | 该 leader | 该 leader site → 被找的那个 room（leader room / meeting room 等） |
| boss 找 secretary（@secretary 或明确召唤） | secretary | secretary 的 site 本就始终与 boss 相同；召唤使其在该 room 发言 / 行动，不产生额外 site 状态 |

- 只有 boss / secretary 能触发强制召回；leader、niuma 的 @ 不触发；
- 目标不是会议成员时，会议里的 @ 不能把它拉进会议；
- 强制召回只改 site，不改变 room membership；
- niuma 没有额外强制召回：v1 只在 office / meeting 间由会议或显式 `room_enter` 移动；会议中 boss / secretary `@` 当前会议成员 niuma 也按本表召回。

### 5.2 会议创建（自动入场 + 自动跳转）

1. leader 在自己的 leader room（Leader 房间）发起 meeting request：列出参会人（可多个 leader，按需 niuma）、主题、议题；**不能直接拉起会议**；
2. 请求以可确认的卡片出现在该 leader room；boss 可 `确认开会 →` 或 `暂不开`（已暂缓）；
3. boss 确认（或 boss 明确指示 secretary 发起并确认）后，Hub 创建 meeting room（v1 固定含 boss + secretary + 被邀请 leader，需要时含 niuma）；
4. **所有会议成员自动进入 meeting room**：各自 `preMeetingSiteId` 记录为进入前的 site，然后 site = meeting room；
5. **boss 前端自动跳转到新 meeting room**（前端行为：创建成功返回 roomId 才导航；创建失败不跳转）。其他 agent 无浏览器界面，按第 4 步自动入场；
6. 会议成功创建后，出现在全局会议列表；leader 页不出现会议 tab；多 leader 会议只出现一条全局会议记录。

- 确认 / 暂不开本身不是“发消息”，不单独切 site；创建成功触发的全员入场按第 4 步切换；
- 创建失败（权限 / 校验错误）：不创建 room、不自动入场、不跳转；给出错误并可重试；
- 一个 agent 同一时间只能在一个 room；**不支持嵌套会议**：meeting room 里不能再发起 / 创建另一个会议。

### 5.3 会议关闭

- 只有 **boss** 或 **secretary（按 boss 指令）** 可以 close；**leader 不能 close**（leader 无关闭入口 / 能力；UI 不显示关闭操作）；
- close 不要求纪要 / 结论字段：Hub 不设硬闸门、不校验 decisions 等；`secretary-duty` 的流程期望由 prompt 承担；
- 关闭后：
  - 关闭时**仍在 meeting room** 的成员 → 回到各自的 `preMeetingSiteId`；
  - 已被强制召回离开 meeting room 的成员 → **保留当前 site**，不被会议关闭拉回；
  - meeting room 变只读，保留在全局会议列表；会议成员仍可读取聊天记录与纪要；
  - 需要新会 → 新建 meeting room，不复用已关闭 room；
- 关闭动作本身不算“发消息”；不产生新的会议入场；由 secretary close 时，secretary 的 site 始终跟随 boss。

### 5.4 验收房间的关闭 / 回退（沿用原流程）

- 验收房间仍是 per-leader room / site：boss / 该 leader / secretary 可处于；niuma 不可；
- 打开验收房间不改 site；boss 或 leader 在验收房间发消息才把各自 site 切到该验收房间；secretary 跟随 boss；
- 验收房间关闭沿用原流程：boss 通过 / 打回后房间关闭；此时仍在该验收房间的 boss / leader 回到该 leader 的 leader room（Leader 房间）；secretary 跟随 boss；
- 验收房间关闭后不可再进入（深链回落到该 leader 的 Leader 房间）；不保留为全局列表；
- 验收裁决与关闭条件不变（leader 提交、boss 裁决）；secretary 不拥有/不代持验收卡、不是默认裁决人，可读可发言。

## 6. UI：site 展示

- 每个 agent 都有 site；在场面板只列 `Secretary → 全部 leader`；以 [`screens/secretary.md`](screens/secretary.md) §5 为准：
  - **桌面**：顶栏 `site: <boss site>` pill；点击打开「在场」面板（`SitePanel`，`role=dialog`），只列 `Secretary → 全部 leader`（不列 Boss / niuma 行），每行 `site: <label>`；无页脚说明；
  - **手机**：顶栏 `site` 图标按钮 → 全屏「在场」面板（`SitePanel`，`role=dialog`）；
  - **房间头**：`site: <boss site>`（与顶栏同源，显示 boss 当前 site，不是房间自身名字）；
- `siteLabel()` 短串（用 leader 展示名原样拼，不重复加 "leader"）：`boss room` / `Brave Alice room` / `Brave Alice office room` / `meeting room · <会议标题>` / `acceptance room · Quiet Hana`（中文释义附后）；
- site 变化后，顶栏 pill、在场面板、房间头实时更新；不弹全局提示、不自动跳页面（会议创建成功后的 boss 自动跳转除外）；
- 打开 / 查看 room、列表、搜索都不切 site；点击列表行不改 site；
- 没有 “away / 离开中 / 跟随中” 状态标签；secretary 的 site 始终显示为 boss 所在 room。

## 7. 权限与成员边界（摘要矩阵）

| room | boss | secretary | 该 leader | 其他 leader | 该 leader 的 niuma | 其他 niuma |
|---|---|---|---|---|---|---|
| boss room | ✓ | ✓ | — | — | — | — |
| leader room（某 leader 的） | ✓ | ✓ | ✓ | — | — | — |
| office room（某 leader 的） | — | — | ✓ | — | ✓ | — |
| meeting room | ✓（会议成员） | ✓（v1 固定） | ✓（被邀请） | 仅被邀请 | 仅被邀请时 | — |
| acceptance room（某 leader 的） | ✓ | ✓ | ✓ | — | — | — |

- 读 / 写 / 发消息都看 membership，不看 site；
- “其他 leader / 其他 niuma”不能通过 site、@、搜索进入非成员 room；
- 成员边界不因 boss 打开 / 点击改变；加入成员只能通过既有能力（如会议邀请、创建会议）；
- 会议创建 / 关闭只改变 site，不改变 membership（关闭后原成员仍可查历史）。

## 8. 不变量（验收时逐条核对）

1. 每个 agent 任何时刻只有一个 site，且有 site（无“无 room”状态）；没有 away / 外派 / followBoss 状态。
2. site 只在四类事件切换：发消息、强制召回、会议创建 / 关闭自动出入场、显式 `room_enter`；打开 / 查看 / 搜索 / 非房间页面不切换。
3. currentRoom 只决定实时投递；其他 room 的 backlog 仍可读、可发；读 / 发不改 site。
4. 权限按 membership，不按 site；不在 room 的成员可读 backlog、可发言；非成员不可读 / 发。
5. authorKind 独立：secretary 消息标记 secretary，不伪装 boss；审计 actor=secretary、delegatedBy=boss。
6. 会议成员 v1 必须含 boss + secretary；可多 leader；leader 不能 close；只有 boss / secretary 能 close；无“纪要”硬闸门。
7. 创建会议全员自动进入并记录 preMeetingSiteId，boss 前端自动跳转；关闭只恢复仍在 meeting room 的成员，已被召回者保留当前 site。
8. 会议关闭后只读保留，成员可查历史；新会新建 room；不嵌套会议。
9. 验收房间仍是 room / site；关闭 / 回退沿用原流程回 leader room；niuma 不可处于验收 room。
10. 除会议 / 验收外持久 room 不关闭；currentRoom 不指向已关闭 room。
11. secretary site 始终等于 boss site；远程工作不改 site。
12. 一个 agent 同一时间只在一个 room；meeting room 只是 room kind，不是更高层 site。

## 9. 未决（原型阶段）

- boss room 是否还在其它 room 列表里展示；
- ~~site 展示的具体形态 / 位置 / 短标签~~：已按 [`screens/secretary.md`](screens/secretary.md) 定稿（顶栏 `site:` pill / 「在场」面板 / 房间头）；视觉细节可微调；
- 搜索结果里是否显示 site；
- office room 入口位置；
- ~~是否支持 `#/meetings/<meetingId>` URL 直达~~：已支持（`#/meetings`、`#/meetings/<meetingId>`）；
- 会议中“找 leader”的触发细节（@ 还是明确点名 / 点击）由交互稿定，但仅 boss / secretary 可触发强制召回。
