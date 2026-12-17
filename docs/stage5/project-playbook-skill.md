# 通用 skill 候选：`project-playbook`（项目 playbook 的生长）

- 状态：**M10 候选草案，待 boss 看（2026-12-17）；M10 交付、未 seed、尚未跑 Frame**（当前不进入 6 个 M9 内置 skills）。
- 定位：**项目层的生长 skill**——不是提前告诉项目“该有什么流程/playbook”，而是引导团队从真实工作里长出、试用并迭代自己的做法。
- 建议 id：`project-playbook`；name：`项目 playbook 的生长`；description：`Guide a team to grow its own project playbook and skills from real work, instead of adopting a preset process.`
- 与 `self-hosting` 的区别：本 skill 是**跨项目通用**的元 skill；M14 的 `self-hosting` 是给 Agent Groups 项目团队自己的项目级 skill，两者不互相替代。
- 模型可见正文用英文；下面中文仅供审核，不进入 prompt。

## 英文 skill 正文（模型可见）

```text
# Growing this project's playbook

**Goal:** Build a small, living playbook that helps this project run professionally and efficiently — covering how the team collaborates and the tools and practices it uses, grown from real work here and informed by how others in the field do it, not copied from somewhere else.

A playbook is more than how people talk to each other. It covers how this project runs professionally and efficiently: its workflow, the tools it uses, the quality bar it keeps, and the routines that make the work go smoothly. A software project may find that version control and worktrees, tickets and pull requests, automated checks and how bugs are raised belong in its playbook; a research group may have weekly meetings and shared papers. What belongs here is whatever this project needs to do its work well.

Don't start with a fixed methodology. Grow one from the work this team actually does.

Watch how work really happens here: what keeps getting repeated, where people get stuck or re-explain the same thing, what tools people reach for or work around, what quality checks get skipped, and where handoffs lose information. Ask the people doing the work what they wish were written down.

Before inventing, look outward. Read how established teams and standards in this field approach it; borrow principles and checks, not a whole process. Then adapt them to this team's constraints and keep only what actually works here.

When a practice looks worth keeping, treat it as a proposal, not a law. State the problem it solves, when it applies, what following it looks like, and how you'll know it's working. Try it on a few real tasks before you codify it. Let the people affected push back.

Write it down where the team will find it: project knowledge for this project's specific conventions, and the shared skill library for a repeatable practice others can adopt (give it a short name, a clear "use when", and a concrete how-to). Include the tools, commands, links, templates and checks someone needs to do the work, not just principles. Keep entries short and usable. A checklist, an example or a pointer to a real artifact is worth more than a manifesto. If a step keeps repeating, make it a template, a script or a check so the efficient path is also the easy path.

Keep the library small and alive. After a few real uses, keep what helps, rewrite what's unclear, and retire what nobody follows or that no longer fits. If a new need appears, run the same loop again. The goal is a playbook that belongs to this project — not one copied from somewhere else.

The leader owns the playbook and makes sure it stays useful; everyone who does the work can propose and improve it.

The test: a new teammate could get set up, do a piece of work, and hand it off the way this project expects — without having to ask around.
```

## 中文对照（仅供审核，不进入 prompt）

> # 这个项目 playbook 的生长
>
> **目标：** 长出一份小而活的 playbook，让这个项目专业、高效地运转——既包括团队怎么协作，也包括用什么工具、按什么做法做事；从这里的真实工作里长出来，也参考这个领域成熟的做法，但不是从别处抄来的。
>
> 一份 playbook 不只是人们怎么说话。它涵盖这个项目如何专业、高效地运行：工作流、用的工具、坚持的质量标准，以及让工作顺畅的日常做法。软件项目可能会把版本控制与 worktree、ticket 与 pull request、自动化检查、bug 怎么提等写进 playbook；科研小组可能会有每周的会议和论文分享。该写什么，取决于这个项目需要什么才能把事做好。
>
> 不要从一个固定的方法论开始。从这支团队真实做的工作里，长出它自己的做法。
>
> 观察这里的工作实际是怎么发生的：什么总在重复，哪里会卡住或反复解释同一件事，大家会用哪些工具或绕开哪些工具，哪些质量检查被跳过，哪里的交接会丢信息。问问正在做事的人，他们希望什么被写下来。
>
> 先向外看。读一读这个领域里成熟团队和标准是怎么做的；借鉴原则和检查点，而不是整套照搬流程。然后结合这支团队的约束做调整，只保留真正有效的部分。
>
> 当一个做法看起来值得保留，把它当作一个提案，而不是法令。说清它解决什么问题、什么时候适用、照它做是什么样的、怎么知道它有效。先在几个真实任务上试，再把它定下来。让受影响的人可以提反对意见。
>
> 写到团队能找到的地方：这个项目特有的约定放项目知识；可重复、别人也能采用的做法放共享 skills 库（给它一个短名字、清楚的“何时使用”和具体做法）。把别人做事需要的工具、命令、链接、模板和检查写进去，而不只是原则。条目要短、能用。一张检查表、一个例子、指向真实产物的链接，比一篇宣言更有用。如果某一步总在重复，就做成模板、脚本或检查，让高效的路同时也是好走的路。
>
> 让这个库保持小而活。用过几次之后，留下有用的，改写说不清的，淘汰没人遵守或已经不适合的。出现新需要时，再走一遍同样的循环。目标是一份属于这个项目的 playbook——不是从别处抄来的。
>
> Leader 拥有这份 playbook，并确保它持续有用；每个做事的人都可以提出和改进它。
>
> 检验标准：一个新同事能按这个项目期待的方式把环境准备好、做出一份工作、把它交出去——而不用到处问人。

## 设计备注

- **目标与范围**：按 boss 2026-12-17 反馈，强调 **专业化、高效** 的运行——不只是协作，也包括工具链、流程、质量和日常做法；Goal 已改。
- 只说“软件项目可能… / 科研小组可能…”作为范围示例（git/worktree、ticket/MR、自动化检查、bug 流程、周会/论文分享），不写成任何项目的固定要求；不列完整模板，具体项目自己长；
- 提一句“先参考行业成熟做法”，但只写原则/检查点可借鉴、要结合本项目适配；
- 不重复固定 workflow（brief / leader via niuma / secretary / rollup）；
- 落地方式（M10）：作为通用内置 skill `project-playbook` 加入 skill seed（是否默认给 leader 在 M10 定），并用 Frame 实跑验证；当前只交审核稿。
