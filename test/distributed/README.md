# M6 分布式 flow 验收 harness（headless，F1–F11）

`test/distributed/` 是 M6「Hub–Node 分布式执行」的独立 headless 验收入口：用**真实二进制**拉起
一个 hub + 多个独立 node 进程（含短 idle TTL 节点），走 boss HTTP API / agent MCP 面，验证
`docs/stage4/M6-distributed-execution.md` 的 Flow 矩阵 **F1–F11**。不经过浏览器、不 mock 生产
代码、不改数据库；唯一依赖是 Node ≥ 20（内置 `fetch`）和已构建的 `agent-groups` 二进制。
`sqlite3` 可选（仅用于白盒证据；缺失时 DB 断言降级为说明）。

## 当前状态（2026-12-16 最终收口；2026-12-17 跨机补验）

| Flow | 实现切片 | harness 状态 |
|---|---|---|
| F1 Node join / 心跳 / 能力 / 错误 token | M6.2/M6.3 | ✅ 已实现并跑通 |
| F2 leader 默认放置 local node、只在 node 执行、消息回复 | M6.3 | ✅ 已实现并跑通 |
| F3 放置：指定 node2、niuma 默认/改选、共享 office、nodeId 锁定 | M6.3 + B2/M7 | ✅ 已实现并跑通 |
| F4 start/deliver/turn 回传/stop/重启、离线与 runtime 校验 | M6.3 | ✅ 已实现并跑通 |
| F5 sleep/wake/同 session、显式 stop 不唤醒 | S1（M6.4） | ✅ 已实现并跑通 |
| F6 Node 离线排队 → 重连按序 replay 恰好一次 | S2（M6.5） | ✅ 已实现并跑通 |
| F7 Node 重启：已应用不重放、lastAppliedSeq、pending 补齐 | S2（M6.5） | ✅ 已实现并跑通 |
| F8 Hub 硬杀重启：pending 保留、Node 重连 replay、旧 idle 唤醒 | S2（M6.5） | ✅ 已实现并跑通 |
| F9 Node revoke：live 退出/401、agents stopped、pending 收尾 | S3（M6.6） | ✅ 已实现并跑通 |
| F10 Hub-only 协作（静态边界 + 跨 node leader↔niuma） | M6.3 结构性 | ✅ 已实现并跑通 |
| F11 代码边界（Hub 无 repo/worktree/workspace/agent runtime） | S0（M6.3b） | ✅ 已实现并跑通 |

- 当前 **没有任何 flow 标记 `pending`**：默认 `node test/distributed/run.mjs` 跑 F1–F11 全量，
  `--strict --bin <bin>` 应 `RESULT: ALL PASS`（exit 0）。本机 2026-12-16 最终验证：**本地
  F1–F11 ALL PASS（64.7s）**、**远程 Linux F1–F11 ALL PASS（49.7s）**。
- `pending` 机制保留给未来新增 flow：带 `pending` 的 flow 默认 `SKIP` 且不计 PASS
  （summary 单列 `PENDING (not counted as PASS)`，`--strict` 使 exit 1）；`--run-pending`
  可强制演练（未实现时以明确断言失败，不伪造通过）。
- **跨机 Hub↔Node 补验（2026-12-17）**：独立入口 [cross-machine.mjs](cross-machine.mjs)（不动 `run.mjs`/`lib.mjs`）——Mac 本机 Hub ↔ `ssh cloud` 远程 Linux Node，经 `ssh -N -R 46321:127.0.0.1:46321 cloud` 同端口反向隧道跑真实 WSS/MCP；**C1–C5 ALL PASS，112.2s**（join/online → 远端 leader 执行/回复落库 → stop/restart 同 session → idle sleep/wake 同 session → revoke 退出/旧 token 401；fake runtime 仅远程）。证据 [docs/stage4/evidence/M6.7-cross-machine.md](../../docs/stage4/evidence/M6.7-cross-machine.md)。

## 一键运行

```bash
# 仓库根目录：先构建（webdist 已存在时也可只 go build，避免重建前端）
make build
# 或：go build -ldflags "-X main.version=0.1.0-m66" -o /tmp/ag-m66-local ./cmd/agent-groups

node test/distributed/run.mjs --bin /tmp/ag-m66-local --timeout 40 --strict
```

