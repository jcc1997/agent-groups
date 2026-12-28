# 01 产品需求与功能静态 review

## 覆盖范围与方法

- **基线（只读）**：`/Users/jinchao.chen/Desktop/agent/agent-group/.worktrees/issue-10-integration` @ `ce38abc4`（`issue/10-integration`，工作树干净）。
- **需求与事实来源**：`docs/project/prd.md`（重点 §4.4、§4.6–4.11、§4.13–4.14、§6.2、§7.1–7.6、§8、§9）、`docs/project/strategy.md`、`docs/project/agent-as-user.md`、`docs/project/trials/2026-12-27-t1.md` / `t2.md` / `t3.md`、`docs/project/static-reviews/2026-12-27-agent-surface.md`、`docs/architecture.md`、`docs/collaboration.md`、`docs/runtime.md`、`docs/glossary.md`、`docs/concepts.md`、`docs/project/playbook.md`、`docs/engineering/ci.md`、`docs/engineering/release.md`、`README.md`、`docs/README.md`。
- **对照代码**：`internal/app/*.go`（agents、team、cards、delivery_replay、request_decisions、issues、task_truth、pending_requests、notices、office_routing、office_delivery、page_router、agent_tools_m7、agent_error_events、hub_search 等）、`internal/domain/agents/prompts/*.md` 与 `skills/*.md`、`internal/hub/*.go`、`internal/runtime/*` 文档声明、`web/src/components/**/*.vue`、`web/src/stores/*.ts`、`web/src/lib/*.ts`、`web/src/router*`、`test/e2e/tests/*.spec.mjs`、`test/e2e/scripts/*.yaml`、`test/preview/*`。
- **检查方法**：只读 `rg` / `sed` / `nl` / `git log` 与文档通读；核对 PRD 的六步目标、P0/P1 F1–F22、T1–T5、§7.5 完成定义与代码/测试/记录之间的一致性；对文档或工具描述声称存在的能力检查实际实现与入口。未修改基线任何文件，未启动 Hub/Node，未运行 `make verify` / `make e2e`，未触碰 `~/.agent-groups` 或正式数据，未 commit/push。
- **级别含义**：**P0** 阻塞发布；**P1** 发布前应修；**P2** 后续改进；**P3** 观察。高优项均标注 `confidence`：`fact` 表示代码/文档静态可证，`inference` 表示依赖运行时或产品取舍的判断。

## 发现清单

| ID | 级别 | 标题 | confidence |
|---|---|---|---|
| PRD-01 | P0 | T1–T5 验收记录不全、T3 不在当前候选版本，§7.5 完成定义未满足 | fact |
| PRD-02 | P1 | Boss 页面上下文未送达 CoS，CoS 也没有“主动取当前页”的提示；PRD §4.9/F12 与实现/测试矛盾 | fact |
| PRD-03 | P1 | 换模型/Runtime 后没有可用的重启闭环：`agent_start` 对 idle/running 是 no-op，`worker_config` 声称“下一次对话生效”，“等它空下来”无实现 | fact（机制缺失）/ inference（是否自动重启） |
| PRD-04 | P1 | 第一批“消息流体验”若干明确交互未实现：长消息折叠、5 分钟合并、跨天日期分隔、`#11` 自动链接与悬浮信息、CoS 翻页小字 | fact（缺失）/ inference（优先级） |
| PRD-05 | P1 | 全局搜索（项目/issue/task/房间/Agent/文档）未实现，`⌘K` 被 CoS Chat 占用，PRD 自身键位冲突 | fact |
| PRD-06 | P2 | 请求撤回/取消联动只在存储层存在，无任何产品入口；取消 issue/task 后请求卡片不会变成“不用批了” | fact |
| PRD-07 | P2 | 首次设置中断续跑依赖 `sessionStorage`，关闭浏览器/换 tab 后回到第 1 步 | fact |
| PRD-08 | P3 | 文档与遗留 UI 口径残留：`concepts.md` 写“团队只看到一个 Boss”；历史条文与死组件保留已废能力术语 | fact |

### PRD-01 [P0] T1–T5 验收记录不全、T3 不在当前候选版本，§7.5 完成定义未满足

