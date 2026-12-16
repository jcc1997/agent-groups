# M6.3 分布式 flow 验收 harness（headless）

`test/distributed/` 是 M6.3「Agent 放置与执行」的独立 headless 验收入口：用**真实二进制**拉起
hub + 多个独立 node 进程，走 boss HTTP API / agent MCP 面，验证 M6-F1..F4 的最小切片。
不经过浏览器、不 mock 生产代码、不改数据库；唯一依赖是 Node ≥ 20（内置 `fetch`）和
已经构建好的 `bin/agent-groups`。`sqlite3` 可选（仅用于白盒证据）。

## 一键运行

```bash
# 仓库根目录：先构建（webdist 已存在时也可只 go build，避免重建前端）
make build
# 或：go build -ldflags "-X main.version=0.1.0-dev" -o bin/agent-groups ./cmd/agent-groups

node test/distributed/run.mjs
```

- 默认使用 `<repo>/bin/agent-groups`。**未传 `--bin` 且二进制不存在**时会打印清晰的
  setup 报错（提示 `make build` / `--bin` / `--build`）并以 exit code 2 退出。
- 不想依赖 `bin/` 时：`node test/distributed/run.mjs --bin /path/to/agent-groups`
  或 `node test/distributed/run.mjs --build`（从当前源码构建到临时 run 目录）。
- 需要看到每一步 evidence 可加 `--verbose`；需要保留日志加 `--keep`。

### 参数

| 参数 | 说明 |
|---|---|
| `--bin <path>` | 用指定二进制（默认 `<repo>/bin/agent-groups`） |
| `--build` | 从当前源码 `go build` 到临时 run 目录的 `bin/agent-groups`（不写 `bin/`） |
| `--flows F1,F2,F3,F4` | 只跑指定 flow（默认全跑；setup 始终执行） |
| `--timeout <秒>` | 单次等待超时，默认 30（`DIST_WAIT_TIMEOUT_MS` 可设毫秒） |
| `--keep` | 全部通过也保留临时 run 目录（`DIST_KEEP=1`） |
| `--verbose` | 实时输出 evidence（`DIST_VERBOSE=1`） |
| `--report <path>` | 额外写一份 JSON 报告（run 目录被清理后仍保留） |

退出码：`0` 全 PASS；`1` 至少一个 flow FAIL；`2` 构建/setup 失败（含二进制缺失）。
失败时自动保留 run 目录并打印 hub / local node / node2 / node4 的日志尾部；
成功时清理 run 目录（`--keep` 除外）。

## 运行环境（全部临时、与正式数据隔离）

```
$TMPDIR/ag-dist-<随机>/                 # 每次运行 mkdtemp，成功即删，失败保留
├── bin/agent-groups                     # 仅 --build 时使用
├── hub-data/                            # --data-dir（hub.db、config.toml、日志）
│   └── logs/node.log                    # hub 自动拉起的 local node 日志
├── hub-data-node/                       # local node 数据目录 (<dataDir>-node)
├── local-ws/                            # local node workspace root (AG_NODE_WORKSPACE_ROOT)
├── node2-data/ + node2-ws/              # 第二个独立 node（join + run）
├── node3-data/ + node3-ws/              # join 但从不 run（离线 node fixture）
├── node4-data/ + node4-ws/              # 在线但不含 fake runtime（runtime 校验 fixture）
└── logs/                                # hub.log / node2.log / node4.log / joins / build.log
```

- hub 绑定 `127.0.0.1` 的临时空闲端口（`--port` 随机）；boss token 从 hub stdout 的
  `?token=` 提取（同 `test/e2e/global-setup.mjs`）。
- 每个进程都显式传 `--data-dir` / `--workspace-root`；子进程环境里把 `AG_HOME`、
  `AG_NODE_HOME`、`AG_NODE_WORKSPACE_ROOT` 指向本次 run 目录，并设置
  `AG_E2E_FAKE_RUNTIME=1`、`AG_FAKE_REPLY_TEMPLATE=''`。**不会触碰**
  `~/.agent-groups`、`~/.agent-groups-node`、项目 `.dev/` 或 `bin/`（`--build` 除外）。
- 结束（含失败）会停掉 node2/node4 → hub（SIGTERM，超时再杀进程组）→ 清理 local node；
  最后扫描命令行里包含本次 run 目录的残留进程并 SIGKILL，打印 `leftover processes: none`。

## 启动的进程

| 角色 | 启动方式 | 用途 |
|---|---|---|
| hub | `agent-groups hub --data-dir hub-data --host 127.0.0.1 --port <随机>` | 纯控制面（不创建 runtime.Manager） |
| local node | hub 自动拉起（`hub-data-node`） | leader 默认放置目标 |
| node2 | boss API 发 join-token → `agent-groups node join ...` → `node run --data-dir node2-data` | 指定放置、跨 node、独立 node 执行 |
| node3 | 只 `node join`，永不 `node run` | 离线 node（`status=offline`）→ `NODE_OFFLINE` |
| node4 | `node join` + `node run`，但**不带** `AG_E2E_FAKE_RUNTIME` | online 但 capabilities 无 fake → `RUNTIME_UNAVAILABLE` |

