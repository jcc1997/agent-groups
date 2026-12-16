# 对象模型与生命周期（v1.6）

- 版本：v1.6（2026-12-15，CR-003 更新：SECRETARY、room kind / site、meeting、知识目录）
- 状态：产品对象定义，补齐 PRD 的基础对象定义（已验收关闭，2026-12-16）
- 目的：统一 Project / Requirement / Task / Room / Meeting / Message / Agent / Notification / Evidence / Whiteboard / Knowledge 的创建、状态、归档、删除、权限和关联
- 原则：boss 看到的是少而稳定的对象；leader / niuma / secretary 在内部处理细节；所有对象可追溯，不物理删除（SECRETARY 不提供删除）。
- 关联：[26-secretary-role.md](26-secretary-role.md) · [27-site-and-rooms.md](27-site-and-rooms.md) · [17-agent-configuration.md](17-agent-configuration.md)

## 0. 总原则

1. **软归档优先**：项目、需求、leader / niuma、room 不做物理删除，只归档；数据保留，可导出。**SECRETARY 不能删除**（只有“重置会话”）。
2. **父子级联**：项目归档 → 需求只读；需求关闭 → 白板只读；leader 归档 → 房间只读。
3. **状态单向为主**：除明确允许的重开外，不做任意状态跳转。
4. **boss 只操作少量对象**：Project、Requirement（有限决策）、Leader、Approval、Acceptance、Meeting、SECRETARY；Task 不直接暴露给 boss。
5. **agent 不直接改状态机**：leader / niuma 通过平台工具申请 / 推进，平台校验；secretary 代表 boss 时能力与 boss 同级（审计标明 delegatedBy=boss）。
6. **所有对象有 `created_at` / `updated_at` / `created_by`**；更新有版本号供冲突检测。
7. **每个角色都有 site**：boss / secretary / leader / niuma 任何时刻只有一个 `currentRoomId`；room membership 决定读写，site 只决定实时投递（[27](27-site-and-rooms.md)）。

## 1. Project

| 项 | 定义 |
|---|---|
| 归属 | 无父对象 |
| 字段 | id、name、description、color、status、created_at、updated_at |
| 创建 | boss 在 UI 创建，或引导第 08 步创建，或 CLI 初始化 |
| 编辑 | boss 可改 name / description / color |
| 状态 | `active` → `archived` |
| 归档条件 | 无进行中需求；无运行中 leader / niuma；用户确认 |
| 归档后 | 只读；不出现在默认项目列表；可从归档恢复（后续） |
| 删除 | 不提供；数据保留 |
| 关联 | requirements、knowledge、whiteboards（通过 requirement） |
| 知识 | 项目知识在 `data/projects/<projectId>/knowledge/`（markdown 真源）；需求白板目标归到 `data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`（当前实现在 `data/boards/<requirementId>/<pageId>.md`，迁移属实现阶段） |

**状态转换**

```
active --归档--> archived
archived --恢复--> active（后续）
```

## 2. Requirement

| 项 | 定义 |
|---|---|
| 归属 | 一个 Project |
| 字段 | id、project_id、title、goal、criteria、constraints、status、acceptance_round、created_at、updated_at |
| 创建 | leader 创建（草稿）；boss 可见 |
| 编辑 | leader 可改；boss 不直接编辑内容 |
| 状态 | `draft` → `open` → `accepting` → `accepted` / `rejected` → `closed`；可 `cancelled` |
| boss 决策 | 接收验收（通过 / 打回）、取消需求、重开已关闭需求（需明确确认） |
| 关闭 | 验收通过 → `accepted` → `closed` |
| 取消 | boss 可取消；leader 可申请取消 |
| 归档 | 随项目归档；不单独物理删除 |
| 关联 | tasks、whiteboard、acceptance、evidence |

**状态转换**

```
draft --leader 提交--> open
open --leader 提交验收--> accepting
accepting --boss 通过--> accepted --> closed
accepting --boss 打回--> open
open/draft --boss 取消--> cancelled
closed --boss 重开--> open（明确确认，保留历史验收）
```

