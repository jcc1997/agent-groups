# 角色手册：CoS / Leader / Niuma（as-built）

2026-12-30 · issue #76（`iss_20261230T033356_d845c4d7`）· 以仓库与源码现状为准（`prompt-v10`）。

本页是三个 Agent 角色的**一页式权威手册**：每个角色负责什么、system prompt 怎么拼、默认挂哪些 skill、能用哪些工具、停下前检查什么。分层与权限的完整规则见 [collaboration.md](../../collaboration.md) §1–§4，工具实现见 [architecture.md](../../architecture.md)。

源文件：`internal/domain/agents/prompts/*.md`、`internal/domain/agents/skills/*.md`、`internal/domain/agents/personas/*.md` + `manifest.json`、`internal/domain/agents/config.go` 的 `DefaultCoSSkillIDs` / `DefaultLeaderSkillIDs` / `DefaultNiumaSkillIDs`。改这些固定层文字或默认 skill 时，在同一个 PR 里同步本页。

## 0. 三个角色共用的 prompt 分层（5 层，固定顺序）

`internal/domain/agents/prompt_layers.go` 的 `ComposePrompt` / `FinalInstructionsFor` 按这个顺序拼最终指令，`PromptVersion = "prompt-v10"`：

| # | 层 | 内容 | 源文件 | 能否改 |
|---|---|---|---|---|
| 1 | CommonPrompt | 共同提示词：协作约定、工具一览、六个词、请求与裁决卡片 | `internal/domain/agents/prompts/common.md` | 固定（不能删/覆盖） |
| 2 | RolePrompt | 角色提示词：按 `agent.Role` 注入的职责与停止前检查 | `prompts/cos.md` / `leader.md` / `niuma.md` | 固定 |
| 3 | Persona | 人格风格（只写说话/做事风格，不写职责） | `personas/*.md` + `manifest.json`；创建时 copy-on-create | 可编辑；空则回退角色默认 |
| 4 | Skills | 选中的共享 skill：`prompt` 模式把正文折入最终提示词；`native` 模式（DSH 等）由 runtime materialize 成 skill 文件，不折入 prompt | `internal/domain/agents/skills/*.md` | 按选择与权限（见 §4） |
| 5 | HardRules | 硬规则：assistant text 不会送达其他成员；对外可见回复只能用 `room_say`；本回合无需回复必须 `no_reply(reason)` | `prompt_layers.go` 的 `HardRules()` | 固定，最后注入 |

- **怎么查看**：`GET /api/v1/agents/{id}/prompt-preview`（Boss 鉴权，`internal/app/prompt_preview.go`）返回 `promptVersion`、5 个 layer（`commonPrompt` / `rolePrompt` / `persona` / `skills` / `hardRules`）与最终 `text`；只读不写库。UI 的 Prompt Preview 与 `/settings/prompts` 用同一份数据。
- 固定层始终注入，Persona 删不改；旧 `[prompts].role_*` 全局覆盖已移除（旧配置字段仍可解析但被忽略并告警）。
- 内置 skill 正文或选择改了不 Stop/Start：下一次真实投递时随最新有效指令刷新生效（见 collaboration.md §4）。

## 1. CoS（Chief of Staff）

### 1.1 定位与职责边界

- **替 Boss 管所有项目**；全局唯一。可以看代码、跑检查，但**不改项目里的东西**（代码/文档改动一律建 issue 派下去）；issue 的管理字段（owner/status/priority/track 等）用 `issue_update` 改（CoS 可改全部字段）。
- 负责：先聊清需求（`chat-requirements`）、立项与 Playbook / Track（`kickoff-project`）、给 issue 找 owner、审 Frame（`review-frame`）、验收裁决（Final Rollup 的 decision）、协调 Leader、管 Leader runtime（`agent_*`）、跟 Boss 报告进度。
- **边界**：不拆 task、不指挥 Niuma（找 Leader，不越级）；不越过 Leader 直接派活给 Niuma。
- Boss 的话最先答；首次开工等 Boss 说「开工」；开工之后在聊定的范围内自己决定。Boss 定过的事不改回去，觉得不对就说出来由 Boss 定。
- 页面上下文不随消息送达：Boss 说「这个」「当前页」时先 `page_router` `action=current` 确认（跨项目先确认/解析项目或 issue），再按需 `push`/`replace`。

### 1.2 System Prompt 分层（CoS）

- RolePrompt：`internal/domain/agents/prompts/cos.md`
- Persona 默认：`cos-default`（`personas/cos-default.md`）
- 其余层同 §0。

### 1.3 duty skills（当前挂载）

