# Agent Groups 项目运行手册（v3.3）

2026-12-21 · 项目负责人 Mellow Lucy 修订 · canonical v3.3（仓库唯一规范源）· 适用于日常需求、缺陷、自举和工程整改

> **真源与同步**：本文件是 Agent Groups Playbook 的唯一规范源；合并了仓库试行版 1 与 Hub 项目知识 Playbook v2.4（2026-12-19）的全部规则。Hub 项目知识 `playbook.md` 由 `go run ./scripts/livecheck playbook-payload` 生成（正文 + source_commit/sha256 provenance），**不要手工改线上**；漂移校验 `go run ./scripts/livecheck check`（见 [guide/live-sync.md](../guide/live-sync.md)）。

**每个需求由一位 Leader 从接单负责到验收。每个可合并的改动有一个作者、一位独立复核人和一份对应提交的验证记录。** Boss 看结果、做取舍、授权高风险操作。团队自行组织实现、验证和交接。

## 1. 每轮先决定交付什么

项目目标是让 Boss 能把工作交给跨 Runtime、跨节点的团队，持续看到进度并验收结果。每轮优先保护一条完整路径——发出请求、收到任务、持续执行、交回可读取的成果、验收并能找回记录。自举时团队也用这条路径开发 Agent Groups。

| 次序 | 选择标准 | 负责人怎么做 |
|---|---|---|
| P0 | 数据或凭据风险、主干不可交付、协作主路径中断且无安全绕行 | 暂停受影响的合并和发布，指定一人协调恢复，先核实影响 |
| P1 | Boss 本轮要验收的结果，或直接阻止该结果的工程问题 | 写出一句可演示的结果，先排最早能验证风险的任务 |
| P2 | 其余优化、探索、未证实的抽象 | 留在需求池，写明何时值得重评 |

这是跨需求排序。整改表内的 P0/P1 用于同一整改目标内部排序。每轮只选一个主结果，保留一席解决当前最昂贵的回归或交付障碍。只有一席时先保主路径，将回归测试纳入同一交付。插单时写清替换哪项、停在哪个 SHA、由谁恢复。优先级冲突由 Boss 定夺。

**开工前先认领**：每项工作先认领：记录任务／需求 ID、基线 SHA、唯一执行人、写入文件、前置 PR。一个文件同一时刻只有一名写入者；需要多人改同一文件时先拆 PR。

**风险分级（先定级再开工）**：
- 低风险（文档、UI 细节、孤立校验）、可独立回退 → 优先做；
- 中／高风险（投递 delivery、权限、会话恢复、数据格式）→ 先有行为测试，再重构；
- 需要改变既有权限、数据格式或重放保证的 → 另开决策项，不顺手改。

- 一次改动 = 一个 worktree／分支 = 一个 PR；不混多个需求。
- 修 bug 必须带回归测试：拒绝路径验证无副作用，成功路径验证提交后事件。

**架构决策底线**沿用 [AGENTS.md](../../AGENTS.md) 与[架构总览](../architecture.md)（早期架构评审初稿已归档，见[历史资料](../history.md)）。保持单二进制、模块化单体和 SQLite。Hub 提供协作能力，Node 承担执行，组队与汇报规则留在指引。新增 Runtime 必须每 Agent 常驻，禁止单轮 CLI 回退。要改变权限、存储格式、消息重放语义或跨端协议，先在需求里写下现状、候选方案、兼容窗口、失败影响和回退方式，经独立架构复核与 Boss 决策再实现。

## 2. 谁决定，在哪里留记录

| 角色 | 责任和边界 |
|---|---|
| Boss | 确定产品目标与冲突取舍，验收可见 UI 和产品行为。决定授权、额外模型成本、正式数据操作、发布与回滚 |
| 项目负责人 | 排序、指定需求 Leader、协调共享文件与测试资源、确定合并顺序、主持事故和复盘。可以兼任 Leader |
| 需求 Leader | 在授权范围内拆分、分派、排障、组织复核、提交验收和关闭需求。作者兼任 Leader 时另找复核人 |
| 执行人（含 niuma） | 独占约定写入范围，交代码、测试、证据和回退办法。扩大范围前先更新 Brief |
| 独立复核人 | 对照最初验收标准检查结果，有权退回。外部架构意见交 Boss 转达，外部评审不直接派工或操作节点 |
| 获授权的集成人、发布人 | 分别负责合并和环境变更。合并权限不含发布权限 |

Hub 需求保存目标、边界、决策、状态和验收结论。先查重，重复项指回原单。房间记录协作，重要决定回填需求。GitHub 分支和 PR 保存代码与检查证据，双向引用需求 ID。仓库保存可复用规则，节点账号、当班人员和实例差异放项目知识。若 Hub 不可用，先在可用渠道保存脱敏时间线，恢复后由 Leader 补登并查重。

**真源与追踪**：产品问题／需求一律登记为 Hub 需求（goal／验收／约束），不重复开 GitHub issue；GitHub 只用于代码协作（分支 `req/<需求ID>-<slug>`，PR 描述引用需求 ID + 证据）；需要外部贡献或公开 issue 时，再开 GitHub issue 并与 Hub 需求互链。决定与背景写进需求白板／房间，不只留在聊天里。

