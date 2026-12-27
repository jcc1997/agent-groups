# 06 面向 Agent 分析静态 review（增量）

基线：`ce38abc4`（`issue/10-integration`，只读）。前次专项：[2026-12-27-agent-surface.md](../2026-12-27-agent-surface.md)（H-1~H-24、A-1~A-7）。本次只做增量：核对前次状态，找上次未覆盖或新出现的 Agent 可发现性 / 可用性 / 一致性问题；未改代码、未跑 e2e / verify。

复核数据：非测试注册工具 **64** 个（与 `docs/architecture.md` 一致）；64 个工具的 description + inputSchema 合计约 **37.5 KB**（描述 14,713 B + schema 22,837 B，UTF-8 字节），单个 `room_say` 4,120 B。

## 与前次专项状态对照表

| 编号 | 前次级别 | 前次状态/处理 | 当前 HEAD 状态 | 证据/说明 |
|---|---|---|---|---|
| H-1 | 高 | 修：Claude allowlist token | 已修 | `internal/runtime/adapters/claude/claude.go:462-475` 先读 `cfg.Env` 再退 `os.Getenv`；fallback 64 项（400-420）且有 `TestFallbackPlatformToolsMatchesRegistry` |
| H-2 | 高 | 修：`room_say.mentions` 描述 | 已修 | `internal/app/tools.go:54,61` 写明「空 = 全体 Niuma」「文本 @名字不路由」 |
| H-3 | 中 | 修：`interrupt` 是顶层参数 | 已修 | `internal/domain/agents/skills/talk-to-leaders.md:12,17` |
| H-4 | 中 | 修：`kickoff-project` 漏 `agent_start` | 已修 | `internal/domain/agents/skills/kickoff-project.md:10` |
| H-5 | 中 | 修：`delivery.failed` hint | 文字已修，但 Agent 看不到 → 见 **AG-02** | `internal/app/delivery_visibility.go:13,93`；`internal/app/notices.go:249-265` |
| H-6 | 中 | 修：模型不可用 hint | 文字已修，但 Agent 看不到 → 见 **AG-02** | `internal/app/agent_error_events.go:143-148,193-207` |
| H-7 | 中 | skill 写明工具；「我的任务」记为后续 | 部分修复；「我的任务」工具仍缺 | `lead-niuma.md:5`、`do-task.md:3` 已写 `task_create`/`read`；`task_list` 仍强制 `issueId`（`internal/app/task_tools.go:628-638`），Niuma 无「列我的 task」入口 |
| H-8 | 中 | 修：task owner 角色守卫 | 已修 | `internal/app/task_tools.go:484-502,714-719`；测试 `agent_guidance_test.go:211-328` |
| H-9 | 中 | 修：角色不符/找不到/不可运行分开报 | 已修 | `internal/app/task_truth.go:348-394`、`task_tools.go:216-218` |
| H-10 | 中 | 修：`worker_list`、`agent_create`/`worker_spawn` schema | 已修；但 `worker_config` schema 的 `projectId`/`inherit` 与 handler 不一致 → **AG-03** | `internal/app/team.go:30-31,34-45`、`agent_tools_m7.go:33-54` |
| H-11 | 中 | 修：`knowledge_*`/`kb_*` 描述 | 已修 | `internal/app/knowledge_docs.go:28-70`、`knowledge_tools.go:64-96` |
| H-12 | 中 | 修：`room_say`/`room_read` 描述 | 已修 | `internal/app/tools.go:43,54` |
| H-13 | 中 | 修：`NOT_CAUGHT_UP` 去掉 `room_enter` | 已修；但 hint 仍含内部术语与无效建议 → **AG-11** | `internal/app/room_say_gate.go:254-258` |
| H-14 | 低 | 修：`skill_update.slug` 描述 | 已修 | `internal/app/skills.go:56-65` |
| H-15 | 低 | 修：issue 状态错误 hint | 已修 | `internal/app/issues.go:131-132,143-144` |
| H-16 | 低 | 修：`kb_index` 限 Leader/CoS | 已修 | `internal/app/knowledge_tools.go:368-372`；测试 `agent_guidance_test.go:330-350` |
| H-17 | 低 | 记录后续：`board_edit` 无 href | 复核**无需修改**：`changed[]` 节点自 `398222d2` 起已带 `href`，仅无顶层 href | `internal/app/board_tools.go:49-56,141-146,295`；skill 未依赖顶层 href |
| H-18 | 待修 | 被打断/出错回合恢复（manager runtime） | 仍存在；基线无恢复路径，且提示链缺过渡引导 → **AG-07** | `internal/app/agents.go:273-429`；`runtime_events.go:142-156` |
| H-19 | 待修 | Token 用量观测 | 已修（`token_usage` 工具、`docs`、权限）；描述补充点 → **AG-09** | `internal/app/token_usage.go`；`docs/architecture.md:112` |
| H-20 | 待修 | 卡片仍是自由 JSON，无 schema oneOf | 仍存在；并发现发送时不校验目标 → **AG-01** | `internal/app/tools.go:54,62-72`；`shared/types.go:519-655` |
| H-21 | 待评估 | 无浏览器验收能力 | 仍存在 | T3 记录；无新代码 |
| H-22 | 观察 | 所有角色看到全部工具；按角色过滤记后续 | 仍存在；文档还写成已过滤 → **AG-08** | `internal/app/tools.go:107-123`；`docs/architecture.md:76` |
| H-23 | 观察 | OpenCode `platform_` 前缀 | 未改（无回归） | `internal/runtime/adapters/opencode/`；权限覆盖前缀 |
| H-24 | 既有 | Leader `task_create`/`task_update` 未限制必须自己 Niuma | 仍存在 | `task_tools.go:210-222`、`484-502` 无 `target.LeaderID == actor.ID` 检查；`task_assign` `717` 有 |
| A-1 | 中 | 修：验收 skill「同一条消息」 | 已修 | `.agents/skills/feature-acceptance/SKILL.md:22` |
| A-2 | 已修 | 验收 submit 参考平铺形状 | 已修 | `.agents/skills/feature-acceptance/references/submit.md:16` |
| A-3 | 中 | 修：token-only 口径 | 已修 | `docs/project/playbook.md:77`、`docs/project/agent-as-user.md:29`、`docs/project/trials/2026-12-27-t3.md:96` |
| A-4 | 中 | 修：静态 review 两层归档 | 已修 | `docs/project/agent-as-user.md:35-38`、`docs/project/static-reviews/` |
| A-5 | 中 | 后续：trial harness 收进仓库 | 仍存在（`/tmp/ag-trials` 仍在本机；仓库 `scripts/` 无 harness） | `scripts/` 无 trial 脚本 |
| A-6 | 低 | 修：playbook/agent-as-user 写两层规则 | 已修 | 同上 |
| A-7 | 流程 | 完整 `make verify` 仍停 `398222d2` | 仍存在（`ce38abc4` 未重跑） | `docs/engineering/ci.md:37,139` |

