# 文档现状地图（#18 T1）

> **历史快照（2026-12-29 · #18 T1）**：已被 [全文档空间盘点清单（2026-12-30）](doc-governance-2026-12-30.md) 承接，**不再更新**；仅作 #18 当时的盘点记录。

2026-12-29 · issue #18（`iss_20261229T064045_331c8a48`）T1 · task `task_20261229T071942_14d3963d` · 盘点基线 `issue/18-docs-system-overhaul` @ `db5d4b25` · 只读盘点，本文件是唯一新增产物。

本页是《文档现状地图》：逐项列出仓库与 Hub 上全部文档的现状（读者 / 类型 / 状态）和明确处置建议，并单列「发现的漂移与问题」（带证据）。供 T2《文档分工与信息架构》和 T3 / T4 落地使用。

## 盘点范围与统计

| 范围 | 数量 | 说明 |
|---|---:|---|
| `docs/**/*.md` | 33 | 7,739 行 / 1,012,768 字节（`find docs -name '*.md' \| sort`） |
| 根目录文档 | 4 | `README.md`、`AGENTS.md`、`FOUNDERS-LETTER.md`、`SECURITY.md` |
| `.agents/skills/**/*.md` | 10 | 8 个 `SKILL.md` + 2 个 `references/` 文档 |
| 其它文档性文件 | 37 | 测试/脚本 README、模板、prompt/persona/skill 内容（见 §5） |
| 仓库 Markdown 合计 | 80 | 排除 `.git/`、`.dev/`、`node_modules/` |
| Hub 项目知识库 | 2 | `environment.md`、`project.board.jsonl`（projectId `proj_20261229T033520_b48461a7`） |
| Hub 项目 Playbook | 1 | `playbook_read` 读到 171 行 / 17,909 字节 |

**汇总口径**：共 80 个仓库 Markdown + 3 项 Hub 文档 = 83 项，全部在本页逐项列出（`docs/**` 33/33、根 4/4、skills 8/8 + references 2/2、其它 37/37、Hub 3/3）。

**词表**：
- 读者：**开发**（人类开发者）/ **Agent**（Leader、Niuma、CoS 等）/ **产品**（Boss 与产品用户）。
- 类型：**代码相关** / **需求概念方法论** / **记录** / **索引**。
- 状态：**现行** / **设计稿** / **重复** / **过时** / **历史**。
- 处置：**保留** / **改指针**（仓库保留短索引/指针，正文迁 Hub）/ **移 Hub** / **合并** / **删除** / **标历史**。

## 已确认的方向（CoS 2026-12-29，T2 起按此执行）

- **仓库留代码直接相关的权威页**：架构（`docs/architecture.md`）、协作指引（`docs/collaboration.md`）、Runtime（`docs/runtime.md`、`docs/runtime-integration-standard.md`）、工程 / 检查 / 发布 / 运维（`docs/engineering/**`）、测试说明（`test/*/README.md` 等）、`AGENTS.md`、`SECURITY.md`、`.agents/skills/`、`docs/glossary.md`。
- **需求 / 概念 / 方法论 / 运行约定 / 记录迁 Hub（仓库留短指针，不留两份正文）**：`docs/concepts.md`、`docs/project/strategy.md`、`docs/project/agent-as-user.md`、`docs/project/prd.md`、`docs/project/static-reviews/`、`docs/project/trials/`、`FOUNDERS-LETTER.md`。
- **Hub 项目 Playbook 是唯一权威源**；仓库 `docs/project/playbook.md` 改为简短索引 / 指针页（需同步改 `internal/domain/agents/prompt_v10_docs_test.go` 与 `scripts/livecheck` 的 canonical 假设，见 §6 漂移 4）。

## 1. `docs/**` 逐项盘点（33 / 33）