## 3. 一张需求怎么走完

下表是交接约定，可直接写在需求白板上。沿用[协作术语](../glossary.md)，无需修改 Hub 状态机。

**开工前先确认归属与在途（2026-12-19 更新；owner 权限纠偏已并入 main `0215816`）**：Leader 写 Frame/派活前，先看 `requirement_read`/列表里的 `ownerAgentId`、`ownerStatus`（active/left/archived/none）、`ownerName`、`ownerRunning`、`inFlight`、`inFlightTaskIds/Count`。**`inFlight` 只按被明确标记的工作判定：存在 `status=in_progress` 的任务**；`ownerRunning` 仅供展示/审计，不再把 owner 仅 running/聊天算在途，也不触发保护。`owner` 为空、自己、或 `left`/`archived`/悬空旧 owner：可领取/认领；**其他 active Leader 且 in-flight（有 `in_progress` 任务）**：非 owner Leader/Secretary 不得领取、开工或提交验收。**非 in-flight 的需求（包括 owner 是其他 active Leader 但无 `in_progress` 任务）**：Leader/Secretary 都可用 MCP `requirement_owner` 改归属——Leader 可 `claim` 归自己、`transfer` 给 active Leader、`release`；Secretary 可 `claim`/`transfer`/`release`（目标须现存、未归档 Leader）；no-op 不改 `updated_at`/不写审计。`requirement_update` 不改 owner；若传 `ownerAgentId`/`owner_agent_id` 会返回 `BAD_ARG` 并提示改用 `requirement_owner` 或 Boss override。**in-flight（存在 `in_progress` 任务）且 owner 是其他 active Leader** 时，非 owner Leader/Secretary 对 7 个 MCP 工具（`requirement_owner`、`requirement_update`、`task_create`、`task_update`、`task_status`、`task_assign`、`task_note`）默认 `FORBIDDEN`，错误带 owner/在途原因与 hint；owner 本人、task-owning niuma 可继续；白板写入不在该守卫范围（仍按 board 权限与 `board.*` 审计）。**唯一例外是 Boss 明确许可**：Boss（或经其指示的 Secretary）调用 `POST /api/v1/requirements/<id>/owner`，必填 `ownerAgentId`（显式 `""` 表示释放）、`reason`、`scope`，写 `requirement.owner.override` 审计；用 `GET /api/v1/requirements/<id>/owner/audits` 查审计。无主/旧 owner 需求在 claim 前不受 in-flight 守卫保护（先 `requirement_owner` 再编辑/`acceptance_submit`）；归档/离开不会自动清 owner。不要为绕开归属/权限限制新建重复需求并 cancel 原单；被 in-flight 挡住时找 owner 或 Boss，不新建重复单；UI 只有状态/警告/审计提示（无操作按钮），操作走 MCP/HTTP；`scope` 为必填自由文本。

| 阶段 | 负责人交付 | 放行条件 |
|---|---|---|
| 收件 → 可排期 | Leader 写 Frame | 说明谁在什么场景得到什么结果、怎样证明、本轮排除什么、还有哪些未知 |
| 可排期 → 执行 | Leader 考虑 Swarm，给每项写 Brief | 前置已满足，作者、复核人、写入范围、基线、检查和交回时点明确 |
| 执行 → 待复核 | 作者交 Handback | 指向具体 SHA 和可访问证据，列出未测范围。失败或缺资源时走第 6 节 |
| 待复核 → 可合并 | 复核人给出通过或退回理由 | 逐条对照 Frame，核对反例、兼容和回退。退回时指明哪一条未满足及复查方法 |
| 可合并 → 已合并 | 集成人核对最新主干并合入 | 记录合并 SHA 和主干验证。失败即冻结受影响的后续合并 |
| 已合并 → 已验收 | Leader 写 Rollup | 工程项有复核结论。产品项有 Boss 对指定版本的确认。自举上线项另需目标环境实证 |

文档或调查可直接交可复查的成果，省去无关的部署阶段。需要上线的任务在合并后保留“待发布”，上线后保留“待验收”。Boss 退回时沿用原需求，写清差距，新增范围另立关联需求。

### 需求讨论与开做（2026-12-19 补）

需求讨论和结论直接落在**当前需求单**：不另建“对齐卡”，不加需求状态或“必须 Boss 确认”的按钮。

- 讨论在现有 Leader 房间进行；Leader 把结论回写需求单的「目标 / 验收标准 / 硬约束」字段（`requirement_update`）。没回写需求单的聊天结论不算定稿。
- 开工前 Leader 要能说清：目标场景；本轮做/不做；可判断的验收标准；已定方案/约束与真正待确认项。说清即可开做，不需要 Boss 再点一次确认；需要 Boss 定的（产品目标/范围/验收口径/方向取舍）在需求单或房间问，Leader 可先给推荐默认；技术细节按 decision-first 自定并写回。
- 先澄清，再建执行 task / 发 Brief；不得先在聊天或白板里说、先派活，事后补需求单。
- 讨论结论是不可做、无价值或重复：写清原因并取消/关闭需求；暂缓的写原因和重评条件，不留无说明的 open。

