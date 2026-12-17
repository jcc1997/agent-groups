# CR-003：SECRETARY（全局秘书 / Boss Chief of Staff）

- 日期：2026-12-15
- 状态：**已批准（2026-12-15）：A–G 已关闭，纳入 v1；已验收（2026-12-16）：Stage1–3 验收通过并关闭；M7 主体已落、E2E 29/29 通过（2026-12-16，Stage 4 重构）；2026-12-17 随 Stage 4 验收通过，Stage 4 已关闭，Stage 5 进行中**——W1–W11 主体实现见 [M7-secretary.md](../stage4/M7-secretary.md) 的 as-built 注记
- 关联：[Stage1 17 agent 配置](../stage1/17-agent-configuration.md)、[D1 领域模型](../stage3/D1-architecture-overview.md)、[D3 工具/API](../stage3/D3-tools-api-contracts.md)、[会议实现](../../internal/app/meetings.go)

## 1. 产品意图

BOSS 的 leader 数量增长后，无法逐个查看所有 leader、记住每个 leader 做到哪；需要在 BOSS 与所有 leader 之间增加一个全局唯一的 **SECRETARY**：

- 代替 BOSS 对接 leader；
- 把 BOSS 的指令起草为给 leader 的可执行 prompt；
- 规范 leader 向上汇报；
- 与 BOSS 一同参会、做纪要、控场、主持结论；
- 帮 BOSS 汇总项目/leader 状态、召集会议、下发任务；
- 代替现在“一次性会议总结 LLM 调用”。

一句话：

> **SECRETARY = BOSS 的幕僚长：替 BOSS 管 leader 的沟通、节奏、记录和汇报。**

## 1.1 能力 vs workflow 的边界（重要）

本 CR 必须区分两层：

| 层 | 由谁提供 | 内容 |
|---|---|---|
| **Hub 能力** | Hub 代码/API/tool | 能做什么、数据/状态机/权限/审计；不做“应该怎么做”的流程强制 |
| **workflow 期望** | prompt / skill / harness | 秘书应先出结论再结束、只在明确指令下删 leader、会议控场方式、汇报规范等 |

原则：

- Hub 不把“会议结束前必须有纪要”“删除前必须确认”做成硬错误/闸门；
- Hub 只提供 meeting request/confirm/close、存档、历史查询等能力；
- 期望流程写在 `secretary-duty` skill / role prompt / hard rules 里；
- 只有身份、安全、数据完整性等底线才由代码硬约束；
- 违反 workflow 是 prompt 质量问题，不是 API 拒绝。

## 2. 已明确 / 倾向的方向

| # | 结论 | 状态 |
|---|---|---|
| 1 | SECRETARY 全局唯一 | 明确 |
| 2 | 只对接 leader；不直接指挥 niuma | 明确 |
| 3 | 每个 boss↔leader 直聊固定成员：boss + leader + secretary | 明确 |
| 4 | 它一般不出声；boss `@secretary` 或 boss 从全局入口明确下令时才发言 | 明确 |
| 5 | 它跟着 boss：boss 进入某房间，secretary 才实时订阅该房间；不是永久后台读所有房间 | 明确 |
| 6 | 从外面派它去找 leader 后，它处于“离开”状态，直到下一次被 boss @ | 明确 |
| 7 | 需要一个面板查看 secretary 现在在哪 | 明确 |
| 8 | 权限等同 boss（delegated），但具体边界待定 | 方向 |
| 9 | 可能要引入 site 概念，统一所有角色的“当前在哪” | 讨论中 |
| 10 | 待讨论完成后另开实现；目前不改角色/房间/会议代码 | 明确 |
| 11 | 生命周期：onboarding 创建、全局唯一、Settings 配置、不可删除；**纳入 v1** | 已定 |

## 3. 当前产品/代码缺口（as-built）

- 角色只有 boss / leader / niuma，没有 secretary；
- 直聊房间只有 boss + leader；
- agent 可同时是多个 room 的成员；`room_enter` 的 `activeRoomId` 只是 `room_read/room_say` 默认房间，不是真正“位置”；
- delivery 按 room membership + cursor，没有“当前 site / 实时订阅范围”；
- 没有 boss presence 上报；
- 会议是单 leader 会议；`meeting_request` / `meeting_close` 由 leader 发起/结束；
- 当前代码里没有找到“一次性会议总结 LLM 调用”（只有 meeting_request/close、会议房间/待办）；需要确认用户所指位置；
- 原型里的 Cmd+K 是全局搜索；实际 Web 未绑定快捷键。

