# Agent 配置完整化（v2.0）

- 状态：已实现（2026-12-14；DSH 原生 skills，其他 runtime fallback）
- 范围：leader / niuma 的 runtime、模型、提示词、skills、工具与权限、继承、审计、生效与验证
- 关联：[`screens/leader-config.md`](screens/leader-config.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`screens/team.md`](screens/team.md)、[`22-skills-and-prompt-requirements.md`](22-skills-and-prompt-requirements.md)

## 1. 目标模型

agent 行为由 4 层提示词 + 固定硬规则组成：

| 层 | 内容 | 谁可改 |
|---|---|---|
| 1. 平台介绍 | Agent Groups 是什么、boss/leader/niuma、房间/需求/任务模型、平台边界 | 产品内置，不可改 |
| 2. 角色通用职责 | leader / niuma 各自的通用职责与边界 | 全局设置中可编辑 |
| 3. Agent 专属 prompt | 该 agent 的偏好、汇报方式、额外职责 | leader 由 boss；niuma 由 leader 创建时填写 |
| 4. Skills | 共享仓库中该 agent 已选且启用的条目 | boss/leader 按仓库规则 |
| 固定硬规则 | room_say / no_reply / 审批 / 一次一个 boss 待办等 | 代码固定，不可改 |

### 1.1 删除角色模板层

- 不再有 leader/niuma 的 `roleTemplate` 提示词层；
- 不再有 `general/dev/qa` 角色模板选择；
- 开发/QA 等分工写进 niuma 的“专属 prompt”，由 leader 创建时表达；
- 旧 agent 的 `roleTemplate` 字段保留兼容读取，但不参与提示词组合；新 UI 不再写入。

### 1.2 平台介绍

- 产品固定文案，随产品版本更新；
- 不进入 config.toml，不允许用户覆盖；
- 内容只解释平台概念和边界，不承载具体 agent 偏好；
- 安全/回复硬规则单独固定，不与平台介绍混合。

### 1.3 角色通用职责

- 两份全局文案：`role_leader`、`role_niuma`；
- 空值回退内置默认文案；
- 只写“通用职责与边界”，不写具体项目/个人偏好；
- 修改后下一次 agent start 生效。

### 1.4 Agent 专属 prompt

- leader：创建/setup 预填默认提示，可编辑；Leader 配置里的 placeholder 给汇报方式/边界示例；
- niuma：UI 与 `worker_spawn` schema 必须填写该 niuma 的专属 prompt（可提供模板），创建后可编辑；旧 HTTP caller 缺省时平台给安全默认；
- 专属 prompt 不能覆盖固定硬规则和安全边界；
- 修改后下一次对话/start 生效；niuma 的变更走 Stop→Start 热更。

## 2. 提示词组合顺序

```
平台介绍
→ 角色通用职责（leader / niuma）
→ Agent 专属 prompt
→ Skills（原生发现或 fallback 文本）
→ 固定硬规则
```

规则：

- 顺序固定，后者不能覆盖前者安全边界；
- 项目说明/需求说明不注入系统提示词；leader 进入项目时自行查询项目上下文；
- 组合后的提示词可预览，但不展示内部安全细节；
- 提示词变更只影响下一次 start，不改变正在运行的会话。

## 3. Skills

- skills 是**建议和最佳实践**，不是硬规则；
- 平台有**一个统一的 skill 仓库**；leader 之间独立的是“已选 skills”，不是仓库；
- boss 可管理所有条目；leader 只能管理自己创建的条目；
- 每个 skill 至少包含：slug、展示名、描述、Markdown 正文、创建者、更新时间、启用状态、默认选中；
- 删除后 agent 下次启动时自然缺失，不阻断；
- leader 的已选 skills 由 boss 配置；niuma 的已选 skills 由 leader 创建时选择、之后可改；
- leader 与 niuma 的 skills 无继承关系；
- 不做推荐组合；角色模板已删除，不再按角色模板预选。

### 3.1 注入方式（hybrid）

- **原生优先**：runtime 有原生 skill 发现能力时，把已选且启用的 skill 物化到该 runtime 的 skill 目录，由 runtime 自己发现；
  - DSH：`<dshHome>/skills/<slug>/SKILL.md`，由 `skill-filesystem` 发现；
- **fallback**：runtime 无原生能力时，才把 skill 标题+正文折进提示词；
- 同一 agent 同一轮只能使用一种模式，禁止重复注入；
- 原生能力必须按 runtime 实测后启用；当前确认 DSH，Claude/Codex/Pi 待验证；
- skills 变更：leader 下一次 start 生效；niuma 的变更 Stop→Start 热更；运行中不重新注入。

