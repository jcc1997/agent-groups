# 验证：SQLite FTS5 撑不撑得起中文知识库检索（task-34）

- 状态：**验证通过（可以按设计落地）** · 2026-11-24
- 环境：macOS（Apple Silicon，`darwin arm64`），Node **v24.14.0**（`scripts/lib/node.sh` 解析的 fnm 24），
  SQLite **3.51.2**（Node 内置 `node:sqlite`）；默认 PATH 的 node 是 v20.19.6（**没有** `node:sqlite`）。
- 验证对象：`docs/design-knowledge.md` §7 的方案 —— 主表 `memories`/`notes` + FTS5 external content 表
  （`tokenize=trigram`）+ 触发器同步 + WAL；2 字查询用 LIKE 兜底。
- 产出：`spike/fts5/`（6 组 runner + 语料生成器 + 日志 + 汇总），本文。写权限只在 `spike/fts5/` 与本文件；
  未改 `~/.dsh`、未改 `hub/`、未改 `docs/design-*.md`；DB 全部写在系统临时目录。
- 证据口径：本文每条结论都能在 `spike/fts5/logs/*.json` 找到对应 `[check] PASS/FAIL <结论> :: <原始输出>`；
  耗时/大小类数字为本次机器单次测量，复跑在 ±10–20% 内波动（召回、检查数、大小基本确定）。
  汇总见 [`final-summary.md`](../spike/fts5/logs/final-summary.md)（**135 PASS / 0 FAIL**），
  表见 [`recall-tables.md`](../spike/fts5/logs/recall-tables.md)、[`scale-tables.md`](../spike/fts5/logs/scale-tables.md)、
  [`bigram-tables.md`](../spike/fts5/logs/bigram-tables.md)；语料样本见 [`corpus-samples.md`](../spike/fts5/corpus-samples.md)。

---

## 0. 结论

### 0.1 一句话：**能用，按设计落地即可，不需要换方案。**

Node 24 内置的 `node:sqlite` 带 FTS5 + `trigram` tokenizer + external content 表 + 触发器 + WAL，中文子串检索
（3 字及以上）在真实形态语料上召回与精确率都是 **100%**；2 字查询确实不命中（已知限制成立），LIKE 兜底召回
**100%**、10k 规模 p95 **0.79ms**，代价可以忽略。1k/10k 的库大小（1.29MB / 8.54MB）、查询 p95（0.172ms / 0.598ms）、
全量建库（31ms / 372ms）都远低于红线。唯一需要补进设计的是 **2 字兜底的完整语义（含混排短段）**、**`kb.check` 必须用
`integrity-check(rank=1)`**、**`kb.reindex` 收尾 optimize + checkpoint** 这三条。没有触发必须换方案的
红线。

### 0.2 关键数字速览

| 问题 | 结果 |
|---|---|
| FTS5 能力 | Node 24 `node:sqlite` 可用；SQLite 3.51.2，编译选项含 `ENABLE_FTS5`；`trigram` tokenizer 可用（含 `case_sensitive` / `remove_diacritics`） |
| 中文 3–6 字查询（20 个，250 条语料） | FTS 召回 **100%**（284/284 条真值）、精确率 **100%**、与 LIKE 结果集 **20/20 完全一致** |
| 中文 2 字查询（18 个） | FTS5 trigram **0/18 查询 0 命中**（限制成立）；LIKE 兜底召回 **100%**、与真值一致 |
| 中英混排 / 数字 / 标点（15 个） | 纯长段 12/15 走 FTS 全对；含 <3 字段的 3 个查询 FTS 整条 0 命中（fail-closed）→ **FTS(长段)+LIKE(短段) 混合 15/15 召回/精确率 100%** |
| 1k 规模 | DB **1.29MB**（content-only 0.42MB，FTS 开销 +208%）；建库 30.9ms；FTS 查询 p50/p95 **0.146/0.172ms**；2 字 LIKE p50/p95 0.039/0.214ms |
| 10k 规模 | DB **8.54MB**（content-only 3.97MB，FTS 开销 +115%）；建库 **372ms**；FTS 查询 p50/p95 **0.362/0.598ms**；2 字 LIKE p50/p95 0.039/0.779ms；`rebuild` 54.3ms；VACUUM 26.1ms |
| 一致性 | 触发器同步 100%；**`integrity-check` 不带 rank 参数查不出 external content 漂移，`integrity-check(rank=1)` 能查出**（10k 全量校验 24ms）；`rebuild` 能修复 |
| WAL 并发 | 读不阻塞写：1 writer + 1 reader 并发时 reader 552 次查询 0 错误、p95 5.5ms；双 writer 各 150/150 成功；读负载下 checkpoint 可用（4.04MB WAL → 0） |

### 0.3 结论三栏

#### 能（实测通过）

- **能力齐**：FTS5、trigram、`bm25()`、`snippet()`、`highlight()`、`integrity-check` / `rebuild` / `optimize` /
  `delete-all` 全部可用；WAL、只读连接、`db.function()`（自定义 SQL 函数）、contentless-delete 表也都有（后两者是
  备选方案要用的）。
- **中文子串召回成立**：trigram 是「连续 3 字子串」索引，中文不需要分词；3 字及以上子串（含词中间起、中英混排、
  数字/标点/emoji 夹在正文里）召回/精确率 100%，且是**连续子串语义**——「成本按 Q4 口径」不会被「成本口径」误命中。
- **2 字兜底成立且便宜**：2 字（1 字同理）走 LIKE，250 条语料召回 100%；10k 规模、`LIMIT 8` 的真实搜索形态
  p95 **0.79ms**、全量结果 2.45ms（召回评估才需要）。