## 4. 讨论清单 A–G（防止遗漏）

> 目前只讨论到 A；B–G 保留完整问题，逐个讨论。**未确认前不实现。**

### A. 在场 / 房间 / 订阅 / site（已关闭，2026-12-15）

**术语**

- `site` = `currentRoomId`；一个 agent 同一时间只有一个 site。
- **不再使用 away / 外派 / followBoss 状态**。
- **secretary 的 site 始终与 boss 一致**；它是 boss 的影子/随行位置。
- 让 secretary 去别的 room 干活，不需要改变它的 site：它可以直接调 tool `room_read` / `room_say`；读/发言本来就不要求 site 在那个 room。

**已定规则**

1. 每个 agent 必须始终有一个 site；没有“不订阅”状态。
2. `currentRoom` 只决定实时投递；其他 room 进入 backlog。
3. 读写权限看 room membership，不看 site：
   - 不在 room 但仍是成员 → tool 可读 backlog，也可发言；
   - 读/发言不改变 currentRoom；
   - 不是成员不能读/发。
4. room 成员边界：
   - leader room = boss + leader + secretary；
   - boss room = boss + secretary；
   - office room = leader + niuma；
   - meeting room = 会议成员；
   - niuma 只能看 office room 或被拉进去的 room。
5. 角色可处 site：
   - boss：boss room / leader room / meeting room；
   - leader：自己的 leader room / office room / meeting room；
   - niuma：office room / meeting room；
   - secretary：始终与 boss 一致；可去任意 ledger room 办事，但不改变 site。
6. **site 切换只发生在**：
   - 在某个 room 发消息；
   - 强制召回；
   - 创建会议/会议关闭的自动出入场；
   - 显式 `room_enter`。
   - 打开 room、查看页面、cmd+k 打开 **都不算**切换。
7. leader 创建时默认 leader room；之后 site 不自动变，最后在哪个 site 就是哪个；只有显式 `room_enter` / 强制召回 / 会议出入场会改变。
8. boss 进入 leader room 不会切 leader。
9. boss 在 leader room 发任何消息 → 强制把 leader 切到该 leader room。
10. meeting room 的 `@`：只有 boss / secretary 能触发；可以强制任何当前会议成员（leader 或 niuma）切到 meeting room；不会把非会议成员拉进会议。
11. boss / secretary 找 leader → 强制召回；boss 找 secretary → 强制召回。
12. 创建会议时，所有 meeting 成员自动进入 meeting room；记录各自 `preMeetingSiteId`。
13. 会议关闭：
    - 关闭时仍在 meeting room 的成员 → 回到 `preMeetingSiteId`；
    - 已被强制召回离开 meeting room 的成员 → 保留当前 site；不被会议关闭再次拉回。
14. **secretary 的 site**：
    - secretary.currentRoomId **始终同步 boss.currentRoomId**；
    - boss 发消息导致 site 变化时，secretary 立即跟随；
    - secretary 被派去某个 leader room 办事时 **不改变 site**，仍留在 boss 所在 room；它通过 tool `room_read` / `room_say` 远程工作；
    - 目标 leader 会被“找”触发强制召回；
    - 读/发言不改变任何人 site。
15. niuma 创建默认 office room；**必须先有 office room 才能创建 niuma**；leader 创建时保证 office room 存在。
16. boss 首次进入默认 boss room。
17. boss 在 leader 列表 / 项目页 / 设置页等非房间页面 → 保留上一个 room 的 site；只有进入房间领域并**发消息**才切换。
18. boss room 是真实持久 room，成员 boss + secretary。
19. 一个 agent 同一时间只在一个 room；不存在“多 room 并存”，也不存在嵌套会议；meeting room 只是 room kind。
20. meeting room 关闭是唯一会关闭的 room 类型；leader room / office room / boss room 持久存在，因此 currentRoom 不会指向已关闭的 room（会议回退按 13）。
21. UI 展示每个角色的 site；具体布局/样式原型阶段决定。

**剩余（不阻塞 A，原型/后续处理）**

- boss room 是否在房间列表展示、cmd+k 的具体交互：原型阶段定。
- niuma 不做额外强制召回；v1 只在 office/meeting 间由会议或显式 `room_enter` 移动。
- 位置面板布局：原型阶段定。

### B. 能力与规则边界（已关闭，2026-12-15）

**核心原则**

