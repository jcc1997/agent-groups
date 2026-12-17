# D1 工程架构总览


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录。


- 版本：v0.7（CR-003 增量；2026-12-16 验收通过；v0.5 已确认 2026-12-09，含 2026-12-07/08/09 boss review 修订）
- 日期：2026-12-07
- 输入：ADR-0001–0010（Stage 2，已定）+ Stage 1 对象模型与流程
- 范围：仓库布局、领域划分与关系、模块依赖图与边界规则、进程模型与生命周期、关键数据流、版本与兼容策略
- 不在本篇：各领域的字段级契约（D2/D3）、DDL（D4）、观测指标明细（D5）、测试方案（D6）
- v0.2 修订：取消 `mcp-server` 子命令（MCP endpoint 内置于 hub）；todos 领域只维护待办状态与卡片投影。
- v0.3 修订（boss review）：取消**通用 job 概念**，但保留 **sync / async 工具**（async = `image_build`、`container_exec`，返回领域句柄，状态用 `image_list` / `container_logs` 查）；容器/镜像能力保留；repo 类工具（tree/log/read/search/diff/merge）**全部移出 v1**（原生 git 覆盖，boss 不看 diff）。
- v0.4 修订（boss review）：恢复 agent inbox（`notices`）——平台→agent 跨房间通知通道，不占房间 seq/水位，delivery 合并推送；`notice_to_boss` 仍合并为 `room_say` 知会卡。补充 §3.4 领域关系图（只列领域清单 + 直接关系）。
- v0.5 修订（boss 2026-12-09）：进程统一为 **hub 进程 + agent 进程** 两类；取消 adapter 子进程与 `agent-groups adapter` 子命令（协议 driver 在 hub 内，见 D2 v0.3 §1.1.1）。
- **v0.6 修订（2026-12-14，D8）**：新增 **Node 进程（ag-node）**；Hub 只做控制面，runtime manager/进程在 Node。进程统一为 **hub + node + agent**。D8 为本篇的增量设计；未实现前以 D8 为目标态。
- **v0.7 修订（2026-12-15，CR-003；2026-12-16 验收通过）**：新增全局 `role=secretary`；`site=currentRoomId`（presence + 实时投递边界）；room kinds 改为 `boss|leader|office|meeting|acceptance`（direct→leader、work→office，保留 acceptance）；多 leader 全局会议；长期记忆改为自由文档目录（删除 `boss_memories`）；审计 `delegatedBy`。9 个领域不变，SECRETARY 归 `agents`；详见文末「CR-003 增量」。

> **Stage 5 M9 调整（2026-12-17；M9 已通过 boss 审阅）**：角色层已改为固定 L0（PlatformIntro + CollaborationWorkflow + hardRules）→ 可编辑 Persona（5 内置模板，schema **v9** `persona_templates`）→ skills（**6 内置**：platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；默认 leader 5、secretary `managing-up`；`secretary-duty`、`boss-alignment`、`team-roles`、`git-workflow`、`requirement-design` 退役；`task-framing` 替代 `requirement-design`、`managing-up` 为原名 `boss-communication`）；旧 `RoleCommon`/`role_*` 注入已移除。**`knowledge/boss/` 当前权限：leader + secretary 可读/写/删，niuma 不可**（本节下文 2026-12-16 CR-003 的“仅 secretary 写”为历史记录）。当前实现见 [M9 审核包](../stage5/m9-review.md)。
> **M10（2026-12-17，进行中）**：新增内置 skill `project-playbook` 为第 7 个；当前内置 **7** / leader 默认 **6**（除 `review-practice`）、secretary 仍仅 `managing-up`、niuma 无默认、退役 **6**（含旧别名 `boss-communication`）；M9 通过时快照为 6/5（末尾计数为上条 M9 快照）。**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。评测进行中，尚无结果；见 [Stage 5 README](../stage5/README.md) §0.1。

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
│  │  ├─ nodes/ knowledge/ whiteboard/ system/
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
| **rooms** | 房间 / 成员 / 消息 / 线程 / 游标 / **site（currentRoomId）** |
| **delivery** | **按 site 的实时投递** / 投递窗口 / 通知（agent inbox）；其他 room 为 backlog |
| **todos** | 待办 / **会议（request → confirm → close，多 leader）** / 验收 |
| **agents** | agent 生命周期 / 配置 / 提示词 / skills / **角色（boss + leader + niuma + 全局唯一 secretary）** |
| **nodes** | 执行节点 / node token / 能力 / 在线状态 |
| **knowledge** | 项目知识库 / **自由文档记忆目录** / 上下文注入 |
| **whiteboard** | 需求级白板（目标归项目下，markdown 页） |
| **system** | 设置 / token / runtime 检测 / 版本 / 自动 git 状态 |

> `platform` 是共享底座（store / bus / config / obs / security / id / clock），不是业务领域，被所有领域使用。
> **CR-003 后仍是 9 个领域**：不新增 secretary/site/meeting 领域；SECRETARY 是 `agents` 的一等角色，site 属 `rooms` 并由 `delivery` 消费，全局会议属 `todos` 的 meeting，自由知识文档属 `knowledge`。

### 3.2 各领域边界（要点）

**work**：管项目、需求、任务。需求只有一条验收口径；需求关闭的唯一途径是验收通过；一个任务最多一个 owner；需求归属唯一 leader。

