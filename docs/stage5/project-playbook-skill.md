# M10 内置 skill：`project-playbook`（项目 playbook 的生长）

- 状态：**boss 已确认；已作为 M10 内置 skill `project-playbook` 落地（2026-12-17）；7 内置之一、leader 默认 6 之一；M10 已完成（首轮 pilot 已收尾：`inconclusive`，provisional one-shot adapter，不 promote/reject；boss 已决定暂停 prompt/skill 深度测评、Frame v0 留档为可选方法；见 [report.md](evals/frame-v0-pilot-subq/report.md) 与 [m10-closeout.md](m10-closeout.md)）**。
- 内置文件：`internal/domain/agents/skills/project-playbook.md`（H1 `# Growing this project's playbook`；正文 **568 词**，含 `**Goal:**` 首段）；seed/默认已落（leader 默认 6 = 除 `review-practice`）。
- 定位：**项目层的“建 Playbook”skill（how to build a playbook）**——不是提前告诉项目“该有什么流程”，而是引导团队从真实工作里长出、试用并迭代自己的 Playbook。Playbook 本身就是“这个项目怎么运转 / 它的 workflow”。
- 内置 id：`project-playbook`；name：`项目 playbook 的生长`；description：`Guide a team to build and keep its own project playbook — how this project runs — from real work, instead of adopting a preset process.`
- 与 `self-hosting` 的区别：本 skill 是**跨项目通用**的元 skill；M14 的 `self-hosting` 是给 Agent Groups 项目团队自己的项目级 skill，两者不互相替代。
- 模型可见正文用英文；下面中文仅供审核，不进入 prompt。

## 英文 skill 正文（模型可见）

```text
# Growing this project's playbook

**Goal:** Build a small, living playbook — the shared answer to how this project runs professionally and efficiently: its workflow from idea to done, and the tools, quality bar and routines that support it; grown from real work here and informed by how others in the field do it, not copied from somewhere else.

A playbook is how this project runs: its workflow. It is more than how people talk to each other. It is the shared answer to how work moves from a request or idea to a finished, accepted result — the stages, who does what, where handoffs and decisions happen, and which checks must pass before something counts as done — together with the tools the project uses, the quality bar it keeps, and the routines that make the work go smoothly. A software team may write down how changes are reviewed and tested, and how bugs are reported; a research group may write down how findings are shared and discussed. These are only illustrations — write down what this project actually needs to do its work well.

Don't start with a fixed methodology. Grow one from the work this team actually does.

Watch how work really happens here: what keeps getting repeated, where people get stuck or re-explain the same thing, what tools people reach for or work around, what quality checks get skipped, and where handoffs lose information. Ask the people doing the work what they wish were written down.

Before inventing, look outward. Read how established teams and standards in this field approach it; borrow principles and checks, not a whole process. Then adapt them to this team's constraints and keep only what actually works here.

When a practice looks worth keeping, treat it as a proposal, not a law. State the problem it solves, when it applies, what following it looks like, and how you'll know it's working. Try it on a few real tasks before you codify it. Let the people affected push back.

Write it down where the team will find it: project knowledge for this project's specific conventions, and the shared skill library for a repeatable practice others can adopt (give it a short name, a clear "use when", and a concrete how-to). Make the workflow the spine of the playbook: every entry should make a step easier to do well, or make the next handoff clearer. Include the tools, commands, links, templates and checks someone needs to do the work, not just principles. Keep entries short and usable. A checklist, an example or a pointer to a real artifact is worth more than a manifesto. If a step keeps repeating, make it a template, a script or a check so the efficient path is also the easy path.

Keep the library small and alive. After a few real uses, keep what helps, rewrite what's unclear, and retire what nobody follows or that no longer fits. If a new need appears, run the same loop again. The goal is a playbook that belongs to this project — not one copied from somewhere else.

The leader owns the playbook and makes sure it stays useful; everyone who does the work can propose and improve it.

The test: a new teammate could get set up, do a piece of work, and hand it off the way this project expects — without having to ask around.
```

## 中文对照（仅供审核，不进入 prompt）