- **能力面**：SECRETARY 和 boss **同一级别、几乎完全相同**；不额外做 per-tool 权限裁剪，不额外设“只有 boss 能调用”的硬门槛；
- **规则面**：哪些事该做/不该做（例如“只有明确说删才删”）由 **prompt / 角色通用职责 / hard rules** 约束，不由 Hub 权限系统额外拦截；
- **身份/审计差异**：
  - secretary 使用自己的身份行动，不持有/冒用 boss token；
  - 消息标记 authorKind=secretary，不能伪装成 boss；
  - 所有写操作审计 actor=secretary、delegatedBy=boss、来源 room/message；
- 没有额外的“需 boss 二次确认”权限弹窗；是否确认由 secretary 的 prompt 规则和协作语境决定；
- 具体工具面按 boss 管理能力映射，D3/实现阶段落；原则是不额外裁剪。

**能力面**

- 与 boss 同级的管理能力：agent、项目、需求、任务、房间、会议、知识库/白板、设置等；
- 读/写/创建/删除/启停等能力以 boss 管理面为准；
- 房间消息读取仍遵循 room 成员边界：secretary 能看到的是“它所在/被加入的 room”，不是额外拿到 boss 全部可见房间的全局读取权；
- 它与 boss 同在的 room 自然能读：boss room / leader room / 它参加的 meeting room。

**规则面（prompt 约束，不是权限闸门）**

- 删除 leader：boss 明确说“删掉 leader 周”才执行；只是“周好像没用了”只能建议；
- 审批/验收/归档/改 leader system prompt 等高风险动作：按 secretary 的 system prompt 和平台 hard rules 判断是否需要先向 boss 确认；
- 只对接 leader：不绕过 leader 直接指挥 niuma；
- 不伪造 boss 身份；
- 这些规则由提示词层承担，Hub 不额外硬编码“secretary 不能删 leader”。

**审计**

- 所有写操作记录 actor=secretary、delegatedBy=boss、目标、动作、结果、来源 room/message；
- 高风险操作记录 boss 的原始指令文本/消息引用；
- room 消息 authorKind=secretary，UI 可显示“Secretary（代表 boss）”。

**Settings → Secretary**

必须在设置新增一个 Secretary section，至少包括：

- runtime；
- model；
- provider（如 runtime 需要）；
- system prompt（专属 prompt）；
- skills：与 leader 相同的 skill 配置列表，默认选中 `secretary-duty`；
- 当前状态 / 启动、停止（按 G 的生命周期决定）；
- 位置/site 展示（按 A 的 site 规则）。

要求：

- 全局唯一，只配置一个 secretary，不出现新建/多实例；
- 修改配置走正常配置保存/审计；
- 具体字段分组和 UI 形态在原型阶段定；
- 全局角色通用职责仍可放在 Settings → 提示词（role_secretary），专属 system prompt 放本 section。

**剩余（不阻塞 B）**

- 具体工具清单、审计 UI、secretary 配置字段的最终布局，在 D3/原型阶段定。

### C. 给 leader 起草 prompt / 汇报规范（已关闭：转 skill，不在核心设计）

**决策**

- 这类行为**不在本期核心代码/角色逻辑里单独设计**；
- Settings → Secretary 提供与 leader 类似的 **skills 配置列表**；
- 默认给 SECRETARY 一个平台 skill：`secretary-duty`；
- `secretary-duty` 的 skill 内容承载这些规则：
  - 如何把 boss 指令起草成给 leader 的 prompt；
  - leader 向上汇报的结构/语气/必填信息；
  - 与 boss 汇报的规范；
  - 会议控场、纪要、未决项；
  - 其他秘书工作方法。
- `secretary-duty` 默认选中；boss 可在 SECRETARY 的 skills 列表里像 leader 一样选择/调整；
- 规则内容属于 **skill 文本**，不写死在 Hub 的权限/核心逻辑里；
- 具体 skill 文案后续编写，不在 CR 展开。

**与 prompt 分层的关系**

```text
平台介绍
  → role_secretary 通用职责
  → SECRETARY 专属 system prompt
  → 选中的 skills（默认含 secretary-duty）
  → 平台 hard rules
```

### D. 会议 / 纪要 / 一次性总结（已关闭，2026-12-15）

**1. 会议发起流程**

- leader **可以发起和 boss 开会的 request**，但**不能直接拉起会议**；
- 流程：
  1. leader 在直聊里提出 meeting request，列出参会人（以及主题/议题）；
  2. boss 确认；
  3. Hub 创建 meeting room；
  4. 所有会议成员自动进入 meeting room；
  5. boss 的前端**自动跳转**到新 meeting room（不要求 boss 再去全局会议列表点一次）；
