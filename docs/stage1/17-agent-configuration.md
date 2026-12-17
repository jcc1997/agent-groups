# Agent 配置完整化（v2.1）

- 状态：已实现基线（2026-12-14；DSH 原生 skills，其他 runtime fallback）；**2026-12-15 CR-003 增补 SECRETARY 配置（2026-12-16 验收关闭；Stage 4 重构已实现，E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）**
- 范围：secretary / leader / niuma 的 runtime、模型、提示词、skills、工具与权限、继承、审计、生效与验证
- 关联：[`screens/leader-config.md`](screens/leader-config.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`screens/team.md`](screens/team.md)、[`screens/settings.md`](screens/settings.md)、[`screens/secretary.md`](screens/secretary.md)、[`22-skills-and-prompt-requirements.md`](22-skills-and-prompt-requirements.md)、[`26-secretary-role.md`](26-secretary-role.md)

## 1. 目标模型

agent 行为由 4 层提示词 + 固定硬规则组成：

| 层 | 内容 | 谁可改 |
|---|---|---|
| 1. 平台介绍 | Agent Groups 是什么与平台边界：Hub 提供 room / 知识 / 记忆 / 工具等协作基础设施；how-to 在 skills / system prompt / AGENTS.md | 产品内置，不可改 |
| 2. 角色通用职责 | `role_leader` / `role_niuma` / `role_secretary` 各自的通用职责与边界 | 全局设置中可编辑 |
| 3. Agent 专属 prompt | 该 agent 的偏好、汇报方式、额外职责 | leader / secretary 由 boss；niuma 由 leader 创建时填写 |
| 4. Skills | 共享仓库中该 agent 已选且启用的条目 | boss / leader 按仓库规则 |
| 固定硬规则 | room_say / no_reply / 审批 / 卡片消息 / 身份与审计等 | 代码固定，不可改 |

### 1.1 删除角色模板层

- 不再有 leader / niuma / secretary 的 `roleTemplate` 角色模板层；
- 不再有 `general/dev/qa` 角色模板选择；
- 开发 / QA 等分工写进 niuma 的“专属 prompt”，由 leader 创建时表达；
- 旧 agent 的 `roleTemplate` 字段保留兼容读取，但不参与提示词组合；新 UI 不再写入。

### 1.2 平台介绍

- 产品固定文案，随产品版本更新；
- 不进入 config.toml，不允许用户覆盖；
- 只解释平台是什么、提供哪些能力与边界；**不规定如何组队、分工或汇报**（这些由 skills / system prompt / AGENTS.md 表达）；
- 角色与具体职责放在角色通用职责 / 专属 prompt / skills，不在平台介绍展开，也不承载具体 agent 偏好；
- 安全 / 回复硬规则单独固定，不与平台介绍混合；

### 1.3 角色通用职责

- 三份全局文案：`role_leader`、`role_niuma`、`role_secretary`；
- 空值回退内置默认文案；
- 只写“通用职责与边界”，不写具体项目 / 个人偏好；
- 修改后下一次 agent start 生效；
- `role_secretary`：boss 的幕僚长、只对接 leader、代表 boss 且不伪造 boss、会议与记录职责、能力与规则边界（见 26 §1–§3）。

### 1.4 Agent 专属 prompt

- **leader**：创建 / setup 预填默认提示，可编辑；Leader 配置里的 placeholder 给汇报方式 / 边界示例；
- **niuma**：UI 与 `worker_spawn` schema 必须填写该 niuma 的专属 prompt（可提供模板），创建后可编辑；旧 HTTP caller 缺省时平台给安全默认；
- **secretary**：`Settings → Secretary` 的 **system prompt**（专属 prompt），引导第 06 步预填默认值，可先默认、详细配置去 Settings；
- 专属 prompt 不能覆盖固定硬规则和安全边界；
- 修改后下一次对话 / start 生效；niuma 的变更走 Stop→Start 热更。

## 2. 提示词组合顺序

```
平台介绍
→ 角色通用职责（leader / niuma / secretary）
→ Agent 专属 prompt
→ Skills（原生发现或 fallback 文本）
→ 固定硬规则
```

规则：

- 顺序固定，后者不能覆盖前者安全边界；
- SECRETARY 的顺序：平台介绍 → `role_secretary` → SECRETARY system prompt → 已选 skills（默认含 `secretary-duty`）→ 固定硬规则；
- 项目说明 / 需求说明不注入系统提示词；leader 进入项目时自行查询项目上下文；
- 组合后的提示词可预览，但不展示内部安全细节；
- 提示词变更只影响下一次 start，不改变正在运行的会话。

## 3. Skills

