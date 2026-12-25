# 术语

写给开发 Agent Groups 的人和 Agent。产品用户看[核心概念](concepts.md)。

术语分三类，区别在于**谁会看到**：

| 类别 | 谁会看到 | 出现在哪里 |
|---|---|---|
| [团队术语](#团队术语) | 用户的 Boss、CoS、Leader、Niuma | Hub 内置提示词、内置 skill、界面 |
| [Boss 层术语](#boss-层术语) | 用户的 Boss 和 CoS | Boss 的界面、CoS 的提示词、用户文档 |
| [开发术语](#开发术语) | 我们 | 代码、架构文档 |

**Hub 发给团队的内容只能用第一类。** 产品里的 Leader 和 Niuma 只知道有 Boss，不知道有 CoS。这条约束管的是提示词、skill、成员列表、消息作者、工具返回和错误提示，不管本仓库的文档。

> **实现状态（2026-12-25）**：当前 PromptVersion = prompt-v8，内置提示词里只有 Frame / Brief / Swarm / Handback / Rollup / Playbook。Track、Proposal、「需要决定」和 CoS 还没实现，见[本轮规划](project/plan.md)。

## Hub 定含义，项目定格式

本页只说每个术语**是什么、谁交给谁**。里面写什么，由每个接入的项目自己定，保存在 Hub 的项目里。Boss 在界面上能看到每个术语的含义和本项目的格式，Leader 和 Niuma 用工具读取。

| | 我们（软件） | 研究项目的例子 |
|---|---|---|
| **Frame：算做完** | 断网填写的内容，重连后还在 | 能判断这个结论还站不站得住 |
| **Frame：完成证据** | 指定的测试通过，包括重复提交的反例；真机走一遍 | 查过约定范围的论文，支持和反对的各列出原文，由另一人复核 |
| **Handback** | 逐条证据、PR、SHA、怎么回退 | 逐条证据、原文出处、可信程度 |
| **Rollup** | 哪些已合并、已发布、待验收 | 哪个判断变了，为什么 |

- **项目接入的第一件事就是定格式。** 没定好 Frame，不交出第一条 Track。Hub 不拿通用格式代替。
- **由 CoS 和 Boss 聊出来**，不让 Boss 填空表。从 Frame 开始，先问「到什么程度你会认为做完了」和「看到什么你才会信」，用一件真事填一份，其余从它推出来。
- **一个项目一套**，所有 Track 共用。Leader 和 Niuma 只能读自己项目的，修改由 Boss 层来做。
- **Hub 只检查有没有定，不检查字段。** 写什么、什么算证据，是项目的事。
- 用过以后要改，Leader 提建议，CoS 和 Boss 定。

这个能力还没实现，见[本轮规划](project/plan.md)。在那之前，我们自己的格式写在 [Playbook](project/playbook.md) 开头。

## 团队术语

```text
Boss   → Leader   Track      一条长期的责任线
Leader            Frame      这一轮要什么结果
Leader → Niuma    Brief      一件具体工作
Niuma  → Leader   Handback   结果和证据
Leader → Boss     Rollup     Track 有什么变化
Leader → Boss     Proposal   还可以做什么新东西
```

| 术语 | 含义 | 不是什么 |
|---|---|---|
| **Track** | Boss 交给一位 Leader 的长期责任线，写明目标和边界。每条 Track 只有一位 Leader，线内的事由这位 Leader 决定，做完一件就自己找下一件。例如「移动端体验」 | 不是一次性任务，不会因为做完一个需求就结束。不授予技术权限 |
| **Frame** | Leader 开始一轮工作前划定的边界：**到什么程度算做完，什么证据能证明做完了**，哪些不算在内。证据开工前就定好，Handback 逐条对照。事实变了就公开更新 | 不是计划，不是任务描述。只写目标、没写证据的不算 Frame |
| **Brief** | Leader 交给 Niuma 的一件具体工作：目标、范围、检查方法、限制或期限 | 不是背景介绍 |
| **Swarm** | Leader 把工作拆成独立的部分，各发一份 Brief 并行做，再整合结果 | 不是多开几个 Niuma。耦合紧或还没定框时不要硬拆 |
| **Handback** | Niuma 对一份 Brief 的交回：先说结果，再给证据，最后是没解决的问题。有新想法也写在这里 | 不是过程流水账，不隐藏失败 |
| **Rollup** | Leader 向 Boss 说明 Track 的变化。默认是任务逐项状态（task-by-task status）：一行一个任务，写状态和变化或下一步，再列阻塞。需要 Boss 拍板的事单独写明「需要决定」 | 不是转发 Handback，也不等到最后才做 |
| **Proposal** | 团队主动提出一件值得做的新东西：做什么、对谁有用、从哪里发现的、大概投入多少 | 不是请示，不是申请授权，也不是申请修改 Track |
| **Playbook** | 这个项目怎么运转：从想法到完成的路径、检查和日常做法。从真实工作里长出来，由 Leader 负责、团队共同改进 | 不是平台预置的流程 |

**验收 Rollup（acceptance Rollup）是另一件事**：只用于把冻结的版本交给 Boss 验收，不用来报日常状态。

### Proposal 和「需要决定」

| | 回答什么 | 不回应会怎样 |
|---|---|---|
| **Proposal** | 还可以做什么 | 现有工作照常推进 |
| **需要决定** | 眼前这件事怎么继续 | 相关工作可能停下 |

- Track 目标之内的小改进，Leader 直接做，写进 Rollup。Boss 没提过、又值得单独投入的，才写 Proposal。
- Proposal 有三种结果：**做**，放进现有 Track 或新开一条；**先不做**，留下理由；**再看看**，先花小成本验证。
- 「需要决定」写明推荐、代价和等待期间做什么。很急时直接在房间里问。没有回复不等于同意。

### Leader 之间

可以互相询问事实和进度，不协商谁负责、谁优先、谁让步。这类问题写进「需要决定」，由调整 Track 解决。两条 Track 总要互相协商，说明拆得不对。

## Boss 层术语

| 术语 | 含义 |
|---|---|
| **CoS** | Chief of Staff。以 Boss 的身份工作的智能体：和 Boss 对齐，拆分并调整 Track，先处理团队发来的消息。不介入 Track 内部怎么做 |
| **Alignment** | Boss 和 CoS 一起想清楚要什么、为谁、怎样算有用、愿意投入多少。目标对齐后，CoS 直接拆 Track |
| **两个入口** | 同一套能力、同一份事实。Web 入口给 Boss，Agent 入口给 CoS |

### 一个 Boss，一个声音

1. **团队看不出区别。** 实际由谁操作，只在 Boss 层留记录。
2. **CoS 先处理。** 团队发给 Boss 的消息默认由 CoS 先处理，同一件事只回应一次。需要 Boss 判断的，在 Web 上标明「等你决定」。
3. **前后一致。** CoS 行动前要知道 Boss 亲自说过、做过什么。Boss 正在和某位 Leader 对话时，CoS 不插话。
4. **不猜。** 团队会把每句话都当成 Boss 说的。CoS 拿不准时先问 Boss，再回复团队。

| CoS 直接做 | 先问 Boss |
|---|---|
| 拆分、调整 Track | 改变目标，新增方向 |
| 排优先级，协调跨 Track 的问题 | 采纳 Proposal |
| 追问进展，退回证据不足的结果 | 明显增加投入 |
| 回答 Boss 已经表过态的问题 | 发布、动正式数据、放宽权限 |
| 给 Proposal 查重、补背景、提建议 | 产品验收 |

右列可以由 Boss 逐项授权给 CoS。CoS 不在线时，已有的 Track 照常推进，受影响的只有新开 Track、跨 Track 的问题和等待决定的事。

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
| **Delivery** | 把房间消息送到 Agent 的一次投递，至少一次，不保证只有一次。见[投递语义](engineering/delivery-semantics.md) |
| **需求 owner / in-flight** | 代码里记录需求归哪位 Leader 的字段，以及它有进行中任务时的保护。只是字段名，不是协作术语。见[需求归属](engineering/requirement-ownership.md) |

## 不再使用

| 旧术语 | 去向 |
|---|---|
| **Owner** | Track 的 Leader 就是负责人 |
| **Charter** | Track 的目标和边界 |
| **Proposal 的旧含义**（超出授权时请求决定） | Rollup 里的「需要决定」 |
| **Secretary** | 取消。CoS 不是团队成员，没有席位。代码随规划第 8 项移除 |

## 还没定

- Track 与项目、需求的关系，能不能跨项目。
- 需求 owner 字段和工具是否改名。

这两点在[本轮规划](project/plan.md)里先按假设推进。
