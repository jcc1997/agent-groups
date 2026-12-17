# D7 汇总评审材料


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录。


- 版本：v1.1（CR-003 增量评审材料，2026-12-15；D8 增量同版）
- 日期：2026-12-15
- 用途：把 D1–D8 收敛成一页式评审材料——文档地图、系统组成、领域图、关键流程、决议快照、Stage 4 施工映射、风险与待确认项
- 状态：**已验收并关闭（2026-12-16）**：2026-12-15 曾因 CR-003 重新打开；D1–D8 的 CR-003 增量经 boss 验收通过；Stage 3 关闭；M7 实施归 Stage 4（M6 后，纳入 Stage 4 重构）

## 1. 文档地图

| 文档 | 内容 | 状态 |
|---|---|---|
| `docs/stage2/decisions/ADR-0001~0013` | 语言/形态、4 runtime、传输、存储、观测、桌面端、安装、权限、成本、数据目录、Hub–Node、**SECRETARY/site/会议/知识目录**、**卡片即消息** | ADR-0001–0011 已定；**ADR-0012 已定并通过验收（CR-003）**；**ADR-0013 已定（CR-004；后端清理已随 Stage 4 重构实现）** |
| `docs/stage3/D1-architecture-overview.md` | 仓库布局、9 个领域 + 关系图、依赖规则、进程模型、数据流、**CR-003 角色/site/会议/知识** | 已确认；**CR-003 增量已通过验收（2026-12-16）** |
| `docs/stage3/D2-runtime-adapters.md` | RuntimePort、adapter 契约、manager、DSH/Codex/Claude/Pi、**secretary 普通 agent** | 已确认；**CR-003 增量已通过验收（2026-12-16）** |
| `docs/stage3/D3-tools-api-contracts.md` | 共享 MCP、工具面、消息卡、boss HTTP/SSE、错误码、配置、**§13 M7 契约（site/meeting/secretary/knowledge）** | 已通过（12-08）；**CR-003 增量已通过验收（2026-12-16）；M7 主体已实现（生产工具 65）** |
| `docs/stage3/D4-storage-autogit.md` | 数据目录、SQLite、迁移、自动 git、config.toml、**§9 M7 schema** | 已通过（12-08）；**CR-003 增量已通过验收（2026-12-16）；schema v7 已实现（26 普通表 + kb_fts）；M6.5 起 schema v8（`LatestVersion=8`；+`deliveries.seq` / `UNIQUE(agent_id, seq)`）** |
| `docs/stage3/D5-observability-security-packaging.md` | 排障优先的 trace/日志/turn 记录、安全必选项、打包升级、**§14 secretary 审计/安全** | 已通过（12-09）；**CR-003 增量已通过验收（2026-12-16）** |
| `docs/stage3/D6-testing-ci-frontend.md` | 单元 + E2E、CI 两段门禁、前端工程与里程碑、**§15 M7 测试计划** | 已通过（12-09）；**CR-003 增量已通过验收（2026-12-16）；E2E 29/29 passed（23 spec / 29 tests，旧 21 条重写/扩展 + M7 用例）** |
| `docs/stage3/D8-hub-node-execution.md` | Hub–Node 分布式执行（WSS/Broker/placement/sleep/replay/安全） | 设计完成并通过验收（2026-12-16；S4/S5 已通过）；**CR-003 高层 note** |
| `docs/stage4/M7-secretary.md` | CR-003 实施里程碑：schema/site/secretary/onboarding/boss room/meetings/knowledge/audit/UI/tests | 设计已验收（2026-12-16）；**主体已落、E2E 29/29 通过（2026-12-16 Stage 4 重构）；已随 Stage 4 验收通过（2026-12-17）** |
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
- **CR-003 增量**：SECRETARY 是 Node 上的普通 runtime agent（无新进程/服务）；`site`/`currentRoomId` 是 Hub 控制面状态（`agent_sites`，含 boss）；delivery 只按 site 实时投递，其他 room 为 backlog；boss room（boss+secretary）、leader room（boss+leader+secretary）、office（leader+niuma）、meeting（多 leader）、acceptance（既有）五类 room；会议全局化；知识记忆为文件目录（`knowledge/agents`、`knowledge/boss`、项目知识），无 `boss_memories` DB 表。