- **证据**：
  - `docs/project/trials/` 只有 `2026-12-27-t1.md`、`2026-12-27-t2.md`、`2026-12-27-t3.md`，没有 T4、T5 记录。
  - `docs/project/trials/2026-12-27-t1.md:3`、`2026-12-27-t2.md:3` 记录版本为 `398222d2`；`2026-12-27-t3.md:11` 记录尝试 1/2 用 `398222d2`、尝试 3 用 `77af3fb1`。
  - `docs/project/prd.md:2593-2595`（T4、T5 定义与“同一个版本上跑通一次；中途改了代码或 skill，就要重跑”）、`docs/project/prd.md:2601-2602`（P0/P1 连跑三次；T1–T5 都有记录且 T3 通过）。
  - `docs/engineering/ci.md:36-37`：最近完整 `make verify` 全绿为 `398222d2`（9:07）；最近全量 e2e 64/64 为 `fad94ebd`；`ci.md:94` 的“连续三次全部通过”是 2026-12-26 的旧基线，不是当前候选。`ci.md:139` 也说明集成态 `make verify` 记录停在 `398222d2`。
  - `git log 77af3fb1..ce38abc4` 包含代码/skill/提示词改动：`f76e7e5c`、`4f683232`、`c062c1cc`、`86e7f684`、`b9d3f6ba`、`4e1295ba` 等；T3 通过之后又改了内置提示词/工具指引与 token usage。
  - `docs/runtime.md:9`（Pi 已接入常驻 driver，但“真机回合尚未补齐验收”）、`docs/runtime.md:66`（Codex/Pi/OpenCode/DSH 的忙时 steer/cancel 仅 adapter/fake/fixture 证据，仅 Claude 做了真实 CLI 验证；Claude cancel 也仅 fake 覆盖）。
- **现状与问题**：PRD §7.5 的“完成”是同时满足 5 条，其中第 1、2、4 条需要可核对的记录。当前候选 `ce38abc4` 没有同 SHA 的 T3 记录，T4/T5 完全缺失，也没有该 SHA 上的 P0+P1 22 条连跑三次通过证据；T3 之后改动过内置提示词和 skill，按 §7.4 必须重跑。Pi 的真机回合验收也尚未补齐。
- **影响**：发布门槛在记录层面不成立。T3 之后的提示词/skill/tool 改动没有经过真实模型复验；T4（Boss 中途改方向）和 T5（逐条核对 §4.14 skill 约束）没有做，无法回答 Restart 的两个关键目标——Boss 改方向后 Team 是否真的跟着变、内置 skill 约束是否守住。
- **建议修复/验证**：固定候选 SHA → 在同 SHA 完整跑 `make verify`（含 e2e，P0+P1 连跑三次）→ 同 SHA 重跑 T3（以及受影响的 T1/T2）→ 补 T4/T5 记录并更新 `docs/project/trials/`、`docs/engineering/ci.md`；对 Pi 按 §7.5 第 4 条补齐真机回合验收，或明确记录未做项和限制。发布前不要把旧 SHA 的 T1–T3 记录当作当前候选的通过证据。
- **confidence**：fact

### PRD-02 [P1] Boss 页面上下文未送达 CoS，CoS 也没有“主动取当前页”的提示；PRD §4.9/F12 与实现/测试矛盾

- **证据**：
  - 需求：`docs/project/prd.md:1040-1062`（“CoS 知道 Boss 在看什么”；Boss 每说一句话，页面自动附上当时在哪一页、哪个项目、哪个 issue；时序图“叫醒，写明 Boss 正在断网记账”）；`docs/project/prd.md:2497`（F12 通过标准：“Boss 的话在 CoS 当前这一轮就送到，同时送到的还有 Boss 在看的 URL”）；`docs/project/prd.md:1791`（“输入框不展示「正在看」site 文案（页面上下文仍随消息发送给 CoS）”）。
  - 实现：`internal/app/cards.go:42-52` 对所有 agent（含 CoS）把 `ViewID`/`ViewURL` 清空；`internal/app/delivery_replay.go:619-625` 对投递 envelope 中所有消息清空 `ViewID`/`ViewURL`；注释写明 CoS 只能通过 `page_router action=current` 读取当前 site。
  - 规格文档：`docs/architecture.md:43`、`docs/collaboration.md:36` 明确写成“所有 agent（含 CoS）的视图/投递/重放一律剥离 `viewUrl`，CoS 只能通过 `page_router action=current` 看 Boss 当前 site”。
  - 测试：`test/e2e/tests/p1-f12-redirect.spec.mjs:22-29` 注释把 F12 改为 CoS 只收到文字、不带页面上下文；`:200-224` 断言 CoS 第 2 段 wake 文本 `!includes(issuePagePath)` 且 `!includes('当时在看')`。
  - 提示词/skill：`internal/domain/agents/prompts/common.md:22` 只在工具清单列了 `page_router`；`internal/domain/agents/skills/show-boss-page.md:7`、`skills/chat-requirements.md:10` 只讲翻页与 `unsaved`/`no_window`；`internal/domain/agents/skills/` 与 prompts 没有任何“Boss 说这个/那个时先调 `page_router action=current`”的规则。`internal/app/page_router.go:522-528` 的工具描述只列出 `current` 参数。