## 新发现/补充

级别：P0 阻塞发布 / P1 发布前应修 / P2 后续改进 / P3 观察。

### AG-01 [P1] 请求卡片发送时不校验目标字段 → 静默「死请求」不进 `work_overview`、批准必失败

- 证据：`internal/app/tools.go:582` 只调 `rooms.ValidateSayBatch`；`internal/domain/rooms/rooms.go:103-120,161-267` 仅校验 request kind/body/角色/接收方；`internal/app/request_decisions.go:562-632` 只解析 recipient/decision。目标校验只在批准时（`internal/app/work_decisions.go:169-204,333-360`）与只读投影时（`internal/app/pending_requests.go:133-142`，校验失败直接 `continue` 跳过；`internal/app/work_overview.go:185-213`）。
- Agent 视角问题：Leader 发 `final_rollup` 少写/写错 `issueIds`、或把别的 Leader 的 issue 放进去，Niuma 发 `handback` 把 `taskId` 写错或先把 task 置成 done，`room_say` 都会成功；请求在房间显示 pending，但 CoS 的 `work_overview` 永远看不到它（不符合「等在 CoS 的请求」描述），双方无通知：Leader 一直等，CoS 以为无事可做；直到有人 approve 才报错，且错误多无 hint。典型空转来源。
- 建议：`room_say` 发送时复用 `validateRequestMessageForDecision`（按 kind 校验 taskId 归属/状态、issueIds 非空且归属作者/未完成、proposal 字段与 projectId 可解析），不通过返回 BAD_ARG/CONFLICT + 可执行 hint；或在 `work_overview` 中列出无效待裁请求与原因；补测试。
- confidence：high

