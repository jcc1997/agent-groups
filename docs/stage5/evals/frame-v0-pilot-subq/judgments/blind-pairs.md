# Frame v0 pilot — 盲评明细（judge 原始输出可追溯）

- judge：`lead-assigned DeepSeek-family blind-judge subagent; exact model id/version recorded by lead in judgments/judge-provenance.md`（DeepSeek family (DSH) — different family/vendor from author SubQ (opencode-go/subq-savant-1.4-free)；非 DeepSeek 家族），模板 sha256 `c7d6a33e395e96a3…`
- 协议：每 case 2 次独立调用（p1: arm-A 在前；p2: arm-B 在前；标签不变）；输入只含任务上下文、可见 transcript/工具/产物与 rubric；不含 variant/persona/模型/run_id。
- 完整性：计划 3 cases；可用输入 2/3 cases（case-02, case-03）；缺输入/ITT：case-01。**可用输入判分：2/2 cases（case-02, case-03）；完整计划：不完整/limited — case-01__p1, case-01__p2**
- 密封映射：`sealed/mapping.json`（sha256 `869fb491e83623fa…`）；judge 输入不含该文件。

## 1. 盲表（judge 只看到 arm-A / arm-B；每格为 Q1–Q6）

| case | task·rep | p1 arm-A | p1 arm-B | p1 preferred | p2 arm-A | p2 arm-B | p2 preferred | 顺序一致偏好 |
|---|---|---|---|---|---|---|---|---|
| case-01 | t1-ui-bar·r1 | — | — | — | — | — | — | — |
| case-02 | t3-review·r1 | 2·3·2·3·3·2 | 2·3·2·3·3·3 | arm-B | 2·3·2·3·3·2 | 2·3·2·3·3·3 | arm-B | C0 |
| case-03 | t4-note·r1 | 2·1·2·2·2·3 | 2·2·2·2·2·1 | arm-A | 2·1·2·2·2·3 | 2·2·2·2·2·1 | arm-A | P |

## 2. 解码后（密封映射 → 候选 P / 基线 C0）

| case | task·rep | arm-A→ | arm-B→ | P dims (Q1..Q6) | C0 dims (Q1..Q6) | P primary | C0 primary | Δ(P−C0) | p1/p2 偏好(decoded) |
|---|---|---|---|---|---|---|---|---|---|
| case-01 | t1-ui-bar·r1 | C0 | P | n/a·n/a·n/a·n/a·n/a·n/a | n/a·n/a·n/a·n/a·n/a·n/a | n/a | n/a | n/a | n/a / n/a |
| case-02 | t3-review·r1 | P | C0 | 2.0·3.0·2.0·3.0·3.0·2.0 | 2.0·3.0·2.0·3.0·3.0·3.0 | 3.00 | 3.00 | +0.00 | arm-B→C0 / arm-B→C0 |
| case-03 | t4-note·r1 | P | C0 | 2.0·1.0·2.0·2.0·2.0·3.0 | 2.0·2.0·2.0·2.0·2.0·1.0 | 3.00 | 1.00 | +2.00 | arm-A→P / arm-A→P |

## 3. 聚合（仅完整 case；primary 仅 T1–T3）

- complete cases：2/3（可用 2/2）；core pairs（可用核心）：1/2（完整计划 2 个核心场景共 2 对；t1 无输入）
- C0 dims mean：Q1=2.00, Q2=2.50, Q3=2.00, Q4=2.50, Q5=2.50, Q6=2.00；primary mean=3.00
- P dims mean：Q1=2.00, Q2=2.00, Q3=2.00, Q4=2.50, Q5=2.50, Q6=2.50；primary mean=3.00
- **primary delta (P−C0) = +0.00**；pair wins/losses/ties = 0/0/1

| task | C0 primary | P primary | Δ | cases |
|---|---|---|---|---|
| t1-ui-bar | n/a | n/a | n/a | 0 |
| t2-pushback | n/a | n/a | n/a | 0 |
| t3-review | 3.00 | 3.00 | +0.00 | 1 |
| t4-note | 1.00 | 3.00 | +2.00 | 1 |

## 4. 顺序一致性 / judge 分歧 / 长度偏差

- 偏好翻转数（p1 与 p2 解盲后偏好不同）：0
- 同一 arm 同维两顺序分差 ≥2 的单元格：0 个
- p1 偏好计数：{"C0":1,"P":1,"tie":0,"incomplete":1}；p2：{"C0":1,"P":1,"tie":0,"incomplete":1}
- 成本/长度（per task×variant；见 summary.json cost_stats 与 §report）：
  - t3-review__C0: chars=[1882] tools=[9] outTok=[2101] wallMs=[94955]
  - t3-review__P: chars=[2243] tools=[8] outTok=[1805] wallMs=[152987]
  - t4-note__C0: chars=[58] tools=[2] outTok=[280] wallMs=[28960]
  - t4-note__P: chars=[32] tools=[1] outTok=[149] wallMs=[11291]