- **现状与问题**：产品需求（§4.9、F12、1791）要求 Boss 消息带着“当时在看哪一页/哪个项目/哪个 issue”到达 CoS；实际实现把 `viewUrl` 只留在 Boss 自己的视图，CoS 收到的投递完全不带上下文，并且没有被告知要去取当前页。即使 CoS 主动调用 `current`，得到的也只是“现在”的 URL，而不是“Boss 说这句话时”的页面；Boss 在消息发出后翻页或开多个窗口时语义不等价。F12 的自动测试被改写成断言 PRD 的反面，属于需求与实现/验收标准的实质分歧，而非单纯测试细节。
- **影响**：核心体验“Boss 说「这个先做」「给它加一条」时 CoS 知道是哪个项目/issue”退化为靠 CoS 猜测或反复追问；跨项目时容易改错对象。PRD、architecture、collaboration 对同一行为给出相反表述，后续开发和验收无法判断哪份是规格。
- **建议修复/验证**：先做产品决策并统一文档：
  1. 若按 PRD 保留页面上下文：给 CoS 的投递/`room_read` 增加仅 CoS 可见的可信上下文（至少 `viewUrl` 及其解析出的 project/issue；继续对 Leader/Niuma 剥离，绝不新增 Boss 痕迹暴露）；同时在 CoS prompt/skill 增加“先用该上下文，或以 `page_router action=current` 兜底”的规则；若要求“当时页面”，需持久化发送时的上下文，而非只读当前 site。同步修改 `docs/architecture.md:43`、`docs/collaboration.md:36` 与 `p1-f12-redirect.spec.mjs`。
  2. 若维持现有剥离方案：更新 PRD §4.9、F12、1791 的验收标准；在 CoS prompt/skill 明确“Boss 说这个/那个且没有上下文时先调 `page_router action=current` 确认，再行动”；增加 F12 对该路径的验证（fake script 断言 CoS 调用了 current 并据此定位 issue）。
- **confidence**：fact（代码/文档/测试矛盾）；impact 程度为 inference

### PRD-03 [P1] 换模型/Runtime 后没有可用的重启闭环：`agent_start` 对 idle/running 是 no-op，`worker_config` 声称“下一次对话生效”，“等它空下来”无实现

- **证据**：
  - `internal/app/agents.go:460-462` 注释称 runtime/model 顶层变更镜像到 agents 行，“effective on the next turn”；`internal/app/agents.go:470-660` 的 `UpdateAgentConfigBy` 只写 config/agents 行，runtime 变化时清 session，**没有**停止/重启正在运行的 driver。
  - `internal/app/agents.go:282-284`：`startAgent` 在状态为 `idle`/`running` 时直接 `return agent, nil`；`internal/app/agent_tools_m7.go:66` 的 `agent_start` 描述为“启动一个 agent（幂等；已运行则直接返回）”；CoS 可用的管理工具只有 `agent_update`/`agent_start`/`agent_stop` 等，没有 MCP `agent_restart`（`internal/hub/m7_agent_handlers.go:14-15` 的 `RestartAgent` 仅 HTTP `POST /api/v1/agents/{id}/restart` 暴露给 Boss）。
  - `internal/app/agent_error_events.go:140-147` 的错误提示让 CoS“agent_update 换成可用 model，再用 agent_start 启动或重启该 Agent”，对运行中/空闲 agent 的 `agent_start` 是 no-op，提示会误导。
  - `internal/app/team.go:34` 的 `worker_config` 描述写“下一次对话生效”，而 `web/src/components/leader/TeamPanel.vue:244-248` 保存 runtime/model/name 后只 toast“已保存，下一次启动生效”；两处口径不一致。
  - `web/src/components/LeaderConfig.vue:524-538`：保存后弹窗“现在重启，还是等它空下来？”，选“等它空下来”只把 `savedHint` 设为“配置已保存；等 Leader 空下来后重启生效。”；仓库中未找到 `pendingRestart` / `deferredRestart` / `restartWhenIdle` 等队列或自动重启机制（`rg` 仅命中该提示文字）。
  - `docs/runtime.md:19` 的 8-T3 明确“纯 runtime/model 不改变指纹”，即模型变更不走 skill/instruction 刷新块。
