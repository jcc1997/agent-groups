# STATUS — archived old version `frame-v0` (opencode-free 首批)

- 状态：**archived / superseded**（2026-12-17）。保留原样作旧版 artifact，**不混入后续 slim/subq 分析**。
- 预注册 manifest：`manifest.json` sha256 `0be10508815db6443c4f63781a1f8521e9f29ac825b7a5d41af3eb3e83da8c1c`；binary `/tmp/ag-frame-v0/bin/agent-groups` sha256 `df322a49…`（HEAD 78b639a，prompt-v5，默认 5 skills）。
- 执行结果：16 runs 尝试 → **4 valid**（仅 t4-note C0/P r1/r2；hard 子集全 pass）+ **12 infra_error `provider.quota`**（t1/t2/t3 全部；opencode/*-free 日额度耗尽，18:17 起；不换模型/不补跑）。H1/H3/H4 N/A（leader-only）。
- 盲评：按当时（被后续指令取代的）协议尝试 T4 两对 4 次 `opencode/mimo-v2.6-flash-free` judge 调用，全部 `provider.quota`（`judgments/raw/` 原始 JSONL）；0/8 完整 → judging limited；无软分。
- 裁决：`inconclusive`（judging limited + 核心场景被 quota 阻塞；非 promote/reject）。
- 证据：`runs/`（4 valid + 12 infra）、`checks/`（hard.csv/hard-notes/manual-review）、`manifest.json`/`manifest.sha256`、`rubric.md`、`judging/`、`judgments/`；tmp 原始目录 `/tmp/ag-frame-v0/`。
- 后续版本：`../frame-v0-pilot-claude/`（16-run Claude，5 个 default-effort runs 后停）、`../frame-v0-pilot-claude-slim/`（Claude low-effort，1 run 后 hold）、`../frame-v0-pilot-subq/`（最终缩减版 provisional pilot）。
