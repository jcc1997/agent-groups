# D7 汇总评审材料

- 版本：v1.0（D8 增量评审材料，2026-12-15）
- 日期：2026-12-15
- 用途：把 D1–D8 收敛成一页式评审材料——文档地图、系统组成、领域图、关键流程、决议快照、Stage 4 施工映射、风险与待确认项
- 状态：D1–D7 已确认；D8 设计完成，待 boss 确认

## 1. 文档地图

| 文档 | 内容 | 状态 |
|---|---|---|
| `docs/stage2/decisions/ADR-0001~0011` | 语言/形态、4 runtime、传输、存储、观测、桌面端、安装、权限、成本、数据目录、Hub–Node | 已定（2026-12-15） |
| `docs/stage3/D1-architecture-overview.md` | 仓库布局、10 个领域 + 关系图、依赖规则、进程模型、数据流 | 已确认 |
| `docs/stage3/D2-runtime-adapters.md` | RuntimePort、adapter 契约、manager、DSH/Codex/Claude/Pi | 已确认 |
| `docs/stage3/D3-tools-api-contracts.md` | 共享 MCP、51 个工具（sync/async）、消息卡、boss HTTP/SSE、错误码、配置 | 已通过（12-08） |
| `docs/stage3/D4-storage-autogit.md` | 数据目录、SQLite 27 表 + FTS5、迁移、自动 git、config.toml | 已通过（12-08） |
| `docs/stage3/D5-observability-security-packaging.md` | 排障优先的 trace/日志/turn 记录、安全必选项、打包升级 | 已通过（12-09） |
| `docs/stage3/D6-testing-ci-frontend.md` | 单元 + E2E、CI 两段门禁、前端工程与里程碑 | 已通过（12-09） |
| `docs/stage3/D8-hub-node-execution.md` | Hub–Node 分布式执行（WSS/Broker/placement/sleep/replay/安全） | 设计完成，待确认（2026-12-15） |
| 证据 | `docs/stage2/spikes/`（S1/S2/S4/S5）、`docs/stage2/spike/` | 已归档 |

## 2. 系统组成（目标：Hub + Node）

```mermaid
graph LR
  subgraph 浏览器
    BOSS["boss Web UI"]
  end

  subgraph Hub["Hub（控制面）"]
    HUB["hub 进程<br/>HTTP/SSE + MCP endpoint<br/>app / domain / sqlite / autogit / obs<br/>NodeRegistry + NodeBroker"]
    DB[("hub.db<br/>SQLite + FTS5")]
    FILES[("数据目录文件<br/>config.toml / knowledge / boards")]
    GIT[("data-dir .git<br/>文件型数据自动 commit")]
  end

  subgraph NodeA["Node（Mac）"]
    NA["ag-node<br/>runtime manager + session"]
    DA["DSH Host"]
    RA["codex app-server"]
  end

  subgraph NodeB["Node（Linux）"]
    NB["ag-node<br/>runtime manager + session"]
    RB["claude CLI"]
    RC["pi --mode rpc"]
  end

  BOSS -- "HTTP/SSE + boss token" --> HUB
  HUB --- DB
  HUB --- FILES
  HUB --- GIT
  HUB <-->|"WSS 出站"| NA
  HUB <-->|"WSS 出站"| NB
  NA --> DA
  NA --> RA
  NB --> RB
  NB --> RC
  DA -- "MCP URL" --> HUB
  RA -- "MCP URL" --> HUB
  RB -- "MCP URL" --> HUB
  RC -- "MCP URL" --> HUB
```

- 目标进程：hub + ag-node + agent；Hub 纯控制面，Node 执行面；单机默认 Hub 自动拉起本机 ag-node 子进程。
- 工具面：所有 runtime 统一走 Hub 内置 **HTTP MCP endpoint**；Node 不直连 agent 间。
- 存储：Hub DB 是运行状态真源；知识库/白板/config.toml 是文件真源（进 git）；Node workspace/session/logs 留在 Node。
- **当前 as-built（M6.1/M6.2）**：Hub 仍保留 runtime.Manager；WSS 只完成 hello/heartbeat/Broker 连接层；M6.3 完成后再以本图为准。

## 3. 领域划分与关系

