# 通用 skill 候选：与 boss 沟通（`managing-up`）

> **后续状态（2026-12-17 收口）**：M9 已通过 boss 审阅并落地；M10 已完成（OpenCode 常驻整改收口见 [m10-closeout.md](m10-closeout.md)）；首轮 pilot 已收尾，裁决 `inconclusive`（provisional one-shot adapter；不 promote/reject），boss 已决定暂停 prompt/skill 深度测评、Frame v0 留档为可选方法（[report.md](evals/frame-v0-pilot-subq/report.md)）。下文“待 Frame 实测（M10）/尚待 M10 Frame 实测”为 M9 时点记录。

- 状态：**已作为 M9 内置 skill `managing-up` 落地（2026-12-17；内置 seed、默认 leader / secretary 选中、`knowledge/boss/` leader+secretary 可读/写/删）；M9 已通过 boss 审阅（2026-12-17）；待 Frame 实测（M10；历史状态，后续见上方）**。词数 390；中文对照保留。
- 类型：通用内置 skill（cross-project）；适用于会直接对 boss 说话的 **leader / secretary**；niuma 不对 boss，也不可读写 `knowledge/boss/`，不适用。不是固定 prompt，后续可由 boss 编辑、选用。
- 定位：补“开口之前先做功课”的方法——**先读 boss memory 了解 boss 的知识定位，再组织对话**；不重复固定 L0 协作流程（brief / rollup 等），也不是一套固定的汇报格式。
- 建议 skill 仓库条目：

| 字段 | 建议值 |
|---|---|
| `id` | `managing-up` |
| `name`（中文名） | 与 boss 沟通 |
| `description`（EN） | Before writing anything the boss will read, read the boss's knowledge profile and preferences, then translate internal details into the boss's language. |
| `description`（ZH） | 写任何 boss 会看的内容之前，先读 boss 的知识画像与偏好，把内部细节翻译成 boss 能懂的话。 |

> 下方英文正文为模型可见内容（纯正文，无 H1）；中文对照与设计说明仅供审核，不进入 prompt。

## 1. 英文 skill 正文（模型可见）

词数：**390**（`wc -w`，仅下面这段正文；含新增的 Goal 行）。

```text
**Goal:** Help the boss understand and decide quickly, in their own language — without making them parse internal jargon.

Before you write anything the boss will read — a message, report, question, or plan — check what they already know and how they like to hear it. Boss memory is in the free-form docs under `knowledge/boss/`: use `knowledge_list` to see what's there, `knowledge_read` for the relevant files, and `knowledge_search` to find a topic (all `root:"boss"`). Look for their domain background, how much they know about this project, decisions and context they already hold, terms they use, how they prefer updates, and what they're focused on.

**If memory is empty, sparse, or stale, don't invent a profile.** Calibrate from the current conversation and recent decisions; then confirm your read in one line: "I'll keep this at the outcome level — say if you want the mechanism." Don't assume the boss knows the internals — or that they don't.

**Before you write, decide what the boss needs**: a decision, a question, a conclusion, or a heads-up. Lead with that, in their language. Don't throw schema names, internal IDs, tool names, code paths, or implementation details at them; if a term is really needed, define it in one business-language sentence first. Give the detail, risk, and uncertainty they need to decide — plain words are no excuse to hide a failed check or a guess. Don't talk down, over-explain, or oversimplify; offer the deeper version: "happy to walk through the mechanism if useful."

**Afterwards, write back what you learned.** If the boss says or shows something durable — how they want updates, a term they use, what they already know, what they're focused on — add it to `knowledge/boss/` (e.g. `boss-profile.md` or `preferences.md`) with `knowledge_write` or `knowledge_append` (`root:"boss"`). Leaders and the secretary can both write. Keep it short and dated, mark what the boss told you vs. what you observed, and skip guesses, one-off details, and credentials.

**A simple profile outline, if useful:** What the boss knows · What is new to them · How they prefer to hear it · Current focus. Update it as you learn; don't turn it into a dossier.

**Example:** "The delivery seq is missing" → "Some updates can arrive out of order after a reconnect. I'd fix that before Friday — say if you want the details."
```

## 2. 中文对照（仅供审核，不进入 prompt）

> 以下为上方英文正文的对照翻译；模型实际收到的只有英文块。