- **规模没问题**：1k/10k 的库、建库、重建、查询、增量写全部低于红线一个数量级以上（见 §3）。
- **一致性可维护**：触发器能把 INSERT/UPDATE/DELETE 同步进索引；`integrity-check(rank=1)` 能查出三类漂移
  （主表改索引没改 / 主表有索引没有 / 索引有主表没有），`rebuild` 修复；10k 全量校验 25ms，`kb.check` 可以每次跑。
- **WAL 并发读不阻塞**：写事务打开期间读 p95 1.3ms；1 writer + 1 reader 并发 0 错误；双 writer 在
  `busy_timeout=5000` 下不丢写。

#### 不能 / 红线（实测到的限制，设计里要写清或兜住）

- **trigram 不能处理 1–2 字查询**（不是 bug，是 token 定义）：任何 <3 个 Unicode 字符的分段在 `MATCH` 里都没有
  token。更隐蔽的是两种连接方式都错：**显式 AND**（本方案 builder）会让整条查询 **0 命中（fail-closed）**；
  **空格隐式 AND** 会**静默丢掉短段**（fail-open，实测「p95 耗时」精确率跌到 47.6%、「成本口径按 Q4」跌到 71.4%）。
  → 必须显式做「长段 FTS + 短段 LIKE」混合，不能只靠改连接符。
- **只做「字面子串」**：同义词、近义词、同义改写、词序变化（「口径成本」）不召回；没有分词/词干/拼音/繁简归一。
  这是方案边界，不是 FTS5 问题；需要语义召回就得另加向量/同义词表（本验证不覆盖）。
- **标点 / 繁简 / emoji 不做归一**：全角「（v2）」和半角「(v2)」互不命中；简体查询不命中繁体文档；
  `A 与 a` 大小写不敏感（ASCII 默认 casefold）。产品层要么接受（提示「按原文搜」），要么另存归一化字段。
- **`integrity-check` 的默认形态查不出 external content 漂移**：必须 `INSERT INTO ft(ft, rank) VALUES('integrity-check', 1)`
  （不传 rank 只查索引内部一致性，实测绕过触发器篡改后仍 PASS）。→ `kb.check` 不能只写前者。
- **`INSERT OR REPLACE` 会破坏一致性**：REPLACE 的隐式 DELETE 默认不触发 DELETE 触发器，旧索引残留（实测
  `integrity-check(rank=1)` 报 `database disk image is malformed`）。→ 写入路径禁用 `INSERT OR REPLACE`，或每个写连接
  `PRAGMA recursive_triggers = ON`。
- **在 FTS 表上做 2 字 LIKE 没有好处**：10k 下仅记忆表 LIMIT 8 主表 LIKE p50 0.012ms、FTS 表 LIKE p50 0.019ms，
  绕道 FTS 表只会多一层依赖；2 字兜底直接查主表。

#### 未验证 / 边界

- 只测 macOS arm64 + Node v24.14.0（SQLite 3.51.2）；未测 Windows/Linux/更老 Node，也未测 Node 升级后
  `node:sqlite`（experimental API）的行为变化。
- 规模上限 10k 记忆 + 2k 知识页（约 118 万字符）；未测 100k+，也未测真实文件 IO（`kb.reindex` 读/解析 10k 个 md 文件）
  与 git 提交频率。
- 语料是确定性生成器产物（含专有名词/数字/中英混排/长尾 df/精度陷阱），不是真实项目历史；查询集是从语料词表按 df
  分层挑的 38 个，**不是真实用户查询分布**。
- `mem.search` 的 `scope`/`kind` 过滤（过滤条件在主表、FTS 只出 rowid）未单独压测；`bm25(notes_fts, 2.0, 1.5, 1.0)`
  这类列权重调参未做。
- 未测超长知识页（>10KB/页）、多进程 hub 同时写（spike 用子进程模拟 2 writer）、`kb.check` 与 schema migration 的整合。

---

## 1. 能力：node:sqlite 到底给了什么

| 项 | 实测 |
|---|---|
| 当前 Node | v24.14.0；`import('node:sqlite')` 成功，`DatabaseSync` 可用 |
| 默认 PATH node | **v20.19.6，没有 `node:sqlite`**（能力探针里作为 FAIL 证据记录）→ 所有脚本必须走 `scripts/lib/node.sh` |
| SQLite | 3.51.2；`PRAGMA compile_options` 含 `ENABLE_FTS5`（还有 FTS3/FTS3_PARENTHESIS） |
| FTS5 建表 | `CREATE VIRTUAL TABLE ... USING fts5(...)` 成功 |
| trigram tokenizer | 可用；`trigram case_sensitive 1`、`trigram remove_diacritics 1` 都能建 |
| 子串命中 | 「…季度**成本口径**按 Q4…」查「成本口径」命中；查词中子串「度成本」也命中 |
| 2 字查询 | 返回 0 行、不报错（不是异常，是 token 下限） |
| bm25 / snippet / highlight | 可用；`ORDER BY rank` / `ORDER BY bm25()` 分数升序，snippet 片段带标记 |
| 特殊命令 | `integrity-check`（rank=0/1）、`rebuild`、`optimize`、`delete-all`（仅 contentless/external content 表）都可用 |
| WAL / 只读连接 | `PRAGMA journal_mode=WAL` 生效；`readOnly` 连接可读、写入被拒 |
| 自定义 SQL 函数 | `db.function('bi_grams', {deterministic:true}, fn)` 可用（bigram 备选方案的前提） |
| contentless-delete 表 | 可用（`content='', contentless_delete=1`，支持 INSERT/DELETE/UPDATE） |
| experimental 状态 | `node:sqlite` 仍打 `ExperimentalWarning: SQLite is an experimental feature`；spike 用 `--no-warnings` 静音，**生产要按实验 API 对待** |

