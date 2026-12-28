# 03 代码实现/缺陷静态 review

## 覆盖范围与方法

- 基线：`/Users/jinchao.chen/Desktop/agent/agent-group/.worktrees/issue-10-integration`（commit `ce38abc4`），只读审阅，未修改任何代码。
- 范围：`internal/app`（不含 runtime adapter / node executor 细节）、`internal/hub`、`internal/domain`、`internal/infra/sqlite`、`internal/infra/files`、`internal/infra/boards`、`internal/platform`、`internal/nodewire` 协议校验部分。runtime adapters / node executor 属另一节，不在此展开。
- 方法：逐文件阅读 + 关键路径交叉引用（HTTP/MCP 入口 → app 服务 → store SQL → 事件/投递/文件系统）+ 对候选缺陷回读源码确认行号与触发条件；执行 `go vet ./internal/app ./internal/hub ./internal/domain/... ./internal/infra/sqlite ./internal/infra/files ./internal/infra/boards ./internal/platform/... ./internal/nodewire`（通过，无输出）。未跑 `make verify`，未跑 E2E，未启动 Hub，也未触碰 `~/.agent-groups`。
- 已有静态 review（`docs/project/static-reviews/2026-12-27-agent-surface.md` 的 H-1~H-24、A-1~A-7，以及已修复的 H-1/H-2~16/H-19）不重复列入；以下均为新发现或与之独立的具体缺陷。严重级别：P0 阻塞发布 / P1 发布前应修 / P2 后续改进 / P3 观察。

## 发现清单

### CODE-01 [P0] EventBus 的 Publish 与 SSE 取消存在 send-on-closed-channel 竞态，可让整个 Hub 进程 panic

- 证据：`internal/platform/events/bus.go:54-64`（`Publish` 在锁内拷贝 `subs` 切片后立刻解锁，再循环 `select { case ch <- ev: ... }`）、`internal/platform/events/bus.go:88-96`（`cancel()` 在锁内 `delete(b.subs, id)` 后解锁，再在锁外 `close(out)`）；`internal/hub/sse.go:113-118`（每条 SSE 连接 `Subscribe` 并在 `defer` 中 `cancel()`）。
- 触发条件与后果：任意一个 Boss 页面连接 SSE 后刷新/关闭（或网络断开），同时任意 goroutine 调用 `bus.Publish`（房间消息、agent.status、delivery、site.changed 等几乎所有写操作都会发布事件）。时序：`Publish` 在锁内拿到含 `ch` 的快照 → 解锁；SSE handler 的 `cancel()` 删除并 `close(out)`；`Publish` 执行 `case ch <- ev`（对已关闭 channel 发送，`select` 的 `default` 不能避免 panic）。若 panic 发生在 HTTP handler goroutine，net/http 最多断掉该请求；若发生在后台 goroutine（`consumeRuntimeEvents`、delivery flush、node broker 事件消费者、reconciler 等均无 `recover`），整个 Hub 进程直接崩溃。SSE 断线是高频事件，此缺陷在正常使用中即可触发。
- 建议：不要在 `cancel` 中 `close(out)`（订阅者停止读取后由 GC 回收即可），或把“从订阅表删除 + 关闭”与“发送”放到同一把锁下并保证发送时受锁保护且不向已关闭 channel 发送；同时给后台 goroutine 加顶层 recover 作为兜底。补充并发 cancel/publish 的 `-race` 回归测试（现有 `bus_test.go` 仅测串行 cancel）。
- confidence：高
- 是否已核对代码：是（`bus.go:54-64, 88-96`，`sse.go:113-118`）

### CODE-02 [P1] updateIssueBy 在事务外读 issue 且在事务内整行覆盖，并发下丢失更新、绕过陈旧归属校验