- **现状与问题**：模型/ Runtime 只在 spawn 时进入 AgentSpec（如 `internal/app/agent_view.go:434`），运行中的 driver 不会因为保存新配置而切换到新模型。CoS 按提示调用 `agent_update` + `agent_start` 时，`agent_start` 直接返回旧 agent，看起来成功但继续用旧模型；必须自己想到 `agent_stop` 再 `agent_start`。Boss 侧“等它空下来”只改提示文本，Leader 空下来后不会自动重启；Niuma 侧只有 toast，没有与 Leader 一致的确认交互。与 H-18（中断回合续跑）不同：H-18 是回合被打断后的续跑，本项是配置变更是否/何时生效的闭环。
- **影响**：PRD §4.7 ⑨“模型不能用 → Leader 或 CoS 换一个模型”与 §6.2 Agent 页“改了模型这类要重启才生效的，保存时问一句「现在重启，还是等它空下来」”无法按预期完成；模型限流/不可用时 CoS 换模型可能“假成功”，Leader 继续报同一个错误，T3 的 failover 依赖 Boss 侧 HTTP PATCH+restart 才能走通。用户选择“等它空下来”后问题长期不生效。
- **建议修复/验证**：
  - 给模型/Runtime 变更定义明确生效语义：CoS 管理面提供 `agent_restart`（stop→start）或让 `agent_start` 明确区分“启动”和“重启”，并修正 `agent_error_events.go` 提示与 `agent_update`/`worker_config` 描述；
  - 实现“等空下来再重启”：保存时记录待重启意图，agent `turn.finished`/进入 idle 时自动 stop→start（注意只对需要重启的字段；可考虑 Hub 重启后的恢复），Leader 与 Niuma 配置都给出同样确认；
  - 增加测试：运行中/空闲 agent 改 model 后，通过真实 driver 或 fake driver 的下一轮实际使用新模型（或确认在承诺时机重启），并覆盖“等它空下来”的排队路径。
- **confidence**：fact（缺少重启闭环与提示矛盾）；是否应自动排队重启属产品决定（inference）

### PRD-04 [P1] 第一批“消息流体验”若干明确交互未实现：长消息折叠、5 分钟合并、跨天日期分隔、`#11` 自动链接与悬浮信息、CoS 翻页小字

- **证据**：
  - 需求：`docs/project/prd.md:2005-2011`（鼠标停在时间显示完整日期；同一个人 5 分钟内几条并在一起、中间有别人/换一天/上一条有 thread 重新显示头像；高过约 20 行先折叠、底部渐隐、点“展开全文”、最新一条不折叠；提到 `#11` 自动变成链接，鼠标停上去显示标题和状态）；`docs/project/prd.md:1793`（CoS 翻了页：聊天里出现一行小字「打开了 小周 · 模型」，点一下回到翻页前的位置）；`docs/project/prd.md:2238`（“这些都在这次的验收范围内”）；`docs/project/prd.md:2334`（第一批包含 `消息流体验（6.2「消息流」和「现在不完善、这次一起处理的」两节列的都算）`）。
  - 实现：`web/src/components/ui/MessageBubble.vue:1-260` 没有长消息折叠/展开状态、没有同作者合并逻辑、没有日期分隔，也没有 issue 引用解析；`<span v-if="props.at" class="msg-time">{{ props.at }}</span>`（`:168`）没有完整日期 `title`。`MessageContent.vue` 与 `web/src/lib/markdown.ts` 使用 markdown-it `linkify`，未实现 `#11` → issue 链接及 hover 标题/状态。调用方 `web/src/components/leader/DesktopLeaderPage.vue:889-920` 与 `web/src/components/CoSChat.vue` 直接遍历渲染 MessageBubble。
  - 时间格式化工具 `web/src/lib/format.ts:38-52` 只提供 `formatMeetingTime`，未见消息流使用它来生成跨天分隔条；消息时间仍直接展示服务端 `at`。
  - `web/src/components/CoSChat.vue` 中没有 `page_router` 翻页后的“打开了 …”小字或“回到翻页前位置”的记录；全仓 `rg "打开了"` 仅命中 skill 文本（`show-boss-page.md:6`、`chat-requirements.md:10`），`page_router` 只返回工具回执（`internal/app/page_router.go:522-528`）。
  - 已有能力可确认（不应重复报缺失）：消息分页 50 条与锚点前后各 25 条（`web/src/stores/rooms.ts`）、CoS Chat “新消息”分隔与“N 条新消息 ↓”、thread 摘要与右侧打开等已实现。
- **现状与问题**：PRD 将“消息流体验”列入第一批验收范围，其中长消息折叠、5 分钟合并、跨天日期分隔、`#11` 自动链接与悬浮信息、CoS 翻页记录五项在 UI 中没有实现或没有入口。F17 目前覆盖的是翻旧消息/thread/基础富内容，不覆盖这些交互。
- **影响**：长 Handback / Final Rollup / Frame 在 CoS Chat 与房间时间线会铺满屏幕；跨天对话没有日期锚点；连续发言重复头像和名字；消息中的 issue 号不能点击核对状态；CoS 翻页后 Boss 无法一键回到翻页前位置，削弱“CoS 带 Boss 看页面”的体验。属于第一批明确承诺范围内的功能缺口。
- **建议修复/验证**：
  - 在共享消息渲染层实现并按 PRD 规则补组件测试/e2e：长消息折叠（可基于行数/高度阈值，底部渐隐，最新一条不折叠）、同作者 5 分钟合并与跨天分隔、时间 `title` 完整日期、`#11` 链接与 hover 标题/状态（按项目范围解析 issue 数据，避免跨项目歧义）；
  - 为 `page_router push/replace` 成功回执在 CoS Chat 记录一条可点击的“打开了 …”小字（保存翻页前 URL，点击回退），并补 F15 或新用例；
  - 若决定延期，需从 PRD 第一批范围中明确移出并同步验收口径。