| # | 路径 | 行 / 字节 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---:|---|---:|---|---|---|---|---|
| 1 | `docs/README.md` | 43 / 3311 | 开发、Agent、产品 | 索引 | 现行（入口有漂移，见 §6） | **保留**，T3 重写为仓库文档入口：覆盖现行文档、skill 清单与 8 个实际一致、移出项只在 `docs/history.md` 留索引 | 仓库 `docs/README.md` |
| 2 | `docs/architecture.md` | 124 / 65676 | 开发、Agent | 代码相关 | 现行 | **保留**（as-built 架构权威页） | 仓库 `docs/architecture.md` |
| 3 | `docs/collaboration.md` | 178 / 47577 | 开发、Agent | 代码相关 | 现行 | **保留**（提示词分层/Persona/内置 skill/权限权威页） | 仓库 `docs/collaboration.md` |
| 4 | `docs/concepts.md` | 67 / 3553 | 产品、开发 | 需求概念方法论 | 现行 | **改指针**：正文迁 Hub 项目知识库，仓库留短索引/指针；正文内指向 `prd.md`、`strategy.md`、`FOUNDERS-LETTER.md` 的链接随迁调整 | Hub 项目知识库（如 `concepts.md`），仓库 `docs/concepts.md` 留指针 |
| 5 | `docs/engineering/ci.md` | 242 / 67337 | 开发、Agent | 代码相关 | 现行 | **保留**（本地验证入口与 CI 权威页） | 仓库 `docs/engineering/ci.md` |
| 6 | `docs/engineering/release.md` | 129 / 27851 | 开发、Agent | 代码相关 | 现行 | **保留**（发布/回退/事故权威页） | 仓库 `docs/engineering/release.md` |
| 7 | `docs/engineering/runbook.md` | 425 / 45741 | 开发 | 代码相关 | 现行 | **保留**（安装/升级/备份恢复/凭据/卸载权威页） | 仓库 `docs/engineering/runbook.md` |
| 8 | `docs/glossary.md` | 100 / 7439 | 开发、Agent | 代码相关 | 现行 | **保留**（术语权威页；Hub 引用；被 `prompt_v10_docs_test.go` 直接读取，改动需同步测试） | 仓库 `docs/glossary.md` |
| 9 | `docs/history.md` | 45 / 5270 | 开发 | 索引 | 现行 | **保留**并 T3 更新：补记本次移入 Hub 的文档与旧仓库位置（git 历史可查） | 仓库 `docs/history.md` |
| 10 | `docs/project/agent-as-user.md` | 47 / 4417 | 产品、Agent | 需求概念方法论 | 现行 | **改指针**：正文迁 Hub，仓库留短指针 | Hub 项目知识库（如 `project/agent-as-user.md`） |
| 11 | `docs/project/playbook.md` | 100 / 9191 | 开发、Agent | 需求概念方法论 | **过时 / 重复**（v5.0、7 条旧 Track，与 Hub Playbook 8 条 Track 并存） | **改指针**：仓库只留简短索引/指针页；唯一权威源改 Hub Playbook；同时同步 `prompt_v10_docs_test.go` 与 `scripts/livecheck` 假设（T3） | Hub 项目 Playbook（`project_read` / `playbook_read`） |
| 12 | `docs/project/prd.md` | 3024 / 186848 | 产品、开发 | 需求概念方法论 | 现行（restart 设计） | **改指针**：正文迁 Hub（186 KB，低于知识库 256 KB 上限），仓库留短指针 | Hub 项目知识库（如 `project/prd.md`） |
| 13 | `docs/project/static-reviews/2026-12-27-agent-surface.md` | 77 / 15663 | 开发、Agent | 记录 | 历史（2026-12-27 静态 review 记录） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 14 | `docs/project/static-reviews/2026-12-27-global-review.md` | 705 / 118869 | 开发、Agent | 记录 | 历史（汇总报告，114 条发现） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 15 | `docs/project/static-reviews/2026-12-27-global-sections/01-product.md` | 165 / 33998 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 16 | `docs/project/static-reviews/2026-12-27-global-sections/02-ui.md` | 206 / 38777 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 17 | `docs/project/static-reviews/2026-12-27-global-sections/03-code-backend.md` | 152 / 29796 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 18 | `docs/project/static-reviews/2026-12-27-global-sections/04-runtime-node.md` | 237 / 42201 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 19 | `docs/project/static-reviews/2026-12-27-global-sections/05-perf-security-reliability.md` | 168 / 36800 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 20 | `docs/project/static-reviews/2026-12-27-global-sections/06-agent-user.md` | 174 / 26145 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 21 | `docs/project/static-reviews/2026-12-27-global-sections/07-engineering.md` | 221 / 41583 | 开发、Agent | 记录 | 历史（分层原始报告） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 22 | `docs/project/static-reviews/2026-12-28-architecture.md` | 354 / 39381 | 开发、Agent | 记录 | 历史（2026-12-28 架构静态 review） | **改指针**（迁 Hub 记录区），仓库只留索引项 | Hub 项目知识库 `project/static-reviews/…` |
| 23 | `docs/project/strategy.md` | 36 / 1971 | 产品、Agent | 需求概念方法论 | 现行 | **改指针**：正文迁 Hub，仓库留短指针 | Hub 项目知识库（如 `project/strategy.md`） |
| 24 | `docs/project/trials/README.md` | 26 / 1936 | 开发、Agent | 索引 | 现行 | **改指针**：迁 Hub 记录区，仓库只留索引项（保留指向 `test/trials/README.md` 的 harness 说明） | Hub 项目知识库 `project/trials/README.md` |
| 25 | `docs/project/trials/2026-12-27-t1.md` | 46 / 3918 | 开发、Agent | 记录 | 历史（首轮试跑记录，旧版本 `398222d2`） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 26 | `docs/project/trials/2026-12-27-t2.md` | 60 / 4797 | 开发、Agent | 记录 | 历史（首轮试跑记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 27 | `docs/project/trials/2026-12-27-t3.md` | 124 / 16148 | 开发、Agent | 记录 | 历史（首轮试跑记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 28 | `docs/project/trials/2026-12-28-t1-t2-rerun.md` | 24 / 3087 | 开发、Agent | 记录 | 历史（候选版本 `78dfd407` 重跑记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 29 | `docs/project/trials/2026-12-28-t3-rerun.md` | 52 / 6374 | 开发、Agent | 记录 | 历史（重跑记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 30 | `docs/project/trials/2026-12-28-t4.md` | 56 / 5759 | 开发、Agent | 记录 | 历史（T4 试跑记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 31 | `docs/project/trials/2026-12-28-t5.md` | 29 / 7360 | 开发、Agent | 记录 | 历史（T5 逐条检查记录） | **改指针**（迁 Hub 记录区） | Hub 项目知识库 `project/trials/…` |
| 32 | `docs/runtime-integration-standard.md` | 66 / 6153 | 开发、Agent | 代码相关 | 现行 | **保留**（runtime 接入标准权威页） | 仓库 `docs/runtime-integration-standard.md` |
| 33 | `docs/runtime.md` | 237 / 57841 | 开发、Agent | 代码相关 | 现行 | **保留**（runtime 现状与执行节点权威页） | 仓库 `docs/runtime.md` |