node2 / node4 都以 `--data-dir` 使用独立目录；node2 的 join-token 由 boss API 签发，
node2/node3 的 node token 只存在各自 node.json（临时目录）。

## 覆盖矩阵（M6-F1..F4 最小切片）

| Flow | 断言 / 证据 |
|---|---|
| **F1** Node join / WSS online / 能力 / 心跳 / 错误 token | local node 自动 online；node2 通过 join-token + `ag node join` + `node run` online，`capabilities.runtimes` 含 `fake`；node3 join 后 `offline`；node4 online 且无 `fake`。node2 的 **HTTP heartbeat** 使 `lastSeenAt` 前进且保留 fake 能力。错误 node token：`GET /nodes/ws` 401 `UNAUTHORIZED`、真实 WS upgrade 握手 401、无 token 握手 401、`POST /nodes/{id}/heartbeat` 401；拒绝后 node2 仍 online。 |
| **F2** leader 默认放置 local node；只在 node 执行；消息回复 | 不传 `nodeId` 建 leader → 响应/`GET /agents/{id}`/`GET /agents`/SQLite `agents.node_id` 均为 local node。`start` 200 且 `idle`；node 侧高层证据：`<local-ws>/<agentId>` 与 `<local-node-data>/agents/<agentId>` 存在，**hub 侧 `<hubData>/agents/<agentId>` 不存在**（hub 只有 `<agentId>.json` 身份 token，无 runtime 目录）。boss 发消息 → fake leader 回复落库（seq 递增、`lastMessage` 更新）→ SQLite `deliveries.status=applied, applied_mode=followup`。 |
| **F3** 放置：leader→node2、niuma 默认 leader node / 改选 local、共享 office、锁定 | 显式 `nodeId=node2` 建 leader → start → node2 workspace/runtime 存在、hub runtime 不存在。`worker_spawn` 不传 nodeId → niuma.nodeId = leader.nodeId(node2)，node2 上 workspace/runtime 存在；`worker_spawn` 带 `nodeId=local` → niuma 在 local 创建/启动，node2 无其目录。**共享 office（B2/M7）**：两次 spawn 的 `roomId` 相同且 `GET /agents/{id}` 的 `roomId` 一致；`rooms.kind=office`、成员为 leader+两个 niuma；boss `GET /rooms/{office}/messages` → 403 `FORBIDDEN`。leader 先 `room_read` 确认 office 已追平（fresh office `latestSeq=0`）再 `room_enter`+`room_say` 一条广播；**两个 niuma（分处 node2/local）都经 hub 收到并各自回复**（按 authorId 区分），SQLite 中两个 niuma 与 leader 的 office delivery 均 `applied`。停掉两个 niuma 后，leader 再次 `room_read`/追平（`latestSeq=3, cursor=3`）并 `room_say` 第二条成功（回归 `NOT_CAUGHT_UP`）。启动后 `PATCH /agents/{id}/config {nodeId: other}` → HTTP 409 `NODE_IMMUTABLE`（leader 与已启动 niuma），nodeId 不变；**启动前** PATCH nodeId 允许并持久化，随后 start 在改选后的 local node 上执行。 |
| **F4** start / deliver / turn 回传 / stop / 重启；离线与 runtime 校验 | 默认 leader → start → idle；deliver（boss 消息）→ fake 回复落库 → `lastTurn.status=replied`（`node.agent.event turn.finished` 回传投影）→ SQLite delivery `applied`。`POST stop` 200 且耗时 <8s（节点 stop ack 未超时）、status=`stopped`、node 保持 online；stop 后再次 start + deliver 成功。离线 node3 上建 leader 成功但 `start` → HTTP 503 `NODE_OFFLINE`；online 但无 fake 的 node4 上 `start` → HTTP 503 `RUNTIME_UNAVAILABLE`；两种失败后 agent 均保持 `created`（未变 idle/running）。 |

额外证据（非独立 flow）：每步输出实际 HTTP 状态、错误 code/message、SQLite 行、nodeworkspace 路径；
失败时附 hub / local node / node2 / node4 日志尾部，报告里区分 `acceptance/contract` 与
`harness/environment`。`sqlite3` 不存在时 DB 断言自动降级为说明（API 断言仍生效）。

### 测试技巧 / 已知假阳性防护

- **fake 回复文本**是 `收到: [agent-groups delivery] ... #1 ... <原 marker>`（fake runtime 收到的是
  渲染后的 delivery envelope，不是裸原文）。matcher 要求 authorKind 正确、包含唯一 marker 且含
  `收到:`，不依赖 marker 紧跟 `收到:`。
- **共享 office 与 `NOT_CAUGHT_UP` 追平闸门（Stage4/M7/B2）**：每 leader 的多个 niuma 共用一个
  office 房（不再是每 niuma 一个 work 房），`room_say` 要求调用者 cursor ≥ 房间 latestSeq；
  `room_read` 只读、不推进 cursor（cursor 由成功的 delivery envelope 推进）。F3 在 leader
  `room_enter`/`room_say` 前先 `room_read` office 并等待/断言 leader cursor 追平（fresh office
  的 `latestSeq=0`）；若仍命中 `NOT_CAUGHT_UP`，重读/等 cursor 后重试。随后发**一条** office
  广播，同时验证两个 niuma 的节点执行与回传（不再对共享 office 逐个 niuma 连续 room_say）；
  等两个 niuma 回复后停掉它们，再做第二次 `room_read`+`room_say` 验证追平后可以继续发言。