**结论：能力具备，而且比方案需要的多。** 设计 §7 需要的东西（FTS5 + trigram + external content + 触发器 + WAL）
全部在 Node 24 内置模块里，不需要原生依赖、不需要 `better-sqlite3`、不需要额外 `sqlite3` 库。

> 复跑能力探针：`node --no-warnings spike/fts5/run-capability.mjs`（expect 29 PASS）。

---

## 2. 中文召回（主证据）

### 2.0 语料与判定口径

- 语料：**200 条记忆 + 50 个知识页 + 5 条固定陷阱**（205/50，26,669 字符；记忆正文 p50 53 字、页正文 p50 257 字），
  seed 固定可复跑，样本见 [`corpus-samples.md`](../spike/fts5/corpus-samples.md)。
- 真实性手段：中文专有名词按权重采样形成长尾 df；中英混排（`node:sqlite`、`FTS5`、`WAL`、`p95`、`CN/EN`）；
  数字/日期/版本/需求 id（`12,345.67`、`99.9%`、`v24.14.0`、`req-17`）；全角标点、emoji、繁简；
  另加 3 类陷阱：非相邻词、全角/半角括号、繁体。
- 真值口径：查询按空格分段、**每段都要出现**（AND）、每段在任一索引字段做**子串匹配**（ASCII 大小写不敏感）。
  这与「mem.search 的查询语义」一致，也与 LIKE 语义一致（实测 FTS 结果集与 LIKE 结果集完全相等）。
- FTS 侧一律经 `buildMatchQuery()`（每段加双引号、内部 `"` 双写、段间显式 AND）转义，用户输入不直接进 `MATCH`。

### 2.1 2 字查询：FTS 0 命中，LIKE 兜底 100%

18 个 2 字查询，FTS5 trigram **全部 0 命中**；LIKE 兜底**每一条都 100% 召回、与真值完全一致**：

| 查询 | 真值条数 | FTS 命中 | LIKE 命中 | LIKE 召回 |
|---|---|---|---|---|
| 索引 | 46 | 0 | 46 | 100% |
| 验收 | 103 | 0 | 103 | 100% |
| 成本 | 41 | 0 | 41 | 100% |
| 口径 | 98 | 0 | 98 | 100% |
| 灰度 | 48 | 0 | 48 | 100% |
| 回滚 | 41 | 0 | 41 | 100% |
| 并发 | 16 | 0 | 16 | 100% |
| 召回 | 22 | 0 | 22 | 100% |
| 检索 | 55 | 0 | 55 | 100% |
| 记忆 | 13 | 0 | 13 | 100% |
| 知识 | 24 | 0 | 24 | 100% |
| 向量 | 18 | 0 | 18 | 100% |
| 分词 | 14 | 0 | 14 | 100% |
| 审计 | 13 | 0 | 13 | 100% |
| 幂等 | 26 | 0 | 26 | 100% |
| 注入 | 17 | 0 | 17 | 100% |
| 重建 | 34 | 0 | 34 | 100% |
| 校验 | 15 | 0 | 15 | 100% |

耗时（250 条规模）：LIKE 每查询 p50 中位 0.046ms / p95 中位 0.054ms（全量取回结果再加 0.05ms 量级）。
**结论：2 字限制成立，LIKE 兜底可以用；生产形态（LIMIT 8）10k 下也只有 0.04/0.79ms（§3）。**

> 1 字查询同理：FTS 0 命中、LIKE 可命中（一致性测试里验证）；兜底阈值按 **「<3 字符的分段」** 判定，不是「=2 字」。

### 2.2 3–6 字查询 20 个：召回/精确率 100%，与 LIKE 完全一致

按 df 分桶挑的 20 个查询（含 df=2 的生僻词到 df=43 的常见词），FTS 召回 **284/284 = 100%**、
精确率 **100%**、FTS 与 LIKE 结果集 **20/20 完全相等**：

| 查询 | df | 真值 | FTS 命中 | FTS 召回 | FTS 精确 | FTS p50(ms) |
|---|---|---|---|---|---|---|
| 事务包裹 | 2 | 2 | 2 | 100% | 100% | 0.088 |
| 截断标记 | 2 | 2 | 2 | 100% | 100% | 0.088 |
| 降级开关 | 3 | 3 | 3 | 100% | 100% | 0.117 |
| 只读连接 | 4 | 4 | 4 | 100% | 100% | 0.117 |
| 离线补齐 | 4 | 4 | 4 | 100% | 100% | 0.106 |
| 记忆注入 | 9 | 9 | 9 | 100% | 100% | 0.135 |
| 限流熔断 | 10 | 10 | 10 | 100% | 100% | 0.125 |
| 引用完整性 | 12 | 12 | 12 | 100% | 100% | 0.169 |
| 权限模型 | 13 | 13 | 13 | 100% | 100% | 0.146 |
| 中文分词 | 14 | 14 | 14 | 100% | 100% | 0.127 |
| 一致性校验 | 15 | 15 | 15 | 100% | 100% | 0.188 |
| 知识库检索 | 15 | 15 | 15 | 100% | 100% | 0.19 |
| 快照隔离 | 17 | 17 | 17 | 100% | 100% | 0.18 |
| 回滚预案 | 19 | 19 | 19 | 100% | 100% | 0.144 |
| 增量索引 | 19 | 19 | 19 | 100% | 100% | 0.17 |
| 灰度发布 | 31 | 31 | 31 | 100% | 100% | 0.189 |
| 成本口径 | 40 | 40 | 40 | 100% | 100% | 0.192 |
| 验收口径 | 43 | 43 | 43 | 100% | 100% | 0.19 |
| 行级锁 | 4 | 4 | 4 | 100% | 100% | 0.084 |
| 查询扩展 | 8 | 8 | 8 | 100% | 100% | 0.132 |

- **精确率也是 100%**：trigram 的 query 是短语（连续 token），不是「词都在就行」；精度陷阱里
  「成本按 Q4 口径」没有被「成本口径」误命中。