> 迁移说明：`docs/project/trials/evidence/**` 是非 Markdown 的脱敏证据存档（14 个文件，4 个目录），随 `docs/project/trials/` 的记录一起在 T4 迁 Hub（或按知识库限制处理并在 Rollup 说明）。

## 2. 根目录文档（4 / 4）

| 路径 | 行 / 字节 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---|---:|---|---|---|---|---|
| `README.md` | 35 / 1955 | 开发、产品 | 索引 | 现行 | **保留**；T3 更新指向迁移后 Hub 页的指针（当前链接 `docs/project/prd.md`、`strategy.md`、`docs/concepts.md`、`FOUNDERS-LETTER.md`，见 §6 漂移 5） | 仓库 `README.md` |
| `AGENTS.md` | 89 / 7871 | 开发、Agent | 代码相关 | 现行 | **保留**；T3 仅改文档入口相关段（skill 清单/指向迁移页的指针）；「新产品 / 本项目」分层表述保留 | 仓库 `AGENTS.md` |
| `FOUNDERS-LETTER.md` | 37 / 2862 | 产品、开发 | 需求概念方法论 | 现行 | **改指针**：正文迁 Hub，仓库留短指针；正文内链到 `docs/concepts.md`、`docs/project/strategy.md` 随迁调整 | Hub 项目知识库（如 `founders-letter.md`） |
| `SECURITY.md` | 49 / 12410 | 开发 | 代码相关 | 现行 | **保留**（安全边界与报告方式权威页） | 仓库 `SECURITY.md` |

