# 项目知识库设计（修正版）

- 状态：**形态定稿，可能大改** · 2026-11-24
- 依据：`docs/research-knowledge-base.md`（调研）+ `docs/design.md` §9（已有原则）+ boss决定（记忆按条、只有 leader 写、不做阅读器）
- 一句话：**文件是真相，git 是版本，搜索走 grep；记忆一条一个文件；工具是动词。**
- **重要提醒：本设计没有经过真实项目、真实 agent 走完一轮的检验。** 样例 `samples/kb-aigc` 是手工模拟的。**预计架构（文件 + git）基本不变，可能大改的是 skill 与 MCP 的使用流程和指引**（记什么、何时记、怎么提升、怎么整理），实现时按「允许调整用法定稿、架构暂定」对待。
- **访问方式已定**：agent 不直接操作知识库目录。**读可以走 MCP，也可以直接 grep 文件；增、删、改一律走 MCP**，不允许它自己拼路径写文件。

## 1. 与调研结论的差异（我做的修正）

| 调研建议 | 修正 | 原因 |
|---|---|---|
| 记忆按「日期+作者」分文件、一行一条 | **一条记忆一个文件** | boss明确要求；单文件便于单独引用、supersede 和后续搬移 |
| 需求目录里放 `tasks.md` | **任务真源在数据库**，需求目录只放可选的任务笔记 | 避免文件与 DB 双写；Jira 式记录在 DB |
| 白板真源在 DB、知识库只存快照 | **白板数据是文件**，放需求目录，git 版本化 | 白板是可画的东西，版本化更有价值 |
| 需求关闭后移入 `archive/` | **原地只读，不搬** | boss定过：需求关掉，记录留在需求里；搬走会破坏引用路径 |
| 6 个固定顶层目录 | **5 个顶层 + 需求目录**，允许 leader 自由加子目录 | 平台给骨架，不限制发挥 |

## 2. 目录结构

```
<数据根>/projects/<projectId>/knowledge/     # 一个项目一个 git 仓库
  README.md                 项目是什么、目录约定入口
  MEMORY.md                 常驻索引：目标、硬约束、进行中需求清单、地图入口（≤120 行）
  inbox/
    2026-11-24-碎片.md      未整理的原始片段（追加，leader 决定何时提升）
  memory/
    m-7f2a.md               一条记忆一个文件
    m-8c1d.md
  notes/
    n-fts5-vs-vector.md     知识页：一页一个结论，可修订
  maps/
    topic-indexing.md       地图（MOC）：入口清单，每条一句「为什么从这开始」
    open-questions.md       悬而未决：矛盾、待boss确认
  requirements/
    req-17/
      README.md             目标、验收口径、硬约束（每次认领必注入）
      meetings/
        mtg-20261124-0900.md   会议记录：时间、参与者、结论、房间 id 与消息范围
      whiteboard/
        board.json          白板数据
        board.md            白板说明（可选）
      acceptance/
        acc-20261122-01.md  验收报告与结果，通过后不再改
      tasks/
        task-01.md          可选：任务的长篇笔记（任务本身在 DB）
```

## 3. 记忆文件格式

`memory/m-7f2a.md`：

```markdown
---
id: m-7f2a
ts: 2026-11-24T15:20+08:00
author: leader:ada
kind: decision          # decision | fact | constraint | preference | question | handoff
scope: req-17           # project | req-xx | task:xx
status: active          # active | superseded | merged | disputed
refs: [n-fts5-vs-vector, mtg-20261124-0900]
supersedes: m-6e11
---
搜索先用 grep，不建索引。
```

- 正文一句，超过两行就该写成知识页并在记忆里留链接。
- `supersedes` 表示取代旧条；旧条改 `status: superseded`，不删。
- 文件名与 `id` 一致，只分配不复用；改名同时改所有引用（`mem.check` 报 dangling）。

## 4. 知识页格式

```markdown
---
id: n-fts5-vs-vector
title: 搜索先用 grep
type: decision          # decision | fact | pattern | howto | question
scope: req-17
status: active          # active | superseded | archived
author: leader:ada
created: 2026-11-24
updated: 2026-11-24
summary: 一句话说明这页能回答什么问题（索引与注入用它）
refs: [m-7f2a]
---
## 结论
（第一段就是结论）
## 理由 / 反例
## 关联
- supersedes [[n-fts5-only]] —— 旧页假设有 GPU，已不成立
- informs [[req-17]] —— 验收口径引用本结论
```