**rooms**：管房间、成员、消息、线程、游标、**site**。同一时间线 seq 单调；关闭的房间只读；**room kinds = `boss | leader | office | meeting | acceptance`**（leader 取代 direct，office 取代 work/team；acceptance 保留）；每个 leader 一个常驻 leader room（boss+leader+secretary）、全局唯一 boss room（boss+secretary）、每个 leader 一个 office（leader+niuma）；发言前必须已追平（闸门）。**membership 决定读/发，site 只决定实时投递**；读 backlog/`room_enter`/发消息/会议出入场/强制召回才会改 site（后四者规则见 CR-003 增量）。

**delivery**：管按 **site/currentRoomId** 的实时投递、投递窗口、通知队列。每个 agent 同一时刻只有一个 site；**只把 site 房间的消息/唤醒实时投递，其他 room 进入 backlog**（成员仍可 `room_read`/`room_say`，读不切 site）；未追平不投递；notice 不占房间 seq/水位、不算未读，pending 通知合并成一条系统推送（会议中攒着，空闲/离开会议时 flush）。as-built `subscriptions`（activeRoom 指针）在 M7 目标中退役，由 `agent_sites` 取代。

**todos**：as-built 管待办、会议、验收；**CR-004 target 删除该 domain，卡片即消息、待办为派生视图；当前代码保留 todos 直到清理**。验收通过/打回必须带结论；审批卡是 rooms 的消息。**会议**：leader 只能 `meeting_request`（在 leader room 出卡片 + 待办），boss/secretary 确认后建 meeting room（多 leader、可选 niuma、v1 必有 boss+secretary）；只有 boss/secretary 可 `meeting_close`；关会按 `preMeetingSiteId` 回位；纪要/结论是 prompt/skill workflow，**不是 close 硬闸门**；没有一次性总结 LLM/服务。

**agents**：管 agent 生命周期、配置、提示词、skills、通用 skill 仓库（2026-12-12 已实现：DB v4 + `internal/app/skills.go`；仓库归本域）。角色 = boss（不是 `agents` 行，是 token/成员 principal）+ leader + niuma + **全局唯一 secretary**。niuma 归属唯一 leader；配置继承顺序 niuma > leader > 平台默认。**提示词当前（M9，2026-12-17）**：固定 L0（PlatformIntro + CollaborationWorkflow + hardRules）→ 可编辑 Persona（5 内置模板）→ skills；旧 4 层角色职责 / `role_secretary` / `secretary-duty` 为 CR-003 历史（见顶部 M9 注）。**leader 与 niuma 无继承关系，各自独立配置；niuma 不继承 leader 人格 / skills（M9）；secretary 在 Settings → Secretary 独立配置，默认 `managing-up`**。SECRETARY 与 boss 管理能力同级、**无额外 per-tool 硬闸门**；身份/审计区别（自己的 token；消息 authorKind=secretary；audit actor=secretary、delegatedBy=boss）。生命周期按状态机迁移；secretary 不可删除、可启停/重启/重置会话。

**nodes**：管执行节点身份/token、能力上报、在线状态、node 连接注册；不做 agent 执行，不管理仓库/代码。Node 离线是 agent 启动与 delivery 的闸门；放置关系由 agents 持有 `node_id`。

**knowledge**：管项目知识库、自由文档记忆、上下文注入。**长期记忆不建 DB 表**：`knowledge/agents/<agentId>/`（owner 读写，boss 可读）、`knowledge/boss/`（leader+secretary 可读/写/删，boss 读；niuma 不可；Stage5 M9 2026-12-17 调整）、`projects/<projectId>/knowledge/`（项目成员权限）；无 `knowledge/secretary/`、无 `boss_memories`、无 open_items/leader_briefs 表、无自动 curator；`open items`/`leader briefs` 是 secretary 自己 agent 目录下的 skill 约定。文件写入触发自动 git；对话上下文归 runtime session。

**whiteboard**：管需求级白板。块 id 稳定；序列化唯一写入口；跨页引用失效要提示；需求关闭后只读。当前 as-built 路径 `boards/<requirementId>/<pageId>.md`；**M7 目标** `projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`，保持 markdown 页（不改成 JSON）。

**system**：管设置、token、runtime 检测、版本、自动 git 状态。token 单点有效；升级/迁移前必须先自动 commit；runtime 检测结果供 agent 启动使用。

### 3.3 领域协作规则

1. **领域之间零代码依赖**：`domain/<A>` 不允许 import `domain/<B>`。
2. **编排在应用层**：跨领域用例由 `internal/app` 组合多个领域的应用服务完成（例：验收通过 → todos 裁决 + work 关闭需求 + agents 停 niuma + knowledge 写验收知识 markdown，一个应用事务/编排）。
3. **事件解耦**：非关键的跨领域副作用走领域事件（如 `MessagePosted` → delivery 入队、auto-git 触发）。事件 DTO 放 `internal/domain/shared/events`（最小共享内核）。
4. **禁止**：跨领域直接访问仓储、直接 SQL join、直接改对方数据。
5. **一致性边界**：强一致（同步编排）用于验收→需求关闭、待办状态等业务不变量；最终一致（事件）用于投递、自动 git、通知类副作用。
6. **查询**：跨领域展示由 app 层组装 query 结果，或由消费方维护只读投影（如 delivery 的事件投影）。

