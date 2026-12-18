# 投递窗口与语义基线（N1）

2026-12-18 · 基线 `main@a053594` · 任务 N1（P1，可靠性测试工程师）· 证据分支 `n1-delivery-windows`

本文记录**当前实现**在 Node 进程退出三个投递窗口下的可观察保证，不重新设计投递协议，不修改生产语义。结论先行：

> 当前是 **at-least-once** 投递，不是 exactly-once。Node 在 runtime 接收成功之后、写 ACK 之前，把 `lastAppliedSeq` 原子写入 `state.json`；一旦该 seq 已落盘，后续任何重试/重放只要 `seq <= lastAppliedSeq` 都从持久化状态回 ACK，不再调用 runtime，也不唤醒已停止的 agent。**未落盘窗口（runtime 已接收、检查点未写入）无法区分“是否已应用”，重放可能让 runtime 再次收到同一条投递**——这不是 bug，而是明确的不确定性；消费侧副作用不应假设只发生一次。

写入边界：仅新增 `internal/node/delivery_window_test.go`、`test/distributed/delivery-windows.mjs`、`docs/engineering/delivery-semantics.md`；未改生产代码、既有测试、schema 或 Web。

> **2026-12-18 复核注记（N1 已合入 main `6cd5833`，APPROVE WITH FOLLOW-UPS）**：独立复跑确认矩阵/脚本/无 sleep 证据与文档缺口；负责人裁决 **O1**：当前接受 wire **at-least-once** + Node 以 `lastAppliedSeq`/持久化 Seq 去重，不宣称“落盘后绝不重发 wire”（默认立即重试可能重发 wire，runtime 不再重复接收）；**O2**（`persistState` 失败仍返回成功 ACK）与 **O3**（固定 `state.json.tmp` 并发写风险）保留为后续可靠性项；harness 未实际覆盖 auto-drain 重试路径，覆盖表措辞应以复核为准。详见 [self-bootstrap-case.md §7](self-bootstrap-case.md)。
>
> **2026-12-18 补充：office Handback 投递（`req_20261218T113304_f38e3aaa`）**：N1 基线之后新增一个窄口径站点门禁例外——office（leader 的共享团队房）内由 niuma 成员发出的消息，即使 leader 当前 site 在 leader room / meeting 等其他房间，也必须持久化并投递给该 office 的 leader（空闲时唤醒；重连后 pending 仍重放），且不改变 leader site、不新增成员、不通知无关成员或非 office 房间。合批窗口尚未 flush 时发生 site 变更也不丢已排队的 office 消息：只丢弃旧 site 消息及该批次的 `system`/notice 标记（沿用旧 `dropAgent` 语义；pending notices 仍由投递刷新时从 DB 重新加载），保留的 office 消息与新 site backlog 合并去重/保持顺序（同房间按顶层 `seq` 排序）。archived/stopped leader 仍按结构匹配，由既有终态投递路径失败（无唤醒/发送，不改变角色边界）。既有 deliveries `seq`、合批/去重、ACK/检查点、重试、hello replay 与 cursor 语义不变；实现见 `internal/app/office_delivery.go`。本文 §2–§7 的 N1 窗口/观察结论基于未含该例外的基线，不因本例外改变。

## 1. 证据组成

| 层 | 文件 / 入口 | 控制方式 | 覆盖 |
|---|---|---|---|
| Node 执行器（真实 `Executor`） | `internal/node/delivery_window_test.go`（`TestDeliveryWindow1..3`） | 真实 `newExecutor` + `stubBackend.sendHook` 通道屏障 + 关闭/重启 Executor（同 `dataDir`）+ 读真实 `state.json`、ACK frame | runtime 接收计数、检查点落盘先后、重连 ACK 内容、最终快照/状态 |
| Hub 二进制 + 真实节点协议 | `test/distributed/delivery-windows.mjs`（W1/W2/W3） | 真实 `agent-groups hub` 二进制 + `agent-groups node join` 身份；脚本化 Node 对端经真实鉴权 WSS（`node.hello/welcome`、`node.ack`、`node.agent.event`、`hub.agent.start/deliver`）按窗口在线上崩溃 | Hub 投递行/seq/重试/自动 drain/hello 重放、线上重发与 ACK、真实 `state.json`、房间 cursor |
| Hub 既有重放测试（未改） | `internal/app/m65_test.go`、`delivery_backpressure_test.go`、`delivery_test.go` | fake node conn + 短退避 | hello `lastAppliedSeq` 直接结算不重发（`TestM65AckLossSettledByLastAppliedSeq`）、离线排队/重放、回压自动 drain |

