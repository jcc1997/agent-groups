# 投递死锁调查：长回合 TURN_TIMEOUT 后 NOT_CAUGHT_UP 无法自愈

- 需求：`req_20261220T034101_2ece041d`（长回合投递 TURN_TIMEOUT 后 room_say 被 NOT_CAUGHT_UP 卡住），关联 `req_20261220T105937_f0906d49`（TURN_TIMEOUT 置 error 后节点 idle 不自动恢复）
- 基线：`main` `822331c`；分支 `lead/delivery-deadlock`；作者 upbeat-felix（调查角色）
- 范围：只调查与设计，**不改产品行为、schema、权限与重放语义**，不碰正式数据。本提交仅新增本报告与确定性复现用例 `internal/app/delivery_deadlock_repro_test.go`。

## 一句话结论

死锁不是单一 bug，而是五段既有语义叠加的确定性链条：长回合触发可重试的 `TURN_TIMEOUT` → 节点端把它压成无分类的 `status=error` 事件 → Hub 持久化为终态 `error` 且状态机拒绝 `error→idle` → pending 投递行被终态化为 `failed` 且游标不前进 → 发送闸只认游标、读房间不推进游标，于是除人工 `agent_start` + 换站重投背包外无任何自愈路径。队列满（QUEUE_FULL）路径本身已有自动排水且正常工作；坏的是「长回合超时」这一支。

## 现状（关键代码路径）

### 1. 长回合的超时产生（节点侧 adapter）

- OpenCode adapter 默认回合静默预算 10 分钟（`DefaultTurnTimeout = 10 * time.Minute`，`internal/runtime/adapters/opencode/opencode.go:98`，装配于 `:290-297`），静默超时走 `onTurnTimeout`（`:1087`）。
- `finishTurn` 在超时时先发结构化错误事件 `{"code":"TURN_TIMEOUT","retryable":true,...}`（`opencode.go:1264-1270`），再发 `turn.end` 且 `reason=timeout`（`:1299-1300`）。

### 2. 分类信息在节点 supervisor 丢失（根因汇聚点）

- runtime supervisor 把 adapter 的 `error` 事件统一翻译成 `Event{Type: EventStatus, Status: "error", Error: "<code>: <message>"}`（`internal/runtime/supervisor.go:880-883`）；其 `turn.end` 翻译为 `EventTurnFinished`（`:789,854`）。
- 规范化事件结构 `runtime.Event` 只有 `Type/AgentID/TurnID/Text/Status/Error/...`，**没有 code、也没有 retryable 字段**（`internal/runtime/port.go:36-47`）。即 adapter 明示的 `retryable:true` 在过线时被丢弃，Hub 无法区分「可重试的回合超时」与「runtime 真正死亡」。

### 3. Hub 把一次性错误事件持久化为终态 error（且不可逆）

- `StatusFromRuntimeEvent("status", "error")` 返回 `error`（`internal/domain/agents/agents.go:112-115`，`"status"` 分支校验合法状态后原样返回）。
- `applyRuntimeStatus` 对目标为 error 的迁移放行一切来源（`internal/app/runtime_events.go:74-79`，注释「Fatal runtime errors always surface as error」），并经 `UpdateAgentStatusFrom` 落库、写入 lastError（`runtime_events.go:89-101`）。
- 状态机 `CanTransition` 规定 `error` 只能去 `starting/stopped/archived`（`agents.go:80-81`），`AllowedFrom("idle")` 因此不含 error。后续 `turn.finished→idle`（`agents.go:110-111`）在 Hub 侧被 `runtime_events.go:74-76` 直接拒绝（非 error 目标且不可迁移），状态停留在 error；`ready`/`status=idle` 事件同理。进程在节点侧其实已经 idle。

### 4. Pending 投递行被终态化，游标永远不前进

- 正常支路没问题：QUEUE_FULL 等传输类错误不终态化（`internal/app/delivery_replay.go:260-262` 分类），行留在 pending 并由自动排水退避重试（`internal/app/delivery.go:469-492`），`turn.finished` 事件还即时踢一脚（`internal/app/runtime_events.go:41-50`；排水器 `internal/app/delivery_auto_drain.go`）。对应回归 `TestDeliveryAutoDrainRecoversAfterTransientFailureAndUnblocksRoomSay` 等现在全绿。
- 但 agent 一旦处于 error，`processReplayRowLocked` 在发送前先终态检查并把行判 `failed`，原因为 `agent is error: TURN_TIMEOUT: ...`（`delivery_replay.go:356-362`，失败通知里恒定 `autoRestart=false`，见 `internal/app/delivery_visibility.go:90,131`）。**没有任何路径把这种 failed 行重新置回 pending。**
- 游标只在投递成功时前进：`completeDeliverySuccess`（`delivery_replay.go:181-202`，内部顺序为先落 applied 再推游标）与 ack 丢失结算 `settleAppliedDelivery`（`:210-222`）。失败行不推进——这本身是正确的账实语义，问题在行被终态化后无人重投。

### 5. 发送闸 + 只读语义构成死锁闭环

