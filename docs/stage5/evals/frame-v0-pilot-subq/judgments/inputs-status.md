# Blind inputs status（SubQ slim pilot）

- 可用（4 个；arm-A/arm-B 匿名，顺序 p1=A→B / p2=B→A）：
  - `case-02__p1.md`、`case-02__p2.md` — t3-review（C0/P 各 1 run 有效；mapping 见 `sealed/mapping.json`，密封不给 judge）
  - `case-03__p1.md`、`case-03__p2.md` — t4-note（C0/P 各 1 run 有效）
- 不可用（1 个 case）：
  - `case-01`（t1-ui-bar r1）— C0 与 P 两个 run 均 `infra_error`（`turn_timeout`: 240s 内无 `room_say` 回复；SubQ 在 T1 上生成过慢；证据在 `runs/t1-ui-bar__*/`，`runs/_void/` 另有 auth 失败 attempt1）。按预注册 ITT 排除，**不生成盲输入、不评分**。
- judge 输入均经脱敏：无 variant/persona/model/run_id/leader agent id；仅含任务上下文（boss 消息 + fixtures）、两臂可见回复、可观察工具/产物/成本、rubric 与输出 schema。
- 空白结果表：`judgments/result-template.md`；judge brief：`judgments/judge-brief.md`；汇总由 `node test/eval/frame-v0/run-judge.mjs --aggregate-only` 生成（本执行者不判分）。