真实 Node 执行器的窗口由 Go 测试用可控 backend 屏障控制；真实 Hub 二进制与真实 wire 协议由分布式脚本用可控 Node 对端控制。两者合起来覆盖 Hub 与 Node 两侧，**不把脚本化 Node 对端说成真实 `node run` 进程**（限制见 §4）。

## 2. 当前投递链路与保证

实现位置：`internal/node/executor.go`（`handleDeliver`、`persistState`、`loadPersistedStates`、`Snapshot`）、`internal/app/delivery.go`（`deliverChunkLocked`、`sendWithRetry`、`sendDeliverySeq`）、`internal/app/delivery_replay.go`（`processReplayRowLocked`、`settleAppliedDelivery`、`startReplayForNode`、`replayAgentDeliveries`）、`internal/app/delivery_auto_drain.go`、`internal/app/node_broker.go`（`preWakeForDelivery`、`autoWakeAgent`）。

1. **Hub 先持久化投递行再发**：一个合批窗口的消息写入 `deliveries` 行，`InsertDeliveryWithSeq` 分配每 agent 单调递增的 `seq`（`pending`）；每次线上尝试前先把行置 `dispatched`，成功 → `applied`（+ cursor/notice），传输类失败（`NODE_OFFLINE`/`NODE_ACK_TIMEOUT`/`QUEUE_FULL`/回压等）保持 `pending`/`dispatched` 可重放，终态错误 → `failed`。线上失败不会把行误标 `failed`，也不会推进 cursor。
2. **Node 的 seq 去重锚点是持久化 `lastAppliedSeq`**：`handleDeliver` 先查内存状态；`seq > 0 && seq <= lastAppliedSeq` 时直接从状态回 ACK（`appliedMode` 用持久化的 `lastAppliedMode`，`processState` 用当前状态），不调用 `backend.SendWithRequestID`，不 `Spawn`、不唤醒 sleeping agent。
3. **成功发送后先落检查点再回 ACK**：`SendWithRequestID` 成功后更新 `lastAppliedSeq`（仅当 `p.Seq > cur.lastAppliedSeq`）与 `lastAppliedMode`，调用 `persistState`（`agents/<agentId>/state.json`，0600，临时文件 + rename）**然后** handler 才返回 ACK；worker 在返回后才写 `node.ack`。ACK 携带 `seq`、`appliedMode`、`sessionId`、`processState`。
4. **重连带检查点**：`node.hello` / `node.agent.snapshot` 带每个 agent 的 `lastAppliedSeq`；Hub 的 hello replay 对 `seq <= hello.lastAppliedSeq` 的行走 `settleAppliedDelivery`（置 `applied`、按 `message_ids` 修复 cursor，**不线上重发**），对更高的 seq 按 seq 升序重发。
5. **传输重试与自动 drain 是至少一次，不是“只发一次”**：`sendWithRetry` 的即时重试（默认 `retry_max=3`、指数退避 200ms 起）和 `pendingDeliveryRetryLoop` 的待投递重试都会重发同一 delivery id/seq 的行；它们与 hello replay 由 per-agent 投递锁串行、不会乱序。它们不保证在重发前先看到最新的 hello `lastAppliedSeq`（见 §5 O1）；**重复应用由 Node 的持久化检查点挡住**。
6. **唤醒/终止态**：stopped/error/archived 的 agent 不会被投递自动唤醒（终态错误），sleeping/stopped（节点重启、内存 spec 不可用但 DB 状态仍可运行）会先 `hub.agent.start` 复用 session 再投递；显式 stop 不自动唤醒。该部分沿用既有 F5–F9 与 `internal/app` 测试，本任务只在需要重放/唤醒的窗口路径上观察。

