# 项目级知识库调研：agent 记忆、编码 agent 项目记忆、人类笔记法

- 状态：调研完成（桌面调研，2026-11-24；未做本机运行验证）
- 范围：单机多 agent 平台的「项目级知识库」。约束：单机、多 agent、leader 负责写、SQLite 做索引、git 做版本
- 来源：只取一手（官方文档 / 项目 README / 官方工程博客），链接见 §7
- 读法：`【事实】`= 来源里写了什么；`【建议】`= 我们对本平台的提案，不是事实。§2–§4 只写事实，§5 起才写建议
- 产出：本文件；可执行部分见 §8「落地清单」
- 写权限：仅本文件

## 0. 三句话结论

1. **形态已经被验证过**：Letta 的 MemFS 是「Markdown 文件为真源 + git 版本 + 按需加载」，basic-memory 是「Markdown 文件为真源 + 本地 SQLite 索引」，两者合起来正是我们要的「SQLite 索引 + git 版本」形态。该抄的是它们的**加载策略与写入规则**，不是存储选型。
2. **上下文策略要「索引常驻、正文按需」**：Letta 把根目录记忆文件常驻、子目录靠索引按需读；Claude Code 的 auto memory 只加载 200 行/25KB 的 `MEMORY.md` 索引，主题文件按需打开。我们要照做，并给注入加硬预算。
3. **写入要「只追加 + 指针式覆盖 + 定期整理」**：Zep/Graphiti 用失效窗口代替删除，Mem0 Dream 用 supersede/merge，Letta 用 dreaming/defrag，CrewAI 用 consolidation——矛盾一律「新记录覆盖旧记录并留指针」，原文与历史留在 git 里。

## 1. 先摆我们的约束（来自 docs/design.md）

- 单机，只监听 127.0.0.1；SQLite 存索引，大块内容走内容寻址 blob；不做知识库阅读器，用户用 VS Code 打开目录翻。
- 多 agent：leader 写、下属（niuma）只读、boss全权限；leader 默认**不给直接文件读写工具**，只给 `mem.*` 动词（design.md §9「工具是动词，不是目录」）。
- 知识分两层：项目知识（挂项目、长期、多人共用）与 leader 私人笔记（挂 agent）。本文只讨论项目知识。
- 因此取舍一律优先：**可读、可 diff、可回滚、零外部服务**，而不是召回率最大化。

## 2. agent 记忆机制：别人怎么设计

### 2.1 Letta（MemGPT）：上下文分层 + git 版记忆文件系统

