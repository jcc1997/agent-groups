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

### Office 房间与 Handback 投递（2026-12-18，`req_20261218T113304_f38e3aaa`）

- 每个 leader 的 office 房间就是该 leader 的共享团队房间：成员仅该 leader 与其 niuma；boss / secretary 不是 office 成员。
- niuma 在 office 中发出的消息（包括 `mentions=[]` 的 Handback）必须投递给该 office 的 leader 并唤醒其空闲 runtime；即使 leader 当前 site 在 Leader 房间 / 会议等其他房间，也不改变 leader 的 site、不新增成员、不通知无关成员或其他房间。
- 若 leader 已在该 office，同一消息仍只投递一次；niuma 连发多条消息沿用现有合批、去重、per-agent `seq`、ACK、重试与重连重放语义（同一合批窗口内按房间形成投递行，不按原始消息逐条唤醒）。
- 合批窗口尚未 flush 时 leader 切换 site（如 `room_enter`、boss 在 Leader 房间发消息强制召回）也不丢消息：仅丢弃旧 site 房间的未投递消息以及该批次的 `system`/notice 标记（沿用旧 `dropAgent` 语义；pending notices 仍由投递刷新时从 DB 重新加载），已排队的 niuma office 消息保留并与目标房间 backlog 合并去重/保持顺序，不重复投递、不撤销新 site。
- 该保证按结构判定（office 房间 + niuma 成员作者 + 该 office 的 leader 成员接收者），不依赖 `@mention` 或文本前缀；非 office 房间、非 niuma 作者不适用。

**项目类权限（2026-12-18）**：`project_*`、`requirement_*`、`task_*`（含白板与项目知识）可由 **leader 和 secretary** 使用；secretary 是 boss 级 project actor（D3 §13.5），不受“仅自己的需求/团队”限制——`task_assign` 可指派任意 niuma；`requirement_create` 可传 `ownerAgentId` 指定负责 leader，省略时需求暂没有 leader owner，任意 leader 可接手验收。`acceptance_submit` 仍仅 leader（secretary 不创建验收，可 `room_say kind=decision` 代 boss 裁决，由负责 leader 提交）；`worker_*`、`meeting_request` 也仍仅 leader（secretary 走 boss 级 `agent_*`/`meeting_create`）。niuma 范围不变。

**in-flight 归属保护例外（2026-12-18）**：当需求属于其他 active leader 且处于 in-flight（有 `in_progress` 任务或 owner 运行中）时，secretary 虽是 boss 级 project actor，也作为非 Boss 操作者被 in-flight guard 拒绝——例外仅覆盖 `requirement_owner`、`requirement_update`、`task_create`、`task_update`、`task_status`、`task_assign`、`task_note` 这 7 个 MCP 工具；只有 owner 本人（及其授权 niuma 处理自己的任务）或 Boss 通过 `POST /api/v1/requirements/{id}/owner`（必填 reason/scope，写审计，不发放绕过 token）可变更/覆盖。白板写入不在该 guard 范围（仍按既有 board 权限与 `board.*` 审计）；无主、旧 owner（`left`/`archived`）与非 in-flight 需求仍按既有 secretary project access。详见 [engineering/requirement-ownership.md](engineering/requirement-ownership.md)。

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
- **Frame v0** 是内部评测方法（Eval Frame），不进入 agent prompt；它与术语 **Frame**（leader 定框产物）不同名。M10 首轮 SubQ slim pilot 已收尾，裁决 `inconclusive`；boss 已决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法，后续以真实使用反馈为准。内部评测归档已移出工作树（见 [history.md](history.md)）；后续以真实使用反馈为准。

## 7. 相关文档

- [glossary.md](glossary.md)：Frame / Brief / Swarm / Handback / Rollup / Playbook 的完整定义
- [architecture.md](architecture.md)：room、knowledge、task/acceptance 与 MCP 工具
- [guide/boss-usage.md](guide/boss-usage.md)：在 UI 里配置人格/技能与使用团队
- [history.md](history.md)：已移出工作树的阶段记录与评测归档；当前值以本文为准