- **confidence**：fact（功能缺失）；优先级为 inference

### PRD-05 [P1] 全局搜索（项目/issue/task/房间/Agent/文档）未实现，`⌘K` 被 CoS Chat 占用，PRD 自身键位冲突

- **证据**：
  - 需求：`docs/project/prd.md:2234`（“`⌘K` 沿用。能搜项目、issue、task、房间、Agent、文档，去掉会议。选中就打开对应的 URL。”）；`docs/project/prd.md:2883`、`:2904`（issue 2 页面框架“做完能看到：新的导航、项目、房间、设置、每一页有自己的 URL、`⌘K` 搜索、断线提示……”）。
  - PRD 内部冲突：`docs/project/prd.md:1758` 顶栏写“去掉右上角的设置图标和搜索入口，它和导航/`⌘K` 重复”，同一段把 `⌘K` 描述为顶栏 CoS 状态开关的快捷键；`docs/project/prd.md:1791`、`:1796` 写 `⌘K` 展开/唤起 CoS Chat、`⌘J` 开关。
  - 实现：`web/src/components/CoSChat.vue:585-606` 将 `⌘K`/`Ctrl+K` 绑定为 `chatStore.openAndFocus()`；`web/src/stores/cosChat.ts:117-124` `openAndFocus`；`web/src/components/AppTopbar.vue:80-81` 快捷键提示为 `⌘ + K` / `Ctrl + K`。`web/src/components/ui/` 无搜索浮层，`web/src` 无全局搜索组件/路由；`internal/hub` 无 `/api/v1/search` 路由（`rg "api/v1/search|SearchOverlay|GlobalSearch"` 无结果）。只有 MCP `hub_search`（`internal/app/hub_search.go:29`，供 Agent）和 Leader 列表的局部房间筛选（`web/src/components/leader/DesktopLeaderIndex.vue:153+`）。
- **现状与问题**：Boss 侧的全局搜索功能不存在；`⌘K` 被 CoS Chat 占用，和 PRD “搜索”节及 issue 2 的“做完能看到”矛盾。PRD 内部对同一个快捷键有两种定义，说明 feedback 109 把 `⌘K` 给 CoS Chat 后没有同步搜索规格。
- **影响**：第一批页面框架承诺的“⌘K 搜索项目/issue/task/房间/Agent/文档并打开对应 URL”不可用；用户只能逐页导航或依赖 Agent 搜索；后续实现者无法从 PRD 判断快捷键应归谁。
- **建议修复/验证**：产品先统一键位（例如保留 `⌘K` 给 CoS Chat、给搜索分配另一个快捷键，或把 CoS 改为 `⌘J` 并把 `⌘K` 还给搜索），更新 PRD 三处描述；如需在第一批交付，补 Boss 侧搜索 API（受现有权限过滤）+ 全局搜索浮层，结果覆盖项目/issue/task/房间/Agent/文档并支持点击跳转 URL；否则从第一批范围明确移除。补对应 e2e/前端测试。
- **confidence**：fact

### PRD-06 [P2] 请求撤回/取消联动只在存储层存在，无任何产品入口；取消 issue/task 后请求卡片不会变成“不用批了”

- **证据**：
  - 需求：`docs/project/prd.md:2112`（“issue 或 task 取消了 → 变成「不用批了」，按钮去掉”）；`docs/architecture.md:57`、`docs/collaboration.md:58` 都写“请求可撤回（状态 withdrawn）”；`docs/glossary.md:33` Request 可批准、拒绝或撤回。
  - 实现：`internal/app/request_decisions.go:63-77` 有 `WithdrawRequest`，但非测试代码中没有任何调用者（`rg "WithdrawRequest"` 仅命中定义和测试）；没有对应 MCP 工具、HTTP 路由或 UI 入口。`internal/app/task_truth.go:297-342` 的 `convergeIssueTasksTx` 在 issue 取消/验收时只收敛关联 task 状态并写审计，不撤回 pending 请求。`internal/app/pending_requests.go:197-199` 仅在读 issue 时对已取消/归档 issue 不投影 `PendingRequest`，并不改变消息里请求本身的状态。
  - 前端 `web/src/components/room/RequestCard.vue:17,86,567-576` 有 withdrawn（“不用批了”）展示分支，但产品路径无法产生该状态。