- FTS 比 LIKE 还慢一点（0.08–0.19ms vs 0.04–0.06ms），但都是亚毫秒级；FTS 的价值在 2 字以外的**语义正确性 + 规模**
  （10k 时 LIKE 全量 2.45ms、FTS 0.37ms，见 §3）。

### 2.3 中英混排 / 数字 / 标点：12/15 直接过，3 个短段查询必须混合策略

| 查询 | 真值 | FTS 命中 | FTS 召回/精确 | FTS+LIKE 混合 | 混合召回/精确 |
|---|---|---|---|---|---|
| `node:sqlite` | 14 | 14 | 100% / 100% | 14 | 100% / 100% |
| `FTS5` | 25 | 25 | 100% / 100% | 25 | 100% / 100% |
| `trigram tokenizer` | 6 | 6 | 100% / 100% | 6 | 100% / 100% |
| `WAL` | 18 | 18 | 100% / 100% | 18 | 100% / 100% |
| **`p95 耗时`** | 10 | **0** | 0% / - | **10** | **100% / 100%** |
| `v24.14.0` | 19 | 19 | 100% / 100% | 19 | 100% / 100% |
| `99.9%` | 17 | 17 | 100% / 100% | 17 | 100% / 100% |
| `12,345.67` | 18 | 18 | 100% / 100% | 18 | 100% / 100% |
| **`CN/EN 混排`** | 9 | **0** | 0% / - | **9** | **100% / 100%** |
| `req-17` | 22 | 22 | 100% / 100% | 22 | 100% / 100% |
| `kb.reindex` | 7 | 7 | 100% / 100% | 7 | 100% / 100% |
| `mem.search` | 6 | 6 | 100% / 100% | 6 | 100% / 100% |
| `JSON-RPC` | 20 | 20 | 100% / 100% | 20 | 100% / 100% |
| **`成本口径按 Q4`** | 5 | **0** | 0% / - | **5** | **100% / 100%** |
| `验收口径（v2）` | 1 | 1 | 100% / 100% | 1 | 100% / 100% |

含 <3 字符分段的 3 个查询暴露了**两种都不对的连接方式**（实测）：

| 同一条查询 | 显式 AND（本方案 builder，短段空 token） | 隐式 AND（空格，短段被静默忽略） |
|---|---|---|
| `p95 耗时` | **0 命中（fail-closed）** | 21 命中，精确率 **47.6%**（fail-open） |
| `成本口径按 Q4` | **0 命中（fail-closed）** | 7 命中，精确率 **71.4%** |
| `CN/EN 混排` | **0 命中（fail-closed）** | 9 命中，精确率 100%（语料里两词恰好同现，不代表一般情况） |

→ **兜底必须是「按段分流」**：≥3 字符的分段走 FTS，<3 字符的分段走 LIKE，两边结果取交。
实测这个混合策略在 15/15 个混排查询上召回/精确率都是 100%。实现建议见 §6。

### 2.4 FTS5 语法危险输入：必须转义，不能把用户输入直接塞进 MATCH

12 个带 FTS5 语法/标点的输入里，**5 个直接进 `MATCH` 会报 SQL 错误**：
`node:sqlite`（no such column）、`m-7f2a`、`n-fts5-vs-vector`（`-` 被当 column filter）、`-索引`、`%索引%`。
经 `buildMatchQuery()`（每段双引号包裹、内部 `"` 双写、段间 `AND`）后 **12/12 全部不报错**：

| 用户输入 | 原始进 MATCH | 转义后表达式 |
|---|---|---|
| `node:sqlite` | ERR: no such column: node | `"node:sqlite"` |
| `m-7f2a` | ERR: no such column: 7f2a | `"m-7f2a"` |
| `n-fts5-vs-vector` | ERR: no such column: fts5 | `"n-fts5-vs-vector"` |
| `-索引` | ERR: no such column: 索引 | `"-索引"` |
| `%索引%` | ERR: fts5: syntax error near "%" | `"%索引%"` |
| 说"索引" | OK（语义变了） | `"说""索引"""` |
| 成本口径 AND 验收口径 | OK（"AND"当关键字） | `"成本口径" AND "AND" AND "验收口径"` |

**结论：`mem.search` 的 query 必须先转义再进 MATCH；这是实现约束，不是可选项。**

### 2.5 精度陷阱与不归一（记录，不是 bug）

| 场景 | 实测 | 结论 |
|---|---|---|
| 非相邻词 | 文档「成本按 Q4 口径执行」查「成本口径」→ **不命中**；文档「成本口径按 Q4」→ 命中 | trigram 是连续子串语义，不产生假阳性 |
| 全角/半角括号 | 「验收口径（v2）」命中全角文档；查半角「验收口径(v2)」→ **不命中** | 不做标点归一 |
| 繁体/简体 | 查「驗收口」只命中繁体文档、查「验收口」只命中简体文档 | 不做繁简归一 |
| 英文大小写 | `FTS5` 与 `fts5` 互相命中；`trigram case_sensitive 1` 时区分（且此时只支持 GLOB 不支持 LIKE） | 默认 ASCII casefold |
| emoji | 「✅ 索引重建完成」查「索引重建」正常命中 | 标点/emoji 在 trigram 里是普通字符，不影响周边子串 |
| 1 字查询 | FTS 0 命中；LIKE 可命中 | 与 2 字同一兜底路径 |

### 2.6 bm25 / snippet 能直接给 `mem.search` 用

- `ORDER BY rank`（bm25 默认）在这批查询上**排序单调**（0 次越序）；`bm25()` 分数可用。
- `snippet(fts, 0, '<<', '>>', '…', 16)` 在**全部 131 条返回结果**里都带命中标记 → 可直接作为 `mem.search`
  的「片段」字段；`highlight()` 也可用。