- 默认使用 `<repo>/bin/agent-groups`。**未传 `--bin` 且二进制不存在**时打印清晰的 setup 报错
  （提示 `make build` / `--bin` / `--build`）并以 exit code 2 退出。
- 可用 `--flows F5` / `--flows F11,F10` 只跑子集（setup 始终执行，邻居依赖自理）。
- 需要逐步 evidence 加 `--verbose`；需要保留临时目录加 `--keep`；`--report <path>` 写 JSON。
- 不要与 `test/e2e` 或其他 harness 并发跑（SQLite 单 runner + 端口/临时目录隔离约定）。

### 参数

| 参数 | 说明 |
|---|---|
| `--bin <path>` | 用指定二进制（默认 `<repo>/bin/agent-groups`） |
| `--build` | 从当前源码 `go build` 到临时 run 目录（不写 `bin/`） |
| `--flows F1,F2,...` | 只跑指定 flow（默认 F1..F11 全选） |
| `--run-pending` | 忽略 `pending` 标记，实际执行选中 flow（当前无 pending flow） |
| `--strict` | 任何 flow 为 SKIP 时退出码 1（最终门禁用） |
| `--timeout <秒>` | 单次等待超时，默认 30（`DIST_WAIT_TIMEOUT_MS` 可设毫秒） |
| `--keep` | 全部通过也保留临时 run 目录（`DIST_KEEP=1`） |
| `--verbose` | 实时输出 evidence（`DIST_VERBOSE=1`） |
| `--report <path>` | 额外写一份 JSON 报告（run 目录清理后仍保留） |

退出码：`0` 没有 FAIL（`--strict` 时还要求无 SKIP）；`1` 至少一个 FAIL（或 `--strict` 有 SKIP）；
`2` 构建/setup 失败。失败时保留 run 目录并打印 hub / local node / node2 / node4 / node5 日志
尾部；没有失败时清理 run 目录（`--keep` 除外）。报告区分 `acceptance/contract` 与
`harness/environment`，记录 `passed/failed/skipped/complete`。

## 运行环境（全部临时、与正式数据隔离）

```
$TMPDIR/ag-dist-<随机>/                 # 每次运行 mkdtemp，成功即删，失败/--keep 保留
├── hub-data/                            # --data-dir（hub.db、config.toml、.git 自动提交、日志）
│   └── logs/node.log                    # hub 自动拉起的 local node 日志
├── hub-data-node/                       # local node 数据目录 (<dataDir>-node)
├── local-ws/                            # local node workspace root
├── node2-data/ + node2-ws/              # 第二个独立 node（join+run；放置/离线/重启用）
├── node3-data/ + node3-ws/              # join 但从不 run（offline node fixture）
├── node4-data/ + node4-ws/              # 在线但不含 fake runtime（runtime 校验 / live revoke）
├── node5-data/ + node5-ws/              # 短 idle TTL node（AG_NODE_IDLE_TTL_MS=200；sleep/wake/F10）
└── logs/                                # hub.log / node2.log / node4.log / node5.log / joins
```

- hub 绑定 `127.0.0.1` 的随机空闲端口；boss token 从 hub stdout 的 `?token=` 提取。
  F8 重启 hub 时复用同 dataDir/端口与已有 boss token（重启不再打印 token）。
- 每个进程显式传 `--data-dir` / `--workspace-root`；子进程把 `AG_HOME`、`AG_NODE_HOME`、
  `AG_NODE_WORKSPACE_ROOT` 指向本次 run 目录，并设置 `AG_E2E_FAKE_RUNTIME=1`、
  `AG_FAKE_REPLY_TEMPLATE=''`；node5 额外 `AG_NODE_IDLE_TTL_MS=200`。**不会触碰**
  `~/.agent-groups`、`~/.agent-groups-node`、项目 `.dev/` 或 `bin/`（`--build` 除外）。
- 清理：先停所有独立 node（含重启后的实例/被撤销探针）→ hub（SIGTERM，超时杀进程组）→ 清理
  local node；再扫描命令行包含本次 run 目录的残留进程并 SIGKILL，打印 `leftover processes`。