- boss 也可以通过 secretary 发起会议；
- v1 会议即时创建，不做排期/周期会议；
- 创建会议时，所有 meeting 成员自动进入 meeting room；
- v1 所有会议都有 boss + secretary 参加。

**2. 会议房间**

- meeting room 是普通 room kind；
- 支持多成员 / 多 leader 同会；
- 成员：boss + secretary + 被邀请的 leader（需要时可包含 niuma）；
- 会议关闭后，会议聊天记录仍可被会议成员查询（read-only）。

**3. 谁控制关闭**

- leader 不能直接关闭会议；
- 只有 secretary（按 boss 指令）和 boss 可以直接结束；
- secretary 可以在 boss 说“结束”后执行 close；
- secretary 不能自行判断“会开完了”就关闭，必须等 boss（这是 workflow/prompt 期望，不是 Hub 硬闸门）。

**4. 结论/纪要**

- “结束前 secretary 必须输出 decisions/owners/next steps/unresolved” 是 **prompt / `secretary-duty` skill 的期望流程**；
- **Hub 不强制要求这些字段，不因缺少纪要而拒绝 close**；
- secretary 应产出：
  - decisions；
  - owners；
  - next steps；
  - unresolved items；
  - 关联需求/任务（如有）。
- 纪要落点：
  - 会议 room 内可见纪要消息；
  - 关联项目/需求时写 markdown 到对应知识库；
  - 无关联项目只保留 room 纪要；
  - 白板只在会议本身使用白板时更新；
  - 需求/任务状态由 secretary 按决策更新（prompt/能力允许时）。
- Hub 只提供保存/查询/知识库写入能力；是否写、写成什么格式，由 workflow 决定。

**5. 一次性总结**

- MVP 中曾有独立的“一次性会议总结 LLM 调用”；
- v1 **删除该路径**，不再新增独立 summarizer 服务/LLM 调用；
- secretary 本来就参与会议，由它按 skill/prompt 产出结论和纪要；
- 当前主代码没有该调用；实现时不要重新引入。

**6. 控场**

- secretary 负责流程：开场、议程、收束、未决项；
- 可以 `@` 参会者、强制召回（meeting room 的 @ 只有 boss/secretary 能触发）；
- 不硬性禁言；
- boss 仍可直接发言/打断；
- “未确定事项”由 secretary 主动提出，属于 workflow 质量，不是 API 强制。

**7. 关闭后**

- 关闭时仍在 meeting room 的成员 → 回 `preMeetingSiteId`；
- 已被强制召回离开的成员 → 保留当前 site；
- meeting room 变只读，会议成员仍可查询聊天记录/纪要；
- 需要新会就新建 meeting room。

**8. 数据模型影响（设计目标）**

- meeting 不再只属于单一 leader：creator、participants、agenda、minutes、decisions、unresolved；
- 现有 `meeting.leader_id` 改为 participants/creator 模型；
- `meeting_request` / `meeting_confirm` / `meeting_close` 按新流程重做；
- 纪要字段可选，不能成为 close 的硬前置条件；
- schema 在 D4/实现阶段落。

**剩余（不阻塞 D）**

- 纪要 markdown 模板/路径；
- 会议议程 UI；
- 会议邀请/排期（v1 不做）；
- 录像/逐字稿（v1 不做）。

### E. 全局入口 / UI（已关闭，2026-12-15）

**1. Secretary 入口**

- 在 **Leader 列表最前面**新增固定的 **秘书 tab/入口**，位于所有 leader 之前；
- 打开后就是 boss room（boss + secretary）；
- 有未读标记；
- 不是 leader row，不参与 leader 排序，不需要搜索；
- Mobile 同样在 Leader 列表顶部提供秘书入口；
- **不使用 Cmd+K 作为 secretary 入口**。

**2. Cmd+K**

- Cmd+K 继续留给全局搜索，不与 secretary 冲突；
- secretary 使用 Leader 列表顶部的固定入口；
- 后续是否额外加快捷键，原型阶段再定。

**3. Boss room**

- 真实、持久 room，成员只有 boss + secretary；
- 历史持久保存；
- 是 secretary 主入口和交付收件箱；
- 秘书 tab 打开的就是它。

**4. Site**

- 打开秘书 tab / boss room 页面不切换 site；
- 只有 boss 在 boss room 实际发消息，boss site 才切到 boss room，secretary 跟随；
- 关闭页面不回退 site。

**5. 未读与汇报**