## 3. `.agents/skills/`（8 个 skill + 2 个 references 文档）

| 路径 | 行 / 字节 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---|---:|---|---|---|---|---|
| `.agents/skills/bootstrap/SKILL.md` | 44 / 3075 | 开发、Agent | 代码相关 | 现行 | **保留**；T3 更新第 18 行指向 `docs/project/playbook.md` 的表述为「仓库指针页 → Hub Playbook」 | 仓库该路径 |
| `.agents/skills/bootstrap/references/environment.md` | 29 / 2017 | 开发、Agent | 代码相关 | 现行 | **保留**（仓库环境准备说明；与 Hub `environment.md` 定位不同，见 §6 漂移 6，不合并正文） | 仓库该路径 |
| `.agents/skills/clarify-before-acting/SKILL.md` | 6 / 570 | 开发、Agent | 代码相关 | 现行 | **保留**（通用协作习惯 skill） | 仓库该路径 |
| `.agents/skills/decision-first/SKILL.md` | 6 / 267 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `.agents/skills/feature-acceptance/SKILL.md` | 34 / 3180 | 开发、Agent | 代码相关 | 现行 | **保留**（references/submit.md 一并保留） | 仓库该路径 |
| `.agents/skills/feature-acceptance/references/submit.md` | 33 / 2829 | 产品、开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `.agents/skills/in-your-own-word/SKILL.md` | 6 / 314 | 开发、Agent | 代码相关 | 现行 | **保留**；修正 frontmatter `name: in-your-own-words` 与目录名 `in-your-own-word` 不一致（§6 漂移 7） | 仓库该路径 |
| `.agents/skills/layout-explains-itself/SKILL.md` | 6 / 344 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `.agents/skills/ship-change/SKILL.md` | 52 / 5290 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `.agents/skills/ui/SKILL.md` | 12 / 1293 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |

## 4. Hub 项目知识库与 Playbook（3 / 3）

projectId `proj_20261229T033520_b48461a7`。读取方式：`kb_read(path="environment.md")`、`kb_read(path="project.board.jsonl")`、`kb_context` / `kb_search`、`playbook_read` / `project_read`。

| 路径 | 规模 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---|---:|---|---|---|---|---|
| Hub 知识库 `environment.md`（《环境与工作区》） | 87 行 / 5,591 字节 | Niuma、Leader、Agent | 需求概念方法论（运行约定 / 操作手册） | 现行 | **保留**（Hub 权威）；T4 校订：工具链段落与 `docs/engineering/ci.md` 重复（§6 漂移 6），改为链到仓库权威页或注明「以仓库为准」，并加指向仓库 `docs/README.md` 的入口 | Hub 知识库 `environment.md` |
| Hub 知识库 `project.board.jsonl`（项目白板） | 6 个节点 / 5,238 字节（`rev` 1…7） | CoS、Leader、Agent | 索引 / 记录 | 现行（含过期事实，§6 漂移 8） | **保留**并 T4 更新：作为项目入口/索引，列出文档入口（仓库 `docs/README.md`、Hub 知识库索引、Playbook）；去掉与 Playbook 重复的 8 条 Track 正文，改为指向 Playbook；更新 `HEAD`/`这次不做`/`待定` 等过期表述 | Hub 白板 `project.board.jsonl` |
| Hub 项目 Playbook | 171 行 / 17,909 字节 | CoS、Leader、Niuma、Agent | 需求概念方法论（运行约定） | 现行（**唯一权威源**；但末句与 CoS 决定冲突，§6 漂移 1） | **保留为唯一权威源**；T4 改「怎么改」末句（删除「以仓库 `docs/project/playbook.md` 为准」）、补版本标题与 provenance（或同步调整 livecheck 约定）；仓库 `docs/project/playbook.md` 改短指针页 | Hub 项目 Playbook |

