# SECRETARY（全局秘书 / Boss Chief of Staff）

- 版本：v1.0（2026-12-15，CR-003）
- 状态：产品定义（A–G 已关闭，纳入 v1；已验收关闭，2026-12-16）
- 关联：[27-site-and-rooms.md](27-site-and-rooms.md) · [17-agent-configuration.md](17-agent-configuration.md) · [22-skills-and-prompt-requirements.md](22-skills-and-prompt-requirements.md) · [`screens/secretary.md`](screens/secretary.md) · [`screens/meetings.md`](screens/meetings.md) · [`screens/settings.md`](screens/settings.md) · [`screens/onboarding.md`](screens/onboarding.md)
- 依据：[`../changes/CR-003-secretary-role.md`](../changes/CR-003-secretary-role.md)

## 1. 定位

> **SECRETARY = BOSS 的幕僚长：替 BOSS 管 leader 的沟通、节奏、记录和汇报。**

boss 的 leader 多了以后，不可能逐个盯、逐个记。SECRETARY 是 boss 与所有 leader 之间的全局唯一接口人：

- 替 boss 对接 leader：把 boss 的指令起草成给 leader 的可执行 prompt；规范 leader 向上汇报；
- 与 boss 一同参会：v1 所有会议都有 boss + secretary；负责议程、控场、纪要、未决项；
- 帮 boss 汇总状态、召集会议、下发任务、跟进未决项；
- 接住 boss 的偏好与长期记录，让 boss 不必重复讲同一段背景；
- 是 boss room 的收件箱与交付入口：秘书在这里汇报，boss 在这里交代。

它是**一等 agent**（role = `secretary`），不是 leader，也不是 niuma：

| 是 | 不是 |
|---|---|
| 全局唯一、有独立身份 / runtime / session / 配置的 agent | 普通 leader 行或 niuma |
| boss 的管理代理（能力同级，审计标明 delegatedBy=boss） | boss 本人（不冒用身份） |
| leader 的对接人、会议成员、纪要作者 | leader 的上级；不直接指挥 niuma |
| 会议参加者、可按 boss 指令 close | 验收卡的负责人或默认裁决人 |

## 1.1 能力面 vs workflow 面（重要）

Hub 只提供**能力与底线**，不把“应该怎么做”做成硬闸门：

| 层 | 内容 |
|---|---|
| Hub 能力 | 身份、room membership、site、会议 request/confirm/close、消息 authorKind、审计、知识库文件读写、与 boss 同级的工具面（按 D3 映射，不额外裁剪） |
| workflow 期望 | 删除 leader 仅在 boss 明确指示时执行；高风险动作先向 boss 确认；向上汇报规范；会议结束前应产出；会议控场；不直接指挥 niuma；open items / leader briefs 约定——写在 `secretary-duty` skill / role prompt / hard rules |

- 不新增 per-tool 的“仅 secretary 可用”或“secretary 不可用”硬权限，也不额外设“只有 boss 能调用”的门槛；
- 不新增“须 boss 二次确认”的权限弹窗；是否确认由 secretary 的 prompt 规则和协作语境决定；
- 违反 workflow 是 prompt / 质量问题，不是 API 拒绝；
- **只有**身份、安全、数据完整性是硬约束（见 §3）。

## 2. 核心职责

| 职责 | 说明 |
|---|---|
| 对接 leader | 传达 / 起草 boss 指令；接收 leader 汇报；汇总项目与 leader 状态（leader briefs、open items 为自由文档） |
| 会议 | 列席 v1 所有会议；开场、议程、收束、未决项；产出 decisions / owners / next steps / unresolved；按 boss 指令 close |
| Boss room | 向 boss 汇报、收件；未读与交付以 boss room 为主 |
| 代 boss 处理 | 在 boss 指令范围内处理审批、配置、任务等；所有写操作带 secretary 身份与 delegatedBy=boss 审计 |
| 记忆与知识 | 写 boss 偏好（`knowledge/boss/`）；维护自己的个人目录（open items / leader briefs 等）；把会议纪要写入关联项目知识 |
| 不承担 | 不拍板；不伪造 boss；不直接指挥 niuma；不创建自己的 niuma；不拥有/不代持 leader 的卡片与验收卡；不自行关会；不无明确指令删 leader |

## 3. 身份、能力与权限

