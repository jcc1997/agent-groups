# D1 工程架构总览

- 版本：v0.5（已确认；含 2026-12-07/08/09 boss review 修订）
- 日期：2026-12-07
- 输入：ADR-0001–0010（Stage 2，已定）+ Stage 1 对象模型与流程
- 范围：仓库布局、领域划分与关系、模块依赖图与边界规则、进程模型与生命周期、关键数据流、版本与兼容策略
- 不在本篇：各领域的字段级契约（D2/D3）、DDL（D4）、观测指标明细（D5）、测试方案（D6）
- v0.2 修订：取消 `mcp-server` 子命令（MCP endpoint 内置于 hub）；todos 领域只维护待办状态与卡片投影。
- v0.3 修订（boss review）：取消**通用 job 概念**，但保留 **sync / async 工具**（async = `image_build`、`container_exec`，返回领域句柄，状态用 `image_list` / `container_logs` 查）；容器/镜像能力保留；repo 类工具（tree/log/read/search/diff/merge）**全部移出 v1**（原生 git 覆盖，boss 不看 diff）。
- v0.4 修订（boss review）：恢复 agent inbox（`notices`）——平台→agent 跨房间通知通道，不占房间 seq/水位，delivery 合并推送；`notice_to_boss` 仍合并为 `room_say` 知会卡。补充 §3.4 领域关系图（只列领域清单 + 直接关系）。
- v0.5 修订（boss 2026-12-09）：进程统一为 **hub 进程 + agent 进程** 两类；取消 adapter 子进程与 `agent-groups adapter` 子命令（协议 driver 在 hub 内，见 D2 v0.3 §1.1.1）。
- **v0.6 修订（2026-12-14，D8）**：新增 **Node 进程（ag-node）**；Hub 只做控制面，runtime manager/进程在 Node。进程统一为 **hub + node + agent**。D8 为本篇的增量设计；未实现前以 D8 为目标态。

## 1. 设计原则

1. **单一 Go 二进制**：`agent-groups` 一个可执行文件，入口是 `hub`（默认，另有 `version` 等辅助命令）；MCP 工具面是 hub 内置的 HTTP endpoint，没有独立 MCP 进程（对应 ADR-0001/0007）。
2. **端口与适配器（Hexagonal）**：领域层只依赖端口（repository / runtime / event / tool），不依赖 SQLite、HTTP、MCP、具体 runtime。
3. **参照 DDD 按业务领域分包**：领域边界清晰；不按技术目录堆代码。
4. **领域之间不直接依赖**：通过应用层编排 + 领域事件协作；禁止跨领域直接读表/改数据。
5. **本地优先**：SQLite、本地文件、本地 OTel、本地 git；无云依赖、无遥测上传（ADR-0004/0005/0010）。
6. **单实例 + 可恢复**：数据目录锁保证单实例；hub/adapter 崩溃后可恢复（ADR-0001 设计目标）。

## 2. 仓库布局（当前仓库根目录）

```text
agent-group/                    # 当前仓库根目录（不另起仓库、不建 app/）
├─ cmd/agent-groups/
│  └─ main.go                  # 入口：hub（默认）/ adapter / version
├─ internal/
│  ├─ app/                     # 应用层：用例编排、跨领域协作、依赖装配
│  ├─ domain/                  # 9 个业务领域（见第 3 节）
│  │  ├─ work/ rooms/ delivery/ todos/ agents/
│  │  ├─ workspace/ knowledge/ whiteboard/ system/
│  │  └─ shared/               # 跨领域的领域事件 DTO / 共享类型（最小共享内核）
│  ├─ platform/                # 共享底座：store / bus / config / obs / security / id / clock
│  ├─ infra/                   # 端口实现：sqlite、http、mcp、autogit、files、runtime adapters
│  ├─ hub/                     # HTTP/SSE 入站、token 鉴权、进程生命周期
│  └─ runtime/                 # RuntimePort、adapter manager、4 个 runtime adapter
├─ plugins/dsh/                # DSH Host 插件（Node/JS；控制面：投递/steer/事件/session）
├─ web/                        # 前端构建产物（go:embed；Stage 4 实现真实 UI）
├─ scripts/                    # 构建/安装/矩阵 smoke（Stage 4 实现）
├─ test/                       # 契约测试、集成测试
├─ docs/                       # stage1/2/3 文档；docs/stage2/spike/ 为 Stage 2 spike 代码与证据
├─ mvp/                        # 冻结的 MVP（只读参考，不进产品）
```