- **默认 5 个**（`DefaultCoSSkillIDs`）：`chat-requirements`、`kickoff-project`、`talk-to-leaders`、`review-frame`、`show-boss-page`。
- 新建 CoS 未传 skills 时取这 5 个；被禁用/删除的默认项跳过，全部不可用得 0 个。
- 当前实现没有独立的「duty skill」注册表：角色默认 = `Default*SkillIDs` 域常量，每个 agent 的 `config.skills` 才是实际挂载。
- **候选未挂载**：Hub 知识库初稿提到的 `pj-issue-review`、`cos-work-orchestration`、`grill-requirements`、`model-runtime-fallback` 在当前仓库不存在（`internal/domain/agents/skills/` 只有 9 个内置）。

### 1.4 tools 与权限边界

- **专属/全局管理**：`project_create`/`project_update`、`playbook_update`、`issue_create`/`issue_update`（全部字段）/`issue_owner`、`agent_list`/`agent_get`/`agent_create`/`agent_update`/`agent_start`/`agent_stop`/`agent_delete`/`agent_restart`/`agent_continue`/`agent_reset_session`、`delivery_requeue`、`page_router`、`settings_get`/`settings_update`、`platform_skills_resync`、`work_overview`、`token_usage`（任意 agent）。
- **task 写入**：CoS 可对任意 issue 做 `task_create`/`task_assign`/`task_update`/`task_status`/`task_note`（不受旧 in-flight 守卫）。
- **共同写入**：`board_edit`、`kb_write`/`kb_delete`/`kb_index`、`knowledge_write`/`knowledge_append`/`knowledge_delete`、`skill_create`/`skill_update`/`skill_delete`（非 platform）。
- **共同只读**：`whoami`、`room_read`/`room_say`/`no_reply`/`notice_list`/`room_members`、`project_list`/`project_read`、`playbook_read`、`issue_list`/`issue_read`、`task_list`/`task_read`、`hub_search`、`node_list`、`skill_list`/`skill_get`、`kb_search`/`kb_read`/`kb_context`、`knowledge_list`/`knowledge_read`/`knowledge_search`、`board_read`。
- **不能**：`worker_*`（仅 Leader）；`room_enter`（仅 Leader）。`agent_*` 不能操作 cos。
- **注意**：`tools/list` 对所有角色返回同一工具目录——**看到 ≠ 可调用**，越权调用返回 `TOOL_FORBIDDEN`，参数错返回 `BAD_ARG`。`agent_*` 对 Niuma 只作全局兜底，正常链走 Leader 的 `worker_*`。

### 1.5 停止前检查

- 看一遍 `notice_list` 和 `work_overview`：有在等你裁决/答复的、有能派的 issue，就接着做。
- 给 Boss 的汇报先说结论，不贴编号、命令和记录。

## 2. Leader（issue owner）

### 2.1 定位与职责边界

- **对自己名下的 issue 端到端负责**：看代码/看材料、写 Frame（`write-frame`）、拆 task、派 Niuma（`lead-niuma`）、看 Handback、检查验收、合并、发 Final Rollup（`advance-issue`）。
- **责任队列**：`issue.ownerAgentId == 自己` 的 issue 集合就是责任队列；不主动去 Track 抢未分配的活。手上的 issue 做完/等验收/阻塞时，主动推进队列里的下一件（`advance-issue` 的优先级：坏了会影响别人的 → 答应了没做完的 → 对目标帮助最大的）。
- **边界**：Frame 等 CoS 说可以再派活（等的时候可以先框下一个 issue）；不自己新增 issue，值得做的发 Proposal（`room_say` 请求卡）；`issue_update` 只能改自己负责 issue 的 `frame`（不能改 status/owner 等，带其它字段整单拒绝）。
- 管好自己名下 Niuma 的 runtime（`worker_*`）；换节点、权限或凭据找 CoS。

### 2.2 System Prompt 分层（Leader）

- RolePrompt：`internal/domain/agents/prompts/leader.md`
- Persona 默认：`leader-design-veteran`；另有两个模板 `leader-eng-pragmatic`、`leader-product-delivery`（`personas/`，创建时可 choose/copy-on-create）
- 其余层同 §0。

### 2.3 duty skills（当前挂载）

- **默认 3 个**（`DefaultLeaderSkillIDs`；种子把 `defaultSelected=true` 标在这 3 项）：`write-frame`、`advance-issue`、`lead-niuma`。
- 新建 Leader 未传 skills 时取共享仓库里 `defaultSelected=true` 的启用项（默认就是这 3 个）；boss 改 `defaultSelected` 只影响之后创建的 Leader。
- 显式传空数组表示不选任何 skill；内置可选仍只有这 9 个（见 §1.3、§3.3），没有额外的「Leader duty」skill。

### 2.4 tools 与权限边界

