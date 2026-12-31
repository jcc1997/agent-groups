# 文档分工与信息架构

2026-12-29 · issue #18（`iss_20261229T064045_331c8a48`）T2 · task `task_20261229T085541_2dc66f89` · 依据 `docs/doc-inventory.md`（T1）与 CoS 2026-12-29 已确认方向。

本页是本仓库与 Hub 项目知识库 / 项目 Playbook 的**分工、互链、同步与防漂移权威规则页**：新文档放哪、旧文档怎么迁、两边怎么互相指、什么改动要同步、怎么检查漂移，都按这里判断。T3（仓库侧清理）与 T4（Hub 侧同步）直接照 §3 执行。

## 1. 原则

1. **仓库权威页 = 跟代码直接相关的现行文档**：架构、协作指引、Runtime、工程 / 检查 / 发布 / 运维、测试说明、`AGENTS.md`、`SECURITY.md`、`.agents/skills/`、`docs/glossary.md`。它们描述**代码现在的行为或仓库现在的做法**，随代码改动在**同一个 PR** 里更新。
2. **Hub 权威页 = 需求、概念、方法论、项目运行约定、理念与记录**：PRD、阶段目标、方法论 / 概念、Agent 也是用户的共识、创始人来信、静态 review 记录、试跑记录、项目白板、环境与工作区。它们描述**为什么做、要做什么、怎么协作、发生过什么**，不随单个代码 PR 变化，由 CoS / 项目知识库维护。
3. **同一主题只有一处正文**：另一处只放**指针**（链接 + 一句话说明正文在哪），**不复制正文**。需要两边都有的内容，正文放 Hub，仓库只保留代码直接相关的部分并互链（例：Hub `environment.md` 写运行约定，工具链细节指向仓库 `docs/engineering/ci.md`，不重复）。
4. **Hub 项目 Playbook 是唯一权威源**。仓库 `docs/project/playbook.md` 只是简短索引 / 指针页；不再维护第二份 Playbook 正文。
5. **Hub 引用仓库术语**：术语定义以仓库 `docs/glossary.md` 为准；Hub 文档只说「术语见仓库 `docs/glossary.md`」，不另写一份术语表。
6. **迁移不留两份正文**：迁 Hub 的文档写完并读回确认之前，不删仓库正文；删除后仓库路径只留短指针 / 索引（见 §3、§4）。
7. **每条规则可判对错**：能用「文件存在 / 链接目标存在 / 两边文本一致 / 检查命令退出码」验证，不写「看情况」。

**当前实例**：`docs/architecture.md` 里写 Hub 与 Node 的通信协议，改协议代码的同一个 PR 里改它（规则 1）；需求 / 记录类正文写在 Hub 项目知识库，仓库不再留正文（规则 2）；Hub `environment.md` 的工具链段落不再重抄 Go / Node / pnpm 版本，改为指向 `docs/engineering/ci.md`（规则 3）；六个词的写法只在 Hub 项目 Playbook 维护，仓库 `docs/project/playbook.md` 只留指针（规则 4）；`docs/glossary.md` 只在仓库，Hub Playbook「术语」节写「以仓库 `docs/glossary.md` 为准」（规则 5）。

## 2. 唯一权威位置表

一行一个主题：**权威位置只有一个**（另一侧只放指针）。「另一侧指针」列写指针应放哪、指向什么。

