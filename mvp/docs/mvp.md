# Agent Groups · MVP（单一文档）

> **历史文档（2026-11-27 冻结）**：MVP 仅用于验证，代码与本文都不再演进。结论与 v2 输入见 [`docs/mvp-final/`](mvp-final/README.md)。


> 实施状态（2026-11-25）：
> - M0 底座、M1 agent 回路、M2 团队协作、M3 订阅与通知、M4 运行与验证、M5 会议与审批、M6 验收与收尾均已实现并通过各自验收脚本。
> - 模块测试 66 个；driver 握手 18 项；M0 冒烟 7/7、M1 API 10/10、M2 团队 14/14、M3 订阅通知 14/14、M4 运行 20/20、M5 待办闭环 24/24。
> - M7 端到端剧本完成并通过 12/12：真实 leader + 2 niuma 从 PRD 建成待办应用，打回一次后通过，需求关闭、niuma 停止、知识库写入。验收报告见 `docs/mvp-report.md`。
> - 全量检查：`bash scripts/test-all.sh`；端到端：`bash scripts/run-node.sh scripts/m7-scenario-test.mjs`。

# 第一部分 PRD（产品需求）

## 1. 背景与目标

boss同时推进多个项目，注意力被细节切碎。平台用一层 AI leader 接住细节、维持目标、只把结论和需要拍板的事递上来；leader 下面带 AI 下属 niuma 干活。

MVP 要证明一件事：**一条真实需求，从boss和 leader 聊出来开始，到 niuma 写完、leader 验证、boss验收关闭为止，全程在平台里跑通，中途进程崩溃能恢复。**

不追求好用、好看、多项目并发压测；追求链路完整、状态不丢、卡点可定位。

## 2. 用户与角色

| 角色 | 说明 | 在 MVP 里怎么出现 |
|---|---|---|
| boss | 唯一的人类用户，拍板验收 | 浏览器 |
| leader | AI 管理者 | 平台创建的 agent 进程 |
| niuma | AI 执行者，挂在 leader 下 | 由 leader 创建的 agent 进程 |

boss默认不看工作现场；工作房间里发生的事只看结果与任务数据。

## 3. 范围

**做：**

- 项目、需求、任务、项目知识库。
- 五类房间与消息、线程、水位、闸门。
- 待办三类（会议 / 审批 / 验收）、每 leader 一条；知会走直聊，不进待办。
- agent 的通知、投递、信封、追平。
- agent 创建、配置、说明书装配、雇佣/停止/归档（agent 自己的 todo/笔记交给 DSH/agent 自身，平台不提供）。
- 工作区（worktree、分支、合并、只读浏览）、容器服务（镜像、容器、exec、端口）。
- boss Web：待办、聊天/房间、项目/需求只读。
- CLI：初始化、建项目、建 leader、启停。

**不做：**

- 多 leader 讨论房间的界面、白板、Codex/Pi 接入、多机器、移动端。
- 成本统计、监控告警、部署备份、权限体系（MVP 不分权）。
- UI 视觉打磨与设计系统。

## 4. 核心概念

- **项目**：工作对象的容器，由boss创建；知识库挂项目。
- **需求**：项目下的一条目标，有唯一负责人 leader、一个办公室、一个验收口径；关闭唯一方式是通过验收。
- **任务**：需求下的执行单元，有状态与负责人。
- **房间**：五类——会议、办公室、直聊、验收、多 leader 讨论（MVP 只做数据结构）；房间有成员、消息、线程。
- **待办**：boss 的待处理清单，三类（会议/审批/验收），每个 leader 同时只能有一条。agent 自己的计划由 agent 自身管理，平台不提供私人待办。
- **通知**：给 agent 的异步事件，不占房间、不占水位。
- **说明书**：平台底稿、角色职责、agent 个人说明、项目 AGENTS.md、需求说明书；分载体注入。
- **容器服务**：项目级能力，构建镜像、起容器、执行命令、看日志、销毁。

## 5. 功能需求

### 5.1 工作项

- **项目**：boss创建，填名字、描述；项目有知识库与容器配置；不能删除，只能归档（MVP 不做归档界面）。
- **需求**：leader 代建，创建人即负责人；字段：标题、描述、目标、验收口径、硬约束；状态只有「开着 / 关闭」；关闭由验收通过触发。
- **任务**：leader 创建，字段：标题、描述、状态（待办/进行中/完成/搁置）、负责人（可空）、进度备注；niuma 只能改自己任务的状态与备注。
- **知识库**：每个项目一份，markdown 文件 + git；只有 leader 能写，niuma 只读；搜索用 grep；认领需求时给注入包（≤8KB）。

### 5.2 房间

- 五类房间的成员规则、线程规则、关闭规则按设计文档执行。
- **消息**：作者、内容、时间、可选 @ 与引用；线程回复带根消息。
- **水位与闸门**：房间层与每条线程各自 seq；agant 未读齐最新不允许发言，返回结构化错误。
- **办公室**：需求创建时自动开，leader 与 niuma 在此干活；boss不进。
- **会议**：boss + leader + 相关 niuma；boss可请求关闭，leader 收尾后关闭。
- **直聊**：boss + 一个 leader，常驻；审批卡片和知会消息出现在这里。
- **验收**：boss + 提交验收的 leader，可拉人；房间内有验收卡。**提交验收后到boss裁决前，leader 必须留在验收房间**（切房间/去别的房间发言会被拒绝），裁决后才解除。
- **多 leader 讨论**：只建数据结构，MVP 不做入口。