- role = `secretary`；全局唯一一个实例；一等 agent：独立 agent identity、runtime、session、配置；
- 不是 leader、不是 niuma；不进 Agents 普通列表；没有自己的 niuma、没有 leader 卡片 / 验收卡；
- 能力面与 boss 同级、几乎完全相同：agent、项目、需求、任务、房间、会议、知识库 / 白板、设置等读写 / 创建 / 删除 / 启停，以 boss 管理面为准；不额外做 per-tool 权限裁剪；
- **读 / 写仍受 room membership 约束**：secretary 能看到 / 发言的是它所在 / 被加入的 room（boss room、全部 leader room、它参加的 meeting room、它作为成员的 acceptance room），不是“boss 能看的全部 room”的全局读取权；读 / 写不改变 site；
- **身份独立**：secretary 使用自己的身份行动，不持有、不冒用 boss token；消息 authorKind = secretary，不能伪装成 boss；
- **命名**：secretary 也使用统一名称生成器（形容词 + 人名，见 [28](28-agent-naming.md)）；
- **审计**：所有写操作 actor = secretary、delegatedBy = boss，记录目标、动作、结果、来源 room / 消息；高风险操作保留 boss 原始指令文本 / 消息引用；room 消息作者显示 `Secretary（代表 boss）`；
- 没有额外审批弹窗 / 硬闸门；规则见 §1.1。

## 4. 生命周期与创建

### 4.1 onboarding 必选步骤（8 步）

| 步骤 | 内容 |
|---|---|
| 01–04 | 品牌欢迎 / 角色 / 房间 / 注意力（介绍） |
| 05 | 接入执行节点 |
| **06** | **创建秘书（必选，不能跳过）** |
| 07 | 创建首个 leader（可选） |
| 08 | 创建首个项目（可选） |

- 06 字段：runtime / model（从已就绪 runtime 中选，预选默认）；system prompt 默认值（可先默认，详细配置去 Settings）；skills 默认含 `secretary-duty`；
- 创建成功显示完成态再继续；失败停在本步并报错，不进入下一步；
- 06 无可用 runtime 时不能继续——回 05 或重新检测；不提供“跳过创建秘书”；
- 介绍页“跳过”只能跳到 05，不能跳过 06；05 可跳过，但 06 仍必须创建；
- 创建秘书时同时：
  1. 建立 boss room（boss + secretary）；
  2. 把 secretary 加入所有已存在的 leader room；
  3. 之后新建的 leader room 自动包含 secretary；
  4. boss 初始 site = boss room（boss 首次进入默认 boss room），secretary 跟随。
- 只在 onboarding 创建一次；**不是后台自动创建**。

### 4.2 已有数据 / 升级实例

- 若已有实例还没有 secretary：在 Leader 列表顶部秘书 tab / Settings → Secretary 提供**一次性创建秘书**入口，走同一创建流程；
- 创建完成后不再出现“新建 / 创建第二个 / 删除 secretary”的入口；
- 正常状态下不能删除 secretary；要清空用“重置会话”。

### 4.3 运行

- 和普通 agent 一样有 running / idle / sleeping（及 stopped / error）生命状态；空闲可休眠；消息、@、会议可唤醒；
- 持久 session；Hub / Node 重启后按 session id resume；
- 可停止、启动、重启（Settings → Secretary）；
- 不能删除；“重置会话”只开新 session，不清个人长期知识 / 项目知识；
- 显式 stopped 不会因收到消息自动启动；
- 不拥有自己的 workspace 代码权限（沿用执行节点 / Nodes 的通用 agent 配置）；
- 审批是 leader 房间里的卡片消息；secretary 可代表 boss 处理，不另建 secretary 卡片。

### 4.4 Settings → Secretary

全局唯一，只配置这一个 secretary；不出现新建 / 多实例。至少包含：

| 配置 | 说明 |
|---|---|
| runtime | 可用 runtime；切换 runtime 会重启并开启新 session（旧 session 不能跨 runtime resume），界面需提示 |
| model | 当前 runtime 可用模型 |
| provider | runtime 需要时填写 |
| system prompt | secretary 专属 prompt（与全局 `role_secretary` 分开） |
| skills | 与 leader 相同的 skill 配置列表，默认选中 `secretary-duty`；boss 可增删调整 |
| 状态 / 启停 | 当前状态；启动、停止、重启 |
| 重置会话 | 开启新 session；不清长期知识文件 |
| site | 当前所在 room（跟随 boss） |
| 执行节点 | 沿用 v1 分布式执行的 Node 选择（默认本地 / 自动） |

- 修改 system prompt / skills / model：下一次运行生效；运行中不重启；
- 切换 runtime：重启，提示新 session；
- 修改配置走正常保存与审计。

## 5. 提示词与 skills

分层（与 17 一致）：

```
平台介绍
→ 角色通用职责（role_secretary；设置 → 提示词 可编辑）
→ SECRETARY 专属 system prompt（Settings → Secretary）
→ 已选 skills（默认含 secretary-duty）
→ 固定硬规则
```