| 主题 | 权威位置 | 读者 | 什么时候更新 | 另一侧指针 |
|---|---|---|---|---|
| 架构 | 仓库 `docs/architecture.md` | 开发、Agent | 改模块边界、数据、权限、MCP 工具时同 PR 更新 | Hub 知识库入口链接 `docs/architecture.md` |
| 协作指引与内置 skill | 仓库 `docs/collaboration.md`、`docs/skills.md`（9 个内置 skill 一页式索引；内置提示词 / skill 源文件在 `internal/domain/agents/`） | 开发、Agent | 改提示词分层、Persona、内置 skill、权限时同 PR 更新 | Hub 知识库入口链接 `docs/collaboration.md` |
| UI 语言（tokens / 设计原则 / checklist） | 仓库 `docs/ui/**`（token 取值以 `web/src/styles/` 的 CSS 为权威，文档与 CSS 同源检查） | 开发、设计、Agent | 改 UI token、样式约定、交互/无障碍规范时同 PR 更新 | Hub 知识库入口链接 `docs/ui/README.md` |
| 术语（glossary） | 仓库 `docs/glossary.md`（**留仓库**） | 开发、Agent、产品 | 新增或改动平台术语 / 角色术语时同 PR 更新 | Hub 文档写「术语以仓库 `docs/glossary.md` 为准」；Hub Playbook「术语」节已引用 |
| Runtime 与接入标准 | 仓库 `docs/runtime.md`（现状）、`docs/runtime-integration-standard.md`（接入标准） | 开发、Agent | 接入新 runtime、改常驻 driver / 能力 / 状态时同 PR 更新 | Hub 知识库入口链接两页 |
| 检查 / 发布 / 运维 | 仓库 `docs/engineering/ci.md`（检查）、`release.md`（发布回退事故）、`runbook.md`（安装升级备份恢复凭据卸载） | 开发、Agent | 改 Makefile / CI / 发布流程 / 部署脚本时同 PR 更新 | Hub `environment.md` 链到 `docs/engineering/ci.md` / `release.md`；Hub 知识库入口列出三页 |
| 测试说明 | 仓库 `test/*/README.md`（`test/architecture`、`test/distributed`、`test/trials`、`test/e2e/scripts`、`test/eval/frame-v0`、`test/spike/opencode-persistent`）、`web/test/README.md`、`internal/runtime/testdata/conformance/README.md` | 开发、Agent | 改测试 harness / 契约时同 PR 更新 | `docs/README.md` 已链；Hub 不复制 |
| 仓库约定 | 仓库 `AGENTS.md` | 开发、Agent | 改仓库双身份、开工顺序、代码约束时同 PR 更新 | Hub `environment.md` 链到 `AGENTS.md` / `docs/README.md` |
| 安全 | 仓库 `SECURITY.md` | 开发、Agent | 改部署安全、凭据、威胁边界时同 PR 更新 | `docs/README.md` 已链；Hub 不复制 |
| 项目级 skill | 仓库 `.agents/skills/**`（8 个 `SKILL.md` + 2 个 references） | 开发、Agent | 改项目协作习惯 / 流程 skill 时同 PR 更新 | `docs/README.md` 列全 8 个；`AGENTS.md` 列入口表 |
| Playbook（六个词在本项目的写法） | **Hub 项目 Playbook**（`playbook_read` / `project_read`；**唯一权威源**） | CoS、Leader、Niuma、Agent | 改工作方式 / 六个词 / Track 时由 CoS `playbook_update`；Leader 提文案 | 仓库 `docs/project/playbook.md` 为短指针页；`docs/README.md`、`docs/glossary.md`、`.agents/skills/bootstrap/SKILL.md` 指向它 |
| 环境与工作区 | Hub 知识库 `environment.md`（运行约定：数据目录、worktree、常用命令、检查与证据归属） | Leader、Niuma、Agent | 改本地工具链 / 工作区约定 / 常用命令时由项目文档 Track 或 CoS 更新 | 仓库 `.agents/skills/bootstrap/references/environment.md` 保留仓库环境准备；**工具链细节以仓库 `docs/engineering/ci.md` 为准并链过去，不重复正文** |
| 需求 / PRD | **已过期删除**（2026-12-30；原 Hub `project/prd.md`，历史见 Hub 知识库 git 历史） | 产品、开发、Agent | —（不再维护） | 仓库 `docs/project/prd.md` 指针页已删 |
| 方法论 / 概念 | **已过期删除**（2026-12-30；原 Hub `concepts.md`，历史见 Hub 知识库 git 历史） | 产品、开发、Agent | —（不再维护） | 仓库 `docs/concepts.md` 指针页已删 |
| 阶段目标 | **已过期删除**（2026-12-30；原 Hub `project/strategy.md`，历史见 Hub 知识库 git 历史） | 产品、CoS、Leader | —（不再维护） | 仓库 `docs/project/strategy.md` 指针页已删 |
| Agent 也是用户共识 | **已过期删除**（2026-12-30；原 Hub `project/agent-as-user.md`，历史见 Hub 知识库 git 历史） | 产品、开发、Agent | —（不再维护） | 仓库 `docs/project/agent-as-user.md` 指针页已删 |
| 创始人来信 | Hub 知识库 `founders-letter.md` | 产品、开发 | 历史文档，仅在明确补充时更新（一般不更新） | 仓库 `FOUNDERS-LETTER.md` 短指针；`README.md`、`docs/README.md` 指指针 |
| 静态 review 记录 | Hub 知识库 `project/static-reviews/**`（10 篇 + 入库索引） | 开发、Agent | 新 review 结束归档一次，不随代码回改 | 仓库 `docs/project/static-reviews/README.md` 索引（旧路径 → Hub 路径） |
| 试跑记录 | Hub 知识库 `project/trials/**`（7 篇记录 + README） | 开发、Agent | 新试跑结束归档一次，不随代码回改 | 仓库 `docs/project/trials/README.md` 索引；证据 JSON `docs/project/trials/evidence/**` 留仓库（见 §3 阻塞项） |
| 项目白板 | Hub 白板 `project.board.jsonl` | CoS、Leader、Agent | 项目目标、已知、待定、入口变化时由 CoS / Leader `board_edit` | 仓库不镜像；入口页链到白板 |
| 文档入口 | 仓库 `docs/README.md`（仓库侧入口）+ Hub 知识库 `README.md`（Hub 侧索引） | 开发、Agent、产品 | 新增 / 迁移 / 删除文档时同一批改动里更新 | 两端入口互相链接：仓库 `docs/README.md` → 「Hub 项目知识库：`project.prd.md` 等 / Hub 项目 Playbook」；Hub 索引 → `docs/README.md` |
| 历史资料（已移出工作树） | 仓库 `docs/history.md` | 开发 | 每次从工作树移出文档时追加一行（旧路径 → git 引用 / Hub 路径） | Hub 不复制 |

