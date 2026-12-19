# 文档索引

[创始人来信](../FOUNDERS-LETTER.md) → [项目 Bible](../BIBLE.md) → [当前战略](strategy.md) → [战略检查点](checkpoints/README.md) · [CP0 基线](checkpoints/000-baseline.md)

Agent Groups 当前操作与工程文档入口。**历史里程碑、审阅包、评测归档、旧路线/评审初稿已移出工作树，见 [history.md](history.md)（git 历史可查）。**

## 使用与运维

| 文档 | 看什么 |
|---|---|
| [guide/boss-usage.md](guide/boss-usage.md) | Boss 使用手册：界面、团队、对话、卡片、验收、项目/知识库、设置 |
| [guide/operator.md](guide/operator.md) | 安装、运行、数据目录、token、配置、runtime 准备、自动 git、升级、日志 |
| [guide/deploy.md](guide/deploy.md) | 生产部署：43.153.79.19、Caddy 自动 TLS、GitHub Actions 发布、备份/回滚、公网直连 Node 验收 |
| [guide/live-sync.md](guide/live-sync.md) | 线上 platform skills / Playbook 同步与漂移校验（lead 执行；`scripts/livecheck`） |
| [guide/distributed-node.md](guide/distributed-node.md) | 把 Hub 与 Node 分开部署：TLS 反代、join、systemd/launchd、撤销 |
| [guide/node-keep-awake.md](guide/node-keep-awake.md) | macOS Node 内置 keep-awake（`caffeinate -i -s -w <pid>`）、不覆盖情况与验证 |
| [guide/troubleshooting.md](guide/troubleshooting.md) | 常见故障与排障；含“老板房尚未准备好”与数据清理注意 |

## 理解系统

| 文档 | 看什么 |
|---|---|
| [architecture.md](architecture.md) | 进程边界（Hub/Node/runtime）、数据目录、SQLite schema v9、rooms/tasks/acceptance、知识、MCP 69 工具、自动 git、安全与观测 |
| [collaboration.md](collaboration.md) | 固定 L0、prompt-v8、5 内置 persona、7 内置 skills / leader 默认 6、权限、`knowledge/boss/`、Playbook |
| [runtime.md](runtime.md) | 5 个 runtime 矩阵、隔离约定、OpenCode 常驻现状 |
| [runtime-integration-standard.md](runtime-integration-standard.md) | 新 runtime 准入标准（per-agent 常驻 driver；不接受 one-shot，不保留 fallback） |
| [glossary.md](glossary.md) | Agent 协作术语：Frame / Brief / Swarm / Handback / Rollup / Playbook |
| [future/README.md](future/README.md) | 延后能力：容器/镜像交付、能力插件系统（不属于当前范围） |

## 测试与质量

| 文档 | 看什么 |
|---|---|
| [engineering/improvement-plan.md](engineering/improvement-plan.md) | 质量整改任务、执行状态（W1/A1/G2/E1/N1/R1、SQLite/node-local 与 G3 本地验证入口已落地；G1 自动 CI 待做；follow-ups） |
| [engineering/ci.md](engineering/ci.md) | 本地验证入口（make check / test-web / test-contract / test-race / test-distributed / e2e / verify）：覆盖、依赖、参考耗时、跳过语义；G1 自动 CI 仍待做 |
| [engineering/e2e-isolation.md](engineering/e2e-isolation.md) | E1 浏览器隔离边界、清理规则、已知限制与后续 |
| [engineering/delivery-semantics.md](engineering/delivery-semantics.md) | N1 投递窗口、at-least-once 语义、已记录缺口（O1/O2/O3）与负责人裁决 |
| [../test/architecture/README.md](../test/architecture/README.md) | G2 架构依赖规则、允许项与已知假阴性 follow-ups |
| [../internal/runtime/testdata/conformance/README.md](../internal/runtime/testdata/conformance/README.md) | R1 五 Runtime 契约矩阵、证据来源与已知缺口 |
| [../web/test/README.md](../web/test/README.md) | W1 Vitest 单测层、隔离约定与运行方式 |

## 工程与自举

| 文档 | 看什么 |
|---|---|
| [engineering/playbook.md](engineering/playbook.md) | 项目运行手册：Leader 开工前 Playbook 验收、Frame / Brief / Swarm / Handback / Rollup、独立复核、合并与发布门禁 |
| [engineering/requirement-ownership.md](engineering/requirement-ownership.md) | 需求 owner 生命周期与 in-flight 保护：投影字段、认领/转移/释放权限、Boss 覆盖 API、审计、UI 状态与后续缺口 |
| [engineering/self-bootstrap-case.md](engineering/self-bootstrap-case.md) | 自举工作模式案例、平台缺陷清单、复核裁决与数据清理记录 |
| [engineering/leader-work-evaluation.md](engineering/leader-work-evaluation.md) | 判断 Hub 上 Leader 工作是否在期望中的七维标准、归因规则、证据方法与首轮观察记录 |

## 参与、安全与变更

- [CONTRIBUTING.md](../CONTRIBUTING.md)：开发环境、常用命令、测试与 PR 约定
- [SECURITY.md](../SECURITY.md)：安全报告、token/数据/运行时安全与已知边界
- [CHANGELOG.md](../CHANGELOG.md)：v1.0.0 与 2026-12-18 `v1.0.1-m14fix7` 生产 hotfix 摘要
- [AGENTS.md](../AGENTS.md)：仓库约定（基础设施 vs 协作指引、数据目录、runtime 标准）

## 历史资料

- [history.md](history.md)：已移出工作树的 Stage 5 记录、评测归档、架构评审初稿、v1.0.0 release notes 与旧 ROADMAP；说明如何从 git 历史查阅。