> Hub 知识库当前只有这 2 个文件，没有文档入口 / 索引页（`kb_context` 返回 `files: ["project.board.jsonl", "environment.md"]`；`kb_read("README.md")` 返回 `NOT_FOUND`）。T4 待补：Hub 知识库入口 / 索引（列出迁入的文档、各自权威位置与仓库对应页）。

## 5. 其它文档性文件（37 / 37）

### 5.1 测试 / 部署 / 插件 / 脚本说明（15）

| 路径 | 行 / 字节 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---|---:|---|---|---|---|---|
| `deploy/preview/README.md` | 237 / 13322 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `plugins/dsh/README.md` | 197 / 11566 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `test/architecture/README.md` | 96 / 16486 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `test/distributed/README.md` | 241 / 26997 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `test/e2e/scripts/README.md` | 66 / 7011 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `test/eval/frame-v0/README.md` | 128 / 10084 | 开发 | 代码相关 | 历史（评测已暂停并归档，2026-12-18） | **保留**（harness 仍存在，README 说明历史与路径约定） | 仓库该路径 |
| `test/spike/opencode-persistent/README.md` | 41 / 3216 | 开发 | 代码相关 | 历史（M10 已落地，说明 spike 探针） | **保留**（说明不参与构建） | 仓库该路径 |
| `test/trials/README.md` | 123 / 7359 | 开发、Agent | 代码相关 | 现行 | **保留**（试跑 harness 权威说明；与 `docs/project/trials/README.md` 区分：后者是记录） | 仓库该路径 |
| `web/test/README.md` | 28 / 1240 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/runtime/testdata/conformance/README.md` | 66 / 2832 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `scripts/dev/brief-template.md` | 37 / 1047 | 开发、Agent | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `scripts/dev/common.md` | 13 / 1388 | Agent（Niuma） | 代码相关 | 现行 | **保留**（Niuma 每个 task 的公共规则，`task-new.sh` 写入 `.dev/common.md`） | 仓库该路径 |
| `scripts/acceptance-feedback/README.md` | 21 / 1083 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `scripts/acceptance-feedback/CONTRACT.md` | 127 / 5977 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `scripts/acceptance-feedback/EXTENSION-README.md` | 80 / 6375 | 开发 | 代码相关 | 现行 | **保留** | 仓库该路径 |

### 5.2 内嵌 prompt / persona / 内置 skill 内容（作为代码资源，18）

| 路径 | 行 / 字节 | 读者 | 类型 | 状态 | 处置建议 | 建议权威位置 |
|---|---:|---|---|---|---|---|
| `internal/domain/agents/prompts/common.md` | 46 / 8288 | Agent（全角色，随提示词注入） | 代码相关 | 现行 | **保留**（prompt-as-code，改动用测试/发布） | 仓库该路径 |
| `internal/domain/agents/prompts/cos.md` | 10 / 1265 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/prompts/leader.md` | 7 / 635 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/prompts/niuma.md` | 4 / 241 | Agent（Niuma） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/personas/cos-default.md` | 3 / 623 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/personas/leader-design-veteran.md` | 3 / 720 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/personas/leader-eng-pragmatic.md` | 3 / 718 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/personas/leader-product-delivery.md` | 3 / 617 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/personas/niuma-default.md` | 3 / 593 | Agent（Niuma） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/advance-issue.md` | 9 / 1098 | Agent（CoS） | 代码相关 | 现行（9 个内置 skill：CoS 5 / Leader 3 / Niuma 1） | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/chat-requirements.md` | 11 / 1578 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/do-task.md` | 9 / 967 | Agent（Niuma） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/kickoff-project.md` | 11 / 1243 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/lead-niuma.md` | 13 / 1643 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/review-frame.md` | 17 / 1272 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/show-boss-page.md` | 8 / 672 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/talk-to-leaders.md` | 19 / 1831 | Agent（CoS） | 代码相关 | 现行 | **保留** | 仓库该路径 |
| `internal/domain/agents/skills/write-frame.md` | 10 / 653 | Agent（Leader） | 代码相关 | 现行 | **保留** | 仓库该路径 |

## 6. 发现的漂移与问题（带证据）

