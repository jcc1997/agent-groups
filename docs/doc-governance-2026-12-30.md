# 全文档空间盘点清单（2026-12-30 · #84 T1）

2026-12-30 · issue #84（`iss_20261230T092425_3381e902`）T1 · 只读盘点，本文件是唯一新增产物 · 基线 `main` @ `1e1fae64`。

本页盘点**当前**全文档空间（仓库 `docs/**`、根文档、`.agents/skills/**`、Hub 项目知识库），逐项给：路径 / 读者 / 状态（现行 / 过时 / 重复 / 冲突 / 废弃）/ 处置（更新 / 合并 / 迁移 / 标废弃 / 归档 / 删除 / 保持）/ 理由，最后单列关键发现与风险。

**不重复 #18 / #76 已处置的成果**：#18 已完成「迁 Hub + 仓库指针/索引 + 文档分工与信息架构 + 链接测试」（`docs/information-architecture.md`、`docs/doc-inventory.md`、`docs/README.md`、`docs/project/*` 指针页、`docs/project/playbook.md`、`docs/project/{static-reviews,trials}/README.md` 等，均已验收）。#76 角色手册在分支 `issue/76-role-handbook`（未合入 `main`），合入后新增 `docs/project/agent-as-user/role-handbook.md`，不在本页 20 个 `docs/**` 计数内。

## 1. 覆盖与计数（100%）

| 空间 | 盘点口径 | 数量 | 明细 |
|---|---|---:|---|
| 仓库 `docs/**` | `find docs -name '*.md'` | **20** | 根 9 + `docs/engineering/**` 4 + `docs/project/**` 7 |
| 根文档 | 仓库根 `*.md` | **4** | `README.md` / `AGENTS.md` / `SECURITY.md` / `FOUNDERS-LETTER.md`（指针） |
| 项目 skill 索引 | `.agents/skills/**` 文件 | **10** | 8 个 `SKILL.md` + 2 个 `references/*.md` |
| Hub 项目知识库 | `knowledge_list`（root=project） | **58**（57 md + 1 jsonl） | 根 5 + `project/**` 22 + `operations/**` 17 + `agent-as-user/**` 14 |
| **合计** | | **92** | 20 + 4 + 10 + 58 |

> 口径说明：brief 里「`docs/**` 33 个 md」是 #18 之前的口径；#18 已把 13 篇正文迁入 Hub 并留指针/索引，`main` 现状为 **20** 个 md。本页以实测 `find`/`knowledge_list` 为准。