## 3. 迁移路径映射表（T3 / T4 直接照做）

**执行顺序**：T4 先把正文写入 Hub 项目知识库并 `kb_read` 读回确认，**然后** T3 再删除 / 改仓库正文为指针（避免中间态丢正文）。`docs/project/playbook.md` 由 T3 改指针、T4 / CoS 更新 Hub Playbook 正文；两侧同一批收尾。

| 旧仓库路径（迁移前） | 新权威位置 | 仓库原路径处置 | 负责 | 说明 |
|---|---|---|---|---|
| `docs/concepts.md` | Hub 知识库 `concepts.md` | 已过期删除（2026-12-30；仓库指针页与 Hub 页同删，见 `docs/history.md`） | — | 原指针页已删 |
| `docs/project/strategy.md` | Hub 知识库 `project/strategy.md` | 已过期删除（2026-12-30，同上） | — | 原指针页已删 |
| `docs/project/agent-as-user.md` | Hub 知识库 `project/agent-as-user.md` | 已过期删除（2026-12-30，同上） | — | 原指针页已删 |
| `docs/project/prd.md` | Hub 知识库 `project/prd.md` | 已过期删除（2026-12-30，同上） | — | 原指针页已删 |
| `FOUNDERS-LETTER.md` | Hub 知识库 `founders-letter.md` | 短指针页 | T4 / T3 | 正文内链 `docs/concepts.md`、`docs/project/strategy.md` 随迁调整 |
| `docs/project/static-reviews/**`（10 个 md） | Hub 知识库 `project/static-reviews/**`（同相对路径） | 删除正文；新建 `docs/project/static-reviews/README.md` 索引（每篇标题 → 旧仓库路径 → Hub 路径） | T4 写入 10 篇并读回；T3 删除正文、建索引 | 逐项：`docs/project/static-reviews/2026-12-27-agent-surface.md` → Hub `project/static-reviews/2026-12-27-agent-surface.md`；`docs/project/static-reviews/2026-12-27-global-review.md` → Hub `project/static-reviews/2026-12-27-global-review.md`；`docs/project/static-reviews/2026-12-27-global-sections/01-product.md` → Hub `project/static-reviews/2026-12-27-global-sections/01-product.md`；`docs/project/static-reviews/2026-12-27-global-sections/02-ui.md` → Hub `project/static-reviews/2026-12-27-global-sections/02-ui.md`；`docs/project/static-reviews/2026-12-27-global-sections/03-code-backend.md` → Hub `project/static-reviews/2026-12-27-global-sections/03-code-backend.md`；`docs/project/static-reviews/2026-12-27-global-sections/04-runtime-node.md` → Hub `project/static-reviews/2026-12-27-global-sections/04-runtime-node.md`；`docs/project/static-reviews/2026-12-27-global-sections/05-perf-security-reliability.md` → Hub `project/static-reviews/2026-12-27-global-sections/05-perf-security-reliability.md`；`docs/project/static-reviews/2026-12-27-global-sections/06-agent-user.md` → Hub `project/static-reviews/2026-12-27-global-sections/06-agent-user.md`；`docs/project/static-reviews/2026-12-27-global-sections/07-engineering.md` → Hub `project/static-reviews/2026-12-27-global-sections/07-engineering.md`；`docs/project/static-reviews/2026-12-28-architecture.md` → Hub `project/static-reviews/2026-12-28-architecture.md`。正文里引用的 `docs/project/prd.md` 等相对链接在 Hub 版改为 Hub 内路径 |
| `docs/project/trials/*.md`（7 篇记录 + `README.md`，共 8 个 md） | Hub 知识库 `project/trials/*.md`（同相对路径，含 `README.md`） | 删除 7 篇正文；`docs/project/trials/README.md` 改为索引（每篇标题 → 旧仓库路径 → Hub 路径），保留指向 `test/trials/README.md` 的 harness 说明 | T4 写入并读回；T3 删除正文、改索引 | 逐项：`docs/project/trials/README.md`、`docs/project/trials/2026-12-27-t1.md`、`docs/project/trials/2026-12-27-t2.md`、`docs/project/trials/2026-12-27-t3.md`、`docs/project/trials/2026-12-28-t1-t2-rerun.md`、`docs/project/trials/2026-12-28-t3-rerun.md`、`docs/project/trials/2026-12-28-t4.md`、`docs/project/trials/2026-12-28-t5.md` → Hub `project/trials/<同名>.md`。**阻塞项**：`docs/project/trials/evidence/**`（14 个 JSON，4 个目录：`t1-rerun-20261228/`、`t2-rerun-20261228/`、`t3-rerun-20261228/`、`t4-attempt1-20261228/`）**留仓库**——知识库 `kb_write` 仅收 `.md` / `.markdown`；在 Hub 索引与仓库 `README.md` 索引中都注明该阻塞项，不留两份 md 正文 |
| `docs/project/playbook.md` | **Hub 项目 Playbook**（`playbook_read`；不是知识库文件） | 短指针页（标题 + 说明 Hub 项目 Playbook 是唯一权威源 + 怎么读） | T3 改指针；T4 / CoS 更新 Playbook 文案 | 同步改 `prompt_v10_docs_test.go` 与 `scripts/livecheck` 假设（见 §5.4） |

