# ADR-0012：SECRETARY、site 在场模型与全局会议（CR-003）

- 状态：**已定（设计决策，2026-12-15；A–G 已关闭；2026-12-16 验收通过，Stage 2–3 关闭；实施归 Stage 4 M7 SECRETARY：主体已落、E2E 29/29 通过（2026-12-16）；M6+M7 已随 Stage 4 验收通过（2026-12-17））**
- 日期：2026-12-15
- 关联：[CR-003 Secretary](../../changes/CR-003-secretary-role.md)、[D1 领域模型](../../stage3/D1-architecture-overview.md)、[D3 工具/API](../../stage3/D3-tools-api-contracts.md)、[D4 存储](../../stage3/D4-storage-autogit.md)、[D5 审计/安全](../../stage3/D5-observability-security-packaging.md)、[D6 测试](../../stage3/D6-testing-ci-frontend.md)、[D8 Hub–Node](../../stage3/D8-hub-node-execution.md)、[M7 SECRETARY](../../stage4/M7-secretary.md)
- 不改变：ADR-0001–0011 仍有效。本 ADR 只裁决 CR-003 带来的**角色 / 在场 / 房间 / 会议 / 知识记忆 / 审计**架构，不重开语言、runtime、传输、存储形态（SQLite + 文件 + autogit）等既有决策。

## 1. 背景

BOSS 的 leader 数量增长后，无法逐个盯所有 leader；需要在 BOSS 与所有 leader 之间设一个全局唯一的 **SECRETARY（幕僚长）**。CR-003（A–G 全部关闭）决定把 SECRETARY 纳入 **v1**，v1 收口顺序改为：

```text
M6 分布式执行 → M7 SECRETARY（CR-003）→ Stage 5 v1 发布
```

as-built（2026-12-15 前）与目标的主要缺口：

| 项 | as-built | CR-003 目标 |
|---|---|---|
| 角色 | boss / leader / niuma（boss 只存在于成员/token，不是 agent 行） | + 全局唯一 `role=secretary` 的一等 agent |
| 直聊 | boss + leader | leader room = boss + leader + secretary；另设 boss room = boss + secretary |
| 位置 | `room_enter` 的 `activeRoomId` 只是读写默认房；没有真正的 “在哪” | `site = currentRoomId`；每人始终一个 site；只决定实时投递 |
| 会议 | 单 leader；leader 可发起并关闭；挂在 leader 房间 tab | leader 只能 request；boss 确认后建多 leader 会议；只有 boss/secretary 可关闭；全局会议入口 |
| 记忆 | `boss_memories` DB 表；`memory_capture` 写项目 knowledge | 全部自由目录 + markdown 文档；删除 `boss_memories`；无记忆 DB 表 |
| 审计 | actor=调用者；无 delegatedBy | secretary 用自己的身份/令牌；audit actor=secretary、delegatedBy=boss、来源 room/message |

本 ADR 的决策依据是 CR-003 已关闭的 A–G；实现细节（字段、工具名、状态机）由 D1/D3/D4/D5/D6 与 M7 继续落。

## 2. 决策 1：SECRETARY 是一等、全局唯一、运行时普通的 agent

### 2.1 身份

- 新增角色 `secretary`；**全局唯一一个实例**；有独立 agent identity、runtime、session、token、配置。
- 不是 leader、不是 niuma；**不进入 Agents 普通列表**；出现在 Leader 列表顶部固定的“秘书”tab 与 Settings → Secretary。
- 没有自己的 niuma；不创建 leader 待办/审批/验收记录（审批/验收待办仍属于 leader/boss 流程；secretary 可代表 boss 处理）。
- **不能删除**；可停止/启动/重启；用“重置会话”清空上下文（不删个人长期知识与项目知识）。

### 2.2 创建与生命周期