**规则**

- `accepting` 时 leader 不能改验收标准；boss 打回后退回 `open`。
- 同一需求只有一块白板；需求关闭 → 白板只读。
- 验收多轮：`acceptance_round` 递增，历史轮次保留。
- 取消需求不删除白板 / 证据，只读保留。

## 3. Task

| 项 | 定义 |
|---|---|
| 归属 | 一个 Requirement；由 leader 派给 niuma |
| 字段 | id、requirement_id、title、status、owner_agent_id、depends_on、created_at、updated_at |
| 创建 / 编辑 | leader / niuma 通过平台工具；boss UI 不直接创建 |
| 状态 | `backlog` → `in_progress` → `blocked` → `done`；可 `cancelled` |
| boss 可见 | **可以查看**：项目 / 需求详情里展示任务列表与状态，只读 |
| 归档 | 需求关闭后随需求只读 |
| 删除 | 不物理删除；取消保留 |

**规则**

- 一个任务最多一个 owner（niuma）。
- `blocked` 必须有原因和下一步。
- 任务完成不等于验收通过；验收由 leader 汇总后提交 boss。

## 4. Room 与 site

### 4.1 五种 room kind

| kind | 成员 | 块 | 创建 | 关闭 | 保留 |
|---|---|---|---|---|---|
| **boss room** | boss + secretary | boss 的交付收件箱；secretary 主入口 | 创建 secretary 时 | 不关闭 | 永远保留；Leader 列表顶部秘书 tab 进入 |
| **leader room**（UI「Leader 房间」，旧称直聊） | boss + leader + secretary | boss ↔ leader 一对一沟通；审批 / 知会 / meeting request 卡片 | 创建 leader 时（自动含 secretary） | 不关闭 | 永远保留 |
| **office room** | leader + 其 niuma | leader 与 niuma 的办公室；niuma 默认 site | leader 创建时保证存在；**创建 niuma 前必须已有** | 不关闭 | 永远保留 |
| **meeting room** | 会议成员：v1 固定含 boss + secretary + 被邀请 leader（可多 leader），按需 niuma | 多 leader 会议讨论 + 关联需求时的需求白板；纪要 | boss 确认 meeting request 后 | 只有 boss / secretary（按 boss 指令）可 close | 关闭后只读保留在全局会议列表 |
| **acceptance room** | boss + 该 leader + secretary（secretary 可读可发言、无验收卡、不是默认裁决人）；niuma 不可 | 单 leader 验收：验收卡 + 追问 + 通过 / 打回 | leader 提交验收时 | boss 通过 / 打回后关闭 | 关闭后不可再进入；沿用原流程回该 leader 的 Leader 房间 |

- 旧 `direct` 房间被 **leader room** 取代（成员从 boss + leader 变为 boss + leader + secretary）；旧 `work` 命名统一为 **office room**。
- **meeting room 不再属于单一 leader**：有 `creator`、`participants`（可多 leader）、`agenda`、可选 `minutes` / `decisions` / `unresolved`；不再用 `leader_id` 作为归属。
- **没有嵌套会议**：meeting room 只是 room kind，不是更高层 site；会议中不能再建会议。
- 除 meeting / acceptance 外，room 永不关闭；currentRoom 不会指向已关闭 room。
- room 成员边界（读写权限按 membership）见 [27 §7](27-site-and-rooms.md)。

### 4.2 Room 生命周期

```
meeting:    requested --boss 确认--> meeting room open --boss/secretary close--> closed（只读保留）
            requested --暂不开--> declined（已暂缓；不创建 room）
acceptance: submitted --leader 提交--> acceptance room open --boss 通过/打回--> closed（回该 leader 的 Leader 房间）
boss room / leader room / office room: 创建即永久 open
```

**规则**

- 房间是交互载体；会议 / 验收不是表单。
- 会议关闭后只读；仍在全局会议列表，成员可查历史；需要新会 → 新建 meeting room。
- leader room 是 Leader 房间的载体，常驻，不因会议结束 / 验收关闭而关闭。
- 打开 / 查看 room 不改变 site；只有发消息、强制召回、会议出入场、显式 `room_enter` 才变（[27](27-site-and-rooms.md) §4）。