- 摘要片段长度 16 token 在中文语料上观感正常；`snippet` 对 2 字兜底结果不适用（LIKE 路径没有 matchinfo）→
  2 字路径的片段用 JS 截取或用 `instr()` 定位即可（建议见 §6）。

---

## 3. 规模与性能（1k / 10k）

语料：1k = 1,005 条记忆 + 200 知识页（117,926 字符）；10k = 10,005 条记忆 + 2,000 知识页（1,176,964 字符）。
DB 形态与设计 §7 一致：`memories`/`notes` + 两个 FTS5 external content 表（trigram）+ 6 个触发器；WAL。

### 3.1 库大小 / 建库 / 重建

| 规模 | content-only DB | 全量 DB | FTS 开销 | 每文档字节 | 全量建库 | docs/s | optimize | FTS rebuild | VACUUM |
|---|---|---|---|---|---|---|---|---|---|
| 1k | 428KB | **1.29MB** | 892KB（+208%） | 1,122 | **30.9ms** | 38,997 | 4.7ms | 5.5ms | 1.5ms |
| 10k | 3.97MB | **8.54MB** | 4.57MB（+115%） | 746 | **371.9ms** | 32,280 | 31.0ms | **54.3ms** | 26.1ms |

- 索引开销主要来自 trigram（每文档约 N 个 3 字 token）；10k 时全库 **8.54MB**，离任何红线都远。
- 建库包含 `BEGIN IMMEDIATE` 单事务批量插入 + 触发器维护；10k 条 0.37s，`kb.reindex` 的 SQLite 侧完全不是瓶颈。
- `rebuild`（从 content 表重建 FTS 索引）10k 只需 **54ms**，比重新解析 10k 个文件便宜得多——`kb.reindex` 可以
  保留「主表数据在、只重建 FTS」的快路径。

### 3.2 查询耗时（`ORDER BY rank LIMIT 8`，ms）

| 规模 | 3–6 字 FTS（optimize 前） | 3–6 字 FTS（optimize 后） | 3–6 字 FTS（rebuild 后未 optimize） | 2 字 主表 LIKE（含知识页） | 2 字 主表 LIKE（仅记忆） | 2 字 FTS 表 LIKE（仅记忆） | 2 字 LIKE 全量扫描 | 混排混合 |
|---|---|---|---|---|---|---|---|---|
| 1k | p50 0.242 / p95 0.311 | **p50 0.146 / p95 0.172** | p50 0.142 / p95 0.179 | p50 0.039 / p95 0.214 | p50 0.012 / p95 0.023 | p50 0.020 / p95 0.046 | p50 0.203 / p95 0.232 | p50 0.619 / p95 0.928 |
| 10k | p50 0.433 / p95 0.689 | **p50 0.362 / p95 0.598** | p50 0.380 / p95 0.643 | p50 0.039 / p95 0.779 | p50 0.012 / p95 0.026 | p50 0.020 / p95 0.045 | p50 2.366 / p95 3.217 | p50 1.113 / p95 3.061 |

- 都远低于 50ms 红线；10k 的 FTS p95 0.59ms，2 字 LIKE p95 0.79ms（p95 的尖峰是运行时抖动，p50 稳定 0.04ms）。
- **optimize 值得做**：10k 建库后未 optimize 时 FTS p50 0.44ms，optimize 后 0.37ms（约 -16%）；`kb.reindex` 收尾做一次。
- 2 字**不要**绕道 FTS 表：主表 LIKE p50 0.012ms vs FTS 表 LIKE p50 0.019ms（还多一层 FTS 依赖）。
- 「2 字 LIKE 全量扫描」是召回评估口径（要全部结果），真实搜索有 `LIMIT 8`，只有 0.04ms。
- 混排混合策略要跑两次查询（FTS + LIKE 过滤），10k p50 1.16ms / p95 3.06ms，仍可接受；若嫌慢可给短段 LIKE 加
  `scope` 过滤或先取 FTS 候选再过滤（§6 的实现就是后者，见 `run-scale.mjs` 的 hybrid）。

### 3.3 增量维护成本（单条自动提交，ms）

| 规模 | INSERT p50/p95 | UPDATE p50/p95 | DELETE p50/p95 |
|---|---|---|---|
| 1k | 0.041 / 0.112 | 0.032 / 0.106 | 0.031 / 0.084 |
| 10k | 0.036 / 0.102 | 0.038 / 0.131 | 0.032 / 0.103 |

10k 条时单条记忆写入 + 索引维护 **<0.15ms**，`mem.capture` 每次一写 + 一次 git commit 时 SQLite 侧可忽略。
（注意：只改 `status` 元数据也会触发 UPDATE 触发器 delete+insert 同正文，成本与 UPDATE 相同——可接受，但如果
`mem.tidy` 会批量改 state，建议合并成一个事务。）

### 3.4 WAL

一次性建库 / 一次性 rebuild 会把 WAL 撑到接近库大小（1k：1.25MB；10k：**9.02MB**），
`PRAGMA wal_checkpoint(TRUNCATE)` 后归零（10k 0.1ms），optimize 后 WAL 4.63MB 再 checkpoint。
→ **`kb.reindex` 收尾必须做一次 checkpoint**，否则 WAL 会留一份接近库大小的文件。

---

## 4. 一致性：external content 表怎么维护、`kb.check` 怎么写

### 4.1 触发器模式（与被测 schema 一致）