- onboarding 调整为 **8 步**：01–04 介绍 → 05 接入执行节点 → **06 创建秘书（必选，不能跳过）** → 07 创建首个 leader（可选）→ 08 首个项目（可选）。
- 第 06 步显式创建：从已就绪 runtime 选 runtime/model（预选默认）、system prompt 默认值、skills 默认含 `secretary-duty`；成功显示完成态；失败停在本步报错，不进入下一步。
- 创建秘书时同一事务/编排内：建 **boss room**（boss + secretary）；把 secretary 加入所有已存在 leader room（以及既有 acceptance room / open meeting room，见 §2.4）；后续新建 leader room 自动包含 secretary。
- 已有旧数据/升级实例尚无 secretary：在秘书 tab / Settings 提供**一次性创建**入口，走同一创建流程；不存在“新建第二个/删除”的入口。
- 生命周期同普通 agent：created → starting → idle / running / stalled / stopped / error；空闲可休眠，消息/@/会议唤醒；持久 session 按 session id resume。
- 设置：Settings → Secretary 管 runtime / model / provider / system prompt / skills（默认选中 `secretary-duty`）/ 状态 / 启动·停止·重启 / 重置会话 / site 展示；Node 选择随 M6 放置能力（默认本地或自动）。修改 prompt/skills/model 下一次运行生效；切换 runtime 开启新 session（旧 session 不能跨 runtime resume，UI 提示）；重置会话保留文件知识。
- 系统提示词分层：平台介绍 → `role_secretary` 通用职责 → SECRETARY 专属 prompt → skills（默认 `secretary-duty`）→ 平台 hard rules。

### 2.3 能力与规则边界

- **能力面**：SECRETARY 与 boss 同级、几乎完全相同；不额外做 per-tool 权限裁剪，不设“只有 boss 能调用”的硬门槛。覆盖 agent / 项目 / 需求 / 任务 / 房间 / 会议 / 知识库与白板 / 设置 / skills 等 boss 管理面。
- **房间读取仍按 membership**：secretary 只能读写它是成员的 room（boss room / leader room / 它参加的 meeting / acceptance room 等），不是永久读所有房间、也没有 boss 全部可见房间的全局读取权。
- **规则面**：哪些该做、是否先向 boss 确认（删除 leader、验收/归档、改 system prompt 等）写在 `secretary-duty`、专属 prompt 和 hard rules 里；Hub 不额外硬编码“secretary 不能删 leader”之类的闸门。
- **身份/审计差异**：secretary 使用自己的 token（**不持有、不冒用 boss token**）；消息 `authorKind=secretary`；所有写操作审计 `actor=secretary`、`delegatedBy=boss`、来源 room/message；高风险操作记录 boss 原始指令文本/消息引用。
- 审批/验收仍走既有 `decision` 消息/状态机；目标态 secretary 可代表 boss 对卡片做 decision（消息 authorKind=secretary；leader/niuma 仍不可）。验收关闭/回退逻辑不变。
- 具体工具面（如 `meeting_confirm/close`、agent 管理、通用知识文档工具）在 D3 落；原则是**与 boss 能力对齐、不额外裁剪**。

### 2.4 与既有 acceptance 房间的关系（补齐）

- acceptance room 仍是合法 room/site，既有验收流程**不改造**：`acceptance_submit` → 验收卡 + 待办 → boss decision → 关闭/回退沿用原逻辑。
- membership：boss + leader + secretary；**niuma 不可**处 acceptance room / 不是成员。
- boss / leader / secretary 的 site 集合都含 acceptance room；secretary 仍随 boss（boss 在 acceptance room 时 secretary 也在）；验收关闭/回退不是 `meeting_close` 语义。
- `acceptance_submit` 创建验收房和首条验收卡，**本身不改变 site**（site 切换仍只有 §3.3 的四类）；之后 boss/leader 在验收房发消息（含 decision）才按“发送”规则切各自 site；secretary 跟随 boss。验收决议仍由既有 `acceptance.resolved` notice + 房间消息承载（leader 不在验收房时按既有 notice/inbox + `room_read` backlog 处理，不改原流程）。

## 3. 决策 2：site = currentRoomId，是 presence 与实时投递边界

### 3.1 定义

- **`site` 就是 `currentRoomId`**；不是独立的第 3 种状态，不是 `away`/`followBoss` 标志。
- **每个角色（含 boss）同一时间恰好一个 site；没有“不订阅”状态。** as-built 中 boss 不是 `agents` 行，因此目标态用独立 `agent_sites` 表存所有 principal 的当前房间（`agent_id='boss'` 或 `agents.id`）；API 仍投影为 `currentRoomId`（数据理由见 D4 §9.2）。
- **site 只决定实时投递**（是否把该房间的新消息/唤醒推给该 agent 的 runtime）。
- **membership 决定读/写权限**：不是成员不能读/发；是成员但不在该 room → 可 `room_read` 读 backlog、可 `room_say` 发言（仍受未追平闸门约束）。
- 读其他房间 backlog、打开房间、查看页面、Cmd+K 搜索**都不切换 site**。
- 关闭的 meeting room 不再指向：关闭时按 §3.4 回退；持久 room 不关闭。