## 启动的进程

| 角色 | 启动方式 | 用途 |
|---|---|---|
| hub | `agent-groups hub --data-dir hub-data --host 127.0.0.1 --port <随机>` | 纯控制面（不创建 runtime.Manager） |
| local node | hub 自动拉起（`hub-data-node`） | leader 默认放置；F10 leader / F11 边界 |
| node2 | join-token → `node join` → `node run`；F6/F7/F8 期间 stop/restart 同数据目录 | 放置、离线队列、Node/Hub 重启、revoke |
| node3 | 只 `node join`，永不 `node run` | 离线 node（`status=offline`）→ `NODE_OFFLINE` |
| node4 | join + run，**不带** `AG_E2E_FAKE_RUNTIME` | online 无 fake → `RUNTIME_UNAVAILABLE`；F9 live revoke |
| node5 | join + run + `AG_NODE_IDLE_TTL_MS=200` | F5 短 TTL sleep/wake；F10 跨 node niuma |

## 覆盖矩阵（M6-F1..F11）

| Flow | 断言 / 证据 |
|---|---|
| **F1** Node join / WSS online / 能力 / 心跳 / 错误 token | local node 自动 online；node2 通过 join-token + `node join` + `node run` online，`capabilities.runtimes` 含 `fake`；node3 join 后 `offline`；node4 online 无 `fake`；node5 短 TTL online。node2 HTTP heartbeat 使 `lastSeenAt` 前进且保留 fake 能力。错误 node token：`GET /nodes/ws` 401 `UNAUTHORIZED`、WS upgrade 握手 401、无 token 401、heartbeat 401；拒绝后 node2 仍 online。 |
| **F2** leader 默认放置 local node；只在 node 执行；回复 | 不传 `nodeId` 建 leader → create 响应 / `GET /agents/{id}` / `GET /agents` / SQLite `agents.node_id` 均为 local node。node 侧 `<local-ws>/<agentId>` 与 `<local-node-data>/agents/<agentId>` 存在，hub 侧 `<hubData>/agents/<agentId>` 目录不存在（hub 只有 `<id>.json` token 文件）。boss 消息 → fake 回复落库、seq 递增、`lastMessage` 更新 → SQLite `deliveries.status=applied, applied_mode=followup`。 |
| **F3** 放置：leader→node2、niuma 默认 leader node / 改选 local、共享 office、锁定 | 显式 node2 leader、默认 niuma 在 node2、改选 niuma 在 local，各自 workspace/runtime 目录正确且不串节点。共享 office（B2/M7）：两次 spawn `roomId` 相同且 detail `roomId` 一致、`rooms.kind=office`、成员=leader+两 niuma、boss `GET /rooms/{office}/messages` 403 `FORBIDDEN`。leader `room_read` 确认 fresh office `latestSeq=0` 后 `room_enter`+`room_say` 一条广播；两个 niuma 按 authorId 各自回复，SQLite office deliveries applied；停掉 niuma 后 leader 追平并第二次 `room_say` 成功（回归 `NOT_CAUGHT_UP`）。启动后 PATCH `nodeId` → 409 `NODE_IMMUTABLE`（leader+niuma）；启动前 PATCH 允许并持久化，改选后 start 在 local 执行。 |
| **F4** start/deliver/turn 回传/stop/重启；离线与 runtime 校验 | start→idle；boss 消息→回复→`lastTurn.status=replied`（`turn.finished` 事件）→delivery applied；`POST stop` 200 且 <8s（实测 1–3ms）、status stopped、node online；stop 后重新 start+deliver 成功。离线 node3 start → 503 `NODE_OFFLINE`；online 无 fake 的 node4 start → 503 `RUNTIME_UNAVAILABLE`；失败后 agent 保持 `created`。 |
| **F5** sleep/wake/同 session；显式 stop 不唤醒（S1/M6.4） | 在短 TTL node5 建 leader：start→idle `processState=active/sessionState=live` → 200ms TTL 后 Hub 投影 `processState=sleeping`、`status` 仍 `idle`（不是 stopped）、`sessionState=resumable`、`sessionId` 不变；Node `<node5Data>/agents/<id>/state.json` 为 `sleeping` + 同 sessionId、mode 0600、**不含 token**；node5 日志有 `agent idle sleeping`（idle timer 执行 Manager.Stop）。boss 消息唤醒（兼容 Hub pre-wake `agent auto-woke`+`hub.agent.start` 与 Node 内部 `agent woken from idle sleep` 两路径）→ 回复落库、`lastTurn=replied`、active 投影 `sessionState=live`、sessionId 全程不变；turn 完成后 TTL 重新计时再次 sleeping。显式 stop → `status=stopped`/`processState=stopped`/`sessionState=resumable`/sessionId 保留；再发 boss 消息 2.5s 内无回复、回复数不变、状态仍 stopped、Node state.json 仍 stopped（delivery 行若落库为 failed，不 applied、不唤醒）。 |
| **F6** Node 离线排队 → 重连按序 replay（S2/M6.5） | 停 node2（保留注册）→ 连发两条 boss 消息：delivery 行保持 pending/dispatched（不 failed/applied）、`seq>0` 递增、无回复、agent DB `status=idle`（不 error）。重启 node2 同 dataDir → 重连后按 seq replay：A/B 各恰好一次回复（合并成一条则 A 在 B 前引用；分两条则 A.seq < B.seq）、deliveries 全 applied、sessionId 不变、`lastTurn=replied`。实测离线期间两条消息合并为 1 条 `pending(seq=1)`，重连后一条合并回复 `seq=3` 且 A 在 B 前。 |
| **F7** Node 重启 + lastAppliedSeq（S2/M6.5） | 在线回复 A → delivery applied、Node state.json `lastAppliedSeq>=seq`。无 pending 重启 node2：A 不重复回复、idle agent 不被 hello 自动拉起（`agent started` 日志计数不变）、sessionId 保留、状态不变 stopped/error。再停 node2 发 B（pending）→ 重启 node2：state.json 为 stopped+session，Hub 先 ensureAwake 再 replay → B 恰好一次、A 仍一次、deliveries 全 applied、`lastAppliedSeq` 前进到最大 seq、sessionId 不变。实测 seq 1→3。ack 丢失短路（seq≤lastAppliedSeq）留给 Go fake-WS 测试。 |
| **F8** Hub 硬杀重启 + replay（S2/M6.5） | 停 node2 → 发消息 → delivery pending → `SIGKILL` hub 进程组（含 local node）→ 同 dataDir/端口重启 hub（复用已有 boss token，不打印新 token）→ 重启 node2（同 dataDir，持久 state.json=stopped+session）→ 崩溃前 pending delivery 行 id 全部 applied、回复恰好一次、旧 idle agent 被唤醒且同 session、`lastTurn=replied`、`processState` active/sleeping、`lastAppliedSeq` 前进；auto-started local node 重连。 |
| **F9** Node revoke（S3/M6.6） | ① live revoke node4：`DELETE /nodes/{id}` → Node 收到 `hub.node.revoked` 进程退出（code=0）、status revoked、token WS 握手 401。② node2 上两个已启动 leader、停 node2 制造 pending → revoke node2：status revoked、两个 agent → stopped（sessionId 保留、processState=stopped、sessionState=resumable）、pending 全部置 `failed`（无残留 pending/dispatched、无 applied、无回复）；用 revoked token 重新 `node run` 以 exit 1 失败（401 UNAUTHORIZED / invalid node token）；WS 握手 401。 |
| **F10** Hub-only 协作 | 静态：nodewire 所有帧类型仅 `node.*`（Node→Hub）或 `hub.*`（Hub→Node）、无 peer/p2p/relay 类帧；`AgentSpec` 无 node/peer 地址字段；`internal/node` 非测试代码只有 1 处 `websocket.Dial` 且来自 `nodeWSURL(cfg.HubURL)`。动态：local leader + node5 niuma（不同节点）经共享 office 广播，niuma 经 hub 回复 → 跨 node 协作只经 Hub，无 node↔node 通道。 |
| **F11** 代码边界（S0/M6.3b） | 建 leader（local）→ MCP `project_create`（metadata-only）+ `requirement_create` + PATCH `defaultProjectId` → start；leader MCP `knowledge_write(project)` + `block_insert`。Node 本地 workspace/runtime 目录存在；**hub `<hubData>/agents/<id>` 目录不存在**、`agents/` 只有 `<id>.json` token 文件；walk hubData 无嵌套 `.git`、无 `workspaces/`/`wt`/`repo`、无 legacy `boards/`（根 `.git` 是 hub 自身 auto-git）。`projects/<pid>/knowledge/design/api.md` 与 `projects/<pid>/requirements/<rid>/board/main.md` 落盘且内容可读；boss 读 API：项目详情（含 requirement）、knowledge tree/file、`/boards/{requirementId}` 均 200 且含 marker；agent detail 不再暴露 `workspace/worktree/branch` 绑定。 |

