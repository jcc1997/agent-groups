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
| `BIBLE.md` | 愿景、角色、Loop、首次接手与接棒实验 | 理念在[方法论](concepts.md)，接手步骤在 `bootstrap` 和 `run-a-track` 两个 skill |
| `docs/engineering/lead-takeover-2026-12-20.md`、`lead-takeover-2-2026-12-20.md`、`lead-round3-2026-12-20.md` | 三次 Leader 接管与换手 | — |
| `docs/engineering/cp1-rereview-material-2026-12-20.md`、`cp1-recovery-2026-12-22.md`、`evidence/cp1-r3/` | CP1 复审材料、恢复指令与证据 | 同下，结论为未通过 |
| `docs/checkpoints/`（基线、CP1 与复审、检查点规则） | 对自举阶段的独立审视 | 独立验收写进[本轮规划](project/plan.md)的整体验收。方向审查 003 不在 `1bc0694` 里，用 `git show 11afa5e:docs/checkpoints/003-strategic-checkpoint.md` 查看 |
| `docs/engineering/bootstrap-watch.md` | CP1 值守与任务巡检 | 长检查的用法在 [ci.md](engineering/ci.md)，脚本仍在 `scripts/` |
| `docs/engineering/boss-interventions-2026-12-20.md`、`pending-prs-2026-12-20.md`、`bootstrap-review.md` | Boss 介入记录、待合并清单、首次接手推演 | — |
| `docs/engineering/hub-collaboration-frame.md`、`hub-flow-evolution-frame.md`、`leader-work-evaluation.md` | 协作问题调查、流程改动回看、Leader 评价 | 规则在 [Playbook](project/playbook.md) |

**Playbook v3.4 和更早的版本**：v4.0 起只写六个词，操作步骤移到 skill 和 [release.md](engineering/release.md)、[ci.md](engineering/ci.md)。旧版全文和版本记录用 `git show 2ae15b8:docs/project/playbook.md` 查看。

## 说明

- `a4bb3f0` 是 2026-12-18 移除前的最后完整文档快照；当前行为以代码、可运行测试、`docs/architecture.md`、`docs/collaboration.md`、`docs/runtime.md` 与 `CHANGELOG.md` 为准。
- 历史里程碑/评测**不是当前合同**；如某条结论仍有价值，由项目团队提炼成当前指引（Playbook / project knowledge / 项目级 skill）后保留，而不是继续挂整包历史链接。
- 当前入口：[文档索引](README.md)、[CHANGELOG](../CHANGELOG.md)。