### 当前保证（本任务实测）

- **G1**：Node 已持久化 `seq=N` 后，任何 `seq<=N` 的重放/重试都被 ACK 为成功，`appliedMode` 取持久化值，runtime 不再收到该 seq（Go W3、distributed W3 均观察到 runtime 接收总数保持 `1`）。
- **G2**：成功 ACK 之前 `state.json` 已带该 seq（Go W3 在 reply 回调内读盘断言 `lastAppliedSeq=1`；distributed 崩溃前读盘为 `1`）。
- **G3**：未落盘窗口无法保证不重复：Go W2 在 runtime 已接收（`1` 次）但未落盘时退出，重启后同一 seq 再次到达 runtime（总数 `2`）；之后检查点落盘，再重放只回 ACK（总数仍 `2`）。
- **G4**：未到达 runtime 的窗口不会遗漏：Go W1 崩溃前 runtime 接收 `0` 次、`lastAppliedSeq=0`；重连后同一 seq 被送达并恰好接收 `1` 次，最终 `lastAppliedSeq=1`、ACK 成功。
- **G5**：重连时 Hub 不会把行丢掉：transport 失败/断连期间行保持 `pending`/`dispatched`；重连后（hello replay 或即时重试）行最终 `applied` 并修复 cursor（distributed 三窗口实测 `applied`、cursor≥消息 seq）。
- **G6**：就本次观测而言没有“重复 applied 副作用”：三个窗口最终 `deliveries.status=applied`、`applied_mode=followup`、`seq=1`、`runtimeReceives` 分别为 W1 `1`、W2 `2`（未落盘窗口的预期重复）、W3 `1`；没有观察到同一行重复推进 cursor 或重复应用已落盘 seq。

### 明确不保证

- **exactly-once**、runtime 副作用只执行一次、跨节点/多 Hub 的全局恰好一次；
- 未落盘窗口（W2）不重复调用 runtime；
- 线上“同一帧只发一次”（transport retry / hello replay / auto-drain 都可能重发同一 seq/requestID；安全边界在 Node 检查点，见 §5 O1）；
- `seq<=0` 旧路径（不写检查点、只靠 command-id done cache）、站点切换取消、终态失败、revoke、Hub 崩溃重启等相邻语义——它们由现有测试/F1–F11 覆盖，不在 N1 三个窗口的结论内。

## 3. 三个窗口的观察矩阵

`发送次数` 分两列：**线上重发次数**（脚本化 Node 对端实际收到的 `hub.agent.deliver` 帧，distributed）；**runtime 接收次数**（Go stub `recordSend` / 脚本化 Node 对端“runtime receive”计数）。Hub 侧 `seq` 即该 agent 的首条投递行（测试中为 `1`）。

### 3.1 Go 确定性测试（真实 Executor；`-count=3` 数值一致）