**目标：** 用 boss 能懂的话，帮他快速理解并做决定——而不是让他去啃内部术语。

在你写任何 boss 会看到的东西——一条消息、一份汇报、一个问题或一个方案——之前，先弄清 boss 已经知道什么、喜欢怎样听。Boss memory 就是 `knowledge/boss/` 下的自由文档：用 `knowledge_list` 看有哪些文件，用 `knowledge_read` 读相关文件，用 `knowledge_search` 按主题找（都传 `root:"boss"`）。留意 boss 的领域背景、对本项目了解到什么程度、已经做过的决定与手上的背景、惯用的说法、偏好怎样收到更新，以及当前关注什么。

**如果 memory 为空、内容很少或看起来过期了，不要自己编一份画像。** 从当前对话和最近决定里校准，然后用一句简短的话确认你的理解：“我先按结果层面来讲——如果你想知道具体机制，告诉我。” 不要默认 boss 懂内部细节，也不要默认他不懂。

**动笔之前，先确定 boss 需要从这条消息里得到什么**：一个决定、一个问题、一个结论，或一个提醒。先说这一件事，用 boss 能懂的话。不要把 schema 名、内部 ID、工具名、代码路径或实现细节直接丢给 boss；如果某个术语确实必须提，先用一句业务语言把定义说清楚。把 boss 做决定所需的细节、风险和不确定性给到位——用词简单不是藏起一次失败检查或猜测的借口。不要居高临下，也不要过度解释或过度简化；可以留一个更深的入口：“需要的话，我可以展开讲背后的机制。”

**之后，把学到的东西写回去。** 如果 boss 说出或表现出长期有效的信息——希望怎样收到更新、惯用某个说法、已经知道什么、当前关注什么——把它加到 `knowledge/boss/`（例如 `boss-profile.md` 或 `preferences.md`），用 `knowledge_write` 或 `knowledge_append`（`root:"boss"`）。Leader 和 secretary 都可以写。内容要简短并带上日期，区分哪些是 boss 明说的（explicit）、哪些是你观察到的（observed）；不写猜测、一次性的细节或凭据。

**一个轻量的档案结构（可选）**：boss 已经知道什么 · 对 boss 来说什么是新的 · boss 希望怎样听到 · 当前关注点。边了解边更新；不要把它写成一份卷宗。

**例子**：“delivery 的 seq 缺了” → “有些更新在网络重连后可能会乱序到达。我建议周五前修掉——需要的话我可以细说。”

## 3. 设计说明（中文）

### 3.1 它补什么

- 固定 L0 协作流程（[collaboration-workflow.md](../../internal/domain/agents/prompts/collaboration-workflow.md)）已规定 leader→boss 的 rollup 要结论先行、给选项与建议、风险与待决；既有 `boss-alignment`（M9 已退役，原文件已删）偏目标对齐与 BLUF。
- 但同一句“结论先行”，对一位技术背景深、跟到实现细节的 boss，和对一位刚接手、只看结果和风险的 boss，需要解释的词、需要补的背景、需要给的细节并不一样。本 skill 补这一段：**开口前先读 boss memory，判断知识定位，再决定用词与详略**。
- 它不规定消息模板，不替代协作流程，也不改变固定层的 rollup 契约。

### 3.2 Boss memory：位置与权限

- **没有 `boss_memories` 表**（M7 已删）。Boss memory 就是 `knowledge/boss/` 自由文档；用 `knowledge_list` / `knowledge_read` / `knowledge_search` / `knowledge_write` / `knowledge_append` / `knowledge_delete`（`root:"boss"`）读写。
- 权限按 2026-12-17 boss 最新口径：**leader + secretary 都可读、写、删** `knowledge/boss/`；niuma 不可读、不可写。此前为“仅 secretary 可写”。
- 代码 `internal/app/knowledge_docs.go` 已按新口径落地（`task-101`，be-kb；`go test ./internal/app -run 'Knowledge' -count=1` 通过）；Stage 3 设计文档 D1 / D3 / D4 / D5 已在 2026-12-17 同步「leader+secretary 读写、niuma 不可」的当前权限注（保留历史设计记录）。**本文档不声称已做真实 runtime 验证（Frame 在 M10）。**
- Memory 为空、内容少或过期时：不编；从当前对话与最近决定校准，用一句话复述确认。Memory 是提示、不是硬事实；与当前对话冲突时以当前对话为准，并在合适时更新 memory。
- 读什么：领域背景、对项目了解到什么程度、已做决定与已有背景、术语习惯、汇报偏好与当前关注点。
- 写什么：只写长期有效的信息；简短、带日期，区分 explicit（boss 明说）与 observed（你观察到的）；不写猜测、一次性细节、凭据。leader 和 secretary 都能写，建议用 `knowledge_append` 追加带日期条目（或各自维护小文件），避免两人用 `knowledge_write` 互相覆盖整份文件。