## 2. 仓库 `docs/**`（20 项）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `docs/README.md` | 开发 / Agent | 现行 | 保持（#84 后续更新入口） | #18 重写；仓库文档入口，已链 IA / doc-inventory / 8 个 project skill |
| `docs/architecture.md` | 开发、Agent | 现行（局部待 #71 同步） | 保持；#71 合并后随分支同步 issue 状态段 | as-built 架构（65KB / 124 行）；当前写「issue 四态」，与 #71 分支的新生命周期一致（main 代码仍是四态，待 #71 合并） |
| `docs/collaboration.md` | 开发、Agent | 现行（局部待 #71 同步） | 保持；#71 合并后同步 issue 状态与 tool enum | prompt-v10 分层 / 角色 / §4 Skills 9 内置与默认 / 权限矩阵（47KB） |
| `docs/concepts.md` | 产品、开发 | 指针页（#18） | 保持 | 正文在 Hub `concepts.md`；仓库不再留正文 |
| `docs/doc-inventory.md` | 维护者 | **历史**（#18 T1 盘点快照，2026-12-29） | 标历史 / 保持只读（建议顶部加一句「已被 `docs/doc-governance-2026-12-30.md` 承接，不再更新」） | 内容是 2026-12-29 的基线与当时 33 项对账；其中 8 条漂移已由 #18 处置，继续当「现行盘点」看会误导 |
| `docs/engineering/ci.md` | 开发、Agent | 现行（**术语过时**） | 更新（替换 batch 相关旧术语），其余保持 | 验证入口权威页（460 行 / 101KB）；仍用「batch gate / batch gate owner / 与 Batch001 对比 / Batch 摘要（T67d）/ `layer=batch`」等旧批次模型术语，与 Hub `operations/releases/README.md` 的 Release Train 模型冲突（见 G2） |
| `docs/engineering/frontend-test-strategy.md` | 前端、开发 | 现行 | 保持 | #68 T3 前端测试分层与去重决定（2026-12-30），新文档 |
| `docs/engineering/release.md` | 开发、运营 | 现行 | 已更新（#84 T2/T4）：保留「发布火车 / 发布检查表 / 回退 / 事故」；部署记录改为指向 Hub `operations/releases/changelog.md`（版本历史/变更）+ `incoming.md`（待发布） | 已含「发布火车（main 不等发布）」；逐版本记录不在仓库；Hub 侧现行文件为 `operations/releases/{README,changelog,incoming}.md`（见 G1） |
| `docs/engineering/runbook.md` | 运营、开发 | 现行 | 保持 | 安装 / 升级 / 备份恢复 / 凭据 / 卸载（432 行 / 47KB） |
| `docs/glossary.md` | 开发、Agent、产品 | 现行 | 保持（#71 合并后按需补新状态术语） | 术语权威（100 行）；`issue`/`task`/`Frame`/`Rollup`/`Proposal`/`Final Rollup` 等 |
| `docs/history.md` | 开发 | 现行 | 保持 | 已移出工作树文档索引（git 已归档） |
| `docs/information-architecture.md` | 维护者、Agent | 现行 | 保持（§3 迁移表可标「已执行」，不删） | 仓库/Hub 分工权威规则、唯一权威位置表、§5.3 漂移检查（28KB / 191 行） |
| `docs/project/agent-as-user.md` | 产品、开发 | 指针页（#18） | 保持 | 正文 Hub `project/agent-as-user.md` |
| `docs/project/playbook.md` | 全角色 | 指针页（#18） | 保持 | **Hub 项目 Playbook** 唯一权威源；仓库只留指针 |
| `docs/project/prd.md` | 产品、开发 | 指针页（#18） | 保持 | 正文 Hub `project/prd.md`（187KB） |
| `docs/project/static-reviews/README.md` | 开发 | 索引页（#18） | 保持 | 10 篇静态 review 正文在 Hub `project/static-reviews/` |
| `docs/project/strategy.md` | 产品、CoS | 指针页（#18） | 保持 | 正文 Hub `project/strategy.md` |
| `docs/project/trials/README.md` | 开发 | 索引页（#18） | 保持 | 7 篇试跑正文在 Hub `project/trials/`；脱敏证据 14 JSON 留仓库 `docs/project/trials/evidence/` |
| `docs/runtime-integration-standard.md` | 开发 | 现行 | 保持 | Runtime 接入标准（2026-12-17 boss 确认） |
| `docs/runtime.md` | 开发 | 现行 | 保持 | 各 runtime 现状（58KB / 237 行） |

## 3. 根文档（4 项）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `README.md` | 用户、开发 | 现行 | 保持 | 产品入口；链 `docs/project/prd.md`（指针，OK）与 `docs/README.md` |
| `AGENTS.md` | 开发、Agent | 现行 | 保持 | 仓库双身份、开工顺序、代码约束（8KB） |
| `SECURITY.md` | 开发、运营 | 现行 | 保持 | 安全边界 / 部署运行用户决策 / 报告方式（12KB） |
| `FOUNDERS-LETTER.md` | 产品 | 指针页（#18） | 保持 | 正文 Hub `founders-letter.md` |

