# 真实试跑记录（`docs/project/trials/`）

这里保存真实模型/运行时试跑的**结论记录**和可提交的脱敏证据摘要：

- `2026-12-27-t1.md` / `2026-12-27-t2.md` / `2026-12-27-t3.md`：历史试跑记录（当时驱动脚本与
  临时根在 `/tmp`，见静态 review ENG-10 / A-5；不修改历史记录，也不伪造补档）。
- 候选版本 `78dfd407`（2026-12-28）重跑：
  - `2026-12-28-t1-t2-rerun.md`（T1/T2；证据 `evidence/t1-rerun-20261228/`、`evidence/t2-rerun-20261228/`）
  - `2026-12-28-t3-rerun.md`（T3 通过；证据 `evidence/t3-rerun-20261228/`）
  - `2026-12-28-t4.md`（T4 通过；证据 `evidence/t4-attempt1-20261228/`）
  - `2026-12-28-t5.md`（对照 4.14 / 8.9 的逐条检查与 Boss 决策项）
- 新试跑请用仓库内 harness：`node test/trials/run-trial.mjs --id <id> --out <dir> ... -- <driver>`，
  说明见 [`test/trials/README.md`](../../../test/trials/README.md)。

## 归档约定

- 每次尝试生成 `manifest.json`（commit SHA、binary sha256、模型/runtime、开始/结束时间、结果/
  耗时/token 摘要、清理/归档记录）；归档目录建议放在 `docs/project/trials/evidence/<trial-id>/`，
  只提交脱敏后的 `manifest.json`、`archive-manifest.json` 和小日志/结果摘要。
- **不要提交**：Hub/Node DB、workspace、per-agent home、`.credentials.yaml`、`auth.json`、
  `credentials*`、token/API key、带 URL token 的日志；`test/trials/lib.mjs` 默认拒绝这些文件/字段
  并脱敏文本。
- 临时根（含 DB/workspace/agent home）默认在 `/tmp` 或显式 `--scratch-root` 下创建为 0700，并在
  成功/失败/中断后自动清理；只有显式 `--keep-temp` 才保留（仍会先脱敏）。
- 凭据只经环境变量注入（例如 `OPENCODE_API_KEY`），不读、不打印、不落盘；真实试跑只记录 token
  消耗与耗时，不统计金额（Boss 口径）。
