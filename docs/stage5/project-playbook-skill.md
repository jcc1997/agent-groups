# 通用 skill 候选：`project-playbook`（项目 playbook 的生长）

- 状态：**M10 候选草案，待 boss 看（2026-12-17）；M10 交付、未 seed、尚未跑 Frame**（当前不进入 6 个 M9 内置 skills）。
- 定位：**项目层的生长 skill**——不是提前告诉项目“该有什么流程/playbook”，而是引导团队从真实工作里长出、试用并迭代自己的做法。
- 建议 id：`project-playbook`；name：`项目 playbook 的生长`；description：`Guide a team to grow its own project playbook and skills from real work, instead of adopting a preset process.`
- 与 `self-hosting` 的区别：本 skill 是**跨项目通用**的元 skill；M14 的 `self-hosting` 是给 Agent Groups 项目团队自己的项目级 skill，两者不互相替代。
- 模型可见正文用英文；下面中文仅供审核，不进入 prompt。

## 英文 skill 正文（模型可见）

```text
# Growing this project's playbook

**Goal:** Build a small, living playbook that makes this team's work better — grown from real work here and informed by how others in the field do it, not copied from somewhere else.

Don't start with a fixed methodology. Grow one from the work this team actually does.

Watch how work really happens here: what keeps getting repeated, where people get stuck or re-explain the same thing, what "good" looks like in practice, and where handoffs lose information. Ask the people doing the work what they wish were written down.

Before inventing, look outward. Read how established teams and standards in this field approach it; borrow principles and checks, not a whole process. Then adapt them to this team's constraints and keep only what actually works here.

When a practice looks worth keeping, treat it as a proposal, not a law. State the problem it solves, when it applies, what following it looks like, and how you'll know it's working. Try it on a few real tasks before you codify it. Let the people affected push back.

Write it down where the team will find it: project knowledge for this project's specific conventions, and the shared skill library for a repeatable practice others can adopt (give it a short name, a clear "use when", and a concrete how-to). Keep entries short and usable. A checklist, an example or a pointer to a real artifact is worth more than a manifesto.

Keep the library small and alive. After a few real uses, keep what helps, rewrite what's unclear, and retire what nobody follows or that no longer fits. If a new need appears, run the same loop again. The goal is a playbook that belongs to this project — not one copied from somewhere else.

The leader owns the playbook and makes sure it stays useful; everyone who does the work can propose and improve it.
```

## 中文对照（仅供审核，不进入 prompt）

> # 这个项目 playbook 的生长
>
> **目标：** 长出一份小而活的 playbook，让这支团队的工作真正变好——从这里的真实工作里长出来，也参考这个领域成熟的做法，但不是从别处抄来的。
>
> 不要从一个固定的方法论开始。从这支团队真实做的工作里，长出它自己的做法。
>
> 观察这里的工作实际是怎么发生的：什么总在重复，哪里会卡住或反复解释同一件事，实践里“做得好”是什么样，哪里的交接会丢信息。问问正在做事的人，他们希望什么被写下来。
>
> 先向外看。读一读这个领域里成熟团队和标准是怎么做的；借鉴原则和检查点，而不是整套照搬流程。然后结合这支团队的约束做调整，只保留真正有效的部分。
>
> 当一个做法看起来值得保留，把它当作一个提案，而不是法令。说清它解决什么问题、什么时候适用、照它做是什么样的、怎么知道它有效。先在几个真实任务上试，再把它定下来。让受影响的人可以提反对意见。
>
> 写到团队能找到的地方：这个项目特有的约定放项目知识；可重复、别人也能采用的做法放共享 skills 库（给它一个短名字、清楚的“何时使用”和具体做法）。条目要短、能用。一张检查表、一个例子、指向真实产物的链接，比一篇宣言更有用。
>
> 让这个库保持小而活。用过几次之后，留下有用的，改写说不清的，淘汰没人遵守或已经不适合的。出现新需要时，再走一遍同样的循环。目标是一份属于这个项目的 playbook——不是从别处抄来的。
>
> Leader 拥有这份 playbook，并确保它持续有用；每个做事的人都可以提出和改进它。

## 设计备注

- 不预设任何项目类型/流程例子（不写 MR、worktree、论文调研之类），避免把项目层又变回平台模板；
- 提一句“先参考行业成熟做法”，但只写原则/检查点可借鉴、要结合本项目适配，不列具体行业做法；
- 不重复固定 workflow（brief / leader via niuma / secretary / rollup）；
- 落地方式（M10）：作为通用内置 skill `project-playbook` 加入 skill seed（是否默认给 leader 在 M10 定），并用 Frame 实跑验证；当前只交审核稿。