## 4. `.agents/skills/**`（10 文件 / 8 skill）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `.agents/skills/bootstrap/SKILL.md` | Leader | 现行 | 保持 | 接手仓库；链 `docs/project/strategy.md` 等指针（OK） |
| `.agents/skills/bootstrap/references/environment.md` | Leader | 现行 | 保持 | 仓库环境准备；与 Hub `environment.md` 的分工见 IA §2（工具链细节以 `docs/engineering/ci.md` 为准） |
| `.agents/skills/ship-change/SKILL.md` | Leader | 现行 | 保持 | 一个 issue 从 Frame 到合并 |
| `.agents/skills/feature-acceptance/SKILL.md` | Leader、CoS | 现行 | 保持 | 正式验收流程 |
| `.agents/skills/feature-acceptance/references/submit.md` | Leader | 现行 | 保持 | 提交验收的细则 |
| `.agents/skills/ui/SKILL.md` | 开发 | 现行 | 保持 | 项目 UI 约定 |
| `.agents/skills/clarify-before-acting/SKILL.md` | 任意 Agent | 现行 | 保持 | 短 skill（570B） |
| `.agents/skills/decision-first/SKILL.md` | 任意 Agent | 现行 | 保持 | 短 skill（267B） |
| `.agents/skills/in-your-own-word/SKILL.md` | 任意 Agent | 现行 | 保持 | 短 skill（314B） |
| `.agents/skills/layout-explains-itself/SKILL.md` | 任意 Agent | 现行 | 保持 | 短 skill（344B） |

> 8 个 skill 目录与 `docs/README.md`「项目 skill（`.agents/skills/`，共 8 个）」清单一致（由 `internal/domain/agents/docs_ia_test.go` 的 README skill 清单检查保证）。

## 5. Hub 项目知识库（58 项 = 57 md + 1 jsonl）

### 5.1 根（5 项）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `README.md` | 全角色 | 现行（**索引不全**） | 更新：补 `operations/**`（17）与 `agent-as-user/**`（14）全量索引 + Release Train 入口 + 按角色/场景起步路径；并立「新增文档同步 README」约定 | 现在是 58 文件里只显式引用约 20 个：`operations/` 0 引用、`agent-as-user/` 只提 2 个旧文件（见 G6） |
| `environment.md` | Niuma、Leader | 现行 | 保持 | 《环境与工作区》运行约定（工具链细节链仓库 `docs/engineering/ci.md`） |
| `concepts.md` | 产品、开发 | 现行 | 保持 | #18 自仓库迁入正文 |
| `founders-letter.md` | 产品 | 现行 | 保持 | #18 自仓库迁入正文 |
| `project.board.jsonl` | CoS、Leader | 现行 | 保持 | 项目白板（入口 / 索引） |

### 5.2 `project/**`（22 项 · #18 迁移的权威正文，已验收）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `project/prd.md` | 产品、开发 | 现行 | 保持 | restart 设计（187KB，仓库 `docs/project/prd.md` 指向本页） |
| `project/strategy.md` | 产品、CoS | 现行 | 保持 | 当前目标 |
| `project/agent-as-user.md` | 产品、开发 | 现行 | 保持 | 产品共识 |
| `project/static-reviews/README.md` | 开发 | 现行 | 保持 | 静态 review 索引 |
| `project/static-reviews/2026-12-27-agent-surface.md` | 开发 | 历史记录 | 保持（归档） | Agent 用户静态 review（已处置） |
| `project/static-reviews/2026-12-27-global-review.md` | 开发 | 历史记录 | 保持（归档） | 全局 review 大报告（114 条） |
| `project/static-reviews/2026-12-27-global-sections/{01-product,02-ui,03-code-backend,04-runtime-node,05-perf-security-reliability,06-agent-user,07-engineering}.md` | 开发 | 历史记录（7 篇） | 保持（归档） | 分层原始报告 |
| `project/static-reviews/2026-12-28-architecture.md` | 开发 | 历史记录 | 保持（归档） | 架构静态 review |
| `project/trials/README.md` | 开发 | 现行 | 保持 | 试跑约定与索引 |
| `project/trials/2026-12-27-{t1,t2,t3}.md` | 开发 | 历史记录（3 篇） | 保持（归档） | 首轮真实试跑 |
| `project/trials/2026-12-28-{t1-t2-rerun,t3-rerun,t4,t5}.md` | 开发 | 历史记录（4 篇） | 保持（归档） | 候选版本试跑/检查记录 |