```sql
CREATE TABLE memories (
  rowid INTEGER PRIMARY KEY AUTOINCREMENT,   -- 必须是整数 rowid；TEXT 业务 id 另列
  id TEXT NOT NULL UNIQUE,
  body TEXT NOT NULL,
  ...
);
CREATE VIRTUAL TABLE memories_fts USING fts5(
  body, content='memories', content_rowid='rowid', tokenize='trigram'
);
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
  INSERT INTO memories_fts(rowid, body) VALUES (new.rowid, new.body);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
  INSERT INTO memories_fts(memories_fts, rowid, body) VALUES('delete', old.rowid, old.body);
END;
CREATE TRIGGER memories_au AFTER UPDATE ON memories BEGIN
  INSERT INTO memories_fts(memories_fts, rowid, body) VALUES('delete', old.rowid, old.body);
  INSERT INTO memories_fts(rowid, body) VALUES (new.rowid, new.body);
END;
```

- INSERT/UPDATE/DELETE 三种同步全部验证通过（含 10k 批量建库、并发写入后 FTS vs LIKE 集合一致）。
- 知识页三列（title/summary/body）同样可行：UPDATE 触发器 delete 命令要带**全部旧列值**，title 改了旧标题词即移除、
  新标题词命中。
- 主键用 `INTEGER PRIMARY KEY AUTOINCREMENT`：删行后 rowid 不复用，避免 external content 行号错配。

### 4.2 关键发现：`kb.check` 必须用 `integrity-check(rank=1)`

SQLite FTS5 的 `integrity-check` 有两种形态，实测差异是决定性的：

| 漂移场景 | `integrity-check`（不传 rank） | `integrity-check, rank=1` |
|---|---|---|
| 主表 UPDATE 但绕过触发器（索引旧、内容新） | **PASS（查不出）** | **FAIL：database disk image is malformed** |
| 主表 INSERT 但绕过触发器（索引缺行） | **PASS（查不出）** | **FAIL** |
| 主表 DELETE 但绕过触发器（索引多行） | **PASS（查不出）** | **FAIL** |
| 直接往 FTS 表塞不存在的 rowid（幽灵行） | **PASS（查不出）** | **FAIL** |
| 正常状态 | PASS | PASS |
| `rebuild` 之后 | PASS | PASS |

- 不传 rank 只查「索引内部一致性」；传 `rank=1` 才**同时校验 external content 主表**。设计里 `kb.check` 如果只写
  第一种，漂移会**静默漏报**。
- 报错是 SQLite 的 `SQLITE_CORRUPT`，消息固定为 `database disk image is malformed`（node:sqlite 抛异常）。
  `kb.check` 捕获后应报「FTS 索引与主表不一致，请执行 kb.reindex」，不要试图解释成磁盘损坏。
- 成本：10k 规模仅索引 **13.7ms**、含内容表 **24.1ms**，`kb.check` 每次全量跑完全可接受。
- 可加一层「抽样对比 FTS 结果集 vs 主表 LIKE」作为回归检查（10k、5 个查询 18.9ms），防的是查询构造器/触发器被改坏，
  不是替代 rank=1 校验。

### 4.3 `INSERT OR REPLACE` 是坑；`recursive_triggers` 能修

- 实测：对 `memories` 执行 `INSERT OR REPLACE`，SQLite 的隐式 DELETE **默认不触发 DELETE 触发器** →
  旧索引残留、新索引写入，`integrity-check(rank=1)` 报错，旧正文仍可被搜到（脏结果）。
- 两种修法（都验证过）：① 写入路径禁用 `INSERT OR REPLACE`，用普通 INSERT/UPDATE/DELETE；
  ② 每个写连接 `PRAGMA recursive_triggers = ON`，隐式 DELETE 也会触发 DELETE 触发器，REPLACE 后一致性保持。
  **建议选 ①**（设计里本来就是追加/状态标记，没有 REPLACE 需求），②作为兜底。
- `rebuild` 能修复 REPLACE 造成的漂移（实测）。

### 4.4 重建路径

两条都验证通过：

1. **FTS 快路径**：`INSERT INTO memories_fts(memories_fts) VALUES('rebuild')` 从 content 表重建（10k 54ms）；
   若索引严重不一致可先 `delete-all` 再 `rebuild`。
2. **全量重建路径**：新建 DB / 无触发器时先把文件解析结果写进主表，再对 FTS 表 `rebuild`（实测 rebuild 前 FTS 0 命中、
   rebuild 后与主表 LIKE 一致）。适合 `kb.reindex` 的「文件是真相」全量重扫。

`rebuild`/`optimize` 后建议再 `wal_checkpoint(TRUNCATE)`。

---

## 5. WAL 并发（`mem.search` 会不会被写卡住）

| 场景 | 实测 |
|---|---|
| 同进程双连接快照隔离 | 写事务未提交时读连接读不到新行（before=10005 / duringTxn=10005），提交后可见（10025） |
| 写事务打开期间读延迟 | p50 1.28ms / p95 1.32ms（1k+2k 规模库里查询 + count） |
| 1 writer + 1 reader 并发（子进程） | writer 300/300 成功；reader **552 次查询 0 错误**，p50 2.0ms / p95 **5.5ms** / max 9.5ms；count 单调不减 |
| 双 writer 并发 | 各 150/150 成功，0 BUSY 报错（`busy_timeout=5000`），最终 count 精确、`integrity-check(rank=1)` 通过、FTS/LIKE 集合一致 |
| 读负载下 checkpoint | 可用：WAL 4.17MB → 0（checkpoint 1.6ms），期间 reader 0 错误 |
| 最终一致性 | 并发写入结束后 `integrity-check(rank=1)` 通过、count = base+600+250 精确 |

**结论：WAL + `busy_timeout=5000`（hub 现状）足够。** 读永远不阻塞（最多被瞬时 CPU/IO 影响，p95 仍 <6ms）；
写是单写者串行，双 writer 靠 busy_timeout 排队不丢写。`kb.check`/`kb.reindex` 在 hub 进程里跑也会影响写延迟，
建议放到低频维护窗口（如认领时触发或定时任务）。

