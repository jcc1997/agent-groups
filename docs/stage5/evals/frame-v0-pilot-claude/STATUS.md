# STATUS — archived old version `frame-v0-pilot-claude` (16-run Claude 版)

- 状态：**archived / superseded**（2026-12-17）。原计划 16 runs（k=2 × 4 tasks × 2 arms，Claude Haiku 默认 effort），后按 boss/lead 缩减指示停止；**5 个完成 runs 保留为旧版 artifact，不混入 slim/subq 分析**。
- 预注册 manifest：`manifest.json` sha `19de7f8f4575e11022d330676ef12e5541db3fa99bbbc1b3a535d68b5a038e7b`（HEAD 09215d9，prompt-v6，6 skills，binary `d462b52b…`）；`rubric.md` 为旧版（含 codex judge 配置，已废弃）；`rubric-rev2.md` 为判分前临时修订草稿。
- 完成 runs（default effort，非 low）：`t4-note` C0 r1 / P r1 / C0 r2 / P r2（ok）；`t1-ui-bar` C0 r1（ok，80.8s/824 字/$0.012）；5 个合计约 $0.025。`t1-ui-bar` P r1 在 stop 时被中止（无 run.json，已清理，不计样本）；其余未跑。
- 未做 Judge（codex judge 路线被 boss 停止；只发生过 3 次 PONG 探针，见后续 manifest 披露）；本版无 verdict/软分。
- 证据：`runs/`（5 completed + `_void/` 若有）、`manifest.json`、`rubric.md`、`rubric-rev2.md`、`sealed/`、`tasks/`、`fixtures/`；tmp `/tmp/ag-frame-v0-claude/run-*`（部分被后续版本共用留存）。