- skills 是**建议和最佳实践**，不是硬规则；
- 平台有**一个统一的 skill 仓库**；leader 之间独立的是“已选 skills”，不是仓库；
- boss 可管理所有条目；leader 只能管理自己创建的条目；
- 每个 skill 至少包含：slug、展示名、描述、Markdown 正文、创建者、更新时间、启用状态、默认选中；
- 删除后 agent 下次启动时自然缺失，不阻断；
- leader 的已选 skills 由 boss 配置；niuma 的已选 skills 由 leader 创建时选择、之后可改；
- **SECRETARY 的已选 skills 由 boss 在 Settings → Secretary 配置**：与 leader 相同的 skill 配置列表，**默认选中 `secretary-duty`**；boss 可像 leader 一样增删调整；
- leader 与 niuma 的 skills 无继承关系；secretary 不从 leader 继承；
- 不做推荐组合；角色模板已删除，不再按角色模板预选。

### 3.1 平台 skill：`secretary-duty`

- 新增的平台 skill（内容后续编写）；引导第 06 步与 Settings → Secretary 默认选中；
- 承载 secretary 的工作方法（workflow，不是 Hub 硬规则）：
  - 把 boss 指令起草成给 leader 的可执行 prompt；
  - leader 向上汇报的结构 / 语气 / 必填信息；与 boss 汇报的规范；
  - 会议控场、议程、纪要（decisions / owners / next steps / unresolved）、未决项跟进；
  - open items / leader briefs 在 secretary 个人目录的组织约定；
  - boss 偏好记忆（`knowledge/boss/`）的写入约定；
  - 高风险动作先确认、删除 leader 只在明确指令时等协作规范。
- boss 可停用 / 替换或增删其他 skills（在 SECRETARY 的 skills 列表里）；
- 规则不写死在 Hub 权限 / 核心逻辑里。

### 3.2 注入方式（hybrid）

- **原生优先**：runtime 有原生 skill 发现能力时，把已选且启用的 skill 物化到该 runtime 的 skill 目录，由 runtime 自己发现；
  - DSH：`<dshHome>/skills/<slug>/SKILL.md`，由 `skill-filesystem` 发现；
- **fallback**：runtime 无原生能力时，才把 skill 标题 + 正文折进提示词；
- 同一 agent 同一轮只能使用一种模式，禁止重复注入；
- 原生能力必须按 runtime 实测后启用；当前确认 DSH，Claude / Codex / Pi 待验证；
- skills 变更：leader / secretary 下一次 start 生效；niuma 的变更 Stop→Start 热更；运行中不重新注入。

## 4. 工具与权限

| 权限 | secretary | leader 默认 | niuma 默认 | 说明 |
|---|---|---|---|---|
| 能力面 | 与 boss 同级、几乎完全相同 | 管理自己的 leader 职责 | 被分配任务 | secretary 不额外做 per-tool 裁剪 |
| 创建 niuma | — | 开（受 max_niuma 限制） | — | secretary 没有自己的 niuma |
| 工作区操作 | 沿用通用 agent 配置 | 开 | 开 | git / worktree |
| 网络访问 | 沿用通用 agent 配置 | 开 | 视配置 | web 检索 |
| 危险操作审批 | 同 boss 管理面 | 开 | 开 | 越界 / 删除 / 写工作区外 |
| 最大下属数 | — | 5 | — | 1–20 |

- **SECRETARY 不做额外的 per-tool 硬权限裁剪**：不额外设“只有 boss 能调用”的门槛，也不额外限制 secretary；
- 规则面（删除 leader 只在明确指令时、会议纪要、关会须 boss 指令、汇报规范等）由 prompt / `secretary-duty` / hard rules 承担，不由 Hub 权限系统拦截；
- 身份 / 安全 / 数据完整性仍是硬约束：secretary 用自己的身份、不冒用 boss、审计 actor=secretary / delegatedBy=boss、消息 authorKind=secretary；
- 平台安全边界高于 agent 配置；关闭审批不能绕过平台危险操作拦截；
- 越界操作产生审批卡给 boss；审批卡留在 Leader 房间时间线，secretary 可代表 boss 处理；
- 权限只影响该 agent；变更写审计，下一次对话生效。

## 5. runtime / 模型

- runtime：DSH / Codex / Claude Code / Pi；
- 平台只检测安装和版本，不管理登录；
- 模型列表来自 runtime 能力；不可用时回退到 runtime 默认；
- 只选模型 + 思考深度（具体以 runtime 支持为准）；
- 不暴露 temperature / top_p；
- runtime 不可用：agent 不启动，Leader 页 / 设置显示“等待 runtime”，不自动降级；
- SECRETARY：创建时在 06 选 runtime / model；之后在 Settings → Secretary 修改；
  - 修改 model / provider / system prompt / skills：下一次运行生效；
  - 切换 runtime：重启，旧 session 不能跨 runtime resume，界面提示会开启新 session；
  - 执行节点：沿用 v1 分布式执行（Node 选择，默认本地 / 自动）。

## 6. niuma 配置