> 试跑证据 JSON（14 个）不在知识库（`kb_write` 只收 md），保留在仓库 `docs/project/trials/evidence/**`。

### 5.3 `operations/**`（17 项）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `operations/releases/README.md` | CoS、Leader、开发 | 现行 | 保持 | **发布管理（Release Train）权威说明**：main 不停 / 候选→tag→自动发布 / 授权 / 文档结构 / 维护者 |
| `operations/releases/changelog.md` | CoS、产品、开发 | 现行 | 保持 | 按版本倒序的 changelog：已发布版本的日期、tag、run 链接与主要变更（incoming 见 `incoming.md`） |
| `operations/releases/released.md` | — | **已删除**（2026-12-31，Boss） | 不再保留 | 版本历史/详情看 `changelog.md`；`docs/engineering/release.md` 已改指 changelog |
| `operations/releases/incoming.md` | CoS、开发 | 现行 | 保持 | 已合入 main、尚未发布的变更（发布后并入 `changelog.md` 并重置本页） |
| `operations/releases/v0.2.0-alpha.5.md` | — | **已删除**（2026-12-31，Boss） | 不再保留 | 版本记录看 `changelog.md`；完整验证/部署/产物证据在 GitHub Actions run 与 artifact |
| `operations/delivery-batches.md` | 维护者 | **废弃**（已标 banner） | 保持为历史指针 | 2026-12-30 起废弃，指向 `operations/releases/*`；历史 batch 仅作档案 |
| `operations/deliveries/batch-001.md` | 历史读者 | **废弃** | 保持（历史档案；建议在文件首行/README 汇总处标「历史，不再更新」） | 旧 Batch 交付验收文档（2026-12-29） |
| `operations/deliveries/batch-002.md` | 历史读者 | **废弃** | 同上 | 同上 |
| `operations/deliveries/batch-003.md` | 历史读者 | **废弃** | 同上 | 同上 |
| `operations/deliveries/batch-004.md` | 历史读者 | **废弃** | 同上 | 同上 |
| `operations/deliveries/batch-005.md` | 历史读者 | **废弃** | 同上 | 同上 |
| `operations/deliveries/acceptance-template.md` | 历史读者 | **废弃**（仍写「每次交付复制到 batch-NNN.md」） | **标废弃 / 归档**（它只用于 Batch 模型，没有随 `delivery-batches.md` 标） | 见 G4 |
| `operations/model-runtime-matrix.md` | CoS、Leader | 现行（**冲突**） | 更新：去掉「共用 skill `model-runtime-fallback`」引用（仓库无此 skill） | 见 G3 |
| `operations/packages/whiteboard-experience-frame-2026-12-29.md` | 相关 Leader | 现行（包 Frame） | 保持（包完成后归档） | 白板体验包 Frame |
| `operations/packages/whiteboard-experience-plan-2026-12-30.md` | 相关 Leader | 现行（进行中计划） | 保持（包完成后归档） | 白板包/#26/#53 收口与合并顺序 |
| `operations/proposals/efficient-collaboration-issue-throughput.md` | CoS、Leader | 现行（讨论稿 v0.3） | 保持（评审后归档） | 高效协作/吞吐 issue 讨论稿（314 行） |
| `operations/proposals/test-gate-redesign.md` | CoS、Leader | 现行（草案 v0.1，待评审） | 保持（评审后归档） | 测试门禁重构方案草案（175 行） |

### 5.4 `agent-as-user/**`（14 项）