| 窗口 | 屏障与控制 | 崩溃前 runtime 接收 / 落盘 Seq | 重连 ACK（Node 返回） | 重连后 runtime 接收 / 落盘 Seq | 最终状态 |
|---|---|---|---|---|---|
| **W1** 运行时接收前退出 | `sendHook` 在 runtime 接收前进入屏障并置 `entered` 通道；此时关闭 Executor；重启同 `dataDir`，`hub.agent.start` 用持久化 session 唤醒后重放 seq1 | `0` / `0`；无成功 ACK 到 Hub（崩溃路径对已取消 Send 产生错误 ACK，reply 返回错误，从不作为成功 ACK 到达 Hub） | `ErrorCode=""`, `Seq=1`, `AppliedMode="followup"`, `ProcessState="active"`, `SessionID="sess-win1-agent"`, `DeliveryID="dlv-win1-1"` | `1`（总计 `1`）/ `1`（`lastAppliedMode=followup`） | `state.json` `active`、`lastAppliedSeq=1`、同 session；snapshot `active/seq1` |
| **W2** runtime 接收后、检查点落盘前退出 | `sendHook` 先 `recordSend`（runtime 已接收）、置 `received` 通道，再阻塞至 ctx 取消/关闭 Executor；同 `dataDir` 重启、`hub.agent.start` 唤醒后重放同一个 seq1 | `1` / `0`；无 ACK | `ErrorCode=""`, `Seq=1`, `AppliedMode="followup"`, `ProcessState="active"`, `SessionID="sess-win2-agent"` | `1`（总计 **`2`**——重复接收）/ `1`；随后不同 delivery id、请求 `steer` 的重放被 ACK 为 `appliedMode="followup"`（持久化值优先），不再调用 runtime | `state.json` `active`、`lastAppliedSeq=1`、`lastAppliedMode=followup`；总计接收 `2` |
| **W3** 检查点落盘后、ACK 到 Hub 前退出 | reply 回调在 ACK 写出时读真实 `state.json`（已 `lastAppliedSeq=1`），随后返回错误模拟 ACK 写失败/进程退出；读盘断言先于 ACK；同 `dataDir` 重启后重放 seq1（请求 `steer`） | `1` / `1`（`lastAppliedSeq=1`、`lastAppliedMode=followup`）；ACK 已生成但未到达 Hub | 由持久化状态回：`ErrorCode=""`, `Seq=1`, `AppliedMode="followup"`（请求 `steer` 被持久化值覆盖）, `ProcessState="stopped"`, `SessionID="sess-win3-agent"` | `0`（总计 `1`）/ `1`（不变）；未 `Spawn`、未唤醒、未调用 runtime | `state.json` 仍 `active`/`seq1`/`followup`；重启后 snapshot `stopped`、`lastAppliedSeq=1`、同 session；总计接收 `1` |

Go 测试日志原始行（`go test ./internal/node -run 'TestDeliveryWindow' -count=3 -v` 摘要）：

```text
window=1 ... runtimeReceives(before/after)=0/1; persistedSeq(before/after)=0/1; reconnectAck={seq:1 appliedMode:"followup" processState:"active" sessionId:"sess-win1-agent" errorCode:""}; final={state:active lastAppliedSeq:1 sessionId:"sess-win1-agent"}
window=2 ... runtimeReceives(before/after/total)=1/1/2; persistedSeq(before/after)=0/1; reconnectAck={seq:1 appliedMode:"followup" processState:"active" sessionId:"sess-win2-agent" errorCode:""}; duplicateAck={appliedMode:"followup" seq:1}; final={state:active lastAppliedSeq:1 sessionId:"sess-win2-agent"}
window=3 ... runtimeReceives(before/after/total)=1/0/1; persistedSeq(beforeAck/afterCrash/final)=1/1/1; ackGeneratedBeforeLoss={seq:1 appliedMode:"followup" processState:"active" errorCode:""}; reconnectAck={seq:1 appliedMode:"followup" processState:"stopped" sessionId:"sess-win3-agent" errorCode:""}; final={snapshotState:stopped lastAppliedSeq:1 sessionId:"sess-win3-agent"}
```

### 3.2 分布式脚本（真实 Hub 二进制 + 脚本化 Node 对端）

测试配置：临时 hub `delivery.window_ms=60`（生产默认 1000，仅缩短合批等待）、其余投递参数默认（`retry_max=3`、`retry_backoff_ms=200`）；`--retry-max 0` 为单次线上尝试变体。Hub 投递行均为 `applied`、`seq=1`、`applied_mode=followup`、`attempts=1`，`message_ids` 含 marker 消息，房间 `cursor=1`。