### AG-02 [P1] notice payload 的 `hint` 与结构化字段从未给到 Agent（H-5/H-6 的修复对 Agent 不可见）

- 证据：`internal/app/agent_error_events.go:193-207`、`internal/app/delivery_visibility.go:84-96` 把 `hint` 写入 notice payload；但 `internal/app/notices.go:23-26,54-61,249-265` 只把 `payload.message` 渲染成一行 `system []string`，`internal/app/tools.go:962-969` 的 `notice_list` 只返回 `noticeSummary`；idle push 也用 `built.text()`（`notices.go:291,532-547`）。`internal/app/notices_t3b_test.go:400-440` 把这种单行形态固定了下来。
- Agent 视角问题：CoS 看到 `agent.error` 只得到「X 出错了：模型 Y 不可用」，看不到「agent_update 换 model 再 agent_start」；消息发送方看到 `delivery.failed` 只有「X 未收到消息：…」，看不到 `agent_start`/`delivery_requeue` 提示；`work.changed` 的 `issueId`/`url`/`projectId` 同样丢失。Agent 只能猜下一步，H-5/H-6 的文案修复落空。
- 建议：`notice_list` 与 push 的 system 项返回结构化对象（`kind`/`message`/`hint`/`issueId`/`url`/`deliveryId`/`agentId` 等），或至少把 `hint` 拼入展示行；加「notice hint 可达」测试（走 `notice_list` 与 push 文本断言）。
- confidence：high

### AG-03 [P1] `worker_config` schema 的 `projectId`、`inherit` 被静默丢弃（参数名与存储字段不一致）

- 证据：`internal/app/team.go:34-45` 声明 `projectId`、`inherit`；`toolWorkerConfig`（`team.go:579-609`）把除 `agentId` 外所有键原样作为 patch 交给 `WorkerConfigPatch`（`team.go:338-385`）；Config 的 JSON 字段名是 `defaultProjectId` / `inheritLeaderConfig`（`internal/domain/agents/config.go:97-99`）；`Decode`（`config.go:121-135`）用 `json.Unmarshal` 忽略未知键；`MergeConfig`（`internal/domain/agents/agents.go:125-147`）把未知键照抄进 `after` 并落库。
- Agent 视角问题：Leader 调 `worker_config {"agentId":…, "projectId":"proj_x"}` 返回成功，返回的 `config` 里甚至能看到 `"projectId":"proj_x"`，但有效 `DefaultProjectID` 没变；`inherit` 同理，`EffectiveNiuma` 仍按 `inheritLeaderConfig` 为空（默认继承）执行。Leader 以为改了 niuma 的所属项目/继承关系，实际没有，且无报错。
- 建议：handler 把 `projectId` 映射到 `defaultProjectId`、`inherit` 映射到 `inheritLeaderConfig`（对齐 `worker_spawn` 的 `WorkerCreateInput`），或改 schema 为实际字段名；Config 解码对未知键返回 BAD_ARG；补每个 schema 字段的行为测试。
- confidence：high

### AG-04 [P2] `agent_update` / `worker_config` 的 "merge patch" 是浅合并且静默接受未知键：`permissions` 部分更新会清空兄弟权限，`maxNiuma`/snake_case 静默无效

- 证据：`MergeConfig`（`internal/domain/agents/agents.go:125-147`）只做顶层 key 替换；`Decode` 忽略未知键（`config.go:121-135`）；`agent_update`（`internal/app/agent_tools_m7.go:324-378`）把任意参数透传为 config patch，其 schema 没有顶层 `maxNiuma`/`allowCreateNiuma`（`agent_create` 却有，`agent_tools_m7.go:49-50`）；`permissions` 各开关是指针字段（`config.go:66-82`），`applyConfig` 对 nil 不生效（`config.go:335-378`）。因此 `{"permissions":{"maxNiuma":5}}` 会整体替换 `permissions` 对象，原先显式的 `allowCreateNiuma:false` 等回到平台默认（Leader 默认 true）；`{"maxNiuma":5}` 或 `{"permissions":{"max_niuma":5}}` 则静默成功、无任何变化。
- Agent 视角问题：CoS 以为改了权限上限，实际要么没改，要么把未提及的权限恢复默认（可能意外放开 `allowCreateNiuma`）；只有回读 `effectiveConfig` 才能发现。
- 建议：对 `permissions` 做对象级深合并；未知 config 键返回 BAD_ARG（附允许键）；`agent_update` schema 补 `maxNiuma`/`allowCreateNiuma` 或明确只走 `permissions`；测试「改 maxNiuma 保留 allowCreateNiuma=false」。
- confidence：high