### 3.4 领域关系图（有哪些领域、直接关系）

```mermaid
graph LR
  WORK["work<br/>项目 / 需求 / 任务"]
  ROOMS["rooms<br/>房间 / 消息 / 线程 / site"]
  TODOS["todos<br/>待办 / 会议 / 验收"]
  DELIV["delivery<br/>按 site 投递 / 通知"]
  AGENTS["agents<br/>生命周期 / 配置 / 角色<br/>leader · niuma · secretary"]
  NODES["nodes<br/>执行节点 / token / 能力 / 状态"]
  KB["knowledge<br/>项目知识 / 自由文档"]
  WB["whiteboard<br/>需求白板"]
  SYS["system<br/>设置 / token / 检测 / 自动 git"]

  ROOMS -->|消息 + site 边界（仅 currentRoom 实时投递）| DELIV
  AGENTS -->|角色 / 成员资格：leader·secretary·niuma 与默认 room| ROOMS
  TODOS -->|meeting request/confirm/close ↔ room + site + participants| ROOMS
  ROOMS -->|卡片消息：审批 / 知会 / 验收| TODOS
  TODOS -->|验收结果：关闭需求| WORK
  TODOS -->|验收 / 待办：启停 niuma| AGENTS
  TODOS -->|验收 / 纪要：写知识文档| KB
  TODOS -->|通知入队| DELIV
  DELIV -->|按 site 投递消息 / 唤醒；backlog 留给 room_read| AGENTS
  AGENTS -->|放置：node_id / 启动校验| NODES
  NODES -->|节点能力 / 在线状态：启动闸门| AGENTS
  NODES -->|节点离线：投递排队 / 恢复 flush| DELIV
  AGENTS -->|读写项目知识 / 自由知识文档| KB
  WORK -->|需求：白板| WB
  WORK -->|需求：验收 / 会议房间| ROOMS
  WORK -->|项目：知识库| KB
  KB -->|文件写入：自动 git| SYS
  WB -->|文件写入：自动 git| SYS
  SYS -->|设置 / 权限默认值| AGENTS
```

> 读法：箭头 = **直接关系**（领域事件或数据引用；跨领域用例由 app 编排，事件经 EventBus）；领域之间没有代码依赖。`platform` 是所有领域共用的底座，不在图里。
> 补充：`agents` 的状态变化（idle / running / stalled）是 delivery 投递的闸门——delivery 订阅该事件决定发还是排队，这条反向关系不单独画箭头。
> CR-003 补充：`site` 的写入在 rooms（或由 todos 的会议出入场编排）；`delivery` 消费 site 决定是否实时投递；`agents` 的角色/成员资格决定 room membership；secretary 与 boss 的 site 同步是 app 层同一事务编排的不变式（不新增领域）。

**领域交互明细（与上图一一对应）**

方式说明：**app 编排** = 应用层同步组合多个领域用例（强一致，一个应用事务）；**领域事件** = 经 EventBus 异步（最终一致）；**数据引用** = 只存对方 id，需要时由 app 查询组装。

| 源领域 → 目标领域 | 交互内容 | 方式 |
|---|---|---|
| rooms → delivery | 新消息（`MessagePosted`）入投递队列；投递完成后推进成员游标 | 领域事件；游标由 rooms 持有 |
| rooms → delivery（CR-003） | **按 `agent_sites.current_room_id` 过滤**：只有 site 房间的消息实时投递；其他房间消息留 backlog（成员仍可 `room_read`）；site 变化后重算可投递 backlog | 领域事件 / app 编排；`delivery` 读 site 投影 |
| agents → rooms（CR-003） | 角色与成员资格：创建 leader/secretary/niuma 时建默认 room（leader room / boss room / office）与 membership；secretary 自动加入所有 leader/acceptance room；创建 secretary 时建 boss room | app 编排（强一致） |
| todos → rooms（CR-003） | 会议 `meeting_request` → `meeting_confirm` → `meeting_close`：建 room/members、全员进出场（`preMeetingSiteId`）、强制召回与回位；验收既有流程不变 | app 编排（强一致）+ 领域事件 |
| rooms → todos | 卡片消息（`approval_request` / `acceptance` / `decision`）成为待办来源；待办状态随裁决变化 | 领域事件（消息投影） |
| todos → work | 验收通过 → 关闭需求；打回 → 需求返工 | app 编排（强一致） |
| todos → agents | 验收通过 → 停 niuma；打回 → 继续；待办完成后恢复 agent 状态 | app 编排（强一致） |
| todos → knowledge | 验收通过 → 写验收知识 / 项目 profile（文件） | app 编排（可异步） |
| todos → delivery | 待办创建/完成 → 给相关 agent 发 notice 提醒 | 领域事件 → notice 入队 |
| delivery → agents | flush 批次 → 投递消息/唤醒（steer / followup）；投递前读 agents 状态做闸门 | app 编排 + 订阅 agents 状态事件 |
| agents → delivery | agent 状态变化（idle / running / stalled）→ 投递闸门（图外补充） | 领域事件 |
| agents → nodes | agent 创建/启动时校验并写入 `node_id`；启动后不可变 | app 编排 + 数据引用 |
| nodes → agents | 节点能力（runtime/model）用于创建过滤；在线/离线影响启动 | app 编排 + 领域事件 |
| nodes → delivery | 节点离线 → 该 Node 的 agent 投递排队；重连 → flush | 领域事件 / app 编排 |
| agents → knowledge | `kb_context` 检索注入；**通用 knowledge 文件工具**读写 `knowledge/agents/<id>/`、`knowledge/boss/`；项目知识 `kb_*`；无 `memory_capture`/`boss_memories`、无 curator | app 编排 / 文件读写 |
| work → whiteboard | 需求创建 → 建需求白板；需求关闭 → 白板只读；**目标路径归项目下**（`projects/<projectId>/requirements/<reqId>/board/<pageId>.md`） | app 编排 + 数据引用（`requirement_id`） |
| work → rooms | 需求 → 验收房间/会议房间（`room.requirement_id`）；房间关闭回写需求状态 | app 编排 + 数据引用 |
| work → knowledge | 项目 → 知识库目录 / 项目 profile 初始化 | app 编排 |
| knowledge → system | 知识库文件写入 → 自动 git commit | 领域事件（文件写入） |
| whiteboard → system | 白板文件写入 → 自动 git commit | 领域事件（文件写入） |
| system → agents | 设置与权限默认值 → agent 启动使用；runtime 检测已移到 nodes 能力上报 | 启动编排读取 |