- 证据：`internal/app/issues.go:334`（事务外 `a.store.GetIssue`）、`:347-350`（Leader 归属校验基于旧快照）、`:451-459`（owner 修改）、`:533-541`（`WithTx` 内直接 `q.UpdateIssue(ctx, r)`，不重读）、`internal/infra/sqlite/work_acceptance.go:176-180`（`UPDATE issues SET title, goal, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, updated_at, closed_at, archived_at`，无版本号/CAS）。对照：`internal/app/issue_owner.go:281-356` 在事务内重读后 `SetIssueOwner`；`internal/app/task_tools.go:57-59, 400, 681, 794, 890` 为 task 写路径提供了事务内重读与测试 hook，issue 写路径没有对应防护。
- 触发条件与后果：
  1. Leader L1（当前 owner）调用 `issue_update` 改 frame；请求在 `issues.go:334` 读到 owner=L1 并通过 `:348` 校验后，CoS 的 `issue_owner transfer`（或 Boss `PATCH /owner`）在事务内把 owner 改为 L2；随后 L1 的 `WithTx` 用旧快照 `UpdateIssue` 把 `owner_agent_id` 写回 L1，归属变更被静默回滚，审计却只留下 L1 的 frame 变更。旧归属变更的 `issue.transfer` 审计仍在，与最终数据不一致。
  2. CoS `issue_update` 修改 goal 与 Boss `cancel`/`reopen`/归档并发时，后提交者用旧快照覆盖 `status`/`closed_at`/`acceptance_round`/`archived_at`，可能出现已取消 issue 被改回 open、归档被撤销、或 `convergeIssueTasksTx` 按陈旧状态收敛任务。
  3. Leader L1 通过旧快照校验后、提交前 owner 已转给 L2，L1 仍获得一次本应被拒绝的 frame 写入（陈旧授权）。
- 建议：把 `GetIssue`、角色/归属校验、字段校验与写入全部放进同一个 `WithTx`（`q.GetIssue` 重读），只更新实际改变的列；给 `UPDATE issues` 加 `WHERE id = ? AND updated_at = ?`（或 `version` 列）做 CAS，冲突返回 `CONFLICT`；参照 `task_tools` 增加事务内 recheck 测试 hook 覆盖并发 transfer/cancel。
- confidence：高
- 是否已核对代码：是（`issues.go:325-547`、`work_acceptance.go:176-180`、`issue_owner.go:281-356`、`task_tools.go:25-59`）

### CODE-03 [P1] agent 启动/停止状态写缺少 CAS 与互斥：并发重复 Spawn、迟到 ack 复活已停/已归档 agent、停止失败仍报成功

- 证据：`internal/app/agents.go:273-286`（仅凭一次 `GetAgent` 状态判断是否启动，无锁）、`:373-375`（无条件 `UpdateAgentStatus(starting)`）、`:376-402`（`Spawn` 等待 ack 后无条件 `UpdateAgentStatus(idle)`）、`:384`（Spawn 失败无条件写 `error`）、`:417-437`（`StopAgent` 忽略 `runtime.Stop` 错误并继续 `UpdateAgentStatus(stopped)` 返回成功）、`internal/infra/sqlite/agents_rooms.go:115-117`（`UpdateAgentStatus` 无状态前驱条件，仅 `WHERE id = ?`）；`internal/app/node_broker.go:26-28`（`nodeStartAckTimeout = 3 * time.Minute`）、`:1312-1350`（`autoWakeAgent` 用 `lockAgentWake` 锁与 `startAgent` 不共享，可并发 Spawn）；`internal/app/m7_agents.go:244-265`（`DeleteAgent` 先 best-effort Stop，再在事务内写 `status=archived` + 撤销 token）；`internal/app/agent_view.go:365-378`（`buildAgentSpec` 读不到 token 文件时会重新 `ReplaceAgentToken` 并写文件）。
- 触发条件与后果：
  1. 并发两次 `POST /agents/{id}/start`（或 HTTP start 与 delivery `autoWakeAgent` 并发）：两者都读到 `stopped`/`error` 并通过 `:284` 判断，先后写 `starting` 并向 node 发 `hub.agent.start`，出现重复 Spawn 与 ack 竞争。
  2. 启动等待 node ack 最长 3 分钟期间，用户执行 Stop 或 Delete（archive）：Stop/Delete 写入 `stopped`/`archived`，ack 返回后 `agents.go:400` 无条件写回 `idle`。归档被撤销（`status` 不再是 `archived`，`startAgent` 的 `archived` 守卫失效；`DeleteAgent` 已撤销的 agent token 与仍留在磁盘的 token 文件不再匹配，进程以已撤销 token 运行、MCP 全 401）。Spawn 失败分支 `:384` 同样会覆盖并发 stop/archive 为 `error`。
  3. `StopAgent` 在 node 离线或 stop ack 超时时忽略错误、仍返回成功并把 DB 标成 `stopped`：节点上的 agent 进程可能仍在运行且 token 未撤销，可继续调用 MCP、发消息；而 reconciler 对 `stopped` 状态不再处理（`node_reconciler.go:442-445`），形成不可见的运行进程。对照 `internal/app/nodes.go:185-195` 的节点吊销路径使用了 `UpdateAgentStatusFrom` CAS，`StopAgent` 没有。