- **现状与问题**：撤回能力停留在 store/unit test 层；Boss/Leader 在房间中看到的已取消 issue/task 请求卡片仍是 pending 可操作状态，按钮不会被替换成“不用批了”，Agent 也没有撤回误发请求的工具。文档声称“可撤回”，与真实入口不一致。
- **影响**：违反 PRD §6.2 请求卡片状态表；用户可能对已取消的 issue/task 点批准/拒绝并得到冲突错误或困惑；待裁列表可能残留无效请求（issue 取消虽在 issue 投影中隐藏，但消息卡片仍在）。Agent 无法在取消后清理自己发出的请求。
- **建议修复/验证**：在 issue 取消/归档、task 取消的收敛事务中，对关联的未决请求调用撤回并发布 `message.updated`/更新投影；若产品需要 Agent 主动撤回，增加 CoS/Leader/Niuma 的撤回入口（工具或消息协议）并在工具文档说明；补 e2e：取消 issue/task 后房间卡片显示“不用批了”、按钮消失、pendingRequest 清空；如果撤回仅由系统触发，在 architecture/collaboration 写清入口与触发条件。
- **confidence**：fact

### PRD-07 [P2] 首次设置中断续跑依赖 `sessionStorage`，关闭浏览器/换 tab 后回到第 1 步

- **证据**：`docs/project/prd.md:760`（“中途关掉：下次从没做完的那一步继续。”）；`web/src/components/Onboarding.vue:56-59`（`TOTAL_STEPS = 2`、`PROGRESS_KEY = 'ag.onboarding.progress.v2'`）、`:72-105`（读写/清理均用 `sessionStorage`，用 `try/catch` 兜底）；`:110-112` 初始 step 仅根据 `readProgress()?.step === 2` 恢复到 2，否则回 1。
- **现状与问题**：`sessionStorage` 只在当前标签页会话内有效，关闭浏览器、重开标签页或换 tab 后进度丢失；如果 Boss 在两步流程中途（例如已选机器/Runtime/模型但还没点创建 CoS）关闭再回来，会回到第 1 步并丢失已填选择。仅当 CoS 已创建完成（服务端状态已落库）时，重开走已有 CoS 路径，不受影响。
- **影响**：PRD 首次设置“中途关掉从没做完的那一步继续”不完全成立；第一步用户改动范围有限但属于“第一次使用”的关键路径，重复选择会增加流失。
- **建议修复/验证**：进度按服务端/已有配置恢复，或至少存 `localStorage`（并验证读写失败降级）；如果只想保留“刷新不丢”，则在 PRD 中把“中途关掉”限定为同标签页刷新。补组件测试覆盖重新打开场景。
- **confidence**：fact

### PRD-08 [P3] 文档与遗留 UI 口径残留：`concepts.md` 写“团队只看到一个 Boss”；历史条文与死组件保留已废能力术语

- **证据**：
  - `docs/concepts.md:13` 写 CoS“用 Boss 的身份工作，团队只看到一个 Boss”；但 `docs/glossary.md:13` 明确“Leader 和 Niuma 的提示词只出现 CoS，不出现 Boss（团队只认得 CoS）”，`docs/collaboration.md:26,35` 与代码（`internal/app/cards.go:42-60`、`delivery_replay.go:626-632`）均实现为团队只看到 CoS、剥离 `bossAuthored`，仅对 Boss/CoS 保留标记。
  - `docs/collaboration.md:77`（历史 prompt-v7 条文）仍写“`issue_update` 不能改 owner”，与现状 `docs/collaboration.md:60`“CoS 也可用 `issue_update` 改 owner”及 `issue_owner` 权限相反；虽位于历史段落，但容易在搜索时被当成现行规则。
  - `web/src/components/leader/LeaderConfigPanel.vue:509,614` 仍保留已删除的“默认项目”“危险操作需审批”文案；该组件在 `web/src` 没有任何引用（`rg "LeaderConfigPanel"` 无结果），实际线上路径使用 `web/src/components/LeaderConfig.vue`（`DesktopLeaderPage.vue:50,844`）。
- **现状与问题**：用户/Agent 文档对“团队看到谁”的表述不统一；历史条文与不再使用的组件保留已废弃的产品术语，会误导后续开发、文档搜索和自动化检查。
- **影响**：当前运行时行为正确，主要是文档/维护风险；新成员或 Agent 按 `concepts.md` 理解可能误以为团队界面/消息应出现 Boss。
- **建议修复/验证**：将 `docs/concepts.md:13` 改为“以 Boss 的身份工作，团队只看到 CoS（不出现 Boss）”；给历史条文加醒目标注或删除过时规则；清理未引用的 `LeaderConfigPanel.vue`（或标注 deprecated）。
- **confidence**：fact

