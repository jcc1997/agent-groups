# CP1 恢复演练：正常 / 可重试超时 / 真终态（2026-12-21）

- 依据：003 方向审查第 1 项（恢复），关联需求 `req_20261220T034101_2ece041d`（TURN_TIMEOUT 死锁）与 `req_20261220T105937_f0906d49`（TURN_TIMEOUT 置 error 后不自动恢复）。
- 候选：`origin/lead/deadlock-fix` @ **`2a8a654`**（PR #48 最新候选，已 merge main）。演练分支 `lead/recovery-drill-c`，工作区 `wt-drill-c`。
- **未合并 main、未部署**：本演练只在隔离测试环境（in-process fake node + fake runtime 测试台）进行，**绝不碰 `~/.agent-groups`**，不代表验收环境或生产实际使用。
- **事先声明的恢复时限：30 秒**（`recoveryDrillDeadline`，写在用例里，事后不调整）。四时刻定义：**trigger**（注入应触发恢复的事件）→ **received**（平台接收/落库）→ **processed**（投递或状态处理完成）→ **next action**（下一步动作可执行）。
- 可复现用例：`internal/app/recovery_drill_test.go`（`TestRecoveryDrillNormalPath` / `TestRecoveryDrillRetryableTimeoutPath` / `TestRecoveryDrillTerminalErrorPath`），复用既有 `delivery_backpressure_test.go` 的 fake node 测试台。

## 三路径结果（同 SHA，一次代表性运行的时间线）

| 路径 | trigger | received | processed | next action | 结论 |
|---|---|---|---|---|---|
| 1 正常 | +34ms boss 消息投给 idle agent | +57ms node 收到 deliver seq [1] | +58ms delivery applied，cursor=1 | +60ms turn.finished 后 room_say 成功 | **PASS** |
| 2 可重试超时 | +53ms 注入 retryable TURN_TIMEOUT（C 分类：stalled） | +64ms agent 落库 `stalled`（不是 error），pending 行保留 | +75ms turn.finished 后自动 applied，cursor=1 | +76ms room_say 成功，无 agent_start、无换站 | **PASS**（实测 76ms ≪ 30s） |
| 3 真终态 | +53ms 注入不可重试 RUNTIME_EXIT | +64ms agent `error`，lastError 保留 RUNTIME_EXIT | +74ms 投递行 failed（deferred）并保留消息引用 | +75ms 仅人工路径（见下） | **PASS**（预期不可自动恢复） |

路径 3 的人工恢复路径（本次只记录，未执行）：先 `agent_start` 让 agent 可运行，再重发消息；若该行被判为 dead-letter，可由 Secretary/Boss 用 `delivery_requeue` 原行重投（保留原 id/seq/message_ids）。deferred 行在目标可运行后由 backlog 重新提供。

## 断言（三条路径共同）

- **无重复副作用**：fake node 只接受 1 次投递，且只有 1 行 delivery 变为 applied（accepted 的 deliveryId/seq 与 applied 行一致）。
- **无乱序**：node 收到的 deliver seq 单调不减。
- **无丢消息**：正常/超时路径消息最终 applied；真终态路径 failed 行仍绑定原 message id，房间消息仍可读。
- **不吞真错误**：真终态路径 `lastError` 始终包含 `RUNTIME_EXIT`，`turn.finished`+`idle` 正向证据后仍为 `error`，`agent.reconcile_recovered` 审计为 0，且没有自动 `hub.agent.start`。

## 命令与结果（候选 `2a8a654`）

| 命令 | 结果 |
|---|---|
| `go test ./internal/app -run 'TestRecoveryDrill' -count=5` | ok（三路径 ×5 全过） |
| `go test ./internal/app -run 'Deadlock\|Backpressure\|Delivery' -count=1` | ok |
| `go test ./internal/runtime -run 'Timeout\|Terminal\|Recover' -count=1` | ok（C 源头分类：stalled、阈值升级、不可重试仍终态、DSH 真实 supervisor 循环） |
| `go test ./internal/hub ./internal/infra/sqlite ./internal/domain/... -count=1` | 全 ok |
| `go test ./internal/app -count=1` | **首跑 FAIL（flake）**；同 SHA 重跑 PASS；`-count=2` 又 FAIL |

### Flake 明细（同 SHA 首跑/重跑分记，不藏）

- 全量 app 首跑：FAIL（未保留失败用例名）；同 SHA 重跑：PASS。
- `-count=2`：`TestM65StoppedSnapshotReplayWakesWithSession`、`TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress/runnable-running` 失败。
- 隔离重跑：`TestTaskAssign...` 10 轮 3 次失败（`runnable-stalled`）；`TestM65...` 隔离 10 轮未复现。
- 基线对照：同一组用例在 `5b93ed7`（main）一个 10 轮批次 2 次失败、另一个批次 0 次 → **属既有 flake，无法归因于本候选**；但候选全量套件因此不能算全绿。

## 代码证据 / 部署版本 / 实际使用（三层区分）

- **代码证据（本 SHA）**：C 源头分类在 `internal/runtime/supervisor.go:961-990`（retryable TURN_TIMEOUT → `stalled`，连续 3 次升级为带 `TURN_TIMEOUT_ESCALATED` 标记的 `error`；阈值见 `:97`）；Hub 侧有限恢复 `internal/app/agent_recovery.go`（仅显式 recoverable 分类、节点进程 active、无 in-flight、每小时配额），失败分类 `internal/app/delivery_failure_class.go`，resolved watermark `internal/app/delivery_resolved.go`，人工重投 `internal/app/delivery_requeue.go`；本演练用例 `internal/app/recovery_drill_test.go`。
- **部署版本**：候选 `2a8a654` **未合并、未部署**；main 没有这个候选。
- **实际使用**：**未验证**。没有生产事件回放、没有 Boss 实操、没有真实 runtime/node 进程参与。

## 边界与未验证

- 源头分类（supervisor）与 Hub 投递在同一个自动化用例里不连通：app 演练注入的是 C 修复后 supervisor 会发出的 nodewire 事件，源头由 `internal/runtime` 的 C 用例单独覆盖；两者没有单一端到端用例。
- 未用真实 runtime（opencode/dsh/claude/codex/pi）或真实 node 进程；时间数字来自测试机，不代表生产恢复时限。
- 未覆盖：多房间并发、Hub/Node 重启后的存量 pending、非 node（in-process runtime）模式。
- 候选 `#48` 与 main 的冲突未在本分支解决（按指示不做）。