---

## 6. 2 字查询兜底建议：LIKE，按段混合，不要上 bigram

### 6.1 推荐方案（= 设计原方案 + 明确语义）

1. **切段**：`segments = query.trim().split(/\s+/)`，按 Unicode 码点算长度。
2. **全短**（所有段 <3 字符，含 1 字）：纯 LIKE 路径。
   - `memories`: `body LIKE '%seg%' ESCAPE '\' AND ...`
   - `notes`: 每段 `(title LIKE ? OR summary LIKE ? OR body LIKE ?)`，段间 AND。
   - 排序：LIKE 无 rank，建议 `ts DESC`（新记忆优先）或 `rowid DESC`；`scope`/`kind` 过滤直接加在 WHERE。
   - 片段：JS 用 `indexOf` 截取命中前后 20–30 字即可（和 FTS 的 snippet 观感一致）。
3. **长短混合**（有 ≥1 个 ≥3 字符段）：长段走 FTS 取候选，短段作为 LIKE 条件过滤候选。
   ```sql
   SELECT m.id, m.ts, bm25(memories_fts) AS score,
          snippet(memories_fts, 0, '<<', '>>', '…', 16) AS snip
     FROM memories_fts JOIN memories m ON m.rowid = memories_fts.rowid
    WHERE memories_fts MATCH ?            -- 只放 ≥3 字符段，AND 连接
      AND m.body LIKE ? ESCAPE '\'        -- 每个 <3 字符段一条，AND 连接
    ORDER BY rank LIMIT 8;
   ```
   知识页同理（短段 3 列 OR 过滤）。
4. **全空 / 纯标点**：返回空结果，不抛错（FTS5 空 MATCH 会报错，LIKE 无意义）。
5. **转义**：MATCH 侧每段双引号包裹 + 内部 `"` 双写；LIKE 侧 `%`/`_`/`\` 转义 + `ESCAPE '\'`。

实测该策略：2 字 18/18 查询召回 100%；混排 15/15 召回/精确率 100%；10k 下纯 2 字 LIMIT 8 p95 0.78ms、
混合查询 p95 3.06ms。

### 6.2 为什么不用「查询扩展」/ bigram 侧索引（虽然它能跑）

我实现并实测了 bigram 侧索引方案（正文预切相邻双字 → contentless-delete FTS5 表 + 自定义 SQL 函数
`bi_grams()` + 触发器维护）：

| 指标（10k） | trigram 主索引 | bigram 侧索引 | LIKE 兜底 |
|---|---|---|---|
| 索引开销 | 4.92MB | **3.04MB** | 0 |
| 2 字查询（全量结果） | 不支持 | p50 0.94 / p95 1.51ms | p50 2.37 / p95 2.68ms |
| 2 字查询（LIMIT 8） | 不支持 | p50 0.028 / p95 0.032ms | p50 0.04 / p95 0.78ms |
| 3–6 字查询 | p50 0.31 / p95 0.44ms | p50 0.15 / p95 0.24ms | 全量扫描 |
| 250 条语料召回/精确率 | 3–6 字 100% | 2 字 18/18、3–6 字 20/20、混排 15/15 全 100% | 100% |
| 维护复杂度 | 内置 tokenizer，零额外代码 | 自定义 SQL 函数必须在**每个写连接**注册；多一套表/触发器；测试里新连接忘注册直接 `no such function` | 无 |
| 1 字查询 | 不支持 | 不支持 | 支持 |

**结论：bigram 技术上是可行的（甚至索引更小、2 字更快），但不建议现在上。** 理由是 LIKE 兜底在 10k 规模已经
p95 <1ms、召回 100%、零新增 schema/函数/运维风险；bigram 的收益（2 字查询快 ~0.01–0.9ms）在这个量级没有意义，
代价却是「写连接必须记得注册函数」这类容易在 hub/CLI/reindex 多进程里踩的坑。**留作规模涨到 100k+ 或 2 字查询占比
很高时的 Plan B**，数据已备好（`run-bigram.mjs`）。

> 另：不要用「FTS 表上做 2 字 LIKE」当兜底——10k 主表 LIKE p50 0.012ms vs FTS 表 LIKE 0.019ms，没有速度收益，
> 还多一层 FTS 依赖（索引坏了兜底也跟着坏）。

---

## 7. 对设计的落点（建议改哪几处）

在 `docs/design-knowledge.md` §7 / §10 的基础上，建议补这几条（不改架构，只是把实测结论写死）：

1. **§7 中文检索**：确认 trigram 方案成立；把「2 字查询不命中，用 LIKE 兜底」细化成 §6.1 的「按段分流」语义
   （1–2 字段走 LIKE、≥3 字段走 FTS、混排取交），并写明「FTS 查询必须转义」与「2 字路径按时间排序」。
2. **`kb.check`**：对 `memories_fts` / `notes_fts` 各跑一次
   `INSERT INTO <ft>(<ft>, rank) VALUES('integrity-check', 1)`（10k 全量 24ms）；失败（SQLITE_CORRUPT /
   `database disk image is malformed`）→ 报「索引与主表不一致，建议 kb.reindex」。**不要只写不带 rank 的形态。**
3. **`kb.reindex`**：`delete-all`/`rebuild` → `optimize` → `wal_checkpoint(TRUNCATE)`；触发器随 schema 一起建；
   全量重扫时也可以「先写主表（触发器可临时不建）再 rebuild」的快路径（实测可行）。
4. **写入路径**：禁用 `INSERT OR REPLACE`（或用 `PRAGMA recursive_triggers=ON`）；主表 rowid 用
   `INTEGER PRIMARY KEY AUTOINCREMENT`，业务 id 用 TEXT UNIQUE；FTS 表用 `content_rowid='rowid'`。