### 并行时的具体规则

- 一人同时主写一项，一个可独立回退的改动对应一个 worktree、一个分支、一个 PR。分支如 `req/<需求ID>-<slug>`。登记文件、共享端口和测试数据目录，冲突由负责人先排顺序。
- 有接口依赖时先约定输入、输出、错误和一对成功/失败样例。下游可用样例先写测试，真实联调通过前不能宣称完成。共享文件由一人整合。
- Brief 发出后等 Handback。只在约定时间到达、风险变化或收到求助时介入。交接换人时交出分支、SHA、未提交内容清单、最后通过的检查和下一步，接手人确认后再转移写入权。

### 交接、验收与 PR 门禁（2026-12-18 补）

- **Handback 必达 Leader**：**Hub m14fix8 起** office 中由 niuma 成员发出的消息（含 `mentions=[]` 的 Handback）由 Hub 可靠投递给该 office 的 Leader 并唤醒（不受 Leader 当前 site 影响；不改 site、不新增成员/角色；合批/去重/seq/ACK/replay 沿用）。**不再需要 `@Leader` 兜底**；`@Leader` 可保留为提醒，但不是送达前提。未 flush 批次遇 site 变化不丢；仅旧 site 消息及该批次 `system`/notice 标记沿用旧 `dropAgent` 语义丢弃（pending notices 仍由投递刷新从 DB 重载）。archived/stopped leader 仍由终态路径失败（`agent is archived/stopped`，无发送/唤醒），不改变角色边界。若 Leader idle 仍长时间无投递/唤醒，按事故核对 delivery 与节点通知，不要假设 Handback 没发。
- **验收前必须有 PR + 同 SHA 证据**：`acceptance_submit` 前必须已 push 远端分支并开 PR（PR 链接写进 task/验收证据），**且 PR 必须无冲突（mergeable / mergeStateStatus clean）**；有 conflict 先解决、rebase 到最新 main 并重跑受影响检查，再提交验收。并在**确切的同一个提交 SHA** 上给出适用检查结果：`make check`（G3 起已含 web `pnpm test:unit`/`pnpm typecheck`）、UI/流程 `make e2e`、发布候选 `make verify`。只交本地分支、未 push、无 PR、有 conflict 或“未验证”不得提交验收；缺一项先补齐。Boss 若明确豁免，必须记录原因/范围；不得默认绕过。Hub 的 `acceptance_submit` 硬校验落地前，Leader 按本段自查、复核人核对后再交。
- **验收后自动收尾**：需求 `accepted` 后负责 Leader 不等 Boss 催，自动完成 rebase 最新 main → 重跑受影响检查 → 合并 PR → 汇报合并 SHA/部署需求；需部署时按第 7 节取得 Boss 授权。验收通过只代表代码/证据通过，不等于生产已上线。合并前若 main 有他人未合改动，先确认冲突风险。
- **验收入口（2026-12-19 晚 H4 后）**：Boss 在 `/acceptances`「待验收」列表直接通过/打回/标记替代（`POST /api/v1/acceptances/{id}/approve|reject|supersede`）；Leader 页面是单一 Leader 房间，不再有 `Leader 房间 / 验收` tabs 或验收房入口；旧 `/leaders/<leaderId>/acceptance`（含 `?room=`）与 `/rooms/acceptance/:id` 重定向到 Leader 直聊。验收责任/证据标准、验收记录与审计不变；历史验收房只作记录，不再有 UI 入口。

### 验收交付标准（2026-12-19 补；沿用现有验收卡，不加 Hub 字段或强制校验）

Boss 的体验验收以“能否据此直接判断”为标准；Leader 在现有验收卡/验收消息里提交最小验收包：

- **改了什么 + 逐条验收**：一句话结果；对应需求的验收点逐条标「通过 / 未通过 / 未验证」，各带证据或说明。
- **可验证入口**：优先 preview 链接或可复现步骤；有截图/图片则附；**没有 preview 或图片时，给出文字验收结果**（复现步骤、实际结果、未实测范围）。
- **版本与检查**：PR/commit SHA，以及该 SHA 上跑过的检查（命令与通过/失败/跳过数）；批量验收注明 batch 候选 SHA 与各 PR 的关系，不拿 batch e2e 冒充单 PR 同 SHA 证据。PR+同 SHA 要求沿用上文。
- **独立复核与遗留**：有代码/行为改动时写 reviewer、结论（通过/有条件/退回）和未解决的 follow-up；剩余风险/未验证/回退一并列出。
- 证据避免原始长日志/全量 diff，给链接或关键内容；SHA/分支变化后旧证据过期，需重交。Boss 豁免缺项须记录原因与范围；没有证据或明确写“未验证”的项不能算已通过。
- **验收分两层**：工程验收 = 负责 leader 核对同一 SHA 的证据（测试输出、lint、e2e、截图说明）；boss 验收 = 可见 UI 变化与产品行为变化必须交 boss，验收通过前需求不关闭。需要独立 review 时，尽量用与作者不同模型家族的模型；没有别的家族可用时说明，并依赖独立证据。