- `role_secretary`：全局角色通用职责；
- SECRETARY 专属 system prompt：这一个秘书的偏好 / 边界；
- `secretary-duty`：平台 skill，默认选中；承载工作方法（见下）；boss 可在 SECRETARY 的 skills 列表像 leader 一样调整；
- 具体 skill 文案后续编写；规则属于 skill 文本，不写死在 Hub 权限 / 核心逻辑里；
- skills 注入沿用 hybrid（原生优先，无原生能力 fallback）；变更下一次 start 生效。

`secretary-duty` 应覆盖：

- 如何把 boss 指令起草成给 leader 的可执行 prompt；
- leader 向上汇报的结构、语气、必填信息；与 boss 汇报的规范；
- 会议控场、议程、纪要（decisions / owners / next steps / unresolved）、未决项跟进；
- open items / leader briefs / 笔记在个人目录中的组织约定；
- boss 偏好记忆的写入约定；
- 高风险动作先确认、删除仅在明确指令时执行等协作规范。

## 6. 房间、site 与会议中的 SECRETARY

详细规则见 [27-site-and-rooms.md](27-site-and-rooms.md)；界面见 [`screens/secretary.md`](screens/secretary.md) 与 [`screens/meetings.md`](screens/meetings.md)。

- **Leader 列表顶部固定秘书 tab**（所有 leader 之前）→ 打开 boss room；有未读标记；不是 leader row，不参与排序，不需要搜索；手机同样在列表顶部；**不用 Cmd+K 作为秘书入口**（Cmd+K 仍是全局搜索）。
- **boss room**：真实、持久 room，成员只有 boss + secretary；历史持久保存；是 secretary 主入口 / boss 的交付收件箱；有未读标记；打开它不改 site，boss 在 boss room 发消息才把 boss site 切到 boss room、secretary 跟随。
- **leader room**（Leader 房间）、**meeting room** 与 **acceptance room** 中 secretary 是正式成员；消息用独立 author 样式（`Secretary` / `代表 boss`）；composer 支持 `@secretary`；**只有 boss 的 @ 触发 secretary**，leader 的 @ 不算召唤；不新增“秘书专用 room tab”。
- **一般情况下不出声**：secretary 一般不出声；boss `@secretary` 或 boss 从全局入口（boss room）明确下令时才发言 / 行动。
- **site**：secretary.currentRoomId 始终同步 boss.currentRoomId；boss site 变化时立即跟随。被派去某个 leader room 办事不改变 site——它通过 `room_read` / `room_say` 远程工作，目标 leader 会被“找”触发强制召回；读 / 发言不改任何人 site。
- **会议**：
  - leader 只能在 Leader 房间里发起 meeting request（列参会人 + 主题 / 议题），不能直接拉起会议；boss 确认后建 meeting room、所有成员自动进入、boss 前端自动跳转；boss 也可让 secretary 发起；
  - v1 所有会议都有 boss + secretary；可多 leader；可选 niuma；
  - 只有 boss 或 secretary（按 boss 指令）可以 close；leader 不能 close；
  - 结束前产出 decisions / owners / next steps / unresolved 是 prompt / skill 期望，**Hub 不强制、不以纪要为 close 前置**；
  - 纪要写入会议 room 消息；关联项目 / 需求时写入对应知识库 markdown；无关联项目只留 room 纪要；白板只在会议关联需求且使用该需求白板时更新；
  - **没有独立的一次性会议总结 LLM 调用**，不重新引入；
  - 会议关闭后成员仍可只读查询历史；需要新会就新建。

## 7. 记忆与知识（三层，全部纯 Markdown）

| 层 | 位置 | 写 | 读 |
|---|---|---|---|
| agent 个人长期知识 | `data/knowledge/agents/<agentId>/` | owner（secretary 用 `agents/<secretaryId>/`） | owner + boss |
| boss 偏好 | `data/knowledge/boss/` | secretary | boss + 所有 leader |
| 项目 / 需求知识 | `data/projects/<projectId>/knowledge/` | 项目成员（沿用项目权限） | 项目成员 |

- **没有** `knowledge/secretary/` 目录：secretary 复用 `agents/<secretaryId>/`；
- open items、leader briefs、笔记都是 secretary 个人目录下的自由文档，由 `secretary-duty` 约定，不建 DB 表、不加固定 schema；
- 不建 `boss_memories` / `open_items` / `leader_briefs` 等表；没有自动 curator；
- 对话上下文 = runtime 原生 session，不自动转成长期记忆；
- 项目知识沿用知识库 / 白板 / 验收；需求白板当前在 `data/boards/<requirementId>/<pageId>.md`，目标归到项目下（`data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`），保持 markdown 页面，不改成 JSON；路径迁移属实现阶段；
- 重置会话不清个人长期知识 / 项目知识文件。

## 8. UI 入口与交互摘要