| 窗口 | 崩溃屏障（脚本化对端动作） | 崩溃前线上帧 / runtime 接收 / 落盘 Seq | 重连（`node.hello` 带 `lastAppliedSeq`）与 ACK | 重连后线上帧 / runtime 接收 / 落盘 Seq | 最终状态 |
|---|---|---|---|---|---|
| **W1** | 收到 `hub.agent.deliver` 后不接收 runtime、不落盘、不发 `node.ack`，关闭 socket | 线上 `1` / runtime `0` / `seq=0`（`state.json` 由 start 写入、`lastAppliedSeq` 缺省 `0`） | hello：`stopped`、`lastAppliedSeq=0`；重连后先 `hub.agent.start`（持久化 session）再重放 seq1；返回成功 ACK：`runtime` `seq=1 mode=followup state=active` | 线上 `1` / runtime `1`（总计 `1`）/ `1` | Hub 行 `applied`、cursor `1`；`state.json` `active`/`seq1`；agent `idle`/`active`/同 session |
| **W2** | 收到 deliver 后计入 runtime 接收（`1`），**不写检查点**、不发 ACK，关闭 socket | 线上 `1` / runtime `1` / `seq=0` | hello：`stopped`、`lastAppliedSeq=0`；重连先 `hub.agent.start` 再重放 seq1；成功 ACK：`runtime` `seq=1 mode=followup state=active` | 线上 `1` / runtime `1`（总计 **`2`**）/ `1` | Hub 行 `applied`、cursor `1`；`state.json` `active`/`seq1`；agent `idle`/`active`；重复接收发生在未落盘窗口 |
| **W3**（默认 `retry_max=3`） | 收到 deliver 后计入 runtime 接收（`1`）并写 `state.json`（`seq=1`、`active`），不发 ACK，关闭 socket | 线上 `1` / runtime `1` / `seq=1` | hello：`stopped`、`lastAppliedSeq=1`。瞬时传输重试在重连后把同 seq 再送一次（并先触发 `hub.agent.start`）；Node 按持久化检查点**去重 ACK**：`dedupe seq=1 appliedMode=followup processState=active sessionId=… errorCode=""`，不调用 runtime | 线上 `1` / runtime **`0`**（总计 `1`）/ `1`（不变） | Hub 行 `applied`、cursor `1`；`state.json` `seq1`；agent `idle`/`active`；hello 的 `lastAppliedSeq=1` 已生效，重复线上帧未造成重复应用 |
| **W3**（`--retry-max 0`） | 同上 | 线上 `1` / runtime `1` / `seq=1` | hello：`stopped`、`lastAppliedSeq=1`；**无任何重连 ACK/重发**——Hub 用 hello `lastAppliedSeq=1` 直接 `settleAppliedDelivery`（hub 日志 `delivery settled via lastAppliedSeq (no re-send)`） | 线上 **`0`** / runtime `0`（总计 `1`）/ `1` | Hub 行 `applied`、cursor `1`；`state.json` `seq1`；agent `idle`/`stopped` |

说明：W3 在分布式脚本中可能落入两种都符合当前语义的路径——(a) 重连先处理 hello 时直接按 `lastAppliedSeq` 结算，不重发；(b) 崩溃后的即时传输重试在重连后重发同一 seq，由 Node 从持久化检查点去重 ACK。默认退避/重连时序下观察到 (b)（`wire before/after=1/1`、`reconnectAck=dedupe`）；`--retry-max 0` 关闭即时重试后稳定观察到 (a)（`wire 1/0`、无 ACK、日志结算）。脚本对两种路径都记录实际值并通过，不把某一条路径写成固定保证。

脚本原始摘要（`node test/distributed/delivery-windows.mjs --bin <bin> --timeout 25`）：

```text
W1      PASS  ...  0/1/1   0->1   runtime:seq=1,mode=followup,state=active   applied/seq=1/mode=followup/attempts=1
W2      PASS  ...  1/1/2   0->1   runtime:seq=1,mode=followup,state=active   applied/seq=1/mode=followup/attempts=1
W3      PASS  ...  1/0/1   1->1   dedupe:seq=1,mode=followup,state=active    applied/seq=1/mode=followup/attempts=1
RESULT: ALL PASS

# 加 --retry-max 0：
W1      PASS  ...  0/1/1   0->1   runtime:seq=1,mode=followup,state=active   applied/seq=1/mode=followup/attempts=1
W2      PASS  ...  1/1/2   0->1   runtime:seq=1,mode=followup,state=active   applied/seq=1/mode=followup/attempts=1
W3      PASS  ...  1/0/1   1->1   none (hello.lastAppliedSeq settlement)      applied/seq=1/mode=followup/attempts=1
RESULT: ALL PASS
```