- 建议：每个 agent 的 start/stop/restart/delete 共用一把生命周期锁；所有状态迁移改为 CAS（`UpdateAgentStatusFrom` 只允许从预期状态出发），Spawn 返回后仅允许 `starting -> idle`，失败仅允许 `starting -> error`；Stop 失败要返回错误或进入 `stopping` 并重试，不能报成功；归档态作为终态禁止任何后续状态覆盖。
- confidence：高
- 是否已核对代码：是（`agents.go:273-438`、`agents_rooms.go:115-117`、`m7_agents.go:244-265`、`node_broker.go:26-28, 1312-1350`）

### CODE-04 [P1] BossConfigRollback 回滚到不同 runtime 时不清 session/内存会话，且空 model 会清空 agents.model

- 证据：`internal/app/admin.go:543-587`（`newRuntime := firstNonEmpty(cfg.Runtime, agent.Runtime)`、`newModel := cfg.Model`；事务只 `PutAgentConfig` 和 `UpdateAgentRuntimeModel`）；对照 `internal/app/agents.go:570-577`（model 空值保留旧值）、`:608-618`（`runtimeChanged` 时 `q.SetAgentSession(ctx, agentID, "", now)`）、`:647-654`（`a.broker.ForgetSession(agentID)` 与 `recordSwitchModelAttempt`）；`internal/app/agents.go:465-469` 注释及 `internal/app/node_broker.go:1337-1342` 注释明确记录旧 session 跨 runtime 会被新 runtime 拒绝（Claude UUID 传给 OpenCode 触发 400 循环）。
- 触发条件与后果：Boss 将某 agent 从 runtime A 切到 B（`UpdateAgentConfigBy` 正确清空 `session_id` 并 `ForgetSession`），随后通过配置审计执行 `BossConfigRollback` 回到 runtime A 的旧配置：回滚事务只更新 `agents.runtime/model`，`agents.session_id`（若期间 B 已写入新 session）和 broker 内存中的 session 均保留；下次 start/auto-wake 把 B 的 session id 注入 A 的 Spawn spec，复现已修复过的跨 runtime session 报错。另快照 `cfg.Model` 为空时，`newModel` 直接变成 `""` 并写入 `agents.model`（`UpdateAgentConfigBy` 会保留旧 model），且回滚切换 runtime/model 不写 `recordSwitchModelAttempt`，切换审计缺失。
- 建议：复刻 `UpdateAgentConfigBy` 的计算：`newModel` 为空时回退 `agent.Model`；计算 `runtimeChanged`（含继承后的有效 runtime），为真时在事务内 `SetAgentSession("", now)`、事务外 `ForgetSession`，并在 runtime/model 变化时调用 `recordSwitchModelAttempt`；对回滚切换 runtime 增加单测（含旧 session 残留断言）。
- confidence：高
- 是否已核对代码：是（`admin.go:543-587`、`agents.go:570-577, 608-654`）

### CODE-05 [P1] delivery 内存合并批次在优雅关闭和站点解析出错时被静默丢弃，已入库消息永久漏投