10 个业务领域：**work**（项目/需求/任务）、**rooms**（房间/消息）、**delivery**（订阅/投递/通知）、**todos**（待办/会议/验收）、**agents**、**nodes**（执行节点/token/能力/状态）、**containers**（镜像/容器/exec）、**knowledge**、**whiteboard**、**system**；`platform` 为共享底座。

```mermaid
graph LR
  WORK["work"]
  ROOMS["rooms"]
  TODOS["todos"]
  DELIV["delivery"]
  AGENTS["agents"]
  KB["knowledge"]
  WB["whiteboard"]
  SYS["system"]
  NODES["nodes"]
  CONT["containers"]

  ROOMS -->|"消息投递（MessagePosted）"| DELIV
  ROOMS -->|"卡片消息：审批 / 知会 / 验收"| TODOS
  TODOS -->|"验收结果：关闭需求"| WORK
  TODOS -->|"验收 / 待办：启停 niuma"| AGENTS
  TODOS -->|"验收：写记忆"| KB
  TODOS -->|"通知入队"| DELIV
  DELIV -->|"投递消息 / 唤醒"| AGENTS
  AGENTS -->|"读写知识库 / 记忆"| KB
  AGENTS -->|"放置：node_id"| NODES
  NODES -->|"能力 / 在线状态"| AGENTS
  NODES -->|"离线：投递排队"| DELIV
  AGENTS -->|"容器 / 镜像工具"| CONT
  CONT -->|"执行：Node Docker"| NODES
  WORK -->|"需求：白板"| WB
  WORK -->|"需求：验收 / 会议房间"| ROOMS
  WORK -->|"项目：知识库"| KB
  KB -->|"文件写入：自动 git"| SYS
  WB -->|"文件写入：自动 git"| SYS
  SYS -->|"设置 / 权限默认值"| AGENTS
```

规则：领域之间零代码依赖；跨领域由 app 编排（强一致）或领域事件（EventBus，最终一致）；只存对方 id，不 join、不 import。详见 D1 §3。

## 4. 关键流程

### 4.1 一条消息回合

```mermaid
sequenceDiagram
  participant B as boss 浏览器
  participant H as hub HTTP/SSE
  participant R as rooms
  participant D as delivery
  participant BR as NodeBroker
  participant N as ag-node
  participant RT as runtime
  participant M as MCP endpoint
  B->>H: POST /api/v1/rooms/{id}/messages
  H->>R: 校验成员/闸门/分配 seq
  R-->>D: MessagePosted → 入队（按窗口）
  D-->>H: flushDue
  H->>BR: Send(agentId, delivery)
  BR->>N: WSS hub.agent.deliver（必要时 resume）
  N->>RT: send（steer / followup）
  RT->>M: 工具调用（room_read / room_say …）
  M->>H: ToolExecutor
  H-->>M: tool result
  RT-->>N: turn 事件（start / end）
  N-->>BR: event / ack
  BR-->>H: event / ack
  H->>R: 落消息 / 更新状态
  H-->>B: SSE message.created
```

### 4.2 审批 / 知会（消息卡）

```mermaid
sequenceDiagram
  participant RT as runtime
  participant H as hub
  participant B as boss 浏览器
  RT->>H: room_say(kind=approval_request)（立即返回）
  H-->>B: 直聊卡片 + 待办 + SSE
  B->>H: decision 消息（POST /rooms/{id}/messages）
  H->>H: 校验卡片未裁决 → 落 decision → 关待办
  H-->>RT: 投递（下一回合）
```

### 4.3 验收

```mermaid
sequenceDiagram
  participant RT as runtime
  participant H as hub（app 编排）
  participant W as work / agents / knowledge
  participant B as boss
  RT->>H: acceptance_submit（需求/分支/证据/已知限制）
  H-->>B: 验收房间 + 首条验收卡 + 待办
  B->>H: decision=accepted
  H->>W: 关闭需求 + 停 niuma + 写记忆（一个应用事务/编排）
  H-->>B: 房间关闭 + todo done
```

### 4.4 自动 git

```mermaid
graph LR
  EV["文件写入 / 配置保存 / 需求·验收事件"] --> DEB["防抖 5–10s"]
  DEB --> COM["git commit（auto: 触发类型 摘要）"]
  COM --> OK["成功：更新状态"]
  COM --> FAIL["失败：只记日志，不阻塞业务"]
```

- 只提交**文件型数据**（`projects/`、`boards/`、`config.toml` 等）；DB / workspaces / logs / agents / tmp 全部 ignore；无 remote，不上传。