## 4. 分层与模块依赖

### 4.1 分层

```mermaid
graph TD
  subgraph 外层 Inbound/Outbound
    HTTP[hub HTTP/SSE]
    MCP[MCP HTTP endpoint]
    BROKER[NodeBroker / Node WSS]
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
  BROKER --> APP
  WEB --> HTTP
  BROKER -. WSS .-> NODERT[ag-node: runtime adapters / session / workspace]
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
- `hub/nodews → app`（Node 连接/事件交给 app）；
- Node 侧 runtime adapters/session 在 ag-node 进程内，不属于 hub 进程；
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
| `NodeRepository` | nodes | Node 身份/token/能力/状态持久化 | `internal/infra/sqlite`（v5 已实现） |
| `NodeBroker` | nodes/app | 按 nodeId 路由 WSS 指令/事件 | `internal/app/nodeconn.go`（连接层已实现；业务接口 M6.3） |
| `RuntimePort` | agents | spawn/resume/send/steer/cancel/events | **Node 侧** `internal/runtime`（D8 后从 Hub 移出；当前仍在 Hub） |
| `RuntimeDetector` | agents/system | 检测 4 种 runtime 安装/版本 | **Node 侧**（D8；Hub 通过 Node 能力上报） |
| `EventBus` | platform | 领域事件发布/订阅（进程内 + 持久化 outbox 可选） | `internal/platform/bus` |
| `ToolExecutor` | system/app | 平台工具的统一执行入口（4 runtime 均经 MCP 调用） | `internal/app/tools` |
| `GitCommitter` | system | 自动 git 提交（防抖、ignore、checkpoint） | `internal/infra/autogit` |
| `Tracer/Meter/Logger` | platform | 本地 OTel + 结构化日志 | `internal/platform/obs` |
| `ProcessSupervisor` | runtime | 子进程拉起/回收/孤儿清理 | **Node 侧**（D8） |
| `FileStore` | knowledge/whiteboard | 知识库/白板文件读写 | `internal/infra/files` |

## 5. 进程模型与生命周期

### 5.1 进程树（D8 目标态）

```mermaid
graph TD
  BOSS["boss 浏览器"] -- HTTPS/SSE --> HUB
  HUB["hub 进程<br/>HTTP/SSE + app + domain + store + obs<br/>NodeRegistry + NodeBroker"]
  DB[("hub.db<br/>SQLite")]
  FILES["知识库/白板/config.toml"]
  MCP["Hub 内置 MCP HTTP endpoint<br/>/mcp（agent token）"]

  N1["ag-node 进程（Mac）<br/>runtime manager + adapters<br/>session / DSH_HOME / workspace"]
  N2["ag-node 进程（Linux）<br/>runtime manager + adapters<br/>session / DSH_HOME / workspace"]

  DSH["agent 进程：dsh --profile"]
  R1["agent 进程：codex app-server"]
  R2["agent 进程：claude -p --input-format stream-json"]
  R3["agent 进程：pi --mode rpc"]

  HUB --- DB
  HUB --- FILES
  HUB <-->|WSS 出站| N1
  HUB <-->|WSS 出站| N2
  N1 --> DSH
  N1 --> R1
  N2 --> R2
  N2 --> R3
  DSH -- MCP URL --> MCP
  R1 -- MCP URL --> MCP
  R2 -- MCP URL --> MCP
  R3 -- MCP URL --> MCP
  MCP --- HUB