### AG-05 [P2] `room_say` 非严格解码：`room`（`room_read` 的参数名）、camelCase `replyTo` 被静默忽略，消息落到当前 site 房/主对话；content 类型错误暴露 Go 类型名

- 证据：`toolRoomSay` 用 `decodeArgs`（`internal/app/tools.go:552-554,246-254`）而非 `decodeArgsStrict`；`rooms.SayBatch`（`internal/domain/rooms/rooms.go:34-42`）只有 `roomId`，无 `room` 别名；`room_read` schema 同时有 `room`/`roomId`（`tools.go:46`）；`content` 解码为 `shared.Content` 切片（`internal/domain/shared/types.go:669-677`），传字符串时 `decodeArgs` 返回 `invalid tool arguments: json: cannot unmarshal string into Go struct field SayInput.messages.content of type []shared.ContentPart`（无 hint）。
- Agent 视角问题：Agent 从 `room_read` 学会 `room`，或在 `room_say` 写 `replyTo`（schema 是 `reply_to`），调用成功但消息落在当前 site 房/主对话，不在目标房间/线程，且没有任何提示；「以为发了、其实发错地方」比报错更难发现。工作类工具严格解码（`docs/collaboration.md:54`）而房间工具不严格，行为不一致。
- 建议：`room_say` 改 `decodeArgsStrict` 并接受 `room` 别名与 `replyTo`（或对未知键报 BAD_ARG + hint）；`content` 非数组时给出可执行错误示例（`["text", {"type":"request",…}]`）。
- confidence：high

### AG-06 [P2] `delivery_requeue` hint「enter the delivery room first」对 CoS 不可执行且指错对象

- 证据：`internal/app/delivery_requeue.go:82-102` 检查的是目标 agent 的 site（`resolveSiteRoomID(row.AgentID)`），但 hint 对调用者（仅 CoS，`internal/app/agent_tools_m7.go:75-79`）说「enter the delivery room first; nothing was changed」；`RoomEnter` 对 CoS 是 no-op（`internal/app/room_enter.go:38-52`），只有目标 Leader 自己能 `room_enter`（Niuma 会被拒，`room_enter.go:53-55`）。
- Agent 视角问题：CoS 按提示调 `room_enter` 不会移动，重试 requeue 仍失败；错误里也没有目标 agent/房间名/谁该做什么，只能放弃或问人。
- 建议：hint 改为「目标 agent `<name>` 当前 site 是 `<room>`，这条消息属于 `<deliveryRoom>`；请让 `<leader>` 先 `room_enter` 回该房间，或直接重发一条新消息；nothing was changed」，并带 `agentId`/`roomId`。
- confidence：high

### AG-07 [P2] 运行时出错后（H-18 基线）提示链止于 `agent_start`，不说明回合不会自动续跑、需要谁重新推动

- 证据：`internal/app/agent_error_events.go:143-148` hint 只写 `agent_update` + `agent_start`；`internal/app/delivery_visibility.go:13` 写启动后重发或 `delivery_requeue`；`internal/app/runtime_events.go:142-156` 进 error 记 episode；`internal/app/agents.go:273-429` `StartAgent` 只回到 idle 并 `scheduleNoticeCheck`，没有消息重放或续跑（H-18 见 `2026-12-27-agent-surface.md:35,73`，不在基线）。
- Agent 视角问题：Leader/CoS 照提示修好并启动 Niuma 后，Niuma 之前正在做的 task 不会被继续，也查不到「被中断的 task」；Leader 若以为会自动续跑就会一直等。基线在 manager runtime 落地前缺过渡引导。
- 建议：过渡期在 `agent.error` / `delivery.failed` hint 补「被中断的回合不会自动继续：恢复后请 Leader 在原 thread 追一条继续指令或重发」；Leader 侧给出「恢复后确认 Niuma 接续」步骤；H-18 合并后移除。
- confidence：medium-high