**当前示例（2026-12-20）**。W1、R1、A1、G2、E1、N1 已合入 main 并有复核记录；**G3 本地验证入口已落地**（`make check` 含 `pnpm test:unit`，`make verify` 串联 check → contract → race → distributed → e2e；见 [ci.md](ci.md)）。尚未完成的是 **G1 自动回归 CI、发布工作流接入 `make verify`/同 SHA 门禁**，以及 W3/R2–R4/A2/N2/N3 等后续（见 [self-bootstrap-case.md](self-bootstrap-case.md) §7 与 [改进计划](improvement-plan.md)）。仍以独立复核 + 确切 SHA 证据合并，不用“首轮结束”作为放行。

### 验收卡内容与验收环境（2026-12-21 补；Boss 指示）

- **需求 : 验收 = n : 1（2026-12-21 Boss 补）**：一张验收卡可对应多个需求（`requirementIds`，兼容单 `requirementId`）；卡片、`/acceptances` 待办 inbox、验收详情展示全部对应需求；通过时所有关联需求 `accepted/closed` 且任务收敛，打回时关联需求回到可继续状态并保留原因/审计。Hub 功能单 `req_20261221T070639_b9538eaf`。
- **打回后可以重新再提（2026-12-21 统一认知；Boss 纠正：复用同一张旧卡）**：验收被打回后需求回到可继续状态，Leader 修复后再次调用 `acceptance_submit` 重新提交；待验收期间同需求集合的再次提交更新同一张验收卡（内容/round）；**打回后重新提交复用同一张已打回的旧验收卡**——同一 message id/acceptance id 原地回到 pending（round+1、内容/证据/showcase 步骤更新，上一轮打回原因不再显示，历史审计保留），不新发卡、对话流不新增重复卡；Boss 在同一张卡上再次裁决。`/acceptances` 仅显示当前 pending 待办。
- **验收可以直接关闭；撤回 = 关闭（Boss 2026-12-21 确认）**：现有 `acceptance_withdraw` 即「关闭验收」（当前由提交验收的 Leader 操作）：验收卡原地显示「已关闭」，关联非终态需求回到可继续状态（有其它 pending 卡则保持 accepting），`/acceptances` 待验收待办移除，写 `acceptance.withdraw` 审计；关闭后再次 `acceptance_submit` 会新开一张验收卡（新 message/acceptance id、round+1），不沿用已关闭旧卡。
- **验收卡内容（当前项目约定）**：① **对应需求（可多个）** ② 功能简述 ③ PR 与验收环境链接（含 commit SHA）④ showcase 步骤。
  - 「对应需求（可多个）」是 **Hub 平台功能**（需求单 `req_20261221T070639_b9538eaf`：n:1 需求-验收关系，验收卡支持关联 1..N 个需求并在审批时正确处理），不是单个项目约定；
  - 功能简述、PR/验收环境链接、showcase 步骤属于当前项目约定（项目知识 `acceptance/card-convention.md` 同步记录）。
- **验收环境是 showcase**：每个待验收需求的 preview 环境必须按该需求准备初始数据和指定的真实 agent runtime；Boss 点开 URL 直接看到最终效果并按 showcase 步骤交互验证，不要求 Boss 自己从头造数据，也不能只是静态 mock 壳。构建/部署在 Hub 侧隔离容器（不碰生产）。需求单 `req_20261221T070418_4abac233`。
  - **豁免**：纯文档改动（如 `docs/engineering/playbook.md`、说明文档）不要求验收环境，写清改动内容与链接即可；代码/功能/行为改动没有 showcase 验收环境不得提交验收。
- **验收卡在对话流**：期望流程是 Leader 提交验收卡后卡片直接出现在对应 leader 房间对话流，Boss 在对话流卡片上点通过/打回；`/acceptances` 只作待办 inbox。当前实现仍是独立验收房 + 待验收队列入口，由 Hub 需求 `req_20261221T070009_cc70193d` 跟踪改造。
- **通过结果回到房间**：Boss 点击通过后，系统应以 Boss 身份在对应 leader 房间自动发一张可见的验收通过卡片（保留 inbox notice；幂等；失败不阻断验收落库），由 Hub 需求 `req_20261221T064840_36e445f8` 跟踪。

### 协作回复与房间成员（2026-12-19 补；prompt-v8 / m14fix11）

