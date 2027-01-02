# 内置 Skill 索引

本页是**内置（platform）skill 的一页式权威索引**：9 个内置 skill 的 id、中文名、适用角色、什么时候用、职责与关键工具、源文件、默认选中与生效方式。内容照 `internal/domain/agents/skills/*.md` 的当前正文整理；与源文件不一致时以源文件为准，并在同一个 PR 里同步本页（规则见 [information-architecture.md](information-architecture.md) §5.2）。

提示词怎么组装（CommonPrompt → RolePrompt → Persona → Skills → hardRules）、默认选择 / seed / 升级 / 权限 / 发布的机制细节见 [collaboration.md](collaboration.md) §4。

内置 skill 的元数据（`id` / `title` / `description` / `defaultRoles` / `order`）**单一来源**在 `internal/domain/agents/skills/*.md` 顶部的 YAML frontmatter：`BuiltinSkills` 顺序、`DefaultCoSSkillIDs` / `DefaultLeaderSkillIDs` / `DefaultNiumaSkillIDs`、sqlite seed、`skill_get` / `skill_reset` 的默认值，以及只读接口 `GET /api/v1/skills/manifest` 都由它派生；改标题、描述、默认角色或顺序只改这一处（强调正文另在本页同步）。

## 一览

按 UI 顺序：CoS 5 → Leader 3 → Niuma 1（即 `BuiltinSkills` 固定顺序）。

| # | 角色 | id | 中文名 | 什么时候用 | 源文件 | 默认选中 |
|---|---|---|---|---|---|---|
| 1 | CoS | `chat-requirements` | 聊需求 | Boss 带来新想法 / 想改方向 / 首次设置完成要开聊 | `internal/domain/agents/skills/chat-requirements.md` | CoS 默认 5 |
| 2 | CoS | `kickoff-project` | 立项开工 | 已有项目要接入，或需求聊清了要变成项目、Playbook 和 issue | `internal/domain/agents/skills/kickoff-project.md` | CoS 默认 5 |
| 3 | CoS | `talk-to-leaders` | 和 Leader 沟通 | 派活、回答、追问、改方向、协调 Leader | `internal/domain/agents/skills/talk-to-leaders.md` | CoS 默认 5 |
| 4 | CoS | `review-frame` | 看 Frame 和验收 | Leader 说 Frame 写好了，或发来 Final Rollup | `internal/domain/agents/skills/review-frame.md` | CoS 默认 5 |
| 5 | CoS | `show-boss-page` | 带 Boss 看页面 | 说到的东西在某一页上，看着更清楚 | `internal/domain/agents/skills/show-boss-page.md` | CoS 默认 5 |
| 6 | Leader | `write-frame` | 写 Frame | 接到 issue，或做到一半发现原来的 Frame 不对 | `internal/domain/agents/skills/write-frame.md` | Leader 默认 3（`defaultSelected=true`） |
| 7 | Leader | `advance-issue` | 推进 issue | 手上有 issue 的时候 | `internal/domain/agents/skills/advance-issue.md` | Leader 默认 3（`defaultSelected=true`） |
| 8 | Leader | `lead-niuma` | 带 Niuma | Frame 过了，要派 task 和收 Handback | `internal/domain/agents/skills/lead-niuma.md` | Leader 默认 3（`defaultSelected=true`） |
| 9 | Niuma | `do-task` | 做 task | Niuma 拿到 task 时（源文件没有「什么时候用」这一行） | `internal/domain/agents/skills/do-task.md` | Niuma 默认 1 |

## CoS（5）

### 1. `chat-requirements` — 聊需求

- **什么时候用**：Boss 带来新想法、想改方向，或者首次设置完成要开聊时，要聊清新目标、范围或白板。
- **职责与关键工具**：
  - 首次设置完成时主动在 CoS Chat 向 Boss 打招呼，了解 Boss 想做什么；Boss 给已有项目、仓库或资料时，先读代码、文档、知识和聊天记录理清现状，直接提 Track 分法和 Playbook 初稿，不只列方向选项问 Boss。
  - 能查到的先自己查；一轮只问几个当下能答的，每个带建议；几句话能说清的小事直接聊完。
  - 内容多、要来回改的，用 `board_edit` 写白板初稿、用 `board_read` 读取，打开给 Boss 看并边聊边改（没有项目就先建一个，只起个名字）；白板写当前结论，聊天只说改了哪里、要 Boss 定什么。
  - 页面：只在 Boss 正和你聊这件事时翻；涉及「这个」「当前页」先用 `page_router` `action=current` 确认（跨项目先确认/解析项目或 issue），再按需 `push`/`replace`；URL 用 `page_router` 等工具返回的，不自己拼；说一句「我打开了」再说看哪里；`unsaved` 等 Boss 存完，`no_window` 发链接。