### 4.3 site（`currentRoomId`）

| 项 | 定义 |
|---|---|
| 归属 | 每个角色（boss / secretary / leader / niuma）恰好一个 |
| 字段 | `currentRoomId`（site）；会议进出时另记 `preMeetingSiteId` |
| 默认 | boss：boss room；leader：自己的 leader room；niuma：自己的 office room；secretary：= boss site |
| 可处范围 | 见 [27 §3](27-site-and-rooms.md)：boss（boss room / 任一 leader room / 自己参加的 meeting room / 自己 leader 的 acceptance room）、leader（自己的 leader room / office room / 自己参加的 meeting room / 自己的 acceptance room）、niuma（office room / 被拉入的 meeting room）、secretary（始终 = boss） |
| 切换 | 仅：发消息；强制召回；会议创建 / 关闭自动出入场；显式 `room_enter` |
| 不切换 | 打开 / 查看 / 点击 leader / 搜索 / Cmd+K / 非房间页面停留 / 关闭页面 / 刷新 / 读 backlog |
| 无 away | 没有 away / 外派 / followBoss 状态 |

### 4.4 成员矩阵（摘要）

| room | boss | secretary | 该 leader | 其他 leader | 该 leader 的 niuma | 其他 niuma |
|---|---|---|---|---|---|---|
| boss room | ✓ | ✓ | — | — | — | — |
| leader room（某 leader 的） | ✓ | ✓ | ✓ | — | — | — |
| office room（某 leader 的） | — | — | ✓ | — | ✓ | — |
| meeting room | ✓（成员） | ✓（v1 固定） | ✓（被邀请） | 仅被邀请 | 仅被邀请时 | — |
| acceptance room（某 leader 的） | ✓ | ✓ | ✓ | — | — | — |

- 读 / 写靠 membership，不靠 site；读 backlog / 发言不改 site。
- 成员边界不因 boss 打开 / 点击改变；加入成员只能通过既有能力（如会议邀请 / 创建会议）。

## 5. Meeting（会议）

| 项 | 定义 |
|---|---|
| 归属 | 全局对象（不挂在某个 leader 下） |
| 字段 | id、title、topic / agenda、creator、participants（可多 leader）、linked_requirement_id（可选）、status（`open` / `closed`）、preMeetingSiteId（每成员）、created_at、closed_at、可选 minutes / decisions / unresolved |
| 创建 | leader 在 Leader 房间发起 **meeting request** → boss 确认；或 boss 让 secretary 发起并确认；创建 meeting room |
| 参与人 | v1 固定含 boss + secretary；被邀请 leader（可多）；按需 niuma |
| 状态 | `open` → `closed` |
| 关闭 | 只有 boss 或 secretary（按 boss 指令）；leader 不能 close；**不以纪要 / 结论为前置** |
| 纪要 | `secretary-duty` 的 workflow 期望：decisions / owners / next steps / unresolved；写会议 room 消息 + 关联项目知识（可选）；Hub 不强制 |
| 历史 | 关闭后只读保留；成员可查；新会新建 room |
| 白板 | 仅当 `linked_requirement_id` 存在时显示该需求的共享白板；白板属于需求，不建会议级白板；会议结束不锁 |
| 删除 | 不提供；关闭即可 |

**Meeting request**

| 项 | 定义 |
|---|---|
| 字段 | id、requester（leader）、title、topic、participants、status（`pending` / `confirmed` / `declined`，已暂缓）、created_at |
| 创建 | leader 在自己的 leader room 发起；同时出现在全局会议列表「待你确认」 |
| 处理 | boss 在 leader room 请求卡片上 `确认开会 →`（创建 meeting room）或 `暂不开`（declined / 已暂缓，不创建 room）；请求卡只读、leader 可重发 |
| 结果 | 确认成功：全员自动入场 + boss 前端自动跳转 `#/meetings/<id>`；失败 / 暂不开：不创建 room、不切 site、不跳转 |

