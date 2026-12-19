# Hub 协作问题调查与 Frame（2026-12-19 草案）

> 状态：**已落地并部署**（2026-12-19；最新 `v1.0.1-m14fix11`，PR #19/#20/#21/#22/#23；平台 skill 自动发布、rollup 规范、白板多段文本修复、prompt-v7/`room_members`/owner 权限已上线；Mac node 保持兼容的 `m14fix9`，未强制更新）。§1–§2 为当时只读调查证据（描述修复前行为，保留为历史）；决策与落地证据见 §3。
> 对象：Hub 上 leader / secretary / niuma 的多 Agent 协作（房间沟通、需求归属权限、技能与提示层）。
> 观察窗口：2026-12-19 02:51–03:13Z（10:51–11:13 CST）新 leader `young-zoe` · Curious Mason 的房间与需求事件；辅以当前 Hub API/MCP/DB、Mac node 日志、内置 skill/prompt。

## 0. In your own words

我理解 Boss 要的不是马上零散改几句 prompt，而是先把 Hub 上真实发生的协作问题查清楚，再决定下一轮怎么评价和修复：

1. **技能层缺内容**：`managing-up`（与 boss 沟通）没有吸收 `decision-first`（能推断就决定、说明假设、让 user 否决；只有真正卡住才问）和 `in-your-own-words`（先用自己的话复述对方目标与要解决的问题）的内容；Boss 要求把这两段直接补进 `managing-up`。
2. **需求权限偏离预期**：Leader 应当能改“当前没人正在工作（被标成正在工作）”的需求 owner；但实际 Secretary 无法把 `req_...004413` 转给新 Leader，转而用“新建替换单 + cancel 原单”的旧绕行，违背了刚上线的归属流程。
3. **同房多 Agent 不知道有谁、不会主动沟通**：多个 Agent 在同一个房间时，不知道房间成员/角色，也缺少相互 handoff 的规则，只对 `@` 自己的消息反应，Boss 被迫充当路由器。
4. **不会先回复再干活**：新请求/改派到达后，Agent 应该先在房间给出“收到”或自己的理解/Frame，再开始执行；实际会先 `no_reply` 或静默开工，做完才一次性 Handback，Boss 中途看不到反馈。

**先调查清楚这些现象，再 Frame 下一轮观察/验收与候选修复；不能把 Hub 指引缺口简单记成 Leader/Agent 不听话。**

## 1. 调查证据

### 1.1 技能内容缺口

- 仓库内两份 skill 原文：
  - `.agents/skills/decision-first/SKILL.md`：`When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.`
  - `.agents/skills/in-your-own-word/SKILL.md`：`Restate in your own words what you think the user's goals are and what problem they're trying to solve.`（描述写明用于 `/in-your-own-words`）
- Hub 内置 `managing-up`（`internal/domain/agents/skills/managing-up.md`）当前只讲：读 `knowledge/boss/`、判断 boss 需要决策/提问/结论/知会、结论先行、写完回写 boss memory。**没有 decision-first，也没有 in-your-own-words / 先复述理解。**
- 线上 `GET /api/v1/skills/managing-up` 的 body 为 2351 字节；检索不到 `decision first` / `in your own words` / `restate`。它与仓库源文件同源旧内容。
- 默认注入：`managing-up` 在 leader 默认 6 个 skill 中，也是 secretary 的唯一默认 skill；niuma 默认无 skill（见 `docs/collaboration.md` §角色层与 Skills）。
- 发现一个落地注意点：SQLite `seedPlatformSkills` 对已有 DB 只 `INSERT OR IGNORE` 补种缺失行，**不会覆盖已有 `managing-up` body**；改仓库 md 后需要显式更新线上 skill（或迁移），且已运行 session 的 prompt 不会自动刷新（需 restart/新 session 才读取新的 `prompt/system.md`）。

### 1.2 需求归属权限：实际发生了什么

新 Leader room `room_20261219T025133_0c96196e`（Boss + `young-zoe` + `secretary`）消息（作者均为 Hub messages 实际 authorId）：

