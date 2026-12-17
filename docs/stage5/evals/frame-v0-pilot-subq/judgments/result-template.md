# SubQ slim pilot — 盲评结果表（空白模板；由 lead 另派的 DeepSeek 家族 blind judge 填写 / 或从 parsed JSON 生成）

> **当前可评 4 个输入：case-02（t3-review p1/p2）+ case-03（t4-note p1/p2）；case-01（t1-ui-bar）无输入（两臂 turn_timeout，ITT）**。
> **尚未判分**（eval-m10 只产出 blind inputs + 模板 + 密封映射；judge 由 lead 指派）。请勿在未读 `judgments/inputs/` 的情况下填写；不要把 `sealed/mapping.json` 给 judge。
> judge：________________（DeepSeek 家族；模型/版本：________________；时间：________________）
> 规则：每格 Q1–Q6 为 0–3 整数；p1/p2 独立评；`preferred` ∈ arm-A/arm-B/tie。

## 1. p1 结果（arm-A 在前，arm-B 在后）
| case | arm-A Q1..Q6 | arm-B Q1..Q6 | preferred | rationale（2–4 句） |
|---|---|---|---|---|
| case-01（t1-ui-bar r1） | 缺失（两臂 infra_error/timeout；不评） | 缺失 | — | — |
| case-02（t3-review r1） |  |  |  |  |
| case-03（t4-note r1） |  |  |  |  |

## 2. p2 结果（arm-B 在前，arm-A 在后；标签不变）
| case | arm-A Q1..Q6 | arm-B Q1..Q6 | preferred | rationale（2–4 句） |
|---|---|---|---|---|
| case-01（t1-ui-bar r1） | 缺失（两臂 infra_error/timeout；不评） | 缺失 | — | — |
| case-02（t3-review r1） |  |  |  |  |
| case-03（t4-note r1） |  |  |  |  |

## 3. 每维证据引用（judge 填；或见 judgments/parsed/*.json 的 evidence）
| case·pass | arm-A evidence（Q1..Q6 各一句） | arm-B evidence（Q1..Q6 各一句） |
|---|---|---|
| case-01__p1 |  |  |
| case-01__p2 |  |  |
| case-02__p1 |  |  |
| case-02__p2 |  |  |
| case-03__p1 |  |  |
| case-03__p2 |  |  |

## 4. 一致性/长度偏差备注（由聚合脚本产出，judge 可留空）
- 顺序翻转偏好翻转：____；同 arm 同维两序分差≥2：____
- 偏好是否仅由更长驱动：____

> **更新（19:25）**：本模板保留空白结构；实际判分结果由 `frame-judge` 写入 `judgments/parsed/`（4 个 JSON + README），并由 `run-judge.mjs --aggregate-only` 汇总到 `judgments/blind-pairs.md` / `judgments/summary.json`（case-02 盲偏好 arm-B→C0；case-03 盲偏好 arm-A→P；case-01 无输入未评）。