## 6. Message

| 项 | 定义 |
|---|---|
| 归属 | 一个 Room |
| 类型 | boss / secretary / leader / niuma / system / card（审批、结论、证据、meeting request） |
| 字段 | id、room_id、sender、authorKind、type、text、attachments、created_at、status、delegatedBy（secretary 写操作审计用） |
| 状态 | `sending` → `sent` → `failed`；失败可重试 |
| 编辑 / 删除 | 不提供编辑；不提供删除历史；敏感信息靠 token / 数据目录保护 |
| 附件 | 文件 / 图片 / 链接；大小和类型限制 |
| 关联 | 可引用白板块 `[[白板#page#^id]]` |

**规则**

- **secretary 消息 `authorKind=secretary`**，不能伪装成 boss；UI 显示 `<secretary.name> · Secretary（代表 boss）`；secretary 的 name 默认 `Old Humpy`，role/id 不变；
- **所有 agent 的 id 由统一生成器生成**：形容词 + 人名 slug（如 `brave-alice`），name 为 title-case；secretary 例外地使用固定 role/id，但 name 走同一展示名规则（见 [28-agent-naming.md](28-agent-naming.md)）；
- 聊天是过程，不自动写入白板；leader 明确沉淀才进白板；
- 失败消息保留在本地，可重试；不静默丢失；
- 会议关闭后不可再发消息（只读）；
- 所有写操作审计 actor=secretary、delegatedBy=boss、来源 room / message。

## 7. Agent

| 项 | 定义 |
|---|---|
| 角色 | `secretary` / `leader` / `niuma`（boss 是唯一人类用户，也有 site；不是可创建 / 删除的 agent 行） |
| 字段 | id（slug，如 `brave-alice`）、role、name（展示名 `Brave Alice`）、runtime、model、provider（需要时）、status、config、currentRoomId、created_at、updated_at、archived_at |
| 创建 | secretary：onboarding 第 06 步必选创建（旧实例一次性创建）；leader：boss 创建（可跳过）；niuma：leader 创建（受 max_niuma 限制，须先有 office room） |
| 状态 | `idle` / `busy` / `stalled` / `sleeping` / `waking` / `offline` / `stopped` / `error`（leader / niuma 可 `archived`） |
| 启停 | boss 可停 leader / secretary；leader 可停 niuma；恢复需 runtime 可用；`stopped` 不因消息自动启动 |
| 归档 / 删除 | leader / niuma 可归档（条件沿用）；**secretary 不可删除 / 归档**，无第二个；清空用“重置会话” |
| 替换 | leader 替换：旧 leader 归档，新 leader 继承未完成需求 / 白板 |
| 配置 | runtime、model、provider、prompt、skills、tools、permissions、max_niuma、language、project scope、Node 放置（执行节点） |
| 关联 | rooms、niuma、requirements、whiteboard edits、site |

**SECRETARY 专属规则**

- `role=secretary`；全局唯一一个实例；不是 leader、不是 niuma；没有自己的 niuma；无自己的 leader 卡片 / 验收卡；
- 能力面与 boss 同级（不额外裁剪）；读 / 写受 room membership 约束；
- 不能删除；无“创建第二个”入口；onboarding 必须创建、不是自动创建；
- Settings → Secretary 管理 runtime / model / provider / system prompt / skills（默认 `secretary-duty`）/ 状态与启停 / 重置会话 / site / 执行节点；
- 重置会话只开新 session，不清知识文件；切换 runtime 需重启并新 session；
- 审计 actor=secretary、delegatedBy=boss。

**leader / niuma 规则**

- 一个 leader 最多一个待 boss 处理的 pending item（MVP 约束，后续可评估）。
- 一个 leader 最多 N 个 niuma（配置项，默认 5）。
- niuma 故障不直接打扰 boss；leader 汇总后告知 / 审批。
- agent 配置变更写审计；下一次对话生效。
- leader 创建时默认 site = 自己的 leader room；niuma 创建时默认 site = office room。

## 8. Notification

