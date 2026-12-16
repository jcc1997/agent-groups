# M6-F12 真实 runtime sleep→wake 同 session 续聊 smoke

> 2026-12-16（+08:00）· 执行：m6-real-smoke（task-82）· 结论：**PASS（Claude Code，真实 auto local ag-node）**
> 范围：本机真实 runtime 手工 smoke（非 CI）；未改产品代码；临时数据/脚本在 `/tmp/ag-f12-real/`，不提交。

## 环境与方法

- macOS 26.2 arm64、`go1.27.1`；`go build -o /tmp/ag-f12-real/agent-groups ./cmd/agent-groups`（HEAD `6f7c893` + 未提交 M6 工作树）。
- 真实 runtime：`claude` 2.1.333（Claude Code；`claude auth status` 报已登录，凭据本身不记录）；agent `runtime=claude`、`model=haiku`。
- Hub：`AG_NODE_IDLE_TTL_MS=15000 AG_NODE_WORKSPACE_ROOT=/tmp/ag-f12-real/workspace /tmp/ag-f12-real/agent-groups hub --data-dir /tmp/ag-f12-real/hub-data --host 127.0.0.1 --port 47812`
  - **未设** `AG_E2E_FAKE_RUNTIME` / `AG_FAKE_REPLY_TEMPLATE`；`/api/v1/meta` 的 runtimes 为 `claude/codex/dsh/pi`，auto local node `node_20261216T105753_f276a6ba`（pid 95276）能力也只有这 4 个，**不含 fake**。
  - Node 数据 `hub-data-node/`、workspace `/tmp/ag-f12-real/workspace/`；未触碰 `~/.agent-groups`、`.dev`、`/tmp/ag-s4`。
- 驱动：临时脚本 `smoke.py`（boss HTTP API + 只读 state/log/DB/sqlite 检查）、`proc_check.py`（只验证休眠时进程停，不发消息）。共发 **2 条** boss 短消息（各约 20–40 字）。
- 只做了 Claude；Codex/DSH/Pi（F12 只要求 ≥1 个有凭据真实 runtime）未跑。

## 时间线（+08:00）

| 时间 | 步骤 | 观测结果 |
|---|---|---|
| 18:59:39.428 | `POST /api/v1/agents` `{name:"f12-real-smoke", runtime:"claude", model:"haiku"}` | leader `thoughtful-sam`，默认放置到 local node `node_20261216T105753_f276a6ba`，room `room_20261216T105939_e139c3da` |
| 18:59:39.735 | `POST /api/v1/agents/thoughtful-sam/start`（306ms 返回） | `status=idle`、`processState=active`、`sessionState=live`、`sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f` |
| 18:59:39.741 | 发第 1 条：`请只回复：M6F12-A-185938`（seq 1） | — |
| 18:59:43.772 | leader 真实回复（约 4.0s） | seq 2，`M6F12-A-185938`；delivery seq 1 `applied`/`followup`；18:59:44 `lastTurn.status=replied`、`status=idle`、`processState=active` |
| 19:00:00.49 | idle TTL(15s) 到期 | `status=idle`（非 stopped）、`processState=sleeping`、`sessionState=resumable`、**sessionId 不变**；node `state.json`：`processState=sleeping`、`lastAppliedSeq=1`、0600；node.log `agent idle sleeping` |
| 19:00:00.496 | 发第 2 条（休眠期间）：`请只回复：M6F12-B-185938；并顺便说出我上一条消息里的标记。`（seq 3；**不含 M6F12-A**） | — |
| 19:00:01 | 唤醒 | hub.log `agent auto-woke for delivery reason=snapshot_sleeping sessionId=9bdf…`；node.log `runtime resumed session … session=9bdf…`、`agent started … sessionId=9bdf…`、`agent woken from idle sleep …`；adapter log `spawned claude pid=98564 resume=true session=9bdf…`（首次为 `pid=98211 resume=false`） |
| 19:00:05.529 | leader 真实回复（约 5.0s） | seq 4：`M6F12-B-185938` + `上一条消息的标记：M6F12-A-185938`；detail `status=running`、`processState=active`、`sessionState=live`、**sessionId 不变**；delivery seq 2 `applied`；**第 2 条消息不含 A，回复召回 A → resume 了上下文** |
| 19:00:21.7 | 回复后 TTL 重新计时并再次休眠 | `processState=sleeping`、`sessionState=resumable`、sessionId 不变；node state `lastAppliedSeq=2` |
| 19:00:21.716 | `POST /agents/{id}/stop` | `status=stopped`、`processState=stopped`、`sessionState=resumable`、sessionId 保留；DB `agents.session_id=9bdf…`，`node_id` 正确；2 条 delivery 均 `applied/followup` |