- **先回执，再干活——leader 与 niuma 同样适用**：收到需其行动/回应的消息（新请求、Brief/任务、改派、纠正、评审/验收反馈、直接提问）后，尽快先在当前房间用 `room_say` 回一条“收到 + 用自己的话复述理解（own-words / in-your-own-words）+ 下一步（必要时 Frame）”，再建 task / 开始执行。不得静默开工，不得用 `no_reply` 跳过应收到的回执；`no_reply` 只用于纯通知/无关消息，不为这类消息刷无意义回执。
- **working/thinking 指示**：agent 开始干活时 Hub 在其当前房间投影 working/thinking 指示（仅状态；不写 messages/DB 历史、不是聊天消息），它不能替代回执；回执仍由 prompt 行为保证（Hub 不自动替 agent 发回执）。
- **先看同房有谁**：协调 / 交接 / 催办前先调 `room_members`（默认当前房间；仅房间成员可查，返回角色、显示名、agentId 状态；归档/left 如实显示）或 `whoami.currentRoomMembers`；用 `room_say` 点名相关成员的 `agentId` 直接沟通 / handoff，不默认让 Boss 逐 @ 转达；涉及自己角色 / 工作 / handoff 的消息即使没 @ 也应回复，无关消息可 `no_reply`。
- **技能与 fixed L0 已更新**：固定协作流程（prompt-v8）含 ack-first（leader+niuma）、own-words/next-step、no_reply 边界、working/thinking 状态说明与 task-by-task Rollup；`managing-up` / `task-framing` / `team-delivery` / `platform-model` / `review-practice` 同步 ack-first 提醒（`managing-up` 仍含 decision-first 与 in-your-own-words 原文）。线上 skills 由 `scripts/livecheck` 检查/同步；旧 session 需重启或新 session 才加载 prompt-v8。

### 平台技能更新自动发布（2026-12-19；m14fix10）

- **平台 skill 更新自动发布**：`createdByKind=platform` 的 skill 更新 `body`/`name`/`description`/`enabled` 或 rename 生效后，Hub 自动发布给现有非归档且 `config.skills` 选中该 id 的 agent（leader/secretary/niuma 均适用）；**不改 agent 配置/skills 选择**。`defaultSelected` 变化、新建/删除平台 skill 只影响新建或显式选择，不追溯现有 agent；非平台（leader/secretary/boss 自建）skill 不自动发布/热更。
- **硬性安全规则（禁止打断进行中的回合）**：只对 `idle` 的选中 agent 立即 Stop→Start 热更并保留 session；`running`/`starting`/`stalled` 绝不 Stop/Start/重载，保持原状态/会话/运行中 spec，记 `deferred`，下一次显式 restart/Stop→Start 生效；`stopped`/`error`/`created` 不自动启动、记 `deferred`，下一次 Start 生效；`archived` 跳过；未选中 agent 不动。发布不会随后台/回合结束自动补热更，需显式 restart/Start。
- 禁用期间改内容/改名不触发热更，重新启用时一起发布；rename 先沿用既有 config 引用 old→new 再热更。审计 `skill.publish`：actor、`skillId`、`oldId`、`changed`、`eligibleAgents`、`hotReloaded`、`deferred`、`skippedArchived`、`failed`、`warnings`；单 agent 热更失败只记 warning/failed，不回滚技能保存，下次 Start 用新内容。无 schema/API 形状/prompt 版本/工具数变更。

## 4. 新执行人首次开工

0. **先验收项目 Playbook（开工前置）**：先读当前项目 Playbook（`docs/engineering/playbook.md`、项目级指引与项目知识），逐项判断它是否真实存在、与当前仓库/流程一致，以及是否足以支撑本轮的 **Frame / Brief / Swarm / Handback / Rollup**：目标与验收、谁决定、写入边界与 worktree、测试与质量门、独立复核、阻塞与升级、发布与数据边界。缺项、过期或只有空模板时，Leader 先向 Boss 提出具体补全建议（缺哪节、谁补、何时生效），不要靠口头默契或静默自创流程；可先用低风险小需求验证，但把 Playbook gap 单独记录并在 Rollup 报出。**本条不追溯既往；从生效后的下一轮/下一位 Leader 开始执行。**
1. 在自己的节点检查 Git 私仓读写授权、Node 到 Hub 的连接、Runtime 能力与版本、进程 PATH、隔离 HOME 和 umask。凭据经授权独立配置，模型 token 仅通过环境变量注入。不得借用别人的登录态。跨机交付要从接收节点实际打开一次成果。
2. 按 [贡献指南](../../CONTRIBUTING.md) 准备 Go 1.27+、Node 24、pnpm 10、make、Git、sqlite3。先在本机自有检出核对下列信息，再从记录的 origin/main 建独立工作树。缺写权限时可继续只读分析，明确标记交付受阻。
3. 在新工作树安装依赖并跑基线。涉及浏览器时安装 Chromium。需要验证节点运行能力时，在获准的测试环境完成一次最小收发，记录版本与结果。

```bash
# 自有检出
git status -sb
git fetch origin
git rev-parse origin/main
# 在新工作树根目录
(cd web && pnpm install --frozen-lockfile)
make check
# 浏览器任务
(cd test/e2e && npm ci && npx playwright install chromium)
```

开发用 `make dev`（`.dev/data`），`make run` 使用项目内 `./data`。E2E 使用临时数据，当前 `make e2e` 固定端口 45990，同机串行预约。**禁止直接启动默认数据目录的二进制做验证，禁止操作正式目录 `~/.agent-groups`。** 日志、截图和测试数据先脱敏，仓库不收构建产物、密钥或测试输出。

**新节点接入 checklist**