- 【事实】MemFS 是 agent 的长期记忆：一个属于 agent 的 git 仓库，投影成本地 checkout，agent 用普通文件工具读写；**每次记忆修改都会 commit**，可版本回溯、可冲突解决；后台记忆子 agent 用 **git worktree** 并发改记忆，再合回主记忆（[MemFS 文档](https://docs.letta.com/concepts/memfs/index.md)）。
- 【事实】加载策略是两级：仓库**根目录下的记忆文件每轮都进系统提示**（身份、用户偏好、持久项目事实、关键规则）；**带自己 `MEMORY.md` 索引的子目录默认不进上下文**，根索引只列它们，文件名/目录名当路标，agent 需要时再读（同上）。
- 【事实】记忆文件是带 YAML frontmatter 的 Markdown，`name` + `description` 让 agent 不读正文也能判断用途；`MEMORY.md` 是索引文件（同上）。
- 【事实】演化靠后台子 agent：`/init` 引导记忆初始化，`/doctor` 审计位置/重复/系统提示 token，**dreaming** 在后台回顾近期会话并整理记忆；大整理前会先备份记忆仓库，再拆大文件、合并重复、重构层级（[Memory & dreaming](https://docs.letta.com/configuration/memory/index.md)）。
- 【事实】Context Repositories 博文给了整理目标的量级：把记忆整理成 **15–25 个聚焦文件**；并明确「文件树常驻系统提示、frontmatter 提供描述、`system/` 目录标记哪些文件整篇常驻」([Context Repositories](https://www.letta.com/blog/context-repositories/))。
- 【事实】Context Constitution 把原则写死：上下文是稀缺资源、**渐进披露**（只把索引/摘要放上下文，正文按需加载）、效率（能动态检索出来的就不存记忆）、频繁变动的记忆放在系统提示末尾以减少 cache 失效（[Context Constitution](https://raw.githubusercontent.com/letta-ai/context-constitution/main/constitution/CONSTITUTION.md)）。
- 【事实·反面教材】旧版「共享 memory block」文档明确写了并发语义：`memory_insert` 追加安全、`memory_replace` 目标变了会失败、`memory_rethink` 整块重写**最后写者赢**；反模式是「多个 agent 同时 rethink 同一块 → 丢更新」，官方建议指定**一个 agent 当 owner 做重写**，其他 agent 只 append（[legacy shared memory](https://docs.letta.com/v1-sdk/memory/shared-memory/index.md)，标注 legacy）。
- 【建议】直接抄它三件事：① 文件为真源 + 每次改动 commit；② 根索引常驻、子目录按需；③ 后台整理用 worktree 隔离 + 人可 review diff。不抄它的「agent 身份/自我」叙事，我们记的是项目，不是某个 agent 的人格。

### 2.2 Mem0：抽取流水线 + 后台整理

- 【事实】写侧是四步：先查已有相关记忆，再让 LLM 从消息里抽「可复用的事实」，然后去重/embedding，最后抽实体；**当前自动抽取是加法的（ADD-only）**，例如用户在 Austin 搬到 Seattle 会新增一条而不静默改写旧条目，需要纠错就显式 `update`/`delete`（[How Mem0 works](https://docs.mem0.ai/core-concepts/how-it-works.md)）。
- 【事实】读侧多信号融合：语义、关键词（BM25）、实体、时间四路打分，实体信号在 Platform 上由图记忆支撑（同上）。
- 【事实】后台维护叫 Dream，三个动作：**Synthesis**（把多条记忆提炼成更高阶的 pattern 记忆，保留到原文的链接，additive 且幂等）、**Supersede**（新事实与旧事实矛盾时把旧标记为 outdated 并链到新事实，默认读仍返回历史、`latest_only=true` 才只看现状）、**Merge**（重复条目合并到 canonical，默认读隐藏被合并项）；**任何动作都不删除数据**（[Dream](https://docs.mem0.ai/platform/features/dream.md)）。
- 【事实】Mem0 自己也在 README 里把「单遍 ADD-only 抽取」当成卖点，替代早期的 LLM 判断 UPDATE/DELETE（[mem0 README](https://raw.githubusercontent.com/mem0ai/mem0/main/README.md)）。
- 【建议】抄它的**语义**：记忆条目不可变、矛盾用 supersede 指针、重复用 merge 指针、默认读含历史；不抄「每轮对话自动抽取」的时机与成本（见 §6）。

### 2.3 Zep / Graphiti：时序知识图谱

- 【事实】Graphiti 的核心模型：实体（带会演化的摘要）、事实/边（三元组 + **有效期窗口**：何时为真、何时被取代）、episode（原始输入，所有派生事实都可溯源到 episode）；信息变化时**旧事实被 invalidated 而不是删除**，可以查「现在为真」或「某个时间点为真」（[graphiti README](https://raw.githubusercontent.com/getzep/graphiti/main/README.md)）。
- 【事实】检索是语义 + BM25 + 图遍历的混合；刻意区别于 GraphRAG：Graphiti 是增量更新、反对批量重算，明确写「GraphRAG 用 LLM 摘要判断矛盾处理，Graphiti 用自动事实失效并保留时间历史」（同上）。
- 【建议】我们的「一行一条记忆」其实就是 episode 的轻量版：每条带时间、作者、scope，冲突用 supersede 指针而不是覆盖。图数据库不抄（§6）。

### 2.4 Cognee / GraphRAG：图谱检索的边界

- 【事实】Cognee 把文本/代码/会话变成「实体 + 关系 + 可检索 chunk」的图，核心操作 `remember` / `recall` / `improve` / `forget`，支持会话蒸馏把「被接受的教训」提升为长期记忆，也支持把记忆跑在单个 Postgres 上（[cognee README](https://raw.githubusercontent.com/topoteretes/cognee/main/README.md)）。
- 【事实】GraphRAG README 自己写了：这是研究项目，**已进入维护模式**，不再接新 PR/新特性；索引昂贵，要读文档并从小数据开始（[graphrag README](https://raw.githubusercontent.com/microsoft/graphrag/main/README.md)）。
- 【建议】「会话结束把教训蒸馏进长期记忆」这个动作值得抄（正好对上 design.md「每次完整谈话之后写知识」）；整套图谱管道不抄。

### 2.5 LangMem / MemoryOS：分层与热路径/后台

- 【事实】LangMem 给的是原语：模型可调用的 `manage_memory` / `search_memory` 工具（热路径写读）+ **后台 memory manager** 自动抽取、合并、更新；存储交给任意 store，官方接 LangGraph 的 Long-term Memory Store（[langmem README](https://raw.githubusercontent.com/langchain-ai/langmem/main/README.md)）。
- 【事实】MemoryOS 借操作系统内存管理做分层：短期（最近交互）、中期（按「热度」聚合的会话段）、长期（用户画像 + 知识），超阈值时向上一层提取（[MemoryOS README](https://raw.githubusercontent.com/BAI-LAB/MemoryOS/main/README.md)）。
- 【建议】「短期→中期→长期」的**提升动作**要抄（对应 design.md 的 `mem.capture` → `mem.promote`），但不要搞自动热度模型，提升由 leader 显式决定，可审计。

### 2.6 多 agent 框架里的共享记忆

- 【事实】CrewAI：一个统一 `Memory` 类，记忆按**层级 scope 树**（`/project/alpha`、`/agent/researcher`）组织；crew 内 agent 默认共享 crew 记忆，agent 可拿私有 scope；`memory.slice(scopes=[...], read_only=True)` 提供**跨多个分支的只读视图**；写入时用 composite 分数（语义 + 近因 + 重要性），保存时按相似度阈值（默认 0.85）让 LLM 在 keep/update/delete/insert_new 里选，批量写入还有 0.98 的批内去重（[CrewAI memory](https://docs.crewai.com/en/concepts/memory.md)）。
- 【事实】AutoGen：`Memory` 协议只有 `add`/`query`/`update_context`/`clear`/`close`，官方例子是 `ListMemory` 和 Chroma/Redis/Mem0 适配；官方只提供单 agent 的记忆协议与注入，**没有跨 agent 的项目记忆**，由应用自己拼（[AutoGen memory](https://microsoft.github.io/autogen/stable/user-guide/agentchat-user-guide/memory.html)）。
- 【事实】MetaGPT 的公开 README 把卖点放在「SOP + 角色流水线」（`Code = SOP(Team)`），没有把跨会话记忆层作为机制描述（[MetaGPT README](https://raw.githubusercontent.com/geekan/MetaGPT/main/README.md)）。
- 【建议】CrewAI 的「共享 + 私有 scope + 只读 slice」几乎就是我们的权限模型（leader 写、niuma 只读），直接照抄这个概念；不要照抄它的自动 consolidation，我们用显式整理任务。

### 2.7 小结：六个系统的设计参数

| 系统 | 上下文层 | 外部层 | 写入时机 | 演化 |
|---|---|---|---|---|
| Letta | 根记忆文件常驻 + 子目录索引 | git 仓库（MemFS） | agent 主动写，每次 commit | dreaming / defrag / worktree 并发 |
| Mem0 | 检索结果注入 | SQL+向量+实体存储 | 每轮自动抽取（ADD-only） | Dream：supersede / merge / synthesis |
| Zep/Graphiti | 检索上下文 | 时序图（实体/边/episode） | 增量 ingestion | 事实失效窗口，不删 |
| Cognee/GraphRAG | 检索/社区摘要 | 图 + 向量 + chunk | 批量或会话蒸馏 | improve / forget |
| LangMem | 热路径工具读 | 任意 store | 热路径或后台抽取 | 后台 manager 合并更新 |
| CrewAI | 任务前 recall 注入 | scope 树 + 向量库 | 任务后抽事实 | consolidation 四选一 |

## 3. 编码 agent 的项目记忆：别人怎么落地

### 3.1 Cline Memory Bank：固定六文件

- 【事实】`memory-bank/` 下六个文件：`projectbrief.md`（基础文档）、`productContext.md`（为什么存在）、`activeContext.md`（当前重点，更新最频繁）、`systemPatterns.md`（架构与模式）、`techContext.md`（技术栈）、`progress.md`（做到哪、剩什么、已知问题）；靠自定义规则驱动，命令是「initialize / update memory bank」「follow your custom instructions」（[Cline Memory Bank](https://docs.cline.bot/best-practices/memory-bank.md)）。
- 【事实】上下文满时的标准动作：先「update memory bank」把状态写下来 → 开新会话 → 「follow your custom instructions」；规则里明确要求 agent **每个任务开始 MUST 读全部 memory bank 文件**（同上）。
- 【建议】六文件的**职责切分**值得抄（尤其 activeContext 高频、progress 记状态）；「必须读全部」不能抄——文件一多必炸，见 §6。

### 3.2 Claude Code：CLAUDE.md + auto memory（索引 + 主题文件 + 硬限额）

- 【事实】两类记忆：`CLAUDE.md` 是人写的指令（项目/用户/组织级，加载顺序由宽到窄，子目录按需加载）；auto memory 是 Claude 自己写的学习笔记，存 `~/.claude/projects/<project>/memory/`，同一 git 仓库的所有 worktree 共享一份，**不跨机器**（[Claude Code memory](https://code.claude.com/docs/en/memory.md)）。
- 【事实】auto memory 的物理形状：`MEMORY.md` 索引（一条一行）+ 每个主题一个文件（`user_role.md`、`feedback_testing.md`…）；**会话开始只加载 MEMORY.md 的前 200 行或 25KB**，主题文件不启动加载、由 Claude 按需用文件工具读；写超过限额会被要求重写索引（同上）。
- 【事实】auto memory 只有四种 type（写在 frontmatter）：`user`（角色/偏好）、`feedback`（纠正与确认）、`project`（代码与 git 里推不出来的进行中信息）、`reference`（外部信息在哪）；**能从代码/git 推出来的不存**，CLAUDE.md 已写的不存；写入时若文件有 frontmatter，会自动加 `modified` ISO 时间戳（同上）。
- 【事实】CLAUDE.md 的具体建议：目标 **<200 行**，路径相关规则放 `.claude/rules/` 且用 `paths` frontmatter 只在碰到匹配文件时加载；imports 只是组织手段、不省 token；有 `/doctor prompt-audit` 查过时/冲突指令（同上）。
- 【事实】subagent 可以有自己独立的 auto memory（与主会话隔离）（同上）。
- 【建议】这是我们最该照抄的一套：**索引文件小、按需读正文、type 分类、modified 时间戳、path 作用域**。差别是 Claude Code 的 memory 是机器私有，我们要的是项目共享 + git 可审。

### 3.3 Cursor rules / AGENTS.md / Cline 条件规则：加载控制

- 【事实】Cursor 项目规则是 `.cursor/rules/*.mdc`，靠 frontmatter 的 `description` / `globs` / `alwaysApply` 决定四类行为：始终加载、按文件模式自动附加、agent 按 description 自行判断、只在 @ 提及时加载（[Cursor rules](https://cursor.com/docs/rules)）。
- 【事实】Cline 的条件规则用 `paths` frontmatter（glob 数组），只在当前上下文文件匹配时激活；规则没有 frontmatter 就永远激活；官方建议「一个文件一个关注点」，并警告规则消耗 token（[Cline Rules](https://docs.cline.bot/customization/cline-rules.md)）。
- 【事实】AGENTS.md 是跨工具约定（6 万+ 开源项目）：任意 Markdown、无必填字段；monorepo 可嵌套，**agent 读离当前文件最近的那份，最近的优先；用户在对话里显式说的覆盖一切**（[agents.md](https://agents.md)）。
- 【建议】这三家的共同点是「**加载范围由元数据决定，不由目录位置决定**」。我们的知识页 frontmatter 要有 `summary` + `scope` + `status`，注入器据此决定是否注入；不要用「全量目录扫描」当加载策略。

### 3.4 basic-memory：和我们最像的可运行样本

- 【事实】它把知识存成纯 Markdown（Obsidian 可直接打开），**文件 + 本地 SQLite 索引，没有服务器**；每篇是一个 Entity，语法只有两种：`Observations`（`- [category] 事实 #tag`）和 `Relations`（`- relates_to [[目标]]`），即「原子事实 + wiki 链接」；文件 frontmatter 有 `title`/`type`/`permalink`/`tags`（[basic-memory README](https://raw.githubusercontent.com/basicmachines-co/basic-memory/main/README.md)）。
- 【事实】它提供 `bm_write`/`bm_read`/`bm_edit`/`bm_move`/`bm_delete`/`bm_search`/`bm_context` 等 MCP 工具，且每个工具带 MCP 行为注解（readOnly / destructive / idempotent）让 agent 渐进发现；另有 `bm_schema_infer/validate/diff` 校验知识库结构；维护命令 `doctor` 专门查 **文件 ↔ DB 一致性**；语义检索是可选的（FastEmbed），默认就是文件 + SQLite（同上）。
- 【建议】这就是我们的参考实现形状：**Markdown 是唯一真源，SQLite 随时可重建，工具动词 + 结构校验 + 一致性自检**。我们比它多两样：git 提交语义、项目/需求的多 agent 权限。

### 3.5 小结：项目记忆的三种形态

| 形态 | 代表 | 加载方式 | 膨胀控制 |
|---|---|---|---|
| 固定几份大文档 | Cline Memory Bank | 每次会话读全部 | 靠人手动压缩，弱 |
| 人写指令 + 机器写索引 | Claude Code | 索引常驻（200 行/25KB）+ 正文按需 | 硬限额 + 主题拆分，强 |
| 原子 Markdown + 元数据索引 | basic-memory / Obsidian/Dataview | 元数据决定作用域 + 查询 | 结构校验 + 派生索引，强 |

## 4. 人类笔记法里可借的部分

### 4.1 PARA：按「可行动性」组织，归档不是删除

- 【事实】PARA 只有四类：Projects（有明确目标、短期在做的努力）、Areas（需要持续负责的领域）、Resources（感兴趣的主题资料）、Archives（前三类里不再活跃、但想留作参考的）；核心原则是「按项目与目标组织（organize by actionability）」，而不是按学科分类；完成/搁置的项目移入 Archives（[PARA](https://fortelabs.com/blog/para/)）。
- 【建议】项目=Project、需求=Project 下的 effort、知识页=Resources、关闭的需求/项目进 Archives——这正好覆盖「项目结束后知识怎么归档复用」，且不需要新概念。

### 4.2 Zettelkasten：原子 + 链接理由 + 结构笔记

- 【事实】三个必备要素：唯一 ID（地址）、正文、引用；核心原则是原子性（一条笔记一个想法）；笔记之间**必须显式写出「为什么链接」**，只放链接不写理由不产生知识（[Zettelkasten 导论](https://zettelkasten.de/introduction/)）。
- 【事实】它用「结构笔记（Structure Note）」当入口：一条关于其他笔记及其关系的元笔记，等价于我们说的 MOC/地图；结构既不是树也不是严格 DAG，而是 heterarchy（可交叉连接）（同上）。
- 【事实】Luhmann 的索引只是**入口列表**，不是标签系统；「新笔记放在哪不重要，只要能链到」（同上）。
- 【建议】MOC 就用结构笔记的形态：一条笔记里写清「这个主题的入口是哪几条、每条为什么重要」；链接必须带 `why` 字段（我们在 `mem.link(a,b,why)` 里已经有这个参数，格式上要强制落盘）。

### 4.3 Obsidian / Dataview / Logseq：元数据与查询

- 【事实】Dataview 是「在你知识库上跑的活索引 + 查询引擎」：它索引 YAML frontmatter 字段、行内字段 `[key:: value]`、标签、任务；**只有被索引的数据可查**，正文段落不进索引；查询语言有 TABLE/LIST/TASK/CALENDAR，也支持 JS；它只展示不编辑（[Dataview](https://blacksmithgu.github.io/obsidian-dataview/)）。
- 【事实】Obsidian 官方帮助把笔记元数据单列为 Properties 概念页；Dataview 索引的正是这类 YAML frontmatter 字段与行内字段（[Obsidian Help: Properties](https://help.obsidian.md/Properties)、[Dataview](https://blacksmithgu.github.io/obsidian-dataview/)）。
- 【事实】Logseq 主打隐私/长寿/用户控制，文件格式支持 Markdown 与 Org-mode；新的 DB 版本走 SQLite 图数据库，README 明确提醒 beta 阶段可能丢数据、建议自动备份或定期备份 SQLite DB（[logseq README](https://raw.githubusercontent.com/logseq/logseq/master/README.md)）。
- 【建议】「元数据只做结构化、正文不进索引」这条边界我们要抄：SQLite 只索引每个文件的 frontmatter + 记忆行，**不把正文塞进 FTS**（否则索引膨胀且与 git 真源重复）；检索命中后回文件读上下文。

### 4.4 从笔记法借四件事

1. 按可行动性组织（PARA）：目录只分「项目 / 需求 / 资源 / 归档」，不按知识主题分。
2. 原子笔记（Zettelkasten）：知识页一页一个结论，标题即结论。
3. 链接必须写 why（Zettelkasten）：`mem.link` 的 `why` 落盘，MOC 才可读。
4. 元数据驱动查询（Dataview）：靠 frontmatter + 索引查询，不靠文件夹层级。

## 5. 我们的设计建议

> 每条格式：**别人怎么做 → 我们的建议 → 为什么适合我们**。以下都是提案，未实现、未验证。
> 每条「别人」都标了 §编号，原始来源链接在 §2–§4 与 §7。

### 5.1 总体形态：文件真源、git 版本、SQLite 派生索引、工具动词

- 别人：Letta MemFS（git 仓库 + 每次 commit）与 basic-memory（Markdown + 本地 SQLite）都验证了这条形态（§2.1、§3.4）。
- 建议：
  1. **Markdown 文件是唯一真源**；`kb.db`（单独一个 SQLite 文件，WAL）是派生索引，可随时用 `kb reindex` 从文件全量重建；索引坏了不丢数据。
  2. **git 是版本层**：每次写操作产生一次 commit，作者=agent id，历史即审计日志。
  3. **写只能走 `mem.*` 工具**（design.md §9 已有动词表），平台服务串行执行「写文件 → 更新索引 → commit」；不把文件系统工具给 leader。
  4. **大附件不进 git**：图片、原始日志、白板导出放内容寻址 blob（design.md §17 已有），知识文件里只存 hash 链接。
- 为什么：单机零服务、人类可读可 diff、换机器就是拷目录；索引可重建意味着我们敢改索引格式。

### 5.2 目录结构建议

```text
<数据根>/projects/<projectId>/knowledge/     # 一个项目一个 git 仓库
  README.md                 # 项目是什么、边界规则入口、目录约定
  MEMORY.md                 # 常驻索引（≤120 行）：目标/硬约束/当前需求/地图入口/常用检索词
  inbox/
    2026-11-24-inbox.md     # leader 随手捕获的原始碎片（追加）
  memory/
    2026-11-24-leader-ada.md   # 记忆流水：一行一条（追加），按 日期+作者 分文件
  notes/
    n-fts5-vs-vector.md     # 知识页：原子、可修订、一页一个结论
  index/
    req-REQ-12.md           # 需求地图（MOC）
    topic-indexing.md       # 主题地图（MOC）
    open-questions.md       # 悬而未决（矛盾/待boss确认）
  requirements/
    REQ-12/
      README.md             # 目标、验收口径、状态、关联 leader
      tasks.md             # 任务笔记：一行一条，状态以平台 DB 为准
      decisions.md          # 本需求定过的事（一行一条，append）
      meetings/2026-11-24-评审会.md
      whiteboard/board.md   # 白板说明 + board.json（平台画布导出快照，验收时冻结）
      acceptance/AC-1.md    # 验收报告（正式文档，通过后不再改）
  archive/2026/REQ-03/      # 需求关闭/项目结束后整目录移入
```

- 别人：Letta 根文件常驻 + 子目录索引（§2.1）；PARA 的 Projects/Resources/Archives（§4.1）。
- 建议：固定就这 6 个顶层目录（`inbox/ memory/ notes/ index/ requirements/ archive/`），**不让 leader 自选分类**；新增内容一律先落 `inbox/`，提升后才进 `notes/`（对应 design.md 的收件箱/笔记/地图三层）。
- 为什么：分类是写作者最大的摩擦；固定少量目录 + 链接 + 地图，才是「它自己判断怎么搬」可执行的前提。
- 注意：白板与任务状态的**真源在平台 DB**，知识目录里只放「人对它的解释/快照」，避免双写同步（见 §5.9）。

### 5.3 记忆条目格式：一行一条，字段固定

- 别人：Mem0/Graphiti 的 fact 带时间与来源 episode（§2.2/§2.3）；Claude Code 一条一行 + `modified` 时间戳（§3.2）；Zettelkasten 链接要写 why（§4.2）。
- 建议：记忆行 = 固定顺序的 7 段，用 ` | ` 分隔，便于人读也便于行解析：

```text
- [m-7f2a] 2026-11-24T15:20+08:00 | @leader:ada | decision | REQ-12 | 索引先只做 FTS5，不上向量 | refs:[[n-fts5-vs-vector]],[[meetings/2026-11-24-评审会]] | supersedes:-
```

  | 字段 | 必填 | 说明 |
  |---|---|---|
  | `m-xxxx` | 是 | 行首稳定 id（4–8 位 base36），只分配不复用；用于 supersede/引用/检索定位 |
  | ISO 时间 | 是 | 带时区；跨时区项目统一 +08:00 存储，展示按本地 |
  | `@author` | 是 | agent id（leader 名）；人写的写 `@boss` |
  | kind | 是 | `decision` / `fact` / `constraint` / `preference` / `question` / `handoff` |
  | scope | 是 | `project` 或需求 id（`REQ-12`）或 `task:<id>` |
  | text | 是 | 一句话；超过 2 行的内容不进记忆，进知识页然后在这里留链接 |
  | refs / supersedes | 否 | wiki 链接列表；`supersedes:<m-id>` 表示本条取代旧条（旧条不删） |

- 为什么：一行一条满足「可 grep、可 diff、可逐条追溯」；id 在行首让 supersede 不依赖文件行号（git 下文件会重排）；作者/时间/上下文是评审与「换 leader 交接」的最小信息集。
- 解析规则：`kb reindex` 只认 `^\- \[m-[0-9a-z]{4,8}\] ` 开头的行；不合格式的行原样保留、计入 `kb check` 警告，不阻断写入（先松后紧）。

### 5.4 知识页 / MOC / 需求文档格式

- 别人：Letta frontmatter 的 `name`+`description`（§2.1）；Claude Code 的 `type`+`modified`（§3.2）；Zettelkasten 结构笔记（§4.2）。
- 建议：知识页 frontmatter 统一为：

```yaml
---
id: n-fts5-vs-vector          # 文件名同 id，稳定不变
title: 索引先只做 FTS5
type: decision                # decision | fact | pattern | howto | question
scope: REQ-12                 # project 或需求 id
status: active                # active | superseded | archived
author: leader:ada
created: 2026-11-24
updated: 2026-11-24
summary: 一句话说明这页能回答什么问题（注入器与 MOC 用它做渐进披露）
refs: [m-7f2a]                # 来源记忆 id
---
## 结论
……（一页一个结论，第一段就是结论）
## 理由 / 反例
## 关联
- supersedes [[n-fts5-only]] —— 旧页假设有 GPU，已不成立
- informs [[REQ-12]] —— 验收口径引用本结论
```

- MOC（`index/*.md`）：`## 入口` 下列 5–15 条 `- [[id]] —— 为什么值得从这里开始`；MOC 由 leader 增量维护，不做自动生成（§6）。
- 需求 README：目标 / 验收口径 / 硬约束 / 关联会议 / 当前状态，各 3 行以内；这是每次认领必注入的部分。
- 建议：文件名 = `id + slug`；改名必须同时改所有链接（`kb check` 会报 dangling link）。

### 5.5 SQLite 索引与检索

- 别人：FTS5 官方支持 external content 表（索引与内容分表、避免重复存）、`bm25()` 排序、`snippet()`/`highlight()` 摘要、`integrity-check` 校验；trigram tokenizer 支持子串匹配（不足 3 个 unicode 字符的子串不命中全文查询；LIKE/GLOB 模式里若没有 ≥3 字符的非通配片段，则退化为全表扫描）（[SQLite FTS5](https://sqlite.org/fts5.html)）。CrewAI 用「语义 + 近因 + 重要性」加权排序（§2.6）。
- 建议 schema（`kb.db`，WAL；node:sqlite 零依赖，见 ADR-0005）：

```sql
CREATE TABLE memories(
  id TEXT PRIMARY KEY, ts TEXT NOT NULL, author TEXT NOT NULL,
  kind TEXT NOT NULL, scope TEXT NOT NULL, text TEXT NOT NULL,
  refs TEXT, supersedes TEXT, file TEXT NOT NULL, line INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'active'          -- active | superseded | merged | disputed
);
CREATE VIRTUAL TABLE memories_fts USING fts5(
  text, refs, content='memories', content_rowid='rowid', tokenize='trigram'
);
CREATE TABLE notes(id TEXT PRIMARY KEY, path TEXT UNIQUE NOT NULL, title TEXT,
  type TEXT, scope TEXT, status TEXT, summary TEXT, author TEXT,
  created TEXT, updated TEXT);
CREATE TABLE links(src TEXT NOT NULL, dst TEXT NOT NULL, rel TEXT,
  why TEXT, PRIMARY KEY(src, dst, rel));          -- 图关系：谁链到谁、为什么
CREATE TABLE docs(path TEXT PRIMARY KEY, kind TEXT, req_id TEXT,
  status TEXT, sha TEXT, updated_at TEXT);        -- 需求文档清单（README/tasks/meetings/acceptance）
CREATE TABLE reqs(id TEXT PRIMARY KEY, path TEXT, status TEXT, owner TEXT);
```

- 检索接口建议：

  | 工具 | 做什么 | 返回 |
  |---|---|---|
  | `mem.search(q, scope?, kind?, limit=8)` | FTS5 MATCH + 过滤，`ORDER BY bm25` 后再按近因微调 | 8 条以内摘要：`{id, ts, author, kind, snippet, path}` |
  | `mem.open(id, range?)` | 打开一条记忆/知识页 | frontmatter + 正文片段（默认 ≤80 行） |
  | `mem.links(id, depth=1)` | 图邻域展开 | 直接入链/出链（带 `why`），不递归爆量 |
  | `mem.context(scope)` | 组装注入包（见 §5.7） | 结构化 JSON，由平台渲染后注入 |

- 中文检索：默认 `trigram`（免分词、支持子串）；**已知限制**是 2 字查询不命中索引，用 `LIKE '%xx%'` 兜底或对 2 字词做查询扩展；上线前用真实项目语料测一次召回与库大小，再决定要不要加字符切分的影子列。
- 一致性：索引是派生的，`kb reindex` 全量重建幂等；`kb check` 校验（文件都能解析、记忆 id 唯一、链接目标存在、FTS 行数 == memories 行数、跑一次 FTS5 `integrity-check`）。FTS5 官方明确 external content 表的一致性由使用者负责，必须自带这套检查（[FTS5 §4.4.4](https://sqlite.org/fts5.html)）。
- 为什么：FTS5 是 SQLite 内建、零外部服务；`links` 表把「双向链接/邻域展开」做成 SQL，不再需要图数据库。

### 5.6 git 版本策略

- 别人：Letta 每次记忆修改 commit、提交信息有意义、整理前先备份（§2.1）；Logseq README 提醒 DB 版要备份（§4.3）。
- 建议：
  1. 一个项目一个仓库；`main` 单分支，**不 rewrite 历史**（no rebase/force push），回滚用 `git revert`。
  2. 每次 `mem.*` 写操作一次 commit，信息格式：`mem(<verb>): <scope> <一句话>`，例如 `mem(capture): REQ-12 索引方案定为 FTS5`；`Author` = agent id。
  3. 里程碑打 tag：`req/REQ-12/accepted`（验收通过）、`archive/REQ-03`（归档）。
  4. 并发写：平台服务对同一项目串行化写；记忆按「日期+作者」分文件，天然减少同文件冲突；知识页编辑冲突由串行队列解决（不做自动 merge）。
  5. 归档 = 目录移动 + 一次 commit，不删历史；项目级知识在归档后仍可全文检索（scope 过滤 `archived`）。

### 5.7 上下文注入策略：索引常驻、正文按需、硬预算

- 别人：Letta 根文件常驻 / 子目录索引按需 + 渐进披露（§2.1）；Claude Code 索引 200 行/25KB 上限（§3.2）；Anthropic 的 context engineering：上下文是有限注意力预算，**just-in-time 检索**优于预塞，长任务用 compaction + structured note-taking + subagent（[Anthropic](https://www.anthropic.com/research/effective-context-engineering-for-ai-agents)）。
- 建议分三层，只在三个时机注入：
  1. **认领/接管时（唯一自动注入点）**：认领接口返回值里带 `knowledgeContext`：`MEMORY.md`（≤120 行）+ 本项目进行中需求清单（一行一个）+ 当前需求 README（目标/验收口径/硬约束，≤80 行）+ 最近 20 条 `scope=REQ-xx` 记忆 + `index/open-questions.md` 入口。总量硬上限 **≤8KB / ≈2000 tokens**，超了按「项目目标 > 需求验收口径 > 最近决定 > 其他」截断。
  2. **会话中主动拉**：`mem.search` / `mem.open` / `mem.links`，系统提示常驻一句「拿不准就查」（design.md §11 已有此策略）。
  3. **切换需求 / 开会前**：注入该需求 README 头部 + 该需求 MOC + 上次会议纪要结论段（各 ≤40 行）。
- 不做的：不把全量记忆、全部知识页、全部历史消息塞进上下文；平台**不主动** push（design.md §11「不主动往它上下文里塞东西，容易炸」）；运行时压缩后不重新注入全量，只让 agent 自己再 `mem.context(scope)`。
- 为什么：Claude Code 的 200 行/25KB 与 Letta 的「根文件常驻」是两种经过产品验证的预算锚点；我们取更紧的一档，因为项目知识 + 房间历史 + 工具 schema 共享同一个窗口。

### 5.8 写入与演化：去重 / 合并 / 替换 / 废弃 / 矛盾

- 别人：Mem0 Dream 的 supersede/merge/不删（§2.2）；Graphiti 的失效窗口（§2.3）；Letta dreaming/defrag（§2.1）；CrewAI 的 keep/update/delete/insert_new（§2.6）。
- 建议规则（写进 leader 说明书，不靠自觉）：
  1. **追加优先**：新信息一律 `mem.capture` 新行；不改历史行。纠正时新行带 `supersedes:<旧id>`，旧行 `status=superseded`，默认读仍可查（等价 Graphiti 失效、Mem0 Dream）。
  2. **重复合并**：整理任务把语义重复的条目保留最早一条为 canonical，其余标 `merged` 并链到 canonical（等价 Mem0 Merge）；**合并只对记忆行，不改原文文本**。
  3. **矛盾处理**：不确定谁对时，kind=`question` 写进 `index/open-questions.md`，下次会话或见boss时确认；确认后再写 `decision` 行 supersede 双方。涉及boss口径/边界的矛盾走平台已有的知会或审批，不在知识库里「自己判」。
  4. **提升**：连续出现 ≥2 次或被引用的记忆 → `mem.promote` 成知识页（对应 MemoryOS 短期→长期、Cognee 会话蒸馏）；知识页修订用 `mem.revise`，git 留旧版。
  5. **整理任务**（不是每次写都做）：需求关闭时、或记忆超过 N 条（建议 200）时触发一次 `kb tidy`：inbox 清理、重复合并、大文件拆分（对齐 Letta 的 15–25 个聚焦文件量级）、MOC 更新、归档。整理在 git 分支或 worktree 里做，产出 diff 给boss/下一个 leader review 后合入（对齐 Letta worktree 模式）。
  6. **不删除**：记忆行与知识页都不物理删除；废弃用 `status: archived/superseded`，物理清理交给 `archive/` + git 历史。

### 5.9 多 agent 权限与并发

- 别人：Letta 共享块「指定单一 owner 重写、其他人 append」（§2.1）；CrewAI 共享 scope + 只读 slice（§2.6）。
- 建议：
  1. **写权限只有一个**：同一时刻每个项目只有一个 leader 持有写锁（认领/接管时获得）；niuma 一律只读；boss全权限（design.md §9 已定）。
  2. 工具面：leader 只拿 `mem.*`（capture/promote/write/append/link/revise/map/search/open/links/todo）；不拿文件、bash、git 工具——给了它就会绕过动词直接改目录（design.md §9 的判据）。
  3. 写路径顺序固定：**校验 → 写文件 → 更新索引（同事务）→ git commit**；索引失败可由 reindex 补齐，文件写失败则整次回滚。
  4. 两个 leader 同时碰一个项目：由平台排队，后者看到前者 commit 后的状态；不做自动 git merge。
  5. 后台整理/蒸馏 agent 用独立 worktree，产出分支合并前必须过 `kb check` + 人 review。

## 6. 不建议照搬的点及原因

| # | 不建议照搬 | 为什么 | 我们的替代 |
|---|---|---|---|
| 1 | Cline「每次会话 MUST 读全部 memory bank 文件」 | 固定 6 个文件时可行，项目知识一多必炸上下文；官方自己也说它在上下文满时靠手动 update | 索引常驻 + 按需 `mem.search/mem.open` + 硬预算（§5.7） |
| 2 | 把「可变记忆块」当多 agent 共享区，多个 agent 直接改写 | Letta legacy 文档自己写了：`rethink` 整块重写是最后写者赢，多 agent 同时重写会丢更新 | 单一写者 + 追加式记忆行 + supersede 指针（§5.8/§5.9） |
| 3 | 每轮对话自动抽取记忆（Mem0/LangMem 的后台 manager） | 每轮一次 LLM 抽取 = 成本与噪声；错误抽取要人回头清理；Mem0 新算法改为 ADD-only，也从侧面说明破坏式改写难做好 | 只在完整谈话/会议/验收后由 leader 显式写，先 inbox 后提升（§5.8） |
| 4 | 向量库 + 图数据库全家桶（Zep/Graphiti 需图数据库、Cognee 多存储、GraphRAG 索引昂贵且已维护模式、sqlite-vec 仍 pre-v1） | 单机无 GPU、默认零外部服务；图和向量带来的召回收益在万级条目内不明显，复杂度却是长期负担 | 先 FTS5 + `links` 表；确有需要再挂可选向量扩展（§5.5） |
| 5 | GraphRAG 式「自动社区摘要 / 自动生成 MOC」 | 批量 LLM 摘要成本高、难增量、易漂移；摘要错了会污染整个入口 | MOC 由 leader 增量维护，`mem.map` 只做骨架，写入时更新（§5.4） |
| 6 | 把项目知识库当规则/提示词系统（Cursor/Cline rules 的 alwaysApply 膨胀） | 规则属于「配置层」（design.md §11 单列），混进知识库会让系统提示被项目内容污染，且改项目知识=改 agent 行为，不可审计 | 知识库只放项目事实；规则留配置层；知识页带 `type/status` 区分用途 |
| 7 | 知识库阅读器 / 图视图 UI / 自动标签体系 | design.md 明确不做阅读器；自动打标签体系维护成本高且不可解释 | VS Code 打开目录即可；平台只提供入口与 `mem.*` API；标签只保留少量受控值（scope/kind/type） |

## 7. 来源（一手）

**agent 记忆**

- Letta MemFS：https://docs.letta.com/concepts/memfs/index.md
- Letta 共享记忆仓库：https://docs.letta.com/concepts/shared-memory/index.md
- Letta Memory & dreaming：https://docs.letta.com/configuration/memory/index.md
- Letta legacy 共享块（并发语义）：https://docs.letta.com/v1-sdk/memory/shared-memory/index.md
- Letta legacy 上下文层级（块/文件/archival 限额）：https://docs.letta.com/v1-sdk/memory/context-hierarchy/index.md
- Letta Context Constitution：https://raw.githubusercontent.com/letta-ai/context-constitution/main/constitution/CONSTITUTION.md
- Letta Context Repositories（git 记忆）：https://www.letta.com/blog/context-repositories/
- Letta Sleep-time compute：https://www.letta.com/blog/sleep-time-compute/
- Mem0 README：https://raw.githubusercontent.com/mem0ai/mem0/main/README.md
- Mem0 How it works：https://docs.mem0.ai/core-concepts/how-it-works.md
- Mem0 Dream（supersede/merge/synthesis）：https://docs.mem0.ai/platform/features/dream.md
- Graphiti（时序图）：https://raw.githubusercontent.com/getzep/graphiti/main/README.md
- Zep README：https://raw.githubusercontent.com/getzep/zep/main/README.md
- Cognee README：https://raw.githubusercontent.com/topoteretes/cognee/main/README.md
- GraphRAG README（维护模式）：https://raw.githubusercontent.com/microsoft/graphrag/main/README.md
- LangMem README：https://raw.githubusercontent.com/langchain-ai/langmem/main/README.md
- MemoryOS README：https://raw.githubusercontent.com/BAI-LAB/MemoryOS/main/README.md
- CrewAI Memory：https://docs.crewai.com/en/concepts/memory.md
- AutoGen Memory and RAG：https://microsoft.github.io/autogen/stable/user-guide/agentchat-user-guide/memory.html
- MetaGPT README：https://raw.githubusercontent.com/geekan/MetaGPT/main/README.md

**编码 agent**

- Cline Memory Bank：https://docs.cline.bot/best-practices/memory-bank.md
- Cline Rules（条件规则）：https://docs.cline.bot/customization/cline-rules.md
- Claude Code memory：https://code.claude.com/docs/en/memory.md
- Cursor Rules：https://cursor.com/docs/rules
- AGENTS.md：https://agents.md
- basic-memory README：https://raw.githubusercontent.com/basicmachines-co/basic-memory/main/README.md
- Anthropic 上下文工程：https://www.anthropic.com/research/effective-context-engineering-for-ai-agents

**笔记法与索引**

- PARA：https://fortelabs.com/blog/para/
- Zettelkasten 导论：https://zettelkasten.de/introduction/
- Dataview：https://blacksmithgu.github.io/obsidian-dataview/
- Obsidian Help: Properties：https://help.obsidian.md/Properties
- Logseq README：https://raw.githubusercontent.com/logseq/logseq/master/README.md
- SQLite FTS5：https://sqlite.org/fts5.html
- sqlite-vec（可选向量扩展）：https://raw.githubusercontent.com/asg017/sqlite-vec/main/README.md

## 8. 落地清单（如果我们照做，一页）

**第 0 步：先花 1 天验证（最大风险先验，别先写代码）**

- [ ] 用 2–3 个真实项目的历史文档造一个样例 `knowledge/`（≥300 条记忆、≥50 篇知识页），跑通 `reindex` + `mem.search` 原型。
- [ ] 测中文召回：trigram vs 查询扩展，记录 2 字/3 字词的命中率与 `kb.db` 大小。
- [ ] 测 1000 条记忆时 `mem.search` 延迟与 `mem.context` 包体积（目标 ≤8KB）。
- 验证不过就改方案（例如 2 字词加字符切分影子列），先于任何契约冻结。

**第 1 步：定格式与目录（1 天）**

- [ ] 冻结 §5.2 目录树、§5.3 记忆行语法、§5.4 知识页 frontmatter，写进 `docs/contracts/knowledge.md` 并带 1 个样例仓库。
- [ ] 写 `scripts/kb-check` 骨架：解析所有文件、报不合格式行、重复 id、dangling link。

**第 2 步：索引器先于写入 API（2 天）**

- [ ] `kb reindex`（文件 → `kb.db`，幂等全量重建）、`kb check`（含 FTS5 `integrity-check`）、`kb stats`。
- [ ] 索引器只依赖文件，先支持「用手写/脚本造目录」，不依赖平台服务。

**第 3 步：写入 API 与权限（3 天）**

- [ ] 实现 `mem.capture/promote/write/append/link/revise/map/search/open/links`，统一「校验→文件→索引→commit」顺序与单写者锁。
- [ ] 权限三档落地：leader 写、niuma 只读、boss全权限；写工具不出现在 niuma 工具面。
- [ ] 每次写 commit（信息模板 + Author=agent id），`git revert` 演练一次。

**第 4 步：上下文注入（2 天）**

- [ ] 认领/接管接口返回 `knowledgeContext`（§5.7 第 1 层），实现预算与截断顺序；版本号与说明书一起回传。
- [ ] 系统提示加一句「拿不准就 `mem.search`」，运行时压缩后不自动重注入。

**第 5 步：演化机制（2 天）**

- [ ] supersede / merged / disputed 三种状态的行写入与默认读语义（默认含历史，`latest_only` 只看现状）。
- [ ] 需求关闭触发 `kb tidy`：去重合并、inbox 清理、MOC 更新、整目录移入 `archive/`，产出 diff 待人 review。

**第 6 步：验收断言（都要脚本化）**

- [ ] `kb reindex` 幂等（跑两次 hash 一致）；`kb check` 全绿；1000 条下检索 <100ms。
- [ ] 双 agent 并发写同一项目 → 不丢更新（断言记忆行数 == 预期）；注入包 ≤ 预算；回滚一次成功。
- [ ] 需求关闭 → 归档后仍可检索；下一个 leader 认领同项目时能拿到上下文（换人交接可用）。

**明确不做**：知识库阅读器、自动向量化、自动 MOC、自动 per-turn 抽取、多写者并发改同一文件、知识库与系统规则混放（对应 §6）。