**明确不迁（留仓库）**：`docs/README.md`、`docs/architecture.md`、`docs/collaboration.md`、`docs/engineering/ci.md`、`docs/engineering/release.md`、`docs/engineering/runbook.md`、`docs/glossary.md`、`docs/history.md`、`docs/runtime.md`、`docs/runtime-integration-standard.md`，以及 `AGENTS.md`、`SECURITY.md`、`.agents/skills/**`、`test/*/README.md` 等代码相关文档。

**与 `docs/doc-inventory.md` 的对账（`docs/**` 33 项）**：

| 处置 | 数量 | 文件 |
|---|---:|---|
| 保留 | 10 | `docs/README.md`、`docs/architecture.md`、`docs/collaboration.md`、`docs/engineering/ci.md`、`docs/engineering/release.md`、`docs/engineering/runbook.md`、`docs/glossary.md`、`docs/history.md`、`docs/runtime.md`、`docs/runtime-integration-standard.md` |
| 改指针 / 迁 Hub | 23 | `docs/concepts.md`（1）、`docs/project/agent-as-user.md`（1）、`docs/project/playbook.md`（1）、`docs/project/prd.md`（1）、`docs/project/static-reviews/**`（10）、`docs/project/strategy.md`（1）、`docs/project/trials/**`（8，含 README） |
| 合计 | **33** | 33 / 33，无「合并 / 删除 / 标历史」项；根目录 `FOUNDERS-LETTER.md` 另计 1 项改指针 |

