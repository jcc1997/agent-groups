# 历史资料（git 归档）

2026-12-18 正式进入自举后，阶段性过程、审阅、评测与路线资料从 `main` 工作树移除（**只移文档，不删代码/测试/运行数据**），避免新 leader/复核人被过期计划与历史快照误导。资料完整保留在 git 历史，需要追溯时查阅：

| 已移出工作树 | 内容 | 查看方式 |
|---|---|---|
| `docs/stage5/**` | M8–M14 里程碑记录、验收/审阅包、Frame v0 评测归档与素材 | `git show a4bb3f0:docs/stage5/README.md`；`git log --all -- docs/stage5` |
| `docs/engineering/architecture-review.md` | 2026-12-18 持续迭代架构评审初稿（基线 `251c1c3`） | `git show a4bb3f0:docs/engineering/architecture-review.md` |
| `docs/release-notes/v1.0.0.md` | v1.0.0 发布说明（2026-12-17） | `git show a4bb3f0:docs/release-notes/v1.0.0.md` |
| `ROADMAP.md` | Stage 1–4 路线与决策日志 | `git show a4bb3f0:ROADMAP.md` |

## 2026-12-25 移出

目标从自举试验转为第一个可用版本，下列阶段记录移出工作树。移除前的快照是 `1bc0694`，用 `git show 1bc0694:<路径>` 查看。

| 已移出工作树 | 内容 | 仍有效的部分去了哪里 |
|---|---|---|
| `BIBLE.md` | 愿景、角色、Loop、首次接手与接棒实验 | 理念原在「方法论」（`concepts.md`，已过期删除），接手步骤在 `bootstrap` 和 `run-a-track` 两个 skill |
| `docs/engineering/lead-takeover-2026-12-20.md`、`lead-takeover-2-2026-12-20.md`、`lead-round3-2026-12-20.md` | 三次 Leader 接管与换手 | — |
| `docs/engineering/cp1-rereview-material-2026-12-20.md`、`cp1-recovery-2026-12-22.md`、`evidence/cp1-r3/` | CP1 复审材料、恢复指令与证据 | 同下，结论为未通过 |
| `docs/checkpoints/`（基线、CP1 与复审、检查点规则） | 对自举阶段的独立审视 | 独立验收原写进 PRD 的整体验收（`project/prd.md`，已过期删除）。方向审查 003 不在 `1bc0694` 里，用 `git show 11afa5e:docs/checkpoints/003-strategic-checkpoint.md` 查看 |
| `docs/engineering/bootstrap-watch.md` | CP1 值守与任务巡检 | 长检查的用法在 [ci.md](engineering/ci.md)，脚本仍在 `scripts/` |
| `docs/engineering/boss-interventions-2026-12-20.md`、`pending-prs-2026-12-20.md`、`bootstrap-review.md` | Boss 介入记录、待合并清单、首次接手推演 | — |
| `docs/engineering/hub-collaboration-frame.md`、`hub-flow-evolution-frame.md`、`leader-work-evaluation.md` | 协作问题调查、流程改动回看、Leader 评价 | 规则在 [Playbook](project/playbook.md) |

**Playbook v3.4 和更早的版本**：v4.0 起只写六个词，操作步骤移到 skill 和 [release.md](engineering/release.md)、[ci.md](engineering/ci.md)。旧版全文和版本记录用 `git show 2ae15b8:docs/project/playbook.md` 查看。

## 2026-12-25 清理不符合 restart 的旧文档

restart 设计（原 `project/prd.md`，2026-12-30 已过期删除）是当时的设计。下列 pre-restart 的旧重构、旧基线调查与旧使用手册移出工作树（**只移文档，不删代码/测试/运行数据**），避免误导后续模块。移除前的快照是 `3a036e5`，用 `git show 3a036e5:<路径>` 查看。

| 已移出工作树 | 内容 | 现在去哪里看 |
|---|---|---|
| `docs/boss-workspace/README.md`、`docs/boss-workspace/contracts.md`、`docs/boss-workspace/frame.md`、`docs/boss-workspace/handoff.md`、`docs/boss-workspace/letter.md`、`docs/boss-workspace/scenario.json` | 旧「Boss 工作台」重构 Frame | 已被 restart 设计（`project/prd.md`，已过期删除）取代 |
| `docs/engineering/delivery-deadlock-investigation.md`、`docs/engineering/delivery-recovery-plan-A.md`、`docs/engineering/delivery-semantics.md`、`docs/engineering/hub-node-dual-channel-design.md` | 投递语义、死锁调查、恢复方案与 Hub/Node 双向通信设计 | 当前行为以代码与测试为准 |
| `docs/engineering/self-bootstrap-case.md`、`docs/engineering/issue-ownership.md`、`docs/engineering/improvement-plan.md`、`docs/engineering/e2e-isolation.md` | 自举案例、issue 归属、质量整改计划与 E2E 隔离 | issue 归属规则以代码和现行 [architecture.md](architecture.md)、[collaboration.md](collaboration.md) 为准；E2E 隔离以 `test/e2e/` 为准 |
| `docs/future/README.md`、`docs/future/container-delivery.md`、`docs/future/plugin-system.md` | restart 范围之外的延后能力（容器交付、插件系统） | restart 范围外，延后 |
| `docs/guide/boss-usage.md`、`docs/guide/operator.md`、`docs/guide/troubleshooting.md`、`docs/guide/distributed-node.md`、`docs/guide/node-keep-awake.md`、`docs/guide/deploy.md`、`docs/guide/live-sync.md` | 按旧界面与旧部署写的使用/运维/部署手册 | 整体验收前按新界面重写 |
| `CHANGELOG.md` | restart 之前（PR #48）的旧版本变更记录 | git 历史可查 |