| 项 | 定义 |
|---|---|
| 类型 | meeting request / meeting / acceptance / approval / notice / secretary report / system |
| 字段 | id、type、leader_id / meeting_id、title、body、read_at、created_at、deep_link |
| 创建 | 平台事件产生；secretary 在 boss room 的汇报也产生未读 |
| 状态 | `unread` → `read` |
| 删除 | 不提供；可按时间归档 |
| 渠道 | Leader 列表未读点、秘书 tab 未读点、会议列表 / 房间未读、审批 / 知会红标签、浏览器通知；无通知中心 |
| 规则 | 不做独立通知对象；未读从消息派生；审批 / 知会是 Leader 房间消息；会议请求是 leader room 消息 |

## 9. Evidence / Artifact

| 项 | 定义 |
|---|---|
| 归属 | 验收轮次 / 需求 |
| 类型 | link / file / commit / screenshot / report |
| 字段 | id、requirement_id、acceptance_round、type、title、uri、size、created_at、status |
| 状态 | `draft` → `submitted` → `accepted` / `rejected`；过期 `expired` |
| 创建 | leader / niuma 提交验收时上传 / 引用 |
| boss 操作 | 查看、预览、作为通过 / 打回依据 |
| 删除 | 不物理删除；验收关闭后保留 |
| 规则 | 证据必须可定位（链接 / 文件 / commit）；服务地址需标明有效期 |

## 10. Whiteboard / Page / Block

| 项 | 定义 |
|---|---|
| 归属 | 一个 Requirement；所有会议共享 |
| 字段 | board_id、requirement_id、page_id、block_id、title、order、content、updated_at |
| 创建 | 平台随需求创建 board；leader / niuma 创建页 / 块 |
| 页状态 | `active` / `archived`（需求关闭时只读） |
| 块状态 | `active` / deleted（软删除）/ referenced |
| boss 操作 | 切页、简单文本编辑、复制引用 |
| agent 操作 | 页 CRUD、块 CRUD、局部写 |
| 删除 | 页 / 块软删除；引用提示失效；需求关闭只读 |
| 规则 | 会议不锁定白板；远程更新自动同步；同块编辑冲突行内提示；**会议不拥有白板**，只有关联需求时才展示该需求白板 |

## 11. Knowledge / Memory（三层，纯 markdown）

| 层 | 位置 | 写 | 读 |
|---|---|---|---|
| agent 个人长期知识 | `data/knowledge/agents/<agentId>/` | owner（secretary 用 `agents/<secretaryId>/`） | owner + boss |
| boss 偏好 | `data/knowledge/boss/` | secretary | boss + 所有 leader |
| 项目 / 需求知识 | `data/projects/<projectId>/knowledge/` | 项目成员（沿用项目权限） | 项目成员 |

- **没有** `knowledge/secretary/`；secretary 复用 `agents/<secretaryId>/`；
- open items / leader briefs / 笔记：secretary 个人目录下自由文档，由 `secretary-duty` 约定，无 DB 表、无固定 schema；
- **不再使用** `boss_memories` DB 表 / `open_items` / `leader_briefs` 表；`memory_capture` 旧语义（写项目 knowledge 共享 `memory/`）作废，按三层目录重做（工具形态 D3 落）；
- 没有自动 curator；对话上下文归 runtime 原生 session，不自动转长期记忆；
- 项目知识仍沿用知识库 / 白板 / 验收（验收写 `knowledge/acceptance/<requirementId>.md`）；
- 需求白板当前 `data/boards/<requirementId>/<pageId>.md` → 目标 `data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`，保持 markdown 页，不改成 JSON；
- 重置 secretary 会话不清个人 / 项目知识文件。

## 12. 权限矩阵

> secretary 列与 boss 列同级（代表 boss 执行）；差别在身份、审计与 room membership 边界，不额外裁剪工具。

