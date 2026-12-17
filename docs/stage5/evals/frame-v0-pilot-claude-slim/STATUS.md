# STATUS — archived old version `frame-v0-pilot-claude-slim` (Claude low-effort slim 6-run)

- 状态：**archived / superseded**（2026-12-17）。按 HOLD 停止后改走 opencode-go SubQ；**唯一完成的 1 个 run（`t4-note__C0__r1` low-effort）保留为旧版 artifact，不混入 subq 分析**。
- 预注册 manifest：`manifest.json` sha `4142ee795af0a70c34d3a2716503479990992a07b860212638877e40f95b4628`；author Claude Haiku + `--effort low`（wrapper `/tmp/ag-frame-v0-claude/claude-low` 经 CLAUDE_BIN，invocation 证据 `claude-effort-invocations.txt`：`exec: claude --effort low`）；binary `d462b52b…`/HEAD 09215d9/prompt-v6/6 skills。
- 完成：`t4-note__C0__r1` ok（10.4s，38 字，cost $0.00264，tool platform room_say；hard 未正式出表但 H9 pass、无错误）；其余 5 个未启动（HOLD）。
- 证据：`runs/t4-note__C0__r1/`、`manifest.json`、`rubric.md`、`sealed/mapping.json`、`judgments/` 模板、`tasks/`、`fixtures/`；tmp `/tmp/ag-frame-v0-claude/run-t4-note-C0-r1-*`（另见 `claude-low-invocations.log`）。
