# 文档索引

这个仓库既是产品，也是一个用 Hub 开发 Hub 的项目。先看你要什么，再找文档。**文档放哪、怎么互链、怎么同步**见 [文档分工与信息架构](information-architecture.md)；当前全文档空间盘点见 [全文档空间盘点清单（2026-12-30）](doc-governance-2026-12-30.md)（[文档现状地图](doc-inventory.md) 是 #18 的历史快照）。

## 从这里开始

- 人和 Agent 都从 [AGENTS.md](../AGENTS.md) 开始，照里面列出的 skill 做。
- 本项目的 Playbook（六个词在本项目里怎么写）以 **Hub 项目 Playbook** 为唯一权威源；仓库 [docs/project/playbook.md](project/playbook.md) 只是指针页。
- 需求 / 概念 / 方法论 / 记录已迁入 Hub 项目知识库，仓库对应路径只保留短指针或索引（见「已迁入 Hub 的文档」）；其中原 `concepts.md`、`project/prd.md`、`project/strategy.md`、`project/agent-as-user.md` 连同 Hub 页已于 2026-12-30 过期删除，仓库指针页已删（见 [历史资料](history.md)）。
- 仓库原有的已移出工作树的历史资料只在 [历史资料](history.md) 留索引。

## 仓库权威页（代码相关，随代码在同一个 PR 更新）

| 文档 | 看什么 |
|---|---|
| [架构](architecture.md) | Hub 与 Node、数据、权限、MCP 工具 |
| [UI 语言](ui/README.md) | Web UI 的 tokens（与 `web/src/styles` 同源）、设计原则与交付前 checklist |
| [协作指引](collaboration.md) | 提示词分层、Persona、内置 skill、权限 |
| [内置 skill 索引](skills.md) | 9 个内置 skill 的角色、触发、职责与关键工具、源文件、默认选中与生效方式 |
| [角色手册（CoS / Leader / Niuma）](project/agent-as-user/role-handbook.md) | 三个角色的职责边界、System Prompt 5 层、默认 skill、工具权限边界与停止前检查 |
| [Runtime](runtime.md)、[接入标准](runtime-integration-standard.md) | 各 Runtime 的现状和准入要求 |
| [术语](glossary.md) | 每个术语是什么、谁会看到。意思由 Hub 定，具体写什么由项目的 Playbook 定 |
| [验证入口](engineering/ci.md) | 各项检查覆盖什么、不同改动要加跑什么；工具链版本以这里为准 |
| [知识/验收文档的图片证据](engineering/image-evidence.md) | 用 `image_upload` 上传截图、在文档里写 `![alt](/api/v1/images/<id>)`、按文档引用授权与图片池限制 |
| [前端测试分层与去重（#68 T3）](engineering/frontend-test-strategy.md) | jsdom vs 浏览器边界；15 组 Vitest↔Playwright 重叠候选的决定与文件级迁移清单 |
| [发布、回退和事故](engineering/release.md) | 合并之后怎么上线（发布火车）、回退与事故、发布检查表与真实 runtime 证据检查点；**逐版本发布记录归 Hub 项目知识库 `operations/releases/**`** |
| [运维 runbook](engineering/runbook.md) | 干净主机安装、凭据注入、Caddy/TLS、备份恢复、升级回滚、节点升级、卸载与数据保留 |
| [文档分工与信息架构](information-architecture.md) | 仓库与 Hub 的分工原则、唯一权威位置表、迁移映射、指针模板、同步与漂移检查 |
| [全文档空间盘点清单（2026-12-30）](doc-governance-2026-12-30.md) | 全文档空间（仓库 docs / 根文档 / skills / Hub 知识库）逐项现状、处置建议、关键发现与发布管理收口（#84） |
| [文档现状地图](doc-inventory.md) | 历史快照：全部文档的逐项盘点、处置建议与漂移证据（#18 T1，不再更新） |
| [历史资料](history.md) | 已移出工作树的文档、迁入 Hub 的文档与阶段记录（git 历史可查） |
| [安全说明](../SECURITY.md) | 安全边界与报告方式 |

## 测试与工程说明

- [架构边界测试](../test/architecture/README.md)
- [Runtime 契约](../internal/runtime/testdata/conformance/README.md)
- [分布式 flow 验收](../test/distributed/README.md)
- [试跑 harness](../test/trials/README.md)
- [E2E 假运行时剧本](../test/e2e/scripts/README.md)
- [Frame v0 评测（历史）](../test/eval/frame-v0/README.md)
- [OpenCode 常驻探针（历史）](../test/spike/opencode-persistent/README.md)
- [前端单测](../web/test/README.md)
- [验收预览](../deploy/preview/README.md)
- [DSH 插件](../plugins/dsh/README.md)
- [Brief 模板](../scripts/dev/brief-template.md)、[每个 task 的公共规则](../scripts/dev/common.md)

## 项目 skill（`.agents/skills/`，共 8 个）

| skill | 用途 |
|---|---|
| [`bootstrap`](../.agents/skills/bootstrap/SKILL.md) | 第一次接手这个项目 |
| [`ship-change`](../.agents/skills/ship-change/SKILL.md) | 改代码或文档，直到合并 |
| [`feature-acceptance`](../.agents/skills/feature-acceptance/SKILL.md) | 完整的结果交给 Boss 验收 |
| [`ui`](../.agents/skills/ui/SKILL.md) | 改 UI / 写页面的项目 UI 约定 |
| [`clarify-before-acting`](../.agents/skills/clarify-before-acting/SKILL.md) | 用户表述不清时先确认理解 |
| [`decision-first`](../.agents/skills/decision-first/SKILL.md) | 能推断就给出决定并说明假设 |
| [`in-your-own-word`](../.agents/skills/in-your-own-word/SKILL.md) | 复述自己理解的目标与问题 |
| [`layout-explains-itself`](../.agents/skills/layout-explains-itself/SKILL.md) | 让布局和层级自己解释，少写多余标签 |

## 已迁入 Hub 的文档（仓库只留指针 / 索引）

正文在 Hub 项目知识库（projectId `proj_20261229T033520_b48461a7`，用 `kb_read` 读）；仓库原路径保留短指针或索引。

| 文档 | 仓库指针 / 索引 | Hub 权威位置 |
|---|---|---|
| 创始人来信 | [FOUNDERS-LETTER.md](../FOUNDERS-LETTER.md) | Hub 项目知识库 `founders-letter.md` |
| 静态 review 记录（10 篇） | [docs/project/static-reviews/README.md](project/static-reviews/README.md) | Hub 项目知识库 `project/static-reviews/**` |
| 试跑记录（7 篇 + README） | [docs/project/trials/README.md](project/trials/README.md) | Hub 项目知识库 `project/trials/**`（证据 JSON 留仓库 `docs/project/trials/evidence/**`） |
| Playbook | [docs/project/playbook.md](project/playbook.md) | **Hub 项目 Playbook**（`playbook_read` / `project_read`，唯一权威源） |