## 休眠 = 真实 runtime 进程已停（补充 `proc_check.py`，不发消息）

另起 leader `vivid-stella`（同 node，`runtime=claude`、`model=haiku`，session `cdeaa7a1-a4c8-48bb-902a-a985e382dbcc`，**未发消息**）：

- active 时：adapter log `spawned claude pid=296 resume=false session=cdeaa7a1-…`；`ps`：`296 95276 R /Users/jinchao.chen/.local/bin/claude`（node pid 95276 的子进程），`pgrep -P 95276` = `[296]`。
- 约 16.1s 后 `processState=sleeping`：`ps -p 296` → 空；`pgrep -P 95276` → 空；node 95276 仍存活；`state.json` `processState=sleeping`、session 不变、0600、不含 agent token。随后 `POST stop` 正常。

## 关键原始日志（节选，凭据/token 不外带）

`hub-data/logs/node.log`（agent `thoughtful-sam`）：

```
18:59:39 INFO in-process runtime driver started agent=thoughtful-sam runtime=claude
18:59:39 INFO agent started agentId=thoughtful-sam runtime=claude sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f commandId=cmd_20261216T105939_b0bd934e
19:00:00 INFO agent idle sleeping agentId=thoughtful-sam sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f
19:00:01 INFO runtime resumed session agent=thoughtful-sam runtime=claude runtime=claude session=9bdfada0-9fed-4264-b2c2-a0745bf6638f
19:00:01 INFO agent started agentId=thoughtful-sam runtime=claude sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f commandId=cmd_20261216T110001_5f2c0d2c
19:00:01 INFO agent woken from idle sleep agentId=thoughtful-sam sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f commandId=cmd_20261216T110001_5f2c0d2c
19:00:21 INFO agent idle sleeping agentId=thoughtful-sam sessionId=9bdfada0-9fed-4264-b2c2-a0745bf6638f
19:00:21 INFO agent stopped agentId=thoughtful-sam commandId=cmd_20261216T110021_49d5a62e
```

`hub-data-node/logs/adapter-thoughtful-sam.log`：两次 `spawned claude pid=98211 resume=false session=9bdf…` → `spawned claude pid=98564 resume=true session=9bdf…`。

Hub 日志：`{"time":"2026-12-16T19:00:01.808497+08:00","level":"INFO","msg":"agent auto-woke for delivery","agentId":"thoughtful-sam","reason":"snapshot_sleeping","sessionId":"9bdfada0-9fed-4264-b2c2-a0745bf6638f",...}`。

SQLite `deliveries`（agent `thoughtful-sam`）：seq 1 → `applied/followup`（msg `…69611083`）；seq 2 → `applied/followup`（msg `…fc0072a0`）。无重复回复。

## 结论与边界

- **PASS**：本机有凭据的真实 Claude runtime 在真实 ag-node 上完成 start → 真实回复（marker A）→ 15s idle TTL → `processState=sleeping`（实测 runtime 子进程退出）→ 休眠中收到带新 marker B 的消息 → 同 `sessionId` 唤醒并回复，且召回上一条消息的 marker A；随后再次休眠。DB / node `state.json` / node 日志 / adapter 日志 / hub 日志互证。
- 本次走 Hub auto-wake 路径（`agent auto-woke for delivery` → `hub.agent.start`），Node 以 `resume=true` 同 session 拉起；Node 内部 deliver 自唤醒路径本次未单独发生。
- 未覆盖：Codex/DSH/Pi、远程 Linux、UI、故障注入。未改产品语义；执行后已停 hub/node（pid 95252 / 95276）且无残留进程/端口。
