# 协作指引：角色层、Skills 与术语

Agent Groups 把“能力”放在 Hub，把“怎么协作”放在可编辑的指引里。当前实现以 **PromptVersion `prompt-v6`** 为准。

## 1. 固定 L0 → 可编辑 Persona → Skills → hardRules

组装顺序（`internal/domain/agents`）：

1. **PlatformIntro**（平台介绍，固定）
2. **CollaborationWorkflow**（协作流程，固定；含 `Terms we use` 术语表）
3. **Persona**（可编辑人格：leader 模板 / secretary / niuma prompt）
4. **Skills**（prompt 模式折入；DSH native skill 不折入 prompt）
5. **hardRules**（工具/安全边界，固定）

旧的 `RoleCommon`、`[prompts].role_*` 全局覆盖已移除：旧 config 的 role 字段仍可解析但会被忽略并告警；Settings 不再展示这些输入。`prompt-preview` 返回 5 层，便于查看实际拼装。

## 2. 角色

| 角色 | 定位 | 要点 |
|---|---|---|
| **Boss** | 人，定方向、做最终决定 | 审批、验收、裁决；在 UI 或房间中参与 |
| **Secretary** | 全局唯一；**低自主助理 / 文书** | 按 boss 指示传话、做会议纪要、归档知识；不自行决策/定方向/指挥 niuma/冒充 boss；用 `secretary-default` 人格 |
| **Leader** | 项目结果负责人 | Frame → 考虑 Swarm → Brief → 收 Handback 并 review → 向 boss Rollup；带 niuma 团队（默认 max 5）；默认人格 `leader-design-veteran` |
| **Niuma** | 执行者 | 只接受 leader 的 Brief；在约定范围执行，交 Handback（结果/证据/未决）；**不继承 leader 人格或 skills**；空人格回退 `niuma-default` |

**项目类权限（2026-12-18）**：`project_*`、`requirement_*`、`task_*`（含白板与项目知识）可由 **leader 和 secretary** 使用；secretary 是 boss 级 project actor（D3 §13.5），不受“仅自己的需求/团队”限制——`task_assign` 可指派任意 niuma；`requirement_create` 可传 `ownerAgentId` 指定负责 leader，省略时需求暂没有 leader owner，任意 leader 可接手验收。`acceptance_submit` 仍仅 leader（secretary 不创建验收，可 `room_say kind=decision` 代 boss 裁决，由负责 leader 提交）；`worker_*`、`meeting_request` 也仍仅 leader（secretary 走 boss 级 `agent_*`/`meeting_create`）。niuma 范围不变。

固定 L0 的协作词汇（[glossary.md](glossary.md)）：**Frame / Brief / Swarm / Handback / Rollup / Playbook**。其中 `Swarm` 是 leader 的并行打法（不是平台工具/对象），`Rollup` 是持续汇报，`Handback` 是 niuma 交付回复（替代旧称 Report）。术语表固定嵌入 L0，不是 skill。

### prompt-v6（当前）

在 prompt-v5 术语表之上追加两条 leader 协作规范：

- **Brief 后信任 niuma**：给出 Brief 后让 niuma 自己负责，不反复 check-in、不替它重做；等 **Handback**，再对着 Brief 和证据 review。
- **跨模型家族校验/审查**：结果需要 review 或验证时，尽量用与作者**不同模型家族**的模型（独立性比模型大小/价格重要；不要求 free/小）；没有别的家族可用时如实说明，并依赖独立证据。

## 3. Persona 模板（5 内置）

- leader：`leader-design-veteran`（默认）、`leader-eng-pragmatic`、`leader-product-delivery`
- secretary：`secretary-default`
- niuma：`niuma-default`
- 内置模板只读；boss 可新建/编辑/删除自定义模板；创建 leader 时可选模板并 **copy-on-create**（存 `personaTemplateId` 作为来源，不随模板更新联动；已有 prompt 保留副本）。
- `"none"` 是无人物基线（仅 API/评测使用；默认创建仍用内置默认模板）。
- UI：`/leaders` 创建/模板选择与另存、`/leaders/:id/config`（提示词/人格 + Prompt Preview）、`/settings/prompts`（固定层预览）、`/settings/secretary`（Secretary 人格）。人格修改在下次对话/启动生效（当前无自动热更）。