### 3.2 默认与允许的 site

| 角色 | 初始/归属 room | 允许处于的 site（当前实现约束） |
|---|---|---|
| boss | boss room | boss room / leader room / meeting room / acceptance room；非房间页面保留上一个 site |
| leader | 自己的 leader room | 自己的 leader room / office room / meeting room / acceptance room |
| niuma | office room（必须先有 office） | office room / meeting room；**不可 acceptance** |
| secretary | 跟随 boss（初始 boss room） | 始终与 boss 一致：boss room / leader room / meeting room / acceptance room；可去任意它是成员的 room 用工具办事，但 **site 不改** |

- leader 创建时默认 leader room；此后 site 不自动变，最后在哪个 site 就是哪个。
- niuma 创建默认 office room；**必须先有 office room 才能创建 niuma**；leader 创建时保证 office room 存在。
- boss 首次进入默认 boss room（Mc 创建/一次性创建 secretary 时）。

### 3.3 site 切换的完整触发集（唯一允许）

1. **在某个 room 发消息**：`room_say` / boss `POST /rooms/{id}/messages` 成功后，**发送者**的 site = 该 room。
   - 例外：**secretary 的 site 始终派生自 boss**；它在任何 room 的 `room_say` 不改变自己（也不改变别人）的 site。
   - boss 在 leader room 发**任何**消息 → 该 leader 被强制召回（site = 该 leader room）。
   - boss/secretary 在共享 room 中 @（`mentions`）某个成员 → 该成员被强制召回（仅当该成员是此 room 的成员；meeting room 仅当前会议成员，不把非成员拉进会议）。
2. **强制召回**：见 §3.4。
3. **会议创建/关闭的自动出入场**：见 §3.5。
4. **显式 `room_enter`**：成员才能进入；切自己的 site；secretary 无独立 site（调用无效/返回派生 site）；UI 打开页面不得调用 `room_enter`。

**验收房（沿用原流程）**：`acceptance_submit` 建验收房/首条卡不切 site；boss/leader 在验收房发消息（含 decision）才按发送规则切各自 site；验收关闭时仍在验收房的 boss / leader 回到**该 leader 的 leader room**（深链回落该 leader 的 Leader 页面），secretary 跟随 boss；验收关闭不是 `meeting_close` 语义。详见 D3 §13.3 与 Stage1 `27-site-and-rooms.md` §5.4。

**明确不切换**：打开 room 页面、在 leader 列表/项目/设置页浏览、Cmd+K/搜索、`room_read`、`no_reply`、对方进入自己的 room（boss 进入 leader room 不会切 leader）、查看历史。

### 3.4 强制召回规则

- **boss 在 leader room 发任何消息** → 强制把该 leader 的 site 切到该 leader room（不改 membership）。
- **boss / secretary “找 leader”** → 强制召回：在目标 leader 是成员且当前所在的共享 room 中，boss 或 secretary 通过 `mentions` 指定该 leader（或 secretary 在 leader room 明确找它）→ 该 leader site = 该 room。非成员不能被召回进非成员 room。
- **meeting room 的 @**：只有 boss / secretary 的 mention 能触发；只能强制**当前会议成员**（leader 或 niuma）切到 meeting room；不会把非会议成员拉进会议（非成员 mention 只当普通文本，不移动）。
- **boss 找 secretary**：secretary 的 site 恒等于 boss 的 site，无需独立移动；boss 的 @/boss room 消息表现为唤醒/交付 secretary，而不是移动 secretary。若视作召回，目标 site 就是 boss 当前 site。
- **niuma 不做额外强制召回**：v1 只在 office / meeting 之间由会议出入场或显式 `room_enter` 移动。
- 被强制召回的成员可在原 room 留 backlog；不是成员时不能读/发；召回不改变 room membership。
- 强制召回写审计（触发者、目标、from/to room、来源消息）；房间 `room.updated` / `site.changed` SSE 通知 UI。

### 3.5 会议出入场与 preMeetingSiteId