约定：
- 现有 `docs/`、`mvp/`、`spike/` 保持原位，不迁移；新代码目录在根目录并列新增；
- `web/` 的产品前端在 Stage 4 实现；本阶段只定义构建与嵌入方式；
- `spike/` 不参与 `go build`，只在文档中引用。

## 3. 领域划分与直接关系

### 3.1 领域清单

| 领域 | 职责 |
|---|---|
| **work** | 项目 / 需求 / 任务 |
| **rooms** | 房间 / 成员 / 消息 / 线程 / 游标 |
| **delivery** | 订阅 / 投递窗口 / 通知（agent inbox） |
| **todos** | 待办 / 会议 / 验收 |
| **agents** | agent 生命周期 / 配置 / 提示词 / skills |
| **workspace** | 项目仓库 / worktree / 容器与镜像 |
| **knowledge** | 知识库 / 记忆 / 上下文注入 |
| **whiteboard** | 需求级白板 |
| **system** | 设置 / token / runtime 检测 / 版本 / 自动 git 状态 |

> `platform` 是共享底座（store / bus / config / obs / security / id / clock），不是业务领域，被所有领域使用。

### 3.2 各领域边界（要点）

**work**：管项目、需求、任务。需求只有一条验收口径；需求关闭的唯一途径是验收通过；一个任务最多一个 owner；需求归属唯一 leader。

**rooms**：管房间、成员、消息、线程、游标。同一时间线 seq 单调；关闭的房间只读；每个 leader 一个常驻直聊；发言前必须已追平（闸门）。

**delivery**：管订阅、投递窗口、通知队列。一个 agent 同一时刻只有一个活跃投递时间线；未追平不投递；notice 不占房间 seq/水位、不算未读，pending 通知合并成一条系统推送（会议中攒着，空闲/离开会议时 flush）。

**todos**：管待办、会议、验收。每个 leader 同时最多一条待办；验收通过/打回必须带结论；审批卡是 rooms 的消息，本领域只维护待办状态。

**agents**：管 agent 生命周期、配置、提示词、skills、通用 skill 仓库（2026-12-12 已实现：DB v4 + `internal/app/skills.go`；仓库归本域）。niuma 归属唯一 leader；配置继承顺序 niuma > leader > 平台默认；提示词 4 层（平台介绍 → leader/niuma 通用职责 → 专属 prompt → skills）+ 固定硬规则；roleTemplate 已从提示词/UI 删除（2026-12-14）。**skills 例外：leader 与 niuma 无继承关系，各自独立配置；leader 的已选 skills 由人配置，niuma 由 leader 创建/修改**；生命周期按状态机迁移。

**workspace**：管项目仓库、worktree、容器与镜像。一个 agent 一个 worktree；容器端口不冲突；repo 类操作不暴露工具（agent 用原生 git）；容器/镜像 9 个工具，`image_build` / `container_exec` 是 async。

**knowledge**：管知识库、记忆、上下文注入。boss 记忆有 supersede/evidence；文件写入触发自动 git；注入有 token 预算（curator 负责记忆整理）。

**whiteboard**：管需求级白板。块 id 稳定；序列化唯一写入口；跨页引用失效要提示；需求关闭后只读。

**system**：管设置、token、runtime 检测、版本、自动 git 状态。token 单点有效；升级/迁移前必须先自动 commit；runtime 检测结果供 agent 启动使用。

### 3.3 领域协作规则

1. **领域之间零代码依赖**：`domain/<A>` 不允许 import `domain/<B>`。
2. **编排在应用层**：跨领域用例由 `internal/app` 组合多个领域的应用服务完成（例：验收通过 → todos 裁决 + work 关闭需求 + agents 停 niuma + knowledge 写记忆，一个应用事务/编排）。
3. **事件解耦**：非关键的跨领域副作用走领域事件（如 `MessagePosted` → delivery 入队、auto-git 触发）。事件 DTO 放 `internal/domain/shared/events`（最小共享内核）。
4. **禁止**：跨领域直接访问仓储、直接 SQL join、直接改对方数据。
5. **一致性边界**：强一致（同步编排）用于验收→需求关闭、待办状态等业务不变量；最终一致（事件）用于投递、自动 git、通知类副作用。
6. **查询**：跨领域展示由 app 层组装 query 结果，或由消费方维护只读投影（如 delivery 的事件投影）。