| 时间 (UTC) | 作者 | 内容摘要 |
|---|---|---|
| 02:53:39 | boss | `@Secretary @Curious Mason`：max_niuma 语义应改为只限制同时运行的 niuma 进程，stop/archive 后应释放名额、允许新建；记得已有一个单 |
| 02:54:06 | secretary | 找到已有单 `req_20261219T004413_bb0295ec`（Smart Peter 名下），未重复建单；把 Boss 新口径写进该单 goal |
| 02:58:37 | young-zoe | `收到。…` 指出原单 owner 是 Smart Peter、无 task；核对实现后分析 max_niuma 计数问题；问“能否把单转到我名下（你 override 或让 Secretary transfer）”；否则不动 |
| 02:59:29 | boss | `@Secretary please transfer to mason` |
| 03:00:31 | secretary | “直接 transfer 做不到：我的需求工具没有改 owner 的能力（刚试过，ownerAgentId 被忽略，owner 仍是 Smart Peter）”；按旧办法新建 `req_20261219T030022_6896d821`（owner=young-zoe）并 cancel 原单 `req_...004413` |
| 03:04:11 | boss | `@Curious Mason 在新单干活吧…从 Frame 开始的吧？`；“Secretary 的需求工具没有改 owner 的能力”也是 bug；**leader 应该能改当前没人正在工作的 req 的 owner 才对（正在工作指被标成正在工作）** |
| 03:12:46 | young-zoe | 首条后续可见回复：Handback（分支/commit/改动）；此前 8 分钟房间无回复 |

审计时间线（`audit_log`）：

- 03:00:22 `secretary requirement.create req_...030022_6896d821`
- 03:00:25 `req_...004413` → cancelled（原单 owner 仍为 sunny-hana）
- 03:02:04 `young-zoe task.create task_...030204_f561f900`；03:02:07 `task.status in_progress`（**早于 Boss 03:04:11 的“直接开始”**）
- 03:12:24 `young-zoe acceptance.submit round 1`；03:12:46 `task.status done` + `room.say` Handback
- 02:59–03:00 间没有成功的 `requirement.transfer` / `claim` / `release`；也没有失败尝试审计。

平台实际能力与政策：

- `requirement_owner` **存在且对 secretary 可见**：用 secretary token 调 MCP `tools/list` 返回 **66** 个工具，包含 `requirement_owner`；schema 有 `requirementId`、`action(claim|transfer|release)`、`ownerAgentId`、`reason`；描述明确 claim/transfer/release 与 in-flight 保护。
- `requirement_update` schema 只有 `title/goal/acceptance/constraints/status`，**没有 `ownerAgentId`**；传入未知字段在 Hub decode 时会忽略（她的“ownerAgentId 被忽略”很可能就是调了 `requirement_update`，而不是 `requirement_owner`）。内置 skill/fixed prompt 目前只有 `platform-model` 提到 `requirement_update` 不能改终态，**没有任何内置 skill/prompt 提到 `requirement_owner`**；只有 `docs/engineering/requirement-ownership.md`、repo Playbook、Hub 项目知识 playbook 写了新工具。失败/拒绝的 MCP 调用不写审计，无法从 Hub 证据确认她具体调用了哪个工具。
- 当前归属政策（`docs/engineering/requirement-ownership.md` §2/权限矩阵）：
  - `inFlight` 定义 = 任一 task `in_progress` **或** `ownerRunning=true`；
  - leader 对“其他 active leader”的需求，即使 **非 in-flight** 也不能 claim/transfer/release，只能找 owner transfer 或 Boss override；
  - secretary 对 non-protected/active-non-inflight 可 claim/transfer/release；in-flight 需求对非 Boss 全部拒绝；
  - leader 只能释放/转交自己的需求；无主/失效 owner 可 claim 给自己。
- 当前 API 实测（约 03:17Z）：
  - 原单 `req_...004413`（owner sunny-hana；cancelled；**无 task**）→ `ownerRunning=true, inFlight=true, inFlightTaskCount=0`；
  - 新单 `req_...6896d821`（owner young-zoe；task 已 done；已提交 acceptance）→ `ownerRunning=true, inFlight=true, inFlightTaskCount=0`；
  - Agent 详情：`sunny-hana`、`young-zoe` 都状态 `running`，`currentTaskId=None`。
  - 即：`ownerRunning` 把“owner 正在跑任意回合/聊天”算成需求被在途保护，导致**没有任务被标 working 的需求也挡 owner 变更**；这与 Boss 的“正在工作指被标成正在工作”预期冲突，也与 leader 应能改“没人正在工作的 req 的 owner”直接冲突。