- 证据：`internal/app/delivery.go:61-71`（`dispatcher.stop()` 直接清空 `d.batches`，既不 flush 也不落 pending 行）、`:358-364`（`resolveSiteRoomID` 返回任意 `serr != nil` 时记 "delivery dropped: no current site" 后 `return`，丢弃整个 `b.messages`）、`:367-371`（`messageDeliverableTo` 出错时 `continue` 跳过该消息，同样不落任何 delivery 行）；`internal/app/delivery.go:811-820`（`recoverQueuedDeliveries` 只打印已有 pending DB 行，不会重建未落行的消息投递）；`internal/app/app.go:425-447`（`Shutdown` 调 `dispatcher.stop()`）。
- 触发条件与后果：
  1. `Shutdown`（SIGTERM/重启）发生在消息发出后 1 秒合并窗口内：消息已写入 `messages` 表、但只在 dispatcher 内存的 `b.messages` 中，`stop()` 直接清空；没有 `deliveries` 行，重启后 `recoverQueuedDeliveries` 和 node hello replay 都不会补投，收件 agent 永远收不到该消息的投递 envelope（游标也未推进）。
  2. flush 时遇到瞬态 SQLite 错误或请求 ctx 取消，`resolveSiteRoomID` 返回 `serr != nil`：整批消息被丢弃且日志误报为“无当前站点”，后续无重试。
  3. 批量中单条消息的路由检查出错时只 `continue` 跳过，该消息同样失去投递且无 pending 记录。
- 建议：`stop()` 时把未 flush 批次同步持久化为 `pending` delivery 行（或同步 flush 并等待）；`resolveSiteRoomID`/路由检查区分“永久不可投（site 不匹配）”与“瞬态错误（DB/ctx）”，瞬态错误保留批次、落 pending 行交给 auto-drain/replay；禁止在未落 delivery 行前丢弃消息。
- confidence：高
- 是否已核对代码：是（`delivery.go:61-71, 355-389, 811-820`、`app.go:425-447`）

### CODE-06 [P2] nodeBroker 运行时事件 channel 满时静默丢弃 turn.finished/error 等关键事件

- 证据：`internal/app/node_broker.go:45`（`nodeBrokerEventsBuffer = 512`）、`:119`（全 Hub 共用一个 `events: make(chan runtime.Event, 512)`）、`:722-745`（`select { case b.events <- ev: default: log warn }`）；消费者 `internal/app/runtime_events.go:15` 起的 `consumeRuntimeEvents` 单 goroutine 串行处理，且每条事件含 5s DB 超时（`:88-90`）。
- 触发条件与后果：多 agent/多 node 突发大量事件（如批量交付、并发 turn 结束、流式文本事件密集），或消费端因 DB 慢/锁等待变慢（SQLite `busy_timeout=5000`）导致 512 缓冲填满，之后到达的事件被丢弃。若丢的是 `turn.finished`，`turnFinished` 不执行：`lastTurn`/回复契约/no-reply 提醒、交付完成记录与用量（H-19 修复后的 `AddAgentTokenUsage` 采集点）都会漏；若丢的是 `turn.started`/`status`/`error`/`fatal`，状态机与 `lastError` 停留在旧值，只能等 reconciler 5s tick 兜底（fatal 错误还可能被延迟/漏记）。注意事件在入队前已对 node 回过 ack，node 不会重发。
- 建议：对关键事件（turn.finished、error/fatal、status）不得丢弃——改为阻塞背压或独立优先队列/每 agent 队列 + 环形缓冲；对可丢弃的增量文本事件可单独走不可靠通道；至少按 agent 记录丢事件并触发一次状态对账。
- confidence：高
- 是否已核对代码：是（`node_broker.go:45, 119, 722-745`、`runtime_events.go:15-133`）

### CODE-07 [P2] reconciler 的无 token Cancel 可能取消刚启动的新 turn，且同步动作会阻塞整个对账循环

- 证据：`internal/app/node_reconciler.go:79-94`（单 goroutine ticker）、`:144-152`（逐个 agent 同步 `reconcileAgentRecovery`）、`:411-415`（依据 digest `TurnActive` + 静默判定返回 `cancel`）、`:490-496`（`a.runtime.Cancel(ctx, agent.ID)`，不带期望 turn token）；对照 `internal/app/node_broker.go:312-328` 已提供 `CancelWithToken`/`CancelTurn(expectedTurnID)`，`:1312-1350` 的 `autoWakeAgent` 会同步等待 Spawn ack（`node_broker.go:26-28` 的 `nodeStartAckTimeout = 3 * time.Minute`）。
- 触发条件与后果：
  1. node 的 digest 存在滞后：digest 仍显示旧 turn `TurnActive`（或磁盘上 digest 更新晚于新 turn 开始），而 agent 实际已开始新 turn；reconciler 调无 token 的 `Cancel`，node 侧取消“当前”turn，即误杀新 turn。
  2. 单循环中同步执行 `autoWakeAgent`（最长 3 分钟等 ack）和 `Cancel`（等 node ack 超时），期间所有其他 node 的 probe/健康判定、所有其他 agent 的恢复与 health 转换全部停摆；一次慢节点会拖住整轮对账。