```

- **Hub**：唯一控制面；组合 AgentSpec、持久化 delivery、Node 注册/心跳/能力、Broker 路由；不执行 agent。
- **ag-node**：执行面；管理本机 runtime 进程/session/skills/凭据/workspace，通过出站 WSS 接收指令、回传事件。
- **单机**：Hub 默认自动拉起同机 ag-node 子进程（同一二进制）；仍是 hub+node 两进程。
- **MCP 工具面**：所有 runtime 统一走 Hub `/mcp`（agent token）；Node 不提供 agent 间直连。
- **SECRETARY（CR-003）**：与其他 agent 一样是普通 agent 进程（`role=secretary`，全局唯一），运行在某个 Node 上；没有单独的 secretary 进程/服务/运行时。site/currentRoom 是 **Hub 控制面状态**，Node/runtime 不感知；Settings → Secretary 通过现有 agent 配置/审计路径；onboarding 06 创建。
- **当前 as-built（M6.1/M6.2）**：Hub 仍保留 runtime.Manager；WSS 只完成 hello/heartbeat/Broker 连接层。M6.3 把 runtime manager 迁到 Node 后，本图才完全成立。

### 5.2 生命周期

| 对象 | 状态 | 说明 |
|---|---|---|
| hub | init → serving → shutting down | 启动加数据目录锁；端口/socket 冲突给可操作错误；SIGTERM 优雅退出 |
| node | registering → online / recently_lost / offline / revoked | Hub 按 last_seen/heartbeat 投影；撤销后不可重连 |
| agent | created → starting → idle / running / stalled / stopped / error / archived | 由 agents 领域状态机约束；进程状态另有 processState/sessionState 投影 |
| agent 进程（codex/claude/pi） | spawning → ready → busy → exited/crashed | driver 在 hub 内；agent 进程崩溃由 manager 退避重启 + resume；超过阈值标 error |
| DSH Host | spawning → ready → running → stopped/crashed | 启动等 `ready` 握手；插件断开按重连策略 |
| MCP endpoint | — | hub 内置 HTTP；随 hub 生命周期；无独立进程 |

孤儿回收：
- **当前** hub 启动时扫描数据目录下 pid/socket 文件，清理已死的 agent 进程与残留 socket；
- **目标** Node 负责本机 agent 进程/session 的孤儿回收；Hub 只在 Node 重连时按 hello 快照 reconcile；
- hub 退出时先关 WSS/HTTP，再关 DB；本机自动 node 子进程随 Hub context 退出；
- 崩溃恢复：Hub 重启后从 SQLite 恢复 room/message/cursor/agent session 指针；Node 重连后按 `lastAppliedSeq`/session 状态恢复。

## 6. 关键数据流

### 6.1 一条 agent 回合（boss 消息 → Node → runtime → 回复）

```mermaid
sequenceDiagram
  participant B as boss 浏览器
  participant H as hub HTTP/SSE
  participant APP as app
  participant R as rooms
  participant D as delivery
  participant BR as NodeBroker
  participant N as ag-node
  participant RT as node runtime
  participant M as Hub MCP endpoint
  B->>H: POST /api/rooms/{id}/messages
  H->>APP: SendMessage use case
  APP->>R: 校验成员/闸门/分配 seq
  R-->>APP: MessagePosted 事件
  APP->>D: 入队（按通知对象/窗口）
  D-->>APP: flushDue 批次
  APP->>BR: Send(agentId, delivery)
  BR->>N: WSS hub.agent.deliver（必要时先 start/resume）
  N->>RT: send(steer|followup)
  RT->>M: 工具调用（room_read/room_say/…）
  M->>APP: ToolExecutor
  APP-->>M: tool result
  RT-->>N: turn 事件（start/text/end）
  N-->>BR: node.agent.event / delivery.ack
  BR-->>APP: event/ack
  APP->>R: 落消息/更新状态
  APP-->>H: SSE 推送
```

- delivery 持久化在 Hub；Node 离线时队列保留；
- Node 先确保 agent 进程存在（sleeping 则 resume session），再投递；
- ack 到达后 Hub 推进 cursor；超时/断线按 delivery seq 重放。
- **CR-003 site 边界**：delivery 只把 `agent_sites.current_room_id` 对应 room 的新消息/唤醒推给 agent；其他 room 的消息进入 backlog（不实时推）；agent 可 `room_read` backlog、`room_say`（不切 site）；site 一旦变化（发消息/强制召回/会议出入场/`room_enter`），重算新 site 房间的 backlog 并投递。boss 没有 runtime 投递，其 site 用于 presence、secretary 跟随与强制召回；boss 仍可按权限读房间。

### 6.2 Node 连接（join → WSS → 心跳）

```mermaid
sequenceDiagram
  participant B as boss
  participant H as Hub
  participant N as ag-node
  B->>H: POST /nodes/join-token
  B->>N: 在目标机器执行 ag node join
  N->>H: POST /nodes/join（一次性 token）→ 长期 node token
  N->>H: WSS /nodes/ws（node token）
  N->>H: node.hello（版本/平台/能力/agents）
  H-->>N: node.welcome
  loop 每 15s
    N->>H: node.heartbeat
  end
  Note over N,H: 断线后 Node 重连；Hub 按 hello 快照 reconcile