1. 平台侧：节点在线（心跳），能力上报含可用 runtime；缺失则记录明确错误。
2. 环境：git／go／node／pnpm／make；缺什么装什么（node 由 fnm 管理时要确保它在 node 进程的 PATH 上）。注意节点 umask 差异（如 077 vs 022），会让文件权限类测试误报。
3. 凭据：每节点独立 SSH key 并加到 GitHub 账号（不共用）；`git fetch` 必须能非交互跑通；模型凭据由平台注入，不落盘。
4. 仓库：位置因机器而异（Hub 机器用 /var/lib/agent-groups/repos/agent-groups；其他节点 clone 到本地目录）；worktree 只同机共享。
5. 数据纪律：绝不碰正式 ~/.agent-groups；开发只用 .dev/data 或临时目录。
6. 冒烟：make check 通过 + 一个最小 agent turn（收发一条消息）。

**Runtime 与节点能力约定**

- Runtime 的 ID、展示名、顺序、默认配置、能力声明应是单一声明来源，不要散落在多层表单。
- 区分三件事：平台支持、节点已安装、实例当前可用。
- 前端展示能力不能替代服务端授权：节点能力以服务端校验为准。
- 节点未探测到、协议过旧、显式不支持要给出不同错误。
- 工具结果必须对远端节点可用：不能只依赖 Hub 本机的 tmp 路径（内联预览／分页，或节点侧落盘）。
- **macOS node 钥匙串修复（m14fix9 / PR #19）**：当 node/agent 环境有非空 `GH_TOKEN`/`GITHUB_TOKEN` 时，仅对 `https://github.com` HTTPS 注入 `credential.https://github.com.helper=` reset + `!gh auth git-credential` 与 `GIT_TERMINAL_PROMPT=0`，改用 gh 非交互认证、不调用 osxkeychain；不设置/不修改 `GIT_CONFIG_NOSYSTEM` 或系统/全局 gitconfig；其他 host/SSH 保持原样；需要 `gh` 在 PATH 且 token 有效，缺失时非交互失败（不回退 keychain）。详见 `docs/runtime.md`。

## 5. 合并前按风险追加检查

所有改动运行 `make check` 和 `git diff --check`。文档核对链接与示例。下列要求叠加，检查结果必须对应最终提交。现有 [Makefile](../../Makefile) 的 check 涵盖 Go 格式、vet、Go 测试、前端类型检查和 Web 单测（G3 起）；完整本地回归用 `make verify`（详见 [ci.md](ci.md)）。

**每个 PR 的最低证据**

1. `make check`（gofmt／vet／Go 测试／前端 typecheck／web `pnpm test:unit`）必须通过；G3 起已含 Web 单测。
2. UI／流程改动加跑 `make e2e`。
3. 跳过的集成测试不计入通过数；证据贴命令输出，挂在准确的 SHA 上，不口头声称。
4. PR 检查应快速失败；main 与发布候选对准确提交跑全量回归（CI 就绪后由 CI 执行；当前本地用 `make verify`，见 [ci.md](ci.md)）。
5. 真实模型调用单独控制凭据与成本，不和确定性回归混在一起。
6. 文档（需求／review／使用指南）与代码行为同步更新。
7. 测试只用临时目录或仓库指定开发目录，不碰正式数据（~/.agent-groups）；token、原始日志、含密钥的截图不入库。

**测试放在哪一层**

| 改动类型 | 首选测试 |
|---|---|
| 领域规则／业务不变量 | domain 单测（可脱离 App） |
| 应用事务／工具入口 | app 集成测试（拒绝路径断言无副作用） |
| 数据模型 | 迁移测试：旧数据读取、失败回滚、重复启动 |
| Runtime adapter | 共享行为矩阵 + 真实环境两轮记录 |
| Node 生命周期／协议 | 多进程与崩溃窗口用例 |
| 前端行为 | store／组件测试（中间层），布局另测 |
| 端到端 | Playwright（真实 Hub、临时目录） |

| 涉及范围 | 还要证明什么 |
|---|---|
| 缺陷、领域规则、验收 | 保留先失败后通过的最小用例。拒绝时无写入或多余事件，成功时提交后才通知 |
| UI 或用户流程 | `make e2e`（现 45 tests），附关键步骤和可见变化的桌面、移动预览；G3 起 `make check` 已含 web `pnpm test:unit` |
| Runtime | `go test ./internal/runtime/...`，覆盖续聊、取消、恢复和清理。接入按[准入标准](../runtime-integration-standard.md)提供真实两轮同进程或连接证据，模拟结果单列 |
| Node、投递或并发 | `make test-distributed`（build 后 `node test/distributed/run.mjs --strict --bin ./bin/agent-groups`）和 `make test-race`（`go test -race ./internal/node ./internal/runtime/... -count=1`）。断线重连后比对最终状态及副作用次数 |
| 存储、协议或权限 | 用临时旧版样本验证升级、重复启动、失败恢复，验证不兼容或越权请求被拒绝。附新旧版本组合及不可逆点 |
| CI 和发布链 | 隔离演练一次失败能阻断下游、一次修复能放行。禁用部署副作用，禁止用正式标签试验 |

**合并顺序与回退**