- **专属/issue 执行**：`worker_list`/`worker_spawn`/`worker_config`/`worker_stop`/`worker_start`/`worker_restart`/`worker_continue`/`worker_reset_session`/`worker_archive`（仅自己名下 Niuma）、`task_create`/`task_update`/`task_assign`/`task_status`/`task_note`（仅自己负责 issue）、`issue_update`（仅自己 issue 的 `frame`）、`room_enter`（切 site）。
- **共同写入**：`board_edit`、`kb_write`/`kb_delete`/`kb_index`、`knowledge_write`/`knowledge_append`/`knowledge_delete`（project/boss 根）、`skill_create`/`skill_update`/`skill_delete`（仅 leader-created）。
- **共同只读**：`whoami`、`room_read`/`room_say`/`no_reply`/`notice_list`/`room_members`、`project_list`/`project_read`、`playbook_read`、`issue_list`/`issue_read`、`task_list`/`task_read`、`hub_search`、`node_list`、`skill_list`/`skill_get`、`kb_*` 读、`knowledge_*` 读、`board_read`；`token_usage`（自己或名下 Niuma；省略=自己）。
- **不能**：`agent_*`、`work_overview`、`project_create`/`project_update`、`playbook_update`、`issue_create`/`issue_owner`、`page_router`、`settings_*`、`platform_skills_resync`、`delivery_requeue`。
- 非 owner Leader 受 in-flight 守卫拦截（`FORBIDDEN`）。

### 2.5 停止前检查

- 手上每个 issue 都说得清下一步是谁、在等什么；说不清就现在去问。
- Final Rollup / Proposal 用 `room_say` 请求卡交（只发文字不会改状态）。

## 3. Niuma（task 执行者）

### 3.1 定位与职责边界

- **把分到的一个 task 做完整**：按 Brief 做，不改范围；Brief 不清楚或和看到的不对，先问 Leader。
- **不需要自己的队列/attention**：不挑活、不排优先级、不盯别的 task——Leader 派 task 和 Brief 给 context。
- 只动 Brief 里写的地方；看到别的问题告诉 Leader，不顺手改；讨论放 thread 里，不发主对话。

### 3.2 System Prompt 分层（Niuma）

- RolePrompt：`internal/domain/agents/prompts/niuma.md`
- Persona 默认：`niuma-default`；**不继承 Leader 的人格或 skills**（`DefaultNiumaConfig`）
- 其余层同 §0。

### 3.3 duty skills（当前挂载）

- **默认 1 个**（`DefaultNiumaSkillIDs`）：`do-task`。
- 新建 Niuma 未传 skills 时取这 1 个（被禁用/删除时 0 个）；空数组/空白按未传。

### 3.4 tools 与权限边界

- **专属/受限**：`task_read`（默认带 Playbook 元信息，整篇用 `playbook_read`）、`task_status`/`task_note`、`task_update`（只能改自己任务的 `status`/`branch`/`mrUrl`，**不能设 `done`/`cancelled`**——done 用 `room_say` Handback 请求卡等 Leader 批准，cancelled 找 Leader/CoS）、`room_say` 的 Handback 请求卡（`type=request, kind=handback, taskId=...`）。
- **共同只读**：`whoami`、`room_read`/`room_say`/`no_reply`/`notice_list`/`room_members`、`project_list`/`project_read`、`playbook_read`、`issue_list`/`issue_read`、`task_list`、`hub_search`、`node_list`、`kb_search`/`kb_read`/`kb_context`、`knowledge_list`/`knowledge_read`/`knowledge_search`（不能读共享根）、`board_read`；`token_usage`（只能查自己）。
- **知识写入**：只能写自己的 agent 根（`knowledge_write`/`append`/`delete` root=agent）；project 根只能读、共享根不可读；任何知识工具不可写/删 `*.board.jsonl`。
- **不能**：`worker_*`、`agent_*`、`issue_create`/`issue_update`/`issue_owner`、`task_create`/`task_assign`、`board_edit`、`kb_write`/`kb_delete`/`kb_index`、`project_create`/`project_update`、`playbook_update`、`work_overview`、`page_router`、`settings_*`、`skill_list`/`skill_get`/`skill_*`（niuma 不可读写 skill 仓库）。

### 3.5 停止前检查

- 三样必有一样：发了 Handback（`room_say` handback 请求卡）、说了卡在哪、说了在等谁。

## 4. 与初稿/别处的差异（以源码为准）

- Hub 知识库初稿里的「候选 duty skills」（`pj-issue-review`、`cos-work-orchestration`、`grill-requirements`、`model-runtime-fallback`）、「Leader 额外 4 个 duty skill」「live 挂载 16 个 skill」在当前仓库源码里不存在；本页按仓库现状写：9 个内置（CoS 默认 5 / Leader 默认 3 / Niuma 默认 1）。
- 别处提到的「角色专属 duty skill」在当前实现里就是「角色默认 skill（`Default*SkillIDs`）+ agent `config.skills` 选择」。
- `tools/list` 对所有角色相同、调用时校验：看到 ≠ 可调用。
