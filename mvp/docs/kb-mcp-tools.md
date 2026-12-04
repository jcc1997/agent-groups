# 知识库 MCP 工具说明

- 状态：设计稿 · 2026-11-24
- 对应：`docs/design-knowledge.md`、`skills/knowledge-base/SKILL.md`、样例 `samples/kb-aigc/`

每个工具写清四件事：**做什么、效果是什么、改哪个文件、写入什么内容**。

**读写粒度原则：读不整篇丢出去，写不整篇覆盖回来。**

- 读：`kb_search` 只给片段（≤200 字）；`kb_open` / `notebook_read` 默认只给摘要、大纲、前 20 行，正文按节或按行取，单次最多 200 行。
- 写：新建可以给全文（≤4KB）；已有内容的修改一律按节、按行或追加，禁止整页覆盖；单次写入 ≤2KB。
- 记忆天然一句话，不受影响。
- 目的：省 token、避免模型为改一句重写全文、避免把别的段落改坏。
所有写操作由平台串行执行：校验 → 写文件 → git commit。作者、时间、id 由平台生成，agent 不能伪造。

## 权限

| 工具 | leader | niuma |
|---|---|---|
| 写入类 9 个 | ✅ | ❌ |
| 读取类 4 个（`kb_search` `kb_open` `kb_links` `kb_context`） | ✅ | ✅ |
| 内部 1 个（`kb_check`） | ❌ | ❌ |

---

## 写入类

### `memory_capture` —— 记一条原子记忆

- **做什么**：把一句结论、事实、约束、偏好或疑问记进记忆库。
- **效果**：新增一条记忆；立即出现在检索结果里；当前需求最近的记忆列表会包含它。
- **改哪个文件**：新建 `memory/<YYYY-MM>/m-<id>.md`（按月分目录，可配置）。
- **写入什么**：

```markdown
---
id: m-7f2a
ts: 2026-11-24T16:20+08:00
author: leader:ada
kind: decision
scope: req-21
status: active
refs: [mtg-20261124-评审会]
supersedes: -
---
队列优先级分三档：付费加急、付费普通、免费；同档内按提交时间。
```

- **参数**：`text`（≤2 行）、`kind`（decision/fact/constraint/preference/question/handoff）、`scope`（project / req-xx / task:xx）、`refs?`、`supersedes?`
- **返回**：`{ id, path }`
- **错误**：`TOO_LONG`（超过 2 行，提示改用 `note_write`）、`INVALID_KIND`、`UNKNOWN_SCOPE`

### `note_write` —— 新建一页知识

- **做什么**：新建一个知识页；id 已存在时拒绝，改用 `note_edit` 按节修改（避免整页覆盖把别的段落冲掉）。
- **效果**：知识页可被 `kb_search` 命中、可被地图引用；覆盖时 git 保留旧版本。
- **改哪个文件**：`notes/n-<id>.md`（已有 id 则覆盖原文件）。
- **写入什么**：

```markdown
---
id: n-priority-model
title: 队列优先级模型
type: decision
scope: req-21
status: active
author: leader:ada
created: 2026-11-24
updated: 2026-11-24
summary: 回答「任务按什么顺序出队」，以及三档优先级的边界
refs: [m-7f2a, m-8c1d]
---
## 结论
...
## 理由 / 反例
...
## 关联
...
```

- **参数**：`id?`、`title`、`type`、`scope`、`summary`、`body`、`refs?`
- **返回**：`{ id, path }`
- **长度上限**：单次写入正文 ≤ 4KB，超出请拆成多次编辑。

### `note_append` —— 往知识页追加一段

- **做什么**：在已有知识页末尾追加内容，不重写全文。
- **效果**：保留原有内容和 git 历史；适合补案例、补反例。
- **改哪个文件**：目标 `notes/n-<id>.md`，在末尾追加。
- **写入什么**：`## 追加（2026-11-24）` 小标题 + 文本。
- **参数**：`id`、`text`
- **返回**：`{ ok, path }`

### `note_edit` —— 局部修改知识页

- **做什么**：按节或按行修改一页知识，不做整页重写。
- **效果**：只动目标范围，git 留旧版本；`status` 改成 `superseded/archived` 后默认检索不再返回。
- **改哪个文件**：目标 `notes/n-<id>.md` 的指定范围。
- **参数**：
  - `id`
  - `op`：`replace_section`（按标题替换一节）｜`insert_after`（在某节后插入）｜`replace_lines`（按行范围替换）｜`append`（文末追加）｜`set_status`
  - `target`：标题路径（如 `## 理由 / 反例`）或行范围（如 `24-31`）
  - `text`：替换或插入的内容（≤ 2KB）
  - `summary?`、`status?`
- **返回**：`{ ok, path, changedLines }`
- **错误**：`SECTION_NOT_FOUND`、`TEXT_TOO_LONG`、`PAGE_NOT_FOUND`

### `memory_promote` —— 记忆提升为知识页

- **做什么**：把一条或多条记忆整理成一页知识。
- **效果**：生成知识页；来源记忆标记为已提升并链接到新页。
- **改哪个文件**：
  - 新建 `notes/n-<id>.md`（内容由参数给出）
  - 修改来源记忆文件的 frontmatter：`status: promoted`、`promotedTo: n-<id>`