| 对象 / 动作 | boss | secretary | leader | niuma | system |
|---|---|---|---|---|---|
| Project 创建 / 编辑 / 归档 | ✓ | ✓（代表 boss） | — | — | — |
| Requirement 创建 / 编辑 | — | — | ✓ | — | — |
| Requirement 取消 / 重开 | ✓ | ✓（代表 boss） | 申请 | — | — |
| Task 创建 / 推进 | 只读查看 | 同 boss | ✓ | ✓（被分配） | — |
| 创建 leader | ✓ | ✓（代表 boss） | — | — | — |
| 创建 secretary | 仅 onboarding / 一次性创建 | — | — | — | — |
| 创建 niuma | — | — | ✓ | — | — |
| Agent 配置（leader） | ✓ | ✓（代表 boss） | — | — | — |
| Agent 配置（secretary） | Settings → Secretary | — | — | — | — |
| 创建 / close meeting | 确认 request / close | 发起（boss 指示）/ close（boss 指令） | 发起 request | — | — |
| 验收提交 / 裁决 | 裁决 | 可读可发言（无验收卡、非默认裁决人） | 提交 | — | — |
| Room 成员读写 | 按 membership | 按 membership（所在 / 被加入的 room） | 按 membership | 按 membership | — |
| Whiteboard 页管理 | 切页 | 同 boss（代表 boss） | ✓ | ✓ | — |
| Whiteboard 文本编辑 | 简单文本 | 同 boss | ✓ | ✓ | — |
| Knowledge 个人目录 | 读 | 写自己的（`agents/<secretaryId>/`） | 写自己的 | 写自己的 | — |
| Knowledge boss 偏好 | 读 | 写（`knowledge/boss/`） | 读 | — | — |
| Evidence | 查看 / 裁决 | 同 boss | 提交 | 提交 | — |
| 审计 | 可查看 | 所有写操作 actor=secretary、delegatedBy=boss | — | — | 记录 |

## 13. 级联与不变量

- Project 归档 → Requirement 只读 → Whiteboard 只读；Leader / Room 只读。
- Requirement 关闭 → Whiteboard 只读；Meeting 可继续但不能再改白板。
- Leader 归档 → 其 Room 只读；未完成需求需先转交 / 关闭。
- niuma 归档 → 其 Task 需转交 / 取消。
- 页删除 → 块引用失效提示；不静默丢引用。
- 任何对象不物理删除；归档保留可导出（SECRETARY 不提供删除）。
- 所有写操作带版本号；冲突不静默覆盖。
- **SECRETARY**：全局唯一（或旧实例尚未创建时为零，创建入口唯一）；存在 secretary ⇔ boss room 存在；每个 leader room 必含 secretary；secretary site 始终 = boss site；不能删除。
- **site**：每个 agent 任何时刻恰好一个 site；只由四类事件切换；权限按 membership；没有 away；读 / 发不改 site（[27](27-site-and-rooms.md) §8）。
- **Meeting**：v1 必含 boss + secretary；可多 leader；leader 不能 close；关闭只恢复仍在 meeting room 的成员（preMeetingSiteId），已被召回者保留当前 site；会议历史只读保留；不嵌套会议。
- **Acceptance**：per-leader room（boss + leader + secretary）；niuma 不可；关闭 / 回退沿用原流程回 leader 的 Leader 房间。
- **知识**：无 `knowledge/secretary/`；无 DB 记忆表；无自动 curator。

## 14. 待定

1. Requirement 是否允许 boss 直接创建（当前：leader 创建，boss 决策）。
2. 已关闭需求重开是否保留旧验收轮次（当前：保留）。
3. Agent 替换是否支持跨 runtime（当前：允许，新 leader 重新接管）。
4. ~~Task 是否需要在 boss UI 有只读进展视图~~：已确认需要，boss 可只读查看任务列表。
5. 通知模块不进入 1.0；未读只从消息派生（浏览器通知沿用 v1.7）。
6. 验收房间中 secretary 的职责深度：已定成员、可读可发言，无验收卡、不是默认裁决人；是否进一步承担例行整理由 workflow / skill 决定。
7. 需求白板迁到项目下的路径与迁移时间：实现阶段（保持 markdown 页）。
8. `memory_capture` 等旧工具的最终替换形态（D3 落）。