| 路径 | 读者 | 状态 | 处置 | 理由 |
|---|---|---|---|---|
| `agent-as-user/role-handbook.md` | 开发、Agent | **重复/被取代** | 更新为指向仓库权威版（`docs/project/agent-as-user/role-handbook.md`，见 #76）；不再维护第二份正文 | 角色手册权威在仓库（#76 已定）；Hub 初稿含仓库不存在的候选 skill |
| `agent-as-user/inspection-charter.md` | 巡检 Agent、CoS | 现行（v0.4） | 保持 | Agent 用户体验巡检章程/SOP |
| `agent-as-user/friction-backlog.md` | 巡检、CoS | 现行 | 保持 | 摩擦点 backlog |
| `agent-as-user/friction-review-2026-12-29.md` | 巡检、CoS | 历史记录 | 保持（归档） | 2026-12-29 摩擦 review |
| `agent-as-user/acceptance-feedback-alignment-2026-12-29.md` | 产品、CoS | 历史记录 | 保持（归档） | 验收反馈对齐 |
| `agent-as-user/observations-2026-12-29.md` | 产品、CoS | 历史记录 | 保持（归档） | 当日观察 |
| `agent-as-user/observations-2026-12-30.md` | 产品、CoS | 现行（当日） | 保持 | 当日观察 |
| `agent-as-user/issue-23-idle-leaders.md` | 相关 Track | 现行（专项记录） | 保持（结项后归档） | #23 idle leaders 研究记录 |
| `agent-as-user/inspection-round1-2026-12-30.md` … `round6-2026-12-30.md`（6 篇） | 巡检、CoS | 现行（每日巡检快照） | 保持；约定「一轮一份 + README 索引」，过期按日期归档 | 6 轮巡检报告，README 未列（见 G6/G10） |

## 6. Hub README 引用覆盖与按角色起步路径（#84 补入项 · Funny Roberto 第 4 轮）

盘点对象：Hub 知识库全部 58 个文件（57 md + 1 jsonl）。`README.md` 自身 1 个；其余 57 个里 **27 个被 README 引用**、**30 个没有被引用**。

| 分组 | 总数 | 被 README 引用 | 未引用 | 说明 |
|---|---:|---:|---:|---|
| 根（README 自身除外） | 4 | 4 | 0 | `environment.md`、`concepts.md`、`founders-letter.md`、`project.board.jsonl` 都列了 |
| `project/**` | 22 | 21 | **1** | 未引用：`project/static-reviews/README.md`（README 只写了目录 `project/static-reviews/`） |
| `operations/**` | 17 | **0** | **17** | 全未引用（含发布火车 `operations/releases/**`，2026-12-30 时 5 个；`released.md`、`v0.2.0-alpha.5.md` 已于 2026-12-31 删除，现为 `README`/`changelog`/`incoming` 3 个） |
| `agent-as-user/**` | 14 | **2** | **12** | 只提了 `observations-2026-12-29.md` 与 `issue-23-idle-leaders.md` |
| **合计** | **57** | **27** | **30** | 另 `README.md` 自身 1 个 |

**30 个未引用文件（逐项）**：

- `operations/`（17）：`operations/releases/{README,changelog,incoming}.md`（2026-12-31 起；`released.md` 与 `v0.2.0-alpha.5.md` 已删除）、`operations/delivery-batches.md`、`operations/deliveries/{batch-001,batch-002,batch-003,batch-004,batch-005,acceptance-template}.md`、`operations/model-runtime-matrix.md`、`operations/packages/{whiteboard-experience-frame-2026-12-29,whiteboard-experience-plan-2026-12-30}.md`、`operations/proposals/{efficient-collaboration-issue-throughput,test-gate-redesign}.md`
- `agent-as-user/`（12）：`role-handbook.md`、`inspection-charter.md`、`friction-backlog.md`、`friction-review-2026-12-29.md`、`acceptance-feedback-alignment-2026-12-29.md`、`observations-2026-12-30.md`、`inspection-round1-2026-12-30.md` … `inspection-round6-2026-12-30.md`（6 个）
- `project/`（1）：`project/static-reviews/README.md`

**引用但不完整（只写区间/缩写，建议 T3 列全名）**：`project/static-reviews/2026-12-27-global-sections/` 只写了 `01-product.md` … `07-engineering.md`（02–06 靠区间隐含）；`project/trials/2026-12-27-{t2,t3}.md`、`2026-12-28-{t3-rerun,t4,t5}.md` 只写了 `-t2.md` / `-t3-rerun.md` 这种缩写。