## 5. 接口（MCP 工具）

命名原则：**工具名 = 动词 + 作用对象**，不把所有东西都叫 mem。

| 内容类型 | 工具 |
|---|---|
| 记忆 | `memory_capture`（记一条）、`memory_promote`（提升为知识页） |
| 知识页 | `note_write`（新建）、`note_append`（追加）、`note_edit`（按节/行局部修改） |
| 地图 | `map_write` |
| 关系 | `link_add` |
| 跨类型读取 | `kb_search`、`kb_open`、`kb_links`、`kb_context` |
| 整理与维护 | `kb_tidy`（整理）、`kb_check`（平台内部校验） |

参数、返回与错误码见 `docs/kb-mcp-tools.md`。权限：leader 全量；niuma 只读（`kb_search`、`kb_open`、`kb_links`）；boss全权限。

## 6. 上下文注入

只在一个时机自动注入：**认领/接管 leader 时**，随认领接口返回值下发：

1. `MEMORY.md`（≤120 行）
2. 进行中需求清单（一行一个）
3. 当前需求 `README.md`（目标、验收口径、硬约束，≤80 行）
4. 该需求最近 20 条记忆
5. `maps/open-questions.md` 的入口

总量硬上限 **≤8KB**，超了按「项目目标 > 需求验收口径 > 最近决定 > 其他」取舍。

会话中不许平台主动塞；系统提示常驻一句「拿不准就查」。

## 7. 版本与检索

- **git**：一个项目一个仓库；每次写操作 commit，commit 信息 `write(<tool>): <scope> <一句话>`，Author=agent id；不 rewrite 历史；需求验收通过打 tag `req/<id>/accepted`。
- **v1 不做 SQLite 索引**：知识库只有 markdown + git。搜索用 ripgrep：扫目录、解析 frontmatter 做过滤、返回命中文件与片段；短词、长词、混排一视同仁，不存在分词和兜底问题。
- **为什么不建索引**：一个项目几百条记忆、几十页知识，ripgrep 毫秒级；索引要同步、会不一致、还要重建和校验，解决的是我们还不存在的问题。
- **什么时候再加**：条目到几万、grep 明显变慢，或需要按相关度排序/结构化过滤时，把 `kb_search` 内部换成索引，接口不变。FTS5 的验证结果（`docs/validation-fts5.md`）留作那时的实现参考。
- **一致性**：文件是唯一真相，没有索引要同步；链接完整性靠 `kb_check` 扫描校验。

## 8. 演化规则

1. **追加优先**：新信息一律新建记忆，不改旧条。
2. **纠错**：新条带 `supersedes`，旧条标 `superseded`，默认读仍可查。
3. **重复**：`mem.tidy` 保留最早一条为 canonical，其余标 `merged` 并链过去；不改原文。
4. **矛盾**：不确定时写 `question` 进 `maps/open-questions.md`，见boss时确认；确认后写 `decision` 取代双方。涉及boss口径的直接走知会。
5. **提升**：被引用两次以上、或连续出现的记忆 → 提升为知识页。
6. **不删除**：一律用状态标记，物理清理交给 git 历史。

## 9. 界面

不做阅读器。平台只提供：项目详情里的「知识库」入口（显示路径、最近变更、`mem.context` 预览），以及用编辑器打开目录。boss想看历史就 `git log`。

## 10. 待验证

1. git 提交频率（每次写一 commit）在密集写入下的耗时可接受范围。
2. **知识库的真实使用（未验证，可能推翻本设计）**：
   - 真实 agent 拿到注入包后会不会先搜再写，还是上来就记；
   - 开完会能不能挑出该记的两三条，记多记少的倾向；
   - 口径变更时会不会先搜到旧条再做作废，还是又记一条重复；
   - MEMORY.md 这种手写索引能否长期维护不膨胀；
   - 真实项目跑一个月后的条目量、检索命中率、整理成本。
   没有这批数据之前，本设计只能算「形态提案」，不算定稿。