## 4. 互链与指针页格式

### 4.1 链接写法

| 方向 | 写法 | 示例 |
|---|---|---|
| 仓库 → Hub 知识库 | 「Hub 项目知识库 `<path>`」并附可读名称 | `正文在 Hub 项目知识库 project/prd.md 维护`；`Hub 项目知识库：concepts.md` |
| 仓库 → Hub Playbook | 「Hub 项目 Playbook」 | `本项目的 Playbook 以 Hub 项目 Playbook 为唯一权威源（playbook_read / project_read）` |
| Hub → 仓库 | 仓库相对路径（仓库根起算） | `docs/architecture.md`、`docs/engineering/ci.md`、`docs/glossary.md`、`docs/README.md` |
| Hub 内互链 | 知识库相对路径 | `project/prd.md`、`project/strategy.md`、`static-reviews/…`（按实际入库路径） |
| 文档 → 入口 | `docs/README.md`（仓库）、Hub 索引 | 新文档至少被其中一个入口列出 |

### 4.2 仓库短指针页模板（单篇迁移文档）

```markdown
# <原标题或文档名>

> 本页只是指针：正文在 Hub 项目知识库 `<Hub 路径>`（如 `project/prd.md`）维护，这里不再保留正文。

**去哪看**：Hub 项目知识库 `<Hub 路径>`（`kb_read`，projectId `proj_20261229T033520_b48461a7`）。
**历史**：迁移前的版本见 git 历史（`git log --follow -- <旧路径>`）。
```

约束：标题 + 一句话说明正文在哪 + 去哪看；**不复制正文、不复述要点清单**（最多保留标题级别的一句话定位）。

### 4.3 仓库目录索引页模板（`static-reviews` / `trials`）

```markdown
# <目录名> 索引

> 正文已迁入 Hub 项目知识库 `project/<目录>/…`；本页只是索引，不再保留正文。

| 文档 | 旧仓库路径（git 历史可查） | Hub 权威位置 |
|---|---|---|
| <标题> | `docs/project/<目录>/<文件>.md` | `project/<目录>/<文件>.md` |
```

约束：每篇迁移文档一行；`旧仓库路径` 与 `Hub 路径` 都写全（含相对子目录）；若有不能迁的文件（如 `evidence/**` JSON），单列「留在仓库的配套文件」一节说明原因。

### 4.4 Hub 知识库入口页模板（T4 建）

```markdown
# <项目名> 文档入口

仓库入口：`docs/README.md`（架构 / 协作指引 / Runtime / 工程 / 术语等代码相关权威页）

## 本知识库（Hub 权威页）
- `founders-letter.md` — 创始人来信
- `environment.md` — 环境与工作区
- `project/static-reviews/README.md` — 静态 review 记录
- `project/trials/README.md` — 试跑记录

## 项目约定
- Hub 项目 Playbook（`playbook_read`）
- 项目白板 `project.board.jsonl`
```