### 漂移 1：两份 Playbook 并存且不一致（仓库 v5.0 / 7 条旧 Track vs Hub 8 条 Track）
- 仓库：`docs/project/playbook.md:1` `# Agent Groups Playbook（v5.0）`，`:9-17` 的 Track 表只有 7 条（CoS、项目管理、沟通、文档和知识、Runtime、方法论、Infra），并把「Web 界面跟着各条 Track 的功能走，不单独成一条」写在表下。
- Hub：`playbook_read(proj_20261229T033520_b48461a7)` 的「## Track」有 8 条（前端与设计系统、产品与工作流、协作与消息、Agent Runtime 与节点、知识与方法、平台核心与运维、Agent 用户体验分析、项目文档与信息架构），没有 Infra 单列；白板 `project.board.jsonl` 节点 `nba83`（rev 7）同样写「共 8 条 Track，已写入 Playbook」。
- 指向冲突：仓库 `docs/project/playbook.md:98` 写「现在以仓库里的这份为准」；Hub Playbook 末句「怎么改」写「当前以仓库 `docs/project/playbook.md` 与 Boss 确认的 Track 为准」——两者都指向仓库，与 CoS 2026-12-29 决定「Hub 项目 Playbook 是唯一权威源」冲突。
- Hub Playbook 还没有 `（vX.Y）` 版本标题和 `<!-- agent-groups:playbook-source … -->` provenance 块；`scripts/livecheck/check.go:175-231` 的 `evaluatePlaybook` 要求 live 正文等于仓库、且 provenance 五字段齐全、H1 带版本，现状跑 livecheck 会报缺 provenance / 无法解析版本。

### 漂移 2：`docs/README.md` 列的项目 skill 4 个，实际 8 个
- `docs/README.md:7` 写「本仓库的 skill 在 `.agents/skills/`（`bootstrap`、`ship-change`、`feature-acceptance`、`ui`）」。
- `ls .agents/skills` 实际 8 个目录：`bootstrap`、`clarify-before-acting`、`decision-first`、`feature-acceptance`、`in-your-own-word`、`layout-explains-itself`、`ship-change`、`ui`；缺列 4 个（4 个通用协作习惯 skill）。`AGENTS.md:23-28` 也只列 4 个主 skill（可保留为「常用入口」，与 README 的「全部 skill」口径区分）。

### 漂移 3：Hub 项目知识库没有文档入口 / 索引
- `kb_context(projectId=proj_20261229T033520_b48461a7, query="环境与工作区")` 返回 `files: ["project.board.jsonl", "environment.md"]`，知识库只有 2 个文件。
- `kb_read(projectId=…, path="README.md")` 返回 `NOT_FOUND: knowledge file not found: README.md`。
- `kb_search(query="文档")` 只命中 `environment.md` 与 `project.board.jsonl` 两处；白板 `project.board.jsonl` 的 5 个节点标题只有「目标（待 Boss 确认）」「已知」「方向」「待定」「这次不做」，没有文档入口段。
- 仓库 `docs/README.md` 与 Hub 之间没有互链：`docs/README.md` 未提 Hub 知识库 / Playbook，Hub `environment.md` 未提 `docs/README.md`（只在开头提 `docs/engineering/ci.md`、`release.md`、`.agents/skills/ship-change/SKILL.md`）。

### 漂移 4：`:repo` 里的 `docs/project/playbook.md` 与 `docs/glossary.md` 被代码/脚本当 canonical 直接读取
- `internal/domain/agents/prompt_v10_docs_test.go:34` 与 `:57` 调用 `readRepoFileForPromptTest(t, "docs/project/playbook.md")`：
  - `TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook`（`:24-54`）要求仓库 playbook 与 `docs/glossary.md`（`:33`）都含 `task-by-task status`、`验收 Rollup`、`acceptance Rollup`，且 playbook 含 `日常 Rollup 默认按任务状态`、glossary 含 `默认是任务逐项状态`；
  - `TestRepoPlaybookSixSectionsAndRepoPractices`（`:56-83`）要求仓库 playbook 含按顺序的六个二级标题 `## Track` / `## Frame` / `## Brief` / `## Handback` / `## Rollup` / `## Proposal`，以及 `ship-change`、`scripts/dev/task-new.sh`、`make check`、`make e2e`、`make verify`、`合并`、`发布`、`release.md`、`机械改动`、`不派复核人`、`先问再做：发布、删除、花钱、对外发消息`、`没做到和没验证的写在最前`、`对着 Brief 逐条写结果，附上别人打得开的链接`、`有变化就说：做完了什么、卡在哪、接下来做什么`、`对着 Frame 逐条写结果和证据`、`背景、几个方案和代价、推荐哪个` 等仓库实践字符串。