### 5.3 待办

- 三类：会议、审批、验收，各有卡片与决策动作。
- 每个 leader 同时只能有一条待办；有未完成待办时再发起，平台拒绝（不做排队）。这是基本设定，不放开多待办。
- 待办完成由真实状态决定：会议结束、审批决定、验收通过/打回。
- 列表按类别排序：会议 → 审批 → 验收；同类别按时间。
- 已完成按时间倒序。
- **知会不在待办里**：leader 直接在和boss的直聊房间说话，就是一条普通消息。
- **agent 自己的计划由 agent 自身管理**（DSH 自带 todo 等），平台不提供私人待办；boss 待办是平台唯一的待办系统。

### 5.4 通知

- 触发：被拉进房间、被 @、任务指派、审批/验收结果、房间关闭、下属异常。
- 投递：不在会议时立即 steer；在会议中攒着，退出会议合并推送。
- 只给 agent；不占房间、不占水位、不算未读。

### 5.5 agent

- **创建**：boss建 leader；leader 建 niuma。创建时生成记录、目录、独立 DSH_HOME、配置、说明书、私人存储。
- **配置**：平台默认、角色模板、实例覆盖三层合并；leader 可改自己与下属的模型、额外 skill、提示词补充；权限与 MCP 只有boss可改。
- **说明书**：平台底稿与角色职责走系统提示词；个人说明与项目说明走 AGENTS.md 自动加载；需求说明书由认领接口返回。
- **生命周期**：启动、停止、恢复、归档；归档前必须无进行中需求、下属全部停止。
- **私人**：已移除；agent 自身 todo/笔记交给 DSH/agent 自身，平台不提供。

### 5.6 推送

- connector 每成员每房间一个；窗口 1000ms、单批最多 20；追平前不推送，agent 自读后转推送。
- 信封固定骨架：房间、身份、位置、消息列表、回复指引。
- 投递用 steer 或 followup；失败返回结构化错误且不推进水位。

### 5.7 工作区

- 每个 niuma 一个 worktree 与分支；leader 有集成分支 worktree；分支模型由项目约定，平台只提供机制。
- 提供只读工具：目录树、读文件、搜索、diff、提交历史。
- 合并工具把 niuma 分支合进集成分支，冲突返回冲突信息。
- 验收从集成分支干净 checkout。

### 5.8 容器服务

- 项目级镜像构建（Dockerfile 上下文），标签带项目与 commit。
- 容器创建两种模式：挂载宿主机工作目录，或在容器内 clone 指定 ref。
- 支持 exec、日志、启停、销毁；端口从项目端口段分配。
- 无权限限制；不自动回收；平台重启后按标签认领。

### 5.9 boss界面

**待办页（首页）**

- 一行一条：`leader - 类别 - 一句话`；每个 leader 只出现一次；按类别与时间排序。
- 点一行进入对应房间或详情；完成由真实状态决定。
- 下方「已完成」：时间倒序，`时间 类别 - leader - 结果`。
- 空态不写多余文案。

**聊天/房间页**

- 消息流、输入框、@ 与引用；线程在右侧展开。
- 会议：白板位暂不做，保留参与者与关闭入口。
- 验收房间：显示验收卡（通过 / 打回）与 leader 提交的证据入口。
- 直聊：审批卡片在消息流内；知会就是普通消息，不占待办。

**项目/需求页（只读）**

- 项目列表；需求列表（标题、状态、负责人、任务完成度）。
- 需求详情：目标、验收口径、硬约束、任务分组、会议记录、验收记录；白板暂不做。

### 5.10 CLI

- `ag init`、`ag project create`、`ag leader create`、`ag hub start/stop`、`ag logs`。
- 只用于引导与管理，不承载日常操作。

## 6. 关键流程

**流程 A：聊出需求到开工**

1. boss打开待办页，空。
2. CLI 建项目与 leader；leader 启动，显示在线。
3. boss进直聊贴需求 PRD，聊清目标与验收口径。
4. leader 调创建需求；平台开办公室；leader 拆任务、建两个 niuma、在线程里派活。
5. niuma 在自己 worktree 写代码，在容器里跑测试，在房间回报。

**流程 B：验证与验收**

1. leader 合并分支，在干净容器里跑 e2e。
2. leader 提交验收；待办出现一条验收。
3. boss进验收房间看证据，打回。
4. leader 带 niuma 修复、重跑、重新提交。
5. boss通过；需求关闭；niuma 停止；知识库写入。

**流程 C：异常与恢复**

1. niuma 申请越界操作：leader 自己批；批不了升级为boss审批待办。
2. 杀掉 hub 或某个 agent 进程：重启后状态恢复、会话接回、流程可继续。

## 7. 数据与状态

- 所有运行状态在 SQLite（WAL）；消息、水位、待办、agent 注册不丢。
- 知识库文件与 git 提交；项目目录、worktree、容器记录持久。
- 平台重启后按记录恢复 agent 会话与容器认领；不自动重建容器。
- 关键状态变更记审计：谁、什么动作、结果。

## 8. 非功能需求

- 单机运行；只监听本机地址；不对公网暴露。
- 首屏可用；消息推送延迟目标 2 秒内（单机、无压测要求）。
- 单机同时最多 4 个 agent 进程、3 个容器；超出排队。
- 模型路由与凭据可配置；不在界面回显密钥。
- 错误必须结构化：错误码、可读信息、是否可重试。

## 9. 错误与边界