```

### 6.3 审批 / 知会（直聊里的卡片消息）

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

### 6.4 工具调用（4 runtime 统一走共享 HTTP MCP）

- hub 内置 **MCP HTTP endpoint `/mcp`**（streamable HTTP，按每 agent token 鉴权），是所有 runtime 共用的工具面。
- 链路：runtime → HTTP MCP 工具 → hub `ToolExecutor` → 结果回 MCP → runtime；无每 agent MCP 进程。
- 挂载：Codex `mcp_servers` url + `bearer_token_env_var`；Claude `--transport http` + `--header Authorization`；Pi `--url` + `--bearer-token-env-var`；DSH profile patch MCP client（HTTP 需 Stage 4 验证，必要时加 DSH 专用 stdio bridge）。
- **DSH 插件不再注册平台工具**，只做控制面（投递/steer/事件/session）。
- 审批/知会/裁决都是房间消息卡（agent 用 `room_say`，boss 用 `decision` 消息）；没有独立 approval 工具族，也不在 adapter 契约内（D3 §2.4）。
- 唯一工具实现：`ToolExecutor`；工具 schema 只维护一份。

### 6.5 自动 git（ADR-0010）

- 触发：配置保存、文件写入、需求/验收事件、引导完成、每日快照 → `GitCommitter`；
- 防抖 5–10s、同分钟合并；ignore 规则；失败只记日志不阻塞；
- **SQLite 不进 git**（`*.db` / `*.db-wal` / `*.db-shm` ignore）；git 只版本化文件型数据（知识库/白板/配置/项目文件）；
- 恢复 = 用户自行 `git checkout`（只恢复文件型数据，DB 不在版本内）。

### 6.6 trace 传播

| 边界 | 传播方式 |
|---|---|
| hub HTTP/SSE | 每个请求/turn 一个 root span |
| hub manager → driver（进程内帧） | 帧字段 `traceparent`（W3C 格式） |
| driver → agent 进程 | 由 driver 建子 span；不要求 runtime 原生 OTel |
| runtime → hub MCP endpoint | MCP 请求带 `traceparent`（header/字段） |
| hub MCP endpoint → hub app | 同进程内带 trace，子 span 关联 root |

### 6.7 会议：request → confirm → 全员入场 → close → 回位（CR-003）

```mermaid
sequenceDiagram
  participant L as leader（runtime）
  participant H as hub app
  participant T as todos/rooms
  participant B as boss 浏览器
  participant S as secretary（runtime）
  L->>H: MCP meeting_request {title, agenda, participants[]}
  H->>T: 落 meeting(status=requested) + leader room 卡片 + meeting 待办
  B->>H: POST /api/v1/meetings/{id}/confirm（或 secretary MCP meeting_confirm）
  H->>T: 建 meeting room + members + preMeetingSiteId；全员 site=meeting
  H-->>B: {meetingId, roomId} → 前端自动跳转（失败不跳）
  Note over L,S: 所有会议成员自动进入 meeting room；secretary 随 boss
  B->>H: POST /api/v1/meetings/{id}/close（或 secretary MCP meeting_close）
  H->>T: 仅 close 时 site 仍在 meeting 的成员回 preMeetingSiteId；已离开者保留 site
  T-->>B: room 只读 + 历史可查 + 全局会议列表保留
