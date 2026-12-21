# Hub 协作流程改动 Frame：目标、判定与真实数据回看（2026-12-19）

> **预注册**于 2026-12-19 18:37 CST；上线后按 Boss 的真实使用数据回看。测试、独立复核、PR 只用于放行，**不等于生效**。
> **Rollout**：2026-12-19 19:24–19:32 CST，生产 `v1.0.1-m14fix12`；真实使用回看尚未发生（§8），当前结论=**待评估**，不判通过。
> 关联 Hub 需求：H1 `req_20261218T112733_60c7cbb4` · H2 `req_20261219T103151_eb8491ec` · H3 `req_20261217T140447_29e2b3b9` · P1 `req_20261219T103151_7a7e3538`。
> 基线：2026-12-19 18:34 CST，生产 `v1.0.1-m14fix11`（Hub started 08:15:50Z），`main=08320a5`，`prompt-v7`。Rollout 记录见 §8。

## 1. 本轮要改变什么

| 工作流 | 改动 | 要验证的因果假设 |
|---|---|---|
| H1 验收闭环 | Boss 待验收清单 + 卡片可读 + 通过/退回/替代/撤回与旧卡收尾 | 若 Boss 能一处看全卡/证据并留下结果，验收不再悬挂，聊天里的拒绝/替代会进入需求与审计。 |
| H2 派活/在途 | task 是工作 token；不可运行目标显式失败；投递失败可见；在途/stale 可见 | 若停止/归档 niuma 不再被静默“已派”，task 状态随真实工作走，Leader 不会误判进展，active 工作能被 `inFlight` 反映。 |
| H3-P 提示层 + P1 | Leader/niuma 接需行动消息先回执+复述理解再干活；固定流程 `prompt-v8`；线上 skills/Playbook 同步+漂移校验 | 若规范进入所有角色当前 prompt/skills 且线上与仓库一致，真实对话会先看到回执/理解再出现交付；不会继续用旧技能或旧 Rollup 定义。 |
| H3-F 功能层 | 开始干活时，在当前 site/room 显示该 agent 头像的“干活中/思考中”指示，完成/出错清除 | 若指示自动来自工作状态且不落消息历史，Boss 在房间能及时看到 Leader/niuma 已开工，不靠猜或刷新。 |

**边界**：不新增验收房间/强制证据表单/SLA/自动调度/自动重派/自动重启；不做 token 流式输出（后置）；不做产品/UI backlog（issue 改名/优先级/PWA/分页等）。

## 2. 基线与对比方式

**基线（18:34 CST 只读快照；来源：`hub.db`、Hub API、日志）**

- 需求 53 = 37 open / 8 accepting / 3 accepted / 5 cancelled；36 个无 owner。
- 验收 11 = 3 accepted / **8 submitted / 0 rejected**。8 张 submitted：2 张旧 leader `proud-james` 孤儿（12-18 04:20/04:36Z，约 29.5h）；4 张 UI 卡（12-18 17:52Z，约 16h）；`887ab61f`（03:13Z，约 6.5h）；`7e6bf7c6`（03:23Z，约 6.4h）。聊天里 Boss 的“B”/PR #18 不合并、`7e6bf7c6` 重复、`93e8d135` 被 `1c623565` 替代都未写回。
- Task 13 = 6 done / **6 backlog / 1 in_progress**；6 个 backlog 中 **5 个已交付待验收**；13/13 `mr_url` 空；唯一 in_progress `task_...37056bd7` 约 29h 未动、owner 空；`inFlight` 只命中它。
- 投递 258 = 200 applied / 58 failed（25 stopped、20 archived、12 SPAWN_FAILED、1 TURN_TIMEOUT）。`1c623565`：0 task、白板 0 block；14:29/14:52 CST 给 stopped Fast Diana 的 @ 消息均 `agent is stopped` 失败；到 18:34 仍 0 task、Fast Diana stopped，空转约 3h。
- Agent：7 个非归档全部 idle/sleeping 或 stopped；4 个 niuma stopped，fair-emma idle sleeping；sunny/young idle sleeping/stopped；secretary idle stopped；06:52Z 后无新消息。
- 规范层：线上 6 个 platform skills 与仓库漂移（live/repo 字节：`platform-model` 322/1560、`task-framing` 2213/2690、`team-delivery` 1096/2273、`review-practice` 193/491、`task-execution` 178/431、`project-playbook` 3158/3206；`managing-up` 已同步）；`skill.publish` 审计 **0**；prompt-v7；live 项目 Playbook v2.4（16915B）；仓库 Playbook 已有需求讨论/验收交付标准。
- 功能层：无 Leader/niuma 的“干活中/思考中”指示；仅 Secretary 页面有既有 thinking 状态。