## 2026-12-29 迁入 Hub 项目知识库

按《[文档分工与信息架构](information-architecture.md)》§3 与 CoS 2026-12-29 决定：需求 / 概念 / 方法论 / 记录迁入 Hub 项目知识库（projectId `proj_20261229T033520_b48461a7`，`kb_read` 读）；仓库原路径只留短指针或索引，不留两份正文。迁移前快照为 `285657bc`（`git show 285657bc:<旧路径>` 可查）。

| 旧仓库路径 | Hub 权威位置 | 仓库现在 |
|---|---|---|
| `docs/concepts.md` | `concepts.md` | 已过期删除（2026-12-30，见下节） |
| `docs/project/strategy.md` | `project/strategy.md` | 已过期删除（2026-12-30，见下节） |
| `docs/project/agent-as-user.md` | `project/agent-as-user.md` | 已过期删除（2026-12-30，见下节） |
| `docs/project/prd.md` | `project/prd.md` | 已过期删除（2026-12-30，见下节） |
| `FOUNDERS-LETTER.md` | `founders-letter.md` | 短指针 |
| `docs/project/playbook.md` | **Hub 项目 Playbook**（`playbook_read`；唯一权威源） | 短指针 |
| `docs/project/static-reviews/2026-12-27-agent-surface.md` | `project/static-reviews/2026-12-27-agent-surface.md` | 已删除正文；见 `docs/project/static-reviews/README.md` 索引 |
| `docs/project/static-reviews/2026-12-27-global-review.md` | `project/static-reviews/2026-12-27-global-review.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/01-product.md` | `project/static-reviews/2026-12-27-global-sections/01-product.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/02-ui.md` | `project/static-reviews/2026-12-27-global-sections/02-ui.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/03-code-backend.md` | `project/static-reviews/2026-12-27-global-sections/03-code-backend.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/04-runtime-node.md` | `project/static-reviews/2026-12-27-global-sections/04-runtime-node.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/05-perf-security-reliability.md` | `project/static-reviews/2026-12-27-global-sections/05-perf-security-reliability.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/06-agent-user.md` | `project/static-reviews/2026-12-27-global-sections/06-agent-user.md` | 同上 |
| `docs/project/static-reviews/2026-12-27-global-sections/07-engineering.md` | `project/static-reviews/2026-12-27-global-sections/07-engineering.md` | 同上 |
| `docs/project/static-reviews/2026-12-28-architecture.md` | `project/static-reviews/2026-12-28-architecture.md` | 同上 |
| `docs/project/trials/README.md` | `project/trials/README.md` | 改为索引 |
| `docs/project/trials/2026-12-27-t1.md` | `project/trials/2026-12-27-t1.md` | 已删除正文；见 `docs/project/trials/README.md` 索引 |
| `docs/project/trials/2026-12-27-t2.md` | `project/trials/2026-12-27-t2.md` | 同上 |
| `docs/project/trials/2026-12-27-t3.md` | `project/trials/2026-12-27-t3.md` | 同上 |
| `docs/project/trials/2026-12-28-t1-t2-rerun.md` | `project/trials/2026-12-28-t1-t2-rerun.md` | 同上 |
| `docs/project/trials/2026-12-28-t3-rerun.md` | `project/trials/2026-12-28-t3-rerun.md` | 同上 |
| `docs/project/trials/2026-12-28-t4.md` | `project/trials/2026-12-28-t4.md` | 同上 |
| `docs/project/trials/2026-12-28-t5.md` | `project/trials/2026-12-28-t5.md` | 同上 |

留仓库未迁：`docs/project/trials/evidence/**`（14 个 JSON，知识库 `kb_write` 仅收 `.md` / `.markdown`；阻塞项已在索引注明）；`docs/glossary.md` 及所有代码相关文档（见 [文档分工与信息架构](information-architecture.md) §2–§3）。

## 2026-12-30 删除过期指针页（#84）

2026-12-30（#84 T3，CoS 决定）：Hub 项目知识库删除了 `project/prd.md`、`project/strategy.md`、`project/agent-as-user.md`、`concepts.md` 四篇（已过期），仓库对应的 4 个短指针页随之删除，不再留指向已删 Hub 页的链接。

| 已删除的仓库指针页 | 原 Hub 位置（同已删） | 说明 |
|---|---|---|
| `docs/concepts.md` | `concepts.md` | 已过期删除；历史在仓库与 Hub 知识库的 git 历史 |
| `docs/project/strategy.md` | `project/strategy.md` | 同上 |
| `docs/project/agent-as-user.md` | `project/agent-as-user.md` | 同上 |
| `docs/project/prd.md` | `project/prd.md` | 同上 |

仍在仓库的指针页：`FOUNDERS-LETTER.md`（Hub `founders-letter.md` 仍在）、`docs/project/playbook.md`（Hub 项目 Playbook）。

## 说明

- `a4bb3f0` 是 2026-12-18 移除前的最后完整文档快照；当前行为以代码、可运行测试、`docs/architecture.md`、`docs/collaboration.md`、`docs/runtime.md` 为准。
- 历史里程碑/评测**不是当前合同**；如某条结论仍有价值，由项目团队提炼成当前指引（Playbook / project knowledge / 项目级 skill）后保留，而不是继续挂整包历史链接。
- 当前入口：[文档索引](README.md)。
