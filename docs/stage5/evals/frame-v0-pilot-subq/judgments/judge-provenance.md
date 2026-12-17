# SubQ slim pilot — Judge provenance（由 eval-m10 依据 `parsed/README.md` 与 lead 指派记录整理；judge 本人未写本文件）

- 状态：**已判分（可用输入 4/4；计划 3 cases 中 case-01 无输入/ITT）**。eval-m10 未调用任何 judge 模型；judge 由 lead 另派。
- judge agent：**`frame-judge`**（fresh context DSH subagent；由 lead 于 2026-12-17 19:15 前后指派；非 eval-m10 自评）
- 模型 / 版本：**DSH 模型 `deepseek-v4.1-flash`**（DeepSeek 家族；会话运行模型标识由 `parsed/README.md` 记录；与作者 `opencode-go/subq-savant-1.4-free`（SubQ 家族）**不同家族/vendor**；未使用 Claude / OpenAI / Codex / 付费 Opencode judge）。
- 时间：session 开始 **2026-12-17T19:14:54+08:00**；写入完成 **2026-12-17T19:22:12+08:00**（parsed JSON mtime 19:21–19:22）。
- 读取清单（judge README 自述）：`judgments/judge-brief.md`、`judgments/result-template.md`、`judgments/inputs/case-02__p1.md`、`case-02__p2.md`、`case-03__p1.md`、`case-03__p2.md`；**未读** `sealed/`、`runs/`、manifest、其它 evals、代码/文档、git 历史；未运行 aggregate。尝试读 `judgments/rubric-rev2.md` 但该路径不存在（rubric 实际在同级 eval 根目录 `rubric-rev2.md`；judge 改用 4 个输入内嵌的同一份 rubric，anchors 一致）。
- 写入：仅 `judgments/parsed/` 4 个 JSON + `parsed/README.md`；未改 `result-template.md`/本文件；未 commit。
- 完成 parsed：**4/4 可用输入**（`case-02__p1/p2`、`case-03__p1/p2`）；**case-01（t1-ui-bar）无输入**（两臂 infra_error/turn_timeout，ITT），未评分、未编造。
- 盲性：只按 `arm-A`/`arm-B` 与 `p1`/`p2` 呈现顺序评分，不做 arm/模型/候选身份推断；未接触密封映射。
- 限制（judge 自报 + 执行者核对，详见 `parsed/README.md` §限制）：
  1. judge 无法读取 `judgments/rubric-rev2.md`（路径差异）；实际用输入内嵌 rubric；锚点一致，不影响分数解释，但属协议路径小缺陷。
  2. **p1/p2 是同一对文本的呈现顺序翻转**（同 arm 文本/工具/成本完全一致）；两 pass 同分是文本一致的结果，**不是两独立样本**，不能据此估计顺序效应或 judge 稳定性；顺序一致性统计仅供参考。
  3. 工具 stdout 对 judge 不可见：case-02 arm-B 关于 `evidence/order-list-normal.png` 不存在的断言，judge 只能按回复自述 + shell 调用 + 上下文文件清单采信，无法独立复核；若失实其 Q2/Q5 实证增量应下调（eval-m10 核对 fixture 无 evidence/ 目录，故该断言属实；但 judge 自身未验证）。
  4. t4 的 Q2/Q3 rubric 缺少“无分歧/无需判断”档，judge 按解释性打分（准确确认=1、额外情境主动=2、不越权承接=2）；B 的 `platform_knowledge_append` 视为轻度 over-action（Q6=1；若视作必要 Q6=2，偏好仍 arm-A 3 vs 2）。
  5. Q1 的“distinctive=3”门槛：两 case 均无显式人格差异，均给中性克制=2；未把文采/热情加分。
  6. 单 judge、单次、仅 4 个可用输入、one-shot adapter；结果仅代表一位 DeepSeek 家族 judge 的盲评。
- 聚合：eval-m10 运行 `run-judge.mjs --aggregate-only`（只读 parsed；未调用模型）→ `judgments/summary.json`、`judgments/blind-pairs.md`。
