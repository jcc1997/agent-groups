# boss memory 设计

- 状态：设计稿 · 2026-11-26
- 定位：挂在项目下的「boss意图/认知」记忆，leader 维护；不是规则、不是知识库、不是任务。
- 参考：[Claude Code memory](https://code.claude.com/docs/en/memory)（CLAUDE.md vs auto memory）、[Codex memories](https://learn.chatgpt.com/docs/customization/memories.md)、[ChatGPT memory](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)

## 1. 它是什么

boss一开始只给了「一个想法」，不知道需求规格、取舍、验收口径。leader 要在每次和boss说话前，知道「boss现在理解到哪、确认过什么、在意什么、还不知道什么」。这些是**关于boss的语义记忆**，存在项目下，跨会话、跨 leader 保留。

只记三类东西：

1. boss说过/确认过的事实（含否决）；
2. boss的偏好与认知边界；
3. leader 解释过并达成共识的概念。

不记：对话流水、项目知识、任务状态、沟通技巧。

## 2. 存储

表 `boss_memories`：

| 字段 | 说明 |
|---|---|
| `id` | 主键 |
| `project_id` | 挂在项目下 |
| `category` | **自由字符串**，不做枚举校验（如 共识/期望/否决/术语/待确认） |
| `text` | 一条语义记忆，一句话 |
| `source` | 可选：来源（聊天消息 id / 需求 id），用于追溯 |
| `created_at` / `updated_at` | 时间 |

只 leader 读写，niuma 不可见。过期记忆直接改或删；变更靠运行记录里的工具调用追溯，不做历史版本。

## 3. 工具

| 工具 | 入参 | 说明 |
|---|---|---|
| `boss_memory_read` | 无 | 返回本项目全部记忆；超过 8KB 时按更新时间截断并标记 truncated |
| `boss_memory_add` | `category`、`text`、`source?` | 追加一条 |
| `boss_memory_update` | `id`、`category?`、`text?`、`delete?` | 修改/删除 |

没有专用分类枚举、没有状态机、没有 confirm 工具。「boss确认了」就是一条普通的语义记忆。

## 4. 内容示例

| category | text | source |
|---|---|---|
| 共识 | 已向boss解释过「验收打回」：打回不是失败，是需求继续改；boss理解并接受 | msg_xxx |
| 期望 | boss期望打开应用第一屏就能看到本月结余 | msg_yyy |
| 否决 | boss否决了自动把家人拉进账本，要求手动填邀请码 | msg_zzz |
| 术语 | boss说的「账本」= 一个家庭空间，不是单个文件 | msg_xxx |
| 待确认 | 导出格式是 Excel 还是 CSV，boss还没表态 | msg_aaa |

## 5. 读取与注入

- leader 每次和boss对话前调用 `boss_memory_read`。
- 注入给 leader 的上下文有上限：默认返回最新/最重要的条目，总量 ≤8KB；更多内容让 leader 按需再读（v1 先全量读，超限截断）。
- 不注入 niuma；niuma 需要boss口径时，由 leader 转写成任务/验收标准。

## 6. 与规则的关系

- **不是强制规则**：boss说「以后都用中文汇报」可以写进记忆，但真正的强制约束在 skill/系统提示里。
- **不是需求依据**：需求必须来自boss明确许可；记忆只帮助 leader 理解boss。
- **不是知识库**：项目事实、决策、约束进知识库；关于boss本人的认知进 boss memory。

## 7. 后续

- 给boss一个只读视图（看 leader 对自己的理解），可纠正是下一版的事。
- 跨项目通用偏好（如「boss喜欢先看结论」）暂不做，先按项目。
- 注入摘要/整理（像 Claude 的 MEMORY.md 索引）等条目多了再做。