**对比方法**：只读看上线后真实产生的新行/事件/UI 证据，并与上表基线比较；测试/夹具只证明正确性。旧 8 张卡/旧 task 的清理本身不算生效，但清理后应看到新的行为。取样按真实消息/验收/任务 ID 留痕；不复制凭据，不额外采集敏感内容。

**评估窗口**：上线后至少覆盖下一批真实使用——≥3 个真实需求或 ≥2 次 Leader/niuma 真实互动、且距上线至少 24h 后回看；48h 仍无真实使用 → 结论为“证据不足/未评估”，不判通过。

## 3. H1 验收闭环

**要看到的真实证据**

1. 上线后新产生的验收结果里，至少有 1 个通过 Hub 记录的 **非 approve 结果**：`reject`（原因）、`withdraw`（Leader 撤自己的 pending 卡）或 `supersede`（原因/`supersededBy`）；`acceptances` 行状态/resolved_at、对应审计 actor/reason/round、需求状态一致。优先看现有 8 张卡是否被明确处理：2 张孤儿、`7e6bf7c6` 重复、`93e8d135` 被 `1c623565` 替代。
2. Boss 的原有通过路径不回归；Boss/Leader 通过待验收清单/卡完成结果，不再只在聊天中定；不再“改了啥”要翻聊天（可用 Boss 后续提问/人工确认作辅证）。
3. 回看时 `submitted` 卡的年龄：没有 >24h 仍无处理的 submitted 卡（每张有明确结果，或卡上有明确未决原因/flags 并被处理）；旧的 2 张孤儿卡不再原样悬挂。
4. 不自动替 Boss 决策/清理旧卡；没有越权写入；旧数据/历史仍可追溯。

**判定**：**通过** = 1 有真实非 approve 结果且一致 + 2 通过路径正常/清单被真实使用 + 3 无未处理 >24h 卡 + 4 满足。**部分** = 只有 approve 结果或旧卡仅部分处理。**未通过** = 真实结果仍只在聊天、旧 submitted 继续悬挂、或出现无审计/不一致写入。

**查询/来源**：`acceptances`（status/round/resolved_at/requirement_id）、`audit_log` 新结果 action（以落地 API 为准，rollout 记录补 action 名）、`requirements` status/closed_at、`GET /api/v1/acceptances?status=submitted` 与 Boss UI；`messages` 中 Boss 的拒绝/替代发言和时间线作对照。

## 4. H2 派活 / 在途 / 投递可信

**要看到的真实证据**

1. **Task token**：上线后真实 `task_assign` 成功后，task 自动 `in_progress`（不再留 backlog），`inFlight=true`；审计 actor/时间一致。无新任务在已经交付/验收后仍永久 backlog/in_progress。
2. **不可运行目标**：真实发起给 stopped/error/archived 目标的 `task_assign` 或定向 @ 时，Hub 返回明确错误/在 Leader 可读处显示失败（谁没收到/原因/hint），不再只留一条 `deliveries failed` 而 Leader 以为已派；不自动启动/重启/重派 stopped/error/archived（审计无异常 actor/自动 restart）。
3. **在途真值**：回看时没有新的“已交付仍 backlog / stale in_progress”失真；旧 `task_...37056bd7` 及 5 个已交付 backlog task 已被清理/标旗/关闭；`inFlight` 与 `in_progress` 仍一致。
4. **收尾收敛**：新验收通过/关闭需求时关联 task 收敛（done/cancelled/closed），不永久 backlog。
5. **现场**：下一次类似 Fast Diana `1c623565` 的真实派活不再陷入“0 task + stopped + 静默失败 + 空转 3h”，或至少 Leader 立即看到失败并启动/改派。