（列顺序：runtime 接收 beforeCrash/afterReconnect/total；persisted `lastAppliedSeq` beforeCrash→afterReconnect；reconnect ACK；Hub 行状态。完整逐帧与 `state.json`/report 见脚本 `--keep` 输出。）

## 4. 缺口、限制与不可控窗口（明确标记）

1. **W2 指令级微窗口**：`SendWithRequestID` 成功返回到 `persistState` 完成 rename 之间的指令序列无法在不加生产 test hook 的前提下单点暂停。Go W2 把屏障放在“runtime 已接收、Send 尚未返回/检查点未写入”的边界并拆除 Executor；其持久化结果（`lastAppliedSeq` 未前进）与 ACK 结果（Hub 无成功 ACK）与真实崩溃在该区间一致，但没有验证该区间内“Send 返回成功后、rename 前”的指令交错。未加生产 seam。
2. **真实 Node 进程的 W2/W3 崩溃点**：外部无法稳定命中微秒级窗口，因此分布式脚本用脚本化 Node 对端在 wire 上放置崩溃屏障，真实 `node run` 进程只通过 Go 测试的真实 `Executor` + stub backend 覆盖；未对真实 `node run` 进程执行 W2/W3 的 SIGKILL 实验。真实 Hub 二进制、鉴权 WSS、join/hello/ack/start/deliver、投递行与 cursor 均由分布式脚本真实执行。
3. **`persistState` 失败未反馈到 ACK**（编码事实，未在本任务改动）：`handleDeliver` 调用 `e.persistState(agentID)` 不检查返回值；`persistState` 写/rename 失败只 `log.Warn`。因此磁盘错误时 Node 仍会回成功 ACK 并推进**内存**检查点；重启后磁盘 `lastAppliedSeq` 可能落后，落入“未落盘”不确定性。本任务未注入磁盘故障，列为残余风险。
4. **并发 `persistState` 的共享临时文件**（静态阅读，未在本任务复现/改动）：`persistState` 在 `e.mu` 外使用固定路径 `state.json.tmp` 写后 rename；per-agent worker（`handleDeliver`/`handleStart`/idle sleep 等）与事件循环（`observeEvent` 检测到 session 变化时）都可能触发。N1 测试路径串行，不覆盖并发写同一 agent `state.json` 的交错；需要后续单独验证（N2 生命周期范围或另建任务），本任务不把它当作已复现 bug。
5. **`sqlite3` 可选**：分布式脚本的行/ cursor 白盒断言依赖 `sqlite3`。本机（macOS，`/usr/bin/sqlite3`）可用并全部执行；缺失时脚本在结果和报告标 `GAP: sqlite3 unavailable`，仅保留节点侧状态/ACK 断言。未在本机验证无 `sqlite3` 分支的完整输出。
6. **线上重发次数不是固定值**：如 §3.2 W3，重连后的线上 deliver 帧数受 Hub 即时重试与 hello 处理时序影响（观测到 `0` 或 `1`）；稳定的保证是 runtime 接收总数与最终行状态，而不是“重连后线上帧数恒为 0”。脚本对两种路径均断言且如实记录。
7. **未覆盖的相邻语义**：`seq<=0` 旧路径、站点切换 `failed "site changed"`、终态失败/`delivery.failed`、Node revoke、Hub 崩溃重启、多节点/跨机、真实模型 runtime、大合批（`batch_limit` 拆分）、长时间 auto-drain 退避序列——由既有 tests/`test/distributed/run.mjs` F1–F11 覆盖，N1 未重跑全量 e2e/distributed 套件。