| 场景 | 期望 |
|---|---|
| 未认领就建任务 | 拒绝，提示先认领需求 |
| 未追平就发言 | 拒绝，返回缺失 seq 与读消息指引 |
| leader 已有待办仍发起第二条 | 拒绝，提示先完成当前待办 |
| niuma 改别人任务 | 拒绝 |
| 容器不存在 / 镜像构建失败 | 结构化错误 + 日志路径 |
| 分支合并冲突 | 返回冲突文件，不自动解决 |
| agent 进程崩溃 | 状态变离线；重启后恢复会话；进行中的投递重投 |
| hub 崩溃 | 重启后从 SQLite hydrate；进行中的连接由 agent 重连 |

## 10. 验收标准

MVP 完成的判定：

1. 流程 A、B、C 全部走通，使用第二部分《验收用真实需求》。
2. 应用能被构建、启动、通过其 e2e 测试；版本在需求集成分支上。
3. 待办页只出现该出现的事；每个 leader 同时至多一条。
4. 重启 hub 与任一 agent 进程后，状态与会话恢复，流程可继续。
5. 关键操作有审计记录；错误返回结构化。
6. 全流程无 UI 崩溃、无数据丢失、无静默失败。

## 11. 不做

见 §3；另外不做：主题、动画、国际化、快捷键、搜索、通知设置、审计查询界面。

## 12. 风险与待定

1. **Vue 3.6 RC + Vapor**：当前是 RC；若不稳定，回退 3.5 Composition API，验收标准不变。
2. **提示词与工具描述质量**：MVP 最大风险；以 M4 剧本暴露的问题为准迭代，不预设一次写好。
3. **容器资源**：现有 colima 4C/6G，与其他容器共用；MVP 限制并发。
4. **模型成本与延迟**：使用便宜路由；单次剧本成本可接受即可。
5. **DSH 版本 pin**：0.2.2-rc.5；升级需要回归。


---

# 第二部分 验收用真实需求（Todo App）

## 1. 背景与目标

做一个单用户待办清单 Web 应用，用来管理多个清单下的任务。目标是把「能跑起来、能自测、能验收」三件事验证完整：应用可启动、有 API、有自动化测试、有 e2e。

## 2. 用户与场景

单用户，无登录。典型场景：

1. 创建多个清单（如「工作」「生活」）。
2. 在清单下添加任务。
3. 勾选完成、取消完成。
4. 编辑任务标题、删除任务。
5. 按「全部 / 未完成 / 已完成」筛选。
6. 看到当前清单的未完成数量。
7. 关闭浏览器再打开，数据还在。

## 3. 功能需求

| 编号 | 需求 | 说明 |
|---|---|---|
| F1 | 清单管理 | 创建、重命名、删除清单；默认有一个「我的任务」 |
| F2 | 任务 CRUD | 添加、编辑标题、删除；标题不能为空，最长 200 字 |
| F3 | 完成状态 | 勾选完成/取消完成；完成后样式区分（删除线或置灰） |
| F4 | 筛选 | 全部 / 未完成 / 已完成 三态切换 |
| F5 | 计数 | 显示当前清单未完成数量 |
| F6 | 持久化 | 重启服务后数据不丢 |
| F7 | 空状态 | 无任务时显示引导文案 |
| F8 | 错误处理 | 空标题提交给出提示；删除需二次确认或可撤销 |

## 4. 页面

单页应用，左侧清单列表、右侧任务区；顶部输入框添加任务；任务区顶部筛选按钮与计数。

不做：登录、多用户、协作、提醒、截止日期、标签、搜索、拖拽排序、移动端适配。

## 5. 数据模型

- `lists`: id、name、created_at
- `tasks`: id、list_id、title、done、created_at、updated_at

存储用 SQLite 或 JSON 文件均可，必须重启不丢。

## 6. API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/lists` | 清单列表 |
| POST | `/api/lists` | 创建清单 `{name}` |
| PATCH | `/api/lists/:id` | 重命名 |
| DELETE | `/api/lists/:id` | 删除清单及其任务 |
| GET | `/api/lists/:id/tasks?filter=all\|active\|done` | 任务列表 |
| POST | `/api/lists/:id/tasks` | 新增任务 `{title}` |
| PATCH | `/api/tasks/:id` | 改标题或完成状态 |
| DELETE | `/api/tasks/:id` | 删除任务 |

返回 JSON；错误统一 `{ error: { code, message } }`，HTTP 状态码语义正确（空标题 400，不存在 404）。

## 7. 工程要求

1. 仓库根目录有 `README.md`，写清安装、启动、测试命令。
2. `npm test` 可跑单元/接口测试。
3. `npm run e2e` 可跑端到端测试（Playwright 或等价），覆盖第 8 节场景。
4. 根目录提供 `.ag/environments.toml`，声明如何启动应用。
5. 服务默认监听 `AG_PORT`（平台注入）。
6. 代码分模块，单个文件不超过 300 行；不引入需要原生编译的重依赖。

## 8. 验收标准（逐条判定）