- boss room 有未读标记；
- secretary 完成任务后可在 boss room 汇报；
- secretary 在 leader room/meeting room 的发言按正常 room 历史保存；boss 不在该 room 时只进 backlog，不额外推送。

**6. Room 内 UI**

- leader room / meeting room 中 secretary 是正式成员；
- secretary 消息使用独立 author 样式（`Secretary` / `代表 boss`）；
- composer 支持 `@secretary`；
- 只有 boss 的 @ 触发 secretary，leader 的 @ 不算召唤；
- 不新增“秘书专用 room tab”。

**7. 会议从 leader 房间中拿出**

- 会议可能有多个 leader，因此**不再挂在某个 leader 的对话/room 列表下**；
- 新增全局 **会议** 入口/导航（与 Leader、项目同级），展示所有会议；
- 会议列表字段：标题、参与人、状态（open/closed）、创建时间、关联项目（可选）；
- 从列表点击进入 meeting room；
- meeting room 仍然是普通 room，成员进入后按 site 规则；
- leader 仍可在直聊中发起 meeting request；boss 确认成功后，会议创建并出现在全局会议列表；**boss 前端自动跳转到该 meeting room**；
- 自动跳转是前端行为：Hub 创建会议返回 roomId，前端导航；创建失败不跳转；
- 其他 agent 没有浏览器 UI，按 site 规则自动进入 meeting room；
- leader 页面不再有“会议”room tab；验收等单 leader 房间暂不调整；
- 会议关闭后仍保留在列表，可被成员打开查看历史。

**8. Settings**

- Settings 增加 Secretary section；
- 只有一个 secretary，没有新建/多实例入口；
- 不放进 Agents 普通列表；
- 字段见 B：runtime/model/provider/system prompt/skills/status。

**9. Site 展示**

- 每个角色都要展示 site；
- 具体组件/位置/样式原型阶段定；
- 候选：全局位置面板 + 当前 room header 的 `site: ...`。

**10. Hub 能力 vs UI workflow**

- UI 不实现“没有纪要不能关会”“删除前必须弹确认”等 hard gate；
- UI 只展示状态、入口、触发工具；
- 流程约束由 `secretary-duty` / prompt / hard rules 承担。

**剩余（原型阶段定）**

- 秘书 tab 的视觉形态/未读样式；
- 会议全局列表的布局和筛选；
- site 展示具体位置；
- 搜索快捷键与原型冲突处理；
- mobile 导航细节；
- 会议是否支持 URL 直达（倾向支持）。

### F. 记忆 / 知识（重新规划，2026-12-15 已关闭）

**原则**

- 长期记忆不再建固定数据模型/DB 表；
- 只有 **项目 / 需求长期知识** 保留结构化能力（知识库/白板/验收等）；
- 其他记忆都是 **自由目录 + 纯文档**，agent 自行决定怎么组织；
- Hub 提供宽泛的目录/文件读写能力（list/read/write/append/delete/search），不规定文件结构；
- 不建 `boss_memories` / `open_items` / `leader_briefs` 等 DB 表；
- 对话上下文仍归 runtime 原生 session。

**目录规划**

```text
data/
  knowledge/
    agents/<agentId>/          # agent 个人长期知识；secretary 也用这里
    boss/                      # boss 偏好记忆
  projects/<projectId>/
    knowledge/                 # 项目长期知识（结构化 kb_*）
    requirements/<requirementId>/board/  # 需求白板（结构化 markdown 页；当前在 data/boards 下）
```

- **不存在的目录**：`knowledge/secretary/`；secretary 复用 `knowledge/agents/<secretaryId>/`；
- `open items` / `leader briefs` / 笔记都放 `knowledge/agents/<secretaryId>/` 下，由 `secretary-duty` skill 约定；
- `knowledge/boss/` 是 boss 偏好记忆自由目录：
  - **写入：secretary**；
  - **读取：boss + 所有 leader**；
  - 其他 agent 不写；
- `knowledge/agents/<agentId>/` 个人目录：
  - owner 读写；
  - boss 可读（含 secretary 的 open items / leader briefs）；
  - 其他 agent 默认不可读；
- 项目/需求知识：沿用项目成员权限。

**项目知识 / 白板路径核对**

- 项目知识：当前已实现为 `data/projects/<projectId>/knowledge/`，✅；
- **需求白板当前实际是 `data/boards/<requirementId>/<pageId>.md`**（每页一个 markdown，不是 JSON）；D4 也是这个路径；
- “`data/projects/requirements/<requirementId>/board.json`”不是当前实现；如果按项目归属重构，建议目标为
  `data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`，**保持 markdown 页面**，不改成单个 JSON（白板块/引用/自动 git 当前都建立在 markdown 上）；