- `scripts/livecheck/main.go:32` `repoPlaybookPath = "docs/project/playbook.md"`，`:34` `knowledgePath = "playbook.md"`；`scripts/livecheck/check.go:175-231` `evaluatePlaybook` 把仓库 playbook 当 canonical 全文，要求 live 正文（去掉 provenance 后）与仓库文本一致，并要求 provenance（`source_path`/`source_commit`/`source_sha256`/`playbook_version`/`synced_at`）与 H1 版本号；`scripts/livecheck/playbook.go:84-90` 生成该 payload；`scripts/livecheck/sync.go:240-246` 从仓库 H1 解析 `(vX.Y)`。
- 另有文档把它当现行权威：`AGENTS.md` 协作约定、`.agents/skills/bootstrap/SKILL.md:18`、`docs/glossary.md:19`、`docs/history.md:24`、`docs/README.md:19`。T3 需同步收敛（改指针 + 调整测试/livecheck 假设）。

### 漂移 5：待迁移文档被多处互相链接，迁移时需一并改链接
- `README.md:7,13-18` 链到 `docs/project/prd.md`、`strategy.md`、`docs/concepts.md`、`FOUNDERS-LETTER.md`（均在迁移清单）。
- `docs/concepts.md:7` 链 `project/prd.md`、`project/strategy.md`、`../FOUNDERS-LETTER.md`；`FOUNDERS-LETTER.md:3` 链 `docs/concepts.md`、`docs/project/strategy.md`。
- `docs/glossary.md:3,19` 链 `concepts.md`、`project/playbook.md`；`docs/README.md:10-17,33-41` 的「我们这个项目」「方法论与背景」两表全部是待迁移项。
- `docs/project/static-reviews/*` 与 `docs/project/trials/*` 大量引用 `docs/project/prd.md`、`strategy.md`、`agent-as-user.md`、`glossary.md` 路径（例：`docs/project/static-reviews/2026-12-27-global-sections/01-product.md:6`）。
- `docs/history.md` 已记录 2026-12-18 / 2026-12-25 两次移出；本次 T4 迁完需在 `docs/history.md` 补一行索引。

### 漂移 6：Hub `environment.md` 与仓库 `docs/engineering/ci.md` 有一段近乎重复的工具链说明
- Hub `environment.md`「## 工具链与一次性准备」与 `docs/engineering/ci.md:11-20`「## 环境与一次性准备」条目高度重叠（Go 1.27+、Node 24、pnpm 10.18.3、sqlite3 CLI、Chromium、umask 022），两处独立维护会漂移；`environment.md` 还额外写了 worktree / 数据目录 / 常用命令（Hub 独有运行约定）。
- 同时 `.agents/skills/bootstrap/references/environment.md`（29 行）是仓库内给 Leader 的环境准备说明，与 Hub `environment.md`（87 行）受众/粒度不同，不是重复正文；保留两份但需在 Hub `environment.md` 注明与仓库环境说明的关系。
- 建议：Hub `environment.md` 保留「数据目录 / worktree / 常用命令 / 检查与证据归属」等运行约定，工具链细节改为指向 `docs/engineering/ci.md` 的权威说明或明确「以仓库为准」。

### 漂移 7：`.agents/skills/in-your-own-word/SKILL.md` frontmatter `name` 与目录名不一致
- 目录：`.agents/skills/in-your-own-word/SKILL.md`；文件第 2 行：`name: in-your-own-words`（多一个 `s`）。其他 7 个 skill 的 `name` 与目录名一致。按 `name` 查找 skill 的工具或索引可能对不上；`docs/collaboration.md` 同时出现两个拼写（grep 命中 `in-your-own-word` 与 `in-your-own-words`）。