## 交叉引用已知项（H-*/A-*/T* 状态）

以下状态以 `docs/project/static-reviews/2026-12-27-agent-surface.md` 基线为准，仅作交叉引用，不重复列为新发现：

- **H-1..H-16**：已修（修复提交分布在 `c062c1cc`/`4f683232`、`f76e7e5c`/`b6d8112a`/`c0114f32` 及更早修复线）。
- **H-19（token usage 可观测）**：已修，提交 `86e7f684`、`b9d3f6ba`，合并 `4e1295ba`；`ce38abc4` 仅更新静态 review 文档。本 review 核对 `token_usage` 只统计 token（按 Boss 口径不算金额），`work_overview`/`hub_search` 工具存在。
- **H-17**：待做——`board_edit` 无 href/引用返回（沿用已知项，不在本 section 重复）。
- **H-18（manager runtime controls）**：正在 `feat/manager-continue` 分支实现，不在本基线；本 review 未把它列为新发现。注意 PRD-03 不是 H-18 的重复：H-18 针对中断回合的继续/恢复控制；PRD-03 针对模型/Runtime 配置变更的生效与“等空下来再重启”闭环。
- **H-20**：待做——请求卡片支持自由 JSON content 但无 schema 校验（已知项）。
- **H-21**：待做——缺少真实浏览器端到端验收（自动验收以 fake runtime 为主；本 review 的 PRD-01 也指出真实试跑记录缺口）。
- **H-22**：待做——角色工具过滤未实现（对应 PRD 7.3 P2 F26，不影响第一批完成判定）。
- **H-23**：观察项，OpenCode 工具前缀不改。
- **H-24**：待做——Leader 的 `task_create`/`task_update` 指派 Niuma 未限制到自己的 Niuma（已知项，本 review 未重复展开）。
- **H-7**：“我的任务”工具记为后续（第二批范围）。
- **A-1..A-4、A-6**：已修文档项（静态 review 文档已对齐 agent-user/token 约定）。
- **A-5**：trial harness 在 `/tmp`、无归档，记为后续基础设施项；本 review 的 PRD-01 进一步指出仓库内缺少 T4/T5 与同 SHA 的 T3 记录。
- **A-7**：`fix/agent-guidance` 后未跑完整 `make verify`；与 PRD-01 合并看：当前 `ce38abc4` 后同样没有同 SHA 的完整 `make verify` 记录，`docs/engineering/ci.md:139` 的最新记录停在 `398222d2`。
- **T 状态**：T1、T2 记录在 `398222d2`；T3 尝试 1/2 为 `398222d2` 失败、尝试 3 为 `77af3fb1` 通过；**T4、T5 无记录**。另 `docs/runtime.md:9,66` 表明 Pi 真机回合未补齐验收，interrupt/steer 仅 Claude 做了真实 CLI 验证，其余 runtime 为 adapter/fake/fixture 证据。

## 已核对无问题/覆盖良好项