| 入口 | 行为 |
|---|---|
| Leader 列表顶部「秘书」固定 tab | 位于所有 leader 之前；有未读点；打开 boss room；不参与排序 / 搜索；手机同样在顶部 |
| 全局「会议」导航 | 所有会议（多 leader）的列表；点击进入 meeting room；不再挂在 leader 房间 tab 下 |
| Settings → Secretary | runtime / model / provider / system prompt / skills / 状态与启停 / 重置会话 / site / 执行节点；唯一实例，无新建 / 删除 |
| Leader room / meeting room / acceptance room composer | `@secretary` 可提及；仅 boss 的 @ 生效；发送后 secretary 在该 room 内回复；secretary 消息用独立 author 样式 |
| site 展示 | 桌面顶栏 `site:` pill / 手机 `site` 图标 → 「在场」面板；房间头 `site: <boss site>`；在场面板只列 `Secretary → 全部 leader`（不列 Boss / niuma 行）；每个 agent 都有 site；打开 / 查看 / 搜索不切 site，发消息才切；无 away / 外派 / followBoss 状态 |
| 未读 | boss room 未读点；会议列表 / 房间未读；不新增通知中心 |
| 引导 | 第 06 步创建秘书（必选）；已有实例缺秘书时给一次性创建入口 |

- 所有状态（空 / 载入 / 错误 / 禁用 / 未读 / 已关闭 / 创建中 / 创建失败 / 运行中 / 已停止）与键盘、焦点、移动端细节见 [15-ui-interaction-spec.md](15-ui-interaction-spec.md) §15 与 screens 文档。
- **不做**：额外审批弹窗；“没有纪要不能关会”硬闸门；删除前强制确认弹窗（由 prompt / skill 承担）；away 状态；创建第二个 / 删除 secretary。

## 9. 状态一览

| 状态 | 表现 |
|---|---|
| 尚未创建（旧实例） | 秘书 tab / Settings 显示一次性“创建秘书”入口；创建前不出现空的 boss room |
| 创建中 | 06 步骤 / 弹层提交中，按钮禁用，可重试 |
| 创建失败 | 停在 06，行内错误 + 重试；不进入下一步 |
| running | 正常工作；可被消息 / @ / 会议唤醒 |
| idle / sleeping | 空闲可休眠；消息到达自动唤醒 |
| stopped | 显式停止；不因消息自动启动；可在 Settings 启动 |
| error | 显示原因与重试；不影响 boss 浏览历史 |
| 未读 | 秘书 tab 未读点；boss room 未读；已读后清除 |
| site 跟随 | 始终显示 boss 所在 room；与 boss 不一致视为异常，不展示 away |
| room 内无 secretary | 不出现；旧数据缺秘书时先引导创建 |

## 10. 验收大纲

- onboarding 第 06 步必须创建 secretary；完成后唯一 secretary、boss room、leader room 三人成员；
- Settings → Secretary 可改 runtime / model / system prompt / skills / 状态，可重置会话；
- Leader 列表顶部秘书 tab；进入是 boss room；Cmd+K 仍是搜索；
- site：每个 agent 都有当前 room；在场面板展示 `Secretary → 全部 leader`（不列 Boss / niuma 行）；打开 / 查看不切 site，发消息才切；
- leader room、meeting room（及 acceptance room）有 secretary；room 内只有 boss @ 触发 secretary，leader @ 无效；
- 会议：leader request → boss 确认 → 自动跳转 → 全员入场 → 多 leader → 结束回 preMeetingSite → 历史可查；leader 不能 close；
- secretary 可在 boss room / leader room 工作；去别处办事不改 site；
- 无一次性会议总结 LLM；无 DB 记忆；boss 偏好 / 个人记忆 / 项目知识目录正确；
- 审计 actor=secretary、delegatedBy=boss；消息标记 secretary；
- 无 away / 外派 / followBoss 状态；无“创建第二个 / 删除 secretary”。

## 11. 相关文档

- [27-site-and-rooms.md](27-site-and-rooms.md) — room kinds、site、membership、强制召回、会议出入场
- [16-object-model-and-lifecycle.md](16-object-model-and-lifecycle.md) — 对象模型（agent / room / meeting / 权限）
- [17-agent-configuration.md](17-agent-configuration.md) — 提示词分层、skills、角色通用职责
- [22-skills-and-prompt-requirements.md](22-skills-and-prompt-requirements.md) — `secretary-duty` 与 skills 配置
- [15-ui-interaction-spec.md](15-ui-interaction-spec.md) §15 — 交互汇总（入口 / 快捷键 / 焦点 / 状态 / 移动端）
- [`screens/secretary.md`](screens/secretary.md)、[`screens/meetings.md`](screens/meetings.md)、[`screens/meeting-room.md`](screens/meeting-room.md)、[`screens/settings.md`](screens/settings.md)、[`screens/onboarding.md`](screens/onboarding.md)
