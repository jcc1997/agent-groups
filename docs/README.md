# 文档索引（v1）

Agent Groups 的 v1 用户/贡献者文档入口。内部过程、里程碑证据与评测归档单独保留在 [stage5/](stage5/README.md)（不属于对外主文档）。

## 使用与运维

| 文档 | 看什么 |
|---|---|
| [guide/boss-usage.md](guide/boss-usage.md) | Boss 使用手册：界面、团队、对话、卡片、验收、项目/知识库、设置 |
| [guide/operator.md](guide/operator.md) | 安装、运行、数据目录、token、配置、runtime 准备、自动 git、升级、日志 |
| [guide/deploy.md](guide/deploy.md) | v1 生产部署：43.153.79.19、Caddy 自动 TLS、GitHub Actions 发布、备份/回滚、公网直连 Node 验收 |
| [guide/distributed-node.md](guide/distributed-node.md) | 把 Hub 与 Node 分开部署：TLS 反代、join、systemd/launchd、撤销 |
| [guide/node-keep-awake.md](guide/node-keep-awake.md) | macOS Node 内置 keep-awake（`caffeinate -i -s -w <pid>`）、不覆盖情况与验证 |
| [guide/troubleshooting.md](guide/troubleshooting.md) | 常见故障与排障入口 |

## 理解系统

| 文档 | 看什么 |
|---|---|
| [architecture.md](architecture.md) | 进程边界（Hub/Node/runtime）、数据目录、SQLite schema v9、rooms/tasks/acceptance、知识、MCP 65 工具、自动 git、安全与观测 |
| [collaboration.md](collaboration.md) | 固定 L0、prompt-v6、5 内置 persona、7 内置 skills / leader 默认 6、权限、`knowledge/boss/`、Playbook |
| [runtime.md](runtime.md) | 5 个 runtime 矩阵、隔离约定、OpenCode 常驻现状（M10 整改完成） |
| [runtime-integration-standard.md](runtime-integration-standard.md) | 新 runtime 准入标准（per-agent 常驻 driver；不接受 one-shot，不保留 fallback） |
| [glossary.md](glossary.md) | Agent 协作术语：Frame / Brief / Swarm / Handback / Rollup / Playbook |
| [future/README.md](future/README.md) | 延后能力：容器/镜像交付、能力插件系统（不属于 v1） |

## 测试与质量

| 文档 | 看什么 |
|---|---|
| [engineering/improvement-plan.md](engineering/improvement-plan.md) | 整改任务与验收口径；顶部 **2026-12-18 执行状态**（W1/A1/G2/E1/N1/R1 与 SQLite/node-local 已合入；G1/G3/W2/W3/R2–R4/A2/N2/N3 待做；follow-ups） |
| [engineering/e2e-isolation.md](engineering/e2e-isolation.md) | E1 浏览器隔离边界、清理规则、已知限制与后续 |
| [engineering/delivery-semantics.md](engineering/delivery-semantics.md) | N1 投递窗口、at-least-once 语义、已记录缺口（O1/O2/O3） |
| [../test/architecture/README.md](../test/architecture/README.md) | G2 架构依赖规则、允许项与已知假阴性 follow-ups |
| [../internal/runtime/testdata/conformance/README.md](../internal/runtime/testdata/conformance/README.md) | R1 五 Runtime 契约矩阵、证据来源与已知缺口 |
| [../web/test/README.md](../web/test/README.md) | W1 Vitest 单测层、隔离约定与运行方式 |
| [engineering/architecture-review.md](engineering/architecture-review.md) | 架构评审初稿（2026-12-18）；执行状态以上方整改计划为准 |

## 参与、安全与变更

- [项目运行手册 Playbook](engineering/playbook.md) · 需求、并行分工、工程验收、发布与回退
- [自举工作模式案例（2026-12-18）](engineering/self-bootstrap-case.md) · 后续自举时审查 Hub 是否引导 leader/niuma 按此模式工作，并发现平台缺陷的基准案例
- [Leader 工作评价 Frame](engineering/leader-work-evaluation.md) · 判断 Hub 上 leader 工作是否在期望中的七维标准、归因规则、证据方法与首轮观察记录

- [CONTRIBUTING.md](../CONTRIBUTING.md)：开发环境、常用命令、测试与 PR 约定
- [SECURITY.md](../SECURITY.md)：安全报告、token/数据/运行时安全与已知边界
- [CHANGELOG.md](../CHANGELOG.md)：v1.0.0 与 2026-12-18 `v1.0.1-m14fix7` 生产热修摘要
- [release-notes/v1.0.0.md](release-notes/v1.0.0.md)：v1.0.0 发布说明
- [AGENTS.md](../AGENTS.md)：仓库约定（基础设施 vs 协作指引、数据目录、runtime 标准）

## 内部过程与历史

- [持续迭代架构评审](engineering/architecture-review.md) · [整改任务与验收计划](engineering/improvement-plan.md)

- [stage5/README.md](stage5/README.md)：Stage 5 历史过程（M8–M13 完成与验收记录）；M14 自举自 2026-12-18 进行中，最新状态见 [self-bootstrap-case.md](engineering/self-bootstrap-case.md) 与 [leader-work-evaluation.md](engineering/leader-work-evaluation.md)；包含评测归档 [evals/](stage5/evals/frame-v0-pilot-subq/report.md)
- [stage5/m10-closeout.md](stage5/m10-closeout.md)：M10 收口记录（OpenCode 常驻整改完成判定、真实 smoke 证据与已知边界）
- [stage5/m12-acceptance.md](stage5/m12-acceptance.md)：M12 验收记录（发布流水线、公网 TLS、公网直连 Node、备份/回滚）
- [stage5/m13-release-acceptance.md](stage5/m13-release-acceptance.md)：M13 验收记录（v1.0.0 tag、GitHub Release、生产部署与最终门禁）
- [ROADMAP.md](../ROADMAP.md)：路线与决策日志（Stage 1–4 过程文档已按 M11 清理，历史可从 git 查阅）
- `docs/stage5/` 中的 M9 审阅包、人格/skill 文案与评测报告为内部资料；对外以本文档列表中的 v1 文档为准

> **M11 清理说明**：`mvp/`、`docs/stage1–4/`、`docs/changes/` 已删除；`docs/stage-extra/` 的有价值内容迁至 [future/](future/README.md)。`docs/stage5/` 与评测归档保留。旧链接若来自历史 discussion/issue，请在 git 历史中查看（`git log -- docs/stage3` 等）。