## 5. 观察与发现（未改生产语义；交负责人决策）

- **O1（观察，非重复应用）**：Hub 的即时传输重试不会先比对 hello `lastAppliedSeq`。在当前默认 `retry_max=3` 的分布式运行中，W3 的 checkpoint 已落盘、ACK 丢失后，重连时 Hub 的即时重试重发了同一条 deliver（并先触发 auto-wake `hub.agent.start`），脚本化 Node 用持久化检查点回 `dedupe` ACK，runtime 只接收 `1` 次、Hub 行 `applied`。也就是说：**“落盘后不得重复发送”在 wire 层面不是字面成立；成立的是“落盘后不得重复调用 runtime/重复应用”，由 Node 检查点保证**。若产品要求连线上帧也不得在落盘后重发，需要另行设计（例如重发前查询/订阅 `lastAppliedSeq`），超出 N1；本任务仅如实记录并新增 `--retry-max 0` 变体验证 hello 直接结算路径（无重发）。未观察到 `applied` 副作用重复或 cursor 重复推进。
- **O2**：`persistState` 失败静默（§4.3）与并发写共享 `.tmp`（§4.4）是代码阅读发现，未在本任务复现为失败；建议后续可靠性任务（如 N2/F 系列）优先验证，不在 N1 修改生产代码。

## 6. 复现命令与实测结果（2026-12-18，macOS arm64；Go 1.27.1；Node v24.21.0）

```bash
# 1) 新增的确定性 Go 窗口测试（3 个窗口 × count=3 = 9 PASS）
go test ./internal/node -run 'TestDeliveryWindow' -count=3 -v
# → ok agent-groups/internal/node 0.763s（9 PASS，0 FAIL）

# 2) 可选 race 复跑
go test -race ./internal/node -run 'TestDeliveryWindow' -count=3
# → ok agent-groups/internal/node 2.056s

# 3) 相关包回归
go test ./internal/node ./internal/app -count=1
# → ok internal/node 9.029s；ok internal/app 15.826s

# 4) 静态检查 / 格式
go vet ./...
# → 无输出（exit 0）
gofmt -l internal/node/delivery_window_test.go
# → 无输出（已格式化）

# 5) 构建临时测试二进制并运行分布式脚本
go build -ldflags "-X main.version=0.1.0-n1-local" -o /tmp/ag-n1-bin/agent-groups ./cmd/agent-groups
node test/distributed/delivery-windows.mjs --bin /tmp/ag-n1-bin/agent-groups --timeout 25
# → W1/W2/W3 PASS；RESULT: ALL PASS (3.9s)；leftover processes: none
node test/distributed/delivery-windows.mjs --bin /tmp/ag-n1-bin/agent-groups --retry-max 0 --timeout 25
# → W1/W2/W3 PASS；RESULT: ALL PASS (3.4s)；leftover processes: none
# 可选：直接从当前源码构建（5.3s，ALL PASS）
node test/distributed/delivery-windows.mjs --build --retry-max 0 --timeout 25
# → RESULT: ALL PASS (5.3s)
```

说明：本机 `make check` 需要 `web/node_modules` 与 `pnpm typecheck`；本任务未改 Web/生产代码，`make check` 仍建议在合并前由 CI/负责人执行。以上为 N1 相关验证；运行仅在系统临时目录（`ag-delivery-windows-*`）写数据，成功运行自动清理，`--keep` 可保留报告与日志；未触碰 `~/.agent-groups`、`bin/` 或 `.dev/`。

## 7. 非目标

- 不改投递协议、schema、生产语义，不引入 exactly-once/事务消息；
- 不把测试替身当真实 runtime/真实 Node 进程验收；不代替 F1–F11、真实模型 smoke、发布前验证；
- 不覆盖 N2 生命周期状态机、N3 协议兼容与多节点故障矩阵；
- 不承诺磁盘故障、并发 `persistState`、Hub 多实例等场景的可靠性；这些保留为风险/后续验证项。