### 3.4 领域关系图（有哪些领域、直接关系）

```mermaid
graph LR
  WORK["work<br/>项目 / 需求 / 任务"]
  ROOMS["rooms<br/>房间 / 消息 / 线程"]
  TODOS["todos<br/>待办 / 会议 / 验收"]
  DELIV["delivery<br/>订阅 / 投递 / 通知"]
  AGENTS["agents<br/>agent 生命周期 / 配置"]
  WS["workspace<br/>仓库 / worktree / 容器"]
  KB["knowledge<br/>知识库 / 记忆"]
  WB["whiteboard<br/>需求白板"]
  SYS["system<br/>设置 / token / 检测 / 自动 git"]

  ROOMS -->|消息投递（MessagePosted）| DELIV
  ROOMS -->|卡片消息：审批 / 知会 / 验收| TODOS
  TODOS -->|验收结果：关闭需求| WORK
  TODOS -->|验收 / 待办：启停 niuma| AGENTS
  TODOS -->|验收：写记忆| KB
  TODOS -->|通知入队| DELIV
  DELIV -->|投递消息 / 唤醒| AGENTS
  AGENTS -->|读写知识库 / 记忆| KB
  WS -->|worktree 绑定| AGENTS
  WORK -->|需求：白板| WB
  WORK -->|需求：验收 / 会议房间| ROOMS
  WORK -->|项目：仓库 / worktree| WS
  WORK -->|项目：知识库| KB
  KB -->|文件写入：自动 git| SYS
  WB -->|文件写入：自动 git| SYS
  SYS -->|runtime 检测 / 设置| AGENTS
```

> 读法：箭头 = **直接关系**（领域事件或数据引用；跨领域用例由 app 编排，事件经 EventBus）；领域之间没有代码依赖。`platform` 是所有领域共用的底座，不在图里。
> 补充：`agents` 的状态变化（idle / running / stalled）是 delivery 投递的闸门——delivery 订阅该事件决定发还是排队，这条反向关系不单独画箭头。

**领域交互明细（与上图一一对应）**

方式说明：**app 编排** = 应用层同步组合多个领域用例（强一致，一个应用事务）；**领域事件** = 经 EventBus 异步（最终一致）；**数据引用** = 只存对方 id，需要时由 app 查询组装。

| 源领域 → 目标领域 | 交互内容 | 方式 |
|---|---|---|
| rooms → delivery | 新消息（`MessagePosted`）入投递队列；投递完成后推进成员游标 | 领域事件；游标由 rooms 持有 |
| rooms → todos | 卡片消息（`approval_request` / `acceptance` / `decision`）成为待办来源；待办状态随裁决变化 | 领域事件（消息投影） |
| todos → work | 验收通过 → 关闭需求；打回 → 需求返工 | app 编排（强一致） |
| todos → agents | 验收通过 → 停 niuma；打回 → 继续；待办完成后恢复 agent 状态 | app 编排（强一致） |
| todos → knowledge | 验收通过 → 写 boss 记忆 / 项目 profile | app 编排（可异步） |
| todos → delivery | 待办创建/完成 → 给相关 agent 发 notice 提醒 | 领域事件 → notice 入队 |
| delivery → agents | flush 批次 → 投递消息/唤醒（steer / followup）；投递前读 agents 状态做闸门 | app 编排 + 订阅 agents 状态事件 |
| agents → delivery | agent 状态变化（idle / running / stalled）→ 投递闸门（图外补充） | 领域事件 |
| agents → knowledge | `kb_context` 检索注入；`memory_capture` 写记忆；curator 整理记忆 | app 编排 / 文件读写 |
| workspace → agents | worktree 创建与绑定：agent 启动拿到 cwd / 分支（`WorktreeCreated`） | 领域事件 + 启动编排 |
| agents → workspace | agent 创建/归档 → 申请/清理 worktree（图外补充） | app 编排 |
| work → whiteboard | 需求创建 → 建需求白板；需求关闭 → 白板只读 | app 编排 + 数据引用（`requirement_id`） |
| work → rooms | 需求 → 验收房间/会议房间（`room.requirement_id`）；房间关闭回写需求状态 | app 编排 + 数据引用 |
| work → workspace | 项目创建 → 初始化项目仓库；为项目下 agent 建 worktree | app 编排 |
| work → knowledge | 项目 → 知识库目录 / 项目 profile 初始化 | app 编排 |
| knowledge → system | 知识库文件写入 → 自动 git commit | 领域事件（文件写入） |
| whiteboard → system | 白板文件写入 → 自动 git commit | 领域事件（文件写入） |
| system → agents | runtime 检测结果（可用/版本）、设置与权限默认值 → agent 启动使用 | 启动编排读取 |