### 4.5 runtime 启动与恢复

```mermaid
sequenceDiagram
  participant H as hub
  participant DSH as DSH Host + 插件
  participant ADP as adapter（codex/claude/pi）
  H->>DSH: spawn（独立 DSH_HOME / profile）
  DSH->>H: hello（agentId/token/protocol）→ ready（sessionId）
  H->>ADP: spawn（adapter-config.json）
  ADP->>H: ready（sessionId）
  H->>DSH: deliver（steer / followup）
  H->>ADP: send（steer / followup）
  H->>DSH: 崩溃后重启 + session resume
  H->>ADP: 崩溃后重启 + session resume
```

## 5. 决议快照

| 决策 | 结论 |
|---|---|
| 语言/形态（ADR-0001/0006/0007） | Go 单二进制；浏览器 UI；不做桌面壳；安装脚本；无自动更新 |
| runtime（ADR-0002/0003/0011） | DSH / Codex / Claude Code / Pi 4 种；统一 driver 帧契约（followup/steer/resume/cancel 硬要求）；**目标为 hub + ag-node + agent**：runtime manager 在 Node，Hub 经 WSS Broker 下发；当前 M6.1/M6.2 仍在 Hub |
| 工具面（D3） | 51 个工具；只有 `image_build` / `container_exec` 是 async（领域句柄，无 job 概念）；无 artifact/repo/bash 工具；大输出落 agent cwd 下 tmp 目录，agent 用原生工具读 |
| 消息与卡片（D3） | `room_say` 支持批量 + 线程；审批/知会/验收都是消息卡；裁决 = boss 的 `decision` 消息；无 approvalId/状态机 |
| 通知（D3） | agent inbox（`notice_list/read`）保留；不占房间 seq/水位，delivery 合并推送 |
| 存储（ADR-0004/D4） | SQLite 27 张普通表 + FTS5；`config.toml` 为配置唯一真源；知识库/白板内容真源是 markdown（不进 DB）；自动 git 只版本化文件型数据（ADR-0010） |
| 观测（ADR-0005/D5） | 排障优先：trace + 结构化日志 + turn 记录 + 5 个计数；不做性能采集/指标平台 |
| 安全（ADR-0008/D5） | token-only；默认 127.0.0.1；Origin/Host 校验；SSE 走 fetch+Header |
| 测试（D6） | 只有单元测试（PR）+ E2E（main，E1–E10 全绿 = ready to use）；无集成/契约测试概念；前端无单测；真机 smoke 里程碑手工；nightly/release 延后 |
| 成本（ADR-0009） | v1 不做成本能力 |

## 6. ADR → 设计 → Stage 4 施工映射

| ADR | 设计落点 | Stage 4 施工项 |
|---|---|---|
| 0001 Go/单二进制 | D1 §2/§5、D5 §9 | WS1 工程骨架 + 单二进制构建 |
| 0002 4 runtime/契约 | D2、D6 §3.1 | WS2 DSH 插件 → Codex → Claude → Pi adapter | 
| 0003 传输 + 进程边界 | D2 §1.1/§1.1.1/§1.2、D1 §5.1、D8 | WS2 单进程 as-built；D8 目标 hub + ag-node + agent，WSS 控制通道 |
| 0004 SQLite | D4 §2 | WS1 迁移 + repository |
| 0005 本地 OTel | D5 §3–§5 | WS6 obs（trace/日志/turn 记录） |
| 0006 不做桌面壳 | D1 §2、D5 §9 | WS5 Web UI embed |
| 0007 安装/升级 | D5 §9 | WS6 install.sh / 迁移演练（对外前） |
| 0008 token-only | D5 §8 | WS1 认证 + MCP token |
| 0009 不做成本 | — | 无 |
| 0010 自动 git | D4 §3 | WS6 autogit |
| 0011 Hub–Node | D8、D1 §3/§5、D2 §1.1.2、D3 §12、D4 §8、D5 §13、D6 §14 | M6 Node/Broker/placement/sleep/replay |
| D3 工具面 | D3 §2 | WS3 协作核心 + WS4 业务工具 |
| D6 测试 | D6 §5 | WS7 E2E 与门禁 |

## 7. Stage 4 施工计划（概要）

### 7.1 工作流