- 建议：`cancel` 分支使用 digest 中的 `TurnToken` 调 `CancelWithToken`（无 token 时不取消）；把每个 agent/node 的动作放入带超时的子任务或异步执行，reconciler 主循环只负责调度，避免长阻塞。
- confidence：高
- 是否已核对代码：是（`node_reconciler.go:79-94, 144-152, 400-503`、`node_broker.go:312-328, 26-28, 1312-1350`）

### CODE-08 [P2] kb_write/kb_delete 用未规范化路径刷新 FTS，导致重复与陈旧索引；append 非原子且不限制扩展名

- 证据：`internal/app/knowledge_tools.go:311-324`（append 先读后写；`WriteKnowledge(..., args.Path)` 后 `refreshKnowledgeIndex(..., args.Path)`、审计与返回均用原始 `args.Path`）、`:347-356`（`DeleteKnowledge` 后 `KBIndexDelete(ctx, args.ProjectID, args.Path)` 用原始路径）、`:736-754`（`refreshKnowledgeIndex` 以传入路径 upsert/delete）；`internal/infra/files/docs.go:170-187, 235-248`（`ValidateRelPath` 会 `filepath.Clean`，`./a.md`、`dir//a.md` 被规范化为 `a.md`、`dir/a.md`）；`internal/infra/files/files.go:128`（`KnowledgeTree`/rebuild 的 `file.Path` 是清理后的 `filepath.Rel`）；`internal/infra/sqlite/m4.go:27-38`（FTS 行按 `(project_id, path)` 删除/插入，路径字符串不一致即视为不同行）；对照 `internal/app/knowledge_docs.go:240-250, 277`（Boss 写入口先 `ValidateRelPath` 再以规范路径刷新，且只允许 `.md/.markdown`）。
- 触发条件与后果（可复现）：
  1. agent 调 `kb_write(projectId=p, path="./guide.md", content="old")`：磁盘写入 `<root>/guide.md`，FTS 行 path 为 `"./guide.md"`。
  2. 同一个 agent 调 `kb_write(path="guide.md", content="new")`：FTS 新增 path `"guide.md"`，`"./guide.md"` 旧行仍在 → `kb_search` 返回两条同文件命中，一条是旧内容。
  3. `kb_delete(path="guide.md")` 只删 `"guide.md"` 行，`"./guide.md"` 残留为指向已删文件的陈旧命中（`kb_read` 失败）；反向用 `./guide.md` 删除同理。`kb_index` 全量重建只写入规范路径，也清不掉这些历史非规范行（`KBIndexReplace` 会全删，但下次单文件写入又会制造）。
  4. 附带：`mode=append` 在无锁情况下做“读整文件 + 拼接 + 写整文件”，两个并发 append 会丢失其中一个更新；`WriteKnowledge` 使用 `os.WriteFile` 非原子，崩溃/并发读取可能看到半写文件；`kb_write/kb_delete` 未像 `BossWriteKnowledgeFile` 限制 `.md/.markdown`，可写任意扩展名文件进项目知识目录；返回中带 `absPath` 暴露 Hub 本地路径。
- 建议：在 `toolKBWrite`/`toolKBDelete` 入口用 `files.ValidateRelPath` 规范化并 `filepath.ToSlash`，之后统一使用规范路径用于写入、审计、FTS 与响应；append 改为带锁（per-project/per-file）的原子读改写；限制扩展名；去掉 `absPath`。
- confidence：高
- 是否已核对代码：是（`knowledge_tools.go:278-359, 734-755`、`docs.go:170-187, 235-248`、`files.go:111-144`、`m4.go:27-38`）

### CODE-09 [P2] normalizeMessageImages 缺少图片访问校验，first-reference-wins 绑定可被任意 agent 用来接管未绑定图片