- 白板路径迁移属于实现阶段，不在 CR 内定死；本 CR 只记录“项目/需求知识应归到项目下”的方向。

**当前 as-built（2026-12-15，供对照）**

| 能力 | 现状 |
|---|---|
| 对话上下文 | runtime 原生 session；`agents.session_id` 持久化并 resume |
| 个人长期知识 | 没有独立实现；`memory_capture` 写项目 knowledge 的 `memory/<category>/`，无 agentId，实际是项目共享 |
| 项目知识 | `projects/<projectId>/knowledge/**` markdown + `kb_fts` 派生索引；`kb_read/search/context/write/delete/index` |
| 需求知识 | 验收写 `knowledge/acceptance/<requirementId>.md`；白板 `boards/<requirementId>/*.md` |
| Boss 偏好 | `boss_memories` DB 表（project-scoped）；read 任意 agent，add/update 仅 leader；不自动注入 |
| 自动整理 | curator 设计提到但未实现；leader“记忆保留策略”未实现 |
| open items / leader briefs | 不存在 |

**改造留到实现阶段**

- 去掉 `boss_memories` DB 表，改为 `knowledge/boss/` 文档；
- 给 agent 增加个人自由目录；
- 新增通用 knowledge file tools；
- secretary 工作目录 + skill 约定；
- 不改 runtime session 模型。

### G. 生命周期 / 范围（已关闭，2026-12-15）

**1. 角色身份**

- 新增 role：`secretary`；
- 全局唯一，一个实例；
- 是一等 agent：有独立 agent identity、runtime、session、配置；
- 不是 leader，不是 niuma；
- 没有自己的 niuma、没有 leader 待办/验收职责；
- 不进入 Agents 普通列表；出现在 Leader 列表顶部秘书 tab 和 Settings → Secretary。

**2. 创建（onboarding 必须有秘书步骤）**

- **onboarding 必须显式创建秘书**，不是后台自动创建；
- 当前 onboarding 7 步：01–04 介绍、05 接入执行节点、06 runtime + 可选首个 leader、07 首个项目；
- 调整为 **8 步**：
  - 01–04 介绍
  - 05 接入执行节点
  - **06 创建秘书（必选，不能跳过）**
  - 07 创建首个 leader（可选）
  - 08 首个项目（可选）
- 第 06 步内容：
  - 选择 runtime / model（从已就绪 runtime 中选，预选默认）；
  - system prompt 默认值（可先默认，详细配置去 Settings）；
  - skills 默认含 `secretary-duty`；
  - 创建成功后显示完成态，再继续；
  - 创建失败停在本步并报错，不进入下一步；
- 创建秘书时同时：
  - 建 boss room（boss + secretary）；
  - 把 secretary 加入所有已存在的 leader room；
  - 后续新建的 leader room 自动包含 secretary；
- 只在 onboarding 创建一次；
- 已有旧数据/升级的实例如果还没有 secretary：在秘书 tab/Settings 提供**一次性创建秘书**入口，走同一创建流程（不是可重复新建）；
- 正常状态下没有“新建 secretary”“删除 secretary”“创建第二个”的入口；
- 创建完成后 Settings → Secretary 管理 runtime/model/system prompt/skills/状态；

**3. 配置与运行**

Settings → Secretary（B/E 已定）管理：

- runtime；
- model；
- provider；
- system prompt；
- skills（默认含 `secretary-duty`）；
- 当前状态、启动/停止/重启；
- 位置/site 展示；
- 重置会话（新 session）；
- Node 选择在分布式执行落地后加入（默认本地/自动）；按 v1 已完成的 M6 能力走；
- 修改 system prompt/skills/model：下一次运行生效；
- 切换 runtime：重启，旧 session 不能跨 runtime resume；界面提示会开启新 session；
- 重置会话不清个人长期知识/项目知识（文件保留）。

**4. 生命周期**

- 和普通 agent 一样有 running/idle/sleep 状态；空闲可休眠，消息/@/会议唤醒；
- 持久 session；重启 Hub/Node 后按 session id resume；
- 可停止、启动、重启（Settings → Secretary）；
- 不能删除；如要清空，用“重置会话”；
- 不创建 leader todo/审批/验收记录；审批由 leader 发起的流程进入 boss 的待办，secretary 可代表 boss 处理；
- 不拥有自己的 workspace 代码权限（沿用执行节点/Nodes 的通用 agent 配置）。