- niuma 继承 leader 的 runtime / 模型 / 权限默认；skills 不继承；
- niuma 的专属 prompt 由 leader 创建时填写；创建后 leader 可编辑；
- niuma 的 skills 由 leader 创建时从统一仓库选择，之后可改；
- 可覆盖：名字、runtime、模型、专属 prompt、默认项目、当前任务；leader/niuma 名字由统一生成器生成（形容词 + 人名，见 [28](28-agent-naming.md)）；secretary 名字默认 `Old Humpy`；
- 不可覆盖：平台安全边界、leader 的 max_niuma 限制；
- niuma 状态：idle / busy / stalled / sleeping / waking / offline / stopped / error；
- leader 可创建 / 配置 / 启停 / 归档 niuma；归档前任务需转交 / 取消；
- **必须先有 office room 才能创建 niuma**；niuma 默认 site = office room；
- boss 可查看 niuma 列表，默认不直接编辑。

## 7. 继承与冲突

- 优先级：Agent 专属 prompt > 角色通用职责 > 平台介绍；
- niuma 的 runtime / model / 权限：niuma 配置 > leader 配置 > 平台默认；
- **SECRETARY 不继承 leader / niuma 的 prompt、skills、runtime**：全部在 Settings → Secretary 独立配置（全局角色职责 `role_secretary` 除外，与所有角色一样从全局读）；
- 同一字段只取最高优先级，不做深合并；
- skills 不做继承 / 集合合并：leader / niuma / secretary 各自独立配置；
- 冲突不静默：UI 显示“继承自 leader”或“已覆盖”。

## 8. 审计与版本

- 审计 = 配置变更记录：who、when、changed fields、before / after；
- 审计不是监控用户行为，只记录配置修改；
- secretary 的写操作审计：`actor=secretary`、`delegatedBy=boss`、目标、动作、结果、来源 room / message；高风险操作保留 boss 原始指令文本 / 消息引用；
- 只保留最近 N 个版本（建议 20），可查看 / 回滚；
- 回滚只影响下一次对话 / start；
- 配置变更不影响历史消息；
- 审计只读；boss 可看 leader 配置，leader 可看 niuma 配置；SECRETARY 配置只有 boss 可改（一处）。

## 9. 生效与验证

- 保存后提示“下一次对话 / start 生效”；
- 正在运行的会话不重启；需要立即生效时提供“重启 agent”（secretary 在 Settings → Secretary 可重启）；
- niuma 的 skills / prompt 由 leader 修改后 Stop→Start 热更；
- SECRETARY 重置会话：开启新 session，不清个人 / 项目知识；切换 runtime 会重启并开新 session；
- 配置预览展示 4 层结构，不展示内部安全细节；
- 验证：创建测试对话 / 让 agent 复述当前配置，不执行真实危险操作；
- 保存失败保留编辑，不静默丢失。

## 10. UI 对应

- 创建 leader：名字、runtime、模型、专属 prompt、默认项目、max_niuma、语言、权限、头像色、默认选中的 skills；
- Leader 配置：基础 / 提示词 / Skills / 工具与权限 / 团队；
  - 基础不再有“角色模板”；
  - 提示词展示平台介绍（只读）、leader 通用职责（全局链接）、专属 prompt（可编辑）；
- 团队：创建 / 配置 niuma 时填写专属 prompt、选择 skills；不再有角色模板；
- **Settings → Secretary**：
  - runtime / model / provider / system prompt / skills（默认含 `secretary-duty`）/ 状态与启停 / 重启 / 重置会话 / site / 执行节点；
  - 唯一实例，无新建 / 删除；旧实例未创建时给一次性创建入口（走同一流程）；
- 引导第 06 步：选 runtime / model、system prompt 默认、skills 默认含 `secretary-duty`；必选不可跳过；
- 设置 → 提示词：平台介绍（只读）、leader 通用职责、niuma 通用职责、**secretary 通用职责（role_secretary）**；
- 设置 → Skills 仓库：列表 / 搜索 / 详情编辑；
- 未保存提示、保存 / 取消、保存后 toast。

## 11. 迁移

- `roleTemplate` 字段不再参与提示词；旧数据保留，不自动拼接到专属 prompt，避免重复注入；
- 旧 `[prompts]` 字段废弃，不自动映射；
- 迁移由技术文档 [`prompt-skill-refactor.md`](../stage4/remediation/prompt-skill-refactor.md) 记录；
- 旧实例无 secretary：不自动创建；在秘书 tab / Settings → Secretary 走一次性创建；创建后补建 boss room、把 secretary 加入既有 leader room；
- 正式数据目录 `~/.agent-groups` 未经 boss 明确确认不得自动迁移 / 重建。

## 12. 待定

1. Claude / Codex / Pi 原生 skill 能力验证；
2. `secretary-duty` 的正文内容与迭代（后续编写）；
3. skill 版本 / 来源、文件导入；
4. 配置模板复制到其他 leader；
5. 审计保留数量和导出格式。