- **需求与文档基线**：通读 PRD 核心章节、strategy、architecture、collaboration、runtime、glossary、concepts、agent-as-user、playbook、ci、release、README 及已有 agent-surface 静态 review；六步目标（装好启动 / 聊 Frame / 聊 Track+issue / Leader 连续两轮 / 回来一分钟看懂 / 重启数据还在）在 PRD/architecture 中均有对应模块或能力描述。
- **首次设置主路径**：`Onboarding.vue` 两步流程、空 Hub 预览脚本（随机 token、fake runtime、预览回归 11 项）、CoS 首次 onboarding kickoff（`UpdateSettingsBy` 持久标记，只投递给 CoS 一次，不写假消息）均已实现；`docs/architecture.md:44` 与 `docs/collaboration.md:37` 一致。仅中断续跑见 PRD-07。
- **P0/P1 用例文件覆盖**：`test/e2e/tests/p0-happy-flow.spec.mjs`（F1–F4）、`p1-f5..p1-f22` 全部存在（F21 在 `11-migration-upgrade.spec.mjs`，F22 在 `p1-f22-legacy-gone.spec.mjs`）；`docs/engineering/ci.md:36` 记录 2026-12-27 基线 `fad94ebd` 全量 64/64 pass，`ci.md:37` 记录 `398222d2` 完整 `make verify` 全绿；当前没有 `test.skip`。但当前候选版本的同 SHA 证据见 PRD-01。
- **请求/裁决主链路**：`room_say` 的 request/decision content、批准副作用（task done / issue accepted / 自动建 issue）、拒绝必须同条带理由、重复裁决冲突与实际结果提示、RequestCard 在卡片内批准/拒绝、`pendingRequest` 投影与 `work_overview` 对最终待裁请求的汇总均有实现和测试覆盖；F5/F6/F8/F14 用例存在。撤回/取消联动缺口见 PRD-06。
- **site / notice / office 规则**：CoS site 固定在 CoS Chat；Leader 在 leader 房间、Niuma 固定 office；office 线程参与与可见性、CoS 在 office 仅 @CoS 或 BossAuthored 才进 notice、Leader/Niuma 视图剥离 Boss 痕迹、Boss 以 CoS 名义发言与 `bossAuthored` 标记（仅 Boss/CoS 可见）均符合 glossary/collaboration；F7/F8/F13 用例存在。
- **页面与交互（已实现部分）**：Navigation/三导航、版本号与节点状态、页面 URL 与未保存拦截、404/断线提示基础、Settings 8 节（`web/src/lib/settingsView.ts:29-36`）、Agent 配置页“现在”区/停止/重启/清空会话/模型选择器、Leader 配置“现在重启”确认（“等它空下来”除外，见 PRD-03）、Project/Issue 详情就地编辑 goal/frame、pendingRequest banner、⋯ 取消/重开/改派/归档、IssueFilterBar 状态/Track/Leader/优先级与 URL 持久化、白板 Tiptap 编辑/目录/引用到聊天/复制 Markdown/冲突 revision、CoS Chat 浮动窗口/默认收起/草稿条/错误与离线重启换模型、CoS Alert 每页提示、RoomActivityLine 的“在工作/出错/离线/未回复重试”、WorkingIndicator 的干活中指示、消息“新消息”分隔/N 条新消息、50 条分页与锚点前后 25 条加载、thread 摘要等均已存在。
- **页面路由与回执**：`page_router` 仅 CoS 可用、push/replace/current、URL 合法性校验、目标窗口选择、`ok|anchor_missing|not_found|unsaved|no_window|no_response` 回执、`ui.commands` 结果回传、内存记录与 Hub 重启作废等与 architecture/collaboration 一致；缺少“打开了…”聊天记录与提醒 CoS 使用 current 的规则分别见 PRD-04、PRD-02。
- **模型与工具说明**：`agent_*`/`worker_*` 权限角色边界、`worker_*` 仅 Leader、管理面仅 CoS、`agent_update` 不允许改 role、`agent_create` 不能创建 CoS、`agent_start` 幂等说明本身与代码一致（但与错误提示/“换模型”预期不一致的部分见 PRD-03）；`token_usage` 仅统计 token、不估算金额；`hub_search` MCP 只读搜索消息与知识且按权限过滤。
- **交付与恢复语义**：`delivery` pending/dispatched/failed、replay/ack、`turnActive` 与 interrupt 的合法组合校验、8-T3 指令刷新块（纯 runtime/model 不触发刷新）、Hub 重启 `reconcileAgentsOnStartup` 将 running/starting 标为 stalled 并保留 session、节点 hello 重放与恰好一次投递、超时分类与恢复路径均有 `docs/runtime.md` 与对应测试/实现记录；本 review 未发现与 PRD 主路径直接冲突的新问题（动态真机证据仍受 PRD-01 限制）。

## 局限与未覆盖

- 本 review 为**只读静态检查**，没有运行 Hub、Node、真实 Runtime、浏览器或 `make verify` / `make e2e`，也没有触碰正式数据目录；因此所有 UI 视觉、CSS 响应式/窄屏、动画、可访问性和真实模型行为均未动态验证。
- 未逐项复核 agent-surface 静态 review 中已修 H-1..H-16/H-19、A-1..A-4/A-6 的代码细节，也未展开 H-17/H-20/H-21/H-22/H-24/H-7/A-5/A-7 的已知问题本身（仅作交叉引用）；H-18 所在分支不在基线。
- 未覆盖安全/权限内部实现、SQLite schema/迁移细节、节点运行时内部、分布式投递竞态、FTS/知识索引性能等（属其他全局 review section 的范围）；对 `page_router` 多窗口/unsaved 的 F24 边界、F26 角色工具过滤、F23 缺 Runtime 指引按 PRD §7.3 属 P2，不在第一批完成判定内，未单列发现。
- PRD 中存在多处自身口径冲突（除 `⌘K` 与页面上下文外，还有“默认项目/危险操作需审批”等已删概念散见于历史段或死代码）；本 review 只列出有代码/测试直接证据且影响当前验收或用户体验的条目，其余按文档清理项处理。
- 部分严重级别取决于产品决策（例如页面上下文是否保留 `viewUrl`、搜索快捷键归属、模型变更是否应自动排队重启）；决策改变后 PRD-02/03/05 的级别与修复方案应相应调整。
- 除 PRD-01 中指出的验收证据缺口外，本次未对发布流程、分支合并状态和 Boss 验收记录做额外事实核查；未检查工作树之外的未提交改动或其他 worktree。
