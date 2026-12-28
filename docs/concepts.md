# 方法论

Agent Groups 要解决一件事：**人怎么放心地把事情交给一群 Agent，不用一直盯着。**

我们的答案是一套方法论：怎么组织人，怎么推进事。Hub 是按这套方法论做的平台。**平台是工具，不是约束。**

> **当前状态**：产品按 [restart 设计](project/prd.md) 推进第一个可用版本，阶段目标见[当前目标](project/strategy.md)。为什么做它，见[创始人来信](../FOUNDERS-LETTER.md)。

## 怎么组织人：三层

| 层 | 做什么 |
|---|---|
| **Boss / CoS** | 决定做什么，验收结果。CoS（Chief of Staff）是 Boss 身边的智能体，用 Boss 的身份工作；团队只看到 CoS，看不到 Boss（只有 Boss 侧看得到 CoS 与 Boss 的关系） |
| **Leader** | 接下 issue，框定任务，交给 Niuma，对结果负责，向上汇报 |
| **Niuma** | 完成一个 task，交回结果 |

## 怎么推进事：从 Track 到 Proposal

项目分成几条 Track，每条 Track 下有很多 issue。一个 issue 这样往前走：

```text
issue ── Framed by Leader ──→ task ── Brief to Niuma ──→ working ── Handback to Leader
```

issue 和 task 是要做的事，Frame、Brief、Handback 是推动它们往前走的动作。一个 issue 会拆成几个 task，每个 task 各走一遍后半段。

Leader 和 Boss / CoS 之间还有两个动作：**Rollup** 持续汇报、邀请验收，**Proposal** 提议增加一个 issue。

| | 是什么 |
|---|---|
| **Track** | 项目长期维护的业务线，说明项目分成哪几块。和 Leader 没有绑定，一位 Leader 可以管几条，也可以只管一条 |
| **Frame** | Leader 框定一个 issue 的过程：弄清动哪一块、拆成哪几个 task、怎样算完成 |
| **Brief** | Leader 把一个 task 交给 Niuma |
| **Handback** | Niuma 对照 Brief 交回成果 |
| **Rollup** | Leader 持续向上汇报：做完了什么、哪些可以一起验收、谁在做什么。像日报和周报 |
| **Proposal** | Leader 向上提议增加一个 issue |

中间最要紧的是 Frame。**先想好怎样算完成，再倒推要做什么。** 框得够具体，Niuma 不用猜，Leader 不用盯，Boss 看结果就能判断。

## Playbook：每个项目自己的六个词

这六个词在哪里都是同一个意思，落到项目里要具体。例如 Handback，软件项目交 PR 和测试报告，研究项目交结论和原文出处。

所以项目开始时，CoS 会和你聊清楚：分哪几条 Track，任务怎么框定，交回什么，怎么汇报。聊出来的结果就是这个项目的 **Playbook**，团队照着做，随时可以改。[Agent Groups 自己的 Playbook](project/playbook.md) 可以当例子看。

## Hub 提供什么

| 能力 | 用来 |
|---|---|
| CoS Chat | 聊着把事情安排好，也帮你写出 Playbook |
| 项目、issue、task | 记录和跟踪要做的事 |
| Room | 团队沟通 |
| 白板和文档 | 一起写东西 |
| 知识和记忆 | 留下学到的 |
| Node 和 Runtime | 让不同的 Agent 在不同机器上工作 |

## 第一次使用

1. **Setup**：接入一个 Node，创建 CoS。
2. **CoS Chat** 浮在页面上，走到哪都在。接下来都在这里聊，聊出来的东西会直接出现在页面上：
   1. 创建项目，准备目录或 repo
   2. 聊项目，写清六个词，也就是这个项目的 Playbook
   3. 创建首批 issue
   4. 创建首个 Leader，选 Node 和模型
   5. 开始首批任务

Agent Groups 也用 Hub 开发自己，是它的第一个项目。
