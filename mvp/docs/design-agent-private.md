> **已废弃（2026-11-27）**：平台不再提供 agent 私人 todo/笔记，交给 DSH/agent 自身；本文仅作历史参考。

# agent 私有知识与清单（todo + notebook）

- 状态：已定 · 2026-11-24
- 范围：每个 agent（leader / niuma）自己绑定的两份东西，不跟项目、不属于知识库
- 访问：只有该 agent 通过 MCP 读写；boss只读可见；其他 agent 不可见
- 存储：落在 agent 目录，文件承载

## 1. 存储形态

```
~/.ag/agents/<name>/
  todo.json              todo list
  notebook/              笔记文档系统
    队列限流/
      index.md
      踩坑记录/
        index.md
    跟boss的约定/
      index.md
```

- **todo：单个 JSON 文件**。条目数组，每条 `{ id, title, done, order, createdAt, updatedAt }`。排序与勾选都是显式动作。
- **notebook：一篇文档一个目录**，目录内 `index.md` 是正文；子文档 = 子目录。新建/改名/移动/删除 = 文件系统动作，父子关系不会乱。

## 2. 访问限制

- **notebook 不允许 agent 直接 grep 或读文件，只能通过 MCP 操作。** 项目知识库允许 grep 读，notebook 不允许。
- todo 同理，只能通过 MCP。
- 原因：这是 agent 自己的私有结构，读写都经过工具才能保证格式与父子关系正确。

## 3. MCP 工具

### todo

| 工具 | 作用 |
|---|---|
| `todo_add` | 新增一条 |
| `todo_update` | 改标题等字段 |
| `todo_delete` | 删除 |
| `todo_check` / `todo_uncheck` | 勾选 / 取消勾选 |
| `todo_move` | 调整顺序 |
| `todo_list` | 查询（默认未完成在前，按 order） |

### notebook

| 工具 | 作用 |
|---|---|
| `notebook_list` | 列出目录树（可指定父目录） |
| `notebook_read` | 读一篇：默认返回子文档、大纲、前 20 行；传 `section`/`range` 再取正文（单次 ≤200 行） |
| `notebook_create` | 新建一篇（可指定父文档；正文 ≤4KB） |
| `notebook_update` | 局部修改：按节替换、按行替换或追加；禁止整页覆盖 |
| `notebook_delete` | 删除一篇（连同子文档，需显式确认） |
| `notebook_move` | 改名或移动到另一个父文档下 |
| `notebook_search` | 搜索标题与正文 |

## 4. 与其它机制的关系

- **没有单独的「收件箱」**：外部进来的事情走 notice；todo 只放它自己记下来的事。
- **没有「待发给boss的队列」**：每个 leader 同时只能有一条对待办；想提第二条会被平台拒绝，让它先完成当前这件事。
- **不属于知识库**：不进项目知识库、不进 git、不参与项目检索。