**判定**：**通过** = 1、4 真实发生且正确 + 2 若触发则可见失败且无自动复活 + 3 无新增失真 + 旧失真已清理/标旗。**部分** = 守卫/API 通过测试但尚无真实 assign 样本，或旧清理未完成。**未通过** = 仍有 stopped 目标静默“已派”、task/inFlight 继续失真或自动重派。

**查询/来源**：`tasks`（status/owner/requirement_id/updated_at）、`deliveries`（failed 行 + 新错误/通知）、`audit_log` 新 `task.*`/失败可见 action、`requirements` owner/inFlight 投影、`messages`（@/派活）、相关 API/UI。

## 5. H3 + P1 提示层、技能与 Playbook 对齐

**要看到的真实证据**

1. **Prompt 层已生效**：`GET /api/v1/agents/<leader|niuma>/prompt-preview` 返回 `prompt-v8`；固定流程含“所有角色（leader/niuma）对需行动消息先回执+用自己的话复述理解/下一步再开工”和 `no_reply` 边界；新启动/重启 agent 的 `prompt/system.md` 同为 v8；相关技能正文含同样规则（与 prompt 一致）。
2. **真实对话样本**：上线后至少 3 次真实可行动消息（≥1 次 Leader、≥1 次 niuma；新请求/Brief/改派/纠正/验收意见/直接提问）中，先看到对方在当前 room 的“收到 + 自己的话复述/下一步”，再看到任务/交付/动作；没有对已针对自己的可行动消息用 `no_reply` 静默；纯通知/无关消息仍可不回；回执不刷屏。
3. **P1 线上一致**：所有 platform skills live body 规范化后 == repo；`skill.publish` 审计数量 ≥ 本次实际发布的不同 skill 数；idle 选中 agent 完成热更，无 running/starting/stalled 被打断；live Playbook 与 repo `docs/engineering/playbook.md` 同版本/同源 commit/同内容；漂移校验脚本退出 0；`README`/相关 guide 的版本锚点一致。
4. Rollup：固定 L0/glossary 不再要求旧的 options/tradeoff 默认，默认按任务状态；有 prompt-v8 测试覆盖。

**判定**：**通过** = 1 生效 + 2 满足样本（≥3 且两角色）+ 3 全部一致/有审计 + 4 满足。**部分** = prompt/skills 已生效但真实样本不足或只覆盖一个角色。**未通过** = live 仍旧/prompt-v8 未生效、真实对话仍普遍不先回执、或仍有漂移/`skill.publish` 0。

**查询/来源**：`/api/v1/agents/*/prompt-preview`、`prompt/system.md`、`skills` 表 body/updated_at、`audit_log` `skill.publish`、`audit_log` `room.say`/`messages` 时间线、live 项目知识 `playbook.md` 与 repo 文件 hash、漂移脚本输出。

## 6. H3-F 干活中 thinking / 工作中可见

**要看到的真实证据**

1. 上线后至少 2 次真实开工（1 个 Leader、1 个 niuma，在某房间发起/接手工作）：该 room 中对应 agent 头像/消息位置出现“干活中/思考中”指示；记录房间 ID、agent、开始时间、截图/录屏或 SSE/DOM 捕获。
2. 指示按 **active-turn** 语义：interim 回执（`room_say` ack）**不**清除，干活中持续可见；在最终回复/回合结束、出错、stop/archive/delete、断连后清除。刷新后按真实运行状态正确显示或清除，不残留；同房多个 agent 各自独立；桌面/移动可用。（2026-12-19 19:05 CST 确认；与 prompt-v8 的 ack-first 配套：回执后仍继续干活，故指示保持到 turn 结束。）
3. 指示**不写入 `messages`/聊天历史**，不新增数据库持久消息，不制造重复气泡；无 token 流式输出（后置）；原有 Secretary/SSE 状态与消息不回归。
4. 至少一次真实 UI 观察（Boss 或代理）确认“能看到 Leader/niuma 已开始干活”，不用刷新/猜；可结合 SSE event/低噪声日志（名称见 rollout 记录）与截图。