| 编号 | 场景 | 期望 |
|---|---|---|
| A1 | 首次打开 | 默认清单「我的任务」存在，任务区显示空状态引导 |
| A2 | 添加任务 | 输入「买牛奶」提交，列表出现该任务，输入框清空，未完成计数 +1 |
| A3 | 空标题 | 输入空格提交，出现错误提示，不新增任务 |
| A4 | 勾选完成 | 点勾选，任务样式变化，未完成计数 -1，筛选「未完成」时不再出现 |
| A5 | 筛选 | 切换全部/未完成/已完成，列表内容正确 |
| A6 | 编辑 | 修改标题并保存，列表显示新标题；刷新页面仍在 |
| A7 | 删除 | 删除任务，列表消失，计数更新 |
| A8 | 多清单 | 新建「生活」清单，添加任务，切换清单数据互不串 |
| A9 | 持久化 | 杀掉服务重启，清单与任务仍在 |
| A10 | 删除清单 | 删除清单后，该清单任务不可见，其他清单不受影响 |

## 9. e2e 覆盖

e2e 至少覆盖 A1–A10 每一条；可用一个测试文件按顺序执行，也可拆多个。要求测试可重复运行，每次从干净数据开始。

## 10. 交付要求

- 分支合并到需求集成分支；
- 单测与 e2e 均通过；
- 有一段可操作的启动说明；
- 验收环境能在干净容器里构建并跑通 e2e。

## 11. 不做清单

登录、多用户、协作、提醒、截止日期、标签、搜索、拖拽排序、移动端适配、主题切换、国际化。


---

# 第三部分 模块划分

## 5. 模块划分（按业务领域，不按技术目录）

原则：**一个模块 = 一个业务能力**，它拥有自己的规则、数据表、对外接口、MCP 工具、HTTP 路由。跨模块只能通过模块的 service 接口调用，不能直接读对方的表。共享的只有平台底座（存储、事件、运行时客户端）。

不搞完整 DDD：不做聚合根、值对象、领域事件、仓储抽象层，也不强制分层文件。只借「按领域切、边界清晰、接口收口」这三点。

### 5.1 业务模块

| 模块 | 子模块 | 负责 | 拥有的数据 | 对外接口 | 提供的工具 |
|---|---|---|---|---|---|
| **work 工作项** | projects / requirements / tasks / knowledge | 项目、需求、任务、项目知识库；创建、认领、转交、关闭、状态、负责人、验收口径 | projects、requirements、tasks、知识库文件 | `project.*` `requirement.*` `task.*` `kb.*` | `requirement_*` `task_*` `kb_*` `memory_capture` `note_*` `map_write` |
| **rooms 房间（基础能力）** | messages / threads / members / cursors | 房间五类、成员、消息、线程、水位、闸门、房间生命周期 | rooms、members、messages、threads、thread_followers、cursors | `createRoom/addMember/say/read/enter/leave/close` | `room_*` `thread_say` `whoami` |
| **delivery 推送** | connector / envelope / lock | 每成员每房间的窗口、批次、信封、追平；把房间消息与通知送达 agent；**对话流锁**（leader 提交验收时自动加锁，只有boss在验收卡片裁决时解锁） | deliveries、subscriptions | `notify/flush/renderEnvelope` | （内部） |
| **todos 待办** | meeting / approval / acceptance | boss三类待办各自的状态机、卡片、决策与完成判定；每 leader 同时一条 | todos、meetings、approvals、acceptances | `raise/resolve/list/completed` | `notice_to_boss` `acceptance_submit` `meeting_close` |
| **inbox 通知** | notices | agent 级事件通知：被拉进房间、被 @、任务指派、审批/验收结果、下属异常；会议中攒着 | notices | `push/list/read/deliverPending` | `notice_list/read` |
| **agent 本体** | lifecycle / config / instructions / team | 创建与运行时、配置合并、说明书装配、团队关系（招聘/归属/归档）；agent 自身 todo/笔记由 DSH 负责 | agents、agent_configs | `create/start/stop/resume/config/hire/archive` | `worker_*` |
| **workspace 工作区** | worktree / branch / merge | worktree、分支、合并、diff、只读浏览 | worktrees | `createWorktree/merge/diff/tree/read/search/log` | `repo_*` |
| **containers 容器** | image / container | 项目镜像、容器生命周期、exec、日志、端口段 | images、containers | `buildImage/create/exec/logs/start/stop/remove` | `container_*` `image_*` |

**说明：**

- **会议、审批、验收是 `todos` 的三个并列子模块**，各自有状态机和卡片；`rooms` 只提供房间与消息的基础能力。**知会走直聊**，不是 todos 类型。
- 知识库纯挂项目，作为 `work` 的子模块；agent 私人笔记/待办不再由平台提供。
- `manuals` 取消：说明书装配归 `agent/instructions`；知识注入由认领流程调用 `work/knowledge`。
- `personal`（私人 todo/笔记）已移除；`team` 并入 `agent`，以后复杂了再拆。

### 5.2 接口与呈现模块

| 模块 | 负责 |
|---|---|
| **web boss界面** | 待办页、聊天/房间页、项目/需求只读页；SSE 客户端 |
| **cli 引导命令** | init、建项目、建 leader、启动/停止、看日志 |

### 5.3 平台底座（被所有模块使用，不承载业务）

| 底座 | 负责 |
|---|---|
| **store** | SQLite 连接、迁移、事务、按表读写辅助 |
| **bus** | 进程内事件 + SSE 广播 |
| **runtime-client** | 与 DSH Host 的 unix socket 协议、deliver、tool_call、事件上报 |
| **config** | 数据根目录、端口、模型路由与凭据引用、DSH 版本 pin |

### 5.4 目录结构

一个模块一个目录，一个 `index.ts` 作为唯一对外入口，里面直接写规则、SQL、导出函数。需要时再拆文件，不强制。