### 漂移 8：Hub 白板 `project.board.jsonl` 有过期事实 / 重复内容
- 节点 `n0d12`（rev 1）标题「## 目标（待 Boss 确认）」，而项目已确认（issue #18 等已按确认后的 Track 运行）。
- 节点 `n0cc3`（rev 3）写「HEAD `fb0ca26`……当前 16 个 open issue」：当前 issue 分支基线为 `db5d4b25`（`git log -1`），issue 数已变；且仍指向 `docs/project/prd.md`、`docs/project/strategy.md`（迁移中）。
- 节点 `nba83`（rev 7）整段复制 Hub Playbook 的 8 条 Track 正文（与 Playbook 重复维护）；节点 `na6d1`（rev 3）「## 待定」仍写「当前阶段重点（仓库 docs/project/strategy.md）」与「首个优先方向…请 Boss 指一个具体场景」，而 `strategy.md` 已确定阶段目标、项目已进入 issue 推进。
- 建议：白板收敛为项目入口 / 索引（目标、已知、入口链接、待定项），Track 正文只留 Playbook 一处在 Hub。

### 漂移 9：相对链接检查结果
- 用脚本扫描仓库全部 80 个 Markdown 的相对链接（跳过 `http(s)://`、`#`、`mailto:`），2 处命中均非真实断链：
  - `docs/project/prd.md:1232` 的 `router[cmd.action](cmd.to)` 是代码块内的伪链接（`cmd.to` 不是路径）；
  - `docs/project/trials/2026-12-27-t1.md` 的 `/projects/proj_20261227T054258_ed1c91c3/docs/需求白板.board.jsonl` 是当时试跑的 Hub 运行时路径示例，不是仓库内文件。
- 其它相对链接 0 broken。T5 文档检查脚本需排除代码块 / Hub 路径，或将试跑记录中的 Hub 链接标为 run 内链接。

### 已核对一致、暂未发现漂移的项
- `docs/glossary.md:15` 写 9 个内置 skill（CoS 5 / Leader 3 / Niuma 1），与 `internal/domain/agents/config.go:15-16` 注释及 `internal/domain/agents/skills/` 下 9 个文件一致。
- `docs/architecture.md:9,18,79` 写 72 个 MCP 工具，`internal/app/*.go`（非测试）`registerTool("<name>"` 唯一工具名计数为 72。
- `docs/README.md:16` 写全局 review 114 条发现，与 `docs/project/static-reviews/2026-12-27-global-review.md:53,71` 一致。
- `docs/project/trials/README.md` 引用的 4 个 `evidence/` 目录均存在（合计 14 个文件）。

## 7. 覆盖核对

盘点表路径与 `find` 输出逐一对上（在 `docs/doc-inventory.md` 写成后执行）：

```bash
cd /Users/jinchao.chen/Desktop/agent/agent-group/.worktrees/issue-18-docs-system-overhaul
# docs/** 33/33
comm -23 <(find docs -name '*.md' | sort) <(grep -oE 'docs/[A-Za-z0-9_./-]+\.md' docs/doc-inventory.md | sort -u)
# 根 / skills / 其它
for p in README.md AGENTS.md FOUNDERS-LETTER.md SECURITY.md \
  .agents/skills/*/SKILL.md .agents/skills/*/references/*.md \
  $(find . -name '*.md' -not -path './.git/*' -not -path './.dev/*' -not -path '*/node_modules/*' -not -path './docs/*' -not -path './.agents/skills/*' | sed 's|^\./||' | sort); do
  grep -qF "$p" docs/doc-inventory.md || echo "MISSING: $p"
done
```

核对结果（2026-12-29 执行，见 Handback）：`docs/**` 33/33；根目录 4/4；`.agents/skills/` 8 个 `SKILL.md` + 2 个 references；其它文档性文件 37/37；Hub 知识库 2/2 + Hub Playbook 1/1 —— 合计 83/83，无 `MISSING`。