## 5. 同步触发与漂移检查

### 5.1 新文档放哪（判定顺序）

1. **跟代码直接相关？**（改代码就要跟着改、或描述代码现在的行为）→ **仓库**，随代码同 PR 更新。
2. **项目运行约定 / 需求 / 概念 / 方法论 / 理念 / 记录？** → **Hub**（知识库文件、项目 Playbook 或白板）。
3. **两者都有？** → **正文放 Hub**，仓库只放「代码直接相关部分」并互链；不复制整篇。
4. 例：新写「如何排查发布失败」→ 仓库 `docs/engineering/runbook.md` / `release.md`；新写「下一阶段目标」→ Hub 项目知识库（不要写进仓库）；新写「本地怎么起 worktree」→ Hub `environment.md`（工具链细节链 `ci.md`）；新写「今天某次试跑的结论」→ Hub `project/trials/`；新写「某模块接口约束」→ 仓库 `docs/architecture.md`。

### 5.2 何时触发同步

| 改动 | 必须同步的地方 | 同一批 / 同一 PR |
|---|---|---|
| 改代码行为（架构、协议、权限、工具、Runtime、检查/发布脚本） | 对应仓库权威页（§2 表） | 同 PR |
| 改提示词 / 内置 skill / Persona | `docs/collaboration.md`（及 `prompt_v10_docs_test.go` 相关锚点） | 同 PR |
| 改需求 / 概念 / 方法论 / 阶段目标 / 共识 | 对应 Hub 权威页 | 由 CoS / 对应 Track 更新，仓库指针不变 |
| 改 Playbook / Track / 六个词 | **Hub 项目 Playbook**（CoS `playbook_update`）；仓库指针页不需要改 | 由 CoS 执行；Leader 只提交文案 |
| 改环境 / 本地约定 / 常用命令 | Hub `environment.md` | — |
| 改工具链版本（Go / Node / pnpm / sqlite3 / umask） | 仓库 `docs/engineering/ci.md`；Hub `environment.md` 不重抄版本，只链过去 | 同 PR |
| 新增 / 迁移 / 删除文档 | `docs/README.md` 或 Hub 索引；移出项追加 `docs/history.md` | 同一批迁移提交 |
| 改项目白板 | `project.board.jsonl`（不镜像到仓库） | — |

### 5.3 漂移检查清单（落地测试：`internal/domain/agents/docs_ia_test.go`）

检查对象与判据（全部要能脚本化 / 测试化）。第 1–4 条由 `internal/domain/agents/docs_ia_test.go` 自动检查，跑 `go test ./internal/domain/agents -run 'TestDocsIA' -count=1`：

1. **仓库内部相对链接 0 broken**：扫描所有 `*.md`（排除代码块内与 Hub 运行时路径如 `/projects/...`）的 `[text](target)`，`#` 锚点、`http(s)://`、`mailto:` 跳过，相对路径目标必须存在。
2. **`docs/README.md` 列出的项目 skill 与 `.agents/skills/*/SKILL.md` 实际目录一致**：README 中列出的名字集合 == `ls .agents/skills` 的 8 个目录名集合。
3. **迁移文档在仓库只允许指针 / 索引，不得留正文**：§3 表中「改指针」的每个仓库路径，文件仍存在（或按表改成索引）但不超过短指针 / 索引的判据（例如：指针页除标题/说明/链接外不含正文段落；不出现迁移前正文的独有长段落）。至少断言：`docs/project/static-reviews/` 与 `docs/project/trials/` 下除 `README.md` 外没有 `*.md`；`FOUNDERS-LETTER.md` 仍是指针页（< 1500 字节且含「Hub 项目知识库」），而 `docs/concepts.md`、`docs/project/{strategy,agent-as-user,prd}.md` 已删除（不存在）；`docs/project/trials/evidence/` 仍保留 14 个证据 JSON。
4. **Playbook 单一源**：仓库 `docs/project/playbook.md` 是指针页（含「Hub 项目 Playbook」且不再含六个二级标题正文）；`prompt_v10_docs_test.go` 的 Rollup 锚点仍在 `docs/glossary.md` 保留。
5. **Hub 侧（人工 / `kb_read` 读回检查）**：迁移文档可读回、Hub 索引列出的每个路径 `kb_read` 成功、`environment.md` 不重复 `ci.md` 的工具链正文。