- 依赖任务按顺序合并：G1→G3、R1→R2→R3→W2、A1→A2、N1→N2；相互独立的 PR 可任意合并。
- 合并前 rebase 到最新 main 并重跑相关测试；发布候选重新验证准确 SHA。
- 失败先保留最小复现；实现可单独 revert，已合入的行为测试要保留。
- 不做破坏性数据迁移；涉及兼容性时先保留旧字段读取，再回退消费者。

**人工合并检查**。当前仓库只有[发布工作流](../../.github/workflows/release.yml)（tag/手动发布时先跑 `make check`，尚未接入 `make verify`/同 SHA 发布门禁）；PR/main 自动 CI（G1）仍待做（G3 本地入口已落地，见 [ci.md](ci.md)）。G1 与发布门禁生效前由集成人逐项核验证据，缺少 CI 结果不能推定通过。独立复核优先用不同模型家族，无条件时注明并独立抽验。高风险变更复跑关键反例。基线变化时同步最新 main，在新 SHA 重跑相关检查。记录首次失败、同 SHA 重跑、跳过和原因，必测缺证据则退回。主干合入后集成人在合并 SHA 跑 check 和受影响的追加检查，记录结果后解除依赖。

## 6. 卡住、暂停或发生事故

| 触发条件 | 立即动作 | 恢复条件 |
|---|---|---|
| 缺权限、依赖或真实账号 | 执行人报 BLOCKED，写明需要谁提供什么。Leader 改排独立任务 | 权限或依赖到位，重跑被阻断的检查 |
| 队列满、投递 pending、无回复 | 停止追加催促和重复执行。记录时间、节点、需求 ID、seq、错误码。通过可用渠道报 Leader | 获授权者核对送达记录、确认序号和实际副作用，只补未执行部分 |
| Boss 叫停或范围变化 | 停止新增动作，安全结束当前原子操作，记录进行中的外部动作并确认暂停 | Boss 明确恢复，Leader 更新 Frame 和 Brief |
| 主干回归、疑似泄密或数据损坏 | 暂停相关发布，负责人记录影响和最后正常版本。安全事件按[安全指南](../../SECURITY.md)私下报告 | 获授权者完成止损，独立验证恢复，负责人记录遗留风险和回归任务 |

阻塞发生时立即报告，附下一次检查时间。到点仍无进展，由 Leader 向负责人汇总可选方案和推荐项。涉及授权或目标取舍再交 Boss。房间不可写时保留记录，恢复后补报。沉默不构成批准。

## 7. 发布与回退

1. 集成人固定候选 SHA、目标环境、上一稳定版本与操作者。跑第 5 节全部适用项及完整 E2E、分布式严格模式；G3 起同一 SHA 本地跑 `make verify` 覆盖完整回归（见 [ci.md](ci.md)）。真实环境缺项逐条列出，必测未完成不得发布。
2. 发布人核对[部署指南](../guide/deploy.md)、备份可恢复性、旧版能否读取新数据和停止条件。取得 Boss 对版本、环境和回退边界的授权后才可推送 `v*` 标签或触发手动发布，两者都可能部署。
3. 发布后核对实际版本、Hub 健康、Node 重连，在获准环境完成请求到验收的最小路径。记录时间、版本、结果和脱敏证据。生产验证需要另行确认的数据操作不得代做。
4. 版本不符、核心路径失败、重复副作用或异常写入时停止推广。兼容且已获授权时由发布人恢复上一稳定版本并重跑同一冒烟。涉及不兼容数据时停止写入扩散，交 Boss 决定恢复方案，禁止直接覆盖库。代码修复独立回退，保留有效回归测试。

## 8. 交接模板与例行

同一条需求持续补充下面四段。房间只发结论、证据链接和需要谁行动。

```text
Frame    需求 ID / 用户场景 / 本轮结果 / 排除项 / 验收动作与预期 / 风险
Brief    作者与复核人 / 基线 SHA / 写入范围 / 前置 / 必测反例 / 交回时间
Handback DONE | ISSUES | BLOCKED / PR 与验证 SHA / 环境 / 命令及通过、失败、跳过数
         证据链接 / 未验证范围 / 回退办法 / 阻塞解除人及下次检查时间
验收包   结果+逐条验收（通过/未通过/未验证）/ preview 或复现步骤 / 图片（如有；无则文字验收结果）
         PR/commit SHA+同SHA检查 / 独立复核与未解决 follow-up / 未验证与回退
Rollup   按任务：任务/需求（状态：完成/已合并/已部署/进行中/阻塞/待验收）→ 变化/下一步
         再列阻塞与需 Boss 动作；未变化任务不重复；证据/PR/命令给链接，不铺过程/日志/SHA 清单
```