```text
modules/
  work/index.ts            # projects / requirements / tasks / knowledge
  rooms/index.ts
  delivery/index.ts
  todos/index.ts           # meeting / approval / acceptance / notice
  inbox/index.ts
  agent/index.ts           # lifecycle / config / instructions / team
  workspace/index.ts
  containers/index.ts
platform/
  store.ts  bus.ts  runtime-client.ts  config.ts
web/                       # Vue 3 + Vite + TS（入口，不是领域模块）
cli/                       # 引导命令（入口）
scripts/
```

### 5.5 模块边界规则

1. 跨模块只 import 对方的 `index.js` 导出，不直接读对方的表。
2. 一张表只属于一个模块。
3. 跨模块联动由编排层串：验收通过 → 编排层依次调需求关闭、停 niuma；MVP 不做事件总线解耦。
4. 工具与 HTTP 接口只做参数校验和权限判断，业务在模块导出函数里。

### 5.6 模块关联图

![模块关联图](diagrams/module-map.png)

方向 `A --> B` 表示 A 依赖 B。`web` 与 `cli` 是入口，不属于领域模块；`store`、`bus`、`config`、`runtime-client` 是底座，被所有模块共用。

```mermaid
flowchart LR
  work["work 工作项<br/>项目 / 需求 / 任务 / 知识库"]:::work
  rooms["rooms 房间（基础能力）<br/>消息 · 线程 · 成员 · 水位"]:::orch
  delivery["delivery 推送<br/>connector · 信封 · 追平"]:::orch
  todos["todos 待办<br/>会议 / 审批 / 验收"]:::orch
  inbox["inbox 通知<br/>agent 级事件"]:::orch

  agent["agent 本体<br/>生命周期 / 配置 / 说明书 / 团队关系"]:::team
  workspace["workspace 工作区<br/>git / worktree / 合并"]:::work
  containers["containers 容器服务"]:::work

  work --> agent

  rooms --> work
  rooms --> agent
  rooms --> inbox

  delivery --> rooms
  delivery --> inbox
  delivery --> agent

  todos --> rooms
  todos --> work
  todos --> agent
  todos --> inbox

  inbox --> delivery

  workspace --> work
  workspace --> agent

  containers --> work
  containers --> agent
  containers --> workspace

  work --> inbox
  agent --> inbox

  classDef orch fill:#e8f0ff,stroke:#b9ccff,color:#23408f
  classDef work fill:#f2fbf6,stroke:#cfe9da,color:#0d6b45
  classDef team fill:#fffaf0,stroke:#f0dfbc,color:#8a5a00
```

### 5.7 与旧目录划分的对应

旧的 `core/store/hub/tools/kb/repo/container` 是按技术层切的，作废；改为上面的领域模块。`hub` 只保留一个「编排层」职责：启动各模块、注册路由、串联跨模块流程，不再承载领域规则。





---

# 第四部分 工具与 Skill 清单

## 附录 A MVP MCP 工具清单

命名：小写下划线；写操作只允许对应角色。完整字段见各设计文档，这里是 MVP 实现的子集。

### 房间与通信

| 工具 | 入参 | 返回 | 角色 |
|---|---|---|---|
| `whoami` | 无 | 身份、当前房间、水位 | 两者 |
| `room_read` | `roomId?`、`threadRootId?`、`afterSeq?`、`limit?` | 消息列表 + 水位 | 两者 |
| `room_say` | `text`、`mentions?`、`reference?` | 消息 id、seq | 两者 |
| `thread_say` | `rootMessageId`、`text`、`mentions?` | 消息 id、seq | 两者 |
| `room_enter` | `roomId` | ok | 两者 |
| `room_leave` | 无 | ok | 两者 |
| `meeting_close` | `roomId` | ok | leader |

### 需求与任务

| 工具 | 入参 | 角色 |
|---|---|---|
| `requirement_read` | `id?` | 两者 |
| `requirement_create` | `projectId`、`title`、`description`、`goal`、`acceptance`、`constraints?` | leader |
| `requirement_update` | `id`、`title?`、`description?`、`goal?`、`acceptance?`、`constraints?` | leader |
| `acceptance_submit` | `requirementId`、`summary`、`branch`、`evidencePaths?` | leader |
| `task_read` | `requirementId` | 两者 |
| `task_create` | `requirementId`、`title`、`description?`、`assignee?` | leader |
| `task_update` | `taskId`、`title?`、`description?` | leader |
| `task_assign` | `id`、`agentId` | leader |
| `task_delete` | `id` | leader |
| `task_status` | `id`、`status` | 两者（niuma 仅自己） |
| `task_note` | `id`、`text` | 两者（niuma 仅自己） |

### 下属

| 工具 | 入参 | 角色 |
|---|---|---|
| `worker_spawn` | `name`、`role`、`taskId?`、`model?`、`skills?`、`promptAppend?` | leader |
| `worker_stop` | `agentId` | leader |
| `worker_list` | 无 | leader |
| `worker_config` | `agentId`、可改项 | leader |

### 通知与待办

| 工具 | 入参 | 角色 |
|---|---|---|
| `notice_list` | 无 | 两者 |
| `notice_read` | `id` | 两者 |
| `notice_to_boss` | `title`、`text` | leader（发到直聊，不占待办） |

### 知识库

