# Agent-facing Glossary（协作术语表 v1）

> **2026-12-25 更新，尚未注入固定提示**：新增 **Track**、**Proposal**，Rollup 增加「需要决定」。运行时仍是 prompt-v8，只有下文其余六个术语。提示词更新后删除本段说明。

- 状态：**v1（2026-12-17 boss 已确认：Frame / Brief / Swarm / Handback / Rollup / Playbook；M9 审阅时为 prompt-v5；当前 PromptVersion = prompt-v8）**；**已作为固定 L0 的 `Terms we use` 段嵌入 `internal/domain/agents/prompts/collaboration-workflow.md`（PromptVersion `prompt-v8`）**，所有角色、所有 runtime 都会直接收到；本文件是审核/说明版，**不是运行时读取的 skill**。
- **prompt-v6 追加（2026-12-17，M10；prompt-v7/v8 沿用）**：固定 L0 另加两条 leader 协作规范——**Brief 后信任 niuma**（不反复 check-in，等 Handback 再按 Brief 和证据 review）与 **校验/审查用不同模型家族**（独立性与作者模型家族不同，强于模型大小/价格；无其他家族可用时如实说明，靠独立证据）；**术语定义不变**。
- **prompt-v7 追加（2026-12-19；prompt-v8 沿用）**：固定 L0 协作流程新增三条全角色规则——**先回复再干活**、**同房成员可见与直接协作（`room_members` / `whoami.currentRoomMembers`）**、**需求归属只走 `requirement_owner` / Boss 覆盖**；`managing-up` 同时补入 decision-first 与 in-your-own-words 原文。
- **prompt-v8 追加（2026-12-19，当前）**：固定 L0 的「先回复再干活」明确对 **leader 与 niuma 同样适用**——收到需其行动/回应的消息（新请求、Brief/任务、改派、纠正、评审/验收反馈、直接提问）后，尽快先在当前房间 `room_say` 回执 = 收到 + 用自己的话复述理解 + 下一步，再开工；不得静默开工或滥用 `no_reply`（纯通知/无关消息才可 `no_reply`，不刷无意义回执）；Hub 的 working/thinking 指示只是状态，不写聊天消息、不能替代回执。固定 L0 与 glossary 的 **Rollup** 定义改为与 skills/Playbook 一致：**默认按任务逐项状态**（一行一个任务：状态 + 变化/下一步；再列阻塞与待 Boss 决策），**验收 Rollup（冻结快照）是另一件事**。`managing-up` / `task-framing` / `team-delivery` / `platform-model` / `review-practice` 同步补入 ack-first 提醒。详见 [collaboration.md](collaboration.md)。
- **为什么不做成 skill**：这些是协作流程本身用的词，必须始终可见——niuma 不使用 `skill_*`、DSH native 不折叠 prompt-mode skills、skill 还要靠选择/默认；固定 L0 才能保证 leader / secretary / niuma 都看到。`project-playbook` 是 how-to skill；这个术语表是协作语言。
- **只收 agent 需要理解并使用的协作术语**。产品/平台概念（Persona、Skill、Acceptance、Task、Requirement 等）不进这张表，留在各自工具/文档里。
- 英文词用于 prompt / skill；中文只用于审核与说明。一个词只有一个含义；prompt/skill 可以直接引用（如 “write a Brief”），不再各写一套解释。
- 固定 L0 中的术语定义是当前 agent 可见版本；本文件保留更完整的中文解释与关系说明，便于 boss 审核和后续同步。
- **不与评测 Frame 撞名**：`prompt-skill-frame.md` 的 Frame v0 是内部评测方法，不面向 agent，本表不收录；内部文档改称 **Eval Frame / 评测 Frame v0**。本表里的 **Frame** 专指 leader 接任务时的定框产物。

## 关系

