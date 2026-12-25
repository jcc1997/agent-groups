# 术语定稿

2026-12-25 · 与 Boss 讨论后确定 · 尚未写入运行时提示词

Boss 给方向，团队自己往前走。这页约定两件事：工作怎样从 Boss 的意图变成结果，团队的想法怎样回到 Boss 面前。

**Leader 和 Niuma 只知道有 Boss，不知道有 CoS。** 所以术语分两层，第二层不得出现在团队能看到的任何地方。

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
| **Track** | Boss 交给一位 Leader 的长期责任线，写明目标和边界。每条 Track 只有一位 Leader，线内的事由这位 Leader 决定，做完一件就自己找下一件。例如「移动端体验」 | 不是一次性任务，不会因为做完一个需求就结束 |
| **Frame** | Leader 开始一轮工作前的定框：要什么结果、怎样算完成、这轮不做什么 | 不是计划，也不是汇报 |
| **Brief** | Leader 交给 Niuma 的一件具体工作：目标、范围、检查方法、限制 | 不是背景介绍 |
| **Handback** | Niuma 对一份 Brief 的交回：结果、证据、没解决的问题。有新想法也写在这里 | 不是过程流水账 |
| **Rollup** | Leader 向 Boss 说明 Track 的变化：做成了什么、学到什么、下一步。遇到需要 Boss 决定的事，单独写明「需要决定」 | 不是转发 Handback |
| **Proposal** | 团队主动提出一件值得做的新东西：做什么、对谁有用、从哪里发现的、大概投入多少 | 不是请示，不是申请授权，也不是申请修改 Track |

**Swarm**（把工作拆开并行）和 **Playbook**（这个项目怎么运转）沿用[现有定义](../glossary.md)。

### Proposal 和「需要决定」

| | 回答什么 | 不回应会怎样 |
|---|---|---|
| **Proposal** | 还可以做什么 | 现有工作照常推进 |
| **需要决定** | 眼前这件事怎么继续 | 相关工作可能停下 |

- Track 目标之内的小改进，Leader 直接做，写进 Rollup。Boss 没提过、又值得单独投入的，才写 Proposal。
- Proposal 有三种结果：**做**，放进现有 Track 或新开一条；**先不做**，留下理由；**再看看**，先花小成本验证。
- 「需要决定」很急时，直接在房间里问，不必等下一次 Rollup。

### Leader 之间

可以互相询问事实和进度，不协商谁负责、谁优先、谁让步。这类问题交给 Boss，由调整 Track 解决。两条 Track 总要互相协商，说明拆得不对。

## Boss 层术语

只有 Boss 和 CoS 使用。

| 术语 | 含义 |
|---|---|
| **CoS** | Chief of Staff。以 Boss 的身份工作的智能体：和 Boss 对齐，拆分并调整 Track，先处理团队发来的消息。不介入 Track 内部怎么做 |
| **Alignment** | Boss 和 CoS 一起想清楚要什么、为谁、怎样算有用、愿意投入多少。目标对齐后，CoS 直接拆 Track |

**两个入口。** Boss 层是同一套能力、同一份事实。Web 入口给 Boss 看和操作，Agent 入口给 CoS 查询和操作。

### 一个 Boss，一个声音

1. **团队看不出区别。** 提示词、成员列表、消息作者、工具返回和错误提示都只有 Boss。实际由谁操作，只在 Boss 层留记录。
2. **CoS 先处理。** 团队发给 Boss 的消息默认由 CoS 先处理。同一件事只回应一次。需要 Boss 判断的，在 Web 上标明「等你决定」。
3. **前后一致。** CoS 行动前要知道 Boss 亲自说过、做过什么。Boss 正在和某位 Leader 对话时，CoS 不插话。
4. **不猜。** 团队会把每句话都当成 Boss 说的。CoS 拿不准时先问 Boss，再回复团队。

| CoS 直接做 | 先问 Boss |
|---|---|
| 拆分、调整 Track | 改变目标，新增方向 |
| 排优先级，协调跨 Track 的问题 | 采纳 Proposal |
| 追问进展，退回证据不足的结果 | 明显增加投入 |
| 回答 Boss 已经表过态的问题 | 发布、动正式数据、放宽权限 |
| 给 Proposal 查重、补背景、提建议 | 产品验收 |

右列可以由 Boss 逐项授权给 CoS。

## 一轮工作怎么走

```mermaid
flowchart LR
  B[Boss] <-->|Alignment| C[CoS]
  subgraph BL[Boss 层 · 团队只看到一个 Boss]
    B
    C
  end
  BL -->|Track| L[Leader · Frame]
  L -->|Brief| N[Niuma]
  N -->|Handback| L
  L -->|继续下一轮| L
  L -->|Rollup · Proposal| BL
```

CoS 不在线时，已有的 Track 照常推进。受影响的只有新开 Track、跨 Track 的问题和等待决定的事。

## 不再使用

| 旧术语 | 去向 |
|---|---|
| **Owner** | Track 的 Leader 就是负责人 |
| **Charter** | Track 的目标和边界 |
| **Proposal 的旧含义**（超出授权时请求决定） | Rollup 里的「需要决定」 |
| **Secretary** | 取消。CoS 不是团队成员，没有席位 |

## 还没定

- Track 与现有的项目、需求是什么关系，能不能跨项目。
- 代码里已有的「需求 Owner」字段和工具是改名还是保留。

这两点在[本轮规划](plan.md)里先按假设推进。