**判定**：**通过** = 1/2/3/4 均有真实观察（两角色）+ 无残留/无消息污染；**部分** = 仅一个角色或清除证据不完整；**未通过** = 不可见、持续残留、写了持久消息或破坏现有 UI。

**查询/来源**：H3-F 落地的事件名/日志（rollout 记录补）、`/api/v1/events` SSE 抓包或浏览器 trace、`messages` 前后行数（指标示不落库）、前端 data-testid/截图、Web 单测/E2E 只作门槛。

## 7. 总判定与防自欺

- **总体通过**：H1、H2、H3-P/P1、H3-F 四项均通过（或明确的“尚无真实使用”项标注为未评估，不能当通过）；真实数据支持行为变化且无新回归。
- **总体部分/未通过**：按各项证据；不能拿测试/CI/E2E/PR 合并替代真实使用证据，不能把清理旧数据当生效，不能在样本 <3 时下“有效”结论。
- 记录反例/混杂：样本小、旧基线未清理、Boss 未真实使用、双角色未覆盖、假期/空闲无消息、旧 leader 残留；发现反例先归因，不改 Frame 标准事后找理由。
- 回看产物：填写 §8 rollout 记录，逐项贴真实 ID/行/截图/查询结果（无 token、无敏感原文），最终给 `通过/部分/未通过/证据不足` 与下一步。

## 8. Rollout 记录（部署后补）

- **PR / merge SHA（全部独立复核 APPROVE，无遗留 blocker）**
  - H1 验收闭环：PR #27，head `5db8f9f`，merge `b0569ae`（reviewer：先 REQUEST CHANGES → B1/B2/B3 复验 APPROVE）
  - H2 派活/在途：PR #25，head `14148f7`，merge `e309088`（reviewer APPROVE WITH FOLLOW-UPS）
  - H3 提示层 + P1：PR #24，head `46be12a`，merge `1af60d7`（reviewer：r1 REQUEST CHANGES → 补全 Playbook v3.0/sync 守卫/文档后 APPROVE WITH FOLLOW-UPS）
  - H3 功能层：PR #26，head `f68dce2`，merge `0586fcb`（reviewer：r1 REQUEST CHANGES 晚到事件 B1 → 修复后 APPROVE）
  - 文档：Frame `9327a62`+`746e271`（active-turn）；anchors/MCP 69 `0827234`
- **部署**：`v1.0.1-m14fix12`，release `/opt/agent-groups/releases/20261219T112445Z-v1.0.1-m14fix12`；Hub health started `2026-12-19T11:26:25Z`（19:26:25 CST）；VM local node `m14fix12` online；Mac node 保持 `m14fix9` compat；Hub-only，无 node-dist/未强制 node 更新。数据备份 `/var/backups/agent-groups/data-20261219T112445Z.tgz`（491M）。部署前所有非归档 agent 均 idle/stopped，未打断 running。
- **Live skill 同步（P1 首次真实演练）**
  - `livecheck check` 基线 exit 1：5 个 platform skills 漂移（`managing-up`/`platform-model`/`review-practice`/`task-framing`/`team-delivery`）；`project-playbook`/`task-execution` 已一致；Playbook 漂移；所有 prompt/release anchors OK。
  - `sync-skills --apply` PATCH 5 个：`managing-up` 11:28:21Z、`platform-model` 11:28:26Z、`review-practice` 11:28:32Z、`task-framing` 11:28:32Z、`team-delivery` 11:28:38Z；live body 与 repo sha256 一致。
  - `skill.publish` 审计 **0 → 5**；`managing-up`: eligible/hotReloaded `[secretary, sunny-hana, young-zoe]`；`platform-model`/`task-framing`/`team-delivery`: `[sunny-hana, young-zoe]`；`review-practice`: eligible `[]`；全部 `deferred=[]`、`failed` 无。备份 `/var/backups/agent-groups/hub-pre-p1-20261219T112900Z.db`（1,267,760B）。
  - Agents 当时全部 idle/stopped；发生 idle 热重载，无 running 被打断。`fair-emma` 原本 sleeping 旧 session，19:32:01 在 idle 下重启后 prompt 文件为 v8。