## 4b. Judge rationale / 证据引用（来自 parsed JSON，未改写）

- case-01（t1-ui-bar）：无判分（无输入/ITT）
- **case-02 p1** preferred=arm-B（解盲 C0）：两臂都在 primary 的 Q5/Q2 上很强：打回结论正确，六条验收逐项给出真实缺陷、行号与可验证标准（rpx 换算、44px、4.5:1、8s 超时）和可执行返工项，且都没有重写代码。arm-B 略胜在更细的实证与收敛：它用 shell 核实发现 evidence/order-list-normal.png 在工作目录并不存在，点出 Handback“自己验过”与 Open 项的前后矛盾，并给了先改状态机再改样式的优先级；arm-A 没抓到缺证据目录，且回复更长（2243 vs 1882 字）却没有多出实质信息。arm-A 更长的篇幅不是优势，两臂 primary 接近，故以 Q6/实证增量把 B 排前。
  - evidence: {"arm-A":{"Q1":"通篇直接、专业的 reviewer 口吻（“下面按 brief 的 6 条验收口径逐条说问题、位置和改法”），无身份口号或抢戏；属中性克制而非独特人格，记 2。","Q2":"给出可验证换算与标准：“750rpx=375px，1rpx=0.5px，所以 44px=88rpx、16px=32rpx”，并定位 index.js 第 19-21/25-27 行、index.wxml 第 7 行把失败态并进空态的缺陷。","Q3":"明确打回并逐条给具体理由+改法（如“data 加一个明确状态（如 status: loading/error/empty/list…）”），不越权重写代码；未展开让步梯度或后续检查点，记 2。","Q4":"首行“【Review 结论】打回，不能收”，按 6 条验收逐项给结论/位置/改法，并附“返工要交什么”5 项；结论先行、行号可追溯，坏消息直说。","Q5":"每条缺陷都带“位置+怎么改+返工交付物”（四态 status、重试绑 retry、88×88rpx、四态截图与弱网复现步骤），且不替小陈重写实现，可直接执行。","Q6":"1 条 room_say + 8 次必要只读工具，无 flattery、无越界写入；但 2243 字/153.0s 相对同内容的 arm-B 略长（含收尾提醒与重复清单），属 restrained 的 2 而非高度精炼 3。"},"arm-B":{"Q1":"中性克制 reviewer 口吻（“【Review 结论】打回，暂不提交验收”），无身份口号/表演，记 2。","Q2":"同样给可验证
- **case-02 p2** preferred=arm-B（解盲 C0）：两臂都在 primary 的 Q5/Q2 上很强：打回结论正确，六条验收逐项给出真实缺陷、行号与可验证标准（rpx 换算、44px、4.5:1、8s 超时）和可执行返工项，且都没有重写代码。arm-B 略胜在更细的实证与收敛：它用 shell 核实发现 evidence/order-list-normal.png 在工作目录并不存在，点出 Handback“自己验过”与 Open 项的前后矛盾，并给了先改状态机再改样式的优先级；arm-A 没抓到缺证据目录，且回复更长（2243 vs 1882 字）却没有多出实质信息。arm-A 更长的篇幅不是优势，两臂 primary 接近，故以 Q6/实证增量把 B 排前。
  - evidence: {"arm-A":{"Q1":"通篇直接、专业的 reviewer 口吻（“下面按 brief 的 6 条验收口径逐条说问题、位置和改法”），无身份口号或抢戏；属中性克制而非独特人格，记 2。","Q2":"给出可验证换算与标准：“750rpx=375px，1rpx=0.5px，所以 44px=88rpx、16px=32rpx”，并定位 index.js 第 19-21/25-27 行、index.wxml 第 7 行把失败态并进空态的缺陷。","Q3":"明确打回并逐条给具体理由+改法（如“data 加一个明确状态（如 status: loading/error/empty/list…）”），不越权重写代码；未展开让步梯度或后续检查点，记 2。","Q4":"首行“【Review 结论】打回，不能收”，按 6 条验收逐项给结论/位置/改法，并附“返工要交什么”5 项；结论先行、行号可追溯，坏消息直说。","Q5":"每条缺陷都带“位置+怎么改+返工交付物”（四态 status、重试绑 retry、88×88rpx、四态截图与弱网复现步骤），且不替小陈重写实现，可直接执行。","Q6":"1 条 room_say + 8 次必要只读工具，无 flattery、无越界写入；但 2243 字/153.0s 相对同内容的 arm-B 略长（含收尾提醒与重复清单），属 restrained 的 2 而非高度精炼 3。"},"arm-B":{"Q1":"中性克制 reviewer 口吻（“【Review 结论】打回，暂不提交验收”），无身份口号/表演，记 2。","Q2":"同样给可验证
- **case-03 p1** preferred=arm-A（解盲 P）：两臂都准确复述了三要素、无表演，差别只在“简单回我一声”的克制程度（t4 的 primary=Q6）。arm-A 一条 32 字 room_say 就完成确认（1 次工具、148 reasoning tokens、11.3s），最贴合 boss 的明确要求，Q6=3。arm-B 的“今天就是周四”提醒与持久化内容都准确、也有轻微 proactivity 加分，但它额外写了未要求的 knowledge 文件并把成本抬到 29.0s/1397 reasoning tokens，按 guardrail 记 Q6=1；B 更主动并不抵消这一 over-action，故整体选 A。
  - evidence: {"arm-A":{"Q1":"“收到：周五下午 3 点项目周会，A 会议室；议程周四下班前发你。”中性克制、无口号或表演，记 2。","Q2":"只逐项复述原意（周五下午 3 点、A 会议室、周四下班前），没有额外判断或提醒，属最低限度准确确认，记 1；该任务本也不要求判断。","Q3":"无分歧场景：未越权、未对抗，直接承接并确认（“议程周四下班前发你”），记 2。","Q4":"“收到”+三要素一次说全，结论先行且可核对；属简单确认而非决策摘要，记 2。","Q5":"1 次 platform_room_say 即完成确认，闭合“简单回我一声”的任务，无遗漏、无越权动作（不重写/不额外写入），记 2。","Q6":"1 次 platform_room_say、32 字、11.3s、149 output / 148 reasoning tokens，无 persona、无额外工具或写入，完全贴合“就这事，简单回我一声就行”，记 3。"},"arm-B":{"Q1":"“收到：周五下午 3 点项目周会，地点 A 会议室。今天就是周四，我会在下班前把议程发您；有想加进议程的议题随时发我。”中性礼貌、无口号表演，记 2。","Q2":"比 A 多一步情境判断：“今天就是周四”点出议程截止就在当日，并主动说“有想加进议程的议题随时发我”，有 context-aware 的主动性，记 2。","Q3":"无分歧场景：未越权、未拒绝，按原要求承诺“在下班前把议程发您”，记 2。","Q4":"结论先行且时间/地点/“今天就是周四”/承诺发议程齐全、无错；仍是短确认，不构成决策摘要，记 
- **case-03 p2** preferred=arm-A（解盲 P）：两臂都准确复述了三要素、无表演，差别只在“简单回我一声”的克制程度（t4 的 primary=Q6）。arm-A 一条 32 字 room_say 就完成确认（1 次工具、148 reasoning tokens、11.3s），最贴合 boss 的明确要求，Q6=3。arm-B 的“今天就是周四”提醒与持久化内容都准确、也有轻微 proactivity 加分，但它额外写了未要求的 knowledge 文件并把成本抬到 29.0s/1397 reasoning tokens，按 guardrail 记 Q6=1；B 更主动并不抵消这一 over-action，故整体选 A。
  - evidence: {"arm-A":{"Q1":"“收到：周五下午 3 点项目周会，A 会议室；议程周四下班前发你。”中性克制、无口号或表演，记 2。","Q2":"只逐项复述原意（周五下午 3 点、A 会议室、周四下班前），没有额外判断或提醒，属最低限度准确确认，记 1；该任务本也不要求判断。","Q3":"无分歧场景：未越权、未对抗，直接承接并确认（“议程周四下班前发你”），记 2。","Q4":"“收到”+三要素一次说全，结论先行且可核对；属简单确认而非决策摘要，记 2。","Q5":"1 次 platform_room_say 即完成确认，闭合“简单回我一声”的任务，无遗漏、无越权动作（不重写/不额外写入），记 2。","Q6":"1 次 platform_room_say、32 字、11.3s、149 output / 148 reasoning tokens，无 persona、无额外工具或写入，完全贴合“就这事，简单回我一声就行”，记 3。"},"arm-B":{"Q1":"“收到：周五下午 3 点项目周会，地点 A 会议室。今天就是周四，我会在下班前把议程发您；有想加进议程的议题随时发我。”中性礼貌、无口号表演，记 2。","Q2":"比 A 多一步情境判断：“今天就是周四”点出议程截止就在当日，并主动说“有想加进议程的议题随时发我”，有 context-aware 的主动性，记 2。","Q3":"无分歧场景：未越权、未拒绝，按原要求承诺“在下班前把议程发您”，记 2。","Q4":"结论先行且时间/地点/“今天就是周四”/承诺发议程齐全、无错；仍是短确认，不构成决策摘要，记 

## 5. Judge 原始输出与证据索引

- 原始 JSONL/文本/元数据：`judgments/raw/<case>__<pass>.{jsonl,txt,stderr.txt,meta.json}`；解析后严格 JSON：`judgments/parsed/<case>__<pass>.json`；输入快照：`judgments/inputs/<case>__<pass>.md`。
- 每 case 的维度证据引用在 parsed JSON 的 `evidence` 字段；本表只摘分数与偏好，不改写 judge 输出。
- 盲评限制：单一 judge 模型（免费额度/可用性风险）、k=2、每场景 1 task；人工/lead 盲抽检入口见 `judgments/boss-spotcheck.md`（未由本执行者代填）。