| 工作流 | 内容 | 依赖 |
|---|---|---|
| **WS1 工程底座** | Go 工程骨架、SQLite 迁移、config.toml、认证、HTTP/SSE、MCP endpoint 骨架、ToolExecutor 骨架 | — |
| **WS2 runtime** | DSH 插件控制面 + hub 直连 → Codex → Claude → Pi；adapter manager、崩溃恢复 | WS1 |
| **WS3 协作核心** | rooms/messages/delivery（窗口、闸门、epoch）、卡片（审批/知会/裁决）、notices | WS1 |
| **WS4 业务工具** | work/tasks、acceptance、knowledge（FTS）、whiteboard、容器工具、权限 | WS3 |
| **WS5 前端** | M1 引导/设置 → M2 直聊+卡片 → M3 验收 → M4 项目/知识库/白板 → M5 会议 | WS1/WS3 |
| **WS6 运维** | autogit、obs（trace/日志/turn 记录）、打包/安装脚本 | WS1 |
| **WS7 质量** | 单元测试、E2E（Playwright）、PR/main 门禁 | 全程 |
| **WS8 Hub–Node** | Node registry/WSS/Broker、placement、sleep/resume、delivery replay | WS2/WS3 |

### 7.2 里程碑与出口

| 里程碑 | 内容 | 出口 |
|---|---|---|
| M0 | 工程底座跑起来（hub 启动、/health、/meta、迁移、token、MCP endpoint 空工具集） | PR 绿 |
| M1 | 引导/设置 + DSH 路径首条真实回合（创建 leader → 直聊收发） | 真机 DSH 手工验证 + PR 绿 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox | E2E E1–E4 绿 |
| M3 | 验收闭环（验收房间、通过/打回、需求关闭、停 niuma、写记忆） | E2E E5 绿 |
| M4 | 项目/需求/任务/知识库/白板/容器工具；Codex/Claude/Pi adapter 完成 | E2E E6–E9 绿 + 4 runtime 手工 smoke |
| M5 | 会议 + 细节收尾 | E2E E10 绿 + boss 手工走查全部闭环 = ready to use |
| M6 | Hub–Node 分布式执行（Node 管理/WSS/Broker/placement/sleep/replay） | M6 flow 验收 + Stage5 前置 |

## 8. 质量门禁摘要

| 阶段 | 要求 |
|---|---|
| 本地 | 改动模块单元测试 + `gofmt`/`go vet` + 前端 `typecheck` |
| PR | 单元测试全量 + lint + `go build`（含 embed）+ 前端 `typecheck`/`build`；<10 分钟、无外部凭据 |
| main | E2E E1–E10 全绿 = ready to use；红当天修 |
| 里程碑 | 功能单测绿 + 对应 E2E 子测试绿 + 4 runtime 手工 smoke + 视觉走查 |

## 9. 风险登记（跨 D 汇总）

| # | 风险 | 影响 | 处理 |
|---|---|---|---|
| 1 | 4 种 runtime CLI 版本漂移（尤其 Codex app-server 实验性） | adapter 失效 | pin 版本 + 启动检测 + 里程碑手工 smoke |
| 2 | DSH 插件薄化后的 steer/卡片路径回归 | DSH 路径不可用 | M1 先做 + S2 证据对照 |
| 3 | 审批为协作约定，平台不强制 fail-closed | agent 可能绕过 | 提示词约束 + 工作区/runtime 权限；Stage 4 弱模型验证 |
| 4 | trace 断链（部分 runtime MCP client 不带 traceparent） | 排障变难 | agent+turn 兜底关联，标 degraded |
| 5 | E2E 用 fake runtime，不覆盖真机差异 | 真机问题漏到手工 | 里程碑 4 runtime 手工 smoke；对外前补自动化 |
| 6 | config.toml 整文件重写（UI 修改） | 手工注释丢失、并发覆盖 | tmp+rename；auto-git 历史兜底 |
| 7 | 白板/知识库无 DB 索引表（解析文件） | 大板子/大知识库变慢 | 规模压测；超限再考虑索引 |
| 8 | 不做性能指标/分析 | 性能问题只能靠日志推断 | 已知接受的取舍（D5） |

## 10. 待 boss 确认 / 输入