- 证据：`internal/app/image_pool.go:217-265`（仅 `q.GetImage` 判断存在，未调用访问校验）、`:267-276`（`bindImageReferences` 调 `SetImageReference`）、`:185-207`（`imageAccessAllowed`：agent 仅可读自己上传或所在房间的图片）、`internal/infra/sqlite/images.go:55-62`（`UPDATE image_pool SET room_id = ?, message_id = ? WHERE id = ? AND room_id = ''`，首个引用者绑定且之后不再改变）；对照 `internal/app/refs.go:222-241`（`type=file` 引用同一图片池时调用了 `imageAccessAllowed`）。
- 触发条件与后果：任一 agent 在自己的房间发送消息，`data.images` 填别人的图片 id：
  1. 该图片尚未被消息引用（`room_id=''`，例如另一 agent 刚上传、或上传后未发送）：`normalizeMessageImages` 不校验归属，`SetImageReference` 把图片绑定到发起方房间，发起方及该房间成员随后可通过 `GET /images/{id}` 读取（`ImageForRead` 放行房间成员），构成对未绑定图片的越权读取/抢占。
  2. 图片已绑定到发起方不在的房间：消息仍能保存，`data.images` 中返回该图片的 url/sha256/size/contentType（元数据泄露），而同房间成员下载时被 `imageAccessAllowed` 403，出现坏图。
  （`type=file` 路径已有校验，说明图片引用漏了同一道闸。）
- 建议：给 `normalizeMessageImages` 传入 `actor`，对每个图片调用 `imageAccessAllowed(ctx, q, img, token.KindAgent, actor.ID)`（Boss/节点走对应 kind）；只有上传者本人可引用未绑定图片；已绑定到其他房间的图片应直接拒绝而不是接受后坏图。补充越权引用测试。
- confidence：高
- 是否已核对代码：是（`image_pool.go:185-276`、`images.go:55-62`、`refs.go:222-241`）

### CODE-10 [P2] 站点变更取消投递与在途发送竞态，可能用 applied 覆盖 failed；取消标记表只增不减

- 证据：`internal/app/delivery_replay.go:374-399`（`cancelStaleSiteDeliveries` 未持有 `lockAgentDelivery` 直接 `FinalizeDeliveryFailure`，忽略错误）、`:80-93`（`deliveryCancelled` map 只写不删）；调用方 `internal/app/sites.go:411-428`（`afterSiteChangeDelivery` 只 `takeAgent` 内存批次后直接调用）；在途路径 `internal/app/delivery.go:632-667`（`sendWithRetryInterrupt` 只在发送前/失败后检查 `isDeliveryCancelled`，发送成功直接返回）、`:581`（`completeDeliverySuccess` 无条件 `FinalizeDelivery(..., applied, ...)`）；`internal/app/nodes.go:199-211`（节点吊销路径同样无锁批量置 failed）。
- 触发条件与后果：某 agent 的 delivery 正在 `sendWithRetry`（已通过 `:643/:649` 的取消检查、正在等 node 发送 ack）时发生站点切换：`cancelStaleSiteDeliveries` 把该行置为 `failed`，随后发送成功分支 `FinalizeDelivery(applied)` 又把行写回 `applied`，并可能推进游标/已读状态；反向若 `isDeliveryCancelled` 先被设置，在途发送即使已被 node 应用也会把行保持 failed（节点投影 `lastAppliedSeq` 已前进，后续只能靠 replay 的 applied-proof 逻辑补救）。另外 `deliveryCancelled` 永不清理，每次站点切换/节点吊销都会累积 id，长期运行内存单调增长。
- 建议：站点取消与发送/重放共用 per-agent delivery 锁（或在 `FinalizeDelivery` 加状态守卫，禁止覆盖终态 `failed` 为 `applied`）；`deliveryCancelled` 改为随行终态/重放完成后删除，或只在内存保留短期 TTL。
- confidence：中高
- 是否已核对代码：是（`delivery_replay.go:80-93, 374-399`、`sites.go:411-428`、`delivery.go:581, 632-667`）

### CODE-11 [P2] max_niuma 限额检查与创建/启动非原子，并发 worker_spawn 可越过限额并留下 created 孤儿占用配额