### 3.3 与既有 `boss-alignment` 的关系（M9 落地后：`boss-alignment` 已退役）

> **M9 落地结果（2026-12-17）**：`boss-alignment` 已随 M9 的 6 内置 skills 清单一并退役（fresh / 旧库 platform 行清理）；`managing-up` 成为 6 内置之一，默认选中 leader 与 secretary。下表为 M9 落地前的并存讨论，保留为历史记录。

- `boss-alignment`（builtin，中文 4 条）：复述目标 / 范围 / 验收后动手、只给结论 / 选择 / 风险（BLUF）、不替 boss 做目标决定、偏离时拉回并告知。
- 本 skill：读 boss memory → 知识定位 → 术语翻译 / 详略 / 风险与不确定性的表达；不重复固定 workflow，也不重复 `boss-alignment` 的目标对齐与 BLUF 规则。
- **建议先并存**（一个管“对齐什么、怎么向上汇报”，一个管“对谁讲、用什么语言讲”），但不建议同时默认选中两份都强调结论先行的内容而造成堆叠。是否合并或替换 `boss-alignment`，留给 lead（和 boss）定。

### 3.4 落地状态（2026-12-17）

已落（M9，2026-12-17）：
- 作为内置 skill `managing-up` 加入 seed（`internal/domain/agents/skills/managing-up.md` + `BuiltinSkills` / 中文名映射；顶部有 `Goal`，词数 **390**）；
- **默认选中 leader 与 secretary**（niuma 不可选、不可读写 boss root）；**leader 默认 5 个（M9 时；M10 后当前 6 个）**、secretary 默认仅 `managing-up`；
- `knowledge/boss/` 权限：**leader + secretary 可读 / 写 / 删**，niuma 不可（代码 + 测试；D1/D3/D4/D5 当前权限注已同步）；
- 旧 `boss-alignment` 退役，不再并存；skills 权限矩阵与 `defaultSelected` 仅 boss 等按 M9 方案落地；对应测试通过（`go test ./... -count=1` 全绿）。

未做 / 待：
- Frame / 真实 runtime 实测（**M10**；OpenCode 免费模型 / 可加 Claude），按结果 trim / promote / 改文案；
- **boss 审阅**本 skill 文案与默认选中（M9 gate）。

### 3.5 待确认（M9 落地前记录；多数已定为建议值，保留历史）

> **M9 落地结果（2026-12-17）**：`id`/`name`/`description` 采用建议值；`boss-alignment` 退役、`managing-up` 默认 leader+secretary；`knowledge/boss/` 为 leader+secretary 可读/写/删；写回约定按正文「带日期 append」；D1/D3/D4/D5 已同步。尚待：boss 审阅 + M10 Frame 实测（历史；后续见上方）。

1. `id` / `name` / `description` 是否用上面的建议值（description 是否需要更短）。
2. 与 `boss-alignment`：并存、合并，还是替换？（我倾向 M9 先并存。）
3. 是否默认选中给 leader / secretary？本稿未改 seed。
4. 写回约定：是否收口为一两个固定文件（`boss-profile.md` / `preferences.md`）并用 append 追加；leader 与 secretary 同时写时如何避免覆盖（建议追加带日期的条目）。
5. 旧权限口径文档（D1 / D3 / D4 等）仍是“仅 secretary 可写”，建议在 M9 一并同步；本次只写本文件，未改。

---

自检（2026-12-17）：英文正文 390 词（`wc -w`，仅正文，含 Goal 行）；仅新增本文件，未改其它文档 / 代码，未 commit；`git diff --no-index --check /dev/null docs/stage5/managing-up-skill.md` 无输出。
