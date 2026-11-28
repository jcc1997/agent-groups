# 技术方案（TD）模板与文档体系调研

- 日期：2026-11-22
- 范围：TD/RFC/ADR/arc42 等成熟写法、AI 时代 spec-driven 做法、本仓库 docs/ 的改进方案
- 产出：本文件 + 可直接复制的 TD 模板（§6）+ ADR 模板（§7）
- 写权限：仅本文件；未改其他文档

## 0. 三句话结论

1. **文档按「回答什么问题」分五类**：需求（为什么做、做什么）、TD（怎么实现、为什么这么选）、ADR（一个决策为什么这么定）、证据+验证矩阵（结论有没有被证明）、契约（两端怎么对接）。一类文档只回答一类问题，越界就是现在混乱的根源。
2. **TD 要有固定骨架和硬预算**：模板本身 ≤1.5 页（约 70 行）；正文硬上限 250 行，超过就先拆子系统。只写结论、模型与不变量、契约指针、失败语义、备选与取舍、影响面、风险与未验证、验证计划、未决；代码/schema/原始日志贴链接，单个决策单独走 ADR。
3. **当前 docs/ 的问题不是写得不够，是没有容器**：契约裂成 `docs/api.md` + `hub/notes.md` + `web/README.md` 三份；决策塞在证据文档里（`hub/bus-boundary.md`、`runtime-delivery.md §C`、`runtime-gateway.md §7`）；TD（`docs/td-runtime.md`）与契约互不引用。先把契约合并、把 `design.md` 拆开，模板才落得下去。

---

## 1. 候选模板与规范（带来源）

### 1.1 Google Design Doc