- **源文件**：`internal/domain/agents/skills/chat-requirements.md`
- **默认与生效**：CoS 默认 5 之一（新建 CoS 未传 skills 时取角色默认）；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 2. `kickoff-project` — 立项开工

- **什么时候用**：已有项目要接入，或者需求聊清了要变成项目、Playbook 和 issue；Boss 说「开工」后再派活。
- **职责与关键工具**：
  - 已有项目先自己了解（读代码、文档、知识和已有 issue），直接提 Track 分法和 Playbook 初稿给 Boss 确认；不先问「接下来做什么」，也不只列方向选项。
  - 分 Track（通常 3–7 条，先定 Track 再写其余各节）；写 Playbook 从起步稿改，Track 和 Frame 两节和 Boss 聊清，其余自己拟好给 Boss 看。
  - 建首批 issue：每个都能单独看到结果，写背景和目标、不写怎么做，谁等谁也写上。
  - 复述一遍（要做成什么、先做哪几个、这次不做什么、打算用几位 Leader），然后等「开工」。
  - 开工后先用 `node_list` 看机器和模型，再创建 Leader（项目在某台机器的目录里，Leader 就建在那台机器上）。
  - 用 `project_create` / `project_update`、`playbook_update`、`issue_create`、`agent_create` 落地（Leader 创建后需 `agent_start`，Niuma 创建即启动），用 `page_router` 翻给 Boss 看刚建好的内容。
- **源文件**：`internal/domain/agents/skills/kickoff-project.md`
- **默认与生效**：CoS 默认 5 之一；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 3. `talk-to-leaders` — 和 Leader 沟通

- **什么时候用**：派活、回答、追问、改方向、协调 Leader。
- **职责与关键工具**：
  - 先办哪一件：Boss 的话最先；先办能让最多人动起来；汇报最后看，无新内容不回。
  - 六种来回：派活（一句 issue 链接 → Leader 复述 → 错了当场纠正）；提问（查、想、答，答不了先回「我去问 Boss」再去 CoS Chat 问）；看 Frame / 验收（说可以，或写清不行在哪 → 改了再交，三次不行停下重讲）；追问进展（先看 `work_overview`，Hub 有的不打扰，看不出才问）；改方向（`room_say` 顶层 `interrupt: true`，CoS 在 Leader 房、Leader 在团队房可用）；协调（传结论和链接，不是转述，懂的人写文档，说法不同按 Boss 定、写到 issue）。
  - 要教什么：说清要什么结果、为什么、何时回复，不教怎么做；要改的一次说完；退回说清哪条差在哪、怎样算行；决定写到 issue；有事找 Leader，不越过它指挥 Niuma。
  - `interrupt: true` 只在「停下」和「方向变了」时用。Leader 没回先看是在忙、离线还是出错；出错用 `agent_get`/`agent_list` 看 `lastError`，用 `agent_update` 修 model/runtime/provider，再 `agent_restart`/`agent_continue` 恢复（running/starting/stalled 不能 continue，先等或 stop/restart）；Niuma 由 Leader 用 `worker_*` 处理。
  - 裁决请求：同意发 `room_say` 的 `{"type":"decision","request":"请求 id","approve":true}`；不同意写 `approve:false` 并在同条写清理由；`work_overview` 看等在 CoS 的请求。
  - 提醒：用 `watchdog_create` 给 Leader 注册巡检/回调 watch（cron 定时或 callback）；Niuma 不可写。收到 `patrol.reminder`（自动巡检提醒）按管理链处理（Leader 不可用才兜底）；`patrol_status` 看巡检状态，`patrol_run_start`/`patrol_run_end` 登记 release/verify。
- **源文件**：`internal/domain/agents/skills/talk-to-leaders.md`
- **默认与生效**：CoS 默认 5 之一；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 4. `review-frame` — 看 Frame 和验收