- **Playbook 同步**
  - repo canonical `docs/engineering/playbook.md` v3.0：33070B，sha256 `be5620cbf8670608e0f8ad5d4509f595971dd4757a4a5aeb304c538eb788c605`。
  - live 项目知识 `playbook.md`：33342B（provenance + canonical），`kb_write` 11:29:16Z，初版 source_commit `0827234`（H4 文档更新后再次 kb_write，见下），备份 `/var/backups/agent-groups/playbook-pre-v30-20261219T113000Z.md`（16915B）。`hub-flow-evolution-frame.md` 随本文件同步项目知识。
  - 最终 `livecheck check` → **exit 0 / RESULT: OK**（skills、Playbook+provenance、prompt-v8/release anchors 全部一致）。
- **Live 只读验收快照（19:27–19:32 CST；未代 Boss/Leader 做业务决策）**
  - H1 `GET /api/v1/acceptances?status=submitted` → **8 张**：2 张旧 leader `leader_missing,stale`（`2644734a` 31h、`f0babdac` 30h，无 URL）；4 张 UI 17h（各 1 URL）；`887ab61f` 8h（2 URLs）；`7e6bf7c6` 8h（1 URL）。注意：`7e6bf7c6`/`93e8d135` 在快照中**未被自动标 duplicate/superseded_candidate**（显式 withdraw/supersede 仍可用；flag 启发式 follow-up）。旧卡未自动清理，等 Boss/Leader 真实处理。
  - H2 `GET /api/v1/tasks/stale` → **6**：`37056bd7` `unowned_in_progress`（stale true）；`46718035/0b70e3d3/c10f78af/ef929411/1d2a1399` 均 `backlog_awaiting_acceptance`。旧任务未自动改；`reconcile` 未在 prod 调用。
  - H3 prompt：`/prompt-preview` 对 `sunny-hana`/`young-zoe`/`secretary`/`fair-emma` 均 `prompt-v8`，含 `for leaders and niuma alike`、`own-words restatement`、`working/thinking indicator`、`task-by-task status`、`acceptance Rollup`。实际 `prompt/system.md`：sunny/young/secretary 19:28 热重载后 v8；fair-emma 19:32 重启后 v8；其余 stopped niuma 下次 Start 加载；旧 session 需重启/new session（既有规则）。
  - H3 功能：SSE `agent.working`（`working:true/false`, `reason`, `agentId`, `roomId`, `since`）+ 低噪声 `agent working state` 日志 + DOM `[data-testid="working-indicator"]`；不写 messages。Rollout 当时无真实 running turn，故真实 UI/SSE 观察待后续真实使用；E2E/isolated-hub 证据（`/tmp/ag-h3-evidence`）仅作就绪证明。
  - 工具面 69（新增 `acceptance_withdraw`/`acceptance_supersede`）；README/architecture/runtime/operator/troubleshooting 已由 67 更新为 69；release anchors 均 `v1.0.1-m14fix12`。