```

- `meeting_request` 不建 room、不改 site；leader 不能开/关会议；`meeting_confirm` 才创建 room。
- 只有 boss / secretary 可 `meeting_close`；leader 调用 → `TOOL_FORBIDDEN`。
- 纪要/结论是固定 workflow / prompt（原 `secretary-duty`，M9 已退役）；**Hub 不校验纪要字段、不因缺纪要拒绝 close；无一次性总结 LLM/summarizer**。
- 关闭时 `preMeetingSiteId` 已关闭（如验收房）→ 回该角色 home room；secretary 永远跟 boss。

### 6.8 知识文档与记忆（CR-003）

- 三个文件根：`knowledge/agents/<agentId>/`（owner 读写，boss 可读）、`knowledge/boss/`（**leader+secretary 可读/写/删**，boss 读；niuma 不可；Stage5 M9 2026-12-17 调整）、`projects/<projectId>/knowledge/`（项目成员权限）；无 `knowledge/secretary/`。
- 访问走通用 knowledge 文件工具（list/read/write/append/delete/search）+ 既有项目 `kb_*`；**无 DB 记忆表、无 `boss_memories`、无自动 curator**；对话上下文仍 runtime session。
- 文件写入触发自动 git；目标白板在 `projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`（markdown 页）。

### 6.9 SECRETARY onboarding 与设置（CR-003）

- onboarding 8 步：01–04 介绍 → 05 接入执行节点 → **06 创建秘书（必选）** → 07 首个 leader（可选）→ 08 首个项目（可选）；06 失败停在本步。
- 创建秘书同时建 boss room、把 secretary 加入所有 leader room（及既有 acceptance / open meeting room）。
- Settings → Secretary：runtime / model / provider / **persona 人格（默认 `secretary-default`）** / **skills（默认 `managing-up`；M9）** / 状态 / 启动·停止·重启 / 重置会话 / site 展示；全局唯一、无新建/删除入口。
- 既有实例没有 secretary：秘书 tab / Settings 一次性创建，走同一流程。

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
| 0012 SECRETARY/site/全局会议/自由知识目录（CR-003） | §3.1/§3.2 领域；§3.4 关系；§5.1 SECRETARY 普通 agent；§6.1 site 投递；§6.7 会议；§6.8 知识文档；§6.9 onboarding；文末「CR-003 增量」 |

## 9. 已确认 / 后续事项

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
9. **平台不提供 bash / 通用文件 / exec 工具**（由 runtime 自带）；容器/镜像工具族已移出 v1（Stage Extra）；repo 类工具（tree/log/read/search/diff/merge）**全部移出 v1**，由 agent 原生 git 完成；boss 不看 diff，平台不建 diff 视图。
10. `room_say` 支持一次多条消息 + `threadRootId`（`thread_say` 合并）；待办派生自卡片消息（todos 只维护状态与投影），`acceptance_submit` 保留为平台状态操作。
11. **恢复 agent inbox**：`notices` 通道保留（`notice_list` / `notice_read`）；notice 不占房间 seq/水位，delivery 把 pending 合并成一条推送；delivery 领域新增 `Notice`（通知队列）。

### 已确认（2026-12-09 第三次 review：进程边界）

12. **进程统一为两类**：hub 进程 + agent 进程（dsh / codex / claude / pi 本体）；取消 adapter 子进程与 `agent-groups adapter` 子命令。
13. **adapter 层保留但不再是进程**：codex/claude/pi 的协议 driver 是 hub 内库 + 每 agent 一个 goroutine；DSH 仍为 hub 内控制面 + dsh 进程内插件。
14. **记录原披露缺口**：v0.2 把"adapter 是独立进程"当前置假设，没有在 Stage 3 披露方案对比；本次补 D2 v0.3 §1.1.1 + ADR-0003 修订，并要求后续架构级选择必须写 alternatives + trade-off + 结论。

### 已确认（CR-003 A–G，2026-12-15；2026-12-16 验收通过，Stage 3 关闭；M6+M7 已随 Stage 4 验收通过（2026-12-17））

15. **SECRETARY**：全局唯一、一等 `role=secretary` agent（普通 runtime agent）；纳入 v1；onboarding 06 必选创建、Settings 配置、可启停/重启/重置会话、不可删除；不进入 Agents 普通列表。
16. **能力/规则边界**：secretary 与 boss 同级、几乎相同能力，不做额外 per-tool 裁剪；规则（删除、确认等）在 prompt/skill/hard rules；身份/审计独立（自己的 token、authorKind=secretary、audit actor=secretary/delegatedBy=boss）。
17. **site**：`currentRoomId` 每人恒有且唯一（含 boss）；只决定实时投递；membership 决定读写；打开/查看/Cmd+K 不切 site；发消息/强制召回/会议出入场/显式 `room_enter` 才切；secretary site 始终跟随 boss，无 away 状态。
18. **room kinds**：`boss | leader | office | meeting | acceptance`；direct→leader、work→office；acceptance 保留（boss/leader/secretary 可处，niuma 不可，关闭/回退原流程）；boss room 持久（boss+secretary）；leader room 三人（boss+leader+secretary）。
19. **全局会议**：leader request → boss confirm → 全员入场 + `preMeetingSiteId` + boss 前端自动跳转；多 leader、可选 niuma、v1 必有 boss+secretary；仅 boss/secretary close；close 时仅仍在 meeting 的成员回 pre site；已召回者保留 site；closed 只读历史可查；全局会议列表；leader 房间无会议 tab；纪要为 workflow、无一次性总结 LLM。
20. **知识/记忆**：自由目录 + 纯 markdown；`knowledge/agents/<id>/`、`knowledge/boss/`、`projects/<id>/knowledge/`；无 `knowledge/secretary/`；删除 `boss_memories`，无 open_items/leader_briefs 表、无 curator；对话上下文归 runtime session；白板目标归项目下、保持 markdown 页。

### 原待确认项 / 后续决策（均已落定）

- ~~MCP server 进程模型~~ **已定（2026-12-07）**：共享 **HTTP MCP endpoint**（hub 内置，按 agent token 鉴权），不再每 agent 一个 MCP 进程。
  - 支持情况：Codex `--url` + bearer token env；Claude `--transport http` + header；Pi `--url` + bearer token env；DSH 的 MCP client 基于官方 SDK，HTTP 传输需 Stage 4 验证（必要时 DSH 专用 stdio→HTTP bridge）。
  - D3 已细化（v0.2）：session、工具 schema、鉴权、并发、trace。
- 自动 git 仓库体积 / gc 策略（DB 已排除，文件型数据仍需 gc 策略）—— D4 已细化（每日 snapshot + `git gc --auto`，见 D4 §3.3/§6）；2026-12-16 验收通过。

## 10. 评审 checklist（2026-12-16 验收通过）

- [x] 仓库布局（当前根目录）是否 OK；
- [x] 9 个业务领域的职责/边界是否合理，是否有遗漏（如通知、审计、i18n、PWA 设置等是否需要独立领域）；
- [x] 依赖规则（零跨领域、app 编排、事件解耦）是否接受；
- [x] 进程模型（目标 hub + ag-node + agent；单机默认自动拉起本机 node）是否接受；
- [x] 版本/兼容策略是否接受；
- [x] 工具面收敛（无通用 job/artifact/approval/bash 工具；工具分 sync/async，async 仅 image_build/container_exec；审批/知会=消息卡；`room_say` 批量）是否接受；
- [x] 第 9 节未决点逐条给结论。
- [x] **CR-003 增量**：全局 SECRETARY、site=currentRoomId、五类 room kind、membership vs delivery、全局会议、自由文档记忆、审计 delegatedBy 是否接受（见文末与 ADR-0012）。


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


## CR-003 增量：SECRETARY / site / 全局会议 / 知识目录（2026-12-15；2026-12-16 验收通过）

> 完整决策与备选方案见 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)；字段/契约细节见 [D3 §13](D3-tools-api-contracts.md)、[D4 §9](D4-storage-autogit.md)。

### 1. 角色与领域归属

- `agents` 域新增一等角色 `secretary`，全局单例；`boss` 仍是 principal（token/room member，不是 `agents` 行）。
- SECRETARY 是普通 runtime agent：同一套 runtime/model/provider/session/skills/Node 放置；不新增进程、服务、adapter 协议或领域。
- `room_members.role` 增加 `secretary`；messages `author_kind` 增加 `secretary`；`audit_log.delegated_by` 标记委托。
- 自由知识文档归 `knowledge`；site（`agent_sites`）归 `rooms` 并由 `delivery` 读取。

### 2. site 真相表（唯一允许的切换来源）

| 事件 | 谁的 site 变 | 变成 | 备注 |
|---|---|---|---|
| `room_say` / boss 发消息（成功） | 发送者（secretary 除外） | 该 room | leader/niuma/boss 均适用；secretary 恒随 boss |
| boss 在 leader room 发**任何**消息 | 该 leader | 该 leader room | 强制召回 |
| boss/secretary mention 某成员（目标必须是该 room 成员） | 被 mention 的成员 | 该 room | meeting 仅当前会议成员；不拉非成员 |
| 会议 confirm / create | 所有会议成员（含 boss、secretary） | meeting room | 记录 `preMeetingSiteId`；boss 前端自动跳转 |
| 会议 close | close 时 site 仍在 meeting 的成员 | `preMeetingSiteId` | 已召回者保留当前 site；pre 已关闭 → home room |
| 显式 `room_enter` | 调用者（secretary 无效） | 目标 room | 必须是成员；UI 打开页面不得调用 |
| `acceptance_submit` | 不切 site | — | 建验收房/首卡不切 site；之后 boss/leader 在验收房发消息才切；关闭回 leader room |
| `room_read` / 打开页面 / Cmd+K / 非房间页面 | 无人 | — | 不切 site |

不变量：

1. 每个 principal（boss + 所有 agent）始终有且只有一个 `currentRoomId`；指向的房间必须 open（关闭前按上表回退）。
2. `secretary.currentRoomId == boss.currentRoomId`，在同一 app 事务内维护。
3. site 不授予权限：读/发必须 membership；不是成员不能读/发，也不能被召回进该 room。
4. 一个 agent 同一时间只在一个 room 作为 site；membership 可多个；无 away/followBoss 状态。
5. 关闭的 meeting 只读，成员可按 membership 读取历史；持久 room（boss/leader/office）不关闭。

### 3. room kinds 与成员

| kind | 成员 | 生命周期 | site 允许角色 |
|---|---|---|---|
| `boss` | boss + secretary | 持久；创建 secretary 时建（onboarding 06/一次性创建）；唯一 | boss、secretary |
| `leader` | boss + leader + secretary | 持久；创建 leader 时建；替代 direct；secretary 自动加入全部 | boss、leader、secretary |
| `office` | leader + niuma | 持久；leader 创建时确保存在；创建 niuma 前必须有；替代 work/team；boss/secretary 不是成员、不可读 | leader、niuma |
| `meeting` | participants（boss + secretary 必有；多 leader；可含 niuma） | open → closed；closed 只读历史 | 会议成员 |
| `acceptance` | boss + leader + secretary | 既有验收流程关闭/回退；**niuma 不可** | boss、leader、secretary |

### 4. 会议与知识

- 会议：`meeting_request`（leader）→ `meeting_confirm`（boss/secretary）→ 全员入场 → `meeting_close`（仅 boss/secretary）；`meeting_create`（boss/secretary 直接开）；全局会议列表/导航；leader 房间无会议 tab。
- 会议纪要：room 消息 + 关联项目知识 markdown；Hub 不校验、close 不依赖；无一次性总结 LLM/summarizer。
- 知识目录：`knowledge/agents/<agentId>/`（owner rw，boss r；secretary 只用自己目录）、`knowledge/boss/`（**leader+secretary 可读/写/删**，boss r；niuma 不可；Stage5 M9 2026-12-17 调整）、`projects/<id>/knowledge/`（项目权限）；无 DB 记忆表/无 curator。

### 5. 影响面（Stage 4 M7）

- 迁移：`agent_sites`、rooms kind 重映射、`meetings`/`meeting_participants`、`messages.author_kind`、`audit_log.delegated_by`、drop `boss_memories`、knowledge 目录与白板目标路径；
- 工具/HTTP：`whoami`/`room_enter`/`room_say` 的 site 语义、meeting 接口、secretary 管理工具、knowledge_*；
- UI：Leader 列表顶部秘书 tab、boss room、全局会议列表、site 展示、Settings → Secretary、onboarding 8 步、@secretary；
- 测试：D6 §15 的 M7 用例已落地并验证（E2E 29/29 passed；旧 21 条按新 IA 重写/扩展 + M7 用例）；验收清单见 [M7](../stage4/M7-secretary.md)；M6+M7 已随 Stage 4 验收通过（2026-12-17）。