5. **`mem.search`**：`ORDER BY rank LIMIT 8` + `snippet(...)` 直接可用；查询构造器统一走
   `buildMatchQuery()` 的转义规则；2 字/混排走 §6.1。
6. **CI/启动自检**：加一个 30 秒的能力冒烟（Node ≥24.9、`import('node:sqlite')`、`PRAGMA compile_options` 含
   `ENABLE_FTS5`、能建 `tokenize='trigram'` 表、`integrity-check(rank=1)` 可执行），把「换 Node 后 FTS5 没了」
   「experimental API 变了」挡在启动阶段。本 spike 的 `run-capability.mjs` 可直接复用。
7. **红线**：本验证没有触发需要换方案的红线。真会让方案失效的条件是产品需求层面而非性能：要语义/同义召回、
   要 <2 字的高亮检索、要 100k+ 且 2 字查询高 QPS —— 到那天再考虑向量检索或 bigram 侧索引（§6.2），
   检索层接口（`mem.search`）不需要变。

---

## 8. 复跑

```bash
bash spike/fts5/run-all.sh          # 全量：能力 + 召回 + 规模 + 一致性 + WAL + bigram 对照，约 10 秒
```

- 环境要求：Node ≥ 24（`node:sqlite`）；脚本自动用 `scripts/lib/node.sh` 解析 Node 24（也可 `AG_NODE_BIN=...`）。
- 本次结果：**135 PASS / 0 FAIL**（capability 29、recall 18、scale 18、consistency 38、wal 20、bigram 12）。
- 单项：
  - `node --no-warnings spike/fts5/run-capability.mjs`
  - `node --no-warnings spike/fts5/run-recall.mjs`
  - `node --no-warnings spike/fts5/run-scale.mjs`
  - `node --no-warnings spike/fts5/run-consistency.mjs`
  - `node --no-warnings spike/fts5/run-wal.mjs`
  - `node --no-warnings spike/fts5/run-bigram.mjs`
  - `node --no-warnings spike/fts5/aggregate.mjs`（汇总，重跑单项后刷新 summary）
- 日志：`spike/fts5/logs/<runner>.json`（逐条 `[check]`）、`*.out`（控制台）、`*-tables.md`、`final-summary.{json,md}`。
- DB 全在系统临时目录，跑完删除；语料由 seed 确定性生成，任何机器复跑数值应在同一量级。

### 证据索引（结论 → 日志）

| 结论 | 证据文件 | 关键 check |
|---|---|---|
| Node 24 有 FTS5/trigram，Node 20 没有 | `capability.json` | `默认 PATH 的 node 没有 node:sqlite`、`SQLite 编译时带 ENABLE_FTS5`、`trigram 子串命中` |
| 2 字 FTS 0 命中、LIKE 100% | `recall.json` | `2 字查询：FTS5 trigram 全部 0 命中`、`LIKE 兜底召回 18/18 = 100%` |
| 3–6 字召回/精确 100% | `recall.json` | `FTS5 trigram 召回 284/284 = 100%`、`精确率 100%`、`FTS 与 LIKE 基线结果集完全一致（20/20）` |
| 混排短段 fail-closed / fail-open、混合策略 100% | `recall.json` + `recall-tables.md` §3.1 | `buildMatchQuery 用显式 AND：…整条 0 命中`、`隐式 AND…精确率下降`、`混合策略…100%` |
| 危险输入必须转义 | `recall.json` | `原始用户输入直接进 MATCH 会报 SQL 错误（5/12）`、`转义后 0 报错` |
| 1k/10k 大小/耗时 | `scale.json` + `scale-tables.md` | `索引文件 1.29MB/8.54MB < 200MB 红线`、`全量建库 30.9/371.9ms`、`FTS 查询 p95 0.172/0.598ms` |
| 一致性 / integrity-check(rank=1) 才查得出漂移 | `consistency.json` | `integrity-check（不带 rank=1）查不出`、`integrity-check(rank=1) 能查出`、`rebuild 后漂移修复` |
| WAL 并发读不阻塞 | `wal.json` | `WAL 快照隔离`、`reader … 0 错误`、`两个 writer … 并发完成` |
| bigram 备选方案可行但不必上 | `bigram.json` + `bigram-tables.md` | `2 字查询…100%`、`bigram 索引开销 3.04MB（trigram 4.92MB）` |

---

## 9. 未验证 / 后续

- **真实文件链路**：`kb.reindex` 读 10k 个 md 文件、YAML frontmatter 解析、git commit 频率（每次写一 commit）的
  总耗时未在本次验证里覆盖（只验了 SQLite 侧）。建议实现后补一条「10k 文件全量重扫」的端到端计时。
- **真实查询分布**：本次 38 个查询是按语料词表分层挑的，不是线上日志；trigram 方案对「用户输入的词在文档里不是
  连续子串」的情况天然不召回（同义改写、插入虚词），真实召回率会低于 100%，需上线后按实际查询评估。
- **100k+ / 长文档**：1.18M 字符、10k 条是本次上限；10 万字级别的单页、100k 条记忆未测（线性外推问题不大，
  但 optimize/rebuild 耗时和内存占用要重测）。
- **多进程写**：spike 用 2 个子进程模拟 writer；真实 hub 可能多进程（MCP server + CLI），busy_timeout 与
  WAL 的行为已验，但真实竞争频率未测。
- **过滤 / 排序调参**：`scope`/`kind` 过滤的查询计划、`bm25(notes_fts, 2.0, 1.5, 1.0)` 列权重、snippet 长度在中文
  的观感未调；这些是产品参数，不影响方案成立结论。
- **版本/平台**：Windows/Linux、Node 22/25、SQLite 3.4x/3.6x 未测；`node:sqlite` 是 experimental API，
  升级 Node 前应跑一遍 `run-capability.mjs`。
