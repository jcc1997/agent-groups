# 历史资料（git 归档）

2026-12-18 正式进入自举后，阶段性过程、审阅、评测与路线资料从 `main` 工作树移除（**只移文档，不删代码/测试/运行数据**），避免新 leader/复核人被过期计划与历史快照误导。资料完整保留在 git 历史，需要追溯时查阅：

| 已移出工作树 | 内容 | 查看方式 |
|---|---|---|
| `docs/stage5/**` | M8–M14 里程碑记录、验收/审阅包、Frame v0 评测归档与素材 | `git show a4bb3f0:docs/stage5/README.md`；`git log --all -- docs/stage5` |
| `docs/engineering/architecture-review.md` | 2026-12-18 持续迭代架构评审初稿（基线 `251c1c3`） | `git show a4bb3f0:docs/engineering/architecture-review.md` |
| `docs/release-notes/v1.0.0.md` | v1.0.0 发布说明（2026-12-17） | `git show a4bb3f0:docs/release-notes/v1.0.0.md` |
| `ROADMAP.md` | Stage 1–4 路线与决策日志 | `git show a4bb3f0:ROADMAP.md` |

- `a4bb3f0` 是移除前的最后完整文档快照；当前行为以代码、可运行测试、`docs/architecture.md`、`docs/collaboration.md`、`docs/runtime.md` 与 `CHANGELOG.md` 为准。
- 历史里程碑/评测**不是当前合同**；如某条结论仍有价值，由项目团队提炼成当前指引（Playbook / project knowledge / 项目级 skill）后保留，而不是继续挂整包历史链接。
- 当前运营与自举入口：[`docs/README.md`](README.md)、[`CHANGELOG.md`](../CHANGELOG.md)、[`docs/engineering/self-bootstrap-case.md`](engineering/self-bootstrap-case.md)、[`docs/engineering/leader-work-evaluation.md`](engineering/leader-work-evaluation.md)。