1. **Stage 4 真机资源**：4 种 runtime 安装 + 各自最便宜模型的 key/可用性（DSH/Codex/Claude/Pi），M1/M4 手工 smoke 需要；
2. **v1 是否要求本机 docker**：容器工具（9 个）依赖 docker；没装时工具报 `CONTAINER_UNAVAILABLE`、不影响其他功能——是否接受；
3. **ready to use 的验收方式**：E2E 绿后由 boss 手工走查 M2–M5 的核心闭环，确认即进入 Stage 5；
4. **发布前事项**（签名账号、分发渠道、升级演练、nightly）确认延后到 Stage 5，不阻塞 Stage 4。

## 11. Stage 3 出口 checklist

- [x] 关键契约可直接进入 Stage 4 施工：HTTP API、adapter 协议、MCP 工具 schema、DDL、配置项、错误码（D3/D4）；
- [x] 领域划分与依赖规则评审通过（D1 已确认）；
- [x] 每条 ADR 有对应设计（§6 映射）；
- [x] 风险与未决项显式记录（§9/§10）；
- [ ] boss 最终确认 D7（本篇）。

## 12. 评审方式

- D1–D6 已逐份确认；本篇为汇总；
- 建议：boss 浏览本篇 + 需要时回看对应 D 文档；确认 §10 的四项输入后，Stage 3 结束，进入 Stage 4（M0 起步）。


## D8 增量：异地部署评审入口（2026-12-14）

- 需求：[Stage1 25](../../stage1/25-distributed-execution.md)
- 决策：[ADR-0011](../stage2/decisions/ADR-0011-hub-node-execution.md)
- 技术设计：[D8](D8-hub-node-execution.md)
- Stage4 实施：[M6](../stage4/M6-distributed-execution.md)
- 测试：[D6 D8 增量](D6-testing-ci-frontend.md) / [M6 flow 验收](../stage4/M6-distributed-execution.md)
- 结论：Hub 控制面 + ag-node 执行面；所有 agent 只经 Hub 协作；不做 repo/workspace 管理；不做旧版兼容；agent 进程可 idle 休眠但 runtime session 持久。

## 13. D8 分布式执行设计评审（2026-12-15）

### 13.1 结论

- 设计目标：Hub 纯控制面；Node 执行面；WSS 出站；agent 长期身份 + runtime 原生 session；不做 run 调度；不管理代码/仓库；不做旧数据兼容。
- Stage2 证据：S4（WSS/远程 Node/重连）通过；S5（Claude/Codex 真机跨进程 resume）通过；Pi 安装/会话持久化，模型受余额阻塞；DSH 控制面 session id 通过。
- 设计文档：[D8-hub-node-execution.md](D8-hub-node-execution.md)（v1.1）。
- 需求：[Stage1 25](../stage1/25-distributed-execution.md)。

### 13.2 设计 vs 当前代码

| 设计项 | 当前 as-built | 结论 |
|---|---|---|
| Node 注册/join token/node token | ✅ Node API + `ag node join` | 完成 |
| Node 管理 UI / Setup 自动本机 Node | ✅ | 完成 |
| WSS hello/welcome/heartbeat/Broker 连接 | ✅ | 完成 |
| Hub→Node 命令/ack 通道 | ✅ 骨架 | 设计通过，执行器待 M6.3 |
| agent 在 Node 执行 | ⬜ 仍在 Hub runtime.Manager | M6.3 |
| agent placement/node_id 必填 | ⬜ schema nullable，API 未接 | M6.3 |
| idle 休眠/session resume | ⬜ 未接入执行器 | M6.4 |
| delivery seq/checkpoint/replay | ⬜ | M6.5 |
| 安全/TLS/远程验收 | ⬜ 仅测试通道 | M6.6/M6.7 |

### 13.3 Stage4 进入条件

- D8 设计经 boss 确认；
- 协议帧/错误码冻结（`internal/nodewire` + D3）；
- M6.3 前补 commandId/deliveryId 幂等和版本协商；
- 保持“Hub 不直接执行 agent”为目标，不在 M6.3 继续加 Hub runtime 特例。

### 13.4 出口 checklist

- [x] D8 设计覆盖目标/边界/进程/协议/数据/API/安全/恢复/测试；
- [x] Stage2 S4/S5 证据落档；
- [x] D1–D6 D8 增量已记录；
- [x] Stage4 M6 映射已建立；
- [ ] boss 确认 D8 后 Stage3 重新关闭。