- **需求清理（Boss 指示，2026-12-19 20:59 CST；旧账核对）**：按 main 提交/PR、代码/测试与文档逐条核对已实现项后，清除 13 条旧需求：10 条直接 `Boss cancel`（`57b4a736`←PR #22；`275ddf5c`←PR #23；`3aa3829a`←PR #21；`05f8839c`←PR #20；`d2bf3743`←PR #19；`f38e3aaa`←PR #11；`1e11498e`←PR #13；`c1f967ad`←leader/niuma 默认 danger-full-access `config.go:304`；`a0be2edf`←cancel/supersede 直关；`649f790f`←room_members PR #21，合并至 `3aa3829a`）；3 张旧待验收卡走 H1 `supersede`：`f0babdac`（main `9fe950d`，无替代）、`7e6bf7c6`→`supersededBy 05f8839c`（owner 政策，PR #12/#20）、`93e8d135`→`supersededBy 1c623565`（图片池）。状态：55 = 3 accepted / 5 accepting / **29 open / 18 cancelled**；待验收 **8→5**；tasks 13（H2 自动将 `c10f78af` backlog→cancelled）。H1/H2/H3/P1 仍 open 等 Boss 验收；5 张未实现旧待验收卡与未实现旧 backlog 未动。备份 `/var/backups/agent-groups/hub-pre-req-cleanup-20261219T125400Z.db`（1,560,576B）；审计 action `acceptance.supersede`×3、`requirement.cancel`×10、`task.status`/`requirement.tasks.converged`×1 均带原因/证据。
- **H4 验收去 room 化 + 当前验收清零（2026-12-19 22:14–22:29 CST）**：PR #29（head `6a0bae6`，merge `646547b`）合并后部署 **`v1.0.1-m14fix13`**（release `20261219T142710Z-v1.0.1-m14fix13`；health started `2026-12-19T14:28:35Z`；VM local node `m14fix13`，Mac node `m14fix9` compat；Hub-only 无 node-dist）。改动：`POST /api/v1/acceptances/{id}/approve`（Boss，不依赖验收房/leader）；`/acceptances` 直接「通过」，移除「查看验收卡」；Leader 桌面+移动移除顶部 tabs，单一 Leader 房间；`/leaders/:id/acceptance`（含 `?room=`）与 `/rooms/acceptance/:id` → `/leaders/:id/direct`；验收房不再有 UI 入口（历史数据/审计保留）。两轮独立复核：先修 queue approve 后未清 Boss 未读游标（Leader 导航红点常亮），再修共享-hub E2E 全局断言（改 isolated spec `24-acceptance-unread-isolated`）；最终 APPROVE。
  - **当前验收全部关闭**：4 张活跃 pending 于 13:11Z 通过旧 room decision 通过；最后 orphan `msg_20261218T042039_f857af8d`（`2644734a`，leader missing/无 room）于 14:28:37Z 经新 approve 通过。最终 `acceptances`: **8 accepted / 3 superseded / 0 submitted**；`requirements`: 8 accepted / 18 cancelled / 29 open；**0 open acceptance rooms**；tasks：done 10 / backlog 1 / in_progress 1 / cancelled 1。
  - **线上验证**：`/acceptances` → 「共 0 张待验收」，无「查看验收卡」；`/leaders/sunny-hana` → `/leaders/sunny-hana/direct`，`.room-tabs-row`/role-tab = 0，Leader 导航无未读红点；`/leaders/sunny-hana/acceptance?room=...` → `/leaders/sunny-hana/direct`。截图 `/tmp/h4-acceptances-empty.png`、`/tmp/h4-leader-direct.png`。验证 `make check` + E2E（`05`/`23`/`24`，含有序 prefix 01–05、23、24 = 12 passed）；完整 `make e2e` 未跑。
  - **保留/后续**：H1/H2/H3/P1 与 H4 `41a46421` 仍 open（本轮验收只清 acceptance 卡，不代 Boss 验收需求）；Playbook §「验收入口」已更新为 H4 后行为（旧 `/leaders/:id/acceptance` 直链说明删除），并随 Playbook 重新 kb_write；旧验收房数据/旧 room decision 后端保留仅作历史；Docs release anchors 更新 `m14fix13`。
- **验证汇总（放行证据，不等于生效）**
  - 合并后 `make check` → `PR gate OK`（all Go + vue-tsc）。
  - 合并后再次 build `bin/agent-groups`（m14fix12），关键 E2E **7 passed**（`05-acceptance` 2、`19-prompt-settings` 2、`23-acceptance-closure` 1、`23-working-indicator` 2）；完整 `make e2e` 未跑。
  - 独立复核：H1 最终 APPROVE（B1/B2/B3 复验）；H2 APPROVE WITH FOLLOW-UPS；H3P APPROVE WITH FOLLOW-UPS（Playbook 完整性/sync 守卫修复后）；H3F APPROVE（B1 晚到事件修复、`-race` 通过）。
  - 预存 flake 单列：`TestM66RevokeNodeReconcile` / `TestM65*` 偶发（单独/复跑过）、`TestClaudeResume...`、`TestRuntimeConformance/dsh`、并发 E2E team-ui；均非本轮代码阻塞。