### AG-08 [P2] 工具面上下文负担：64 个工具无角色过滤、约 37.5 KB 定义发给每个 Agent；`docs/architecture.md` 却写「按 actor 权限过滤」；`room_say` 单条 1.8 KB 且与 prompt/skill 重复

- 证据：`internal/app/tools.go:107-123` `ToolSpecs()` 返回全部 `toolRegistry`（无角色过滤，H-22 仍在）；实测 64 个工具描述 14,713 B + schema 22,837 B ≈ 37.5 KB；`room_say` 单条 4,120 B（`tools.go:54-76`）；请求/裁决卡片形状在 `prompts/common.md:36-41`、`skills/advance-issue.md:8-9`、`do-task.md:7`、`lead-niuma.md:11`、`talk-to-leaders.md:19` 与工具描述重复；`docs/architecture.md:76` 写「64 个工具按 actor 权限过滤/校验」。
- Agent 视角问题：每个 Agent 每轮（取决于 runtime 是否重发 tools/list）携带全部 64 个工具定义，其中多数对 Niuma 是无权工具（`agent_*`/`settings_*`/`page_router`/`skill_*` 等），既耗 token 又分散注意力；卡片规范在 4 处重复，容易漂移（H-2 即此类）。
- 建议：按角色过滤 `tools/list`（H-22）；`room_say` 描述压成一句 + 指向 prompt/skill 的卡片规范（或只在工具描述定义一次）；修正 `docs/architecture.md:76` 措辞。
- confidence：high

### AG-09 [P2] `token_usage` 描述未说明只有 OpenCode 上报、零值含义、返回形状与粒度

- 证据：`internal/app/token_usage.go:13-16` 只写「累计 token 用量」「无记录返回 0 值」；`docs/architecture.md:112` 才写明其他 runtime 不计数；handler 单查/全量都返回 `{"agents":[…]}`（`token_usage.go:156-208`），无 turn/时间维度。
- Agent 视角问题：CoS 查 Claude/Codex/Pi/DSH Niuma 得到 0 值，可能判断「这条线没消耗」；单查时按描述可能期望平铺对象；想对齐「这个 task 花了多少 token」时没有 per-turn 入口。
- 建议：描述补「目前仅 OpenCode 运行时上报；其他 runtime 无记录显示 0」「返回 `{agents:[…]}`」；可选加 `source`/`lastTurn` 或按 turn 查询。
- confidence：high

### AG-10 [P2] `task_read` 自带整份 Playbook（起步稿 >1 KB）几乎必然溢出到节点 tmp，而 do-task 又让 Niuma 另调 `playbook_read`

- 证据：`TaskReadResult`（`internal/app/task_tools.go:18-23,365-367`）含完整 `playbook`；起步稿（`internal/domain/work/work.go:87`）约 1.4 KB；`limitToolResult` 内联上限 1 KB（`internal/app/knowledge_tools.go:23-48,619-659`），生产路径写入节点 tmp 并返回 preview + 路径；`internal/domain/agents/skills/do-task.md:3` 又让 Niuma 读 `playbook_read`。
- Agent 视角问题：每个 Niuma 开始每个 task 的第一步都会拿到截断信封（preview 512 B）+ 必须用 runtime read/bash 读文件才看到 Brief；多一步且重复，弱模型可能只看 preview 就动手。
- 建议：`task_read` 加 `includePlaybook`（默认 false）或把 Playbook 只留给 `playbook_read`；或为 `task_read` 设更大内联预算并优先内联 Brief/completionCriteria；同步 do-task 文案。
- confidence：medium-high

### AG-11 [P2] `NOT_CAUGHT_UP` hint 仍含内部术语和无效建议（H-13 只删了 `room_enter`）

- 证据：`internal/app/room_say_gate.go:254-258` 一句话里同时给「review details.messages → 再 room_say / 先 room_read」与「wait for a new delivery, ask the CoS to restart this agent, or wait for the delivery envelope or dead-letter resolution to advance the cursor」；`internal/app/agent_guidance_test.go:473-476` 仍固定要求含 "wait for a new delivery / CoS / restart"。
- Agent 视角问题：「等新投递 / 等 dead-letter 解决推进 cursor / 让 CoS 重启」都不是当下可执行动作，Niuma 也没有直达 CoS 的通道，重启不改变已读位置；Agent 可能选择「等」而空转。
- 建议：缩成两步：`details.messages` 是阻塞的新消息（已标已读）→ 决定回复就在同一目标 scope 重发 `room_say`，还有未读就先 `room_read`；去掉等待/重启/内部词；同步测试断言。
- confidence：high