- 证据：`internal/app/team.go:84-90`（事务外 `activeNiumaCount` 判断）、`:202-248`（事务内创建 agent/room/token，随后 `writeAgentFile`、再调用 `StartAgent`）、`:266-293`（`niumaHoldsSlot` 把 `created` 也计入占用）；`internal/app/agents.go:319-337`（`startAgent` 再次计数，不含原子预占）、`:289-313`（`failPreStart` 仅在 `recovering` 时恢复为 `error`，`created` 状态失败后不变）、`:373-375`（直接写 `starting`）。
- 触发条件与后果：`max_niuma=1`、当前无 niuma 时，leader 并发发起两次 `worker_spawn`（或 leader MCP 与 Boss HTTP 同时创建）：两个请求在 `team.go:84` 都读到 count=0 并通过检查，事务内各自插入 `status=created` 的 niuma 并注册 token；随后进入 `StartAgent` 时，每个请求的 `activeNiumaCount` 都会把对方的 `created` 计入，至少一个请求被 `max_niumaReached` 拒绝。但该 niuma 已存在且保持 `status=created`（不进入 `failPreStart` 的恢复分支，因为不是 error 状态），`niumaHoldsSlot(created)=true` 永久占用配额；调用方只拿到错误、没有 agent id，需人工在 `worker_list` 中寻找并 stop/archive。另外 `:241-243` `writeAgentFile` 失败直接返回 error，但事务已提交 agent 行、token hash 与房间成员关系，留下没有 token 文件的孤儿 agent。
- 建议：在同一个 immediate 事务内完成计数与插入（或插入时用 SQL 条件校验配额），超额直接回滚事务；`created` 不应占用运行槽位，创建失败/启动失败在返回错误前回滚 agent 行或将其转为可清理状态并返回 agent id；`writeAgentFile` 前完成全部易失败步骤或失败时补偿删除。
- confidence：高
- 是否已核对代码：是（`team.go:67-260, 266-293`、`agents.go:289-337, 373-402`）

### CODE-12 [P3] 错误文本与知识上下文按字节截断，可能切坏 UTF-8

- 证据：`internal/app/agent_error_events.go:46-48`、`:94-96`（`message = message[:4000]`）、`internal/app/last_error.go:55-57`（同）；`internal/app/knowledge_tools.go:258-263`（`builder.WriteString(section[:remaining])`，`section` 为含中文的 UTF-8 字符串）。
- 触发条件与后果：错误信息或知识库片段含中文/emoji 且长度跨越截断点，按字节截断会从多字节字符中间切开，得到非法 UTF-8 字符串；JSON 序列化后表现为末尾 `\ufffd` 乱码，或截断点前少量信息丢失。对 `kb_context`，除截断本身外，`remaining <= 100` 时什么都不写但仍把 `hit.Path` 记入 `files`，返回的 `files` 与实际内容不一致。
- 建议：截断按 rune 边界（`utf8.RuneStart` 回退或 `[]rune` 截取），并按 `maxChars` 的语义统一用 rune 计数。
- confidence：高
- 是否已核对代码：是（`agent_error_events.go:46-48, 94-96`、`last_error.go:55-57`、`knowledge_tools.go:258-265`）

### CODE-13 [P3] 若干只增不减的内存状态与未结束 span

- 证据：`internal/platform/events/bus.go` 之外的常驻 map：`internal/hub/server.go:54-55, 373-380`（MCP `sessions` 每次 `initialize` 新增 id，从不淘汰/删除）；`internal/app/delivery_replay.go:80-93`（`deliveryCancelled` 永不清理，见 CODE-10）；`internal/app/turns.go:241-250`（`noteTurnSpan` 直接覆盖 `st.span`，旧 span 未 `endSpan`）与 `:109-110, 129-134`（只有最后一次 span 被结束）；`internal/app/tools.go` 的 `rateWindows` 按 agent 增长（agent 归档不清理）。
- 触发条件与后果：长期运行、多次 MCP 重连（每次 initialize 生成 session）、多次交付重试/站点切换后内存缓慢增长；同一 turn 内若 `agent.turn` span 被再次 `noteTurnSpan` 覆盖（如重放/重试路径重复开始 span），旧 span 永远不结束，obs 指标/导出中留下悬挂 span。
- 建议：MCP session 加 TTL/LRU 或按 agent 保留最近 N 个；`deliveryCancelled` 随行结束清理；`noteTurnSpan` 覆盖前先结束旧 span 或只在无 span 时设置；`rateWindows` 随 agent 归档清理。
- confidence：中
- 是否已核对代码：是（`server.go:54-55, 373-397`、`delivery_replay.go:80-93`、`turns.go:90-134, 241-250`）