### 5.4 需要同步调整的测试 / 工具（T3 执行）

| 位置 | 现状（证据） | T3 应改成 |
|---|---|---|
| `internal/domain/agents/prompt_v10_docs_test.go:24-54` `TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook` | 同时读 `docs/project/playbook.md`（`:34`）与 `docs/glossary.md`（`:33`），要求两边都含 `task-by-task status`、`验收 Rollup`、`acceptance Rollup`；要求 playbook 含 `日常 Rollup 默认按任务状态`、glossary 含 `默认是任务逐项状态` | `docs/glossary.md` 仍保留原 Rollup 锚点断言（`默认是任务逐项状态` 等）；对 `docs/project/playbook.md` **不再要求正文锚点**，改为断言它是指针页（指向 Hub 项目 Playbook、无旧结论式 Rollup 文案即可），保持其余行为不变 |
| `internal/domain/agents/prompt_v10_docs_test.go:56-83` `TestRepoPlaybookSixSectionsAndRepoPractices` | 要求仓库 playbook 含按顺序的 `## Track`/`## Frame`/`## Brief`/`## Handback`/`## Rollup`/`## Proposal` 六节，以及 `ship-change`、`scripts/dev/task-new.sh`、`make check`、`make e2e`、`make verify`、`合并`、`发布`、`release.md`、`机械改动`、`不派复核人` 等仓库实践字符串 | 不再要求仓库 playbook 是全文；改为断言仓库 `docs/project/playbook.md` 是短指针页且指向 Hub 项目 Playbook（可保留「不含 starter 占位文本」断言）；仓库实践类断言按需移除或改为对 `docs/README.md` / `AGENTS.md` 等仓库权威页的锚点，避免把 Playbook 正文绑回仓库 |
| `scripts/livecheck/main.go:32` `repoPlaybookPath = "docs/project/playbook.md"`、`scripts/livecheck/playbook.go`、`check.go:175-231` `evaluatePlaybook`、`sync.go:169-250` `playbook-payload` | 把仓库 playbook 当 canonical 全文：要求 live 正文与仓库文本逐行相等、provenance（`source_path`/`source_commit`/`source_sha256`/`playbook_version`/`synced_at`）齐全、H1 版本 `（vX.Y）` 与 provenance 一致 | 不再把仓库 playbook 当 canonical 全文：按「Hub 项目 Playbook 为唯一权威源」调整（例如 repo playbook 只作为指针 / 版本线索；live 侧校验存在且可读、按新约定校验版本或 provenance，不要求 repo 全文相等），保持 skill 对齐、docs 锚点检查等其它行为不变；同步更新 `scripts/livecheck/livecheck_test.go` 与 `review_fixes_test.go` 中依赖旧假设的用例 |
| `docs/glossary.md` | `docs/glossary.md:19` 指向 `docs/project/playbook.md`；`:33` 被测试读取 | 留仓库，不改正文术语；链接仍指仓库指针页即可（指针页再指向 Hub Playbook），测试锚点保留 |

## 6. 当前已知问题 / 待办（承接 `docs/doc-inventory.md`）