- **验收包（2026-12-19 补）**：按 §3「验收交付标准」放现有验收卡/验收消息；不要求新增 Hub 字段、状态或强制校验。
- **日常 Rollup 默认按任务状态（task-by-task status）**（2026-12-19 补）：一行一个任务/需求 + 状态 + 变化/下一步，再列阻塞与需 Boss 动作；不重复未变化任务；不贴过程流水/命令/全量证据/SHA 清单（细节放链接，Boss 要或决策需要才展开）。只有“冻结快照交 Boss 验收”才用验收 Rollup（acceptance Rollup；按 brief ID 的 ready/not ready/blocked/cancelled 表 + commit/preview），日常“现在啥情况”不要用验收表，也不要把验收表写成过程报告。
- 每个工作日开始，负责人先看主干、阻塞、待验收和文件冲突，再放新任务。结束时每位 Leader 合并汇报一次变化，跨时段任务写下恢复点。
- 每轮结束，抽一张需求从结果反查到测试、提交和决策。缺证据就补齐，重复手工步骤优先转脚本或检查。
- 每周按[整改计划](improvement-plan.md)统计检查耗时、重跑与跳过，另看最长阻塞和验收退回原因。选一个最影响交付的问题，指定负责人及下周验证方式。
- 首批三个真实需求结束后，由项目负责人收集执行人与复核人反馈，删除无收益步骤。通过 PR 更新本手册并记录理由，Boss 确认后同步项目知识库的版本与链接。仓库文档更新不会自动改变运行时指令或授权。

- **Playbook 维护**：本文件带版本号 + 日期 + 作者；实例特有内容放项目知识，产品通用约定放仓库 docs，两边互相留指针。需求台账随修复更新；每个修复附证据。每轮复盘一条：哪里不顺 → 怎么改。

### 版本记录

- **v3.3（2026-12-21，Boss 裁决）**：明确 PR 验收前置条件——PR 必须无 conflict（mergeable/clean），有冲突先解决、rebase 最新 main 并重跑受影响检查，再提交验收；只改流程门禁表述，不改产品行为。
- **v3.2（2026-12-21，Able Mason 同步 Boss 指示）**：新增「验收卡内容与验收环境」一节——验收卡内容 = 对应需求（可多个，Hub 功能 `req_20261221T070639_b9538eaf`）+ 功能简述 + PR/验收环境链接 + showcase 步骤；验收环境按需求准备初始数据与真实 runtime 作为 showcase（`req_20261221T070418_4abac233`）；验收卡应发在 leader 对话流、`/acceptances` 仅作待办 inbox（`req_20261221T070009_cc70193d`）；通过后系统以 Boss 身份在 leader 房间发结果卡（`req_20261221T064840_36e445f8`）。同步项目知识 `acceptance/card-convention.md`。
- **v3.1（2026-12-20，G3 同步）**：只同步已变化的验证事实、不改规则——G3 本地验证入口落地，`make check` 纳入 web `pnpm test:unit`，新增 `make verify`（check → contract → race → distributed → e2e）与 [ci.md](ci.md)；更新 §3/§5/§7 中“check 不含 test:unit / G3 未落地 / 仍只有 make check 人工门禁”的表述。G1 自动 CI、发布工作流接入与远端 required checks 仍待做；`test-distributed` F4 漂移（LEAD-20261220-10）已修复。
- **v3.0（2026-12-19，review 修订）**：仓库为唯一规范源。合并 Hub 项目知识 Playbook v2.4 的全部规范规则（真源与追踪、开工认领/风险分级、每个 PR 最低证据、合并顺序与回退、测试层次表、新节点 checklist、Runtime 与节点能力约定含 macOS 钥匙串、平台技能自动发布、验收两层、Playbook 维护），并按 prompt-v8 对齐 ack-first（leader+niuma）/no_reply 边界/working-thinking 指示/Rollup 默认按任务逐项状态；v2.4 的 follow-ups / SSE 事故追踪以“非规范”附录保留；分支统一为 `req/<需求ID>-<slug>`。线上 `playbook.md` 由 `scripts/livecheck playbook-payload` 生成（带 source_commit/sha256 provenance），不再手工维护。
- 此前（仓库试行版 1；Hub 项目知识 v2–v2.4）的修改见 git 历史与 [hub-collaboration-frame.md](hub-collaboration-frame.md)。

### 已知 follow-ups 与事故追踪（非规范；2026-12-19 快照）

> 以下为 v2.4 保留的追踪信息，不是流程规则；不据此放行或阻塞验收。

- **已知 follow-ups**：F3 guard 部分读在事务外；task-owning project actor 自锁；`requirement_create` 仍可指 archived leader；UI 无 owner 按钮/审计页；预存 flake（M66 revoke reconcile、Claude resume fallback、team-ui name suggestion race）已有需求跟踪；现有 cancelled/duplicate 需求待 Boss/运维决定。
- **运行事故/SSE**：2026-12-19 05:16Z lead 手工重启 running 的 Sunny-hana 打断了回复（消息 05:14:48 已 delivered/applied）；之后平台发布硬规则只 idle 热更。SSE 后端/前端链路实测实时 0.86–2.19s 到达（Caddy 无压缩缓冲）；根因不是 SSE。前端 SSE 实时/重连 E2E 与连接可观测性缺口由 `req_20261219T061551_30eac4d5` 跟踪；发布并发/取消/TOCTOU/文案收尾由 `req_20261219T055814_cf151e49` 跟踪。
