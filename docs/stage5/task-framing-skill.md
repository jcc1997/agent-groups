# 通用 skill 候选：`task-framing`（接任务先定框）

- 状态：**候选草案，待 boss 看**（2026-12-17）；未加入内置 skill seed、未跑 Frame。
- 建议 id：`task-framing`（不叫 `frame`，避免和评测方法 **Frame v0** 撞名）；name：`接任务先定框`；description：`Help the leader turn a raw request into a clear, agreed frame before planning or delegating.`
- 定位：**leader 接到任务后的第一个动作**——在 plan / brief / requirement-design 之前，先把问题、结果、边界、约束和未知框清楚。不是固定 workflow 的替代，不写死项目做法。
- 模型可见正文用英文；下面中文仅供审核，不进入 prompt。

## 英文 skill 正文（模型可见）

```text
# Framing the task

**Goal:** Turn a raw request into a clear, agreed frame before the team spends time on plans or solutions.

When a task lands with you, don't jump to a plan or a solution. Take a short pass to frame it first. Read the context that matters: what the boss is really after and already knows, what the project has decided or tried, and what this request is actually asking for.

Answer these in a few lines you can share:
- What outcome are we trying to create, for whom, and why now?
- What does "done" look like — the result, the check, the evidence?
- What is in this round, and what is explicitly not?
- Which constraints matter: time, cost, risk, compatibility, people?
- What are we assuming, and what is genuinely unknown?

If the request is really a proposed solution, name the problem behind it and check whether this is the right shape. If two openings would lead to very different work, ask the boss only the question that changes the frame — with your recommendation — rather than silently picking one. If the frame is clear enough, state your assumptions and move on; don't turn framing into a questionnaire.

Write the frame where the work lives: the task, the room, or the brief for niuma. Keep it short — a paragraph and a few bullets beat a template. Use it to shape the brief and the acceptance check; carry it into requirement-design when the work becomes a formal requirement. When facts change, update the frame and tell the people it affects. A frame is not a plan; it's what the plan has to be true to.

The test: could someone else say what winning looks like without asking you again?
```

## 中文对照（仅供审核，不进入 prompt）

> # 接任务先定框
>
> **目标：** 在团队花时间做计划或方案之前，把一个原始请求变成一个清楚、有共识的框。
>
> 当任务落到你这里，先别跳到计划或方案。先花一小段时间把题框清楚。读需要的背景：boss 真正想要什么、已经知道什么，项目已经决定或试过什么，这个请求实际上在问什么。
>
> 用几行可以共享的话回答：
> - 我们要创造什么结果，为谁，为什么是现在？
> - “完成”是什么样——结果、检查、证据？
> - 这一轮做什么，明确不做什么？
> - 哪些约束重要：时间、成本、风险、兼容性、人？
> - 我们假设了什么，什么其实还不知道？
>
> 如果请求其实是一个已经想好的方案，先把背后的问题说出来，检查这个形状对不对。如果两种开局会导致很不一样的工作，只问 boss 那个会改变框的问题——带上你的推荐——不要默默替他选。如果框已经够清楚，说出你的假设然后往下走；不要把定框变成问卷。
>
> 把框写在活所在的地方：任务、房间，或给 niuma 的 brief。保持短——一段话加几个要点胜过模板。用它来塑造 brief 和验收口径；当工作变成正式需求时，把它带进 requirement-design。事实变了，就更新框并告诉受影响的人。一个框不是计划；它是计划必须对得上的东西。
>
> 检验标准：不用再问你，别人也能说出赢是什么样。

## 设计备注

- **为什么补**：当前固定 workflow 从“给 niuma 的 brief”开始；`requirement-design` 面向正式需求对象；在“任务刚进来 → 写 brief”之间没有给 leader 的通用动作。`task-framing` 填这个口：先把题框清楚，再计划/分工。
- **命名**：候选叫 `task-framing`；不叫 `frame`（会与 `prompt-skill-frame.md` 的评测 Frame v0 混淆）；中文名“接任务先定框”，显示 id 可用 `task-framing`。
- **落地建议**：作为第 7 个内置 skill，默认给 leader（leader 默认集变为 platform-model / team-delivery / task-execution / managing-up / task-framing）；secretary 可选；niuma 不对 boss，不默认。现在只是候选稿，**未 seed**。
- **与既有 skill 的关系**：不重复 `managing-up`（对 boss 怎么说话），不重复固定 workflow 的 brief/rollup；`requirement-design` 仍是正式需求/验收的对象化做法，`task-framing` 是它的前置通用动作。
- **Goal**：按要求正文首行带 `**Goal:**`；`**目标：**` 对照见中文。