## 4. Skills（当前 7 内置 / leader 默认 6）

内置 **7**（按 UI 顺序）：
`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`project-playbook`、`review-practice`。

- **leader 默认 6**：除 `review-practice` 外的全部（`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`project-playbook`）。
- **secretary 默认仅 `managing-up`**；**niuma 无默认**（由 leader 选）。
- **已退役 6**：`boss-alignment`、`team-roles`、`secretary-duty`、`git-workflow`、`requirement-design`、旧别名 `boss-communication`（fresh/旧库 platform 行清理；用户自建保留；旧库 schema≥9 补种 `managing-up`/`task-framing`/`project-playbook`）。
- `task-framing`（接任务先定框）包含原 `requirement-design` 的正式需求规则；`managing-up` 原名 `boss-communication`。

主要内置内容：
- `managing-up`（与 boss 沟通）：先读 `knowledge/boss/` 了解 boss 的知识画像/偏好，再把内部细节翻译成 boss 能懂的话。
- `task-framing`：接任务先定框（outcome / done / in-out / constraints / unknowns）；正式需求时把框写进 goal、constraints、单一 acceptance，task 可独立验证，依赖用 `depends_on`，只能通过验收关闭。
- `project-playbook`：引导团队从真实工作里长出、试用并迭代项目自己的 playbook（how this project runs），不预置流程。
- `review-practice`、`team-delivery`、`task-execution`、`platform-model`：执行/协作/评审/平台用法的基础做法。

**权限**：boss 可覆盖一切；**secretary 可改/删 platform 固定项之外的一切**（leader/secretary/boss 自建项）；**leader 可改/删 leader-created**；niuma 不可读写 skill 仓库；`defaultSelected` 仅 boss 可改；`skill_list/get` 对 leader/secretary 可读 enabled 项。UI：`/settings/skills` 与 Leader 配置页 Skills 分区。

## 5. Boss memory（`knowledge/boss/`）

- 旧 `boss_memories` 表与 memory 工具已删除；boss 的长期偏好/知识放自由文档 `knowledge/boss/`。
- **leader + secretary 可读 / 写 / 删**；niuma 不可；boss 可读。
- `managing-up` 指导 agent 先读 boss 知识再写 boss 会看的内容；新增长期信息用带日期 append，避免把内部术语/过程日志直接抛给 boss。

## 6. Playbook、术语与评测

- **Playbook** = 这个项目怎么运转（workflow）：从想法到完成/验收的路径、阶段、分工、交接与决策、检查、工具与质量线；由 `project-playbook` skill 引导团队从真实工作生长、试用、写进项目知识/skills 并修订。
- 术语定义与关系见 [glossary.md](glossary.md)（`Terms we use`，prompt-v6 固定 L0；术语未变）。
- **Frame v0** 是内部评测方法（Eval Frame），不进入 agent prompt；它与术语 **Frame**（leader 定框产物）不同名。M10 首轮 SubQ slim pilot 已收尾，裁决 `inconclusive`；boss 已决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法，后续以真实使用反馈为准。内部证据见 [stage5/](stage5/README.md)（报告：[evals/frame-v0-pilot-subq/report.md](stage5/evals/frame-v0-pilot-subq/report.md)）。

## 7. 相关文档

- [glossary.md](glossary.md)：Frame / Brief / Swarm / Handback / Rollup / Playbook 的完整定义
- [architecture.md](architecture.md)：room、knowledge、task/acceptance 与 MCP 工具
- [guide/boss-usage.md](guide/boss-usage.md)：在 UI 里配置人格/技能与使用团队
- [stage5/m9-review.md](stage5/m9-review.md)：M9 审阅结论与快照（内部历史；当前值以本文为准）