## 4. 分层与模块依赖

### 4.1 分层

```mermaid
graph TD
  subgraph 外层 Inbound/Outbound
    HTTP[hub HTTP/SSE]
    MCP[MCP HTTP endpoint]
    ADAPTER[runtime adapters]
    WEB[web 静态资源]
  end
  subgraph 应用层
    APP[internal/app]
  end
  subgraph 领域层
    DOMAIN[internal/domain/*]
  end
  subgraph 平台层
    PLATFORM[internal/platform: store/bus/config/obs/security/id/clock]
    INFRA[internal/infra: sqlite/http/mcp/autogit/files]
  end
  HTTP --> APP
  MCP --> APP
  ADAPTER --> APP
  WEB --> HTTP
  APP --> DOMAIN
  APP --> PLATFORM
  DOMAIN --> PLATFORM
  INFRA -.实现端口.-> PLATFORM
  INFRA -.实现端口.-> DOMAIN
```

### 4.2 依赖规则

允许：
- `cmd → hub/app/platform/infra`（仅装配）；
- `hub/http → app`（入站适配）；
- `runtime adapters → app`（事件与工具调用经 app）；
- `app → domain contexts`、`app → platform`；
- `domain → platform`（仅端口/工具类型，不碰实现）；
- `infra → domain/platform`（实现端口）。

禁止：
- `domain → hub/runtime/infra`（不许依赖 HTTP、SQLite、MCP、具体 runtime）；
- `domain/<A> → domain/<B>`；
- `infra → hub`；
- 循环依赖（用 `go list -deps` 在 CI 里检查）。

### 4.3 端口清单（D1 级）

| 端口 | 所属 | 说明 | 实现位置 |
|---|---|---|---|
| `*Repository` | 各领域 | 领域数据持久化 | `internal/infra/sqlite` |
| `RuntimePort` | agents | spawn/resume/send/steer/cancel/events | **Node 侧** `internal/runtime`（D8 后从 Hub 移出） |
| `RuntimeDetector` | agents/system | 检测 4 种 runtime 安装/版本 | **Node 侧**（D8；Hub 通过 Node 能力上报） |
| `EventBus` | platform | 领域事件发布/订阅（进程内 + 持久化 outbox 可选） | `internal/platform/bus` |
| `ToolExecutor` | system/app | 平台工具的统一执行入口（4 runtime 均经 MCP 调用） | `internal/app/tools` |
| `GitCommitter` | system | 自动 git 提交（防抖、ignore、checkpoint） | `internal/infra/autogit` |
| `Tracer/Meter/Logger` | platform | 本地 OTel + 结构化日志 | `internal/platform/obs` |
| `ProcessSupervisor` | runtime | 子进程拉起/回收/孤儿清理 | **Node 侧**（D8） |
| `FileStore` | knowledge/whiteboard | 知识库/白板文件读写 | `internal/infra/files` |

## 5. 进程模型与生命周期

### 5.1 进程树

```mermaid
graph TD
  HUB["agent-groups hub 进程<br/>HTTP/SSE + app + domain + store + obs<br/>runtime manager + 每 agent driver goroutine"]
  DSH["agent 进程：dsh --profile（每 agent 一个）<br/>Host + Node 插件（仅控制面）"]
  RT1["agent 进程：codex app-server"]
  RT2["agent 进程：claude -p --input-format stream-json"]
  RT3["agent 进程：pi --mode rpc"]
  MCP["hub 内置 MCP HTTP endpoint<br/>/mcp（平台工具，按 agent token 鉴权）"]

  HUB -- unix socket JSONL --> DSH
  HUB -- 原生协议（hub 内 driver 直接驱动）--> RT1
  HUB -- 原生协议 --> RT2
  HUB -- 原生协议 --> RT3
  HUB -. 内置 .-> MCP
  DSH -- 配置 MCP URL --> MCP
  RT1 -- MCP URL --> MCP
  RT2 -- MCP URL --> MCP
  RT3 -- MCP URL --> MCP
```