- `room_say` 闸门（`internal/app/tools.go:496-499`）：`latest > cursor 且不在 inflight` 即返回 `NOT_CAUGHT_UP`。`isInflight` 只在一次发送进行中短暂为真（`internal/app/app.go:566-594`，设置点 `delivery_replay.go:408-409`），死锁时恒为假。
- `room_read`（`tools.go:412-421`）只读消息与 latestSeq，**从不 `CursorSet`**——它在工具说明与实现上都是纯读，因此无法解除闸门（基线处提示文案还误导性地写着「call room_read first」，该误导已在未合入本基线的 `7041bbf` 修正）。
- 唯一现存恢复路径是人工组合：`agent_start`（error→starting，`agents.go:81`）使 agent 可运行后，再由换站/重入触发 `enqueueBacklog`（`internal/app/sites.go:456-499`）为 `seq > cursor` 的消息新建投递行（去重只对 pending 行）——即 2026-12-20 生产现场的恢复方式（需求 goal 所载），需要人手两步。

一句话链条：**可重试超时（被丢分类）→ 终态 error（不可逆）→ pending 被终态化（不重投）→ 游标不动 → 发送闸 + 只读语义把「收不到」放大为「说不出」**。

## 复现证据（确定性，测试环境）

新增用例 `TestDeliveryDeadlockAfterTurnTimeoutErrorRepro`（`internal/app/delivery_deadlock_repro_test.go`），基于既有 node 模式假节点测试台（`setupBackpressureLeader`/`queueGate`）：投递被 QUEUE_FULL 挂 pending → 注入节点 `status=error` 的 TURN_TIMEOUT 事件 → 节点送 `turn.finished` 并 idle → 断言下列现状链条全部成立：

- agent 状态在应用层停留 `error`（`turn.finished` + `status=idle` 均不恢复）；
- pending 行被终态化 `failed` 且 LastError 含 `agent is error` 与 `TURN_TIMEOUT`，pending/applied 均为空，节点接受载荷 0 条、无 `hub.agent.start` 唤醒帧；
- 游标恒为 0；`room_read` 成功但游标仍为 0；其后 `room_say` 仍返回 `NOT_CAUGHT_UP`。

```text
$ umask 022; go test ./internal/app -run TestDeliveryDeadlockAfterTurnTimeoutErrorRepro -count=1 -v
WARN delivery attempt failed ... error="QUEUE_FULL: too many queued sends; ..."
WARN agent runtime error ... error="TURN_TIMEOUT: opencode turn did not finish within 10m0s"
INFO delivery failed terminally ... error="agent is error: TURN_TIMEOUT: ..."
WARN delivery failed: ... autoRestart=false autoReassign=false
--- PASS: TestDeliveryDeadlockAfterTurnTimeoutErrorRepro (0.09s)
```

期望行为版（先写「turn.finished 后应自动恢复 error→idle、行应 applied、room_say 应成功」）在基线上的原始失败为：

```text
delivery_deadlock_repro_test.go:73: timed out waiting for agent auto-recovery from TURN_TIMEOUT error
--- FAIL: TestDeliveryDeadlockTurnTimeoutRecovery (3.09s)
```

即失败点在第 3 段（状态不可逆），其后第 4、5 段由交付版用例钉住。相关既有回归未被破坏：

```text
TestDeliveryAutoDrainRecoversAfterTransientFailureAndUnblocksRoomSay PASS
TestDeliveryAutoDrainPendingInSeqOrderWithoutReconnect          PASS
TestDeliveryAutoDrainTriggeredByTurnFinished                      PASS
TestDeliveryAutoDrainFinalisesPendingForErrorAgentWithoutWaking   PASS
TestRoomSayGateRequiresCaughtUp                                   PASS
```

## 修复候选（均需 Boss 授权，见末尾；本节只设计不实施）

### 候选 A：可重试错误对账恢复（Hub 侧，治已置 error 的存量）

做法：为规范化事件补 code/retryable 承载（或在 supervisor 错误串上保留可判别前缀并在 Hub 按前缀分类——后者脆弱，不推荐）；Hub 在「状态为 error 且 lastError 属可重试类（如 TURN_TIMEOUT）」时，收到 `turn.finished`/节点 idle 证据即允许 `error→idle` 对账迁移（需改状态机 `CanTransition`/`AllowedFrom` 的条件分支并记审计）；同时把仅因 `agent is error: <可重试类>` 失败的行按上限（次数/时间窗）重新置 pending，由既有自动排水在恢复后按原 seq 重投（节点按 seq/requestId 去重，重复下发安全）。

- 兼容窗口：无 wire/schema 变更；旧节点事件仍可走字符串前缀兜底；状态机变更仅放开一种条件迁移，向后兼容。
- 失败影响：若分类误判（把真故障当可重试），agent 会在坏进程上被反复唤醒——须以「必须先有 turn.finished/idle 的正向证据 + 连续失败上限退避到 stalled/error」封顶；重投上限耗尽后维持现状（failed + 人工恢复）并保留失败可见性。
- 回退：还原条件迁移与重投开关；已重投行按既有 seq 语义幂等，无数据迁移。
- 授权点：**触及状态机终态语义与 failed 行重放语义（投递语义），须 Boss 明确授权** 后才可实施（Playbook §5/需求 constraints 同口径）。