## 已核对良好项

- SQLite 配置与事务：`internal/infra/sqlite/db.go` 使用 `_txlock=immediate`、WAL、`busy_timeout(5000)`、`foreign_keys(ON)`；`WithTx` 防嵌套；schema 关键唯一约束（`messages UNIQUE(room_id, seq)`、`request_decisions` 主键、`issues UNIQUE(project_id, number)`、`tasks` 部分唯一、cos 单例）到位；`MAX(seq)+1`/编号分配在 immediate 写事务内串行执行。
- `task_tools.go` 写路径在事务内重读并重新授权（`task_tools.go:400, 681, 794, 890` 的 recheck 入口与测试 hook），是 issue 路径应模仿的样板。
- 运行时状态事件主路径：`runtime_events.go:94-122` 使用 `CanTransition` + `UpdateAgentStatusFrom` CAS 且失败即放弃；节点吊销 `nodes.go:185-190` 也用 CAS 防止并发覆盖（与 CODE-03 形成对照）。
- 请求裁决：`request_decisions` 以 `request_message_id` 为主键防重复裁决，并在事务内重新校验请求消息、角色、recipient 与目标状态（`app/request_decisions.go`、`work_decisions.go`）。
- 模块配置切换：`UpdateAgentConfigBy`（`agents.go:613-618, 647-654`）在 runtime 变更时正确清 `session_id`、清 broker 内存 session 并记录 switch 审计（CODE-04 的对照）。
- 路径与文件系统：`files.ValidateRelPath` 拒绝绝对路径、`..` 段与 NUL；`secureJoin` + `checkSymlinkEscape` 防符号链接逃逸；`DocsStore.Write` 与 `boards.atomicWriteProjectBoardIn` 采用临时文件 + rename 原子写；`boards` per-file 锁串行化读改写入。
- 认证与授权：token 仅存 SHA-256 hash；`LookupTokenAny` 区分不存在/已撤销；`guardLocalHost` 校验 loopback 的 Host/Origin；node WS 的 token、协议版本、epoch fence、路径 basename 校验（`WriteToolOutput`）到位；MCP session 校验绑定了 agent id（`server.go:385-397`）。
- 投递持久化主链路：`sendWithRetry` 在发送前先置 `dispatched`，失败回 `pending`，按 transport/terminal 分类；replay 对 `seq <= lastApplied` 的行要求存在真实发送尝试证据才结算 applied（`delivery_replay.go:530-543`），避免“未发送伪造 applied”。
- 页面路由连接：`WriteFrame` 与 `close` 串行并等待在途帧（`sse.go:64-83`，`page_router.go`），避免换页/关闭后继续写。
- 设置更新先校验后落盘且 CoS 门槛在保存前执行（`admin.go` settings 路径）。

## 局限

- 未完整通读的文件：`internal/app/cos.go` 部分、`internal/app/team.go` 部分辅助函数、`internal/app/agent_tools_m7.go`、`settings_tools_m7.go`、`node_tools.go`、`node_evidence.go`、`channel_health.go`、`internal/platform/{config,obs,dshconfig}`、`internal/domain/agents`、`internal/domain/delivery`、`internal/domain/work/work.go`、`internal/infra/sqlite/{version.go,persona_templates.go,token_usage.go}`、部分 `internal/hub` 测试/辅助文件；这些区域的缺陷可能漏报。
- 仅做静态审阅与 `go vet`，未运行 race 测试、未构造复现用例、未跑 `make verify`/`make e2e`；并发类发现（CODE-01/02/03/10/11）的触发窗口基于代码时序分析，未经运行时复现确认。
- 严重级别按代码证据与影响面静态评估；未结合各 runtime adapter / node executor 的实际行为（属另一分节），例如 node 侧对重复 `hub.agent.start`、带旧 session 的 start、无 token 的 cancel 的实际处理可能加重或缓解相应后果。
- 未对已修复的 H-1/H-19/H-2~16 与已有静态 review 已列项做重复核对，仅引用其为对照。