- **fake 共享 office 回声**：多个 fake agent 在同一 office 会互相回复，并可能对系统 no-reply
  提醒再回复，形成持续 chatter。F3 等到两个 niuma 的各一条 reply 后立即 `POST stop` 两个
  niuma 及两个已启动 leader，终止回声环（F2/F4 是 boss↔leader direct room，无环）。这是 fake
  runtime 的确定性行为，不是产品缺陷。
- **D3 inline cap（1KB/100 行）**：`room_read` 消息多时 MCP 返回
  `{truncated:true,tmpDir,file,...}`。`lib.mjs:mcpTool` 会跟随 `tmpDir/file` 读回完整 JSON
  （harness 与 hub 同机、同一临时目录）再交给断言；这是 MCP 契约行为，不是放宽断言。
- **hub 未执行 agent 的证据**：`<hubData>/agents/<id>`（runtime 目录）不存在，而
  `<nodeData>/agents/<id>`（runtime.Manager 的 per-agent 目录，含 `prompt` 等）存在；
  hub `agents/` 下只有 `<id>.json`（agent token 文件）。再加上离线 start 失败与 node 独立进程
  `agent started` 日志，形成交叉证据。
- **stop ack 证据**：`StopAgent` 在 broker 等 ack 超时（15s）时仍会把状态置 stopped；因此
  F4 额外断言 stop 请求耗时 < 8s（本次实测 1ms）并验证 stop 后可 restart + deliver。

## 已知未覆盖 / 明确延后（不属于 M6.3 F1–F4 切片）

- **M6.4**：idle sleep / wake、`processState`/`sessionState` 投影、session id 复用（stop→start 只验证
  能重新执行，不断言同一 session）。
- **M6.5**：per-agent delivery seq/lastAppliedSeq、ack 丢失/重发去重、Node 离线排队与重连 replay、
  Node/Hub 重启恢复、reconcile。
- **M6.6/M6.7**：node 撤销（`hub.node.revoked`）、join token 一次性/过期、token 轮换、TLS/WSS
  部署、远程 Linux 机器验收、真实 Claude/DSH/Codex/Pi CLI（harness 只用 fake runtime）。
- **未等待 15s WSS heartbeat 周期**：F1 用 HTTP heartbeat fallback（`--once` 同一 handler）验证
  lastSeenAt 前进；WSS 心跳帧由 `internal/hub/nodews_test.go` / `internal/node` 单测覆盖。
- **节点断连→offline 的 45s 状态窗口**：F4 用「join 但从未 run」的 node3（`status=offline`）验证
  `NODE_OFFLINE`，未等待 kill node 后的 `recently_lost → offline` 时间窗。
- **`cancel` 帧、共享 office 内多轮连续发言的完整追平/去重（F3 只发一条广播）、多节点默认放置歧义**
  （本地 node 缺失时 `nodeId is required`）未在 harness 断言。
- Windows 未验证；`ps`/`pgrep`/SIGTERM 清理逻辑按 macOS/Linux 编写。

## 与 Stage4 / M7 的关系

- Stage4 重构后 E2E 套件已重组（`test/e2e/tests/` 为 onboarding / leader room / meetings /
  secretary 等）；本 harness 不依赖 `test/e2e/**`，全部使用自身临时 hub/node 与 fake runtime。
- 共享 office（B2/M7）落地后，F3 从「每 niuma 独立 work 房 + 两次 room_say」适配为
  「共享 office + 一次广播 + 两 niuma 各回一条 + 共享 office/可见性断言」，放置/锁定/投递验收未削弱。

## 文件

- `run.mjs` — 入口：构建/启动/flow/报告/清理。
- `lib.mjs` — 零依赖 helper：进程管理、HTTP 客户端、MCP 调用（含 D3 truncation 跟随）、
  sqlite 白盒查询、WS 握手状态、等待/断言。
- `README.md` — 本文档。

## 最近一次独立验收记录（2026-12-16 Stage4 共享 office 适配，macOS arm64 / Node v24）

```bash
go build -ldflags "-X main.version=0.1.0-stage4" -o /tmp/ag-stage4-bin ./cmd/agent-groups
node test/distributed/run.mjs --bin /tmp/ag-stage4-bin --timeout 40
```

- 结果：**F1 PASS / F2 PASS / F3 PASS / F4 PASS**（总耗时约 10.6–11.0s，其中 flow 约 7.2s；
  `leftover processes: none`；连续 4 次完整运行均 ALL PASS，`--flows F3` 单独运行也 PASS）。
- 修复前 F3：`NOT_CAUGHT_UP: agent has unread messages in this room`（共享 office 下第二次
  `room_say` 时 leader cursor 落后于 room latestSeq）；修复后 F1–F4 全 PASS。