- **什么时候用**：Leader 说 Frame 写好了，或者发来 Final Rollup。
- **职责与关键工具**：
  - 看 Frame：四个问题都答得上才放行（做到这些 Boss 要的结果就有了吗；每条完成标准能否答「是」/「否」并说明证明；Niuma 要不要猜改哪里、做到哪；会不会和别的 issue 动到同一处）。
  - 验收：对着 Frame 一条一条来，亲自打开证据、跑检查，不只看汇报；自己打不开的请 Leader 补录屏或请 Boss 看一眼。
  - 请 Boss 验收：不只发一个链接，写清在验收环境里 Boss 会看到什么、看哪几处、每处该看到什么、哪些看不到/不在范围、这次请 Boss 验收什么。
  - 退回：写清哪一条、差在哪、改成什么样算行，一次说全；来回三次还不行就停下重新讲；通过后马上派下一个。
  - 批准：`final_rollup` 就是 issue 验收请求（沿用现有 request 卡，不新增 kind）；核对证据，CoS 验收通过并项目侧合入成功后才发 `room_say` 的 `{"type":"decision","request":"请求消息 id","approve":true}` 让 issue accepted/关闭；拒绝、证据不足或合入失败保持 `in_progress`、退回 Leader；未被接受的 PR 不进 main。
- **源文件**：`internal/domain/agents/skills/review-frame.md`
- **默认与生效**：CoS 默认 5 之一；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 5. `show-boss-page` — 带 Boss 看页面

- **什么时候用**：说到的东西在某一页上，看着更清楚。
- **职责与关键工具**：
  - 只在 Boss 正和你聊、聊的就是这件事时翻；Boss 在看别的就发链接，不翻。
  - Boss 的页面上下文不会附在消息里：涉及「这个」「当前页」先用 `page_router` `action=current` 确认；跨项目先确认/解析项目或 issue，再按需 `push`/`replace`；定位到那一节、那一项。
  - 说一句「我打开了」再说要看哪里。
  - URL 用 `page_router` 等工具返回的，不自己拼；`unsaved` 等 Boss 存完，`no_window` 发链接。
- **源文件**：`internal/domain/agents/skills/show-boss-page.md`
- **默认与生效**：CoS 默认 5 之一；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

## Leader（3）

### 6. `write-frame` — 写 Frame

- **什么时候用**：接到 issue，或者做到一半发现原来的 Frame 不对。
- **职责与关键工具**：
  - 先看真实的代码或资料，不凭标题写。
  - 先写怎样算完成：每条能答「是」或「否」，写明用什么证明，能写成测试的先写成测试。
  - 从完成标准倒推：动哪里、不动哪里、拆成哪些 task、谁先谁后。
  - 不清楚且会改变做法的去问 CoS，带上自己的建议；不影响做法的自己定并写明假设。
  - 太大就建议拆成几个 issue；情况还不明就先做一个小调查。
  - 写好后用 `issue_update` 写回 issue，只改 `frame` 字段。
- **源文件**：`internal/domain/agents/skills/write-frame.md`
- **默认与生效**：Leader 默认 3 之一（种子把 `defaultSelected` 标在这 3 项上）；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 7. `advance-issue` — 推进 issue

- **什么时候用**：手上有 issue 的时候。
- **职责与关键工具**：
  - 接手：先看已经有什么（Frame、task、没看的 Handback、答应过的事）；答应过的先兑现。
  - 先做哪个：坏了会影响别人的 → 答应了没做完的 → 对目标帮助最大的。
  - Rollup：CoS 需要知道的事有了变化就说（做完了什么、卡在哪、接下来做什么）；没变化不说。
  - 交付：必要验证通过、证据齐后准备 PR（PR 保持未合并、不自行合 main），再发 `final_rollup` 请求卡（附 PR 链接/head SHA/证据/未验证项）；分支/PR/合并流程按项目约定。
  - Final Rollup：`final_rollup` 就是 issue 验收请求（不新增 kind）；对着 Frame 每条写结果和证据，没做到/没验证的写在最前；发之前核对自检表、交付范围、字节数/sha 与最终交付状态一致；用 `room_say` 发请求卡 `{"type":"request","kind":"final_rollup","issueIds":["iss_…"],"body":"…","url":"可选"}`（只发文字不会让 issue 变 accepted）。
  - Proposal：背景、几个方案和代价、推荐哪个；发之前先查有没有重复的（`issue_list` / `hub_search`），手上的活不停；请求卡 `{"type":"request","kind":"proposal","title":"…","background":"…","desiredResult":"…","body":"…","projectId":"可选"}`。
  - 关联文档：用 `issue_docs_add` 把方案/验收证据文档挂到 issue（选本项目已有知识文档，相对路径）；Niuma 用 `issue_docs_list` 只读；`issue_docs_remove` 移除。
  - 提醒：`watchdog_create` 给自己注册周期提醒（cron），外部完成/失败用 callback。收到 `patrol.reminder`（自动巡检提醒）按提示看 task/issue/agent 状态并按管理链处理；巡检不自动 continue/retry。