- **DSH 路径**（ADR-0003 定）：hub 直接与 dsh（agent 进程）内的 Node 插件走 unix socket JSONL；没有 adapter 进程。**插件只做控制面**（投递/steer/事件/session），工具面与其它 runtime 一样走平台 MCP。
- **其他 3 种 runtime**：hub 内 driver goroutine（库代码）直接 spawn 并驱动外部 agent 进程（codex app-server / claude / pi），用各自原生协议；manager ↔ driver 走进程内统一帧（D2 §1.2）。
- **MCP 工具面（4 runtime 统一）**：hub 内置 **MCP HTTP endpoint `/mcp`**（streamable HTTP），按每 agent token 鉴权；各 runtime 通过 URL 挂载（Codex `mcp_servers` url / Claude `--transport http` + headers / Pi `--url` + bearer token / DSH profile patch MCP client）。**不再有每 agent 一个 MCP 子进程**。DSH 的 HTTP MCP 支持在 Stage 4 验证；若其版本不支持 HTTP，加一个仅 DSH 用的 stdio→HTTP bridge。
- 同一二进制只有 `hub` 子命令（另有 `version` 等辅助），发布仍是单文件；每个 agent 只有 1 个外部 agent 进程。

### 5.2 生命周期

| 对象 | 状态 | 说明 |
|---|---|---|
| hub | init → serving → shutting down | 启动加数据目录锁；端口/socket 冲突给可操作错误；SIGTERM 优雅退出 |
| agent | created → starting → idle / running / stalled / stopped / error / archived | 由 agents 领域状态机约束 |
| agent 进程（codex/claude/pi） | spawning → ready → busy → exited/crashed | driver 在 hub 内；agent 进程崩溃由 manager 退避重启 + resume；超过阈值标 error |
| DSH Host | spawning → ready → running → stopped/crashed | 启动等 `ready` 握手；插件断开按重连策略 |
| MCP endpoint | — | hub 内置 HTTP；随 hub 生命周期；无独立进程 |

孤儿回收：
- hub 启动时扫描数据目录下 pid/socket 文件，清理已死的 agent 进程（dsh/codex/claude/pi）与残留 socket；
- hub 退出时按"先停 agent 运行时，再关 HTTP/DB"的顺序有序停止；
- 崩溃恢复：hub 重启后从 SQLite 恢复 room/message/cursor/agent session，agent 按 sessionId resume（DSH/Codex/Pi/Claude 各自 resume 语义）。

## 6. 关键数据流

### 6.1 一条 agent 回合（boss 消息 → runtime → 回复）

```mermaid
sequenceDiagram
  participant B as boss 浏览器
  participant H as hub HTTP/SSE
  participant APP as app
  participant R as rooms
  participant D as delivery
  participant RT as runtime adapter/DSH 插件
  participant M as hub MCP endpoint
  B->>H: POST /api/rooms/{id}/messages
  H->>APP: SendMessage use case
  APP->>R: 校验成员/闸门/分配 seq
  R-->>APP: MessagePosted 事件
  APP->>D: 入队（按通知对象/窗口）
  D-->>APP: flushDue 批次
  APP->>RT: send(steer|followup)
  RT->>M: 工具调用（room_read/room_say/…）
  M->>APP: ToolExecutor
  APP-->>M: tool result
  RT-->>APP: turn 事件（start/text/end）
  APP->>R: 落消息/更新状态
  APP-->>H: SSE 推送
```

### 6.2 审批 / 知会（直聊里的卡片消息）

```mermaid
sequenceDiagram
  participant RT as runtime
  participant M as hub MCP endpoint（room_say）
  participant R as rooms
  participant APP as app/todos
  participant B as boss
  RT->>M: room_say(kind=approval_request)（立即返回）
  M->>R: 落审批卡消息
  R-->>APP: MessagePosted
  APP->>B: 直聊待办卡片（SSE）
  B->>APP: decision 消息（POST /rooms/{id}/messages）
  APP->>R: 校验卡片未裁决 → 落 decision 消息
  R-->>APP: MessagePosted → delivery 入队
  APP-->>RT: 下一回合投递（含裁决结果）
```

### 6.3 工具调用（4 runtime 统一走共享 HTTP MCP）