- **创建/确认会议**（`meeting_confirm` / `meeting_create`）：在创建 room 的同一事务内，为每个成员记录 `preMeetingSiteId = 当前 site`；所有会议成员（含 boss、secretary）的 site = 新 meeting room；secretary 跟随 boss；boss 前端凭响应中的 `roomId` 自动跳到 meeting room（**Hub 不导航**，失败不跳）。
- **关闭会议**（只有 boss / secretary；leader 不可）：
  - 关闭时 **site 仍在 meeting room** 的成员 → site = 各自的 `preMeetingSiteId`；
  - 已被强制召回/主动切走的成员 → **保留当前 site**，不被拉回；
  - 若 `preMeetingSiteId` 指向的房间已关闭（如验收房在会议期间关闭），回退到该角色的 home room（boss room / 自己 leader room / office room）；secretary 永远跟随 boss；
  - meeting room 变只读；成员仍可读历史；再开会新建 room。
- **无嵌套会议**：meeting room 是扁平 room kind，不是“房间里的房间”；meeting room 里不能再发起/创建另一个会议；没有 meeting-of-meetings 层级。多 leader 同会 = 一个 meeting room 多个成员。

## 4. 决策 3：room kinds 与 membership

### 4.1 目标 room kinds（替代 as-built 的 direct / work 命名）

| kind | 成员 | 生命周期 | 创建 | 说明 |
|---|---|---|---|---|
| `boss` | boss + secretary | 持久 | 创建 secretary 时（onboarding 06 / 一次性创建） | 唯一；secretary 主入口与交付收件箱；有未读；boss 初始 site |
| `leader` | boss + leader + secretary | 持久 | 创建 leader 时 | **替代 direct**；secretary 自动加入所有既有与新建 leader room；leader 的 home |
| `office` | leader + niuma | 持久 | leader 创建时确保存在；创建 niuma 前必须存在 | **替代 work/team**；boss/secretary 不是成员、不可读；niuma 的 home |
| `meeting` | 会议 participants（boss + secretary 必有；可多 leader；可含 niuma） | open → closed | 确认 meeting request / boss-secretary 直接创建 | 多 leader；全局会议列表；关闭后成员只读历史 |
| `acceptance` | boss + leader + secretary | 既有流程（验收决定后关闭） | `acceptance_submit` | **niuma 不可**；关闭/回退沿用原流程 |

- 目标 API / DB 不再用 `direct` / `work` 作为 kind；旧数据映射：direct → leader，work → office（见 D4 §9.6）。
- `office` 对 boss 不可见、不可读（沿用 as-built work 房隔离）；secretary 不是成员，也不能读（secretary 只对 leader 工作，不直接指挥 niuma）。
- 复用既有 `room_members`；`role` 枚举增加 `secretary`；成员资格改变不影响 site；关闭 meeting 不删成员。
- 每个 agent 只在一个 room 作为 site；但可以是多个 room 的成员（membership）。**没有“多 room 并存”的在场概念。**

## 5. 决策 4：全局会议（多 leader）

### 5.1 生命周期

```text
leader meeting_request（leader room 卡片 + pending 待办）
   → boss 确认（UI/HTTP；或 secretary 按授权调用 meeting_confirm）
   → 创建 meeting room + 成员 + 记录 preMeetingSiteId
   → 全员自动进入 meeting room，boss 前端自动跳转
   → 多 leader / 可选 niuma 讨论（secretary 主持/纪要属 workflow）
   → boss 或 secretary meeting_close（leader 不可）
   → 仍在 meeting room 的成员回 preMeetingSiteId；已离开的保留 site
   → room 只读，成员可查历史；保留在全局会议列表
```