- **源文件**：`internal/domain/agents/skills/advance-issue.md`
- **默认与生效**：Leader 默认 3 之一（`defaultSelected=true`）；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

### 8. `lead-niuma` — 带 Niuma

- **什么时候用**：Frame 过了，要派 task 和收 Handback。
- **职责与关键工具**：
  - 派 task 用 `task_create`（issueId/title/brief/completionCriteria，`ownerAgentId` 填该 Niuma 的 agentId）或 `task_assign`，并告知 taskId；指派给 Niuma 时系统自动在 owner 的 office 房间发派工消息并写回锚点——`task_read` 的 `threadRootId` / `handbackReplyHint`（`room_say reply_to=<threadRootId>`）就是该 task 的派工 thread，讨论与 Handback 都在该 thread（一个 task 一个 thread）；无锚点旧 task 在可见 thread/office 房间交 Handback 即可（`anchorNote` 标明，不阻塞）。
  - 团队主对话派给某位 Niuma 用 `room_say` 的 `mentions: [niumaAgentId]`；空 = 全体 Niuma 都收到，只有大家都要知道的才这样发；文本里的「@名字」不路由。
  - 一个 task 一份 Brief，不看聊天记录也能照着做：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
  - 互不影响的同时派；同一处同一时间只有一位在改；派出去就让 Niuma 自己做，不反复催也不替它做。
  - Handback 自己打开看；重要的在 thread 里用 `mentions: [niumaAgentId]` 请另一位没参与的 Niuma 复核（最好换一家的模型）；做的人不能给自己通过。
  - Handback 由 Niuma 用 `{"type":"request","kind":"handback","taskId":"…","body":"…"}` 请求卡交来；同意就发 decision 卡批准（`{"type":"decision","request":"请求消息 id","approve":true}`），task 才置 done；Niuma 不能设 done；不通过就写清哪一条、差在哪。
  - Niuma 出错/打断/停下：`worker_list` 看 `lastError`，`worker_config` 修 model/runtime/provider，再 `worker_restart` 或 `worker_continue` 恢复；`worker_reset_session` 清会话、`worker_archive` 归档；running/starting/stalled 不能 continue，等或 stop/restart；只能操作自己名下 Niuma，换节点/权限找 CoS。
- **源文件**：`internal/domain/agents/skills/lead-niuma.md`
- **默认与生效**：Leader 默认 3 之一（`defaultSelected=true`）；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

## Niuma（1）

### 9. `do-task` — 做 task

- **什么时候用**：Niuma 拿到 task 时（源文件没有「什么时候用」一行）。
- **职责与关键工具**：
  - 读 Brief（`task_read`）和 Playbook（`playbook_read`），说一句自己的理解，开始做；`task_read` 默认只带 Playbook 元信息（`playbookInfo`），整篇用 `playbook_read` 读取；`task_read` 的 `threadRootId` / `handbackReplyHint`（`room_say reply_to=<threadRootId>`）是本 task 的派工 thread 回复入口，无锚点旧 task 由 `anchorNote` 写明（不阻塞）。
  - 只动 Brief 里写的地方；看到别的问题告诉 Leader，不顺手改。
  - 交回之前，照 Brief 的每条检查自己过一遍。
  - Handback 先写没做到和没验证的，再逐条写结果和在哪里看；证据要在别的机器上也打得开。
  - 卡住了说清卡在哪、试过什么、需要谁做什么。
  - 和 Leader 的讨论放在 task 的派工 thread 里（`reply_to=<threadRootId>`），不发到主对话；无锚点旧 task 在可见 thread/房间讨论（不阻塞）。
  - 交回用 `room_say` 的请求卡（在派工 thread 里 `reply_to=<threadRootId>`，即 `handbackReplyHint`）：`{"type":"request","kind":"handback","taskId":"task_…","body":"…"}`，taskId 填自己的任务；不要先把 task 置 done（`task_status`/`task_update` 也不允许 Niuma 设 done 或 cancelled），Leader 批准后 task 自动变 done，取消找 Leader；只发文字不算交回。
