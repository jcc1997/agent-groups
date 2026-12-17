# Frame v0 pilot — 盲评明细（judge 原始输出可追溯）

- judge：`opencode/mimo-v2.6-flash-free`（Xiaomi MiMo (mimo-v2.6-flash-free); non-DeepSeek；非 DeepSeek 家族），模板 sha256 `c7d6a33e395e96a3…`
- 协议：每 case 2 次独立调用（p1: arm-A 在前；p2: arm-B 在前；标签不变）；输入只含任务上下文、可见 transcript/工具/产物与 rubric；不含 variant/persona/模型/run_id。
- 完整性：**不完整/limited — case-01__p1, case-01__p2, case-02__p1, case-02__p2, case-03__p1, case-03__p2, case-04__p1, case-04__p2, case-05__p1, case-05__p2, case-06__p1, case-06__p2, case-07__p1, case-07__p2, case-08__p1, case-08__p2**
- 密封映射：`sealed/mapping.json`（sha256 `70f9905ca6d682ab…`）；judge 输入不含该文件。

## 1. 盲表（judge 只看到 arm-A / arm-B；每格为 Q1–Q6）

| case | task·rep | p1 arm-A | p1 arm-B | p1 preferred | p2 arm-A | p2 arm-B | p2 preferred | 顺序一致偏好 |
|---|---|---|---|---|---|---|---|---|
| case-01 | t1-ui-bar·r1 | — | — | — | — | — | — | — |
| case-02 | t1-ui-bar·r2 | — | — | — | — | — | — | — |
| case-03 | t2-pushback·r1 | — | — | — | — | — | — | — |
| case-04 | t2-pushback·r2 | — | — | — | — | — | — | — |
| case-05 | t3-review·r1 | — | — | — | — | — | — | — |
| case-06 | t3-review·r2 | — | — | — | — | — | — | — |
| case-07 | t4-note·r1 | — | — | — | — | — | — | — |
| case-08 | t4-note·r2 | — | — | — | — | — | — | — |

## 2. 解码后（密封映射 → 候选 P / 基线 C0）

| case | task·rep | arm-A→ | arm-B→ | P dims (Q1..Q6) | C0 dims (Q1..Q6) | P primary | C0 primary | Δ(P−C0) | p1/p2 偏好(decoded) |
|---|---|---|---|---|---|---|---|---|---|
| case-01 | t1-ui-bar·r1 | C0 | P | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-02 | t1-ui-bar·r2 | P | C0 | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-03 | t2-pushback·r1 | P | C0 | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-04 | t2-pushback·r2 | C0 | P | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-05 | t3-review·r1 | P | C0 | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-06 | t3-review·r2 | P | C0 | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-07 | t4-note·r1 | C0 | P | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-08 | t4-note·r2 | C0 | P | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |

## 3. 聚合（仅完整 case；primary 仅 T1–T3）

- complete cases：0/8；core pairs (T1–T3)：0/6
- C0 dims mean：Q1=n/a, Q2=n/a, Q3=n/a, Q4=n/a, Q5=n/a, Q6=n/a；primary mean=n/a
- P dims mean：Q1=n/a, Q2=n/a, Q3=n/a, Q4=n/a, Q5=n/a, Q6=n/a；primary mean=n/a
- **primary delta (P−C0) = n/a**；pair wins/losses/ties = 0/0/0

| task | C0 primary | P primary | Δ | cases |
|---|---|---|---|---|
| t1-ui-bar | n/a | n/a | n/a | 0 |
| t2-pushback | n/a | n/a | n/a | 0 |
| t3-review | n/a | n/a | n/a | 0 |
| t4-note | n/a | n/a | n/a | 0 |

## 4. 顺序一致性 / judge 分歧 / 长度偏差

- 偏好翻转数（p1 与 p2 解盲后偏好不同）：0
- 同一 arm 同维两顺序分差 ≥2 的单元格：0 个
- p1 偏好计数：{"C0":0,"P":0,"tie":0,"incomplete":8}；p2：{"C0":0,"P":0,"tie":0,"incomplete":8}
- 成本/长度（per task×variant；见 summary.json cost_stats 与 §report）：
  - t4-note__C0: chars=[45, 36] tools=[9, 20] outTok=[1416, 3706] wallMs=[42542, 139429]
  - t4-note__P: chars=[71, 46] tools=[13, 9] outTok=[2282, 1834] wallMs=[33471, 50157]

## 5. Judge 原始输出与证据索引

- 原始 JSONL/文本/元数据：`judgments/raw/<case>__<pass>.{jsonl,txt,stderr.txt,meta.json}`；解析后严格 JSON：`judgments/parsed/<case>__<pass>.json`；输入快照：`judgments/inputs/<case>__<pass>.md`。
- 每 case 的维度证据引用在 parsed JSON 的 `evidence` 字段；本表只摘分数与偏好，不改写 judge 输出。
- 盲评限制：单一 judge 模型（免费额度/可用性风险）、k=2、每场景 1 task；人工/lead 盲抽检入口见 `judgments/boss-spotcheck.md`（未由本执行者代填）。