- hub 内置 **MCP HTTP endpoint `/mcp`**（streamable HTTP，按每 agent token 鉴权），是所有 runtime 共用的工具面。
- 链路：runtime → HTTP MCP 工具 → hub `ToolExecutor` → 结果回 MCP → runtime；无每 agent MCP 进程。
- 挂载：Codex `mcp_servers` url + `bearer_token_env_var`；Claude `--transport http` + `--header Authorization`；Pi `--url` + `--bearer-token-env-var`；DSH profile patch MCP client（HTTP 需 Stage 4 验证，必要时加 DSH 专用 stdio bridge）。
- **DSH 插件不再注册平台工具**，只做控制面（投递/steer/事件/session）。
- 审批/知会/裁决都是房间消息卡（agent 用 `room_say`，boss 用 `decision` 消息）；没有独立 approval 工具族，也不在 adapter 契约内（D3 §2.4）。
- 唯一工具实现：`ToolExecutor`；工具 schema 只维护一份。

### 6.4 自动 git（ADR-0010）

- 触发：配置保存、文件写入、需求/验收事件、引导完成、每日快照 → `GitCommitter`；
- 防抖 5–10s、同分钟合并；ignore 规则；失败只记日志不阻塞；
- **SQLite 不进 git**（`*.db` / `*.db-wal` / `*.db-shm` ignore）；git 只版本化文件型数据（知识库/白板/配置/项目文件）；
- 恢复 = 用户自行 `git checkout`（只恢复文件型数据，DB 不在版本内）。

### 6.5 trace 传播

| 边界 | 传播方式 |
|---|---|
| hub HTTP/SSE | 每个请求/turn 一个 root span |
| hub manager → driver（进程内帧） | 帧字段 `traceparent`（W3C 格式） |
| driver → agent 进程 | 由 driver 建子 span；不要求 runtime 原生 OTel |
| runtime → hub MCP endpoint | MCP 请求带 `traceparent`（header/字段） |
| hub MCP endpoint → hub app | 同进程内带 trace，子 span 关联 root |

## 7. 版本与兼容策略

| 版本 | 位置 | 规则 |
|---|---|---|
| 产品版本 | 二进制 / 设置页 | SemVer；`agent-groups version` |
| adapter 协议 | hub↔adapter 帧 | 整数协议版本；握手不匹配 → 结构化错误并拒绝启动该 agent |
| DSH 插件版本 | `plugins/dsh/package.json` | 独立版本；hub 记录兼容范围；升级走 remove+add（S1 已验证） |
| MCP 工具 schema | hub MCP `initialize` | `apiVersion` 字段；不兼容报错 |
| DB schema | SQLite `user_version` | append-only 迁移；失败回滚；1.0 后向前兼容 |
| 数据目录格式 | `meta` 表 | `data_format_version`，破坏性变更需显式迁移工具 |

## 8. ADR → D1 落点

| ADR | D1 落点 |
|---|---|
| 0001 Go/单二进制 | §2 仓库布局、§5 同一二进制两子命令 + 内置 MCP endpoint |
| 0002 4 runtime/契约 | §3.2 agents、§5.1 进程树、§6.3 工具面 |
| 0003 传输 + 进程边界 | §5.1 两类进程（hub + agent）+ DSH 直连 + hub 内 driver |
| 0004 SQLite | §4.3 `*Repository`、§7 DB schema 版本 |
| 0005 本地 OTel | §4.3 obs 端口、§6.5 trace 传播 |
| 0006 不做桌面壳 | §2 `web/` 静态嵌入、无桌面进程 |
| 0007 安装/升级 | §5.2 生命周期、§7 版本策略 |
| 0008 token-only | §4.3 security、§5.2 hub 启动/锁 |
| 0009 不做成本 | 无成本相关模块 |
| 0010 自动 git | §4.3 GitCommitter、§6.4 |

## 9. 已确认 / 仍待确认

### 已确认（2026-12-07 boss review）

1. rooms 边界：Room 不直接持有全部消息，Message 独立存储、seq 由领域服务分配 —— 通过。
2. DSH「一特三统」进程形态 —— 通过。
3. 跨领域强一致 / 最终一致分界 —— 暂未发现问题。
4. SQLite 不进 git（git 只版本化文件型数据）—— 确认。
5. 工具面**统一走 MCP**（含 DSH）；DSH 插件只做控制面 —— 确认（本轮修正；MVP 的“插件内注册工具”不再沿用）。

### 已确认（2026-12-07 第二次 review：工具面收敛）