额外证据：每步输出实际 HTTP 状态、错误 code/message、SQLite 行、node state.json、日志计数与路径；
失败时附各日志尾部。报告里区分 `acceptance/contract` 与 `harness/environment`。

### 测试技巧 / 已知假阳性防护

- **fake 回复文本**是 `收到: [agent-groups delivery] ... #1 ... <原 marker>`。matcher 要求
  authorKind/authorId 正确、包含唯一 marker 且含 `收到:`，不依赖 marker 紧跟 `收到:`。
- **共享 office 与 `NOT_CAUGHT_UP` 追平闸门（B2/M7）**：`room_say` 要求调用者 cursor ≥ 房间
  latestSeq；`room_read` 只读、不推进 cursor（cursor 由成功的 delivery envelope 推进）。F3 在
  fresh office（`latestSeq=0`）先读再发一条广播；停掉 niuma 后再次 `room_read`/等 cursor 追平
  再 `room_say`，回归 `NOT_CAUGHT_UP`；命中该错误会自动重读/等 cursor 重试。
- **fake 共享 office 回声**：多个 fake agent 在同一 office 会互相回复、并对 no-reply 提醒再回复。
  F3/F10 收到目标回复后立即 `POST stop` niuma（及 leader），F5 显式 stop 后验证不自动唤醒。