## 3. 领域划分与关系

9 个业务领域：**work**（项目/需求/任务）、**rooms**（房间/消息）、**delivery**（订阅/投递/通知）、**todos**（待办/会议/验收）、**agents**、**nodes**（执行节点/token/能力/状态）、**knowledge**、**whiteboard**、**system**；`platform` 为共享底座。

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

  ROOMS -->|"消息投递（MessagePosted）"| DELIV
  ROOMS -->|"卡片消息：审批 / 知会 / 验收"| TODOS
  TODOS -->|"验收结果：关闭需求"| WORK
  TODOS -->|"验收 / 待办：启停 niuma"| AGENTS
  TODOS -->|"验收：写知识"| KB
  TODOS -->|"通知入队"| DELIV
  DELIV -->|"投递消息 / 唤醒"| AGENTS
  AGENTS -->|"读写知识库 / 记忆"| KB
  AGENTS -->|"放置：node_id"| NODES
  NODES -->|"能力 / 在线状态"| AGENTS
  NODES -->|"离线：投递排队"| DELIV
  WORK -->|"需求：白板"| WB
  WORK -->|"需求：验收 / 会议房间"| ROOMS
  WORK -->|"项目：知识库"| KB
  KB -->|"文件写入：自动 git"| SYS
  WB -->|"文件写入：自动 git"| SYS
  SYS -->|"设置 / 权限默认值"| AGENTS
```

规则：领域之间零代码依赖；跨领域由 app 编排（强一致）或领域事件（EventBus，最终一致）；只存对方 id，不 join、不 import。详见 D1 §3。

**CR-003 领域关系增量**：`agents` 增加全局 `secretary` 角色（`agents` 域）；`rooms` 持有 `agent_sites`/五类 room/成员；`delivery` 消费 site 作为实时投递边界（membership 决定读写）；`todos` 的 meeting 走 request→confirm→close、`preMeetingSiteId` 进出场（app 编排 room/site）；`knowledge` 改自由文档目录（无 `boss_memories`）；`agents` 的 secretary 写操作经 app 编排写 `audit_log`（delegatedBy）。领域数量仍为 9，不新增 secretary/site 领域。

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
  H->>W: 关闭需求 + 停 niuma + 写验收知识（一个应用事务/编排）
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

### 4.6 CR-003：site 与投递边界

```mermaid
flowchart LR
  OPEN["打开 room / 查看页面 / Cmd+K"] -->|不切 site| SITE["agent_sites.currentRoomId"]
  SEND["room_say / boss 发消息"] -->|发送者 site=该 room（secretary 除外）| SITE
  RECALL["强制召回（boss leader room 任意消息；boss/secretary mention）"] -->|目标 site=room| SITE
  MEET["会议 confirm / close"] -->|全员进出场；记录/回退 preMeetingSiteId| SITE
  ENTER["显式 room_enter"] -->|仅成员；secretary 无效| SITE
  SITE -->|只有 site room 的消息实时投递| DELIV["delivery"]
  MEMBER["membership"] -->|决定 room_read / room_say / backlog| ROOMS["rooms"]
  SITE -.->|secretary 恒等于 boss| BOSS["boss site"]
```

### 4.7 CR-003：会议 request → confirm → close

```mermaid
sequenceDiagram
  participant L as leader
  participant H as hub
  participant B as boss 浏览器
  participant S as secretary
  L->>H: meeting_request（leader room 卡片 + 待办；不建 room、不改 site）
  B->>H: confirm（或 secretary meeting_confirm）
  H-->>B: {roomId} → 前端自动跳 /rooms/meeting/{id}
  H->>H: 建 meeting room + participants + preMeetingSiteId；全员 site=meeting
  B->>H: meeting_close（或 secretary meeting_close）
  H->>H: 仅仍在 meeting 的成员回 preMeetingSiteId；已召回者保留 site；room 只读