> # 这个项目 playbook 的生长
>
> **目标：** 长出一份小而活的 playbook——**这个项目怎么专业、高效地运转**的共同答案：它从想法走到完成的 workflow，以及支撑它的工具、质量标准和日常做法；从这里的真实工作里长出来，也参考这个领域成熟的做法，但不是从别处抄来的。
>
> **Playbook 就是 how this project runs：它的 workflow。** 它不只是人们怎么说话。它是“工作如何从一个请求或想法走到一个完成、被接受的结果”的共同答案——分为哪些阶段、谁做什么、在哪里交接和决策、哪些检查必须通过才算“完成”，再加上这个项目使用的工具、坚持的质量标准，以及让工作顺畅的日常做法。软件团队可能会写下变更如何评审、如何测试，以及 bug 怎么提；科研小组可能会写下发现如何分享、如何讨论。这些只是示例——写这个项目把事做好真正需要的东西。
>
> 不要从一个固定的方法论开始。从这支团队真实做的工作里，长出它自己的做法。
>
> 观察这里的工作实际是怎么发生的：什么总在重复，哪里会卡住或反复解释同一件事，大家会用哪些工具或绕开哪些工具，哪些质量检查被跳过，哪里的交接会丢信息。问问正在做事的人，他们希望什么被写下来。
>
> 先向外看。读一读这个领域里成熟团队和标准是怎么做的；借鉴原则和检查点，而不是整套照搬流程。然后结合这支团队的约束做调整，只保留真正有效的部分。
>
> 当一个做法看起来值得保留，把它当作一个提案，而不是法令。说清它解决什么问题、什么时候适用、照它做是什么样的、怎么知道它有效。先在几个真实任务上试，再把它定下来。让受影响的人可以提反对意见。
>
> 写到团队能找到的地方：这个项目特有的约定放项目知识；可重复、别人也能采用的做法放共享 skills 库（给它一个短名字、清楚的“何时使用”和具体做法）。**让 workflow 成为骨架**：每条内容要么让某一步更容易做好，要么让下一次交接更清楚。把别人做事需要的工具、命令、链接、模板和检查写进去，而不只是原则。条目要短、能用。一张检查表、一个例子、指向真实产物的链接，比一篇宣言更有用。如果某一步总在重复，就做成模板、脚本或检查，让高效的路同时也是好走的路。
>
> 让这个库保持小而活。用过几次之后，留下有用的，改写说不清的，淘汰没人遵守或已经不适合的。出现新需要时，再走一遍同样的循环。目标是一份属于这个项目的 playbook——不是从别处抄来的。
>
> Leader 拥有这份 playbook，并确保它持续有用；每个做事的人都可以提出和改进它。
>
> 检验标准：一个新同事能按这个项目期待的方式把环境准备好、做出一份工作、把它交出去——而不用到处问人。

## 设计备注

- **目标与范围**：按 boss 2026-12-17 反馈，强调 **专业化、高效** 的运行——不只是协作，也包括工具链、流程、质量和日常做法；并明确 **Playbook = how this project runs（也就是 what the workflow is）**，不是另一个叫 workflow 的对象；`project-playbook` skill 是 **how to build a playbook**（Goal、首段、定位、写作要求已改）。
- 只给**轻量范围示例**（软件团队：变更如何评审/测试、bug 怎么提；科研小组：发现如何分享/讨论）；**不列工具清单**（不写 git/worktree/ticket/MR/自动化检查等），避免模型照抄；不写成固定要求/模板，具体项目自己长；
- 提一句“先参考行业成熟做法”，但只写原则/检查点可借鉴、要结合本项目适配；
- 不重复固定 workflow（brief / leader via niuma / secretary / rollup）；
- **落地状态（2026-12-17）**：boss 已确认；已作为 M10 第 7 个内置 skill `project-playbook` 落地（leader 默认 6 之一；`internal/domain/agents/skills/project-playbook.md`，正文 568 词含 H1）；seed/默认已落（旧库 schema>=9 补种）。**M10 首轮 pilot 已收尾（`inconclusive`；暂停深度测评，Frame v0 留档可选）；见 [report.md](evals/frame-v0-pilot-subq/report.md) 与 [m10-closeout.md](m10-closeout.md)**。