**5. 范围与排期（纳入 v1）**

- **CR-003 属于 v1 范围，v1 必须包含 SECRETARY**；不是 v1.1，也不是 v1 后迭代；
- v1 收口顺序调整为：

  ```text
  M6 分布式执行（进行中）
    → M7 SECRETARY（CR-003 实施）
    → Stage 5 v1 发布
  ```

- Stage 4 在 M7 完成前不关闭；Stage 5 的 v1 文档、部署、验收必须包含 secretary；
- 当前 v1 范围以本 CR 更新：之前“当前 v1 不变 / v1.1 实施”的结论作废；
- 需要新增一个“secretary-duty”平台 skill（内容后续写）；
- 实施前需要正式改动：
  - Stage1：角色模型、prompt 分层、role_secretary、`secretary-duty` skill；
  - Stage3：D1 角色/room/site；D2 runtime；D3 工具与权限；D4 schema（boss_memories 移除、meeting participants、site/currentRoom）；D5 审计；D6 测试；D7 评审；
  - Stage4：新增 **M7 SECRETARY** 里程碑（不混入 M6.3–M6.7）；
  - Stage5：v1 文档/部署/验收包含 secretary；
- A–G 结论作为原型/实现输入，不再重新发散。

**6. 验收大纲（实现时用）**

- onboarding 第 06 步必须创建 secretary；完成后出现唯一 secretary、boss room、leader room 三人成员；
- Settings → Secretary 可改 runtime/model/system prompt/skills/状态；
- Leader 列表顶部秘书 tab；进入后是 boss room；Cmd+K 仍是搜索；
- site：boss/leader/niuma/secretary 每个角色显示当前 room；
- leader room、meeting room 里有 secretary；只有 boss @ 触发；
- 会议：leader request → boss 确认 → 自动跳转 → 全员入场 → 多 leader → 结束回 preMeetingSite → 历史可查；
- secretary 可在 boss room/leader room 工作；去别处办事不改 site；
- 无一次性会议总结 LLM；无 DB 记忆；boss 偏好/个人记忆/项目知识目录正确；
- 审计 actor=secretary/delegatedBy=boss；消息标记 secretary。

## 5. 讨论记录