- **D3 inline cap**：`room_read` 大结果被 materialize 为 `{truncated,tmpDir,file}`；
  `lib.mjs:mcpTool` 跟随 `tmpDir/file` 读回完整 JSON，不断言截断壳。
- **Node 重连判定**：`/nodes` 的 `online` 有 45s lastSeen 窗口，停进程后 status 可能仍显示
  online；F6–F8 用进程级 `node websocket connected` 日志（新进程）或 hub 新日志作为真实重连
  信号，并在 stop 后留 800ms 让 hub 感知 WS 关闭。
- **sessionId 投影竞态**：`StartAgent` 在 start ack 后立即把 DB status 置 idle，而 sessionId
  投影由 Node ready 事件/ack 处理发布；慢机上紧跟 start 的首个 GET 可能看到 idle 但 sessionId
  为空（远程 Linux 首跑 F6 暴露）。需要 sessionId 的 F5–F9 用 `waitAgentReadySession`
  （轮询 idle + 非空 sessionId）再取基线，不断言紧邻 start 的瞬时快照。
- **F7 额外 system reminder**：慢机上重连重试可能产生一条 `system` room 的 no-reply 提醒
  delivery（seq 递增、empty message_ids、applied），fake 也会回一条不含 marker 的消息；F7 只按
  marker+authorId 断言 A/B 回复各恰好一次，并断言全部 delivery 行 applied + lastAppliedSeq≥max。
- **Stop ack 证据**：`StopAgent` 在 ack 超时（15s）时仍会把状态置 stopped；F4 额外断言 stop 耗时
  <8s 并验证 stop 后可 restart+deliver。
- **F11 根 `.git`**：hubData 自身是 auto-git 仓库；边界检查只忽略根 `.git`，任何嵌套 `.git`/
  workspace/repo/wt 都算违规。
- **F10 静态检查读 repo 源码**：`--bin` 可为外部构建，动态跨节点证据不依赖源码；静态部分校验
  `internal/nodewire/nodewire.go` + `internal/node/*.go`。远程/独立目录运行需把这些源码文件
  按原相对路径放在 harness 旁（见远程记录）。