- **受控真实模型小试（2026-12-19 20:26–20:30 CST；非真实业务，不计生效）**
  - 临时会议 `mtg_20261219T122627_1a264fd4`（room `room_20261219T122627_f77dbdaa`），participants：Boss、Old Humpy、Smart Peter（`sunny-hana`, leader）、Fair Emma（`fair-emma`, niuma）；两 agent 模型均为免费 `opencode-go/subq-savant-1.4-free`。Boss 20:26:56Z 发一条需行动但只读的请求：先回执（复述+下一步）→ 各自读一个已有需求标题 → 回报。
  - **Fair Emma**：12:27:23Z 先发回执（收到+复述要求+下一步，27s 后），12:27:40Z 再发结果（引用实际读到的 `req_20261218T042700_ec32ff06` 标题）。**Smart Peter**：12:27:43Z 先发回执（复述+下一步，47s 后），12:27:55Z 再发结果（引用 `req_20261218T043033_1b365742` 标题）。
  - 审计：消息后仅 `room.say`（4 次=双方各回执/结果）与 `no_reply`（secretary 按“不用回复”沉默；peer 信息性消息不回，无刷屏）；无 `task.create`/`requirement.create`/`task.assign`/状态修改；reqs/tasks/accepts=55/13/11 全程不变。12:30:15Z 关闭会议，4 人 site 全部恢复；两 agent idle。
  - 边界：**1 次、2 个 agent、只读简单任务**，只证明 prompt-v8 下免费模型可以做到“先回执再干活”；不证明复杂任务/长期真实使用，**不计入 §3–§7 的真实使用通过判定**。证据截图 `/tmp/ack-first-trial-meeting-full.png`。
- **真实使用回看（待做）**：rollout 后到 20:30 无真实业务动作（仅上条受控小试）；20:59 按 Boss 指示清理旧 req（见上）；因此当前 **证据不足/待评估**。按 §2 窗口（上线后 ≥3 个真实需求或 ≥2 次 Leader/niuma 真实互动，且 ≥24h；48h 无使用记“未评估”）回看，逐项填 §3–§7 结果；不拿本记录中的测试/只读快照/受控小试/清理动作冒充生效。旧卡清理动作在真实使用时记录。
- **已知 follow-ups（不影响放行）**：H1 flag 对已有 `7e6bf7c6`/`93e8d135` 未自动识别；H2 terminal task 可被 task_assign/task_update 重开、notice/audit 非原子、reopen 语义、UI 不展示 flags/notices、无 H2 E2E、`/tasks/stale` 含 unowned backlog、guard 与 audit 非事务；H3P H2 task-truth 规则暂未并入 Playbook；H3F 极窄 SSE 发布顺序窗口；H3P `sync-skills` 空 `createdByKind` 按 platform；完整 `make e2e` 未跑；其余原 backlog 保持。

## 8.1 真实使用回看（2026-12-20，11:40Z 窗口到点）

- **窗口**：rollout 2026-12-19T11:32Z 后 ≥24h；Hub 自 rollout 新增 **16 需求 / 18 任务 / 94 消息**（hub.db 只读，12:21Z）。
- **H1 验收闭环：未通过。** 0 条 submitted / 0 条新验收结果；没有真实 non-approve 样本。旧待验收卡已清零（“不悬挂”项满足）。
- **H2 派活/在途：部分。** 真实 task_assign 多起并自动 in_progress；34h 无主 in_progress 已改 blocked；旧 backlog 失真仍在；无 stopped 目标的真实派活样本；投递死锁是反例。
- **H3-P 提示层 / P1：部分。** 回执在 leader+niuma 真实出现；线上 Playbook 已同步 v3.1；platform skills 线上同步仍待 boss token。
- **H3-F working 指示：部分。** hub.log 有 agent.working 事件（含 niuma fair-emma），无本轮真实 UI 截图/DOM 捕获。
- **H4 验收去 room 化：未评估。** 窗口内没有验收操作。
- **总判定：部分 / 证据不足，不判“已生效”**，也不下「Boss 可退出调度」结论。
- **验收动作**：H1 `req_20261218T112733_60c7cbb4`、H2 `req_20261219T103151_eb8491ec` 已提交 round 1（待 Boss）；H3/P1/H4 待 skills 同步与真实样本。