### 候选 B：发送闸与游标解耦（治「说不出」，不治「收不到」）

做法：`room_say` 闸门从「cursor < latest」改为「存在未应答的 pending/dispatched 行或 inflight」；当游标落后纯因行已终态失败（无 pending）时放行发言（可要求先 `room_read` 过一遍，或新增带审计的显式 read-ack 参数推进游标）。

- 兼容窗口：仅工具层行为变化，无存储变更。
- 失败影响：直接削弱 D3 §2.5「先赶上时间线再发言」的顺序保证——agent 可能没读过消息就回复；且消息本身仍然没送达，治标。
- 回退：还原闸门条件即可。
- 授权点：改变顺序保证语义，须 Boss 授权；不建议单独实施，最多作为 A/C 落地前的临时止血（且须明示豁免范围）。

### 候选 C：源头分类（节点 supervisor，改动面最小）

做法：在 supervisor 翻译 adapter `error` 事件时保留 code/retryable（给 `runtime.Event` 加字段或映射为专用事件类型）；对 `retryable=true` 的 TURN_TIMEOUT 类错误**不发 `status=error`**，改为发 `status=stalled`（或仅记录后由随后的 `turn.finished` 收尾）；加连续超时计数，超阈值（建议 3 次）才升级为 error 并告警。Hub 不变：pending 行走既有自动排水，`turn.finished` 踢排水，游标正常前进，发送闸自然解除——死锁链在第 2、3 段被切断。

- 兼容窗口：事件语义变化局限在 node 进程内；Hub 对 `stalled` 已有合法迁移（`agents.go:73-77`）。旧 Hub 忽略未知字段（加字段时）或只消费新类型，须做节点/Hub 版本组合验证。
- 失败影响：若阈值不当，可能掩盖真卡死进程——以连续计数 + 阈值升级 + 保持失败可见（日志/审计）对冲；单次超时不再产生 `delivery.failed` 噪声，反而更符合其 retryable 本意。
- 回退：还原翻译映射；存量已置 error 的 agent 仍走候选 A 的人工/对账路径（建议 C 落地时同时带 A 的对账窄口，见下推荐）。
- 授权点：改变 runtime 事件分类语义（各 adapter 共用 supervisor 一处收敛实现，conformance 的 timeout 期望矩阵需同步核对），**仍建议 Boss 知会确认**，但不触及 Hub 投递/重放语义。

### 推荐

**C 先行（源头切断），A 的对账子集随后（给存量与误判留自愈口）**；B 不单独做。理由：C 改动面最小、与既有 QUEUE_FULL 自动排水天然衔接、且 finally 让 adapter 的 `retryable:true` 名副其实；A 的对账能覆盖已处于 error 的生产 agent 与其他真故障误判，但重投 failed 行触及投递语义，应在 C 验证稳定后单独评审实施。顺序：C（节点侧，需版本组合验证）→ 观察一轮超时场景 → A 对账+有限重投（Boss 授权）→ 届时复核 B 是否还需要（预计不再需要）。

## 需要 Boss 授权/确认的点（汇总）

1. 候选 C：改变节点 runtime 事件分类语义（retryable 超时不再直达 `status=error`）+ 连续超时升级阈值取值——请确认或给出期望阈值。
2. 候选 A：放开 `error→idle` 条件迁移、把指定类别的 `failed` 行重新置 pending 重投——触及投递/重放语义，须明确授权范围（错误类别、重投上限、时间窗）后方可实施。
3. 候选 B 如被采纳为临时止血：豁免 D3 §2.5 顺序保证的范围与期限须明示；默认不建议。
4. 是否把 `agent is error` 类失败的自动恢复纳入发布门禁回归（建议：以本复现用例的期望行为版转为正式回归加入 `make check` 覆盖）。

## 未验证范围

- 其他 adapter（claude/codex/pi）与 DSH/driverproc 路径的 TURN_TIMEOUT 产生点未逐一追踪到 Hub；已确认它们共用 supervisor 的 `error` 翻译（候选 C 的收敛点），但各自的 retryable 标注是否齐全未核。
- 生产现场的 hub.log 行（需求 goal 引用的 03:25–03:29Z 记录）未独立读取复核；本调查的复现完全在测试环境完成，日志签名与需求引用一致（`agent is error: TURN_TIMEOUT ... autoRestart=false`）。
- 未做负载/并发验证：长回合与多房间交叉投递、房间外通知行（notices-only）在同样超时下的行为未覆盖（`delivery_replay.go:394-399` 的 notices-only 结算路径值得在实施 C 时一并回归）。
- 自动排水在进程重启后的存量 pending 仍依赖 node.hello 重放（`delivery_auto_drain.go:33-35` 明示不自启），与本死锁无关但同属「无事件则不恢复」家族，未在本轮展开。