- **写入什么**：新知识页全文 + 来源记忆的状态与指针。
- **参数**：`memoryId`（单个或数组）、`title`、`type`、`scope`、`summary`、`body`
- **返回**：`{ noteId, path }`

### `link_add` —— 建立引用关系

- **做什么**：把两个知识对象连起来，并写明为什么连。
- **效果**：`kb_links` 能查到双向关系；知识页正文里不需要手写链接。
- **改哪个文件**：修改源对象文件的 frontmatter `refs` 数组（追加目标 id）。反查关系靠扫描各文件的 `refs`。
- **写入什么**：`refs` 追加一项；`links` 表新增 `(src, dst, why)`。
- **参数**：`from`、`to`、`why?`
- **返回**：`{ ok }`
- **错误**：`LINK_TARGET_MISSING`

### `map_write` —— 写一张地图

- **做什么**：把某一主题的入口整理成一页地图。
- **效果**：`MEMORY.md` 和检索都能指向它；接手的人从地图进入主题。
- **改哪个文件**：`maps/<name>.md`
- **写入什么**：

```markdown
# 队列主题地图

- [[n-priority-model]] —— 先看出队顺序
- [[m-7f2a]] —— 三档优先级的来源决定

使用建议：涉及「排队」「限流」「加急」先读第一条。
```

- **参数**：`name`、`entries`（`[{ target, why }]`）、`note?`
- **返回**：`{ path }`

### `kb_index_write` —— 更新 MEMORY.md

- **做什么**：更新常驻索引（项目目标、硬约束、进行中需求、地图入口、最近定过的事）。
- **效果**：下次认领注入的就是新版本；超过 120 行会被拒。
- **改哪个文件**：`MEMORY.md`（整页替换）。
- **写入什么**：固定五段结构，见样例 `samples/kb-aigc/MEMORY.md`。
- **参数**：`body`（完整 markdown，≤120 行）
- **返回**：`{ ok, lines }`
- **错误**：`TOO_LONG`（超过 120 行）

### `kb_tidy` —— 整理

- **做什么**：清理收件箱、合并重复记忆、更新地图、检查悬空链接。
- **效果**：默认 `dryRun:true` 只返回计划；执行后修改相关文件的状态标记，并产出一份报告。
- **改哪个文件**：被合并/作废的记忆文件 frontmatter（`status: merged` + `mergedInto`）、`maps/` 下地图、`inbox/` 下已处理文件（移入或清空已处理条目）。
- **写入什么**：状态、合并指针、地图新条目；不改记忆正文。
- **参数**：`scope?`、`dryRun?`
- **返回**：`{ report, changed: [...], diff? }`

---

## 读取类

### `kb_search` —— 搜索

- **做什么**：按关键词搜记忆和知识页，返回摘要与路径。
- **效果**：只读，不改任何文件。
- **检索策略**：ripgrep 扫知识库目录；解析命中文件的 frontmatter 做 scope/kind/type/status 过滤；返回文件路径、摘要和片段。不建索引、不分词。
- **返回**：`{ total, results: [{ id, type, title?, ts, author, kind, snippet, path }] }`
- **参数**：`query`、`scope?`、`kind?`、`type?`、`status?`、`limit?`（默认 8，上限 20）

### `kb_open` —— 打开（分块读取）

- **做什么**：按 id 或相对路径打开一条记忆/知识页/地图/需求资料。
- **效果**：只读。**默认不返回全文**：返回 frontmatter、标题大纲（每节标题 + 行号）、前 20 行和总行数；要看正文再按节或按行取。
- **参数**：`id`、`section?`（标题路径）、`range?`（如 `24-60`，单次最多 200 行）
- **返回**：
  - 默认：`{ id, type, path, frontmatter, outline: [{ heading, lines }], preview, totalLines }`
  - 指定 section/range：`{ id, path, range, text }`

### `kb_links` —— 看邻域

- **做什么**：列出一个对象的所有入链和出链。
- **效果**：只读。
- **返回**：`{ backlinks: [...], outlinks: [...] }`
- **参数**：`id`、`depth?`（默认 1，上限 2）

### `kb_context` —— 取注入包

- **做什么**：组装「接手/认领时该看的东西」：MEMORY.md、进行中需求、当前需求 README、最近记忆、未决问题。
- **效果**：只读；平台注入用它，agent 也可以主动调。
- **返回**：`{ memoryIndex, activeRequirements, requirementReadme, recentMemories, openQuestions, openTasks, sizeBytes }`
- **参数**：`scope`

---

## 平台内部

### `kb_check` —— 校验

- **做什么**：扫描知识库文件，检查 frontmatter 可解析、id 唯一、链接目标存在、没有悬空引用。
- **改哪个文件**：不改；只返回报告。
- **何时用**：每次 `kb_tidy` 后、CI、手改过文件之后。

---

## 一个最小的调用例

```text
kb_context({ scope: "req-21" })                     // 进来先读
kb_search({ query: "优先级 限流", scope: "project" }) // 有疑问先搜
memory_capture({ text: "...", kind: "decision", scope: "req-21" })  // 定了一件事
memory_promote({ memoryId: ["m-7f2a","m-8c1d"], title: "队列优先级模型", ... }) // 攒够了升页
map_write({ name: "topic-pipeline", entries: [...] }) // 更新入口
kb_index_write({ body: "..." })                      // 大事更新常驻索引文件
kb_tidy({ scope: "project", dryRun: true })          // 收尾时整理
```