- **发起**：leader 只能在直聊（其 leader room）发起 `meeting_request`，列出参会人与主题/议题；**leader 不能直接开会议房，也不能关闭会议**。`meeting_request` 产生 `meeting_request` 卡片消息；CR-004 起不再生成 todo、不再限制 one-pending，多张请求卡可并存；不创建 room、不改 site。
- **确认**：boss 在 UI 确认；或 boss 通过 secretary 在授权下调用 `meeting_confirm`。成功创建 room + 成员 + 全员入场；**boss 前端自动跳转**由前端收到 confirm 成功响应（含 `roomId`）后导航，Hub 不控制浏览器；失败（如状态冲突）不跳转。确认/关闭必须幂等。
- **直接发起**：boss 也可通过 secretary 发起会议（`meeting_create`，等价于已确认的 request）：直接开 meeting room 并全员入场。
- **多 leader / 可选 niuma**：participants 为被邀请 leader（可多个）与可选 niuma；**v1 所有会议都有 boss + secretary**。
- **关闭权限**：只有 boss 或 secretary；secretary 不能自行判断“会开完了”，要等 boss 指令——这是 prompt/workflow 期望，Hub 不闸门；Hub 仅校验角色权限。
- **会议从 leader 房间移出**：新增全局“会议”入口/导航与列表（标题、参与人、状态 open/closed、创建时间、可选项目）；leader 页面不再有会议 tab；closed 会议仍可打开读历史；验收 room 维持原样。
- **纪要/结论**：由 secretary 按 `secretary-duty`/prompt 在会议中、关闭前产出 decisions / owners / next steps / unresolved；落点为会议 room 内消息 + 关联项目/需求的知识库 markdown（无关联项目只留 room 纪要）。**Hub 不要求字段、不因缺纪要拒绝 close；不新增一次性会议总结 LLM / summarizer / 独立服务**；MVP 那套一次性总结不再引入。可选的 meeting `minutes/decisions/unresolved` 字段不得成为 close 前置。
- **v1 非目标**：排期、周期会议、录像、逐字稿。

### 5.2 与其他决策的关系

- 会议关闭的 site 回退是 §3.5；会议 room 是普通 room kind（§4）；会议成员权限按 membership。
- meeting 数据模型改为 creator + participants（不再 `leader_id` 单 leader）；`meeting_request/confirm/close` 重做（D3 §13.3、D4 §9.4）。
- secretary 是会议成员：**所有会议都有 boss + secretary**（v1）；因此 boss 在 meeting room 时 secretary 必然也在；meeting room @ 仅 boss/secretary 触发召回。

## 6. 决策 5：长期记忆 = 自由目录 + 纯 markdown 文档

### 6.1 原则

- 长期记忆不再建固定 DB 模型；只有项目/需求长期知识保留结构化能力（知识库/白板/验收）。
- 其余都是**自由目录 + 纯文档**：Hub 提供宽泛 list/read/write/append/delete/search；agent 自己组织；`open items` / `leader briefs` 由 `secretary-duty` skill 约定，**不是表结构**。
- 对话上下文仍是 runtime 原生 session；`agents.session_id` 持久化并 resume，不变。
- **不做自动 curator**；没有 `boss_memories` / `open_items` / `leader_briefs` 等 DB 表；**v1 目标中不得保留 `boss_memories`**。
- 文件写入进自动 git（ADR-0010）；自由文档不建 FTS DB 索引；项目知识 `kb_fts` 仍是项目 knowledge 的派生索引。

### 6.2 目录与权限（目标）

```text
data/
  knowledge/
    agents/<agentId>/                 # 个人长期知识；secretary 也用自己的 agent dir
    boss/                             # boss 偏好记忆（secretary 写）
  projects/<projectId>/
    knowledge/                        # 项目知识（kb_*，结构化）
    requirements/<requirementId>/board/<pageId>.md   # 目标：需求白板归项目下，仍 markdown 页
```

- 不存在 `data/knowledge/secretary/`；secretary 复用 `data/knowledge/agents/<secretaryId>/`。
- 白板：**当前 as-built** = `data/boards/<requirementId>/<pageId>.md`（每页一个 markdown，不是 JSON）；**M7 目标** = `data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`；保持 markdown 页、块、`^id`，不改成单个 JSON；具体迁移由 M7/D4 落。

| 目录 | 读 | 写 |
|---|---|---|
| `knowledge/agents/<agentId>/` | owner；boss；**其他 agent 默认不可读（含 secretary 读其他 leader 目录）** | owner（含 secretary 写自己的 open items / leader briefs / 笔记） |
| `knowledge/boss/` | boss；所有 leader；secretary（为编辑需读） | **仅 secretary**（boss 只读；其他 agent 不写、niuma 不可读） |
| `projects/<projectId>/knowledge/`、需求白板 | 沿用项目/需求成员权限；secretary 具有 boss 级项目访问（代表 boss） | 同上（secretary 可写，用于纪要/知识） |