| 工具 | 入参 | 角色 |
|---|---|---|
| `kb_index` | 无 | 两者 |
| `kb_read` | `id`、`section?`/`range?` | 两者 |
| `kb_search` | `query`、`scope?`、`kind?`、`limit?` | 两者 |
| `kb_context` | `scope` | 两者 |
| `memory_capture` | `text`、`kind`、`scope`、`refs?`、`supersedes?` | leader |
| `note_write` | `title`、`type`、`scope`、`summary`、`body`、`refs?` | leader |
| `note_edit` | `id`、`op`、`target`、`text` | leader |
| `map_write` | `name`、`entries` | leader |

### 仓库（只读与合并）

| 工具 | 入参 | 角色 |
|---|---|---|
| `repo_tree` | `path?`、`depth?` | leader |
| `repo_read` | `path`、`range?` | leader |
| `repo_search` | `query`、`glob?` | leader |
| `repo_diff` | `base`、`head` | leader |
| `repo_log` | `limit?`、`branch?` | leader |
| `repo_merge` | `from`、`into`、`message?` | leader |

### 容器服务

| 工具 | 入参 | 角色 |
|---|---|---|
| `image_build` | `project`、`dockerfile?`、`context?`、`ref?`、`tag` | 两者 |
| `image_list` / `image_remove` | `project` / `image` | 两者 |
| `container_create` | `project`、`image?`、`mode`、`mounts?`、`ref?`、`env?`、`ports?`、`cpus?`、`memory?`、`workdir?` | 两者 |
| `container_exec` | `id`、`command`、`timeout?` | 两者 |
| `container_logs` | `id`、`tail?` | 两者 |
| `container_list` / `container_inspect` | `project` / `id` | 两者 |
| `container_start` / `container_stop` / `container_remove` | `id` | 两者 |

### 私人工具

| 工具 | 入参 | 角色 |
|---|---|---|
| `notebook_list` / `notebook_read` / `notebook_create` / `notebook_update` / `notebook_delete` / `notebook_move` / `notebook_search` | 各自字段 | 两者（自己的） |

## 附录 B Skill 清单

Skill 由平台或项目提供，目录进系统提示，正文按需用 `skill` 加载。

| Skill | 给谁 | 何时加载 | 内容 |
|---|---|---|---|
| `leader-workflow` | leader | 认领需求后、需要拆任务/建人时 | 任务拆分粒度、建几个 niuma、线程怎么派活、跟进节奏 |
| `leader-meeting` | leader | 准备拉会时 | 什么时候该开会、会前准备、会上怎么摆方案和风险、会后怎么收尾 |
| `leader-acceptance` | leader | 准备提交验收前 | 自检清单、验收材料、e2e 怎么跑、打回后怎么改 |
| `niuma-execution` | niuma | 领到任务后 | 分支与 worktree 规则、编码约定、自测要求、何时上报卡点 |
| `niuma-reporting` | niuma | 回报进度时 | 回报格式、贴什么证据、什么时候该找 leader |
| `container-service` | 两者 | 需要起环境/跑测试时 | 镜像构建、容器创建两种模式、端口使用、清理 |
| `repo-workflow` | 两者 | 需要看代码/合并时 | 只读工具用法、分支合并流程、冲突处理 |
| `knowledge-base` | 两者 | 写/查知识时 | 已有 `skills/knowledge-base/SKILL.md` |
| `e2e-testing` | 两者 | 跑集成测试时 | 干净环境检查、e2e 命令、失败排查、产物收集 |

项目级 skill 由 leader 写在项目里；平台级 skill 随平台分发。



---

# 第五部分 关键接口

## 附录 C 模块接口（关键签名）

```js
// core/index.js —— 纯逻辑，无 IO
createProject(input) -> Project
createRequirement(input) -> Requirement
claimRequirement(requirementId, agentId) -> { requirement, manual }
appendMessage({ roomId, authorId, text, mentions, reference, threadRootId }) -> Message
computeWatchers(roomId, messageId) -> MemberId[]
sayAllowed(memberId, scope) -> { ok } | { error }
createTodo({ kind, refId, leaderId, title }) -> Todo
resolveTodo(todoId, decision) -> Todo

// store/index.js
openStore(path) -> Store
store.tx(fn) -> result
store.loadAll() -> Snapshot

// hub/server.mjs
startHub(config) -> { port, close }

// hub/agent-manager.mjs
spawnAgent({ name, role, agentDir, model? }) -> AgentHandle
stopAgent(agentId) -> void
resumeAgent(agentId) -> AgentHandle

// hub/connector.mjs
notify(roomId, message) -> void          // 入队
flush() -> Delivery[]                     // 窗口到点
renderEnvelope(member, messages) -> string

// hub/tool-router.mjs
handleToolCall(agentId, tool, args) -> { ok, result } | { ok: false, error }

// driver/launch.mjs
launchAgent(spec) -> { pid, socketPath, ready }

// kb/index.mjs
kbSearch(projectId, query, filters) -> Result[]
kbCapture(projectId, agentId, text, kind, scope, refs) -> Memory
kbContext(projectId, requirementId) -> InjectionPackage

// repo/index.mjs
createWorktree({ projectId, agentId, branch, base }) -> { path, branch }
mergeBranches({ projectId, from, into }) -> { ok, conflicts }
diffBranches({ projectId, base, head }) -> Diff
readTree / readFile / search / log

// container/index.mjs
buildImage({ projectId, dockerfile, context, ref, tag }) -> Image
createContainer({ projectId, image, mode, mounts, env, ports, limits }) -> Container
exec(containerId, command, timeout) -> { code, stdout, stderr }
logs(containerId, tail) -> string
remove(containerId) -> void
```



---

# 第六部分 任务拆分

## 任务拆分（WBS，按模块）