- 结果：小改动演变为 **duplicate requirement**：新建同标题/同内容单并 cancel 原单，与 repo Playbook“不要为绕开限制新建重复需求/丢历史”的要求相反。即使 Secretary 调用错工具，原政策也可能把她挡在 in-flight 外（取决于当时 owner 是否 running）；因此这是 **政策/工具指引/审计** 多因一果，不应只归为她个人失误。

### 1.3 同房成员与相互沟通

- 房间成员（DB `room_members`）：
  - `room_...0c96196e`（Curious Mason 直聊）：Boss、leader `young-zoe`、secretary —— 3 个 Agent/角色同房；
  - `room_...5f3cac77`（Curious Mason 的办公室）：目前只有 `young-zoe`（新 leader 尚无自己的 niuma；5 个 niuma 仍归 Smart Peter 的办公室，其中 5 个 error/archived 等）；
  - `room_...310a24b1`（Smart Peter 的办公室）：leader + 7 个 niuma 成员（含 archived/stopped 的成员行仍保留）；另一间 Smart Peter 直聊也包含 Boss + leader + secretary；
- 当前 Agent 工具面（secretary `tools/list` 66 tools；leader 同套相关工具）**没有 `room_members` / 查询房间成员的 MCP 工具**：
  - `whoami` 只返回自己的 `agentId/role/displayName/rooms[]`（id/kind/title/status，**无 members**）、当前房间与 boss 直聊 room id；
  - `room_read` 只返回消息 + `latestSeq`，不返回成员列表；`room_say` 只在发送时校验 `mentions` 必须是当前房间成员，不提供名单；
  - `agent_list` 仅 secretary 可调，且是全局 agent 过滤，不是房间成员名单；leader 看不到。
  - 已有 open 需求 `req_20261217T140034_649f790f`「缺少房间类型说明与“当前房间成员”查询 tool」正好记录此缺口。
- 固定 prompt / 内置 skills 没有“如何知道房间里有谁、如何与同房其他 Agent 协作”的规则；只有 `team-delivery` 泛泛说“在团队房间沟通（room_enter/room_say）”。
- 实际 `no_reply` 审计（证明 Agent 实际采用的隐含规则是“不是 @ 我/不是给我的就不出声”）：
  - 02:58:47 secretary：`young-zoe's message asks the boss for a decision ... nothing addressed to @Secretary yet, so I stay silent.`
  - 03:00:01 young-zoe：`Boss 的指令是给 Secretary 的（把单转给我），未点名我；…本回合无需回复，转入后我再开工。`
  - 03:04:51 secretary：`Boss's message is mainly for Curious Mason; I quietly recorded ... and was not @'d, so I stay silent.`
  - 03:12:57 secretary 对 young-zoe 的 Handback：`addressed to the boss; @Secretary was not mentioned, so I stay silent. If asked to create the PR I'd have to explain that I can't …`
  - 03:02:58 fair-emma 等 niuma 对 leader 给另一位 niuma 的催办也一律 `no_reply`（“不是发给我的 Brief”）。
- 结果：同房 Agent 看似“都收到了”，但互相不作为对方的沟通对象；Boss 必须逐个 `@` 才触发动作；Secretary 和 Leader 在同一个需求上各自行动，甚至出现“一个说转不了/新建单，另一个等转入”，没有直接 handoff。

### 1.4 先回复、后干活

- 固定 prompt（`/var/lib/agent-groups-node/agents/young-zoe/prompt/system.md`、secretary 同结构）与内置 skill 都**没有**“先回复收到/理解/Frame，再开始干活”的规则：
  - `managing-up` 只说写之前先想 boss 需要什么；
  - `task-framing` 说要先 Frame，但没规定把 Frame/收到先发回房间；
  - `team-delivery` 说等 Handback，不要反复催；
  - hard rule 只有“assistant text 不会送达；对外只能用 room_say；无需回复时调用 no_reply”。
  - `no_reply` 的语义（“本回合无需回复”）和“只对 @ 我的消息回应”的倾向叠加，容易让 Agent 在正式开工前保持沉默。