**建议的按角色/场景起步路径（T3 写进 README）**：

| 角色 / 场景 | 起步顺序 |
|---|---|
| **CoS** | `environment.md` → `project.board.jsonl` → `operations/releases/README.md`（发布火车）→ `operations/releases/incoming.md` → `agent-as-user/inspection-charter.md` |
| **Leader** | `environment.md` → 仓库 `docs/README.md` / `AGENTS.md` → `operations/releases/incoming.md` → `operations/model-runtime-matrix.md` → 角色手册（仓库权威版 `docs/project/agent-as-user/role-handbook.md`） |
| **Niuma** | `environment.md` → 仓库 `docs/README.md` →（task 的 Brief / `task_read`）→ 需要背景时 `docs/architecture.md` / `docs/collaboration.md` |
| **新开发者 / 前端 / 后端** | 仓库 `docs/README.md` → `docs/architecture.md` → `docs/collaboration.md` → `docs/engineering/ci.md` |
| **巡检 / Agent 用户体验** | `agent-as-user/inspection-charter.md` → `agent-as-user/friction-backlog.md` → `agent-as-user/inspection-round*-2026-12-30.md`、`agent-as-user/observations-*.md` |
| **发布 / 运维** | `operations/releases/{README,incoming,changelog}.md` ⊕ 仓库 `docs/engineering/{release,runbook,ci}.md` |

**T3 的 README 结构草案（Leader 用 `kb_write` 落，Niuma 无写权限）**：

1. 顶部一句「入口 / 分工规则见仓库 `docs/information-architecture.md`」+ 按角色的「起步路径」表（上表）。
2. `## 运行约定`：`environment.md`、`project.board.jsonl`。
3. `## 需求与设计`：`project/prd.md`、`project/strategy.md`、`project/agent-as-user.md`、`concepts.md`、`founders-letter.md`。
4. `## 发布管理（Release Train）`：`operations/releases/{README,changelog,incoming}.md`；注明 `operations/delivery-batches.md` 与 `operations/deliveries/batch-*` **已废弃、仅历史**。
5. `## 运行与排障`：`operations/model-runtime-matrix.md`。
6. `## 进行中 / 提案`：`operations/packages/*`、`operations/proposals/*`。
7. `## 记录`：`project/static-reviews/`（含 `README.md` + 各篇）、`project/trials/`、`agent-as-user/`（charter / backlog / rounds / observations / alignment / issue-23 / role-handbook 指针）。
8. `## 归档 / 历史`：`operations/deliveries/*`（已废弃）、`project/trials/evidence`（仓库）。
9. **维护约定**：新增 Hub 文档同步 README 索引；每轮巡检/发布后更新对应段。

## 7. 关键发现（过时 / 重复 / 冲突 / 废弃）