## 已知未覆盖 / 明确延后

- **F12 真实 runtime resume**：见独立证据 `docs/stage4/evidence/F12-real-runtime.md`（本机真实
  Claude Code smoke）；本 harness 只用 fake runtime（session id 恒定 `fake-<id>`），远程 Linux
  host 仅有 `claude` CLI，未在远程跑真实模型 smoke。
- **ack 丢失/重复注入**：harness 无法在真实 Node 上可靠制造「Node 已应用但 ack 丢失」；该短路
  （`seq <= lastAppliedSeq`）由 Go fake-WS 测试覆盖；F7 覆盖 Node 重启后 pending 补齐与无重复。
- **跨机 Hub↔Node** 已由 [cross-machine.mjs](cross-machine.mjs) 单独补验（Mac Hub ↔ 远程 Linux Node，
  SSH 反向同端口隧道；C1–C5 PASS，fake runtime）；但**公网直连 TLS/WSS 证书验证、跨机真实模型、
  跨机 F6–F8 故障注入**未做。`run.mjs` 的 F1–F11 仍是同机单 runner（hub + 5 nodes）。
- **多 hub HA、join token 过期/轮换、真实证书/TLS 部署**：不在本 harness；F1 只覆盖错误 node token 拒绝。
- 未等待 15s WSS heartbeat 周期（F1 用 HTTP heartbeat fallback；WSS 心跳由 Go 单测覆盖）；
  未等待节点断连的 `recently_lost → offline` 45s 窗口（离线用从未连接的 node3 与进程停机）。
- `cancel` 帧、`WAKE_TIMEOUT` 专项、`hello.Agents` 乱序/全量 replace 对抗用例、Windows 清理逻辑
  未在 harness 断言。

## 远程 Linux 记录（M6.7）

- 2026-12-16：本机 macOS arm64 交叉编译 `GOOS=linux GOARCH=amd64 agent-groups`（version
  `0.1.0-m67`，ELF 64-bit x86-64 statically linked，sha256 `e50bb72e…`），上传到远程新目录
  `/tmp/ag-flow-m67-20261216-1858`（OpenCloudOS 9.4 x86_64 / 2 CPU / node v22.22.2 at
  `/root/.local/share/fnm/aliases/default/bin/node` / sqlite 3.42.0 / 无 go）。
- 远程命令（单 runner，`--strict --keep --report`）：
  `/root/.local/share/fnm/aliases/default/bin/node test/distributed/run.mjs --bin <dir>/agent-groups --flows F1,…,F11 --timeout 40 --strict --keep --report <dir>/out/report.json`
  → **F1–F11 全部 PASS，`RESULT: ALL PASS (49.7s)`，`leftover processes: none`**。
- 远程 F10 静态检查所需的 `internal/nodewire/nodewire.go`、`internal/node/*.go`（非测试）随
  harness 复制到远程 `<dir>/internal/...`。
- 首次远程运行 F6 在 18ms 失败 `offline-queue leader missing sessionId`（harness 在慢机上抢跑
  ready-event 的 sessionId 投影）；改为 `waitAgentReadySession` 后重跑全绿。详见
  `docs/stage4/evidence/M6.7-remote-linux.md`。
- 旧 `/tmp/ag-s4`（两个旧 node run 进程）与 `/tmp/ag-flow` 只读未触碰；本次远程新建目录/运行
  目录为 `/tmp/ag-flow-m67-20261216-1858` 与 `/tmp/ag-dist-kxCJOQ`（日志已脱敏）。

## 跨机 Mac Hub ↔ 远程 Linux Node（M6.7 补验，2026-12-17）

独立脚本（不破坏 `run.mjs`/`lib.mjs`）：

```bash
node test/distributed/cross-machine.mjs --port 46321 --keep --timeout 40 --verbose --report /tmp/ag-cross-report2.json
```