- 通用 knowledge 文件工具（target）替代 `memory_capture` / `boss_memory_read|add|update`；具体 schema 见 D3 §13.5。
- 不改变 runtime session；重置会话不清文件知识；没有自动记忆注入，agent 需要时用工具读。

## 7. 数据、审计与迁移方向（目标，细节见 D3/D4）

- **site**：`agent_sites(agent_id, current_room_id, updated_at)`，`agent_id='boss'` 或 agent id；API `currentRoomId`；secretary 与 boss 同事务同步。
- **rooms**：kind → `boss|leader|office|meeting|acceptance`；`room_members.role` → 增加 `secretary`；direct→leader、work→office 映射迁移。
- **meetings**：重建为 `meetings(id, room_id nullable, title, agenda, created_by, project_id?, requirement_id?, status requested|open|closed|cancelled, ...)` + `meeting_participants(meeting_id, member_id, role, pre_meeting_site_id, joined_at)`；删除单 leader `leader_id` 模型；请求=status requested（无需独立 request 表）。
- **messages**：`author_kind` 增加 `secretary`；`decision` 可由 secretary 以自己身份发出；`meeting_request` 新增卡片 kind。
- **audit_log**：增加 `delegated_by`、`source_room_id`、`source_message_id`；secretary 所有写操作 actor=secretary、delegatedBy=boss；高风险操作保留 boss 原始指令引用。
- **移除**：`boss_memories`（drop）；不新建 `open_items` / `leader_briefs` / 记忆表；as-built `subscriptions`（activeRoom 指针）由 `agent_sites` 取代/退役；`kb_fts` 仍仅项目 knowledge。
- **迁移**：M7 schema v7（append-only）；Stage 4 未发布，不承诺兼容旧 room/meeting 形状；提供现有数据 backfill（kind 映射、site 回填、session 等）与“无 secretary 的一次性创建”路径。**目标表精确数量不在 ADR 冻结**，M7 落地后回写 D4。
- **config**：`config.toml [prompts]` 增加 `role_secretary`；Settings → Secretary 的 runtime/model/provider/prompt/skills 存在既有 agent 配置表/审计；`secretary-duty` 作为平台 skill 种子（默认选中仅对 secretary）。onboarding 完成前要求 secretary 存在（服务端 `SECRETARY_REQUIRED`），既有已 onboarding 但无 secretary 的实例走一次性创建入口。

## 8. 备选方案与否决理由

| 命题 | 备选 | 结论 / 理由 |
|---|---|---|
| secretary 形态 | 独立“秘书服务”/一次性 orchestrator / 普通 leader | **否决**：CR-003 要一等 agent，复用 runtime/session/Node/skills；不是 leader；不做单独服务 |
| 位置 | `away` / `followBoss` 状态；独立 position 表 + 投递表 | **否决**：A 明确移除 away；site 统一为一个字段；避免两套状态机不一致 |
| 位置 | 保留 `activeRoomId`/`subscriptions` 作为默认读写房 | **否决**：那不是“在哪”，无法表达 boss 位置/secretary 跟随/实时边界；`subscriptions` 退役 |
| 投递 | 仍按 membership + cursor（as-built） | **否决**：secretary 会读/收所有房间，违背“跟随 boss 实时订阅”；改按 site 过滤 |
| 投递 | 增加 per-room 订阅集合 | **否决**：与“一个 site”矛盾；membership 已经承担读写权限 |
| secretary 权限 | 额外 per-tool 裁剪 / boss 二次确认弹窗 | **否决**：B 明确同 boss 级能力；规则放 prompt/skill，审计兜底 |
| 会议 | 保留单 leader 会议与 leader close | **否决**：D 明确多 leader、leader 只能 request、boss/secretary close |
| 会议 | close 前强制纪要校验 / 独立 summarizer | **否决**：D 明确 workflow 非硬闸门；删除一次性总结 LLM |
| 记忆 | 保留 `boss_memories` / 加 `open_items`/`leader_briefs` 表 | **否决**：F 明确自由文档目录；DB 只留元数据/状态 |
| 记忆 | 白板改 JSON，或继续 `data/boards/` | **否决**：保持 markdown 页；目标归项目下（M7） |
| 数据 | `agents.current_room_id` 列 | **部分否决**：boss 不是 agents 行，无法统一；选 `agent_sites` 覆盖 boss+agents（D4 §9.2） |