```

### 4.8 CR-003：自由文档知识目录

- `knowledge/agents/<agentId>/`（owner rw；boss r；secretary 仅自己）→ `knowledge/boss/`（secretary w；boss+leader r；secretary 为编辑可读）→ `projects/<projectId>/knowledge/`（项目权限；secretary boss 级）→ 需求白板目标 `projects/<projectId>/requirements/<reqId>/board/<pageId>.md`（markdown 页）。
- 无 `knowledge/secretary/`；无 `boss_memories`/open_items/leader_briefs 表；无 curator；`knowledge_*` 工具替代 `memory_capture`/`boss_memory_*`；对话上下文归 runtime session。

## 5. 决议快照

| 决策 | 结论 |
|---|---|
| 语言/形态（ADR-0001/0006/0007） | Go 单二进制；浏览器 UI；不做桌面壳；安装脚本；无自动更新 |
| runtime（ADR-0002/0003/0011） | DSH / Codex / Claude Code / Pi 4 种；统一 driver 帧契约（followup/steer/resume/cancel 硬要求）；**目标为 hub + ag-node + agent**：runtime manager 在 Node，Hub 经 WSS Broker 下发；当前 M6.1/M6.2 仍在 Hub |
| 工具面（D3） | 容器/镜像工具族已移出 v1（stage-extra）；无 artifact/repo/bash 工具；大输出落 agent cwd 下 tmp 目录，agent 用原生工具读 |
| 消息与卡片（D3） | `room_say` 支持批量 + 线程；审批/知会/验收都是消息卡；裁决 = boss 的 `decision` 消息；无 approvalId/状态机 |
| 通知（D3） | agent inbox（`notice_list/read`）保留；不占房间 seq/水位，delivery 合并推送 |
| 存储（ADR-0004/D4） | as-built：SQLite 27 张普通表 + FTS5；**CR-003 target**：`agent_sites`、五类 room、`meetings`+`meeting_participants`、删 `boss_memories`、无新 memory/open-item 表（表数不冻结，M7 回写）；`config.toml` 配置真源；知识/白板真源 markdown；自动 git 只版本化文件型数据 |
| 观测（ADR-0005/D5） | 排障优先：trace + 结构化日志 + turn 记录 + 5 个计数；不做性能采集/指标平台 |
| 安全（ADR-0008/D5） | token-only；默认 127.0.0.1；Origin/Host 校验；SSE 走 fetch+Header |
| 测试（D6） | 只有单元测试（PR）+ E2E（main；2026-12-16 为 23 spec / 29 tests，29/29 passed）→ 分布式 flow（D8；**F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude PASS**）；无集成/契约测试概念；前端无单测；真机 smoke 里程碑手工；nightly/release 延后；**M7 增量（onboarding 8 步、site、meeting、secretary、knowledge）已实现并通过 E2E；M6+M7 已随 Stage 4 验收通过（2026-12-17）** |
| 成本（ADR-0009） | v1 不做成本能力 |
| **SECRETARY（ADR-0012/CR-003）** | 全局唯一 `role=secretary` 一等 agent（普通 runtime agent，无新服务）；纳入 v1；onboarding 06 必选；Settings → Secretary；不可删除、可启停/重置；能力 ≈ boss、无额外硬闸门；身份/审计独立 |
| **site（ADR-0012）** | `site=currentRoomId`，每个角色（含 boss）恒有一个；只决定实时投递；membership 决定读写；打开/查看/Cmd+K 不切；发消息/强制召回/会议出入场/`room_enter` 才切；secretary 恒随 boss；无 away |
| **room / meeting（ADR-0012）** | room kinds `boss|leader|office|meeting|acceptance`；leader room 三人，boss room 二人；多 leader 全局会议 request→confirm→close；leader 只能 request；仅 boss/secretary close；`preMeetingSiteId` 回位；纪要非闸门、无 summarizer |
| **知识/记忆（ADR-0012）** | 自由目录 + markdown：`knowledge/agents/<id>/`、`knowledge/boss/`、项目知识；无 `knowledge/secretary/`、无 `boss_memories`/open_items/leader_briefs 表、无 curator；`memory_capture`/`boss_memory_*` 移除；白板目标归项目下 |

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
| 0012 SECRETARY/site/会议/知识目录（CR-003） | D1 §CR-003、D2 §15、D3 §13、D4 §9、D5 §14、D6 §15、D8 §17 | **M7**：data/site/secretary/onboarding/boss room/meetings/knowledge/audit/UI/tests |
| D3 工具面 | D3 §2 | WS3 协作核心 + WS4 业务工具 |
| D6 测试 | D6 §5 | WS7 E2E 与门禁 |

## 7. Stage 4 施工计划（概要）

### 7.1 工作流

| 工作流 | 内容 | 依赖 |
|---|---|---|
| **WS1 工程底座** | Go 工程骨架、SQLite 迁移、config.toml、认证、HTTP/SSE、MCP endpoint 骨架、ToolExecutor 骨架 | — |
| **WS2 runtime** | DSH 插件控制面 + hub 直连 → Codex → Claude → Pi；adapter manager、崩溃恢复 | WS1 |
| **WS3 协作核心** | rooms/messages/delivery（窗口、闸门、epoch）、卡片（审批/知会/裁决）、notices | WS1 |
| **WS4 业务工具** | work/tasks、acceptance、knowledge（FTS）、whiteboard、权限 | WS3 |
| **WS5 前端** | M1 引导/设置 → M2 直聊+卡片 → M3 验收 → M4 项目/知识库/白板 → M5 会议 | WS1/WS3 |
| **WS6 运维** | autogit、obs（trace/日志/turn 记录）、打包/安装脚本 | WS1 |
| **WS7 质量** | 单元测试、E2E（Playwright）、PR/main 门禁 | 全程 |
| **WS8 Hub–Node** | Node registry/WSS/Broker、placement、sleep/resume、delivery replay | WS2/WS3 |
| **WS9 SECRETARY（CR-003）** | 数据/schema v7、site/currentRoom 投递、secretary 角色/Settings/生命周期、onboarding 8 步、boss room+秘书 tab、全局多 leader 会议、召回语义、memory 自由目录、审计、UI、测试 | M6 完成；WS3/WS4/WS5/WS8 |

### 7.2 里程碑与出口

| 里程碑 | 内容 | 出口 |
|---|---|---|
| M0 | 工程底座跑起来（hub 启动、/health、/meta、迁移、token、MCP endpoint 空工具集） | PR 绿 |
| M1 | 引导/设置 + DSH 路径首条真实回合（创建 leader → 直聊收发） | 真机 DSH 手工验证 + PR 绿 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox | E2E E1–E4 绿 |
| M3 | 验收闭环（验收房间、通过/打回、需求关闭、停 niuma、写验收知识） | E2E E5 绿 |
| M4 | 项目/需求/任务/知识库/白板；Codex/Claude/Pi adapter 完成 | E2E E6–E9 绿 + 4 runtime 手工 smoke |
| M5 | 会议 + 细节收尾 | E2E E10 绿 + boss 手工走查全部闭环 = ready to use |
| M6 | Hub–Node 分布式执行（Node 管理/WSS/Broker/placement/sleep/replay） | M6 flow 验收 + Stage5 前置 |
| M7 | **SECRETARY（CR-003）**：site、boss room/秘书 tab、全局多 leader 会议、onboarding 8 步、Settings、自由知识目录、审计、UI/E2E | M6 完成 + M7 验收清单（[M7](../stage4/M7-secretary.md)）+ `make check`/E2E；**M7 前 Stage 4 不关闭** |

## 8. 质量门禁摘要

| 阶段 | 要求 |
|---|---|
| 本地 | 改动模块单元测试 + `gofmt`/`go vet` + 前端 `typecheck` |
| PR | 单元测试全量 + lint + `go build`（含 embed）+ 前端 `typecheck`/`build`；<10 分钟、无外部凭据 |
| main | E2E 全绿 = ready to use（2026-12-16 实测 29/29 passed，旧 21 条按新 IA 重写/扩展 + M7 用例）；红当天修 |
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
| 9 | site 过滤与 M6.5 delivery seq/ack/replay 交叉 | 丢/重投、旧 site pending 误投 | M6 先完成；M7 单测覆盖 site×delivery/backlog；旧 site 不误投 |
| 10 | 会议 preMeetingSite 回退（已召回/验收房关闭/多会议重叠） | site 指向已关闭 room | close 只回仍在 meeting 的成员；pre 已关闭回 home；事务内处理+测试 |
| 11 | secretary 跟随 boss / 会议全员入场事务一致性 | 出现 site 不一致 | 同一 app 事务写 agent_sites；不变式测试；`site.changed` |
| 12 | 秘书 prompt-only 规则（越权删除/改配置/裁决） | 高风险误操作 | 按 CR 不设硬闸门；固定 workflow / secretary persona（原 `secretary-duty`，M9 已退役）+ 审计 actor/delegatedBy/source + 原指令引用；接受 residual risk |
| 13 | 自由文档无索引/无 curator | 搜索慢、文档无人整理 | 文件遍历；skill 约定；M7 压测；项目知识保留 FTS |
| 14 | 迁移 v7 / `.gitignore` 误忽略 `knowledge/agents` | 旧数据丢、知识文档不进 git | 迁移测试；anchored `/agents/`；drop `boss_memories`；白板迁移；无 secretary 实例一次性创建回填 |
| 15 | 验收流程与 site 交互回归 | 既有 E5 退化 | acceptance 仍为合法 site（boss/leader/secretary；niuma 不可）；关闭/回退原流程；D6 M7-E10 |

## 10. boss 确认 / 输入（2026-12-16 已确认）

> 2026-12-16：以下输入已随 Stage 2–3 验收确认（无待拍板项；M7 实施细节归 Stage 4，与 CR-004 一并重构）。

1. **Stage 4 真机资源**：4 种 runtime 安装 + 各自最便宜模型的 key/可用性（DSH/Codex/Claude/Pi），M1/M4 手工 smoke 需要；
3. **ready to use 的验收方式**：E2E 绿后由 boss 手工走查 M2–M5 的核心闭环，确认即进入 Stage 5；
4. **发布前事项**（签名账号、分发渠道、升级演练、nightly）确认延后到 Stage 5，不阻塞 Stage 4。
5. **CR-003 增量评审**：已确认 ADR-0012 与 D1/D2/D3 §13/D4 §9/D5 §14/D6 §15/D8 §17 的 M7 target（重点：`agent_sites`、room kinds、meeting participants、drop `boss_memories`、site/投递/召回语义、acceptance 保留）；M7 按此实施。

## 11. Stage 3 出口 checklist

- [x] 关键契约可直接进入 Stage 4 施工：HTTP API、adapter 协议、MCP 工具 schema、DDL、配置项、错误码（D3/D4）；
- [x] 领域划分与依赖规则评审通过（D1 已确认）；
- [x] 每条 ADR 有对应设计（§6 映射）；
- [x] 风险与未决项显式记录（§9/§10）；
- [x] **CR-003 增量评审**：ADR-0012 与 D1–D8 增量经 boss 确认（2026-12-16 验收通过；此前确认记录是 CR-003 之前版本）；
- [x] boss 最终确认 D7（本篇，含 CR-003 增量；2026-12-16）。

## 12. 评审方式

- D1–D6 已逐份确认；本篇为汇总；
- 建议：boss 浏览本篇 + 需要时回看对应 D 文档；确认 §10 的四项输入后，Stage 3 结束，进入 Stage 4（M0 起步）。
- **2026-12-16**：boss 验收通过（CR-003 增量无异议），Stage 3 关闭；评审入口见 §14；M7 实施归 Stage 4。


## D8 增量：异地部署评审入口（2026-12-14）

- 需求：[Stage1 25](../stage1/25-distributed-execution.md)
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
| Hub→Node 命令/ack 通道 | ✅ Node Executor + broker；`test/distributed` F1–F11 本地/远程 ALL PASS | 完成（M6.3） |
| agent 在 Node 执行 | ✅ Hub 不创建 `runtime.Manager`；Node `Executor` 执行 | 完成（M6.3） |
| agent placement/node_id 必填 | ✅ placement API + UI 节点选择器；schema 仍 nullable（旧行首启固化） | 完成（M6.3；边界：nullable 保留） |
| idle 休眠/session resume | ✅ M6.4：idle sleep/wake、`processState/sessionState`、同 session 唤醒；F5 + F12 | 完成 |
| delivery seq/checkpoint/replay | ✅ M6.5：schema v8 `deliveries.seq` + Node `lastAppliedSeq`；离线 pending/replay/ack 丢失/Hub 重启；F6–F8 | 完成 |
| 安全/TLS/远程验收 | ✅ M6.6/M6.7：reconcile/ownership fence/revoke（F9–F11）；TLS 反代/守护进程为 [distributed-node.md](../guide/distributed-node.md) 示例（真实证书/安装器/token 轮换留 Stage 5）；远程 Linux F1–F11 ALL PASS 49.7s；F12 Claude PASS | 完成（边界见 M6；已随 Stage 4 验收通过，2026-12-17） |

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
- [x] boss 确认 D8 后 Stage 3 重新关闭（2026-12-16）。

## 14. CR-003 评审入口（2026-12-15，Stage 3 重新打开；2026-12-16 已验收关闭）

### 14.1 结论与范围

- **范围**：CR-003（SECRETARY，纳入 v1；A–G 已关闭）重新打开 Stage 2–4；v1 收口顺序 `M6 分布式 → M7 SECRETARY → Stage 5`；Stage 4 在 M7 前不关闭。详见 [CR-003](../changes/CR-003-secretary-role.md)。
- **架构决策**：[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)（已定）：全局唯一 `role=secretary` 一等 agent；`site=currentRoomId` 为 presence + 实时投递边界；room kinds `boss|leader|office|meeting|acceptance`；membership vs delivery；多 leader 全局会议；自由文档知识目录（删除 `boss_memories`）；审计 delegatedBy。
- **设计落点**：[D1](D1-architecture-overview.md)（领域/关系/流程/CR-003 增量）、[D2 §15](D2-runtime-adapters.md)（secretary 普通 agent）、[D3 §13](D3-tools-api-contracts.md)（工具/API/权限/知识目录）、[D4 §9](D4-storage-autogit.md)（target schema/迁移）、[D5 §14](D5-observability-security-packaging.md)（审计/安全）、[D6 §15](D6-testing-ci-frontend.md)（测试计划/E2E）、[D8 §17](D8-hub-node-execution.md)（Node 边界）。
- **实施**：[Stage 4 M7 SECRETARY](../stage4/M7-secretary.md)（设计已验收（2026-12-16）；**2026-12-16 主体已落、E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过，Stage 4 已关闭**；as-built 注记见该文件）。

### 14.2 关键决议一览（reviewer 先看这几条）

1. **SECRETARY** 是一等、全局唯一、普通 runtime agent；onboarding **06 必选**（8 步）、Settings → Secretary、可启停/重启/重置、不可删除；不进 Agents 普通列表；能力 ≈ boss，**不加额外硬闸门**；规则在固定 workflow / secretary persona（原 `secretary-duty`，M9 已退役）；审计/消息身份独立。
2. **site**：每个角色（含 boss）恒有一个 `currentRoomId`；只决定实时投递；membership 决定读写；打开/查看/Cmd+K 不切；发消息/强制召回/会议出入场/显式 `room_enter` 才切；secretary 恒随 boss；无 away。
3. **room kinds**：boss（boss+secretary，持久）；leader（boss+leader+secretary，替代 direct）；office（leader+niuma，替代 work）；meeting（participants，多 leader）；acceptance（保留：boss+leader+secretary，niuma 不可；关闭/回退原流程）。
4. **会议**：leader 只能 `meeting_request`（leader room 卡片 + 待办）；boss/secretary confirm/create 建 room；全员入场 + `preMeetingSiteId`；boss UI 自动跳转；只有 boss/secretary close；close 只回仍在 meeting 的成员；已召回保留 site；closed 历史可读；全局会议列表/导航；leader 房间无会议 tab；纪要 workflow、非 close 闸门、无一次性总结 LLM。
5. **记忆**：自由目录 + markdown；`knowledge/agents/<agentId>/`（owner rw；boss r；secretary 自己）、`knowledge/boss/`（secretary w；boss+leader+secretary r）、项目知识/白板（目标归项目下、markdown 页）；无 `knowledge/secretary/`；**drop `boss_memories`**；无 open_items/leader_briefs/记忆表；无 curator；无 `memory_capture`/`boss_memory_*`；对话上下文归 runtime session。
6. **审计/安全**：secretary 自己的 token；消息 authorKind=secretary；`actor=secretary`、`delegatedBy=boss`、来源 room/message；高风险保留 boss 原指令；不新增权限硬闸门/审批弹窗；`decision` 对 secretary 开放；无新进程/打包变化。

### 14.3 评审 checklist（CR-003；2026-12-16 boss 确认无异议）

- [x] ADR-0012 的 site 定义与切换触发集（含 secretary 恒随 boss、无 away）是否接受；
- [x] room kinds/成员边界（boss/leader/office/meeting/acceptance；niuma 不可 acceptance；office 对 boss 隔离）是否接受；
- [x] 全局会议的 request→confirm→auto-jump→关闭回位→历史；leader 不得开/关；@ 仅 boss/secretary；无嵌套会议——是否接受；
- [x] `agent_sites`（而不是 `agents.current_room_id`）与 `meetings`+`meeting_participants` 的目标 schema、迁移 v7（无旧结构兼容、一次性创建秘书回填、drop `boss_memories`、白板归项目下）是否接受；
- [x] secretary 能力≈boss、无额外硬闸门、规则在 prompt/skill、审计兜底——是否接受其 residual risk；
- [x] 知识目录权限矩阵（`knowledge/boss` 对 leader 可读；`knowledge/agents` 隔离；secretary 只用自己目录）是否接受；
- [x] D6 §15 的 M7 测试/E2E 计划是否覆盖验收大纲；E2E 数量为计划、未运行；
- [x] M6 完成后再开始 M7；M7 完成后 Stage4 才关闭，Stage5 才启动——是否确认。

### 14.4 当前状态 / 不要误解

- **设计已通过验收（2026-12-16）**：D1–D8 的 CR-003 增量已落文档并经 boss 确认无异议；Stage 2–3 已关闭；M7 主体已随 2026-12-16 Stage 4 重构落地、E2E 29/29 通过（与 CR-004 一并重构）；**2026-12-17 随 Stage 4 验收通过，Stage 4 已关闭，Stage 5 进行中**。
- **实现状态（2026-12-16）**：`agent_sites`、五类 room kind、meeting request/confirm/close、secretary、`knowledge_*` 目录、`boss_memories` 删除、schema v7（M6.5 起 v8）已实现主体；E2E 29/29 passed、`test/distributed` **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**、**F12 真实 Claude Code PASS**（仅 Claude）、`make check`/Go tests 绿；**M6+M7 已随 Stage 4 于 2026-12-17 验收通过；Stage 4 已关闭，Stage 5 进行中**（含 2026-12-17 跨机 C1–C5 补验 ALL PASS）。
- **不重开**：ADR-0001–0011、M6 分布式范围不变；CR-002 容器移出 v1 仍有效；Stage 4 的 M6 仍是分布式执行（不混入 M7）。
- **E2E**：D6 §15 的 M7 用例与旧 21 条重写已完成并验证：**29/29 passed（23 spec / 29 tests，单 runner，2026-12-16）**；`test/distributed` **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude Code PASS**（仅 Claude）；M6+M7 已随 Stage 4 于 2026-12-17 验收通过，Stage 4 已关闭，Stage 5 进行中（见 [M6](../stage4/M6-distributed-execution.md) / [ROADMAP](../../ROADMAP.md)）。