- 默认从当前源码构建 darwin hub + `GOOS=linux GOARCH=amd64` node（或 `--hub-bin`/`--node-bin`）→ 启动 Mac Hub（**不设** fake runtime；本地 auto node 仅对照）→ 建 `ssh -N -R <P>:127.0.0.1:<P> cloud` 反向同端口隧道 → 远程 `node join`/`node run`（fake runtime + `AG_NODE_IDLE_TTL_MS=1500` **仅远程**）经 `--hub http://127.0.0.1:<P>` 连回 Mac Hub；MCP URL 同 loopback 经同一隧道。脚本默认自动挑 30000–39999 端口、清理隧道/hub/remote node；`--keep` 保留证据，`--report` 写 JSON。
- 步骤：**C1** 跨机身份 + 隧道（远程 `curl 127.0.0.1:P/api/v1/health` 的 `started_at` 与本地 hub 一致）+ 远程 node online（linux/amd64、fake）→ **C2** 显式 remote nodeId 的 leader start → boss 消息 → 远程 fake → MCP 经隧道回 Hub → 回复/delivery applied（并断言 hub/local 无 agent runtime/workspace 目录，远程 workspace + state.json 0600）→ **C3** stop/restart 同 session → **C4** 1500ms idle TTL → sleeping → 消息唤醒同 session → **C5** revoke 远端 Node → 退出、agent stopped/session 保留、revoked token 重连 401。
- 2026-12-17 结果：**C1–C5 ALL PASS，112.2s**（C1 34.5s / C2 12.5s / C3 7.7s / C4 9.9s / C5 27.4s）；`leftover local/remote = none`；旧 `/tmp/ag-s4` 4 个旧进程未触碰。证据 [docs/stage4/evidence/M6.7-cross-machine.md](../../docs/stage4/evidence/M6.7-cross-machine.md)、报告 `/tmp/ag-cross-report2.json`、日志 `/tmp/ag-cross-run2.log`；保留目录 `/tmp/ag-cross-wcbnRq`（本地）与 `/tmp/ag-cross-wcbnRq-node`（远程）。
- 边界：SSH 隧道承载跨机流量，**不等于**公网直连 TLS/WSS 证书验证；跨机用 fake runtime（真实模型仅 F12 本机 Claude）；F6–F8 跨机故障注入未做。首跑 C2 超时为脚本漏发 `POST /start`（test-side），补上后全绿。

## 最近一次独立验收记录（2026-12-16，macOS arm64 + Linux x86_64 / Node v24 & v22）

最终 `run.mjs` sha256 前缀 `f58cd83d6f9b8766`（本地=远程），`lib.mjs` `73add795b183c890`；远程二进制
`0.1.0-m67` sha256 前缀 `e50bb72e5b735717`。

```bash
# 本地
go build -ldflags "-X main.version=0.1.0-m66" -o /tmp/ag-m66-local ./cmd/agent-groups
node test/distributed/run.mjs --bin /tmp/ag-m66-local --timeout 40 --strict --report /tmp/ag-m66-local-final-report.json
# → F1–F11 全部 PASS；RESULT: ALL PASS (64.7s)；leftover processes: none；run dir 已清理
```

| Flow | 本地耗时 | 远程 Linux 耗时 |
|---|---|---|
| F1 | 1112ms | 1114ms |
| F2 | 1291ms | 1250ms |
| F3 | 2433ms | 2191ms |
| F4 | 2512ms | 2491ms |
| F5 | 4061ms | 4029ms |
| F6 | 7134ms | 6234ms |
| F7 | 11702ms | 10514ms |
| F8 | 6868ms | 5982ms |
| F9 | 20588ms | 12489ms |
| F10 | 1285ms | 1251ms |
| F11 | 61ms | 39ms |
| 总计 | **64.7s** | **49.7s** |

- 本地日志 `/tmp/ag-m66-local-final.log`、报告 `/tmp/ag-m66-local-final-report.json`；
  预检 `--run-pending` 全过日志 `/tmp/ag-m66-local-run.log`（66.0s）。
- 远程报告/日志副本 `/tmp/m67-evidence/{report.json,run.sanitized.log}`；远程原目录保留证据
  （见 `docs/stage4/evidence/M6.7-remote-linux.md`）。
- 跨机补验（2026-12-17）：**C1–C5 ALL PASS，112.2s**，见上「跨机 Mac Hub ↔ 远程 Linux Node」与
  `docs/stage4/evidence/M6.7-cross-machine.md`。