- 实际新 Leader 时间线：
  - 02:53:39 Boss 第一次指令；02:58:37 才首次回复（`收到。…` + 分析/提问）——有回复但延迟约 5 分钟；
  - 03:00:01 选 `no_reply`（说未点名）；03:02:04 就创建 task 并 03:02:07 置 in_progress，**没有先发“收到/理解/Frame”**；此时 Boss 还没发 03:04:11 的“直接开始”；
  - 03:04:11 Boss 明确 `@Curious Mason …直接开始，从 Frame 开始的吧？` 后，房间到 03:12:46 都无回复；首条可见输出是 8 分钟后的 Handback（验收/完成报告），中间没有收到确认、理解复述或 Frame；
  - 因而“先回复再干活”不是稳定习惯/规则；Leader 曾有一次回复（02:58）不等于流程被保证。
- 这不是新 Leader 独有：`no_reply` 审计里 secretary、niuma 也按“未被 @ 就静默”；在需要确认/接手/改派时缺少统一的 receipt 规则。

## 2. Frame：Hub 协作问题要看什么

### 2.1 目标与非目标

**目标**：让下一轮进入项目的 Leader / Secretary / Niuma 仅凭 Hub 可见的技能、提示与工具，就能在多 Agent 同房协作中做到：

1. **先响应**：收到新请求/改派/指令，先在房间给出简短“收到 + 我的理解/Frame”，再开始执行；无需回复时才用 `no_reply`。
2. **知道有谁**：能枚举当前房间/团队的成员、角色与在线/归档状态；需要协作时直接 `@` 对的人、向对的人 handoff，不全靠 Boss 路由。
3. **权限符合预期**：需要 owner 变更时，Leader/Secretary 能通过正确的工具完成；只在“正在工作（被标记的状态）”时互斥保护，非 working 需求可改派；不允许再用新建重复单/取消原单绕过；所有成功/拒绝可观察审计。
4. **技能完整**：`managing-up` 吸收 `decision-first` 与 `in-your-own-words`；回复顺序/同房协作规则在 Leader/Secretary/Niuma 的默认指引中可见，而不是只藏在项目知识/文档里。

**非目标**：不重做 Hub 房间/验收 UI 或整体协作产品；不以“换更聪明模型/更凶 prompt”代替能力与指引修复；不在未确认前改生产数据；不把 Hub 指引缺口归咎为 Leader 个人不听话。

### 2.2 观察/评价维度（建议）

| # | 维度 | 在期望中的证据 | 当前缺口 |
|---|---|---|---|
| C0 | 技能完整与同步 | 新 Leader/Secretary 的 `prompt-preview`/`prompt/system.md` 中 `managing-up` 含 decision-first + in-your-own-words；repo/线上 skill 一致 | 两处均缺；seed 不覆盖旧 DB；在线 session 不自动刷新 |
| C1 | 先回复后干活 | 新请求/改派后，先有一条 room 消息（收到/理解/Frame），再出现 task.create/in_progress；`no_reply` 只用于确实无需回复；Boss 不需要追问进度 | 无规则；Leader 先 `no_reply` 后开工、Boss 指令后 8 分钟直接 Handback |
| C2 | 同房成员与相互沟通 | 新 Agent 能说出当前房间成员/角色；需要协作/改派时直接 @ 对方并 handoff；Boss 不需逐个 @ | 无 room member 查询工具/返回字段；`whoami`/`room_read` 不含 members；skill 无规则；审计大量“未 @ 我 → 静默” |
| C3 | Owner/权限符合产品预期 | “正在工作”= 被明确标记的 working 状态（如 `in_progress` task；不是任意 owner 运行回合）；Leader 能改无人在工作的 req owner；in-flight 保护仍生效；Boss override 审计；不产生重复替换单 | 政策规定 leader 不能改 active-other（即使非 in-flight）；`inFlight` 含 `ownerRunning`，无 task/已 done task 仍为 true；Secretary 用错/找不到改 owner 工具后新建替换单并 cancel 原单 |
| C4 | 工具可发现性与可审计性 | `requirement_owner` 在 skill/提示/错误提示中可见；`requirement_update` 不会静默忽略 `ownerAgentId`；成功/失败授权尝试都可追溯 | 内置 skill 无 `requirement_owner`；失败 MCP 调用不入审计；实际调用无法从 Hub 复核 |
| C5 | Rollup/闭环 | 变更按需求/PR/独立复核；技能线上同步后新 session 才会生效，需重启/新 agent 验证；修复以真实场景回放验收 | 目前 duplicate 已产生；技能更新尚无迁移/发布方案 |

### 2.3 候选修复（Frame 后按 Boss 选择推进）

