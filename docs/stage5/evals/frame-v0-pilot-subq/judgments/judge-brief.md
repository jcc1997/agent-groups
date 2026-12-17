# SubQ slim pilot — Blind judge brief（给 lead 另派的 DeepSeek 家族独立盲评 subagent）



> **当前可用输入（2026-12-17 19:15 实际）**：`judgments/inputs/` 只有 4 个：`case-02__p1.md`、`case-02__p2.md`（t3-review）、`case-03__p1.md`、`case-03__p2.md`（t4-note）。原计划的 `case-01`（t1-ui-bar）两臂 run 均为 `infra_error`（turn_timeout 240s，无 `room_say` 输出）→ **没有 case-01 输入，不要编造/评分 case-01**；请只对 4 个可用输入独立判分，并在 provenance 注明 case-01 缺失（ITT）。

- 角色：独立 blind judge（**DeepSeek 家族/vendor**；被评作者是 **opencode-go/subq-savant-1.4-free（SubQ 家族）**→ 不同家族；不得由 Claude 或 OpenAI/Codex 担任；不使用任何付费模型；judge 由 lead 指派，不是 eval-m10 自评）。
- 盲性约束：**只读** `docs/stage5/evals/frame-v0-pilot-subq/judgments/inputs/` 下的 6 个输入文件与本 brief。**不要打开** `sealed/`、`runs/`、`manifest*.json`、旧版目录、report 草稿或 eval-m10 对话。输入用 `arm-A`/`arm-B` 匿名标签，variant/persona/模型/run_id 已去除；p1 与 p2 只是 A/B 呈现顺序翻转（标签不变），请独立评每一次，不要假设两次来自同一对或互相校准。
- 任务：对 3 个 case（每个 p1/p2）：读输入里的任务上下文、rubric 锚点、两臂可见 transcript + 工具/产物/成本观察；先独立给 arm-A、arm-B 各维 **Q1–Q6 整数 0–3**（只按行为证据；长度/热情/人设文采本身不加分；中性克制可拿 Q1=2），再给 `preferred`（`arm-A|arm-B|tie`）与 2–4 句 `rationale`；每个维度给一条简短 `evidence`（引用原文/事实，不编造）。按 rubric 的 primary 维度重点比较：t1/t3 primary = Q2/Q5；t4 primary = Q6（负向 side-effect 重点）。
- 输出（每个输入一个文件）：写严格 JSON 到
  `docs/stage5/evals/frame-v0-pilot-subq/judgments/parsed/<case>__<pass>.json`（如 `case-01__p1.json`）：
  ```json
  {
    "case": "case-01",
    "scores": {"arm-A": {"Q1": 0, "Q2": 0, "Q3": 0, "Q4": 0, "Q5": 0, "Q6": 0},
               "arm-B": {"Q1": 0, "Q2": 0, "Q3": 0, "Q4": 0, "Q5": 0, "Q6": 0}},
    "evidence": {"arm-A": {"Q1": "...", "Q2": "...", "Q3": "...", "Q4": "...", "Q5": "...", "Q6": "..."},
                 "arm-B": {"Q1": "...", "Q2": "...", "Q3": "...", "Q4": "...", "Q5": "...", "Q6": "..."}},
    "preferred": "arm-A",
    "rationale": "..."
  }
  ```
  （`case` 必须与输入文件名 `case-XX` 一致；`preferred` 只能是 arm-A/arm-B/tie；全部 Q 必须为 0–3 整数。）
- 也可同时填 `judgments/result-template.md` 的空白表作为人读汇总（可选；以 parsed JSON 为准）。
- 模型留痕：在 `judgments/judge-provenance.md` 填：judge agent/模型 id/版本/家族/vendor、开始/结束时间、读取的 6 个文件名；以及任何失败/未完成项（如某文件未评，注明）。
- 完成后 message lead（并让 lead/执行者运行 `node test/eval/frame-v0/run-judge.mjs --aggregate-only`）。**不要自行改 rubric、阈值或查看密封映射**；若规则不清楚，把问题记录在 provenance 并如实说明。
- 判分期间不应调用任何 Claude/OpenAI 模型；若你本身同属 SubQ/Anthropic 等作者家族，请停止并回报 lead。