- **源文件**：`internal/domain/agents/skills/do-task.md`
- **默认与生效**：Niuma 默认 1；改动在下一次真实投递随最新有效指令刷新生效，不 Stop/Start。

## 修改与生效

- **种子与升级**：空库种子只写入这 9 个 platform skill（`default_selected` 标 3 个 Leader 默认）。已有旧库首次打开按 `meta.platform_skills_seed_version` 一次性升级：清理 `created_by_kind='platform'` 的旧内置行、插入缺失的 9 个、保留同 id 的用户 / Leader / CoS 自建行，并把 `agent_configs.config.skills` 里退役平台 id 换成新角色默认（混合自定义项只去掉旧 id）；升级后不复活被删除的内置。
- **重同步（`platform_skills_resync`）**：canonical body 内嵌在二进制（`internal/domain/agents/skills/*.md`）。CoS 调用 `platform_skills_resync`（可选 `dryRun`）比较 live body 与内嵌版本，只对**未被覆盖**的漂移项重同步，走同一条发布路径；被覆盖的内置 skill（`platform_overridden=true`）跳过并在 `skippedOverridden` + `warnings` 报告（`dryRun` 同样报告、不写库），只有 `skill_reset` 才恢复 canonical；返回 `{checked,updated,unchanged,skippedOverridden,deferred,nextTurnRefresh,failed,warnings}`，幂等。
- **可编辑初始模板 / 覆盖 / 恢复默认**：内置 platform skill 是可编辑初始模板。CoS 的 `skill_update` 可改其 `name` / `description` / `body`（改后标 `platform_overridden`，审计 `skill.update` 记 `changedBy`/`overridden`；`id`/`enabled`/`defaultSelected` 仍归管理面、不可删除）；`skill_get` 返回 `overridden` 与内嵌 canonical 的 `defaultName` / `defaultDescription` / `defaultBody`；`skill_reset`（仅 CoS、仅 platform 行）恢复 canonical、清覆盖标记、写 `skill.reset` 审计并按 `skill.publish` 刷新选中 agent。
- **什么时候生效（下一轮刷新）**：改 `body` / `name` / `description` / `enabled` / rename / 删除、`config.skills` 选择、prompt / 人格，都不 Stop/Start、不打断当前回合；选中的非 archived agent 在**下一次真实投递**（普通房间消息或 system/notice）随最新有效指令与 skill 刷新生效；Start 自然用新内容；`stopped` / `error` / `created` 不自动启动。
- **发布**：boss 或 CoS 改 `createdByKind=platform` 的技能且对现有选中 agent 有生效变化时，自动发布给非 archived 且选中该 id 的 agent（不逐个改写 agent config），写 `skill.publish` 审计（`detail` 含 `nextTurnRefresh` 等）；仅 `defaultSelected` 变化不算生效变化。删除由解析跳过，下一次投递即移除。自建 skill 同样下一轮刷新，但不写自动 `skill.publish` 审计。
- **`defaultSelected`**：只管「新 Leader 默认集合」（不是 CoS / Niuma 默认）；只影响之后创建的 Leader，不改现有 agent、不触发发布。CoS / Niuma 的角色默认由 `internal/domain/agents` 的 `DefaultCoSSkillIDs` / `DefaultLeaderSkillIDs` / `DefaultNiumaSkillIDs` 决定。
- **权限**：boss 可覆盖一切；**cos 可改任何技能**：非 platform 行可改 / 删（leader / cos / boss 自建项），内置 platform 行可改 `name` / `description` / `body`（初始模板，改后标覆盖），但 `id` / `enabled` / `defaultSelected` 仍归管理面、且不能删除 / 重命名 platform 行；**leader 可改/删 leader-created**；niuma 不可读写 skill 仓库；`skill_list` / `skill_get` 对 leader / cos 可读 enabled 项。UI：`/settings/skills` 与 Leader 配置页 Skills 分区。