## 9. 后果与风险

**收益**

- 三角色层级清晰：boss ↔ secretary ↔ leaders；secretary 复用普通 agent/Node 执行路径，无新进程/新 runtime。
- 一个 site 指针统一“在哪个房间”，membership/delivery 解耦；打开页面不再偷偷切订阅。
- 会议可跨 leader；请求/确认/关闭权限清晰；preMeetingSite 保证结束归位；历史只读可查。
- 记忆不再膨胀 DB；文件可读、可 git 版本化、由 agent 自主组织。

**代价 / 风险**

1. **交付跨域改动大**：rooms/delivery/agents/todos/knowledge 都受影响；site 过滤必须与 M6.5 delivery seq/replay 对齐，否则可能丢/重投或旧 site 的 pending 泄漏。缓解：M6 完成后、M7 先落 site 核心 + 集成测试；delivery 以 site+seq 重算。
2. **secretary 跟随一致性**：boss site 变更与 secretary 同步、会议入场/离场必须同事务；任何一边漏掉会造成 site 不一致。用不变式测试与单事务写。
3. **会议 preMeetingSite 回退**：成员被召回/房间关闭/多会议重叠时 pre 房可能已关闭；定义 fallback home room，不指向已关闭房间。
4. **prompt-only 规则**：secretary 可能越权删除/改配置；按 boss 决策不做硬闸门，靠 prompt + 审计 + 高风险指令引用；接受此风险并记录。
5. **自由文档无索引**：大目录搜索/权限为文件级；没有 curator 自动整理；依赖 skill 约定。容量/搜索性能需 M7 验证。
6. **迁移/升级**：无旧结构兼容；旧 `boss_memories` 数据不再迁入 DB（**2026-12-16 boss 已确认：旧数据不保留、不转换，均为测试数据，无需迁移兼容**）；既有实例无 secretary 的一次性创建要回填多个 room membership。
7. **acceptance 与 site 交互**：验收流程保留但成员多 secretary；验收房为合法 site、关闭回 leader room、决议/notice 交付、niuma 不可进入需回归测试，防止既有 E5 退化。
8. **UI 细节**：秘书 tab、site 展示、会议全局导航、自动跳转已在原型阶段落定（原型 2026-12-16 验收通过）；本 ADR 只定架构约束（打开不切 site、进入房间后发消息才切、自动跳转前端行为）。

## 10. 落地映射

| 项 | 落点 |
|---|---|
| ADR 决策全文 | 本篇；CR-003 |
| 领域/site/会议/知识领域图 | D1（CR-003 增量） |
| runtime / session / Node | D2 §15、D8 §17 |
| 工具、HTTP、SSE、权限矩阵 | D3 §13 |
| target schema、迁移、审计、知识目录 | D4 §9 |
| 审计/安全/排障 | D5 §14 |
| 测试/E2E（旧 21 条按新 IA 重写/扩展 + M7 用例；29/29 passed，2026-12-16） | D6 §15 |
| 汇总评审 | D7 §14 |
| 实施里程碑/验收 | Stage 4 M7 SECRETARY |

## 11. 复核 checklist（2026-12-16 boss 确认无异议）

- [x] 全局 SECRETARY 是一等、全局唯一、不可删除的 `role=secretary` agent，且不进入 Agents 普通列表；
- [x] site = currentRoomId，每角色（含 boss）恒有且只有 1 个；只决定实时投递，membership 决定读写；
- [x] 打开/查看/Cmd+K 不切 site；发消息/强制召回/会议出入场/显式 room_enter 才切；
- [x] boss room / leader room / office room / meeting room / acceptance room 的成员与生命周期符合 §4；
- [x] 会议 request → confirm → 全员入场 + preMeetingSite → close 回退/保留；只有 boss/secretary close；纪要非闸门、无 summarizer；
- [x] 记忆全部自由文档；`boss_memories` 在目标态被删除，无新 memory/open-item 表；
- [x] secretary 用自己的 token，audit actor=secretary/delegatedBy=boss，消息 authorKind=secretary；
- [x] 不额外增加 secretary 的权限硬闸门；workflow 规则在 prompt/skill；
- [x] acceptance room 仍是合法 site（boss/leader/secretary；niuma 不可），关闭/回退沿用原流程。