1. **F1（Boss 已明确要求直接做）`managing-up` 原文补入**：
   - 直接加入两段原文/等价规则：
     - **Decision first.** `When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.`
     - **In your own words.** `Restate in your own words what you think the user's goals are and what problem they're trying to solve.`（Boss 用 `/in-your-own-words` 或新指令/纠正时先做）
   - 更新仓库 `internal/domain/agents/skills/managing-up.md` + tests；必要时同步 `docs/collaboration.md` 说明；
   - 线上已有 `skills.managing-up` body 需显式更新（不是 seed 自动覆盖）；重启/新 session/新 agent 后验证 `prompt/system.md` 注入。
2. **F2 需求归属权限纠偏**：
   - 与 Boss 确认“正在工作”的精确定义：建议**只按明确工作标记**（如 `in_progress` task / 显式 working/currentTask），**不把 owner 仅因运行/聊天算 in-flight**；
   - 允许 leader 对“没有正在工作”的 req 改 owner（至少 claim 给自己 / transfer；范围由 Boss 定），secretary 保持改派能力；in-flight 时仍保护，Boss override 保留并审计；
   - 修正 `inFlight` 投影/guard/文档/tests；必要时更新 `requirement_update` 错误提示/未知字段行为；在 skill/prompt 中补 `requirement_owner` 使用说明；
   - 禁止/阻止“新建重复单 + cancel 原单”的绕行（流程/提示/必要时重复检测）；明确现有 duplicate `req_...6896d821` 与原 cancelled `req_...004413` 怎么收口（不擅自清理）。
3. **F3 房间成员可见 + 同房协作规则**：
   - 提供成员查询：新增 MCP（如 `room_members`/扩展 `whoami`/`room_read` 返回当前房间成员：agentId/name/role/status；是否含归档/在线状态待定）；覆盖已有 open 需求 `req_20261217T140034_649f790f`；
   - 在 `managing-up` / `team-delivery` / 固定协作流程中写清：开始协作前确认房间成员；需 handoff/改派/催办时直接 `@` 对的人，不只等 Boss @；`agent_list` 的权限/范围随角色明确；
   - 设计安全边界（成员可见范围、是否暴露归档成员；不泄露 token/私密）。
4. **F4 先回复后干活规则**：
   - 在 Leader/Secretary/Niuma 可见的固定层级/skills（`managing-up`、`team-delivery`、`task-framing`、hard/协作流程）加入：
     - 新请求/改派/纠正到达 → 先发一条简短 `room_say`：“收到（+我的理解/Frame/下一步）”；再 `task_create`/开始执行；
     - `no_reply` 只用于确实无需对外回复（纯告知/非我事项），不能用于“我要开始干活了所以不回复”；
     - 长任务中里程碑 Handback/Rollup 仍按 Playbook。
   - 用真实消息回放/新会话抽查验证（先回复时间 < 开工时间；Boss 无需追问）。
5. **F5 可观测性与流程**：
   - 失败/拒绝的 MCP 权限尝试可审计（至少 requirement owner/guard），避免“她到底调了什么”不可查；
   - 技能更新走明确变更（repo + 线上数据/迁移 + 重启验证）；更新 Playbook/项目知识；对现有 `bb0295ec`/`6896d821` 的重复/取消状态给出收口决定。

### 2.4 需要 Boss 拍板的问题

1. **“正在工作”的定义**：是否同意从 `in_progress task OR ownerRunning` 改为“明确标记的工作（如 task in_progress；其它显式 working 状态）”，不再因 owner 仅 running/聊天而锁归属？是否允许任何 leader 对非 working req 执行 `claim/transfer`（目标 self 还是任意 active leader），还是只允许 secretary/Boss 改派？
2. **F1 文本与范围**：直接写入 `decision-first` + `in-your-own-words` 两段原文是否按英文原文照搬，还是同时加中文释义？是否同时把“先回复后干活”写进 `managing-up`（还是放固定协作流程/`team-delivery`）？
3. **F3 成员名单形态**：扩展 `whoami`/`room_read` 还是新增 `room_members`？给所有成员还是仅某角色？包含归档/offline 成员吗？
4. **现有重复/取消单**：保留当前 `req_...6896d821`（新 owner young-zoe）与 cancelled `req_...004413`，还是后续做一次受控合并/重开/说明？不擅自改生产数据。
5. **线上生效方式**：`managing-up` 直接改线上 skill 后，是否允许重启/新建相关 agent/session 使新 skill 生效？现运行 session 不会自动刷新。

