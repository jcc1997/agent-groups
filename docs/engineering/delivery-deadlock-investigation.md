# 投递死锁调查：长回合 TURN_TIMEOUT 后 NOT_CAUGHT_UP 无法自愈

- 需求 `req_20261220T034101_2ece041d`（关联 `req_20261220T105937_f0906d49`）；基线 main `822331c`；文档现随 `lead/deadlock-fix`（PR #48）维护。
- 范围：调查与设计；不改产品行为、schema、权限与重放语义。A 的实现方案见 [delivery-recovery-plan-A.md](delivery-recovery-plan-A.md)，投递保证见 [delivery-semantics.md](delivery-semantics.md)。

## 一句话结论

死锁不是单个 bug，而是五段既有语义叠加：可重试超时被压成无分类的 `error` → Hub 持久化为终态且不可逆 → pending 行被判 `failed` 且无人重投 → cursor 不动 → 发送闸只认 cursor，而 `room_read` 不推进。最终只能人工 `agent_start` + 换站重投。

## 一图看懂

```mermaid
flowchart TD
  A["1 长回合超时<br/>adapter 发 TURN_TIMEOUT retryable=true<br/>随后 turn.end reason=timeout"]
  B["2 supervisor 丢分类<br/>Event 没有 code/retryable<br/>统一翻译成 status=error"]
  C["3 Hub 持久化终态 error<br/>状态机不接受 error→idle"]
  D["4 pending 行被终态化 failed<br/>不重投；cursor 只在成功时前进"]
  E["5 发送闸只认 cursor<br/>room_read 不推进 cursor"]
  F["死锁：收不到 → 说不出<br/>room_say = NOT_CAUGHT_UP<br/>只能人工 agent_start + 换站重投"]
  A --> B --> C --> D --> E --> F
```

## 五段证据（关键 file:line）

1. **超时产生**：OpenCode 默认回合静默预算 10m；超时先发 `{"code":"TURN_TIMEOUT","retryable":true}`，再发 `turn.end reason=timeout`（`internal/runtime/adapters/opencode/opencode.go:1264-1270`、`:1299-1300`）。
2. **分类丢失（根因汇聚点）**：supervisor 把 adapter error 统一翻成 `Event{Status:"error"}`，而 `runtime.Event` 没有 code/retryable 字段（`internal/runtime/supervisor.go:880-883`；`internal/runtime/port.go:36-47`）。
3. **终态 error**：`status=error` 原样落库；`applyRuntimeStatus` 对 error 目标放行一切来源；状态机规定 error 只能去 starting/stopped/archived（`internal/domain/agents/agents.go:80-81`、`:112-115`；`internal/app/runtime_events.go:74-79`）。
4. **行终态化**：agent 处于 error 时，replay 发送前直接判 `failed`（`agent is error: TURN_TIMEOUT...`），没有任何路径把它改回 pending；失败行不推进 cursor（`internal/app/delivery_replay.go:356-362`、`:181-202`）。QUEUE_FULL 等传输类错误相反：行留 pending，由自动排水重试。
5. **闸门闭环**：`room_say` 在 `latest > cursor && !inflight` 时返回 NOT_CAUGHT_UP；`room_read` 纯读、从不写 cursor（`internal/app/tools.go:485-499`、`:384-421`）。

## 复现（测试环境，确定性）

`TestDeliveryDeadlockAfterTurnTimeoutErrorRepro`（`internal/app/delivery_deadlock_repro_test.go`）：QUEUE_FULL 挂 pending → 注入 `status=error` 的 TURN_TIMEOUT → 节点送 `turn.finished` 并 idle → 断言 agent 仍 error、行 failed 且 LastError 含 `agent is error`/`TURN_TIMEOUT`、无 pending/applied、节点接受 0 条、无 `hub.agent.start`、cursor 恒 0、`room_read` 后 `room_say` 仍 NOT_CAUGHT_UP。

期望行为版（`turn.finished` 后应自动恢复、行应 applied、`room_say` 应成功）在基线上的原始失败：

```text
delivery_deadlock_repro_test.go:73: timed out waiting for agent auto-recovery from TURN_TIMEOUT error
--- FAIL: TestDeliveryDeadlockTurnTimeoutRecovery (3.09s)
```

## 修复候选与推荐

| 候选 | 一句话 | 取舍 |
|---|---|---|
| A 对账恢复 | Hub 条件 `error→idle`，并把可重试超时的 failed 行有限重投 | 能救存量，但触及终态/重放语义，需 Boss 授权；见 A 文档 |
| B 发送闸解耦 | `room_say` 改看未 ACK 行 / read-ack，不再只看 cursor | 只治「说不出」，削弱先赶上再发言；不建议单独做 |
| C 源头分类 | supervisor 保留 retryable；可重试超时发 `stalled`，连续超阈值才 `error` | 改动面最小，已实现 `0e81f16`；只切新事件，存量仍需 A |

**推荐**：C 先行，A 的对账子集随后，B 不单独做。顺序：C（已做）→ 观察一轮 → A（Boss 授权后）→ 再评估 B。

## 需 Boss 授权/确认

1. A1 条件 `error→idle`、A2 failed 行原地重投（6 个授权点见 A 文档）。
2. A 的配额默认值与上线顺序（建议先 A1 后 A2）。
3. 是否保留 A3 read-ack 作为应急兜底（建议不保留）。

## 未验证

- claude/codex/pi 与 DSH/driverproc 的超时产生点未逐一追到 Hub；它们共用 supervisor 翻译点，但 retryable 标注是否齐全未核。
- 生产 hub.log（需求引用的 03:25–03:29Z）未独立复核；复现完全在测试环境。
- 长回合 × 多房间并发、notices-only 行、Hub/Node 重启后的存量 pending 未覆盖。