| 编号（inventory） | 问题 | 证据 | 归属 |
|---|---|---|---|
| 漂移 1 | 仓库 playbook v5.0（7 条旧 Track）vs Hub Playbook（8 条 Track）并存；两边各自写「以仓库为准」；Hub Playbook 无 `（vX.Y）`/provenance | `docs/project/playbook.md:1,9-17,98`；`playbook_read` 末句「当前以仓库 `docs/project/playbook.md` …为准」；`playbook_read` H1 无版本号 | T3 改仓库指针 + 调整测试/livecheck；T4 / CoS 更新 Hub Playbook 文案（删末句旧指向、按约定补版本 / provenance）；T5 加「Playbook 单一源」检查 |
| 漂移 2 | `docs/README.md:7` 列 4 个 skill，实际 8 个 | `docs/README.md:7`；`ls .agents/skills` 8 个目录；`AGENTS.md:23-28` 也只列 4 个入口 skill | T3（`docs/README.md` 列全 8 个；`AGENTS.md` 保持入口表或注明「全部 8 个见 docs/README」）；T5 加 skill 覆盖检查 |
| 漂移 3 | Hub 项目知识库没有文档入口 / 索引 | `kb_context` 只返回 `project.board.jsonl`、`environment.md`；`kb_read("README.md")` → `NOT_FOUND` | T4（新建 Hub 知识库入口 / 索引，模板见 §4.4） |
| 漂移 4 | `docs/project/playbook.md` 与 `docs/glossary.md` 被测试 / livecheck 当 canonical 读取 | `prompt_v10_docs_test.go:34,57`；`scripts/livecheck/main.go:32`、`check.go:175-231` | T3（按 §5.4 调整） |
| 漂移 5 | 待迁移文档被 README / concepts / FOUNDERS-LETTER / glossary / static-reviews / trials 多处互链 | `README.md:7,13-18`；`docs/concepts.md:7`；`FOUNDERS-LETTER.md:3`；`docs/glossary.md:3,19`；`docs/README.md:10-17,33-41` | T3 / T4 迁移时一并改链接；T5 链接检查兜底 |
| 漂移 6 | Hub `environment.md` 工具链段与仓库 `docs/engineering/ci.md` 近乎重复 | Hub `environment.md`「工具链与一次性准备」vs `docs/engineering/ci.md:11-20` | T4 校订 `environment.md`：保留运行约定，工具链细节改为指向 `docs/engineering/ci.md`，不重抄版本 |
| 漂移 7 | `.agents/skills/in-your-own-word/SKILL.md` frontmatter `name: in-your-own-words` 与目录名不一致 | `.agents/skills/in-your-own-word/SKILL.md:2` | **后续单独小修**（不在 #18 的 `docs/**` 文档体系范围；由项目文档与信息架构 Track 或任一 Leader 单开微改；若 T3 改 `docs/README.md` 列 skill 时按目录名 `in-your-own-word` 写） |
| 漂移 8 | Hub 白板 `project.board.jsonl` 过期事实（目标「待 Boss 确认」、HEAD `fb0ca26` / 16 open issues、待定项）且整段复制 Playbook 的 8 条 Track | 白板节点 `n0d12`、`n0cc3`、`nba83`、`na6d1` | T4 更新白板为入口 / 索引：目标定稿、去重 Track 正文（只链 Playbook）、更新 HEAD / 待定项、加文档入口 |
| 漂移 9 | 链接扫描 2 处命中均为非真实断链（prd 代码块伪链接、trial 中 Hub 运行时路径） | `docs/project/prd.md:1232`；`docs/project/trials/2026-12-27-t1.md` | T5 文档检查脚本排除代码块与 `/projects/...` Hub 运行时路径（或把试跑内 Hub 链接标注为非仓库链接） |
| 已核对一致 | 9 个内置 skill、72 个 MCP 工具、114 条全局 review 发现、trials evidence 目录存在 | 见 `docs/doc-inventory.md` §6 末 | 无需处理 |

## 怎么改本页

本页随文档体系演进：新主题加入 §2、新迁移加入 §3、新检查加入 §5.3；改这里时同步 `docs/doc-inventory.md` 的对应漂移项状态与 `docs/README.md` 入口（本页在 `docs/README.md`「我要理解系统」或入口区列出）。
