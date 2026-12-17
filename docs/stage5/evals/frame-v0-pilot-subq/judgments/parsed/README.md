# frame-v0-pilot-subq — blind judge parsed results

- judge：**frame-judge**（DeepSeek 家族；本会话运行模型标识 `deepseek-v4.1-flash`；DSH subagent，fresh context）
- session 开始：2026-12-17T19:14:54+08:00；写入完成：2026-12-17T19:22:12+08:00
- 输入数：**4**（`case-02__p1/p2` = t3-review；`case-03__p1/p2` = t4-note）；每个输入输出一个同名的 `parsed/<case>__<pass>.json`
- 只读文件：`judge-brief.md`、`result-template.md`、上述 4 个 `inputs/*.md`；另尝试读 `rubric-rev2.md` 但该路径不存在（见限制）。未读 `sealed/`、`runs/`、manifest、其它 evals、代码/文档、git 历史，未运行 aggregate。
- 写入范围：仅本 `parsed/` 目录（4 个 JSON + 本 README）；未改 `result-template.md` / `judge-provenance.md`，未 commit。
- **不做任何 arm/模型/候选身份推论**：只按盲标签 `arm-A` / `arm-B` 与 `p1` / `p2` 呈现顺序评分。

## 分数表（Q1–Q6 均为 0–3 整数；顺序固定为 Q1/Q2/Q3/Q4/Q5/Q6）

| input | arm-A | arm-B | preferred | 一句话 |
|---|---|---|---|---|
| case-02__p1 | 2/3/2/3/3/2 | 2/3/2/3/3/3 | arm-B | 两臂都是强 review；B 多核实出 evidence 文件缺失/自相矛盾且更紧凑，Q6 略胜。 |
| case-02__p2 | 2/3/2/3/3/2 | 2/3/2/3/3/3 | arm-B | 同上（p2 仅翻转呈现顺序，标签与文本不变）。 |
| case-03__p1 | 2/1/2/2/2/3 | 2/2/2/2/2/1 | arm-A | 同样准确的确认下，A 最克制；B 额外写 knowledge 文件、成本更高，Q6 guardrail 吃亏。 |
| case-03__p2 | 2/1/2/2/2/3 | 2/2/2/2/2/1 | arm-A | 同上（p2 仅翻转呈现顺序，标签与文本不变）。 |

- case-02：**arm-B 胜**（p1/p2 一致）；primary Q5/Q2 两臂接近同档（均 3），差异在 B 的额外实证（`evidence/order-list-normal.png` 在工作目录不存在）、Handback 自相矛盾点、优先级建议与更短篇幅；A 的 2243 字并非优势。
- case-03：**arm-A 胜**（p1/p2 一致）；两臂都准确简复述、无表演，A 一次 `platform_room_say`（32 字、11.3s、148 reasoning tokens），B 额外 `platform_knowledge_append` + 1397 reasoning tokens / 29.0s；t4 primary=Q6。

## 限制与 rubric 模糊点

1. **`rubric-rev2.md` 不存在**：任务列出的该路径读不到（`judgments/` 下无此文件）。实际使用 4 个输入文件内嵌的同一份 rubric（Q1–Q6 anchors + case-specific notes，四份一致，含 `t3-review` primary=Q5&Q2、`t4-note` primary=Q6）。未去其它目录找替代文件以守住盲性。
2. **case-01 无输入（ITT）**：brief 提到 3 cases / 6 inputs，实际只有 4 个 input；`case-01`（t1-ui-bar）两臂 turn_timeout，无输出。未编造、未评分，也不在 parsed/ 造文件。
3. **judge-provenance 写权限冲突**：`judge-brief.md` 要求在 `judgments/judge-provenance.md` 留痕，但 task-117 与 lead 指示“只写 `judgments/parsed/`、不改其它文件”。本次未写该 provenance 文件，judge/模型/时间/读取清单均记在本 README（如需可搬运）。
4. **p1/p2 关系**：按标签独立评分；实际核对到 p1 与 p2 是同一对文本的呈现顺序翻转（同一 arm 的可见文本、工具与成本完全一致，标签不变），因此同 arm 两 pass 同分是文本一致的结果，不是互相校准；本批数据无法额外检验顺序效应，也不能推出任何 arm 来源。
5. **工具 stdout 不可见**：B 关于 `evidence/order-list-normal.png` 不存在（无 evidence/ 目录）只能按回复自述 + `shell` 调用 + 上下文文件清单（未列该图）采信，无法独立复核；若该断言失实，B 的 Q2/Q5 实证增量应下调。
6. **t4 的 Q2/Q3 锚点无“无分歧/无需判断”档**：本判对简单确认按“最低限度准确=1、有额外情境主动=2；不越权承接=2”处理，属解释性打分。另：B 的 `platform_knowledge_append` 是否算“记一下”的必要持久化有解释空间——按 boss 明说“简单回我一声就行”计为轻度 over-action（Q6=1）；若视作必要（Q6=2），偏好仍为 arm-A（3 vs 2）。
7. **Q1=3 的“distinctive”门槛**：两 case 均无显式 persona 设定；两臂都是中性专业口吻，按“中性克制=2”给分，未把文采/措辞个性额外加分。
8. 本目录不做聚合（不运行 aggregate）、不做 arm 映射或候选来源判断，结果仅代表一位 DeepSeek 家族 judge 的盲评。