### AG-12 [P2] `task_status` 允许任务自己的 Niuma 直接把 task 置 `done`/`cancelled`，绕过 Handback 裁决，与 do-task/lead-niuma 约定冲突

- 证据：`internal/app/task_tools.go:771-865` 状态可任意设置（无 done 限制）；`internal/app/tools_work.go:121-126` 描述与 enum 含 `done`；`do-task.md:9` 写「不要先把 task 置 done，Leader 批准后 task 自动变 done」；`internal/app/work_decisions.go:105-107` Handback 批准要求 task 为 `in_progress`/`blocked`。
- Agent 视角问题：Niuma 用 `task_status` 置 done（很自然的模型动作）后，Leader 批准 Handback 反而失败（"task must be in_progress …"），issue 的 taskDone 计数也提前变化；工具能力和流程互相矛盾。
- 建议：对任务自己的 Niuma 禁止 `task_status` 设 `done`（返回 BAD_ARG + hint 用 Handback 请求卡），或在描述/schema 写明只有 CoS/Leader 可设 `done`；补测试。
- confidence：medium

### AG-13 [P3] `language: zh|en` 对 Agent 用户界面无任何效果（只写进环境变量）

- 证据：`internal/domain/agents/config.go:98,170-172` 接受/校验 `zh|en`；`internal/app/agent_view.go:418` 只写入 `AG_AGENT_LANGUAGE` env；全仓无其他读取；内置 prompt/skill/工具描述/hint 全是中文（`internal/domain/agents/prompts/*.md`、`internal/app/*.go` registerTool）。
- Agent 视角问题：CoS 按 schema 给英文 Agent 设 `language:"en"`，Agent 仍收到中文系统提示、工具描述与错误；除非 runtime 自行读 env，这个配置是无效承诺。
- 建议：schema/描述注明「仅作为环境变量提示，不翻译内置提示词」，或为 `common.md`+hardRules+工具描述提供英文版本按语言选择。
- confidence：high

### AG-14 [P3] 团队可见文本仍出现 Boss，且 `AGENTS.md:46` 与 `docs/glossary.md:13` 方向相反

- 证据：`internal/app/tools.go:54` `room_say` 写「decision 由请求接收方或 Boss 发」「boss/cos 的 mentions」；`internal/app/tools_work.go:68` `issue_update` 写「CoS/Boss 的 decision 批准」；`internal/app/task_truth.go:384` hint 写「CoS/Boss `agent_start` or UI」；约定见 `docs/glossary.md:13`（Leader/Niuma 的提示词、tool 返回、错误只出现 CoS，不出现 Boss；Boss 的 decision 会 mask 为 CoS），但 `AGENTS.md:46` 写「Hub 提供给团队的内容不能出现 CoS……只有 Boss」，方向相反。
- Agent 视角问题：Boss 语义在团队可见的工具描述/错误里泄漏，与 glossary「团队只认得 CoS」及 mask 逻辑不一致；AGENTS.md 的反向规则会误导后续写提示词的人。
- 建议：工具描述/错误把 Boss 改为 CoS（需要 Boss 的只在 CoS 提示词里说明）；修正 `AGENTS.md:46`；在 `agent_guidance_test.go` 增加团队可见文本不含 Boss 的断言。
- confidence：high

### AG-15 [P3] Agent 可见文本测试只做关键字断言，未验证 schema↔handler 一致性与 hint 可达性

- 证据：`internal/app/agent_guidance_test.go:19-59,158-204,386-487` 仅检查描述/hint 是否包含某些关键字；没有测试验证：每个 schema property 是否被 handler 消费（能抓到 AG-03）、未知字段是否被拒或提示（AG-05）、notice hint 是否进入 `notice_list`/push（AG-02）、非法请求卡片是否在发送时被拒（AG-01）。另：`worker_spawn` schema 把 `prompt` 标 `required`/「必填」（`internal/app/team.go:25-29`），但 `CreateNiuma` 允许空 prompt 并回退 `niuma-default`（`team.go:122-127`），与 `agent_create(role=niuma)` 可选 prompt 不一致，也无测试。
- Agent 视角问题：现有测试只能证明「文案里写了」，不能证明「Agent 读到的内容可用」，H-5/H-6、H-10 类修复容易再次与行为脱节。
- 建议：加轻量 conformance 测试：遍历 `toolRegistry` 核对每个 schema property 在解码 struct 中有对应字段且被测到；断言 notice payload 的 hint 出现在 `notice_list`/push 文本；统一 `worker_spawn.prompt` 的可选/必填事实并修 schema。
- confidence：high