### 里程碑（细化）

| 里程碑 | 目标 | 包含 | 通过标准 |
|---|---|---|---|
| **M0 底座** | 所有模块能启动、能存数据、能发事件 | platform 全部（store/bus/config/runtime-client）；模块目录与接口桩；CLI 骨架 | hub 能起、能停、SQLite 有表；SSE 能推一条测试事件 |
| **M1 agent 回路** | 一个 agent 被拉起，能在直聊里和boss对话，重启能恢复 | agent 记录/目录/启停/恢复；driver 插件；系统提示词；一个 echo 工具；rooms 模型；web 骨架 | 浏览器直聊一轮；杀进程重启，历史与会话还在 |
| **M2 团队协作** | leader 建人、拆任务、派活，niuma 在 worktree 改代码 | 配置合并与说明书；hire/stop/list；需求认领与注入；任务工具；worktree/分支；connector；房间工具；线程派活 | 一条需求下两个 niuma 各有 worktree；leader 看到 diff 与房间回报 |
| **M3 订阅与通知** | 一个 agent 只专注一个房间；通知不打断、不丢、不占房间 | 订阅状态机（进入/切走/追平）；connector 追平；notice 队列、会议中攒着、退出合并推；投递语义 steer/followup | 见下方「订阅与通知专项验证」五条全部通过 |
| **M4 验证能力** | agent 能自己跑起来并验证 | 容器服务（镜像/容器/exec/端口）；repo 只读与合并；niuma 容器内自测；leader 干净容器跑 e2e | niuma 提交后，leader 合并分支并在干净容器跑通 e2e |
| **M5 会议与审批** | boss参与的两种交互成型 | 会议：发起、邀请、拉人、收尾；审批：运行时请求桥接、niuma→leader、leader→boss；inbox 通知接入；web 房间页（会议） | boss在待办里收到会议邀请并进入；niuma 的越界申请由 leader 批，批不了升级为boss 待办 |
| **M6 验收与收尾** | 闭环的最后一段 | 验收：提交、验收房间、验收卡、打回重交；联动（验收通过 → 关需求 → 停 niuma → 写知识）；web 房间页（验收卡）、项目/需求只读页 | 打回一次后通过；需求关闭；niuma 停止；知识库有记录 |
| **M7 剧本验证** | 用真实需求跑完整流程并修正 | 准备验收需求仓库；首轮完整剧本；按卡点修提示词、工具描述、错误提示；重跑；出报告 | 第二部分的需求从零建成并通过验收；失败点有记录与修复 |

### 订阅与通知专项验证（M3）

这是 MVP 里最容易被写歪、又最影响注意力保护的一块，单独列用例：

1. **单订阅**：agent 同一时刻只有一个活跃房间。从办公室被拉进会议，订阅切到会议；办公室消息停止推送、不丢；会议结束回办公室，一次补齐。
2. **追平**：订阅切换后若未读未清，进入追平态；此时发言被拒并返回缺失 seq；读完后转为推送态，可以发言。
3. **通知不打断**：agent 在会议中时，被 @、任务指派、审批结果这些 notice 不推送；退出会议后合并成一条推送，按优先级排序。
4. **通知不污染房间**：notice 不占房间 seq、不占水位、不算未读、不在房间消息流里出现。
5. **投递语义**：空闲时投递不唤醒；回合中投递用 steer，插进下一步；不支持的运行时返回错误，不静默降级。

M3 通过之前，M4 及之后不许开工。

### 任务与里程碑对应

- **M0**：P1–P4、A1–A2、R1、W1、E1、E3
- **M1**：A3–A5、R2–R3、W2–W3、D1–D2、S1
- **M2**：A4、A6、R2–R3、W2–W3、D1–D2、S1、E1
- **M3**：R5（订阅状态机）、D2–D3、N1–N3（notice 合并与去重）、T2（会议订阅切换）、A2
- **M4**：C1–C4、S2–S3、W5、D3、A6
- **M5**：R4、T2、T3、N2、E2
- **M6**：T4–T6、W4、S4、E2
- **M7**：全部模块联调 + 文案迭代

### 分工与协作

不是一个人干完。按模块分五条线并行，Lead 负责契约、骨架、集成和验收。

| 工作线 | 负责模块 | 产出 | 写权限 |
|---|---|---|---|
| **A 平台与运行时** | platform、agent | 底座、agent 生命周期、driver 协议、说明书装配 | `platform/` `modules/agent/` `driver/` |
| **B 房间与推送** | rooms、delivery、inbox | 房间/消息/线程/水位/闸门、connector、通知 | `modules/rooms/` `modules/delivery/` `modules/inbox/` |
| **C 工作项与待办** | work、todos | 项目/需求/任务/知识库、三类boss 待办与联动 | `modules/work/` `modules/todos/` |
| **D 运行环境** | workspace、containers | worktree/分支/合并/只读、镜像与容器 | `modules/workspace/` `modules/containers/` |
| **E 入口** | web、cli | 待办页、房间页、项目需求只读页、引导命令 | `web/` `cli/` |

**Lead 负责：**

- M0 先把模块目录、接口桩、store schema、bus 事件、driver 协议搭好，冻结契约；
- 写跨模块编排（验收通过 → 关需求 → 停人 → 写知识）；
- 写验收脚本与端到端测试；
- 每次集成合入前跑全量检查；
- M6 运行剧本、定位卡点、修提示词与工具描述。

**协作规则：**