| # | 类别 | 位置 | 现状 | 建议处置 | 风险 / 依赖 |
|---|---|---|---|---|---|
| G1 | 冲突 / 重复 | 仓库 `docs/engineering/release.md`（部署记录 alpha.1/2/3）↔ Hub `operations/releases/*` | 两套发布记录 | **已处置（#84 T2 + T4）**：仓库只留流程/检查表/回退/事故，改为指向 Hub `operations/releases/changelog.md`（版本历史/变更）+ `incoming.md`（待发布）；Boss 已删 Hub 的 `released.md` 与 `<version>.md`，不再存在第二份索引 | 完整证据在 GitHub Actions run / artifact；改 `release.md` 前已确认无其它文档/测试引用 alpha 段 |
| G2 | 过时术语 | 仓库 `docs/engineering/ci.md`（`batch gate` / `batch gate owner` / `与 Batch001 对比` / `Batch 摘要（见 T67d）` / `layer=batch`） | Release Train 模型下已无 Batch 交付批次，但 ci.md 仍用该词 | 更新为 Release Train / 新 gate 术语（#67 / #51 heavy-gate）；逐处改 | 同一词在 ci.md 内十余处，需一次改全 |
| G3 | 冲突 | Hub `operations/model-runtime-matrix.md` 提到共用 skill `model-runtime-fallback` | 仓库 `internal/domain/agents/skills/` 只有 9 个内置，无该 skill | 改引用（删或标「待建」）；与 #76 角色手册的「仓库不存在」结论一致 | 该 skill 若后续补，同步角色手册 |
| G4 | 废弃未标注 | Hub `operations/deliveries/acceptance-template.md` | 仍写「每次交付复制到 `batch-NNN.md`」，但 Batch 模型已废弃 | 标废弃 / 归档（与 `delivery-batches.md` 的口径一致） | 先查有无引用 |
| G5 | 废弃已标注 | `operations/delivery-batches.md` + `operations/deliveries/batch-001..005.md` | `delivery-batches.md` 有 2026-12-30 废弃 banner；5 个 batch 文件自身无 banner | 保持历史档案；在 `delivery-batches.md` 里列出全部 5 个文件并写明「历史、不更新」即可 | 无 |
| G6 | 入口索引缺失 | Hub `README.md` | 57 个待引文件中 27 个被引用、**30 个未引用**（`operations/` 17/17、`agent-as-user/` 12/14、`project/static-reviews/README.md` 1） | 更新 README：按 §6 的按角色起步路径 + 分组索引 + Release Train 入口 + 「新增文档同步 README」约定 | Niuma 无 `kb_write`，T3 由 Leader 落（Niuma 出草案，见 §6） |
| G7 | 历史盘点重叠 | 仓库 `docs/doc-inventory.md`（#18 T1，2026-12-29） | 当时的 33 项基线 + 8 条漂移（现已处理） | 标「历史 / 已被本清单承接」，不再更新；`docs/README.md`、`docs/information-architecture.md` 的引用改成「历史」或保留只读 | 被 `docs/README.md`、IA 链接 |
| G8 | 待合并变更 | `docs/collaboration.md` §2 / `docs/architecture.md` issue 段的「四态」 | main 仍四态；`issue/71-issue-status-model` 已改新生命周期（未合入） | 等 #71 合并自动同步，不在 #84 重复改 | #71 |
| G9 | 潜在重复 | `docs/engineering/frontend-test-strategy.md`（#68 T3）与 `docs/engineering/ci.md` 前端段 | 两处都谈前端测试分层 | 保持 strategy 页为详述，ci.md 只留入口（核一次是否有重复） | 低 |
| G10 | 记录类增长 | `agent-as-user/inspection-round1..6-2026-12-30.md`、`observations-2026-12-29/30.md` | 每天新增；README 未列 | 保持按期记录；README 列入口 + 约定「一轮一份，过期归档到目录」 | 无 |
| G11 | 指针页现状 | 仓库 `docs/project/*`（5 指针 + 2 索引）与 `FOUNDERS-LETTER.md` | #18 产物，均现行 | 保持（不改正文） | 无 |
| G12 | 术语单源 | `docs/glossary.md`（仓库）↔ Hub | Hub 文档只引用仓库 glossary | 保持 | 无 |

## 8. 后续建议（#84 T2+）与维护者

- **发布管理**：权威 = Hub `operations/releases/**`（`README` / `incoming` / `changelog`），由 **CoS** 维护；仓库 `docs/engineering/release.md` 只留流程 / 检查表 / 回退 / 事故，并链到 Hub。
- **仓库 `docs/**`**：由**文档 Track** 维护，随代码同 PR 更新（见 `docs/information-architecture.md`）。
- **Hub 知识库 README**：由 CoS 维护；新增 Hub 文档时同步 README 索引（本 issue 补入项）。
- **检查**：仓库侧已有 #18 T5 的 `internal/domain/agents/docs_ia_test.go`（仓库相对链接 0 broken、README skill 清单 = `.agents/skills` 8 个）；Hub 侧靠 README 全量索引 + 定期 `knowledge_list` 对账（本清单即一次对账）。