6. **取消通用 job 概念**：工具仍分 sync / async；async 只有 `image_build` / `container_exec`（返回领域句柄，状态用 `image_list` / `container_logs` 查）；没有 job 表 / job_* 工具 / 轮询 / 恢复语义。
7. **取消 artifact 工具**：大输出写 agent cwd 下 tmp 目录并返回路径，agent 用 runtime 原生文件/bash 工具读。
8. **审批 / 知会合并进 `room_say`**：回归 Stage 1「审批是直聊时间线里的消息卡」；没有 approvalId/status/list，裁决是 boss 的 `decision` 消息。
9. **平台不提供 bash / 通用文件 / exec 工具**（由 runtime 自带）；容器/镜像工具族保留（其中 2 个 async）；repo 类工具（tree/log/read/search/diff/merge）**全部移出 v1**，由 agent 原生 git 完成；boss 不看 diff，平台不建 diff 视图。
10. `room_say` 支持一次多条消息 + `threadRootId`（`thread_say` 合并）；待办派生自卡片消息（todos 只维护状态与投影），`acceptance_submit` 保留为平台状态操作。
11. **恢复 agent inbox**：`notices` 通道保留（`notice_list` / `notice_read`）；notice 不占房间 seq/水位，delivery 把 pending 合并成一条推送；delivery 领域新增 `Notice`（通知队列）。

### 已确认（2026-12-09 第三次 review：进程边界）

12. **进程统一为两类**：hub 进程 + agent 进程（dsh / codex / claude / pi 本体）；取消 adapter 子进程与 `agent-groups adapter` 子命令。
13. **adapter 层保留但不再是进程**：codex/claude/pi 的协议 driver 是 hub 内库 + 每 agent 一个 goroutine；DSH 仍为 hub 内控制面 + dsh 进程内插件。
14. **记录原披露缺口**：v0.2 把"adapter 是独立进程"当前置假设，没有在 Stage 3 披露方案对比；本次补 D2 v0.3 §1.1.1 + ADR-0003 修订，并要求后续架构级选择必须写 alternatives + trade-off + 结论。

### 仍待确认 / 后续决策

- ~~MCP server 进程模型~~ **已定（2026-12-07）**：共享 **HTTP MCP endpoint**（hub 内置，按 agent token 鉴权），不再每 agent 一个 MCP 进程。
  - 支持情况：Codex `--url` + bearer token env；Claude `--transport http` + header；Pi `--url` + bearer token env；DSH 的 MCP client 基于官方 SDK，HTTP 传输需 Stage 4 验证（必要时 DSH 专用 stdio→HTTP bridge）。
  - D3 已细化（v0.2）：session、工具 schema、鉴权、并发、trace。
- 自动 git 仓库体积 / gc 策略（DB 已排除，文件型数据仍需 gc 策略）—— D4 细化。

## 10. 评审 checklist

- [ ] 仓库布局（当前根目录）是否 OK；
- [ ] 9 个业务领域的职责/边界是否合理，是否有遗漏（如通知、审计、i18n、PWA 设置等是否需要独立领域）；
- [ ] 依赖规则（零跨领域、app 编排、事件解耦）是否接受；
- [ ] 两类进程（hub + agent；codex/claude/pi 由 hub 内 driver 直接驱动）是否接受；
- [ ] 版本/兼容策略是否接受；
- [ ] 工具面收敛（无通用 job/artifact/approval/bash 工具；工具分 sync/async，async 仅 image_build/container_exec；审批/知会=消息卡；`room_say` 批量）是否接受；
- [ ] 第 9 节未决点逐条给结论。


## D8 增量：Hub / Node / Agent（2026-12-14）

D8 将原“hub 进程 + agent 进程”扩展为：

```text
Hub 进程（控制面）
  ├─ Web/API/SQLite/MCP/SSE
  ├─ agent 身份/config/prompt/skills
  └─ NodeBroker（WSS）
        │
Node 进程（执行面，每台机器一个）
  ├─ Node registry/heartbeat/capabilities
  ├─ runtime manager + 4 adapters
  ├─ agent 进程/session/DSH_HOME
  └─ workspace root
        │
Agent 进程（dsh/codex/claude/pi 本体）
```

- Hub 不再直接 spawn/driver runtime；
- Node 全出站 WSS；
- agent 仍长期身份，runtime session 在 Node 持久化，可 idle 休眠；
- 所有 agent 协作只经 Hub；
- 详细设计：[D8](D8-hub-node-execution.md)。