- 来源：[Design Docs at Google — Malte Ubl](https://www.industrialempathy.com/posts/design-docs-at-google/)（2020）；同作者的模板式长文 [Design docs – A design doc](https://www.industrialempathy.com/posts/design-doc-a-design-doc/)（2015）
- 是什么：写代码前由作者/共同作者写的非正式文档，记录**高层实现策略与关键设计决策，重点是考虑过的 trade-off**。
- 固定结构（原文 Anatomy）：Context and scope → Goals and non-goals → The actual design（含 system-context diagram、API、数据存储、代码/伪代码的取舍）→ Alternatives considered → Cross-cutting concerns（security/privacy/observability）。
- 长度：大项目 10–20 页是甜点区，增量改进可用 1–3 页 mini design doc；超出就该拆问题。
- 生命周期（原文 4 阶段）：Creation and rapid iteration → Review → Implementation and iteration → Maintenance and learning；**没上线前必须更新文档**，上线后改动常被隔离成新文档（"amendments"），作者建议在原文档加链接。
- 反模式（原文明确点名）：如果文档只是"我们要怎么实现"而没有 trade-off、备选方案和决策理由，那它就是 **implementation manual**，不如直接写代码。

### 1.2 RFC 家族：Rust RFC / PEP / IETF

三者都是"**准备做什么、请大家评审**"的提案文体，但治理粒度差别很大。

**Rust RFC**
- 来源：模板 [rust-lang/rfcs 0000-template.md](https://github.com/rust-lang/rfcs/blob/main/0000-template.md)（本调研通过 GitHub contents API 读取原文核对）；流程 [rustc-dev-guide: Implementing new language features](https://rustc-dev-guide.rust-lang.org/implementing_new_features.html)（FCP / rfcbot）
- 模板结构（顺序固定）：`Summary` → `Motivation` → `Guide-level explanation` → `Reference-level explanation` → `Drawbacks` → `Rationale and alternatives` → `Prior art` → `Unresolved questions` → `Future possibilities`。
- 元数据只有 4 行：Feature Name、Start Date、RFC PR、Rust Issue；**模板没有 status 字段**，状态由"文件是否合入 `text/`"表达。
- 评审机制：Final Comment Period（FCP）+ 团队/子团队签核；有争议的改动必须走 RFC，小的直接 PR。

**Python PEP**
- 来源：[PEP 1 – PEP Purpose and Guidelines](https://peps.python.org/pep-0001/)
- 是什么：给 Python 社区或核心开发的设计文档；三类（Standards Track / Informational / Process），每篇必须有 champion。
- 必备章节（PEP 1 "What belongs in a successful PEP"）：Preamble（RFC 2822 头）→ Abstract（~200 词）→ Motivation → Specification → Rationale（含备选设计与被否想法）→ Backwards Compatibility → Security Implications → How to Teach This → Reference Implementation → Rejected Ideas → Open Issues → Acknowledgements → Change History。
- 生命周期：Draft → Accepted / Provisional / Final / Deferred / Rejected / Withdrawn / Superseded；**一旦定稿就是历史文件，不再是活的规范**（活的规范去 Language Reference）。
- 关键启示：PEP 把「被否的想法」写成正式章节（Rejected Ideas），和「未决问题」（Open Issues）分开——这两点正是我们 TD 缺的。

**IETF RFC / Internet-Draft**
- 来源：[RFC 7322 – RFC Style Guide](https://www.rfc-editor.org/rfc/rfc7322.html)
- 是什么：所有 RFC 从 Internet-Draft 开始，经 stream 批准后成为**不可变的存档文档**（勘误走 errata）；"Status of This Memo" 说明它在标准体系里的地位。
- 结构（RFC 7322 §4）：First-page header / Title / Abstract / Status of This Memo / Table of Contents / Body（1. Introduction、2. Requirements Language、正文、IANA Considerations、Security Considerations、References〔Normative + Informative〕）/ Appendices / Acknowledgements / Author's Address。
- 长度与生命周期：面向长期存档；正文可以长，但格式、引用、术语高度形式化。**对我们过重**，只借两点：显式的 Security/兼容性章节、Normative vs Informative References 的分法。

### 1.3 ADR：Nygard 与 MADR

**Nygard 原始格式**
- 来源：[Documenting Architecture Decisions — Michael Nygard](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions)（2011）
- 解决的问题：记录"**一个架构上重要的决策为什么这么定**"，避免后人盲目接受或盲目推翻。
- 格式：Title（短名词短语）→ Context（力量/约束，价值中立）→ Decision（主动语态 "We will …"）→ Status（proposed / accepted / deprecated / superseded）→ Consequences（好、坏、中性全列）。
- 规则：编号单调递增、不复用；整篇 1–2 页；决策被推翻时**旧记录保留并标 superseded**；文件放 `doc/arch/adr-NNN.md`。
- 原文理由（很贴我们的场景）："Large documents are never kept up to date. Small, modular documents have at least a chance at being updated."

**MADR 4.0**
- 来源：[MADR — Markdown Architectural Decision Records](https://adr.github.io/madr/)（模板全文在页面 Full template；仓库 [adr/madr](https://github.com/adr/madr)）
- 比 Nygard 多的字段：YAML front matter 里的 `status` / `date` / `decision-makers` / `consulted` / `informed`（RACI）、`Decision Drivers`、`Considered Options`、`Decision Outcome`（含因为…）、`Consequences`、`Confirmation`（怎么确认实现符合决策）、`Pros and Cons of the Options`。
- 适用：需要归档"为什么否掉其他方案"的团队；模板比 Nygard 长，但仍是"一决策一文件"。
- 对我们：**取 MADR 的 status + Considered Options + Consequences，砍掉 RACI 和 Pros/Cons 长表**，压到 10 行内（§7）。

### 1.4 arc42

- 来源：[arc42 Template Overview](https://arc42.org/overview/)；分节文档 [docs.arc42.org](https://docs.arc42.org/)
- 回答的问题：**系统全貌**——"该记录什么、怎么沟通架构"。12 节：1 Introduction & Goals、2 Constraints、3 Context & Scope、4 Solution Strategy、5 Building Block View、6 Runtime View、7 Deployment View、8 Crosscutting Concepts、9 Architectural Decisions、10 Quality Requirements、11 Risks & Technical Debt、12 Glossary。
- 性质：活的架构文档，可按需裁剪；第 9 节明确把"重要决策"单列（通常链到 ADR）。
- 对我们：**不照搬 12 章**（本地单人项目写不动也读不完）。只借 1/3/5/9/11 做一页 `docs/design/architecture.md`：目标、上下文与边界、模块分解、决策索引、风险。

### 1.5 「Tech Spec」常见章节（行业惯例，不是标准）

"Tech Spec"没有统一规范，它是公司内部模板的统称。可核对的样例：

- Atlassian 系 TDD 模板（[arkcase Technical Design Document - Template](https://arkcase.atlassian.net/wiki/spaces/AD/pages/1822752769/Technical+Design+Document+-+Template)）：Purpose → Requirements（含非功能） → Out of Scope (Non-goals) → Design 细节 → …
- Notion 技术方案模板（[templateTechSpec](https://www.notion.so/catalinacannabis/templateTechSpec-4cb369a298f24f84a4b2d8d8531e0ad6)）：Problem statement → Goals → Non-goals → Proposed solution → Risks → …
- Folijet 模板（[Technical Documentation Template](https://folio-org.atlassian.net/wiki/spaces/FOLIJET/pages/1400799/Folijet+-+Technical+Documentation+Template)）：Introduction → Goals → Requirements（Functional/Non-Functional）→ Technical Design（Architecture Overview / Components / API）→ …

**共同骨架**（把三份样例+Google DD 取交集）：背景/问题 → 目标 → 非目标 → 方案 → 备选方案与取舍 → 影响面 → 风险 → 里程碑/回滚。这份交集就是本调研 §6 的模板底稿，但做了"一页半"裁剪：**里程碑/任务分解不进 TD（进 plans/），回滚放进 §7 影响面**——因为一份 TD 对应一次改动，而不是一个项目。

**Amazon PR/FAQ 是反面参照，不是 TD**
- 来源：[An insider look at Amazon's culture and processes（Working Backwards 书摘）](https://www.aboutamazon.com/news/workplace/an-insider-look-at-amazons-culture-and-processes)
- 它回答的是"**值不值得做、客户体验是什么**"：PR（≤1 页）+ FAQ（≤5 页），评审会上大家默读后逐段挑战，多数想法在这一步被否。
- 把它当 TD 写的症状：整篇是主张和用户故事，没有接口、没有失败语义、没有 trade-off，评审无法回答"这么实现会不会崩"。我们的 `design.md`（PRD）是这一类；不要把 PRD 的写作口吻带进 TD。

### 1.6 对比表

| 模板 | 回答什么问题 | 谁读 | 粒度 | 生命周期 | 我们能借什么 |
|---|---|---|---|---|---|
| Google Design Doc | 怎么实现、为什么这么选 | 同组工程师 + 资深评审 | 10–20 页；mini 1–3 页 | 评审→实现→维护；未上线必须更新 | 结构（结论/目标与非目标/取舍/备选）；"别写成实现手册"的红线 |
| Rust RFC | 准备做什么、值不值得合入 | 语言团队 + 社区 | 数页到数十页 | PR → FCP → 合入/关闭；合入后冻结 | Summary/Motivation/Drawbacks/Unresolved 的骨架；FCP 式"限期反对" |
| PEP | 新特性提案 + 设计理由 | 核心开发者/指导委员会 | 数页 | Draft→Final→历史文件；Rejected/Open Issues 单列 | "被否想法"与"未决问题"必须成节 |
| IETF RFC | 长期标准/协议存档 | 全体实现者 | 长，形式化 | 一经发布不可变（勘误另记） | Normative/Informative 引用分离；Security Considerations 强制 |
| Nygard ADR | 一个决策为什么这么定 | 未来维护者（含 agent） | 1–2 页 | 不可变，推翻=新 ADR + superseded | 编号、状态、后果、旧记录保留 |
| MADR | 同上，结构化 | 同上 + 决策相关人 | 1–2 页 | 可 front matter 管理状态 | status/date、Considered Options、Confirmation |
| arc42 | 系统全貌 | 新成员/架构评审 | 一本书 | 活文档 | 只借 §1/§3/§5/§9/§11 做一页概览 |
| Tech Spec（企业模板） | 怎么实现 | 实现者 + 评审 | 2–10 页 | 项目期有效 | 背景/目标/非目标/方案/风险/回滚的交集 |
| Amazon PR/FAQ | 值不值得做、客户体验 | 决策层 | PR≤1 页 + FAQ≤5 页 | 立项文档，可多次改 | 用来区分"需求文档"与"技术方案"，不要混用 |

---

## 2. 文档类型学：一类文档只回答一类问题

| 类型 | 唯一要回答的问题 | 写者 | 读者 | 何时写 | 生命周期 | 越界的症状 |
|---|---|---|---|---|---|---|
| 需求（PRD） | 为什么做、给谁、做什么/不做什么 | 产品/lead | 全体实现者、评审 | 需求收敛时 | 版本化（v1.x），变更记录；不追实现 | 开始写接口和部署方案（如 design.md §16/§17） |
| 方案（TD） | 给定需求与证据，怎么实现、为什么这么选 | 子系统 owner | 实现者、评审 | 动工前；证据到位后 | 评审通过→随实现更新→上线冻结；大改重开 TD | 贴全量 schema/日志、把"未验证"写成结论 |
| 决策（ADR） | 一个决策为什么这么定、否了什么 | 决策 owner | 未来维护者、agent | 决策当场 | **不可变**；推翻=新 ADR 标 superseded | 决策写在证据/TD 里，没状态没日期 |
| 证据（spike/e2e） | 这个论断有没有被证明、怎么复跑 | 跑验证的人 | TD 作者、评审 | 验证时 | 一次性；跑完冻结，失效标 superseded | 结论不登记到验证矩阵，散落各文 |
| 验证矩阵 | 哪些结论仍成立、哪些待验/过期 | lead/评审 | 全体 | 持续 | 活文档（唯一状态表） | 只有清单没有证据链接和日期 |
| 契约 | 两端怎么交互、字段/事件/错误的语义 | 平台 owner + 契约评审 | hub/web/runtime/mock 实现者 | 动工前 | 版本化 v0.x + changelog；破坏性变更走 ADR | 契约分裂、扩展端点只在实现里 |
| 计划（plan） | 这一版做什么、谁做、验收标准 | lead | 团队 + agent | 切片开始前 | 完成即归档（archived） | 计划与需求/验证清单互相重复 |
| 索引（README） | 评审该看哪份、每份现在什么状态 | lead | 所有人/agent | 随时 | 活文档 | 文档没有单一入口 |

**几个容易混淆的边界，给评审时用：**
- ADR vs RFC：ADR 记"已经定了，为什么"；RFC 是"还没定，请大家评"。RFC 结论落地后应产出 ADR。
- ADR vs Design Doc：ADR 是点（一个决策），Design Doc 是面（一套实现策略 + 多个决策的取舍）；一个 TD 可以引用 3–5 个 ADR。
- arc42 vs TD：arc42 描述系统全貌（长期），TD 描述一次改动的实现（一次性）；别用 TD 冒充系统文档，也别把 arc42 塞进每个 TD。
- PRD vs PR/FAQ vs TD：PRD/PR-FAQ 论证"要不要做"，TD 论证"怎么做才不崩"。

---

## 3. AI 时代的新做法

### 3.1 Spec-driven development（SDD）

- **GitHub Spec Kit**（[官方文档](https://github.github.io/spec-kit/)，[发布博客](https://github.blog/ai-and-ml/generative-ai/spec-driven-development-with-ai-get-started-with-a-new-open-source-toolkit/)）：核心流程 **Specify → Plan → Tasks → Implement → Converge**；每个阶段产出 Markdown artifact 喂给下一阶段；另有 `constitution`（项目原则与不可谈判的约束，见 [Microsoft Learn 的 Spec Kit 模块](https://learn.microsoft.com/zh-cn/training/modules/spec-driven-development-github-spec-kit-greenfield-intro/8-examine-github-spec-kit-commands-results)）。口号是"让 intent 和 evidence 跑在 implementation 前面"。
- **Kiro Specs**（[Specs 文档](https://kiro.dev/docs/specs/)）：每个 spec 固定三文件 **requirements.md / design.md / tasks.md**；design.md 明确要求系统架构、组件设计、时序图、错误处理与测试策略；三种 spec 类型（Feature/Bugfix/Quick）按需选。
- **Kiro Plan mode**（[Plan mode 文档](https://kiro.dev/docs/specs/plan/)）：先只读调研（读代码、grep/glob、web 搜索）→ 产出分步实现计划（问题陈述/需求/任务分解，每任务带 demo 验收）→ 用户批准 → **计划作为 context 交给执行 agent**。
- **对我们最直接的一条**：SDD 把"文档"变成 agent 之间的交接协议。我们这套平台里 lead + hub/web/runtime agent 协作，等价于一个小型 SDD：PRD → TD → 契约 → tasks（带写权限）→ 实现 → 验证。现在缺的是每一段的边界和交接物。

### 3.2 AGENTS.md / CLAUDE.md 怎么约束 agent 写方案

- **AGENTS.md**（[agents.md](https://agents.md/)）：定位是"**README for agents**"，已是 6 万+ 开源项目采用的开放格式，没有必填字段；关键是**就近生效**——子目录里的 AGENTS.md 覆盖根目录的；它是活文档。
- **CLAUDE.md**（[Claude Code 官方文档：How Claude remembers your project](https://code.claude.com/docs/en/memory)）：
  - 每次会话开始加载；官方建议**单文件 <200 行**，长文件会降低遵循度。
  - 明确说 "Claude treats CLAUDE.md files as context. **They aren't enforced configuration.**"——要"必须发生/绝不能发生"的规则，得用 hook / deny 规则 / CI。
  - 路径作用域规则（`.claude/rules/` + `paths:`）可以只在相关文件被打开时加载。
- **对我们的含义**：把"TD 必须包含结论/非目标/风险表、≤250 行"写在 AGENTS.md 里只是**软约束**；要真拦住，用 CI 脚本或 pre-commit（我们已有 `hub/scripts/smoke.sh` 这种模式，加一个 `scripts/check-docs.sh` 即可）。
- 另一个 AI 相关事实：agent 会照着读到的旧文档行动。**过期文档没有标记，比没有文档更危险**——所以状态字段（draft/accepted/superseded/expired）必须写在文档头，而不是靠人记。

### 3.3 Plan-then-code 的实践

- Kiro Plan mode：计划批准后才进入执行，且计划作为执行上下文（见上）。
- Claude Code 官方最佳实践（[Best practices for Claude Code](https://code.claude.com/docs/en/best-practices)）：
  - 先"采访"式澄清，把结论写进 `SPEC.md`；**然后开新会话从 SPEC 开始建**，让实现从"写下来的 definition of done"起步；
  - 审查时让 reviewer **对照 SPEC.md 检查 diff**（每条需求是否实现、边界用例是否有测试）；
  - 要求给出**证据**（跑了什么命令、输出是什么），而不是"测试通过了"。
- 对我们的含义：交给实现 agent 的应该是 **TD + 契约 + 任务清单 + 写权限** 四件套，而不是聊天记录。`docs/plan-v0.1.md` 里的"分工与写权限"表方向完全正确，应该保留并标准化。

---

## 4. 现状盘点：17 份 Markdown（docs/ 10 + 子目录 7；下表按职责合并了 spike 复跑说明）

### 4.1 清单

| 文件 | 行数 | 自称 | 实际内容 | 主要问题 |
|---|---|---|---|---|
| `docs/design.md` | 336 | 需求文档 v1.0 | 产品需求 + §16 运行时编排 + §17 部署 | 越界写 TD/架构；§13 与 §13.1 两节都讲房间 |
| `docs/td-runtime.md` | 226 | TD v3，待评审 | 运行时/房间/投递/适配器方案 | 无 inbound 引用；不引用 api.md；§6 风险状态未随新证据更新 |
| `docs/api.md` | 60 | Hub API 契约 v0.1 | 对象 + 15 REST + 1 SSE | 已落后于 design/td-runtime（无 thread/cursor/seq）；6 个扩展端点不在内 |
| `docs/runtime-spike.md` | 625 | 运行时 spike | DSH/Codex 三路线证据 | 证据文档，无统一封装；结论未收敛成矩阵 |
| `docs/runtime-delivery.md` | 450 | 投递语义调研 | 证据 + §C 决策建议 | 决策藏在 450 行里；§C 是 ADR 内容 |
| `docs/runtime-gateway.md` | 389 | 网关验证（11-22） | 证据 + §7 通道选型建议 | 同上；L19 说"详见 §8 的取舍与建议"，实际 §8 是环境说明（自引用错位） |
| `docs/validation.md` | 39 | 验证清单 | 6 项 + 已有结论 | 无证据列/日期列；结论停在 gateway 之前 |
| `docs/validation-nested.md` | 364 | 验证 2 证据 | e2e 证据 | 证据文档，无统一封装 |
| `docs/validation-canvas.md` | 229 | 验证 4 证据 | 画布协议验证 + v1.1 协议草案 | 协议草案应进契约/spike 协议文件 |
| `docs/plan-v0.1.md` | 48 | v0.1 切片 | 范围/验收/分工与写权限 | 无归档标记；验收与 validation.md 重复 |
| `hub/README.md` | 67 | hub 说明 | 启动/自测/结构 | 契约事实外溢（"契约以 api.md 为准 + notes.md 扩展"） |
| `hub/notes.md` | 98 | 契约说明与实现备注 | 6 个契约缺口 + 6 个契约问题 + 实现取舍 | **事实上是契约 v0.1.1，但没进契约** |
| `hub/bus-boundary.md` | 21 | 消息总线放哪层 | 一个完整决策 | 无编号/无状态/无日期，全仓零引用（orphan ADR） |
| `web/README.md` | 180 | 前端说明 | 运行方式 + §"契约缺口与扩展端点" | 第三份契约事实副本 |
| `spike/*/README.md` + `spike/canvas/PROTOCOL.md` | 301 | 复跑说明/协议 | 证据伴随文档 | 与 docs/ 证据文档关系未声明 |

总计 3433 行 Markdown；其中证据类 5 份 2057 行（占 docs/ 的 74%）。

### 4.2 七个具体问题（附证据）

**P1｜契约事实裂成三份，已经开始各写各的。**
- `docs/api.md` 是声称的唯一契约（`hub/README.md` L6、`web/README.md` L6 都这么写），但它只有 60 行。
- 真实语义在 `hub/notes.md`：契约里已列端点全实现，但另补了 **6 项契约缺口**（创建/查询批准、PATCH 需求、PATCH agent、房间列表、`approval` SSE 事件、`say` 的投递语义未定义）+ **6 个契约本身的小问题**（`hello` 的 data 形状、SSE data 是否包一层、写操作状态码、关闭会议副作用、id 示例矛盾、详情对象字段名）。
- 第三份在 `web/README.md` §"契约缺口与扩展端点"：前端已经按 `hub/notes.md` 的扩展端点取数（L90-L91），并对"结束会议的 knowledgeItems 从哪来"等契约空白做了自己的取舍（L166-L174）。
- 后果：hub、web、mock 三方都自称"严格按契约实现"，实际契约版本不同。这是唯一会直接产生 bug 的文档问题。

**P2｜TD 与契约互不引用，房间模型已经对不上。**
- `docs/td-runtime.md` L4 的"依据"列了 5 份文档，**没有 api.md**；全仓库 `grep td-runtime` 的入链为 0。
- `api.md` 的 `Room` 只有 `participants: [{name, role}]`；而 `design.md §13` 与 `td-runtime.md §1` 都以 **thread / followers / cursor / consumer** 为核心模型。
- 后果：谁按 TD 实现房间，谁就破坏契约；谁按契约实现，谁就实现不出设计里的线程模型。另外 `td-runtime.md §1.2` 贴了约 40 行 TS 接口定义，按 Google DD 的标准属于"该链到契约、不该贴进方案"的内容。

**P3｜三个已成型决策没有 ADR 容器。**
- 消息总线边界（日志/水位归 hub，传输/唤醒归 runtime）：`hub/bus-boundary.md` 是标准 ADR 形状（结论 + 耦合点 + 失败模式 + 换运行时），但藏在 `hub/`、21 行、无编号无状态、**全仓无任何文档引用它**。
- 投递默认策略（v0.1 默认 queue、interrupt 显式、steer 不做）：写成 `runtime-delivery.md §C.1`，埋在 450 行证据文档中段。
- DSH 通道选型（ACP vs 网关）：`runtime-gateway.md §7` 给了对比表和"不建议把网关当唯一通道"的建议，但没有生效状态；`td-runtime.md §2.2` 的能力表仍只写 "DSH steer ❌ ACP 无方法"，未提网关这条已实测路径。
- 后果：评审时无法回答"这条定了没有、谁定的、什么时候过期"。

**P4｜`design.md` 越界，PRD 里塞了 TD/ADR 内容。**
- §16「运行时编排」：六个原语、ACP 形状、要抹平的差异、房间在这一层之上——与 `td-runtime.md §3/§4` 重复。
- §17「部署」：SQLite、内容寻址 blob、append-only 事件日志、可重放——是技术决策。
- §13「房间与线程」与 §13.1「会议的房间（原有约定）」两节都描述房间规则，编号重叠、读者要自己合并。
- 后果：336 行 PRD 里约 40 行是技术内容（§16 运行时编排 29 行 + §17 部署 7 行）；产品评审被迫评技术方案，技术评审又不知道 PRD 的哪句已过时（`web/README.md` L169 就在用 `design.md §6` 裁决"有没有散会按钮"这种实现细节）。

**P5｜证据文档没有统一封装，且没人校对。**
- 5 份证据 2057 行，各有"结论速览"，但没有索引、没有状态、没有失效规则。
- `runtime-gateway.md` L19 写"详见 §8 的取舍与建议"，而 §8 实际是"环境与沙箱说明"（L351）——文档内部的交叉引用已经失效，说明证据文档不在 review 范围内。

**P6｜唯一的验证状态表信息不足且滞后。**
- `validation.md` 39 行、6 项，只有状态没有证据链接/日期；"已有的结论"停在 runtime-delivery 之前，未收录 11-22 gateway 的 steer/多会话结论。
- L36 "投递语义只有排队和打断" 在 ACP 语境成立，但 `runtime-gateway.md` 已证明网关支持 steer——**同一句话在不同通道下真假不同**，矩阵没有"环境/通道"列就会误判。
- 后果：评审时无法判断"通过"是哪个版本、哪条通道上通过的。

**P7｜切片计划没有生命周期。**
- `plan-v0.1.md` 48 行，范围/验收/分工写得好，但没有"进行中/已完成/已归档"标记，验收 5 条与 `validation.md` 重叠，和现行文档的关系（还准不准）不明。

---

## 5. 建议的文档体系

### 5.1 目标目录

```
docs/
  README.md                    # 索引：每份文档回答什么、读者、状态、最后更新、下一步
  product/
    design.md                  # 需求（PRD），只留产品语义
  design/
    td-runtime.md              # TD，一个子系统一份，一个 owner
    td-hub.md / td-web.md      # 后续按子系统拆
    architecture.md            # 一页系统概览（借 arc42 §1/3/5/9/11，不写 12 章）
  contracts/
    api.md                     # 契约唯一事实源（领域模型 + REST + SSE + 语义 + changelog）
    canvas.md                  # 画布协议（吸收 validation-canvas.md 的 v1.1 草案 + spike/canvas/PROTOCOL.md）
  decisions/
    0001-bus-boundary.md       # 由 hub/bus-boundary.md 升级
    0002-dsh-channel.md        # 由 runtime-gateway.md §7 + runtime-delivery.md §C 提炼（proposed）
    0003-delivery-default.md   # 由 runtime-delivery.md §C.1 提炼（proposed，评审确认后 accepted）
  evidence/
    spike-runtime.md           # 原 runtime-spike.md
    spike-delivery.md          # 原 runtime-delivery.md（删掉 §C 决策段，改为链 ADR-0003）
    spike-gateway.md           # 原 runtime-gateway.md（删掉 §7 建议段，改为链 ADR-0002）
    e2e-nested.md              # 原 validation-nested.md
    e2e-canvas.md              # 原 validation-canvas.md（协议部分移 contracts/canvas.md）
  validation.md                # 验证矩阵（唯一状态表）
  plans/
    v0.1.md                    # 原 plan-v0.1.md，完成后标 archived
```

迁移期可先保持扁平文件名 + 前缀（`req-` / `td-` / `adr-` / `spike-` / `contract-` / `plan-`），但目录更利于"评审时该看哪份"。

### 5.2 五类 + 三类辅助文档的固定骨架、写者读者与时机

| 类型 | 固定骨架（章节顺序） | 写者 | 读者 | 何时写 | 何时更新 | 预算 |
|---|---|---|---|---|---|---|
| 需求 PRD | 一句话 → 出发点 → 角色 → 对象与关系 → 关键流程 → 边界规则 → 明确不做 → 未定 → 验收口径 → 变更记录 | 产品/lead | 全体实现者、评审 | 需求收敛时 | 只随产品决策更新；技术内容一律不出现在这里 | 不限，但不含实现 |
| 方案 TD | §6 模板 | 子系统 owner | 实现者、评审 | 动工前，证据到位后 | 未上线随实现更新；上线冻结；大改重开 | ≤250 行 |
| 决策 ADR | §7 模板 | 决策 owner | 未来维护者、agent | 决策当场 | 永不修改；推翻=新 ADR + superseded | ≤1 页 / ≤10 行 |
| 证据 spike | 元信息（日期/环境/范围/产出/未改动）→ 结论速览表 → 复跑命令 → 关键原始证据 → 限制与未验证 → 与文档体系的关系（登记到 validation.md、决策去 ADR） | 跑验证的人 | TD 作者、评审 | 验证时 | 跑完冻结；失效标 superseded | 不限，但结论必须能一条条链到证据 |
| 验证矩阵 | 规则（只放技术验证）→ 矩阵表（# / 验证项 / 要回答的问题 / 状态 / 证据 / 最后复跑）→ 顺序与依赖 → 每项方法 → 当前结论摘要（带日期和来源） | lead | 全体 | 持续 | 每次验证后更新；结论文档更新时同步 | 一页内最佳 |
| 契约 | 元信息（版本/状态/实现者/生效日期）→ 领域对象（字段/可空/单位/枚举/id 规则）→ 端点表（方法/路径/入参/出参/错误码）→ 实时流（事件类型/data 形状/快照/心跳/重连）→ 语义（顺序/幂等/状态机/并发/未知字段/关闭副作用）→ 扩展与缺口 → 兼容规则与 changelog | 平台 owner + 契约评审 | hub/web/runtime/mock 实现者 | 动工前 | 版本化；破坏性变更走 ADR | 越短越好，用表格 |
| 计划 plan | 目标（要证明的假设）→ 范围（做/不做）→ 验收（可勾选）→ 分工与写权限 → 依赖 → 状态（进行中/完成/归档） | lead | 团队 + agent | 切片开始前 | 完成后只改状态 | 一页 |
| 索引 README | 文档表（文档/回答问题/读者/状态/最后更新/下一步）→ 评审路线 → 文档规则（预算/命名/状态机） | lead | 所有人/agent | 随时 | 每次文档变更同步 | 一页 |

**关键规则：**
- 每份文档头部必须有：`状态 / 最后更新 / 作者或 owner / 依据（链接）/ 读者`。没有元信息的文档不算可评审文档。
- 状态机：需求 `draft→in-review→accepted→v1.x`；TD `draft→in-review→accepted→implemented→frozen`；ADR `proposed→accepted→superseded`；证据 `done→superseded`。
- TD 里每条结论要么给链接（需求章节 / ADR 号 / 证据文件+行号），要么明写"未验证"；禁止把"未验证"写成结论。
- 风险表每行必须有"状态 + 验证方式 + 证据"，否则评审不通过。
- 代码/schema/原始日志超过 20 行一律移出 TD，改贴链接。

### 5.3 评审时该看哪份（索引的核心价值）

| 要评审什么 | 只看 | 前置 |
|---|---|---|
| 产品方向/范围 | `docs/product/design.md` | 无 |
| 技术方案是否成立 | `docs/design/td-*.md` | PRD accepted；风险表里的未验证项有结论 |
| 某个决策是否合理 | `docs/decisions/NNNN-*.md` | 对应 TD/证据链接可点开 |
| 结论有没有证据 | `docs/validation.md` + `docs/evidence/*` | 矩阵每行有证据链接 |
| 两端能不能对上 | `docs/contracts/*.md` | 契约 changelog 与实现一致 |

### 5.4 迁移顺序（最小改动，按正确性风险排序）

1. **建索引 + 补元信息**（约 30 分钟）：新建 `docs/README.md`，给 15 份主文档各加 5 行头部（状态/最后更新/owner/依据/读者）。不搬文件。
2. **合并契约（最该先做）**（约半天）：`docs/api.md` v0.2 = 原 api.md + `hub/notes.md` 的 6 项契约缺口 + `web/README.md` 的契约缺口段 + `hello`/SSE data/状态码/关闭副作用语义；`hub/notes.md` 改为"已吸收，留链接"；`web/README.md` 的契约段改为链接。验收：hub 已实现的所有端点（含扩展）、web 实际调用的端点、mock 实现的端点三者都能在契约里找到。
3. **拆 design.md**（约 1 小时）：§16 运行时编排——与 td-runtime 去重后只留一句"见 TD"；§17 部署——进 TD 或 ADR；§13/§13.1 合并成一节；PRD 补"验收口径"。验收：PRD 里不再出现接口、部署、数据库选型。
4. **补 3 个 ADR**（各 20 分钟）：0001 由 `hub/bus-boundary.md` 升级（加编号/状态/日期/关联）；0002 DSH 通道选型（proposed，因为产品还没拍）；0003 投递默认策略（accepted，从 runtime-delivery §C.1 提炼）。
5. **证据归位 + 矩阵化**（约 1 小时）：5 份证据移到 `docs/evidence/` 并加统一头部；§C/§7 的决策段改成 ADR 链接；`validation.md` 改为矩阵（加证据列、日期列、通道列）。
6. **写规则 + 上检查**（约半天）：在 `AGENTS.md`（或新建）写 §5.2 硬规则；加 `scripts/check-docs.sh`：检查每份文档有元信息、TD 行数 ≤250、TD 必备章节齐全、链接目标存在、ADR ≤10 行、validation 每行有证据链接。可挂到 `hub/scripts/smoke.sh` 同级的 CI/pre-commit。

### 5.5 给你们团队的 AGENTS.md 草稿（文档部分）

```markdown
## 文档规则（写文档/评审前必读）
- 文档类型只有五类：需求 docs/product/、方案 docs/design/、决策 docs/decisions/、证据 docs/evidence/、契约 docs/contracts/。一类只答一类问题。
- 写 TD 用 TD 模板（迁移后放 docs/design/_template-td.md）；写 ADR 用 ADR 模板（迁移后放 docs/decisions/_template-adr.md）。
- TD ≤250 行；不贴 >20 行代码/schema/日志，贴链接。
- 每条结论必须有出处（需求章节 / ADR 号 / 证据文件+行号），没有就写"未验证"。
- 决策只写 ADR（≤10 行，不可改，推翻=新 ADR 标 superseded）；不要在 TD 或证据里"顺便定一下"。
- 契约变更必须更新 changelog，并同时改 hub、web/mock 两侧的契约测试。
- 评审 TD 时先看三件事：结论是否可被反驳、风险表是否每行有状态+证据、非目标是否写了。
```

---

## 6. TD 模板（可直接复制，≤1.5 页）

```markdown
# TD：<子系统> — <一句话方案目标>
- 状态：draft / in-review / accepted / implemented ｜ 最后更新：YYYY-MM-DD
- 作者：<name> ｜ 评审：<name>
- 依据：需求 <docs/product/design.md#章节> ｜ 证据 <docs/evidence/xxx.md> ｜ 已定决策 <ADR-000x>
- 范围：<本 TD 覆盖的模块/接口> ｜ 不含：<明确排除>

## 0. 结论（先读这个，5–8 条）
1. <一句可被反驳的断言>
2. <…>
（每条后面标 `[证据]` / `[ADR-000x]` / `[未验证]`，不写没有出处的结论）

## 1. 问题与约束
- 要解决的问题：<3 句；链到需求章节，不复述需求>
- 硬约束：<单机 / 只用标准库 / 中文 / 无构建 / 默认只监听 127.0.0.1 …>
- 非目标：<可能合理但明确不做，3–5 条>

## 2. 方案概览
<1 段话 + 1 张图（Mermaid，或 docs/diagrams/xxx.svg 的链接）；不贴大段代码>

## 3. 模型与不变量
- 对象与关系：<只列名字和关系；完整字段/类型放 docs/contracts/>
- 不变量：1) <…> 2) <…>（评审主要看这一节）

## 4. 接口与契约
| 动作 | 契约位置 | 本文新增的语义 | 失败 / 降级 |
|---|---|---|---|
| <…> | <docs/contracts/api.md#…> | <契约没写的部分> | <报错还是降级，留什么标记> |

## 5. 关键流程
### 5.1 正常路径
1. <…> 2. <…>（编号步骤或时序图）
### 5.2 失败路径
- 会话崩溃 / 回合超时 / 重复投递 / 能力不支持：<逐条给明确行为>

## 6. 备选方案与取舍
| 方案 | 为什么没选 | 代价 |
|---|---|---|
（至少 2 个，含"什么都不做"）

## 7. 影响面
- 代码：<模块> ｜ 数据与迁移：<…> ｜ 兼容：<…> ｜ 发布与回滚：<怎么上线、怎么回滚、数据能否退>
- 可观测性：<日志/状态/错误怎么看见> ｜ 安全与权限：<越界与批准怎么映射>
- 对 agent 的约束：<暴露哪些工具 / 说明书改什么 / 哪些原生能力要关掉>

## 8. 风险与未验证
| # | 风险 / 未知 | 影响 | 状态 | 验证方式 | 证据 |
|---|---|---|---|---|---|
| R1 | <…> | <…> | 已验证 / 未验证 / 阻塞 | <怎么验> | <链接> |

## 9. 验证计划
| 验证项 | 登记到 validation.md # | 怎么验 | 通过标准 |
|---|---|---|---|
（新增验证项必须同步登记到 docs/validation.md）

## 10. 未决问题
- [阻塞] <问题> → 负责人 / 最晚决策点
- [记录] <问题> → 默认决策

## 变更记录
- v1 YYYY-MM-DD：初稿
```

---

## 7. ADR 模板（≤10 行）

```markdown
# ADR-0007：<决策，一句话名词短语>
- 日期：YYYY-MM-DD ｜ 状态：proposed / accepted / superseded by ADR-00xx
- 背景：<2–3 句：什么力量/约束使得现在必须定>
- 选项：A <…>；B <…>；C <不做 / 维持现状>
- 决定：选 <X>，因为 <一句话理由>。
- 后果：好 <…>；坏 <…>；中性 <…>
- 关联：TD <章节> ｜ 证据 <file> ｜ 替代 / 被替代 <ADR-00xx>
```

---

## 8. 来源清单

外部：
- Google Design Doc：[Design Docs at Google](https://www.industrialempathy.com/posts/design-docs-at-google/) ｜ [Design docs – A design doc](https://www.industrialempathy.com/posts/design-doc-a-design-doc/)
- Rust RFC：[0000-template.md](https://github.com/rust-lang/rfcs/blob/main/0000-template.md) ｜ [rustc-dev-guide: Implementing new language features（FCP）](https://rustc-dev-guide.rust-lang.org/implementing_new_features.html)
- Python PEP：[PEP 1](https://peps.python.org/pep-0001/)
- IETF：[RFC 7322 – RFC Style Guide](https://www.rfc-editor.org/rfc/rfc7322.html)
- ADR：[Documenting Architecture Decisions（Nygard）](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions) ｜ [MADR](https://adr.github.io/madr/)
- arc42：[Template Overview](https://arc42.org/overview/) ｜ [docs.arc42.org](https://docs.arc42.org/)
- Tech Spec 样例：[Atlassian TDD Template](https://arkcase.atlassian.net/wiki/spaces/AD/pages/1822752769/Technical+Design+Document+-+Template) ｜ [Notion templateTechSpec](https://www.notion.so/catalinacannabis/templateTechSpec-4cb369a298f24f84a4b2d8d8531e0ad6) ｜ [Folijet Technical Documentation Template](https://folio-org.atlassian.net/wiki/spaces/FOLIJET/pages/1400799/Folijet+-+Technical+Documentation+Template)
- Amazon PR/FAQ：[Working Backwards 书摘（aboutamazon）](https://www.aboutamazon.com/news/workplace/an-insider-look-at-amazons-culture-and-processes)
- Spec-driven：[GitHub Spec Kit 文档](https://github.github.io/spec-kit/) ｜ [Spec-driven development 发布博客](https://github.blog/ai-and-ml/generative-ai/spec-driven-development-with-ai-get-started-with-a-new-open-source-toolkit/) ｜ [Spec Kit 的 constitution（Microsoft Learn）](https://learn.microsoft.com/zh-cn/training/modules/spec-driven-development-github-spec-kit-greenfield-intro/8-examine-github-spec-kit-commands-results) ｜ [Kiro Specs](https://kiro.dev/docs/specs/) ｜ [Kiro Plan mode](https://kiro.dev/docs/specs/plan/)
- Agent 指令文件：[AGENTS.md](https://agents.md/) ｜ [Claude Code: How Claude remembers your project](https://code.claude.com/docs/en/memory) ｜ [Claude Code: Best practices](https://code.claude.com/docs/en/best-practices)

内部（本调研引用的现状证据）：
- `docs/design.md` §13/§13.1/§16/§17；`docs/td-runtime.md` L4、§2.2、§6；`docs/api.md` 全文；`docs/validation.md` L36
- `hub/notes.md`（6 缺口 + 6 问题）；`hub/bus-boundary.md`（orphan ADR）；`web/README.md` L86–L91、L166–L174
- `docs/runtime-delivery.md` §C；`docs/runtime-gateway.md` L19、§7、§8（引用错位）
