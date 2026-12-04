# MVP 证据索引

## 运行记录

- `runs/full-202611270102/`：3 需求完整流程（404 分钟，3/3 关闭，1 次打回）。
- `runs/complex-202611260236/`：首版完整流程基线（118 分钟）。
- `runs/curator-smoke-20261127/`：curator/记忆注入单需求验证（63 分钟）。

## 报告

- `docs/report-full-run-202611270102.md`：完整跑批对比报告。
- `docs/report-curator-smoke-20261127.md`：curator smoke 检查点。
- `docs/mvp-report.md`：M7 端到端验收报告。
- `docs/design-memory.md`：记忆/curator 设计。
- `docs/prompt-review.md`：当前提示词与 skill 评审快照。

## 指标

```bash
bash scripts/run-node.sh scripts/run-metrics.mjs runs/full-202611270102
bash scripts/run-node.sh scripts/run-metrics.mjs runs/curator-smoke-20261127
bash scripts/run-node.sh scripts/checkpoint-report.mjs --home ~/.ag-runs/<run>
```

## 测试

```bash
bash scripts/test-all.sh
```

最近结果：driver 22/22、agent 17/17、M0 7/7、M2 14/14、M3 14/14、M5 39/39、M4 20/20、M1 API 10/10、web 构建通过。