- 2026-12-15：CR-003 建档；A 部分明确“三人直聊”“跟随 boss 实时订阅”“外部派出→离开直到被 @”“需要 position panel”；提出 site 概念；B–G 待逐个讨论。
- 2026-12-15：A 更新——**site 不做独立容器，site = 当前 room；`room_enter` 切换 currentRoomId；一个 agent 同一时间只有一个 current room**。待定：current room 是否决定 delivery、各角色默认 room、boss 不在 room 时的位置、meeting 切换、位置面板范围。
- 2026-12-15：A 再更新——**currentRoom 决定实时投递；其他 room 为 backlog，可不订阅读 backlog / 发言**；明确各角色可处 room 集合（boss/leader/niuma/secretary），UI 需显示 `site: xxx`；每个 agent 必须始终有一个 site。
- 2026-12-15：确认 **UI 展示每个角色的 site 位置**；具体组件/样式/摆放留到原型阶段决定。
- 2026-12-15：A 主体确认——**权限按 room membership；currentRoom 只决定实时投递；leader 默认 leader room 且不自动变；boss 进入不切，发言才强制召回；meeting @ 强制切；boss room 持久；非房间页面保留上一个 site**。
- 2026-12-15：补充——创建会议所有成员自动进 meeting；会议关闭回会议前 site；boss 任何 leader room 消息强制召回 leader；meeting @ 仅 boss/secretary；niuma 默认 office 且必须有 room 才能创建；boss 初始 boss room；打开/cmd+k 不切 site，发消息才切。
- 2026-12-15：**A 关闭**——移除 away/followBoss：secretary site 始终同步 boss；派去别的 room 干活不改变 site，直接用 room_read/room_say；会议关闭只恢复仍在 meeting 的成员；会议 @ 仅 boss/secretary，可强制任何会议成员；niuma 不做额外强制召回。
- 2026-12-15：再次确认 **一个 agent 同一时间只在一个 room；room 只有 kind 区别，meeting room 只是 room kind，不是更高层 site**。
- 2026-12-15：补齐 **acceptance room 仍是 room/site**（boss/leader/secretary 可处），避免与既有验收流程冲突；niuma 不可。
- 2026-12-15：**B 关闭**——secretary 能力与 boss 同级、几乎完全相同，不做额外权限裁剪；删除/裁决/改配置等规则属于 prompt/角色规则，不是 Hub 硬门槛；身份/审计与 boss 区分；Settings 新增 Secretary section（runtime/model/provider/system prompt/skills/状态）。
- 2026-12-15：**C 关闭**——给 leader 起草 prompt/向上汇报规范不做核心设计，放入 `secretary-duty` skill；Settings → Secretary 使用类似 leader 的 skills 列表，默认选中该 skill。
- 2026-12-15：**D 关闭**——leader 只能发起 meeting request，boss 确认后创建并自动拉人；leader 不能直接开/关会议；结束前结论/纪要是 prompt/secretary-duty 的 workflow 期望，Hub 不硬性强制；MVP 的一次性总结 LLM 删除，不再引入；会议关闭后成员仍可查询历史。
- 2026-12-15：**E 关闭**——秘书固定入口放在 Leader 列表最前面；Cmd+K 保持搜索；打开入口不切 site，发消息才切；会议从 leader 房间移出，新增全局会议列表/导航（多 leader 会议）；room 内可 @secretary，只有 boss 触发；site 展示留原型定。
- 2026-12-15：**F 关闭（重新规划）**——长期记忆改为自由目录 + 纯文档：agent 个人 / boss 偏好；secretary 复用 agents/<id> 无独立 secretary 目录；项目需求保留结构化 kb/白板；不用 DB 表；open items/leader briefs 是 secretary 目录下 skill 约定；对话上下文归 runtime session。
- 2026-12-15：**G 关闭 / 设计收敛**——secretary 是 role=secretary 的一等全局单例 agent，**onboarding 第 06 步必须创建**（8 步流程）、Settings 配置、可停启但不能删除；**纳入 v1（不是 v1.1）**；A–G 全部关闭，待批准进入原型/实现。
- 2026-12-15：**boss 纠正范围**——CR-003 要在 v1：v1 收口顺序改为 M6 → M7 SECRETARY → Stage 5；Stage4 在 M7 前不关闭。
- 2026-12-15：**boss 批准**：reopen Stage1–4；完整调整所有需求文档并补充交互要求；重建原型，要求原型代码可直接复制进最终前端（已迁到 Vue 3.5 同栈）。
- 2026-12-15：**交付**：Stage1–4 文档（含新 26/27、两屏、ADR-0012、M7）、产品地图、原型（Vue 3.5 同栈）、验收截图已就绪；等待 boss 验收后进入 M7 实施（历史；M7 已随 Stage 4 于 2026-12-17 验收通过）。
- 2026-12-16：**boss 验收通过**：Stage 1 CR-003 原型无疑问、Stage 2/3 无待拍板项，Stage 1–3 验收关闭。同日启动「Stage 4 重构」：以 Stage 1 原型为前端还原基准，后端 M7 SECRETARY + CR-004 一并重构，旧数据丢弃；M7 实施在 M6 后（归 Stage 4）。
- 2026-12-15：修正访问与路径——boss/ 由 secretary 写、boss+leaders 读；secretary 复用 agents/<id>；白板当前实际 `data/boards/<req>/<page>.md`，项目知识已是 `data/projects/<projectId>/knowledge/`；目标白板归项目下、保持 markdown。
- 2026-12-15：会议创建补充——boss 确认 meeting request 后，前端自动跳转到新 meeting room；其他成员按 site 自动进入。

## 5.1 补充（2026-12-15）：Agent 命名

- **SECRETARY 也有 name（展示名）**，类似 leader；默认 **`Old Humpy`**；`Secretary` / 「秘书」是角色/入口，不是名字。
- name 可在 onboarding 06 与 Settings → Secretary 编辑 / refresh；不改变 `role=secretary` 单例、id、site、token、审计。
- **名称生成器只有一个**：随机「形容词 + 人名」→ slug `adjective-personname`（如 `brave-alice`）→ 展示名 `Brave Alice`；词库见 `internal/platform/names`，原型 `src/lib/agentNames.ts` 镜像同一词库。
- 所有生成 agent 名字的地方都用它：leader 创建、niuma 创建、setup 建议、secretary name refresh；旧 MVP compadre 动物/名词词库不再使用。
- 详见 [Stage1 28-agent-naming.md](../stage1/28-agent-naming.md)。

## 6. 不要做

- 未确认 A–G 前不写角色/会议/房间代码；
- 不把 secretary 当成一个普通 leader 或 niuma；
- 不把“跟随 boss”简化成永久读所有房间；
- 不用“只靠 prompt 记得”解决 A–G 遗漏。