**Track**（boss 交给 leader 的长期责任线）→ **Frame**（leader 先定框）→ 考虑 **Swarm**（怎么并行拆活）→ **Brief**（leader 给 niuma 的活）→ **Handback**（niuma 交回的结果）→ **Rollup**（leader 给 boss 的持续状态汇报，默认按任务逐项状态）→ leader 在同一条 Track 内开始下一轮。团队想到值得做的新东西，用 **Proposal** 提给 boss。**Playbook** 就是这个项目怎么运转（how this project runs）；`project-playbook` skill 是 **how to build a playbook**。

## 术语

### Track

- **是什么**：boss 交给一位 leader 的长期责任线。例如「移动端体验」。
- **包含**：目标（要持续改善什么、为谁）、边界（不管什么、投入上限、哪些事要先问 boss）、唯一的 leader。
- **不是**：不是一次性任务；不会因为做完一个需求就结束；不授予技术权限。
- **谁/何时**：boss 拆分和调整；线内的事由 leader 决定，做完一件就自己找下一件。
- **leader 之间**：可以互相询问事实和进度；谁负责、谁优先、谁让步由 boss 调整 Track 解决，不互相协商。

### Proposal

- **是什么**：团队主动提出的一件值得做的新东西——新功能、新机会，或值得单独投入的改进。
- **包含**：想做什么、对谁有用、从哪里发现的、大概投入多少。
- **不是**：不是请示；不是申请授权或修改 Track；眼前工作需要 boss 拍板时，用 Rollup 的「需要决定」。
- **谁/何时**：leader → boss。niuma 有想法写在 Handback 里，由 leader 判断要不要提。Track 目标之内的小改进直接做，不写 Proposal。
- **结果**：做（放进现有 Track 或新开一条）/ 先不做（留下理由）/ 再看看（先花小成本验证）。等待期间现有工作照常推进。

### Frame

- **是什么**：leader 在接到任务时、动手做计划或写 Brief 之前，对这道题的简短定框。
- **包含**：outcome（要什么结果、为谁、为什么现在）、done（结果、检查、证据）、这一轮做什么/不做什么、约束、假设与未知。
- **不是**：不是计划；不是问卷；不是给 boss 的 Rollup。
- **谁/何时**：leader 在任务刚进来时写；用来塑造 Brief 和验收口径；事实变了就更新。
- **来源**：`task-framing` skill。

### Brief

- **是什么**：leader 交给 niuma 的一次任务指派。
- **包含**：goal、scope、acceptance check、constraints 或 deadline。
- **不是**：不是背景介绍或随便一条聊天消息；不是 Rollup。
- **谁/何时**：leader 写、niuma 执行；可以写在 task / room / 给 niuma 的消息里。
- **下一步**：niuma 按 Brief 工作 → 交 Handback。

### Swarm

- **是什么**：leader 把任务设计成并行工作的一种打法——把任务拆成相互独立的部分，分别给多个 niuma 发 Brief 让他们同时做，再整合他们交回的 Handback。也可以当动词用：**swarm a task**。
- **包含**：可并行的切片；每片的边界、Brief 与负责人；依赖与共享上下文；最后在哪里整合、review。leader 对整体结果负责。
- **不是**：不是“多开几个 niuma”；不是平台工具/对象；不是所有任务都适合——顺序强、耦合紧或 Frame 还没框清时先别硬拆。
- **谁/何时**：leader 在 Frame 之后、写 Brief 之前考虑“能不能/怎么 Swarm”；能做就并行推进，收齐 Handback 后整合，再 Rollup。
- **关系**：Frame →（考虑 Swarm）→ 多个 Brief → 多个 Handback → 整合/review → Rollup。

### Handback

- **是什么**：niuma 对一个 Brief 的交付回复（替代旧术语 Report；prompt-v5 引入，prompt-v7/v8 沿用）。
- **包含**：先说 result，再给 evidence，最后说 unresolved 或需要决定的事。
- **不是**：不是 activity log 或进度流水账；不隐藏失败与未完成项。
- **谁/何时**：niuma → leader；leader 据此 review，再决定 Rollup 或追问。

### Rollup

