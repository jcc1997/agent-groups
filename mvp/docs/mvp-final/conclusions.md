# Agent Groups MVP 报告

> 本文是 **MVP 阶段唯一参考文档**：从「完全不了解这个项目」开始，读完应知道我们在做什么、MVP 做了什么、验证了什么、结论是什么、后续大致怎么走。
> 历史设计稿 [`docs/mvp.md`](../mvp.md) 仅作存档，不再维护；本文与 [`v2-inputs.md`](v2-inputs.md)、[`../../../docs/roadmap-v2.md`](../../../docs/roadmap-v2.md) 共同构成 MVP 收口。

- 阶段：MVP（验证原型）
- 状态：已冻结（2026-11-27）
- 验证周期：2026-11-25 → 2026-11-27
- 代码位置：当前目录（无 git 历史，作为目录快照保留）

---

## 目录

- [0. 摘要](#0-摘要)
- [1. 我们在做什么](#1-我们在做什么)
- [2. MVP 范围](#2-mvp-范围)
- [3. 产品结构（PRD）](#3-产品结构prd)
- [4. 系统结构](#4-系统结构)
- [5. MVP 实际交付](#5-mvp-实际交付)
- [6. 验证](#6-验证)
- [7. 可复用资产 / 不保留](#7-可复用资产--不保留)
- [8. 对后续的输入](#8-对后续的输入)
- [9. 术语表](#9-术语表)
- [10. 证据索引](#10-证据索引)
- [11. 附录 A：MVP 文档地图](#11-附录-amvp-文档地图)
- [12. 附录 B：设计文档要点](#12-附录-b设计文档要点)

---

## 0. 摘要

**我们在做什么**

Agent Groups 是一个单机平台：一个人类 boss 带着 AI leader 和 AI niuma（下属）做项目。boss 只给目标和决策；leader 承接目标、组织团队、对结果负责；niuma 执行具体任务。三方通过房间沟通，平台提供项目、需求、任务、房间、工作区、容器、知识库、验收等工具。核心不是 AI 更强，而是把 boss 的注意力从「持续监控」变成「离散决策」。

**MVP 要验证什么**

一条真实需求，从 boss 和 leader 聊出来开始，到 niuma 写完、leader 验证、boss 验收关闭为止，全程在平台里跑通，中途进程崩溃能恢复。

**MVP 实际做了什么**

完成了 M0–M7 八个里程碑：底座、agent 回路、团队协作、订阅通知、运行与验证、会议审批、验收收尾、端到端剧本；实现了 8 个领域模块、48 个平台工具、8 个 skill、Web/CLI 入口，以及运行记录、指标、记忆 curator、健康检查等能力。

**验证结论**

- 核心链路成立：需求 → 任务 → 房间交付 → 独立验证 → 验收 → 关闭，可完整跑通；
- 角色模型成立：leader 能拆解、管理、拒绝、汇报，niuma 能独立开发/验证；
- 「平台提供工具而不是约束工作流」成立：agent 会自发使用线程、换人、分波交付；
- 记忆必须作为上下文注入，不能只做「可调用工具」：知识库写得多、读得少；
- 可观测性、记忆维护、agent 生命周期、安装分发是真实产品必须重新做的工程问题。

**后续方向**

MVP 代码冻结，不作为产品基础。真实产品从产品定义重新开始，按 Stage 1–5 推进（产品定义 → 架构选型 → 工程底座 → 按里程碑重建 → 真实使用发布）。

---

## 1. 我们在做什么

### 1.1 背景：boss 的注意力问题

> 本节是对外叙事文档 [`docs/article-why-agent-groups.md`](../article-why-agent-groups.md) 的压缩版；原文更完整，建议一并阅读。

这个产品要解决的核心问题，不是「AI 不够强」，而是 **boss 的注意力被切碎**。

一个人同时推多个项目时，每个项目都要他拍板，但每个项目的细节不该由他盯。现实是这两件事经常混在一起：项目一多，每天面对的是几十条未读消息、几份要看的报告、几个 AI 任务的进度，以及一堆「这个要不要做、那个先做哪个」。它们看起来都值得看一眼，但真正需要 boss 的，可能只有三四件。

细节不是免费的。细节看多了，就没有精力做判断；而判断才是只有人能做的事。人的注意力半径也有限——同时能认真关注的事大概就三件，超过之后不是「顺便看看」，而是不断切换、不断重新捡起上下文，每切换一次就丢掉一次状态。

**AI 让这件事变得更糟，而不是更好。** 每多一个 AI 工具、多一个 agent，就多一条要 boss 盯的信息流。boss 变成了所有 agent 的上下文交换机：同一段背景要讲五遍；不同 agent 对同一个目标的理解不一致；它们各自干得挺热闹，但没人替 boss 看「方向对不对」。最后 boss 还是得自己检查、自己拼结论、自己记哪件事到哪一步。

过程中真实发生的是三类错位：

- **该暴露的没暴露**：关键技术结论其实是错的，或者只是「看起来通了」，隔了很久才被翻出来；风险早期该摆到台面上，却没有。
- **不该暴露的暴露了**：汇报里出现大量内部术语、文档原文、验证项编号、实现细节；写的人默认 boss 知道，实际上 boss 不知道，也不需要知道。
- **错误地预设 boss 知道所有代码细节**：很多解释从「你已经知道 X 是怎么实现的」开始，可 boss 的起点是「这个产品应该长什么样」，于是每次都要先补课，才能回到真正该做的判断上。

一个帮人干活的东西，如果只会把原始信息原样倒出来，那它没有分担任何东西——它只是把「读代码」换成了「读汇报」。

#### 现有工具为什么解决不了

- **聊天工具**：所有消息平等地涌过来，不区分「需要拍板」和「只是过程」；注意力被迫按消息条数分配，而不是按重要性分配。
- **项目管理软件**：能管状态，但不管信息聚合；它默认已经有人替 boss 想清楚「为什么做、做到什么算完」，而那个人通常就是 boss。
- **单个 AI 助手**：一次对话里很强，但不替 boss 守目标，也不在 boss 离开时继续协调其他人；它是好用的工具，不是能分担管理的角色。
- **执行者视角的知识诅咒**：执行者的上下文塞满代码和实现细节，很难跳出来用「boss 需要知道什么」的角度汇报；让他干活和让他汇报，本来就是两个位置。**这也是 leader 不能同时是干活的那个人的原因。**

#### 这个平台自己就是第一个例子

MVP 的开发过程本身就在验证这件事：boss 带着一支 AI 团队开发 Agent Groups。boss 关心的始终是三件事：产品最后长什么样、关键产品决策怎么定、关键技术路线选哪条；代码具体怎么写、内部用什么黑话、验证清单编到第几号，boss 不关心，也不该关心。

#### 想要的形态：不是更强的助手，是下属

在干活的 AI 和 boss 之间，加一层 AI 管理者（leader）。它做四件事：

- **接住细节**：niuma 的进度、卡点、产出都到 leader 那里，不到 boss 这里；
- **维持目标一致**：记得为什么做、做到什么算完、什么不能动；发现偏离就把人拉回来；
- **只递两类东西**：结论，和需要 boss 拍板的选择。结论带证据，boss 可以点开但默认不看；选择带风险；
- **自己先验收一遍**：leader 认为做完了，才提交给 boss 验收。

还有一件经常被忽略的事：**翻译**。把技术细节翻译成产品影响，把「这里可能会出问题」提前说出来，而不是等出了事再解释；也不预设 boss 懂代码、懂内部黑话。过滤和翻译，本来就是管理的一部分。

一句话：**把 boss 的注意力从「持续监控」变成「离散决策」——boss 不在的时候，事情还在朝对的方向走。**

### 1.2 产品概念与边界

一句话：

> 让一个人管理一支 AI 团队的单机平台。

核心不是 AI 有多强，而是让人的注意力只花在必须由人来做的事情上——判断、取舍、拍板；其余的交给一层愿意替 boss 盯细节、也记得住目标的 AI。

入口很窄：打开之后只有一个待办页（会议、审批、验收、知会），每个 leader 同一时间只能给 boss 一条。没有消息流、没有仪表盘、没有「最近动态」。

**它不是什么：**

- 不是又一个聊天工具：不让人盯消息，只让人处理事情；
- 不是又一个项目管理软件：不要求 boss 维护状态、填字段、更新进度；
- 不是让 AI 替人拍板：判断、取舍、承担后果仍然是人；
- 不是给开发者用的多智能体框架：面向「同时推几件事、但不想被细节淹没」的人。

平台不替 boss 做决定，也不把工作流写死；它提供房间、任务、验收、知识库、工作区、容器等工具，让 agent 自己决定怎么配合。

### 1.3 角色

| 角色 | 是谁 | 职责 | 边界 |
|---|---|---|---|
| **boss** | 唯一的人类 | 给目标、做决策、验收 | 不看工作过程细节 |
| **leader** | AI 管理者 | 承接目标、拆任务、管 niuma、对结果负责 | 不亲自写代码 |
| **niuma** | AI 执行者 | 开发/验证/部署等具体任务 | 不替 leader 做产品决策 |

QA 是 niuma 的一种用法：独立验证 + 代码评审，不改产品代码。

### 1.4 设计哲学

**平台是提供工具，而不是约束工作流程。**

- skill 是建议，不是硬规则；
- 角色职责清晰，但具体怎么做由 agent 自己判断；
- 平台机制只保证状态、边界和可追溯，不规定「必须先设计再开发」这类流程；
- 允许 leader 反驳 boss、拒绝不合理要求、带取舍地提方案。

### 1.5 理想的使用形态

boss 的一天应该是这样的：

1. 早上打开，待办只有三条——一个 leader 要开会，一个提交了验收，另一个申请一次越界操作；
2. 开会二十分钟，只做两个决定：范围砍不砍、先做哪个；会后 leader 去派活，boss 关掉页面去干别的；
3. 下午回来，多了一条验收；点进去看 leader 准备的报告，问两句，点「验收完成」，需求关闭；
4. 全天真正动手四次，其余时间不在场。

细节被挡在 leader 层，但没有消失：boss 要看证据随时能点开，只是默认不看；目标一致性有人维护，不用每隔几天重新讲一遍；leader 不行可以换，需求记录和知识库还在，换人不丢上下文。

### 1.6 MVP 假设

| 假设 | 验证方式 |
|---|---|
| 一条需求可以全程在平台里跑通 | 端到端剧本 + 真实项目流程 |
| leader 能承担管理职责 | 真实跑批观察拆解、汇报、拒绝、验收 |
| niuma 能独立完成开发/验证 | 工作区、容器、独立 QA |
| boss 不需要看过程 | 只通过直聊/待办/验收与平台交互 |
| 记忆和知识能帮上忙 | 知识库、boss memory、curator 注入 |
| 中断后状态不丢 | 重启恢复、运行记录 |

---

## 2. MVP 范围

### 2.1 做（按实现时间分两类）

**M0–M7 主交付（核心链路）**

- 项目、需求、任务、项目知识库；
- 五类房间与消息、线程、水位、闸门（多 leader 房间只建数据结构）；
- boss 待办：会议 / 审批 / 验收，每个 leader 同时一条；
- agent 通知、投递、信封、追平；
- agent 创建、配置、说明书装配、启动/停止；
- 工作区（worktree、分支、合并、只读浏览）、容器服务（镜像、容器、exec、端口）；
- boss Web：待办、聊天/房间、项目/需求只读（无登录/权限）；
- CLI：初始化、建项目、建 leader、启停。

**MVP 后期追加（未进入完整项目流程验证）**

- 项目知识库的 boss memory 生命周期（supersede/evidence/importance）；
- 项目 profile（知识库单文件）；
- memory curator（一次性 LLM 任务、自动触发、去重、consolidation）；
- 平台级健康检查与 60 秒空闲提醒；
- 运行指标脚本与检查点报告；
- 移除平台侧私人 todo/private note（agent 自身计划交给 DSH）。

### 2.2 明确不做 / 未实现（MVP 范围外）

> 这些不是「做了但没做好」，而是 MVP 没有实现；有些只留下设计或数据结构。

- 多 leader 讨论房间完整界面、白板、Codex/Pi 接入、多机器、移动端；
- 成本统计、监控告警、部署备份、权限体系；
- UI 视觉打磨与设计系统；
- 真实安装包、签名、自动更新；
- 多项目并发、多租户。

### 2.3 交付形态

- 本地单机：hub 进程 + SQLite + Unix socket + HTTP/SSE；
- agent 由 DSH（DeepSeek Harness）拉起，每个 agent 独立 `DSH_HOME` 和 profile；
- Web UI（Vue）和 CLI 两个入口；
- 运行数据落在 `AG_HOME`，可 capture 成离线记录。

---

## 3. 产品结构（PRD）

> **阅读说明**：本节是 MVP 阶段的完整产品结构，**不等于全部已实现**。
> 为了让人理解产品全貌，这里把「已实现」「后期追加」「仅设计/未实现」「明确不做」都写出来，并逐项标注状态。

**状态标记**

| 标记 | 含义 |
|---|---|
| ✅ | MVP 已实现，且有脚本/真实运行证据 |
| ◐ | MVP 后期追加，只有单场景或脚本验证，未进入完整项目流程 |
| ○ | 仅设计/数据结构，MVP 未实现 |
| — | MVP 外，明确不做 |

### 3.1 核心概念

| 概念 | 说明 | 状态 |
|---|---|---|
| **项目 project** | 工作对象容器，由 boss 创建；知识库、工作区、容器挂项目。 | ✅ |
| **需求 requirement** | 项目下的一条目标，唯一负责人 leader、一个办公室、一个验收口径；只有「开着 / 关闭」，关闭唯一途径是验收通过。 | ✅ |
| **任务 task** | 需求下的执行单元，状态：todo / in_progress / done / blocked；有负责人。 | ✅ |
| **房间 room** | 五类：会议、办公室、直聊、验收、多 leader 讨论。 | ✅（多 leader 仅数据结构） |
| **消息 message / 线程 thread** | 房间内消息；线程回复带根消息，线程和房间各自独立 seq。 | ✅ |
| **待办 todo** | boss 的待处理清单，三类：会议 / 审批 / 验收；每个 leader 同时只有一条。 | ✅ |
| **通知 notice** | 给 agent 的异步事件，不占房间、不占水位。 | ✅ |
| **知识库 knowledge** | 项目级 markdown + git；memory / notes / maps；leader 可写，niuma 只读。 | ✅（memory 主用；notes/maps 仅结构，见 3.8） |
| **boss memory** | 关于 boss 的语义记忆：目标、确认、偏好、否决、待确认；只有 leader 可见。 | ◐（MVP 后期扩展） |
| **项目 profile** | 项目核心口径单文件：目标、硬约束、术语、当前口径、关键决策摘要。 | ◐（MVP 后期追加） |
| **说明书 instructions** | 平台底稿、角色职责、个人说明、项目 AGENTS.md、需求说明书。 | ✅ |
| **工作区 workspace** | 项目 git 仓库 + 每个 agent/worktree + 分支 + 合并。 | ✅ |
| **容器 container** | 项目级镜像/容器/exec/日志/端口。 | ✅（依赖 Docker） |

### 3.2 功能地图

```
项目
├─ 需求（leader 负责）                         ✅
│   ├─ 任务（leader 创建、指派、跟踪）          ✅
│   ├─ 办公室房间（leader + niuma）             ✅
│   ├─ 验收房间 + 验收提交/裁决                 ✅
│   └─ 知识库（决策/经验/笔记/图）              ✅ memory；notes/maps ○
├─ 工作区（worktree / 分支 / merge）             ✅
├─ 容器（镜像 / 运行 / exec / 日志）             ✅
└─ boss memory / profile（curator 维护）        ◐

boss
├─ 直聊（与 leader）                            ✅
├─ 待办（会议/审批/验收）                       ✅
└─ Web（房间/项目/需求只读；无登录/权限）       ✅
```

### 3.3 房间与交付规则

| 房间 | 成员 | 用途 | 关键规则 | 状态 |
|---|---|---|---|---|
| **直聊** | boss + 一个 leader | 目标对齐、汇报、拍板 | boss 发消息会把 leader 订阅拉进直聊；不强制退出 | ✅ |
| **办公室** | leader + niuma | 日常交付 | boss 按约定不进；任务讨论、进度、卡点 | ✅（「不进」是约定，不是强制权限） |
| **会议** | boss + leader + 相关 niuma | 多方对齐 | boss 可请求关闭，leader 收尾后关闭 | ✅ |
| **验收** | boss + 提交的 leader | 验收卡与证据 | 提交后到裁决前，leader 必须留在验收房间 | ✅ |
| **多 leader** | 仅数据结构 | 预留 | MVP 不做入口 | ○ |

**水位与闸门**：房间层和每条线程各自维护 seq；agent 未读齐最新不允许发言，平台返回结构化错误，要求先 `room_read` 追平。✅

**交付**：agent 空闲时立即投递；会议中攒着，退出后合并推送；投递用 steer / followup，失败不推进水位。✅

### 3.4 验收与关闭

- 需求关闭的唯一途径：boss 验收通过。✅
- 验收流程：leader `acceptance_submit` → boss 在验收房间/待办看到卡片 → 裁决 accepted / rejected。✅
- 打回必须带原因；leader 收到反馈后组织修复并重新提交。✅
- 验收通过后平台实际执行：**需求关闭、停止该 leader 的全部下属、写入一条验收知识库记忆**；工作区合并不是自动的，由 leader 在提交前用 `repo_merge` 完成。✅

### 3.5 记忆结构

MVP 期间逐步形成三层：

1. **项目知识库**（✅）：memory（决策/经验/事实）、notes、maps；git 版本。实际工具只覆盖 memory 的写与读；notes/maps 只出现在目录结构和部分注入逻辑里。
2. **boss memory**（◐）：结构化表，带 status（active/superseded）、evidence、importance、updated_by；读取返回摘要和冲突。前半段 MVP 只有「只写不更新」，后期才补生命周期。
3. **项目 profile**（◐）：知识库 `profile.md`，单文件覆盖写，由 curator 维护。

**curator**（◐）：一次性 LLM 任务（不常驻），在直聊静默 30s、验收裁决、需求关闭时触发；输入是最近对话 + 现有记忆 + profile，输出结构化记忆操作；hub 校验、去重、应用、写审计。只在单需求 smoke 中验证过。

**注入**（◐）：boss 直聊投递信封、`requirement_read` / `task_read` 自动附带 profile + boss memory + 最近决策，让 agent 不需要主动调用记忆工具。

![MVP 记忆维护流程（curator）](../diagrams/mvp-memory-flow.png)

*图 1：curator 一次性任务——触发、上下文组装、LLM、校验去重、写回、注入。*

### 3.6 agent 与说明书

- 每个 agent 独立 DSH_HOME、profile、配置、目录；✅
- 说明书分载体：平台底稿/角色职责进 system prompt，个人说明/项目 AGENTS.md 自动加载，需求说明书由接口返回；✅
- 生命周期：创建 → 启动 → 停止/恢复；✅ **归档 ○，MVP 未实现**（模块内有删除能力，但没有对外 API/UI，也没有归档状态）；
- 平台提供 48 个工具（房间、任务、验收、知识库、工作区、容器、通知等）；✅
- agent 自己的 todo/笔记交给 DSH/agent 自身，平台不提供。✅

### 3.7 boss 界面

- Web：看待办、直聊、房间、项目/需求只读；验收卡片可裁决。✅（**无登录、无权限、无多用户**）
- CLI：初始化、建项目/leader、启停、状态。✅
- boss 不需要进入工作房间看过程，只通过结果与验收交互。✅（约定，不是强制）

### 3.8 未实现 / 仅设计项清单

| 项目 | 状态 | 说明 |
|---|---|---|
| 多 leader 讨论房间 | ○ | 只有数据结构，无入口、无 UI、无消息流 |
| 项目归档/删除 | ○ | MVP 未实现；文档中「只能归档」未落到代码 |
| agent 归档 | ○ | 只有创建/启动/停止/配置；无归档状态与 API |
| 知识库 notes/maps 写入 | ○ | 目录和扫描存在，但没有 note_write/map_write 工具 |
| 登录、权限、多用户 | — | MVP 本地单用户，无鉴权 |
| 成本统计、监控告警、部署备份 | — | MVP 不做 |
| Codex/Pi 接入、多机器、移动端 | — | MVP 不做 |
| 真实安装包、签名、自动更新 | — | MVP 只在本机跑源码 |
| 多项目并发、多租户 | — | MVP 只验证单项目单 leader |
| Web 视觉打磨/设计系统 | — | MVP 以功能可用为准 |

---

## 4. 系统结构

### 4.1 产品与运行架构

![MVP 产品与运行架构](../diagrams/mvp-product-architecture.png)

*图 2：boss / Web / CLI → hub → DSH agents + 工作区/容器；状态与文件都落在本机。*

### 4.2 模块

| 层 | 模块 | 职责 |
|---|---|---|
| 平台底座 | `platform/` | 配置、SQLite + migration、HTTP/SSE、trace、命名、bus |
| 领域模块 | `modules/work` | 项目/需求/任务/知识库 |
| | `modules/rooms` | 房间、成员、消息、线程、水位 |
| | `modules/delivery` | 订阅、投递、闸门、追平 |
| | `modules/inbox` | 通知 |
| | `modules/todos` | boss 待办、验收、会议、审批 |
| | `modules/agent` | agent 生命周期、配置、说明书 |
| | `modules/workspace` | git worktree、分支、合并 |
| | `modules/containers` | 镜像、容器、exec |
| hub | `hub/` | API、agent manager、事件分发、健康/注意力、curator |
| agent 侧 | `driver/plugin` | DSH 插件：平台工具注入、房间/交付适配 |
| 入口 | `web/`、`cli/` | boss Web 与 CLI |

![MVP 模块架构](../diagrams/mvp-module-architecture.png)

*图 3：入口 / hub / 领域模块 / 平台底座 / 运行层；模块之间不是严格分层。*

### 4.3 核心流程

![MVP 核心流程](../diagrams/mvp-core-flow.png)

*图 4：boss 直聊 → 立项拆任务 → 执行/QA → 验收提交 → 裁决 → 关闭；记忆贯穿全程。*

### 4.4 运行时与协议

- hub 与 Web/CLI：HTTP API + SSE 事件；
- hub 与 agent host：Unix socket JSONL 帧（工具调用、状态、投递）；
- agent：DSH host 进程，启动时加载 profile、技能、说明书；
- 数据：SQLite（WAL）+ 文件目录（知识库、工作区、运行记录）；
- 崩溃恢复：会话/水位/任务状态持久化，重启后可恢复。

### 4.5 记录与可观测

- `trace.jsonl`：hub 事件（HTTP、工具调用、投递、curator 等）；
- 会话文件：DSH 原始对话；
- `runs/<id>/`：capture 后的离线记录（transcript、raw、db 快照、run.json）；
- 指标脚本：`run-metrics.mjs`、`checkpoint-report.mjs`；
- 注意：agent 原生工具（write/edit/bash）不经过 hub，需要结合会话文件/工作区 mtime 判断活动。

---

## 5. MVP 实际交付

### 5.1 里程碑

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 配置、DB、HTTP/SSE、Unix socket、trace、冒烟 | 完成 |
| M1 | DSH host、profile、说明书、平台工具回路 | 完成 |
| M2 | 项目/需求/任务/房间/线程/水位/闸门 | 完成 |
| M3 | 订阅、投递、通知、信封、追平 | 完成 |
| M4 | 工作区、worktree、分支、合并、容器 | 完成 |
| M5 | 会议、审批、验收、待办 | 完成 |
| M6 | 验收收尾、需求关闭、agent 停止 | 完成 |
| M7 | 端到端剧本（真实 leader + niuma） | 完成 |
| 后续 | 记忆 curator、profile、健康检查、注意力提醒、指标 | 完成后加 |

### 5.2 当前工程现状

- 8 个领域模块 + hub + driver + web + cli；
- 48 个平台工具；8 个 skill；
- 测试：driver 22/22、agent 17/17、M0 7/7、M2 14/14、M3 14/14、M5 39/39、M4 20/20、M1 API 10/10、web 构建通过；
- 运行记录：两次完整多需求流程 + 一次 curator smoke。

---

## 6. 验证

### 6.1 验证方法

1. 单元/模块测试与 API 契约测试；
2. M0–M7 验收脚本（真实 hub、真实 DB、fake/真实 host）；
3. 两次真实多需求流程（真实模型、真实工作区/容器）；
4. 一次 curator/记忆 smoke（单需求、真实模型）。

### 6.2 运行结果

| 运行 | 时长 | 需求 | 验收 | 关键指标 |
|---|---|---|---|---|
| `runs/complex-202611260236` | 118 分钟 | 3/3 关闭 | 5 次提交，2 打回 | 工具 448/40 失败；leader 直聊 8 条，平均 683 字 |
| `runs/full-202611270102` | 404 分钟 | 3/3 关闭 | 4 次提交，1 打回 | 工具 680/67 失败；空档 19 段 144 分钟；leader 直聊 17 条，平均 413 字；KB 9；boss memory 7 写/1 读/0 更新 |
| `runs/curator-smoke-20261127` | 63 分钟 | 1/1 关闭 | 1 次通过 | 6/6 任务；工具 217/27 失败；curator 10 次运行；记忆注入生效 |

### 6.3 验证成立的结论

1. **核心链路成立**：需求 → 任务 → 交付 → 独立验证 → 验收 → 关闭可跑通；方向变更、打回重交、重启恢复有真实记录。
2. **角色模型成立**：leader 能拆解、管理、拒绝、汇报；niuma 能独立开发/验证；QA 能发现真实缺陷。
3. **平台哲学成立**：agent 会自发使用线程、换人、分波交付、独立验证，平台没有把流程写死。
4. **记忆必须是上下文**：知识库写多读少、boss memory 只写不更新；改为自动注入后 leader 才自然用上。
5. **可观测性是产品能力**：原生工具不可见，必须结合会话文件、工作区活动与结构化日志。
6. **质量需要独立验证**：QA 分离 + 证据可追溯能显著提高可信度，但也是成本。

### 6.4 未验证 / 失败模式

**未验证**

- 真实 boss（非构建者）能否独立使用；
- UI 可用性、安装/升级/签名；
- 多项目/多团队并发；
- 成本核算与预算控制；
- 安全与权限；
- 数天级长时间稳定性；
- 多模型/多供应商；
- 外部系统集成（GitLab/CI/IM）；
- 跨平台。

**失败模式**

| 失败模式 | 证据 | 根因 |
|---|---|---|
| 多房间通知缺失 | leader 在直聊时收不到办公室交付/卡点 | 单一活跃订阅模型 |
| agent 空转/离线不自愈 | 换人、任务挂名不干活出现两次 | task_assign 不拉起/不订阅 |
| 发言闸门摩擦 | room_say 43、thread_say 12 次失败 | 闸门要求追平整个房间 |
| 记忆只写不读/不更新 | kb_read 0、boss memory update 0 | 记忆是工具而非上下文 |
| 任务状态收尾不干净 | T7 未标记 done | 缺状态卫生 |
| 原生工具不可观测 | trace 无 write/edit/bash | hub 不掌握 agent 内部执行 |
| 汇报偏长 | 平均 413 字 | 模板未成默认习惯 |
| 范围膨胀耗时 | R2 从预算扩到图表/导出/管理页 | 需求缺少「这一轮不做什么」 |
| 停服时收尾消息丢失 | 最后一条 HUB_DOWN | 生命周期与消息投递未解耦 |

---

## 7. 可复用资产 / 不保留

### 7.1 保留

- 角色职责与 prompt 内容；
- 8 个 skill 的建议内容；
- 验收流程与证据要求；
- 记忆设计（profile / boss memory / curator / 注入 / 去重 / consolidation）；
- 运行记录与指标方法；
- 失败模式清单；
- 真实运行数据（作为回归/对照基线）。

### 7.2 不保留

- Node/TS hub 实现与模块划分；
- 临时 SQLite schema、HTTP API、driver 插件胶水；
- 现有 Web UI、脚本与测试结构；
- 任何「在 MVP 上继续长成产品」的计划。

MVP 代码只作为参考，不作为 v2 代码基础。

---

## 8. 对后续的输入

### 8.1 产品

- 形态：本地桌面 / 本地服务 + 浏览器 / 云端；
- 首发用户：只给自己，还是小范围外部 boss；
- 首发平台：macOS 优先？Windows 何时支持；
- 成功指标：boss 干预次数、wall time、成本、返工率、崩溃次数。

### 8.2 技术

- hub 运行时：Go / Rust / 其他（spike 决定）；
- agent runtime：继续 DSH；
- hub ↔ agent 协议、存储、日志/trace/metrics、桌面外壳、安装升级、权限、成本。

### 8.3 工程化

- 新 git 仓库、CI、版本与发布；
- 结构化日志、trace、metrics；
- migration、备份/恢复、崩溃恢复；
- 测试分层与真实流程回归。

### 8.4 阶段路线

Stage 1 产品定义 → Stage 2 架构选型 → Stage 3 工程底座 → Stage 4 按里程碑重建 → Stage 5 真实使用发布。详见 [`docs/roadmap-v2.md`](../../../docs/roadmap-v2.md)。

---

## 9. 术语表

| 术语 | 含义 |
|---|---|
| boss | 唯一人类用户，给目标、决策、验收 |
| leader | AI 管理者，需求唯一负责人 |
| niuma | AI 执行者，开发/验证/部署 |
| 需求 | 项目下一条目标，验收通过才关闭 |
| 房间 | boss/agent 沟通的容器，五类 |
| 水位 | 房间/线程的已读位置，用于追平与闸门 |
| 闸门 | 未读齐最新时禁止发言的机制 |
| 交付 | 消息/任务结果进入房间，触发追平与投递 |
| 验收 | boss 对需求结果的裁决 |
| 知识库 | 项目级 markdown + git 记忆 |
| boss memory | 关于 boss 的语义记忆 |
| profile | 项目核心口径单文件 |
| curator | 一次性 LLM 记忆维护任务 |
| 运行记录 | trace + 会话 + DB 快照 + transcript |

---

## 10. 证据索引

- 运行记录：
  - `runs/full-202611270102/`（3 需求完整流程）
  - `runs/complex-202611260236/`（首版基线）
  - `runs/curator-smoke-20261127/`（记忆/curator smoke）
- 报告：
  - [`docs/report-full-run-202611270102.md`](../report-full-run-202611270102.md)
  - [`docs/report-curator-smoke-20261127.md`](../report-curator-smoke-20261127.md)
  - [`docs/mvp-report.md`](../mvp-report.md)（M7 端到端）
  - [`docs/design-memory.md`](../design-memory.md)
  - [`docs/prompt-review.md`](../prompt-review.md)
- 指标：
  - `bash scripts/run-node.sh scripts/run-metrics.mjs runs/<id>`
  - `bash scripts/run-node.sh scripts/checkpoint-report.mjs --home ~/.ag-runs/<run>`
- 测试：`bash scripts/test-all.sh`

---

## 11. 附录 A：MVP 文档地图

> MVP 期间的产品、架构、决策、证据文档都收在这里。**本报告是唯一入口**；下表说明每份文档回答什么问题、与 MVP 的关系。
> 注意：`docs/diagrams/architecture.png`、`module-map.png` 等旧图来自早期 MCP/Codex 方案，**不代表 MVP 实现**；当前实现以本报告图 2/3/4 为准。

### 11.1 产品与需求

| 文档 | 回答什么 | 与 MVP 的关系 |
|---|---|---|
| [`docs/article-why-agent-groups.md`](../article-why-agent-groups.md) | 对外叙事：注意力问题、现有工具问题、想要的形态 | 本文 1.1 的来源；产品愿景参考 |
| [`docs/design.md`](../design.md) | 为什么做、产品总原则、需求 v1.0 | 产品总纲；部分 UI/白板内容未实现 |
| [`docs/mvp.md`](../mvp.md) | MVP 要证什么、范围、模块、工具、任务拆分 | **历史大 PRD，已冻结**；本报告已吸收其结构 |
| [`docs/design-leader.md`](../design-leader.md) | leader 定义、向上/向下管理 skill、提示词分层 | 已落地为 leader 职责 + skill |
| [`docs/design-boss-communication.md`](../design-boss-communication.md) | leader 如何向 boss 简洁解释 | 已落地为 boss-alignment 建议 |
| [`docs/design-knowledge.md`](../design-knowledge.md) | 知识库目录、记忆文件格式 | 部分落地：memory 主用；notes/maps 仅结构 |
| [`docs/design-manual.md`](../design-manual.md) | 四层说明书、DSH 落法、流程知识放哪 | 已落地为系统提示词/AGENTS.md/需求说明书 |
| [`docs/design-ui.md`](../design-ui.md) | 界面信息架构：全局框架/待办/项目页 | 部分落地：待办、直聊、只读房间；视觉未打磨 |
| [`docs/design-whiteboard.md`](../design-whiteboard.md) | 白板 = 块 + markdown、Milkdown | **未实现**（MVP 范围外） |
| [`docs/design-boss-memory.md`](../design-boss-memory.md) | boss memory 表、工具、读写规则 | 已落地并后期扩展生命周期 |
| [`docs/design-memory.md`](../design-memory.md) | profile / boss memory / curator / 注入 | 后期实现，单场景验证 |
| [`docs/design-agent-private.md`](../design-agent-private.md) | agent 私人 todo/笔记 | **已废弃**；agent 自身计划交给 DSH |

### 11.2 技术与架构

| 文档 | 回答什么 | 与 MVP 的关系 |
|---|---|---|
| [`docs/contracts/api.md`](../contracts/api.md) | hub 对象模型与 API 契约 | 实际 API 的参考；部分目标模型未完全实现 |
| [`docs/mcp-conventions.md`](../mcp-conventions.md) | 工具命名、读写粒度、错误、权限、审计 | 平台工具的指导规范 |
| [`docs/kb-mcp-tools.md`](../kb-mcp-tools.md) | 知识库工具说明（memory_capture 等） | 已实现 memory 工具 |
| [`docs/kb-usage-walkthrough.md`](../kb-usage-walkthrough.md) | 知识库怎么用 | 使用说明 |
| [`docs/design-config.md`](../design-config.md) | 四层配置、配置项清单 | 部分落地（AG_* 环境变量、profile） |
| [`docs/design-runtime-env.md`](../design-runtime-env.md) | agent 运行环境、worktree/端口/容器 | 部分落地（每 agent DSH_HOME、Docker） |
| [`docs/run-recording.md`](../run-recording.md) | 真实运行必须采集的 raw 数据与 transcript | 已落地并用于三次运行记录 |
| [`docs/methodology.md`](../methodology.md) | 需求 → 验证点 → 验证 → 回收 | 本次 MVP 的推进方法 |
| [`docs/decisions/ADR-0001`](decisions/MVP-ADR-0001-room-as-aggregate.md) | 房间是聚合根，会话只是成员 | 已定，并落地 |
| [`docs/decisions/ADR-0002`](decisions/MVP-ADR-0002-delivery-modes.md) | 投递只有排队/插入/打断，不静默降级 | 已定，并落地 |
| [`docs/decisions/ADR-0003`](decisions/MVP-ADR-0003-dsh-gateway.md) | DSH 用它自己的网关驱动，不用 ACP | 已定，并落地 |
| [`docs/decisions/ADR-0004`](decisions/MVP-ADR-0004-session-ownership.md) | 会话归平台，leader 工具是薄 RPC | 已定，并落地 |
| [`docs/decisions/ADR-0005`](decisions/MVP-ADR-0005-persistence.md) | SQLite（node:sqlite，WAL） | 已定，并落地 |
| [`docs/decisions/ADR-0006`](decisions/MVP-ADR-0006-leader-chat-native-ui.md) | 直聊走运行时原生界面 | **已被 ADR-0007 取代** |
| [`docs/decisions/ADR-0007`](decisions/MVP-ADR-0007-four-room-kinds.md) | 房间分四种；直聊复用房间机制 | 已定，并落地 |
| [`docs/decisions/ADR-0008`](decisions/MVP-ADR-0008-todo-types-and-notice.md) | 待办四类；审批来自运行时；知会 | 已定，并落地 |
| [`docs/decisions/ADR-0009`](decisions/MVP-ADR-0009-whiteboard-block-markdown.md) | 白板 = 块 + markdown | **未实现**（待验证） |
| [`docs/diagrams/`](../diagrams/) | 图源与出图 | 旧图部分过时；当前图表为 `mvp-*.svg/png` |

### 11.3 验证与报告

| 文档 | 回答什么 |
|---|---|
| [`docs/mvp-report.md`](../mvp-report.md) | M7 端到端剧本验收结果 |
| [`docs/report-full-run-202611270102.md`](../report-full-run-202611270102.md) | 3 需求完整流程对比报告 |
| [`docs/report-curator-smoke-20261127.md`](../report-curator-smoke-20261127.md) | curator/记忆 smoke 检查点 |
| [`docs/prompt-review.md`](../prompt-review.md) | 当前提示词与 skill 评审快照 |
| [`docs/prompts-current.md`](../prompts-current.md) | 提示词原文快照 |
| [`docs/validation*.md`](../validation.md) | 早期运行时/嵌套/网关验证记录（部分已过时） |
| `docs/research-*.md` | 调研笔记，不参与实现 |

## 12. 附录 B：设计文档要点

以下是把散落在 `design-*.md`、ADR 里的关键设计压缩成一份可读摘要；细节仍以原文为准。

### 12.1 产品总原则

- boss 是唯一人类，给目标、决策、验收；
- leader 是管理层，不亲自写代码；
- niuma 执行具体任务；
- 平台提供工具，不规定工作流；skill 是建议；
- 单机、本地优先，MVP 不分权、不多租户。

### 12.2 房间与交付

- 房间是聚合根，会话只是成员（ADR-0001）；
- 四类房间 + 直聊复用房间机制（ADR-0007）；
- 房间层和线程各自维护 seq；未读齐不允许发言（水位/闸门）；
- 投递只有三种：排队、插入、打断；不支持就报错，不静默降级（ADR-0002）；
- 会话归平台所有，agent 工具是薄 RPC（ADR-0004）；
- DSH 用它自己的网关驱动，不用 ACP（ADR-0003）；
- 持久化 SQLite WAL（ADR-0005）。

### 12.3 待办与通知

- boss 待办四类：会议、审批、验收、知会（ADR-0008）；
- 审批只来自运行时；知会走直聊，不进待办；
- 通知不占房间、不占水位、不算未读；
- 每个 leader 同时只能有一条待办（MVP 设定）。

### 12.4 说明书与知识

- 四层说明书：平台底稿 / 角色职责 / 个人说明 / 项目说明；
- 系统提示词放平台与角色；个人/项目说明走 AGENTS.md 自动加载；需求说明书由接口返回；
- 知识库 = memory + notes + maps，markdown + git；leader 写，niuma 只读；
- MVP 实际只把 memory 用起来；notes/maps 只有结构。

### 12.5 记忆与 curator

- boss memory：结构化表 + status/supersede/evidence；
- profile：知识库单文件，覆盖写；
- curator：一次性 LLM 任务，触发、结构化输出、hub 校验去重、写回；
- 注入：直聊投递 + requirement_read/task_read 自动附带。

### 12.6 未实现的设计

- 白板（ADR-0009）只有设计；
- 多 leader 讨论房间只有数据结构；
- 项目/agent 归档、notes/maps 写入、登录权限、成本/监控/备份、真实安装包均未实现；
- 旧架构图（MCP/Codex 适配）不代表当前实现。