## 4. 工具与权限

| 权限 | leader 默认 | niuma 默认 | 说明 |
|---|---|---|---|
| 创建 niuma | 开 | — | 受 max_niuma 限制 |
| 工作区操作 | 开 | 开 | git / worktree |
| 容器操作 | 开 | 开 | 镜像 / exec |
| 网络访问 | 开 | 视配置 | web 检索 |
| 危险操作审批 | 开 | 开 | 越界/删除/写工作区外 |
| 最大下属数 | 5 | — | 1–20 |

- 平台安全边界高于 agent 配置；关闭审批不能绕过平台危险操作拦截；
- 越界操作产生审批卡给 boss；
- 权限只影响该 agent；变更写审计，下一次对话生效。

## 5. runtime / 模型

- runtime：DSH / Codex / Claude Code / Pi；
- 平台只检测安装和版本，不管理登录；
- 模型列表来自 runtime 能力；不可用时回退到 runtime 默认；
- 只选模型 + 思考深度（具体以 runtime 支持为准）；
- 不暴露 temperature/top_p；
- runtime 不可用：agent 不启动，Leader 页显示“等待 runtime”，不自动降级。

## 6. niuma 配置

- niuma 继承 leader 的 runtime/模型/权限默认；skills 不继承；
- niuma 的专属 prompt 由 leader 创建时填写；创建后 leader 可编辑；
- niuma 的 skills 由 leader 创建时从统一仓库选择，之后可改；
- 可覆盖：名字、runtime、模型、专属 prompt、默认项目、当前任务；
- 不可覆盖：平台安全边界、leader 的 max_niuma 限制；
- niuma 状态：idle / busy / stalled / stopped / error；
- leader 可创建/配置/启停/归档 niuma；归档前任务需转交/取消；
- boss 可查看 niuma 列表，默认不直接编辑。

## 7. 继承与冲突

- 优先级：Agent 专属 prompt > 角色通用职责 > 平台介绍；
- niuma 的 runtime/model/权限：niuma 配置 > leader 配置 > 平台默认；
- 同一字段只取最高优先级，不做深合并；
- skills 不做继承/集合合并：leader 与 niuma 各自独立配置；
- 冲突不静默：UI 显示“继承自 leader”或“已覆盖”。

## 8. 审计与版本

- 审计 = 配置变更记录：who、when、changed fields、before/after；
- 审计不是监控用户行为，只记录配置修改；
- 只保留最近 N 个版本（建议 20），可查看/回滚；
- 回滚只影响下一次对话/start；
- 配置变更不影响历史消息；
- 审计只读；boss 可看 leader 配置，leader 可看 niuma 配置。

## 9. 生效与验证

- 保存后提示“下一次对话/start 生效”；
- 正在运行的会话不重启；需要立即生效时提供“重启 agent”；
- niuma 的 skills/prompt 由 leader 修改后 Stop→Start 热更；
- 配置预览展示 4 层结构，不展示内部安全细节；
- 验证：创建测试对话/让 leader 复述当前配置，不执行真实危险操作；
- 保存失败保留编辑，不静默丢失。

## 10. UI 对应

- 创建 leader：名字、runtime、模型、专属 prompt、默认项目、max_niuma、语言、权限、头像色、默认选中的 skills；
- Leader 配置：基础 / 提示词 / Skills / 工具与权限 / 团队；
  - 基础不再有“角色模板”；
  - 提示词展示平台介绍（只读）、leader 通用职责（全局链接）、专属 prompt（可编辑）；
- 团队：创建/配置 niuma 时填写专属 prompt、选择 skills；不再有角色模板；
- 设置 → 提示词：平台介绍（只读）、leader 通用职责、niuma 通用职责；
- 设置 → Skills 仓库：列表/搜索/详情编辑；
- 未保存提示、保存/取消、保存后 toast。

## 11. 迁移

- `roleTemplate` 字段不再参与提示词；旧数据保留，不自动拼接到专属 prompt，避免重复注入；
- 旧 `[prompts]` 字段废弃，不自动映射；
- 迁移由技术文档 [`prompt-skill-refactor.md`](../stage4/remediation/prompt-skill-refactor.md) 记录；
- 正式数据目录 `~/.agent-groups` 未经 boss 明确确认不得自动迁移/重建。

## 12. 待定

1. Claude/Codex/Pi 原生 skill 能力验证；
2. skill 版本/来源、文件导入；
3. 配置模板复制到其他 leader；
4. 审计保留数量和导出格式。
