# 术语

写给开发 Agent Groups 的人和 Agent。产品用户看[方法论](concepts.md)。

术语分三类，区别在于**谁会看到**：

| 类别 | 谁会看到 | 出现在哪里 |
|---|---|---|
| [团队术语](#团队术语) | 用户的 Boss、CoS、Leader、Niuma | Hub 内置提示词、内置 skill、界面 |
| [Boss 层术语](#boss-层术语) | 用户的 Boss 和 CoS | Boss 的界面、CoS 的提示词、用户文档 |
| [开发术语](#开发术语) | 我们 | 代码、架构文档 |

**Hub 发给团队的内容按角色分层。** 产品里的 Leader 和 Niuma 的提示词只出现 CoS，不出现 Boss（团队只认得 CoS）；Boss 层语义只出现在 CoS 提示词与 Boss 侧界面/接口。这条分工管的是提示词、skill、成员列表、消息作者、工具返回和错误提示，不管本仓库的文档。

> **实现状态（2026-12-26，后端 as-built）**：当前 PromptVersion = prompt-v10，固定层为共同提示词（六个词与协作约定）+ 角色提示词（CoS / Leader / Niuma）+ hardRules，人格只写风格；CoS Chat / site 行为、Track、Proposal、Request、裁决与 `work_overview` 等后端已实现；skill 已按 8-T2 更新为 9 个新内置（CoS 5 / Leader 3 / Niuma 1），旧内置退役、角色默认与 `defaultSelected` 语义见 [collaboration.md](collaboration.md) §4 与 [PRD](project/prd.md)。

## 团队术语

流程和层级见[方法论](concepts.md)，这里只补定义。每个词的意思由 Hub 定，具体写什么由项目定；我们自己的写法见 [Playbook](project/playbook.md)。Hub 帮项目写清楚，不检查，也不因为没写就拦住工作。

| 术语 | 含义 | 不是什么 |
|---|---|---|
| **Track** | 项目长期维护的业务线，有明确的业务范围，软件项目还有代码范围 | 不是任务，不是某位 Leader 的职责。Leader 和 Track 没有绑定 |
| **issue** | Track 里要做的一件事，有一位 Leader 负责 | 不等于 task |
| **task** | Leader 从 issue 里拆出的一份活，对应一份 Brief 和一份 Handback | |
| **Frame** | 动作：Leader 框定一个 issue。从怎样算完成倒推，弄清动哪一块、拆成哪几个 task | 不是填一份文档，也不是复述目标 |
| **Brief** | Leader 把一个 task 交给 Niuma：结果、范围、要通过的检查 | 不是背景介绍 |
| **Swarm** | Leader 让几个互相独立的 task 并行，再整合结果 | 不是多开几个 Niuma |
| **Handback** | Niuma 对照 Brief 交回成果，并说明没解决的 | 不是过程流水账，不隐藏失败 |
| **Rollup** | Leader 持续向上汇报手上的工作，默认是任务逐项状态（task-by-task status）：做完的、在做的和谁在做、卡住的、需要决定的。攒够一批就邀请验收 | 不是转发 Handback，也不等到最后才做 |
| **Proposal** | Leader 提议增加一个 issue：背景、可选方案、推荐 | 不是请示眼前的事怎么办 |
| **Final Rollup** | Leader 在 Leader 房间发给 CoS 的请求：请验收并关闭一组已完成的 issue；批了这些 issue 变成完成 | 不是日常任务状态 Rollup，也不是冻结版本验收清单（验收 Rollup） |
| **Request（请求）** | 消息里请对方点头的一件事，共三种：Handback（Niuma→Leader）、Final Rollup（Leader→CoS）、Proposal（Leader→CoS）；可以批准、拒绝或撤回 | 不是普通聊天消息，也不是「需要决定」 |
| **Playbook** | 这个项目自己的六个词：Track、Frame、Brief、Handback、Rollup、Proposal 在这里具体是什么。项目开始时聊出第一版，团队边做边改 | 不是平台预置的流程，也不是操作手册。具体怎么操作写成 skill |

**验收 Rollup（acceptance Rollup）** 是邀请验收时附的清单，对应一个冻结的版本。

### Proposal 和「需要决定」

| | 回答什么 | 不回应会怎样 |
|---|---|---|
| **Proposal** | 还可以做什么 | 现有工作照常推进 |
| **需要决定** | 眼前这件事怎么继续 | 相关工作可能停下 |

- issue 范围内的小改进，Leader 直接做，写进 Rollup。值得单独立一个 issue 的，才写 Proposal。
- Proposal 有三种结果：**做**，变成 issue；**先不做**，留下理由；**再看看**，先花小成本验证。
- 「需要决定」写明推荐、代价和等待期间做什么。很急时直接在房间里问。没有回复不等于同意。

### Leader 之间

可以互相询问事实和进度。谁负责、谁优先定不下来时，写进「需要决定」。

## Boss 层术语

| 术语 | 含义 |
|---|---|
| **CoS** | Chief of Staff。以 Boss 的身份工作的智能体：和 Boss 对齐，和 Boss 一起划分 Track、创建 issue 和 Leader，先处理团队发来的消息。不介入 Leader 怎么框定和拆分 |
| **Alignment** | Boss 和 CoS 一起想清楚要什么、为谁、怎样算有用、愿意投入多少。对齐后，CoS 直接创建 issue |
| **两个入口** | 同一套能力、同一份事实。Web 入口给 Boss，Agent 入口给 CoS |

### 一个 Boss，一个声音

1. **团队看不出区别。** 实际由谁操作，只在 Boss 层留记录。
2. **CoS 先处理。** 团队发给 Boss 的消息默认由 CoS 先处理，同一件事只回应一次。需要 Boss 判断的，在 Web 上标明「等你决定」。
3. **前后一致。** CoS 行动前要知道 Boss 亲自说过、做过什么。Boss 正在和某位 Leader 对话时，CoS 不插话。
4. **不猜。** 团队会把每句话都当成 Boss 说的。CoS 拿不准时先问 Boss，再回复团队。

| CoS 直接做 | 先问 Boss |
|---|---|
| 创建 issue，交给 Leader | 改变目标，增减 Track |
| 排优先级，协调 Leader 之间的问题 | 采纳 Proposal |
| 追问进展，退回证据不足的结果 | 明显增加投入 |
| 回答 Boss 已经表过态的问题 | 发布、动正式数据、放宽权限 |
| 给 Proposal 查重、补背景、提建议 | 产品验收 |

右列可以由 Boss 逐项授权给 CoS。CoS 不在线时，已有的工作照常推进，受影响的只有新的 issue 和等待决定的事。

## 开发术语

这里只写一句话，细节见链接。

| 术语 | 含义 |
|---|---|
| **Hub** | 控制面：API、界面、数据、投递。见[架构](architecture.md) |
| **Node** | 执行面：在某台机器上启动和管理 Agent 进程 |
| **Runtime** | Agent 用的程序，例如 Claude Code、Codex。每个 Agent 一个常驻进程，见[接入标准](runtime-integration-standard.md) |
| **固定 L0 / Persona / Skill** | 提示词的三层：所有 Agent 共用的固定部分、可编辑的人格、按需选择的做法。见[协作指引](collaboration.md) |
| **Site** | Agent 当前所在的房间，影响消息投递 |
| **Office** | 一位 Leader 和其 Niuma 共用的房间 |
| **Delivery** | 把房间消息送到 Agent 的一次投递，至少一次，不保证只有一次。 |
| **issue owner / in-flight** | 代码里记录 issue 归哪位 Leader 的字段，以及它有进行中任务时的保护。只是字段名，不是协作术语。 |

## 不再使用

| 旧术语 | 去向 |
|---|---|
| **Owner** | issue 的 Leader 就是负责人 |
| **Charter** | Track 的范围 |
| **Proposal 的旧含义**（超出授权时请求决定） | Rollup 里的「需要决定」 |
| **Secretary** | 旧名；现在叫 CoS（见 Boss 层术语） |
