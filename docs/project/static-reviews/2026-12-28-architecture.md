# Restart 架构静态 review（2026-12-28）

- **日期**：2026-12-28
- **基线 commit**：`650a2dd2`（`issue/10-integration`，只读审阅）
- **方法**：参考 [mattpocock/skills — improve-codebase-architecture](https://github.com/mattpocock/skills/blob/main/skills/engineering/improve-codebase-architecture/SKILL.md) 的 review 方法：先看 `docs/glossary.md` / `concepts.md` / `architecture.md` 与近期 git 热点，再找架构摩擦（概念跨多模块、浅模块、缺 locality、跨 seam 泄漏、难测试），对疑似浅模块做 **deletion test**，最后以候选卡片给出问题、方案、收益、before/after 图与强度。
- **产物形式**：Markdown 报告（按 Boss 确认，不做 HTML 版）；不改代码、不提出具体接口签名。
- **审查方式**：3 个独立 subagent 并行只读 review，分别覆盖 Go 核心、Runtime/Node、Web 前端，由 Leader 汇总去重并给出总体建议；Leader 对关键数量、路由可达性等事实做了抽检。

## 范围

| 分区 | 覆盖范围 | 候选数 | 分区 Top recommendation |
|---|---|---:|---|
| A. Go 核心 | `internal/domain`、`internal/app`、`internal/infra`、`internal/hub` | 7 | A1 DeliveryCoordinator |
| B. Runtime / Node | `internal/runtime`、`internal/runtime/adapters/*`、`internal/node`、`internal/nodewire`、`internal/app` node 协议面 | 6 | B1 共享 Turn/Delivery 引擎 |
| C. Web 前端 | `web/src` 组件/页面/composables/stores/lib/api/types、`web/test` | 6 | C1 CoS 模型/重启控制收口 |

**强度统计**：Strong 8 个、Worth exploring 10 个、Speculative 1 个。

## 非目标

- 不修改基线代码、配置或数据；不做动态验证、不启动 Hub/Node/runtime/浏览器；不触碰 `~/.agent-groups*`。
- 不重复全局缺陷 review（[2026-12-27-global-review.md](2026-12-27-global-review.md)，以及当时已合并的 78 个修复/门禁 task）里的 bug；本报告关注模块深度、seam、locality、可测试性与可导航性。
- 不提出具体接口、不开始 refactor、不新增产品功能；候选若涉及产品/架构约束会单独标注。
- 移动端布局仍按 PRD 暂缓；团队可见内容不出现 Boss 的术语边界不变。

## 近期热点（git 观察）

- 后端：`internal/app/tools.go`（近 80 次提交中出现 50 次）、`internal/domain/shared/types.go`（44）、`internal/domain/ports/ports.go`（34）、`internal/app/app.go`（32）、`rooms.go`（30）、`agents.go`（30）、`team.go`（29）、`delivery_replay.go`（29）、`tools_work.go`（27）、`internal/hub/server.go`（25）、`internal/node/executor.go`（24）。
- 前端：`web/src/components/leader/DesktopLeaderPage.vue`（35）、`web/src/styles/app.css`（32）、`web/src/api/types.ts`（27）、`web/src/components/project/DesktopProjectPage.vue`（26）、`web/src/composables/useLeaderRoom.ts`（24）、`web/src/types.ts`（23）、`web/src/lib/leaderView.ts`（20）。
- 跨层共同主题：最近 RT-07/08/13/14/15/17、CODE-07/10、AG-04/05/15 的修复，很多是“同一契约在不同实现里漂移/补一处漏一处”，这正是下面多个候选的架构根源。

## 跨分区观察

1. **同一状态机有多份实现**：delivery 状态机散在 9 个 delivery 文件 + App 内存 map；四个 runtime adapter 各自复制 queue/steer/cancel/turn 状态机；前端 CoSChat 与 CosAlert 各自实现 CoS 模型/重启逻辑。
2. **同一契约靠手写映射横穿多层**：`AgentSpec` / `Event` 在 `runtime`、`adapterproto`、`nodewire` 三处重复定义并逐字段搬运；前端消息类型两套并存、逐字段抄 40+ 行；新增一个字段要同步 6–8 处，漏改编译不报错。
3. **规则归属不清导致安全/可见性规则分散**：“团队面不出现 Boss”的投影逻辑由房间视图、投递信封、notice、hub_search、office routing 各自实现；“谁能看/收到哪条消息”有 8 个近义谓词和 5 处手写分页循环。
4. **测试落在与生产不同的 seam 上**：前端多数组件测试直接挂载不可达的 `BossRoom`；Go app 测试几乎全部经真实 SQLite（`ports.Queries` 145 个方法与 SQL 原语一一对应）；fake runtime 长在生产 `internal/runtime` 里并通过 supervisor 特判绕过 Driver 帧路径。

---

## A. Go 核心

### A1. 投递状态机拆散在 9 个 delivery 文件与 App 内存中
**强度：Strong**

- **文件**：`internal/app/delivery.go:42-1027`；`delivery_replay.go:51-1001`；`delivery_interrupt.go:45-418`；`delivery_auto_drain.go:60-392`；`delivery_budget.go`；`delivery_failure_class.go`；`delivery_requeue.go`；`delivery_resolved.go`；`delivery_visibility.go`；`app.go:146-165`（pending/inflight/deliveryLocks/deliveryCancelled）；`instruction_refresh.go:153`、`notices.go:283`。
- **问题**：pending→dispatched→applied/failed 的生命周期同时活在 SQLite 行、App 上 6 组内存 map/锁、9 个文件和通知/指令刷新里。终态不可覆写、seq 单调、取消优先、重放去重等规则在 `deliverChunkLocked`（`delivery.go:410-575`）、`processReplayRowLocked`（`delivery_replay.go:735-897`）、`delivery_auto_drain.go:275` 多处重述；live、system 与 replay 仍是多条发送/渲染路径（`delivery.go:656`、`delivery_replay.go:846-862`）。9 个 delivery 测试全需完整 App+SQLite+fakeRuntime，ack 丢失、乱序、取消竞态很难直接构造。
- **方案**：抽出深模块 `DeliveryCoordinator`，独占 per-agent 锁、seq、队列、取消标记、重试预算、resolved watermark 与 replay 决策；只暴露 Enqueue/Replay/Cancel/Requeue/Drain；持久化、runtime 发送、事件、notice 用窄接口注入；App 只保留房间/会话编排。
- **收益**：状态机 single owner；时序不变量可纯内存单测；新投递语义改一处；CODE-07/10 这类并发修复有稳定落点。
- **Before / After**：
```text
Before: App{9 files + 6 maps/locks} ─▶ 多条发送/重放/渲染路径
After:  App ─▶ DeliveryCoordinator(单一状态机) ─▶ Store / Sender / Events
```

### A2. “谁能看/收到哪条消息”没有统一模块：8 个谓词 + 调用方自写循环
**强度：Strong**

- **文件**：`internal/app/office_routing.go:167-554`（`messageDeliverableTo` / `messageVisibleIgnoringSite` / `messageUnreadForAgent` / `readVisibleForAgent` / `visibleMessagesAfter` / `visibleHistoryMessagesAfter` / `explicitThreadVisibleForAgent` / `threadMessagesAfter`）；调用点 `delivery.go:466`、`delivery_replay.go:804`、`delivery_requeue.go:96`、`delivery_resolved.go:132`、`room_say_gate.go:96`、`notices.go:201`、`hub_search.go:265`、`tools.go:517/532`。
- **问题**：site、office 路由（含 `BossAuthored` 例外）、线程、自己的消息、CoS 例外、resolved watermark、inflight 被拆成近义谓词，每个入口自行组合 site/floor/read cursor 并自写分页循环（`room_say_gate.go:61-139`、`notices.go:185-220` 各写一遍 `RoomMessagesAfter` 页循环）；改一条规则要核对 8 处，测试要为 room_read、notice_list、room_say gate、hub_search、投递各铺一遍场景。
- **方案**：收进深模块 `Inbox/Visibility`，输入 `Viewer{agent, role, siteRoom, read cursors, resolved floor, inflight}`，内部拥有规则与分页，输出 `CanRead`/`VisiblePage`/`Unread`/`BlockingUnread`/`Deliverable`；读、搜、通知、投递、gate 全部共用。
- **收益**：规则矩阵单点可测；调用方不再知道 site/floor 如何组合；新房间或路由规则改一处。
- **Before / After**：
```text
Before: room_read / notice / gate / search / deliver / replay ─▶ 8 谓词 + 5 处手写循环
After:  各入口 ─▶ Inbox(Viewer) ─▶ 规则 + 分页
```

### A3. Boss/团队投影脱敏按入口重复实现
**强度：Worth exploring**

- **文件**：`internal/app/cards.go:49-63`（`DecorateMessageForAgent`）；`delivery_replay.go:846-862`（手写剥离 ViewID/ViewURL/BossAuthored）；`notices.go:172-229`、`hub_search.go:306-322`、`refs.go:63`、`office_routing.go:59-88`、`work_decisions.go:28`、`request_decisions.go:275-456`。
- **问题**：“团队面不出现 Boss”是 glossary / AGENTS 的硬约束，但由各读路径自行实现：房间视图走 `cards.go`，投递信封又手写一遍，notice 自己映射作者名，hub_search 自己定字段白名单，office 路由再按 `BossAuthored` 分支。新读路径或新字段最易漏。
- **方案**：建立单一 `ViewerProjection`（受众 Boss / CoS / Team），同时拥有字段剥离、`decidedBy` 改写、作者名与 ref 规范化；REST/MCP/SSE/notice/投递信封统一先投影再输出；用 fixture × audience 表驱动测试断言 Team 输出无 Boss 痕迹。
- **收益**：约束一处实现，新字段默认按白名单安全；测试从多入口端到端变为投影矩阵。
- **Before / After**：
```text
Before: 存储消息 ─┬─ cards.go ─▶ 房间视图
                 ├─ replay.go 手写 strip ─▶ envelope
                 ├─ notices.go 作者映射 ─▶ notice
                 └─ hub_search.go 白名单 ─▶ search
After:  存储消息 ─▶ ViewerProjection(Boss|CoS|Team) ─▶ 所有出口
```

### A4. Request 生命周期横跨四文件，读取时全量回扫并重校验
**强度：Worth exploring**

- **文件**：`internal/app/request_decisions.go:638-754`（发送校验/计划）、`:107-166`（撤回）、`:914-1135`（Boss 裁决）；`work_decisions.go:92/191/369/511`；`pending_requests.go:76-193`；`issue_owner.go:35-79`；`work_overview.go:49`。
- **问题**：handback/final_rollup/proposal 的合法性在发送前两次、裁决时、投影时反复重算；`pendingRequestSnapshot` 被 `decorateIssue`/`decorateIssues`（即 `ReadIssue`/`ListIssues`/`toolIssueRead`）调用，每次扫描所有未关闭的 Leader 房间全部消息（`pending_requests.go:107` 的 `RoomMessagesAfter(..., 0, 1000000)`），并对每条请求重新查库校验（`:136`）。新增一种请求要同时改四个文件与 `shared.Content` 类型；生命周期没有单一 owner。
- **方案**：提取 `Requests` 深模块，集中 kind 规则、发送校验、投影、裁决副作用与撤回；读模型改为按 room/issue 的增量视图或带写入失效的进程内缓存，避免每次读取全量回扫；是否持久化另议。
- **收益**：kind 规则一处；issue 读取不随消息历史线性变慢；新增 kind 改一个模块。
- **Before / After**：
```text
Before: send→validate*；decide→work_decisions 再校验；
        issue_read/work_overview→pendingRequestSnapshot 全量扫 Leader 房间并逐条查库
After:  send/decide/read ─▶ Requests(kind 规则/投影/裁决/撤回) ─▶ 增量索引/缓存
```

### A5. 145 方法的 `ports.Queries` 是 SQLite 镜像，不是可替换接缝
**强度：Worth exploring**

- **文件**：`internal/domain/ports/ports.go:16-281`（`Queries` 接口 145 个方法）；30 处 `WithTx`（`issues.go:364`、`task_tools.go:289/458/750/864/971`、`delivery_replay.go:306`、`rooms.go:439` 等）；447 处 `a.store.`；`internal/app/testenv_test.go:407-450` 所有 app 测试起真实 `sqlite.Open`；`internal/infra/sqlite/store.go:17-50` 一个 `conn` 实现全部方法。
- **问题**：接口与 SQL 原语一一对应（`CursorGet`/`CursorSet`、`MessagesAfter`、`UpdateIssueCAS(old,new)`、`FinalizeDeliveryCAS` 等），业务不变量一半在 app 事务脚本、一半在 SQL 条件更新；145 方法接口无法手写替身，app 单测被迫跑 SQLite；`updateIssueBy`（`issues.go:349-628`）280 行把权限、字段校验、状态机、CAS、任务收敛、撤请求、审计、通知塞进一个事务回调，30 个事务边界各自选型。
- **方案**：按聚合拆窄端口（Issues、Rooms、Delivery、Notices、Agents 等）加显式 UnitOfWork；将跨表不变量收进聚合方法（如 `TransitionIssue`/`CompleteDelivery` 内部做 CAS 与副作用），调用方不再感知 CAS；先迁 issue、delivery 两个高 churn 聚合。
- **收益**：领域规则可用 fake 纯测；SQLite 细节留在 adapter；改表/加索引不惊动业务层。
- **Before / After**：
```text
Before: App 用例 ──145-method Queries──▶ SQLite（CAS/事务/校验各占一半）
After:  App 用例 ─▶ Issues/Rooms/Delivery 聚合端口 ─UnitOfWork─▶ SQLite
```

### A6. 72 个 MCP 工具的契约、解码、权限与事务混在 app 的 init 注册表
**强度：Worth exploring**

- **文件**：`internal/app/tools.go:19-109`（全局 `toolRegistry`/`init`，`registerTool` 散在 15 个文件）、`:137-174`（`CallTool`）、`:611-1029`（`parseRoomSayArgs` + `toolRoomSay` 316 行）；`task_tools.go:430-697`（`toolTaskUpdate` 事务内权限/校验/审计）。
- **问题**：工具 schema 是手写 JSON 字符串，和 handler、Go 参数结构、权限判断、响应 envelope 分离；复杂 handler 直接持有事务，`room_say`/`task_update` 各 300 多行，难单测也难比对 HTTP 同用例。工具契约近月高频改动（`tools.go` churn 最高；AG-04/05/12/15 连续修契约），正是双真相的代价。
- **方案**：每个工具收敛成一个 descriptor：类型化参数（schema 由其生成或强校验同源）、权限谓词、薄 handler；事务/校验/副作用移入 app 用例函数；`CallTool` 只管限流、超时、审计与调度。
- **收益**：契约/权限/参数一处定义；handler 可测；schema 不再漂移。
- **Before / After**：
```text
Before: 15 文件 init(){registerTool("x", desc, 手写 schema, handler)}；handler=解码+权限+WithTx+响应
After:  ToolDescriptor{参数/schema, 权限, handler} ─▶ App use case
```

### A7. `domain/shared/types.go` 是 1561 行万能 DTO，削弱 domain 模块
**强度：Speculative**

- **文件**：`internal/domain/shared/types.go:1-1561`（Agent、Message、Issue、WorkOverview、CreateAgentInput、MetaOutput、PromptDefaults、Content JSON 编解码、旧字段 Reference 等）；130 个非测试 Go 文件 import 它（app、sqlite、hub、node、各 domain 包）。
- **问题**：名为 “minimal shared kernel”，实际把领域实体、命令、HTTP/MCP view DTO、事件负载和 JSON 编解码全堆一起；`domain/agents`/`domain/work` 只剩校验函数，类型与规则分离；node 执行面为了错误码/RuntimeDSH 也依赖全部控制面 DTO；改一个视图字段全仓重编译，新人要在 1561 行里分辨领域形态与传输形态。
- **方案**：拆成小 shared kernel（错误码、角色/运行时常量）、各 domain 自有实体与规则、app/hub 各自的 adapter view DTO；node 只依赖 kernel。分阶段迁移，先迁 work/agents 实体与视图。
- **收益**：领域包变深、类型与规则同址；执行面依赖面缩小；导航与变更半径缩小。
- **Before / After**：
```text
Before: shared(实体+命令+视图+编解码) ◀─ 130 文件（含 node）
After:  shared-kernel(错误码/常量) ◀─ node；domain/* 实体+规则；app/hub view DTO
```

---

## B. Runtime / Node

### B1. Adapter 各自复制交付/回合状态机：抽一个共享 Turn/Delivery 引擎
**强度：Strong**

- **文件**：`internal/runtime/adapters/claude/claude.go:931-1049`、`codex/codex.go:951-1100`、`pi/pi.go:988-1144`、`opencode/opencode.go:1333-1470`；重复的 `tokenCounts`/`deltaTokenCounts` 在 `codex/codex.go:1198-1245` 与 `opencode/opencode.go:225-260,379`；`adapterutil/adapterutil.go` 只有 Emitter/扫描/错误文本分类。
- **问题**：每个 adapter 都重写一套 `queue`+`queueLimit`、idle-steer→`agent-idle` 降级、忙时 steer 拒绝、`ExpectedTurnID` 条件取消、turn 定时器、`finishTurn` 后 `dispatchNextQueued`、usage 增量基线、`INVALID_ARGUMENT/QUEUE_FULL/STEER_FAILED` 等字面量。近期的 RT-08/13/14/17 都是“只改了一个 adapter”的修补，说明契约没有单一归属；测同一行为要 mock 四套 vendor 协议。
- **方案**：在 `adapterutil` 建一个深的 `TurnEngine`，由它拥有请求队列、活跃回合、steer 降级/拒绝判定、条件取消匹配、定时器、usage 累加与 delta 基线、事件发射；各 adapter 只实现窄接口（启动回合、注入 steer、中断、恢复 session、进程退出）。各 adapter 的协议细节不塞进引擎。
- **收益**：4-T6 交付契约与统一事件形状只有一个实现和一组单测；新 runtime（按接入标准）接入只需写 vendor 操作；conformance 仍是黑盒验收。
- **Before / After**：
```text
Before: supervisor → [claude 状态机][codex 状态机][pi 状态机][opencode 状态机]  (各写 queue/steer/cancel/usage)
After:  supervisor → AdapterDriver(仅 spawn/RPC/SSE) → adapterutil.TurnEngine(唯一契约)
```

### B2. `AgentSpec` / `Event` 三处重复定义 + 手工字段映射
**强度：Strong**

- **文件**：`internal/runtime/port.go:90-125,136-175,181-186`；`internal/runtime/adapterproto/adapterproto.go:78-123,175-195`；`internal/nodewire/nodewire.go:298-338,429-456`；映射函数 `internal/runtime/driverproc.go:32-82`、`internal/app/node_broker.go:726-745,849-904`、`internal/node/executor.go:1846-1943,2097-2121`。
- **问题**：同一个 `AgentSpec` 被 `specToWire`→`runtimeSpec`→`driverConfig` 逐字段搬运，`Skill`/`Event` 也各三/两份；`runtime.Event` 与 `nodewire.AgentEvent` 手工互转。新增 `usage`、`turnToken/turnRev`、git 身份时每个字段都要同时改 6–8 处（如 RT-15 触及 broker/reconciler/executor/nodewire 7 个文件），漏改编译不报错，只会在线上静默丢字段。
- **方案**：建一个不依赖其他内部包的中立 DTO 包（含带 v1 `omitempty` JSON tag 的规范 `AgentSpec`/`Skill`/`Event`）。`runtime`、`adapterproto`、`nodewire` 复用或嵌入它；只有真正本地化的差异（Cwd/WorktreePath/Token/Env、node 工作区）留在边界映射。工具产物/会话名等字段同名同义只定义一次。
- **收益**：一个字段一处声明；映射只剩少数显式差异，可被穷举对比测试守住；协议 v1 兼容不变。
- **Before / After**：
```text
Before: runtime.AgentSpec → specToWire → nodewire.AgentSpec → runtimeSpec → runtime.AgentSpec → driverConfig → adapterproto.Config
After:  internal/protocol.AgentSpec / Event (唯一中立 DTO) ← runtime.port / nodewire 均引用；边界只映射 local-only 字段
```

### B3. `runtime.Port` 太浅，能力靠类型断言探测；两套执行实现能力矩阵不同
**强度：Strong**

- **文件**：`internal/runtime/port.go:190-196`（仅 5 方法）；`internal/app/delivery.go:963-1015`（5 级类型断言链）；`internal/app/delivery_interrupt.go:138-142,169-175,194-199,249-258,280-289`；`node_reconciler.go:610-617`；`agent_recovery.go:148,172`；`metrics.go:110`；`app.go:341-345`；`nodeExecution` 分支约 30 处。
- **问题**：app 实际依赖十余项能力（`SendWithSeqResult`/`ActiveTurnInfo`/`CancelWithToken`/`SessionID`/`State`/`CachedDelivery` 等），但都在调用点用匿名接口探测；`nodeBroker` 无 `State`，`Manager` 无 `SendWithSeqResult`/`CancelWithToken`，同类问题在不同入口走不同探测链（如 `deliveryRuntimeHasActiveTurn` 只认 `State`，`deliveryAgentActivity` 认 `ActiveTurn`）。同时 `nodeExecution` 分支把“这是 node 模式”的判断散落到 delivery/interrupt/recovery/deferred-restart 等业务逻辑里，测试用 `Manager`、生产用 broker，两条路径各自演进。
- **方案**：把 app 需要的执行面收成一个显式、完整的 `AgentRuntime` 契约，明确“已知/未知”与 seq 语义，由 `Manager` 与 `nodeBroker` 完整实现；node 专有的 pre-wake、seq 重放、连接等待收进 broker，app 不再按 `nodeExecution` 分叉行为。为两个实现跑同一套契约测试。
- **收益**：调用方看一个接口就够；消除匿名接口断言与能力差异导致的盲区；测试路径更接近生产。
- **Before / After**：
```text
Before: app → Port(5) + 7 处匿名断言 + 30 处 if nodeExecution →（Manager | nodeBroker 能力不一致）
After:  app → AgentRuntime（完整契约）→ Manager / nodeBroker；两实现共用契约测试
```

### B4. “哪个回合在跑”有四个各自裁决的真相源
**强度：Worth exploring**

- **文件**：`internal/app/node_broker.go:272-300,980-1087,1117-1222`（snapshot/ack/event 合并）；`internal/node/executor.go:468-544,559-564,970-1007,1136-1141,1250-1253,1591-1594,1626-1760,1788-1843`（散落 8 处改 `processState/turnActive/activeTurnToken/turnRev`，Snapshot/HealthDigest 各自再推导）；`internal/app/node_reconciler.go:407-420,580-600`；`internal/app/delivery_interrupt.go:136-182`；`internal/app/nodes.go` hello 收敛。
- **问题**：同一问题（agent 是否在跑、跑哪个 turn、是否新鲜）分别由 Node executor 内存状态、Hub snapshot 投影、heartbeat digest、DB agent 状态回答，`BootID/TurnRev/EventSeq` 排序规则在 Node 生成端和 Hub 合并端各写一份；reconciler 需同时读 digest 与 proj 再比 token，delivery 再读另一套投影。每加一种观察渠道都要在多个入口补 fallback。
- **方案**：Node 端抽出单一 `AgentRuntimeState` 深模块，所有状态迁移（start/deliver/stop/cancel/sleep/event）只经它，Snapshot/Digest/Ack 都查询同一视图；Hub 端抽出纯 `NodeTurnView` 归并 snapshot/event/ack/digest 并提供单一“active/token/freshness”查询，delivery、reconciler、hello 收敛共用。
- **收益**：排序与过期规则集中、可纯函数单测；避免 digest 与投影规则再次漂移。
- **Before / After**：
```text
Before: Node: 8 处直接改 st.* → Snapshot/Digest 各自读；Hub: digest + projection + DB 在多处比较
After:  Node: handlers → AgentRuntimeState → Snapshot/Digest/Ack；Hub: frames → NodeTurnView → 所有消费者
```

### B5. DSH 绕过 Driver 抽象：两套帧协议与两套 supervisor 处理
**强度：Worth exploring**

- **文件**：`internal/runtime/dsh.go:28-63`（`dshFrame`）、`dsh.go:111-199`（`handleDSHFrame`）；`internal/runtime/driverproc.go:312-359`（`handleDriverFrame`）；`internal/runtime/supervisor.go:1092-1150`（同时接 `data map` 与 `flat *dshFrame`）、`805-850`（send/cancel 按 runtime 分支）。
- **问题**：DSH 与其余 4 个 driver 讲同一套 ready/send_result/cancel_result/event 语义，却用两个帧结构、两个解码器和两套处理函数；supervisor 维护扁平-frame 兼容 shim，按 runtime 名称分三路。因此 RT-13 的 `idempotencyKey` 等新协议能力只存在于 `adapterproto`，DSH 路径天然缺失且不易发现。
- **方案**：统一使用一个帧/事件结构（`adapterproto.Frame`），把 DSH unix socket 传输包成一个 driver 适配层（仅负责 Host 启动、socket 监听、连接替换），帧处理与 supervisor 只保留一份。
- **收益**：所有 runtime 共享同一帧语义与错误处理，新增 driver 能力不再漏 DSH；supervisor 减少 runtime 名称分支。
- **Before / After**：
```text
Before: supervisor ─┬→ driverproc + adapterproto.Frame → handleDriverFrame
                    └→ dsh.go + dshFrame → handleDSHFrame (+ flat shim)
After:  supervisor → 单一 Frame 处理；DSH socket transport 适配到同一 Frame
```

### B6. Fake runtime 长在生产 runtime 包里，且绕过 Driver seam
**强度：Worth exploring（偏 Speculative）**

- **文件**：`internal/runtime/fakeruntime.go`（494 行）、`fakescript.go`（1289 行，引入 `gopkg.in/yaml.v3`）；`internal/runtime/manager.go:150-153,676-680`；`internal/runtime/supervisor.go:97-104,513-526,802-848`。
- **问题**：fake 通过 `supervisor` 特判分支直接调用内部方法（`handleRuntimeEvent`/`nextFakeTurn`/`sendFakeScript`），并随生产二进制编译；E2E 走的是这条旁路，而不是真实的 `Driver.Run`/`agentSupervisor`/`adapterproto.LineDecoder` 帧路径，因此 driver 帧/重启语义在 E2E 中未覆盖；core supervisor 背上 5 处 fake 专用字段与分支。
- **方案**：把 fake 实现成独立的 `adapterproto.Driver`（只按 env 注册，独立包），删除 manager/supervisor 的 fake 分支；E2E 仍可用 `AG_E2E_FAKE_RUNTIME` 注入，但经过与真 adapter 相同的 pipe/读取/重启路径。
- **收益**：测试 seam 与生产 seam 一致；runtime 核心变小、依赖变干净（去掉 yaml 生产依赖）。
- **Before / After**：
```text
Before: supervisor ─case "fake"→ fakeruntime(直接改 supervisor 内部)；E2E 绕过帧路径
After:  supervisor → Driver.Run（真 adapter 与 fake 同一路径）
```

---

## C. Web 前端

### C1. CoS 模型/重启控制有两份常驻实现（且已漂移）
**强度：Strong**

- **文件**：`web/src/components/CoSChat.vue:411-562`；`web/src/components/CosAlert.vue:34-198`；`web/src/components/DesktopShell.vue:87,104`；`web/src/lib/nodeRuntimes.ts`。
- **问题**：`CoSChat` 与 `CosAlert` 在同一个 `DesktopShell` 中同时挂载，却各自实现了一整套 CoS runtime 选择、模型候选、无节点原因、错误文案、换模型、重启、刷新模型列表（`cosRuntime`、`modelOptions`、`noNodeReason`、`modelError`、`modelHintText`、`toggleModelPanel`、`retryCosModels`、`chooseModel` 几乎逐行相同）。两者已经漂移：`CosAlert` 用 `restartAgent` + `applyRecoveredAgent` 立即回写，`CoSChat` 走 `cosStore.restart()`。改一处换模型/重启语义必须同步两处，测试也分成 `cos-status.test.ts` 与 `cos-chat` 两条路径。
- **方案**：把这组「CoS 模型恢复」状态与动作收敛为一个 headless composable（或一个纯呈现的恢复面板组件），统一 runtime 匹配、模型刷新、换模型后重启和错误继承规则；`CosAlert` 与 `CoSChat` 只保留各自外壳。
- **收益**：规则只有一个家；两处界面共享同一测试 seam；消除已出现的恢复路径差异。
- **Before / After**：
```text
Before: DesktopShell ├─ CosAlert ── 模型/重启逻辑 A（restartAgent + 回写）
                      └─ CoSChat  ── 模型/重启逻辑 B（cosStore.restart）
After:  DesktopShell ├─ CosAlert ─┐
                      └─ CoSChat  ─┴─ 同一个 useCoSModelControl / 恢复面板
```

### C2. Boss 房间有两份视图：线上版 CoSChat 与不可达的 DesktopCoSPage/BossRoom
**强度：Strong**

- **文件**：`web/src/components/RouteContent.vue:26,46`；`web/src/router.ts:169`（无 `cos` 真实路由；`routePath` 的 `cos` 返回 `/rooms`）；`web/src/components/leader/DesktopCoSPage.vue:5,83-97,235-300`；`web/src/components/BossRoom.vue:46,96-185`；`web/src/components/CoSChat.vue:89,96-102,285-343,388-405`；测试 `web/test/smoke/room-window-scroll.test.ts:766`、`send-failure.test.ts:249`、`room-drafts.test.ts`、`message-stream.test.ts:233`、`web/test/rooms/boss-room-scroll.test.ts`。
- **问题**：`viewRouteFromRouter` 永远不会产出 `{name:'cos'}`，`routePath({name:'cos'})` 返回 `/rooms`，所以 `DesktopCoSPage` 不可达；线上 Boss 房间是常驻 `DesktopShell` 的 `CoSChat`。但 `CoSChat` 和 `BossRoom` 都各自调用 `useBossRoom()`，并各自复制草稿 key、发送/清草稿、未读分隔线定位、滚动同步、`buildMessageStream`；多数 smoke 测试却直接挂载不可达的 `BossRoom`（其 22 个 props 基本就是转发实现）。若 `DesktopCoSPage` 被挂载，会和常驻 `CoSChat` 同时实例化两份 `useBossRoom`。
- **方案**：保留唯一的 Boss 对话内容组件（消息流、未读分隔、草稿、输入与发送），由 `CoSChat` 外壳组合；删除无路由的 `DesktopCoSPage` 路径与测试专用转发层 `BossRoom`，把相关测试改挂真正上线的组合。符合 PRD §6.1「CoS Chat 浮在所有页面上」且页面清单没有独立 CoS 页。
- **收益**：测试对象与实际运行一致；一份滚动/未读/发送逻辑；删掉约两份重复实现而非搬家。
- **Before / After**：
```text
Before: 线上  DesktopShell → CoSChat ───── useBossRoom()
        死路  RouteContent → DesktopCoSPage → BossRoom ─ useBossRoom()
        测试  mount(BossRoom)（覆盖的是死路组件）
After:  DesktopShell → CoSChat → BossConversation（唯一实现，测试挂它）
```

### C3. 消息模型三套并存 + 逐字段手写映射
**强度：Strong**

- **文件**：`web/src/api/types.ts:245,283`；`web/src/types.ts:41,76,117`（`ChatMessage` 未被引用）；`web/src/lib/leaderView.ts:258-290,291-322,324-370`；`web/src/components/ui/MessageBubble.vue:14`、`ThreadPanel.vue:3`、`MessageThread.vue:3`。
- **问题**：同一条消息有 API 的 `Message/ChatMessage`、原型视图的 `Message/ThreadReply/ChatMessage` 两套类型，`leaderView.baseMessageFields` 和 `threadReplyOf` 又各自 20+ 行逐字段复制；新增 `viewId/viewUrl` 时要改三处类型、两处映射及多个组件（见 `ca269645`、`e01328eb`），漏一处不会编译报错，只会静默丢字段。`types.ts` 的 `ChatMessage` 已是死定义。
- **方案**：以规范化后的 API `ChatMessage` 作为唯一消息模型，删除重复的 `Message/ThreadReply/ChatMessage`；显示名/seed/角色/引用由一次派生（spread + 少量转换）得到视图类型，组件直接消费派生结果。
- **收益**：新增消息字段集中到一处；类型检查能发现遗漏；消息渲染的测试只需针对一个派生入口。
- **Before / After**：
```text
Before: api.Message/ChatMessage ─┐
        types.Message/ThreadReply ─┴→ baseMessageFields + threadReplyOf（手工抄 40 字段）→ UI
After:  api.ChatMessage ──派生(seed/role/quote)──→ MessageView ─→ UI
```

### C4. 「房间 ↔ Leader」身份规则复制了四次
**强度：Worth exploring**

- **文件**：`web/src/composables/useLeaderRoom.ts:72-100`；`web/src/lib/roomList.ts:49-53,94-113,115-131`；`web/src/components/leader/DesktopLeaderPage.vue:95-104,169-188,199-214`；`web/src/components/leader/DesktopCoSPage.vue:64-77`。
- **问题**：`room.kind` 归类（`leader|direct`、`office|work`）、从 room 找 leader、从 leader 找 direct room、路由段是 room id 还是 leader id，分别实现在 composable、列表 view model 和页面里，且回退顺序不同：`roomLeaderId` 依次查 members 角色、`agentId`、`directRoomId`、成员 id、`roomIdsByAgent`；`resolveLeaderId` 只做前几种；`useLeaderRoom.routeRoomId` 则只认已知 kind 且需要 `roomsById` 命中。`DesktopCoSPage` 还整段复制 `directRoomIds`/归档计数。
- **方案**：建一个纯函数模块（如 `roomIdentity`）统一 `roomKindOf`、`resolveRoomLeader(room, leaders)`、`directRoomOfLeader`、`isTeamRoomKind`，store/composable/页面只调用它；页面不再直接写 `room.kind === '...'`。
- **收益**：身份规则单点、可表驱动测试；路由解析与列表解析不会各自漂移；新增房间类型只改一处。
- **Before / After**：
```text
Before: useLeaderRoom ─┐
        roomList       ├─ 4 份 kind/leader/room 推断（回退顺序不同）
        DesktopLeaderPage ─┤
        DesktopCoSPage ─┘
After:  lib/roomIdentity ← useLeaderRoom / roomList / 页面
```

### C5. 知识文档生命周期分散在 workspace、DocsPanel、BoardView、events store
**强度：Worth exploring**

- **文件**：`web/src/components/project/useProjectWorkspace.ts:219-241,731-830,1001-1024`；`web/src/components/docs/DocsPanel.vue:42-55,187-215,244-269,284-315`；`web/src/components/docs/BoardView.vue:111-142,665`；`web/src/stores/events.ts:159,186`。
- **问题**：理解「打开文档 → SSE 更新 → 编辑/保存 → 刷新/高亮」要在四层间跳：文件树/文件/白板加载和 `fileContent/board` 状态在 `useProjectWorkspace`；`updateKnowledgeFile`、`editBoard`、自回声判定、合并刷新（`coalesced`）、外部更新不覆盖草稿在 `DocsPanel`；编辑冲突/草稿在 `BoardView`；SSE 事件解析在 `events` store；页面再通过 8 个回调 props 串起来。UI-13 这类「刷新与草稿/滚动」缺陷正落在这些层的缝上；测试必须挂整个 `DesktopProjectPage` + 假 Hub 才覆盖到一个保存往返。
- **方案**：抽出一个文档会话 composable/store（树 + 当前文件 + 白板 + 加载/保存/SSE 刷新/自回声/合并），URL 仍是路径来源；workspace 只做路由与项目壳，`DocsPanel`/`BoardView` 只做呈现与编辑状态。
- **收益**：文档规则一个家；既能用假 Hub 单测会话，又能保留页面 smoke；消除回调链和状态双主人。
- **Before / After**：
```text
Before: workspace(加载/状态) ─8 callbacks→ DocsPanel(保存/SSE/自回声) → BoardView(编辑)
        events store(SSE 解析)
After:  useProjectDocument(文档会话) → workspace / DocsPanel / BoardView（只呈现）
```

### C6. 路由知识散在六处 switch，`cos` 是半接线伪路由
**强度：Worth exploring**

- **文件**：`web/src/types.ts:17-30`；`web/src/router.ts:38,158,195,293`；`web/src/components/RouteContent.vue:26-54`；`web/src/lib/pageContext.ts:97-160`；`web/src/components/project/useProjectWorkspace.ts:90-104,871-1021`；`web/src/components/project/DesktopProjectPage.vue:160-165`；`web/src/components/leader/DesktopLeaderPage.vue:191-278`。
- **问题**：同一个 `Route` 联合类型被 6 处平行 switch/条件串解释：`routes[]`、`routePath`、`routeMeta`、`viewRouteFromRouter`、`RouteContent` 分发、`pageContext` 的 `pathOfRoute`/标签，再加各页面里的 `name === 'project-issue'` 等分支（`useProjectWorkspace` 内十余处）。加/改一个页面要同步多处；`cos` 在联合类型、`routePath`、`RouteContent`、`DesktopCoSPage` 都有分支，却唯独没有真实路由，正是这种分散导致的断口。
- **方案**：一张路由描述表（按 route name 定义路径生成、meta、所属页面壳、参数转换、页面类别谓词），`router.ts`、`RouteContent`、`pageContext` 和各页的类别判断从表派生；页面只问「是否项目详情/房间路由」而不比对字符串。
- **收益**：新页面集中改表；路径与 `Route` 可做全表往返契约测试；消除伪路由和散落字符串。
- **Before / After**：
```text
Before: Route 联合 ← routes[] / routePath / routeMeta / viewRouteFromRouter /
        RouteContent / pathOfRoute / 各页面 name 判断（6+ 处）
After:  routeDescriptors 表 → 派生 router、routePath/meta、页面分发、上下文标签
```

---

## 交叉关系与合并建议

- **A7（shared 拆分）与 B2（中立 DTO）方向一致**：B2 是协议/DTO 去重的一块，A7 范围更大（领域实体 / view DTO / kernel）。可以先做 B2 的规范 `AgentSpec`/`Event`，借机划清 kernel 边界；A7 留作更长线的迁移。
- **C2 与 C6 相邻**：C2 先删除不可达的 `DesktopCoSPage`/`BossRoom` 与死路由分支，C6 再把其余路由知识收进描述表；先做 C2 能把测试拉回线上组件。
- **A1（DeliveryCoordinator）与 B4（回合真相源）互补**：A1 管 Hub 侧投递状态机与内存锁，B4 收口 Node executor 与 Hub 投影的 “active turn” 真相；先做 A1 不需要改 Node 协议。
- **B1（TurnEngine）与 B2/B3/B4 同属 runtime 契约层**：B1 收口回合/队列/取消/usage 行为，B2 去重数据契约，B3 收口 app 依赖的 runtime 契约，B4 收口回合状态投影；可分批做，不必一次动全层。
- **C1 与 C3 是改动面较小的前端收口项**：不改变可见行为，适合在后续浏览器验收前或验收后独立完成。

## Top recommendation

**先做 A1（DeliveryCoordinator）。** 理由：

1. delivery 是最近修复最密集、并发不变量最多、最容易“补一处漏一处”的区域；但它的复杂度目前分散在 9 个文件、SQLite 行与 App 的 6 组内存状态里。
2. 先抽 “per-agent 锁 + 取消标记 + replay outcome/重试预算” 这一小片成深模块，**行为不变、无需 schema 变更**，即可建立快速纯内存时序测试；再把 live/system/replay 接到同一状态机。
3. 它不触碰 domain 边界、不改变对外协议，风险和前置依赖最小；后续 A2/A3 也能复用稳定的投递与受众语义。

紧随其后的两项：

- **B1（共享 Turn/Delivery 引擎）**：收益同等大，但需要逐个 adapter 迁移并由 conformance 兜底；建议单独排期、先抽纯逻辑再替换 adapter。
- **C1（CoS 模型/重启控制收口）**：改动边界小、两条线上路径已出现漂移，可作为前端侧第一个架构整理项；C2 紧随其后清理死路测试对象。

## 约束与待决

- **不改变对外契约/产品语义**：B1/B3 必须保留常驻 driver、steer/取消/降级语义与旧节点兼容默认值（无 token 不取消等）；B2 保留 nodewire 字段名、`omitempty`、Token 不过线规则；所有候选不新增功能、不改 Team/Boss 术语边界。
- **Schema/持久化**：A1–A3、A5–A7、B1–B6、C1–C6 均无需改表；A4 若要持久化 pending request 投影会触碰 `docs/architecture.md` “不落库、按需派生”的约定和发布后 schema 迁移规则，建议先做模块化 + 进程内缓存，持久化单独立项决策。
- **验证**：本报告是静态 review，候选中的行号/行为证据来自只读阅读；动手前需按候选做一轮 grilling（约束、依赖、测试留存）并补失败测试或行为对比测试。基线 `650a2dd2` 的 `make check` 已通过，但本报告未运行 `make verify` / `make e2e`。
- **下一步**：由 Boss/Leader 选一个候选进入设计与 grilling；在此之前不改代码、不预先定接口。

## 落地状态（2026-12-28）

按 Boss 确认范围（先完成 B1 其余 adapter 和 B3 剩余，已开始的 A4 继续做完，其余候选转后续 issue）在 `issue/10-integration` 完成并合并：

- **已完成**：
  - A1 DeliveryCoordinator 第一切片（`422967c2`）：per-agent 投递锁、cancel marker、retry budget。
  - A2 Inbox（`562077f0`）、A3 ViewerProjection（`f2ed2b9c`，旧 raw-Boss 作者对 Team 投影为 CoS 的修正 `32523974`）、A4 Requests + pending 投影进程内缓存（`0e80a6b6`）。
  - B1 共享 TurnEngine 迁移 Claude/Codex/Pi/OpenCode 全部四个 adapter（`c0beab1e`、`d44a3361`、`f98b6995`、`c60b2299`）。
  - B2 中立协议 DTO（`4876f50e`）；B3 runtime 契约 slice 1（`23a0284f`）+ slice 2 nodeExecution 收口（`d8c456fc`）。
  - C1（`0b62a1bb`）、C2（`8704f9cf`）、C3（`53a10fc3`）、C4（`f874a148`）、C5（`7510ed8e`）、C6（`4577ed80`）。
  - 集成验证：HEAD `c60b2299` 的 `make check` 通过（Go 全包、web 95 files / 1146 tests、preview 25 项、`PR gate OK`）。
- **后续 issue**：A5 #96、A6 #97、A7 #98、B4 #99、B5 #100、B6 #101；A1 收口剩余状态机 #102；B1 adapter 间共享 token usage 增量 #103；A4 pending 投影持久化/增量索引评估 #104。