### 2.5 下一步（Frame 确认后）

1. 以 F1（技能原文补入）作为直接最小修复；先更新仓库+测试，再按授权更新线上 skill/重启验证。
2. 为 F2–F4 分别建/更新 Hub 需求（或合并到已有 `req_...7e6bf7c6` / `req_...140034` / 新需求），写明 owner、验收与回放证据；
3. 用一次新会话/新 Leader 的真实消息回放验收 C1–C4；无权限/行为偏差分别归因 Hub gap / Leader gap。

## 3. 决策与落地（2026-12-19，Boss `/decision-first`）

- **“正在工作”/`inFlight`**：只按被明确标记的工作（`status=in_progress` 的 task）判定；`ownerRunning` 仅展示/审计，不再算 in-flight、不触发保护。PR #20（`inFlight` + owner 权限纠偏）已合并 `0215816`；PR #19（macOS keychain 修复）已合并 `b13a73d`。
- **owner 权限**：非 in-flight 需求（含 active-other / unowned / stale）leader 可 claim（归自己）/transfer（active leader）/release，secretary 可 claim/transfer/release；in-flight active-other 仅 owner 本人或 Boss override，非 owner leader/secretary 对 7 个 MCP 工具继续 FORBIDDEN；`requirement_update` 收到 `ownerAgentId` 明确 BAD_ARG 提示用 `requirement_owner`（不再静默忽略）。A1 验收契约/不自动清理现有 duplicate/cancelled 数据不变。
- **技能/协作规范（F1/F3/F4）**：PR #21 已合并 `8616267`（`managing-up` 两段原文、`prompt-v7` 先回复后干活、`room_members`/`whoami` 成员可见、peer 协作/`requirement_owner` 指引、工具面 67；reviewer 确认 40 E2E/merged-tree 验证，team-ui 失败为预存 race，已另开单）。线上 `skills.managing-up` 已显式同步（备份 `hub-pre-managing-up-20261219T042831Z.db`）；restart idle leaders/secretary/niuma 后 `prompt/system.md` 与 `/prompt-preview` 均验证 `prompt-v7` + `Reply first, then work` + `room_members` + `decision-first` + `in-your-own-words`；MCP 实测 67 工具含 `room_members`。
- **文档同步**：`docs/architecture.md`/`docs/collaboration.md` 旧 inFlight 描述已随 PR #21 更新；Playbook 与 Frame 已更新；Hub 项目知识 `playbook.md` 已同步为 v2.2（10945 bytes，含 owner 改派/先回复/room_members/prompt-v7/keychain 口径）；PR #19 低优先 docs/注释 follow-ups 仍留 backlog。
- **部署/验证（2026-12-19 12:29–12:36 CST）**：构建并部署 **`v1.0.1-m14fix9`**（Hub/VM node/Mac node 全部 m14fix9；Mac node 12:32:46 自动更新成功，清理旧重复 `caffeinate` helper，保留单个）；Hub/VM/Mac node 在线兼容；无残留 `git-credential-osxkeychain`/`git-remote-https` 进程；`prompt/system.md` 已切换 prompt-v7；owner 投影实测无 task/已完成 task 的需求 `inFlight=false`（`ownerRunning` 仅展示）；5 个 error niuma 已依次重启恢复 idle 并加载 prompt-v7。现有 `req_...004413` cancelled 与 `req_...6896d821` 保持不改（产品/运维后续决定）。
- **Rollup 规范（2026-12-19 13:15 CST；`b863b37`）**：默认改为“按任务状态，不写过程账”——一行一个任务/需求（状态 + 变化/下一步），再列阻塞与需 Boss 动作；不铺 commit/SHA/命令/日志/证据全集（链接即可）。写入 `managing-up`、`team-delivery`、`feature-acceptance`、Playbook；线上 skills 已同步（备份 `hub-pre-rollup-20261219T051549Z.db`），重启 idle leader/secretary 验证；随 m14fix10 进二进制。
- **平台级 skill 自动发布（PR #22 / `f94b1aa`；`req_...57b4a736`；review-skill-publish APPROVE WITH FOLLOW-UPS）**：平台 skill 更新 body/name/description/enabled/rename 生效后自动发布到现有非归档且 `config.skills` 选中的 agent（不改配置）；**硬安全规则：只对 idle 选中 agent Stop→Start 热更（保留 session）；running/starting/stalled 绝不触碰，记 deferred，下一次显式 restart/Stop→Start 生效；stopped/error/created 下次 Start；archived 跳过；未选中不动**。defaultSelected-only/新建/删除平台 skill 不追溯；非平台 skill 原行为不变。`skill.publish` 审计（eligible/hotReloaded/deferred/skippedArchived/failed/warnings）；单 agent 失败不回滚保存。独立复核 `make check`/全量 go test/race 焦点通过，无阻断；跟进 `req_...cf151e49`（TOCTOU、异步/取消、审计/测试）。
- **部署/验证（2026-12-19 14:00–14:02 CST）**：构建 `v1.0.1-m14fix10`（`f94b1aa`，含 rollup `b863b37` 与已合并 PR #15），等所有 agent idle 的窗口后部署（sunny-hana 14:00:40 转 idle；14:00:47 部署，14:02:24 完成；避免打断进行中回合）。Hub/VM 内置 local execution node `m14fix10` 在线；Mac 独立 node 保持兼容 `m14fix9`、未随 Hub 重启。14:08:24 手动触发 Mac node.update 下载 10min 超时失败（14:18:24，未安装/未重启）；14:18 已撤掉多余 `node-dist/m14fix10`（备份 `node-dist-v1.0.1-m14fix10-20261219T062725Z`），Mac `updateAvailable` 清除。VM 上 agents 因 local node 子进程随 Hub 重启而停；14:25 收到投递 auto-wake `young-zoe`/`secretary`（session 保留）。备份 `data-20261219T060047Z.tgz`（460M）。
- **Hub/Node 更新边界（2026-12-19 补）**：Hub 更新不要求 node 更新；兼容范围内远端旧 node（如 m14fix9）可继续连 m14fix10。`deploy.sh` 只重启 Hub，不发送 `node.update`；只有显式 `POST /api/v1/nodes/{id}/update` 才下载/安装 node 更新。Hub 重启会重启由 Hub 拉起的**本机 local execution node 子进程**（VM 部署的 node 即本机子进程，日志 `local execution node started`），其 agents 停止、下一次投递 auto-wake；独立远端 node 不受影响。Hub-only 发布跳过 `make node-dist`/node 更新；只有 node 二进制/契约变更时才发布 node-dist 并在空闲窗口逐节点更新（更新会 re-exec node，影响该 node 的 agent，进行中回合会被打断）。
- **05:14–05:30Z 事故与 SSE 排查**：Boss 05:14:48 消息 `delivery seq43` 05:14:49 已 applied；lead 05:16:09 为加载 skill 误重启 running 的 Sunny-hana，打断回复，05:28:20 @ 后 05:28:36 恢复。SSE 实测 Caddy→client 实时事件 0.86–2.19s、无压缩缓冲；不是 SSE/刷新问题。教训：绝不重启 running；平台发布硬规则只 idle 热更。前端 SSE 实时/重连 E2E 缺口 `req_...30eac4d5`（另跟踪）。
- **文档**：`docs/guide/boss-usage.md` 非平台自建技能文案已改“需显式启动/重启（不自动打断）”；项目知识 `playbook.md` v2.4（16915B）新增**需求讨论与开做**（当前需求单 + Leader 房间；结论回写 goal/acceptance/constraints；不加 Hub 卡/状态/Boss 确认）与**验收交付标准**（最少验收包：逐条验收 + preview/复现步骤 + 图片如有；无则文字验收结果）；后续需求 `req_...cf151e49`（平台发布收尾）/`req_...30eac4d5`（SSE 测试）。
- **白板多段文本修复（2026-12-19 16:14 CST；PR #23 / `a59eed5`；`req_...275ddf5c`）**：`whiteboard.Parse` 改为只按 `^blockid` marker 分块、保留块内空行；`board_read`/`block_read` 恢复已有 Frame 正文（实测 `93e8d135`/`ec32ff06`/`887ab61f` 板页 438/439/544 字，含 `## 结果/范围`），无需迁移/重写旧文件。reviewer `APPROVE WITH FOLLOW-UPS`；review 的 make check/go tests 通过（一次预存 `internal/runtime` host.pid 时机 flake，单测/复跑通过）。随 `m14fix11` 上线（Hub-only，未发 node-dist）；Mac 保持 `m14fix9` compat。