### AG-16 [P3] 部分 Agent 可见 hint 指向 Boss HTTP API / UI 步骤，Agent 用户无从执行

- 证据：`internal/app/agent_tools_m7.go:253-255`「use POST /api/v1/cos (onboarding step 06)」；`internal/app/team.go:299`「ask the boss/cos to raise permissions.maxNiuma」；`internal/app/team.go:81-82`「boss can enable permissions.allowCreateNiuma」；`internal/app/nodes.go:279-281`「start or join an ag-node first (Setup step 05 / Settings → 执行节点)」。
- Agent 视角问题：CoS/Leader 拿到的下一步是 HTTP 路径或设置页步骤，它们都调不了；例如 CoS 明明能用 `agent_update` 改 leader 的 `permissions.maxNiuma`，hint 却先指向 boss。
- 建议：把 Agent 可执行的工具路径放前面并给出工具名/参数（CoS: `agent_update` 改 leader 的 `permissions.maxNiuma`；Leader: 请 CoS 调高），真正需要 Boss 的再写「或请 Boss 在设置里改」。
- confidence：medium

## 已核对良好项

- 工具注册表与文档一致：非测试注册 64 个，`docs/architecture.md:18,76`、`docs/runtime.md:18` 的 64 一致；Claude fallback 64 项有 `TestFallbackPlatformToolsMatchesRegistry` 防漂移（`claude.go:395-420`）。
- `common.md` 工具一览完整覆盖 64 个工具（逐项对照注册表无遗漏），角色限制与 `tools_work.go`/`team.go`/`knowledge_docs.go` 一致。
- H-2/H-3/H-4/H-7(部分)/H-8~H-16 的提示词、skill、描述与权限校验改动均与当前 handler 一致；`TestAgentFacingToolDescriptionsAndHints`、`TestDocumentedRequestCardExamplesValidate` 覆盖了卡片示例的解析与校验（`agent_guidance_test.go:64-123`）。
- 请求/裁决卡片的平铺形状在 `common.md`、`advance-issue.md`、`do-task.md`、`lead-niuma.md`、`talk-to-leaders.md` 与 `room_say` schema 已统一；拒绝须同一条消息带文字理由与 `ValidateDecisionContent` 一致（`rooms.go:135-157`）。
- task owner 角色守卫、不可运行错误区分、`kb_index` 权限、issue 状态 hint、`skill_update.slug` 描述、`room_say` 角色限制描述、`knowledge_*`/`kb_*` 互指均经测试或代码复核通过。
- `token_usage` 权限实现与描述一致（`token_usage.go:149-208`），只统计 token、不出现金额；CoS/Leader/Niuma 分支与 `docs/architecture.md:82` 一致。
- `onboarding_kickoff`、`feature-acceptance` 文档（A-1~A-4、A-6）已按前次结论更新。

## 局限

- 仅静态阅读基线 `ce38abc4`（含部分 git 历史核对前次状态），未启 Hub、未跑 `make check`/`make e2e`/`make verify`，未做真实 Agent 试跑；结论基于代码与文案对照，未经运行时验证。
- 工具描述体积按源码正则统计（UTF-8 字节），未计算各 runtime 实际 tools/list 序列化后的 token 数；运行时是否每轮重发 tools/list 视 adapter 而定。
- 64 个工具未逐一核对 handler↔schema（重点覆盖 room/issue/task/notice/token/agent/worker/knowledge 等高流量面及新加 `token_usage`）；`skill_*`、`settings_*`、`page_router` 状态、OpenCode `platform_` 前缀（H-23）仅抽查，未深挖。
- 前次剩余项（H-7 的「我的任务」、H-18、H-20、H-21、H-22、H-24、A-5、A-7）仍按原状态遗留；本轮新增 AG-01~AG-16 未修复。未触碰 `~/.agent-groups`，未 commit/push。