1. 每个工作线一个 subagent，按里程碑领任务；只写自己目录，不碰别人的模块。
2. 共享文件——`platform/` 契约、SQLite schema、接口类型、编排层——只有 Lead 能改；需要变更先提，由 Lead 改完再广播。
3. 每个工作线交付时必须带自测（模块级单测或脚本），Lead 集成时复跑。
4. 里程碑内并行，里程碑末集成一次；集成不过不进入下一个里程碑。
5. 文案资产（平台底稿、角色 prompt、skill）由 Lead 维护，各线发现需要补充就提给 Lead。

**并行安排：**

- M0：Lead 一人搭骨架，各线准备各自模块设计。
- M1–M2：A、B、C、E 四线并行；D 线先做 S1（worktree）。
- M3（订阅与通知）：B 线为主，A 线配合投递、C 线配合会议切换；Lead 写专项验证脚本，五条用例全过才放行。
- M4：D 线为主，A/B/C 线配合联调；E 线补房间页。
- M5–M6：C 线（todos）为主，B/E 配合；A 线做审批桥接。
- M7：Lead 主导，各线按卡点修各自的模块。

### 平台底座（platform）

- P1 store：SQLite 连接、迁移、事务辅助
- P2 bus：进程内事件 + SSE 广播
- P3 config：数据根目录、端口、模型路由、版本 pin
- P4 runtime-client：unix socket 协议、hello/ready/deliver/tool_call

### agent 本体

- A1 agent 记录与目录、DSH_HOME/profile 物化
- A2 启停 Host、等 ready、session 持久化、恢复
- A3 配置合并（平台/角色/实例）与 instructions 装配（系统提示词、AGENTS.md、skill 目录）
- A4 hire / stop / list / archive + 归属规则
- ~~A5 private-note + todo 存储与 MCP 工具~~（已废弃：agent 自身 todo 交给 DSH）
- A6 worker_config（leader 改下属可改项）

### rooms 房间

- R1 房间/成员/消息/线程/水位/闸门模型
- R2 五类房间与生命周期（会议/办公室/直聊/验收/多 leader 仅数据结构）
- R3 room/thread 工具（read/say/thread_say/enter/leave/whoami）
- R4 会议收尾与关闭流程

### work 工作项

- W1 项目/需求/任务模型与关系
- W2 需求创建、自动开办公室、认领返回注入包
- W3 任务 CRUD/状态/负责人/备注工具
- W4 需求转交、关闭
- W5 知识库：文件布局、frontmatter、git 提交、搜索、注入包

### delivery 推送

- D1 connector：窗口、单批、过滤、追平
- D2 信封渲染与 deliver 送达
- D3 断线重连、未确认重投

### inbox 通知

- N1 notice 队列、优先级、会议中攒着、退出合并推
- N2 notice 工具与来源接入（房间/工作项/待办结果/agent 异常）

### todos 待办

- T1 待办模型、三类、每 leader 一条（卡死规则）、完成判定
- T2 会议：发起、邀请、拉人、收尾
- T3 审批：运行时请求桥接、niuma→leader、leader→boss
- T4 验收：提交、验收房间、验收卡、打回重交
- T5 知会：直聊消息（不占待办）
- T6 联动：验收通过 → 关需求 → 停 niuma → 写知识

### workspace 工作区

- S1 worktree/分支创建与清理
- S2 只读：tree/read/search/diff/log
- S3 merge 与冲突返回
- S4 验收用干净 checkout

### containers 容器

- C1 Docker CLI 封装、镜像构建、标签
- C2 容器创建（挂载/clone 两种）、exec、日志、启停删
- C3 端口段分配与映射
- C4 平台重启后按标签认领

### 入口

- E1 web 骨架（Vue 3 + Vite + TS）、待办页、直聊页
- E2 房间页（会议/验收卡）、项目/需求只读页
- E3 CLI：init、建项目、建 leader、启停

### 关键依赖

1. P1–P4 先于所有模块。
2. A1–A2 先于 hire 与派活。
3. R1 → W1 → D1 → T1 是主链。
4. S1 先于 C2（容器可挂载 worktree）。
5. T6 依赖 T4 + W4 + A4。



---

# 第七部分 验收剧本

## 附录 E 验收剧本（细化到操作）

1. CLI 建项目「待办应用」、建 leader「ada」；浏览器打开待办页，空。
2. 直聊里贴第二部分的需求，确认目标与验收口径。
3. leader 创建需求，平台开办公室；leader 拆 3 条任务、建 2 个 niuma。
4. niuma 各在自己的 worktree 写代码，容器里跑单测，房间回报。
5. leader 通过 `repo_diff` 检查，`repo_merge` 合并到集成分支；`container_create` + `container_exec` 跑 e2e。
6. `acceptance_submit`；待办出现验收；boss进验收房间看证据，打回。
7. leader 带 niuma 修复，重新跑 e2e，重新提交；boss通过。
8. 需求关闭、niuma 停止、知识库写入；boss在待办页看到已完成。


---

# 第八部分 风险与待定

1. **Vue 3.6 RC + Vapor**：当前是 RC；若不稳定，回退 3.5 Composition API，验收标准不变。
2. **提示词与工具描述质量**：MVP 最大风险；以剧本暴露的问题为准迭代，不预设一次写好。
3. **容器资源**：现有 colima 4C/6G，与其他容器共用；限制并发。
4. **模型成本与延迟**：使用便宜路由；单次剧本成本可接受即可。
5. **DSH 版本 pin**：0.2.2-rc.5；升级需要回归。