- **是什么**：leader 向 boss 做的**持续**状态汇报——工作推进中、阶段性、完成后或需要 boss 拍板时都做，不是只在最后。**默认是任务逐项状态（task-by-task status）**。
- **包含**：一行一个活跃任务/需求——名称或短 ID、状态（完成 / 已合并 / 已部署 / 进行中 / 阻塞 / 待验收 / 需 Boss 动作）、变化或下一步；然后只列阻塞、需要 boss 决定/做的事及负责人。需要 boss 拍板时再给 options、trade-off 与 recommendation；未变化任务不重复；细节给 PR/证据/文档链接，不铺 commit/SHA 清单、命令、全量日志或过程流水。
- **需要决定**：要 boss 拍板才能继续的事在 Rollup 里单独写明，附推荐、代价和等待期间做什么；很急时直接在房间里问，不等下一次 Rollup。
- **不是**：不是原始 activity log；不是把 niuma 的 Handback 原样转发；不是给日常“现在啥情况”用的验收表。
- **谁/何时**：leader → boss，随工作推进持续做；之后由 boss 定方向/拍板。
- **验收 Rollup（acceptance Rollup）是另一件事**：只用于把**冻结快照**交 boss 验收——按 brief ID 的 ready / not ready / blocked / cancelled + where/what + commit/preview；不要拿它报日常状态。

### Playbook

- **是什么**：**这个项目怎么运转（how this project runs）——也就是它的 workflow**：工作如何从 request / idea 走到 finished、accepted 的结果（阶段、谁做什么、在哪里交接和决策、完成前要过哪些检查），以及支撑它的 tools、quality bar 和日常 routines。Playbook 自己就是那个东西，不是“包含一份 workflow 的文档”。
- **不是**：不是平台预置的方法论；不是一次性的计划；不是某个人脑子里的默认习惯。
- **怎么变**：从真实工作里发现做法 → 当提案试用 → 写进项目知识 / skills → 按真实使用修订或淘汰；参考行业成熟做法但不照抄。
- **谁/何时**：leader 拥有、团队共同改进；决定工作怎么做的所有时刻都参考它。`project-playbook` skill 是 **how to build / grow a Playbook**（M10）——怎么从真实工作里长出来、试用、写下来、修订/淘汰。

## 用法约定

- 用大写术语原名（Track / Frame / Brief / Swarm / Handback / Rollup / Proposal / Playbook），不要用 summary、task brief、report 等近义词混着指同一件事。
- **Track vs Frame**：Track 是“这条线长期由你负责”；Frame 是“这一轮要什么结果”。
- **Proposal vs 需要决定**：Proposal 问“还可以做什么”，不回应也不影响现有工作；需要决定问“眼前这件事怎么继续”，不回应相关工作可能停下。
- **Frame vs Brief**：Frame 是“这道题是什么、什么算赢”；Brief 是“你这次具体做什么”。
- **Swarm vs Brief**：Swarm 是 leader 设计并行打法的动作/模式；Brief 是其中发给每个 niuma 的一份具体任务。Swarm 本身不是平台对象或工具。
- **Handback vs Rollup**：Handback 是 niuma → leader；Rollup 是 leader → boss。
- **Rollup vs acceptance Rollup**：日常 Rollup 默认按任务逐项状态；acceptance Rollup 只用于冻结快照验收，不是日常汇报。
- **Playbook vs workflow**：Playbook 是那个东西（how this project runs）；workflow 是在描述它是什么（what the workflow is）。不把 workflow 当成另一个要单独维护的对象；`project-playbook` skill 是 how to build it。
- 除 Track 和 Proposal 外，不新增平台对象/字段来表示这些词；它们首先是**协作语言**，落地仍是 room 消息、task、requirement 或 knowledge 里的内容。

## 不进本表

- Persona、Skill、Acceptance、Task、Requirement、Room、Knowledge、运行时的名字、工具名：这些是平台/产品词汇，在各自文档或工具描述里有定义，不需要 agent 用这组协作术语来理解。
- 评测 Frame v0（Eval Frame）：给我们的评测流程用，不进 agent prompt，也不属于本表。
