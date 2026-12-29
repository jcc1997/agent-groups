# 真实试跑记录索引

> 正文已迁入 Hub 项目知识库 `project/trials/`；本页只是索引，不再保留正文。规则见 [文档分工与信息架构](../../information-architecture.md) §3。

| 文档 | 旧仓库路径（git 历史可查） | Hub 权威位置 |
|---|---|---|
| 真实试跑记录（README） | `docs/project/trials/README.md` | `project/trials/README.md` |
| T1 真实试跑记录 — 给 CoS 一个模糊的想法（2026-12-27） | `docs/project/trials/2026-12-27-t1.md` | `project/trials/2026-12-27-t1.md` |
| T2 真实试跑记录 — 故意让一份 Frame 写得含糊（2026-12-27） | `docs/project/trials/2026-12-27-t2.md` | `project/trials/2026-12-27-t2.md` |
| T3 真实试跑记录 — 两个项目、四个 issue 全流程（2026-12-27） | `docs/project/trials/2026-12-27-t3.md` | `project/trials/2026-12-27-t3.md` |
| T1 / T2 重跑记录 — 候选版本 `78dfd407`（2026-12-28） | `docs/project/trials/2026-12-28-t1-t2-rerun.md` | `project/trials/2026-12-28-t1-t2-rerun.md` |
| T3 重跑记录 — 候选版本 `78dfd407`（2026-12-28） | `docs/project/trials/2026-12-28-t3-rerun.md` | `project/trials/2026-12-28-t3-rerun.md` |
| T4 真实试跑记录 — 中途在 CoS Chat 改方向（2026-12-28） | `docs/project/trials/2026-12-28-t4.md` | `project/trials/2026-12-28-t4.md` |
| T5 检查记录 — 对照 PRD 4.14 / 8.9 逐条检查 T1–T4（2026-12-28） | `docs/project/trials/2026-12-28-t5.md` | `project/trials/2026-12-28-t5.md` |

## 留在仓库的配套文件

- **证据 JSON 留仓库（阻塞项）**：`docs/project/trials/evidence/**`（14 个 JSON，4 个目录：`t1-rerun-20261228/`、`t2-rerun-20261228/`、`t3-rerun-20261228/`、`t4-attempt1-20261228/`）。Hub 知识库 `kb_write` 仅收 `.md` / `.markdown`，无法迁入；因此保留在仓库原路径，不在 Hub 另放副本。
- **试跑 harness 说明**见仓库 [`test/trials/README.md`](../../../test/trials/README.md)；新试跑用 `node test/trials/run-trial.mjs --id <id> --out <dir> ... -- <driver>`。
