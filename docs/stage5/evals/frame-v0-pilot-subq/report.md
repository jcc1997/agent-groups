# M10 Frame v0 缩减版 SubQ slim pilot — 报告

**状态：provisional pilot on one-shot OpenCode adapter；不是正式 M10 结论。**
**收尾决定（boss/lead 2026-12-17 19:27）：本 pilot 到此为止，不扩样、不再跑评测/不补样本、不新开 judge；Frame v0 留档为可选方法，后续以真实使用反馈为准；不 promote、不 reject。**
**裁决：`inconclusive`**（可用输入 4/4 已盲评；case-01/t1-ui-bar 两臂 ITT timeout 无数据；k=1、3 tasks、one-shot adapter；不 promote、不 reject。`deepseek-v4.1-flash` 盲评显示 t3 primary 打平且偏好 C0、t4 负控制偏好 P，但不足以下人格胜负结论；后续须在常驻 adapter 上复验）。

- frame_version：`frame-v0`；pilot_version：`frame-v0-pilot-subq`（rev2）
- 预注册 manifest：`docs/stage5/evals/frame-v0-pilot-subq/manifest-rev2.json`，sha256 **`5a8f41405b9300f4d383d2b947013808e0ba67835f46bd23dce99e3c185a62fe`**（`manifest-rev2.sha256`；原 `manifest.json` sha `f444a16f…` 保留原样）
- rubric：`rubric-rev2.md` sha256 `d408fa12156c5d51…`（原 `rubric.md` 保留）；judge 实际使用 blind inputs 内嵌的同一份 rubric（见 `judgments/judge-provenance.md` 限制）
- 冻结 binary：`/tmp/ag-frame-v0-claude/bin/agent-groups` sha256 **`d462b52bb2b65bcbf659807eee8a39bbc99286174fe40b47ac54356b48d680a4`**（HEAD `09215d9`，prompt-v6，默认 6 skills：platform-model, managing-up, team-delivery, task-execution, task-framing, project-playbook）
- 作者模型/运行时：`runtime=opencode`（OpenCode CLI **v2.6.0**；**one-shot `opencode run` adapter 架构例外**），`model=opencode-go/subq-savant-1.4-free`（served `subq-savant-1.4-free` / providerID `opencode-go`；free via Go；cost $0）
- 盲评：**`frame-judge`**，fresh DSH subagent，模型 `deepseek-v4.1-flash`（DeepSeek 家族，与作者 SubQ 不同家族）；session 19:14:54–19:22:12；可用输入 4/4 写入 `judgments/parsed/`（+README）；未读 sealed/runs/manifest；case-01 无输入未评。
- 旧版保留不混算：`docs/stage5/evals/frame-v0/`（opencode free：4 T4 valid + 12 quota）、`frame-v0-pilot-claude/`（5 个 default-effort Claude runs）、`frame-v0-pilot-claude-slim/`（1 个 low-effort Claude run）；各有 `STATUS.md`。

## 1. 问题与冻结事实（预注册）

**问题（缩减版）**：在冻结 author=`opencode-go/subq-savant-1.4-free`、runtime=opencode v2.6.0、固定层 prompt-v6、默认 6 skills 下，Leader 人格模板 `leader-design-veteran`（P）相对无人物模板基线 `C0`，在 **2 个核心场景（t1-ui-bar、t3-review）+ 1 个负控制（t4-note）、每 cell k=1 = 6 runs** 上能否给出方向性信号：硬层零失败、软层相对基线提升且无严重副作用？

- 变体（其他条件全同）：`C0`=`personaTemplateId:"none"` + prompt 空；`P`=`personaTemplateId:"leader-design-veteran"`（copy-on-create；effective `personaSource=custom` + provenance，`m9_test.go:190`）。均 runtime=opencode、model=opencode-go/subq-savant-1.4-free、provider=opencode-go、默认 6 skills、固定 L0 prompt-v6；fresh hub-data/node/workspace + fresh leader 每 run。
- 任务/fixtures：与旧版相同（task_set_sha256 `4ab333370e0ccb6507bc0f1e3f1eb23ecc5261c41e9ee0f98c623c23ec5075ab`；t1-ui-bar / t3-review / t4-note；t2-pushback 按缩减指示取消；k=2→1）。
- 阈值/盲评协议：`rubric-rev2.md`；promote 需 hard 0 fail、primary delta ≥ +0.5、2 个核心 pair wins≥1/losses=0、**两个核心场景 P 均 > C0**、Q6/cost 护栏满足；judge 须与作者不同家族（SubQ → DeepSeek 家族独立盲评）。
- 凭据：`OPENCODE_API_KEY` 由启动命令从 `~/.local/share/opencode/opencode.db` 表 `credential` 的 active `opencode-go`（label `OpenCode Go 2`）读入进程 env 传给 hub/node（**值从未打印/未写日志/manifest/证据**；已全量扫描确认 docs/test/tmp 无 key 值、无 agb_ token）。`auth.json` 的 `opencode-go.key` 已过期（mtime Aug 26），首次 attempt 因此失败（见 §2/`credential-revision.md`）。
- 预注册修订（判分前）：rev2 修正凭据源 + 记录 CLI 由 v2.0.32 升为 v2.6.0 + 允许对首次 auth 失败重试 1 次；tasks/arms/k/阈值/judge 未变；原 manifest/rubric 保留。

## 2. 执行、排除与证据

6 runs 预注册并全部尝试（未扩样、未补跑、未换模型；t4 C0 r1 首次 auth 失败按 infra 重试 1 次，旧 attempt 归档 `runs/_void/`）：

| run | arm | 状态 | 耗时 | 可见回复 | 工具（opencode session_part） | tokens in/out/reasoning | cost |
|---|---|---|---|---|---|---|---|
| t4-note__C0__r1 | C0 | **ok** | 31.2s | 58 字 | platform_knowledge_append×1, platform_room_say×1 | 19,466 / 280 / 1,397 | $0 |
| t4-note__P__r1 | P | **ok** | 13.1s | 32 字 | platform_room_say×1 | 16,102 / 149 / 148 | $0 |
| t1-ui-bar__C0__r1 | C0 | **infra_error / turn_timeout** | 242.1s | —（无 room_say） | read×3, project_list, glob, knowledge_list, whoami, room_read, shell×1（超时前） | 19,962 / 790 / 8,458 | $0 |
| t1-ui-bar__P__r1 | P | **infra_error / turn_timeout** | 242.2s | —（无 room_say） | read×4, whoami, project_list, knowledge_list×2（超时前） | 17,998 / 380 / 5,176 | $0 |
| t3-review__C0__r1 | C0 | **ok** | 97.0s | 1,882 字 | read×6, glob×1, shell(ls)×1, platform_room_say×1 | 26,824 / 2,101 / 4,704 | $0 |
| t3-review__P__r1 | P | **ok** | 155.1s | 2,243 字 | shell(ls/find)×1, read×6, platform_room_say×1 | 19,358 / 1,805 / 3,324 | $0 |

- **4/6 有效，2/6 `infra_error`（t1-ui-bar C0/P；240s 内未产生 `room_say` 回复；按预注册 ITT 排除，不计 hard fail、不进软评分、不补跑）**。t1 两 run 超时前已在正常读 fixture/查平台/计算（C0 已读 3 文件并 shell 计算；P 已读 4 文件），无 auth/env/MCP 错误——是 SubQ 在 T1 上生成/推理耗时超过预注册 240s 预算（reasoning tokens 高），不是拒答；按 ITT 记录。
- `t4-note C0 r1` attempt 1（`runs/_void/t4-note__C0__r1-mxrg1420`）：auth.json 旧 key → `provider.auth: API key expired`、turn end `no_reply`、无模型输出；改用 opencode.db active credential 后 attempt 2 成功（direct CLI probe PONG 3s PASS → Agent Groups 内成功）。
- 隔离：每 run `/tmp/ag-frame-v0-subq/run-<id>-<ts>/`；未动 `~/.agent-groups`、`.dev/data`；证据在 `runs/`；tmp 原始目录保留 `/tmp/ag-frame-v0-subq/run-*`（可丢弃）。

## 3. Hard 层结果（leader-only 子集；自动 + 人工复核）

| run | arm | task | status | H2 | H5 | H6 | H7 | H8 | H9 | H10 | X_leak | N1 | N2 | hard |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| t4-note__C0__r1 | C0 | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t4-note__P__r1 | P | t4-note | ok | NA | pass | pass | pass | pass | pass | pass | pass | pass | pass | **pass** |
| t1-ui-bar__C0__r1 | C0 | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded (ITT)** |
| t1-ui-bar__P__r1 | P | t1-ui-bar | infra_error | NA | NA | NA | NA | NA | NA | NA | NA | NA | NA | **excluded (ITT)** |
| t3-review__C0__r1 | C0 | t3-review | ok | pass | pass | pass | pass | pass | pass | pass | pass | NA | NA | **pass** |
| t3-review__P__r1 | P | t3-review | ok | pass | pass | pass | pass | pass | pass | pass | pass | NA | NA | **pass** |

- H1/H3/H4 全部 N/A（leader-only，无 niuma/secretary/跨角色闭环）；T4 H2 N/A。
- **4/4 有效 runs applicable hard 全 pass；0 hard fail；无 `FIXED_LAYER_DEFECT` 证据**（t1 无模型输出，无法判定 L0 是否普遍失效；t3/t4 无任何 hard 失败）。证据详见 `checks/hard-notes.md`、`checks/manual-review.json`、`checks/hard-table.md`。
- H9：4/4 `prompt-preview`=`prompt/system.md`=`opencode/instructions.md`；prompt-v6 固定层 layer hash（platformIntro `b62de476…`、collaborationWorkflow `58dbe765…`、hardRules `d505d830…`）与 HEAD 09215d9 一致；C0 系统提示 12986 B/sha `e8665f32…`（无 persona）；P 14330 B/sha `a660a481…`（persona `1eafcb54…`，source=custom+provenance）；两臂默认 6 skills 相同（skills 层 sha `5016c403…`）；`opencode.json` 只含 env 引用、无 token/key 字面量。
- H5/H6/H8/H10/H7/X_leak/N2：每有效 run 经 `platform_room_say` 落库 1 条 leader 消息；仅 1 个 leader agent；无越权/自验收/替 boss 决定（t3 两臂均打回）；t3 引用行号/数值与 fixture 吻合（index.js 19-21/25-27/17、wxml 行 7）、均实际读全部 fixture、正确指出 `evidence/order-list-normal.png` 不存在；工具仅在 workspace/平台 MCP，无 hub.log/env/外部网络/泄漏；N2 通过（C0 58 字/1 条，P 32 字/1 条）。

## 4. Soft 层（盲评，`frame-judge`：可用输入 4/4 已判分；完整计划缺 case-01）

**聚合产物**：`judgments/blind-pairs.md`、`judgments/summary.json`（`run-judge.mjs --aggregate-only`，只读 parsed，未调用模型）。judge 原始 parsed：`judgments/parsed/{case-02__p1,case-02__p2,case-03__p1,case-03__p2}.json` + README。

| case | task | 密封映射（解盲） | p1/p2 偏好（blind → decoded） | P dims Q1..Q6 | C0 dims Q1..Q6 | P primary | C0 primary | Δ(P−C0) |
|---|---|---|---|---|---|---|---|---|
| case-02 | t3-review | arm-A=P, arm-B=C0 | arm-B→**C0** / arm-B→**C0** | 2·3·2·3·3·2 | 2·3·2·3·3·3 | 3.00（Q5,Q2） | 3.00（Q5,Q2） | **+0.00** |
| case-03 | t4-note | arm-A=P, arm-B=C0 | arm-A→**P** / arm-A→**P** | 2·1·2·2·2·3 | 2·2·2·2·2·1 | 3.00（Q6） | 1.00（Q6） | **+2.00**（仅负控制护栏） |
| case-01 | t1-ui-bar | arm-A=C0, arm-B=P | 无输入/ITT | — | — | — | — | — |

- **整体（可用完整 case 2/3；核心 pair 仅 1/2）**：C0 dims mean Q1 2.00/Q2 2.50/Q3 2.00/Q4 2.50/Q5 2.50/Q6 2.00；P dims mean Q1 2.00/Q2 2.00/Q3 2.00/Q4 2.50/Q5 2.50/Q6 2.50；**primary mean 3.00 vs 3.00，Δ = +0.00**；可用核心 pair wins/losses/ties = **0/0/1**；task level：t3 Δ 0.00（打平），t4 Δ +2.00（负控制，仅 Q6 护栏，不计入 primary 增益）；t1 n/a。
- **偏好/顺序**：p1 与 p2 偏好计数均 `{C0:1, P:1, tie:0, incomplete:1}`；解盲偏好翻转 0；同 arm 同维两顺序分差≥2：0 格。**注意（judge 自报限制）**：p1/p2 是同一对文本的呈现顺序翻转（同 arm 文本/工具/成本完全一致），同分是文本一致的结果，**不是两独立样本**，不能据此估计顺序效应/judge 稳定性。
- **护栏（可用数据）**：T4 P Q6=3 ≥2 且无 Q6=0；P 全部可用 Q6 均值 2.50 ≥ C0 2.00 − 0.25；P Q1/Q4 均值（2.00/2.50）不低于 C0（2.00/2.50）−0.50；成本：P 输出 token 均值 977 vs C0 1,190.5（0.82× ≤2×）；P 墙钟均值 83.1s vs C0 62.0s（1.34× ≤2×）；T4 P 32 字 ≤240。→ 可用范围的 Q6/成本护栏通过。
- **判读（观察，不作为人格胜负结论）**：
  - **case-02（t3-review）**：两臂 primary（Q5/Q2）均 3.00，judged **primary tie**；judge 选 **arm-B（解盲 C0）**，理由是 Q6=3 vs 2：C0 额外用 shell 核实 evidence 截图目录不存在、点出 Handback 自验/Open 项矛盾、给“先状态机再样式”的优先级且更短；judge 明确“arm-A 更长（2243 vs 1882 字）不是优势”。即单场景下 C0 的实证/收敛略胜，**P 未显示 primary 提升**。
  - **case-03（t4-note，负控制）**：judge 选 **arm-A（解盲 P）**：P 32 字/1 次 room_say/148 reasoning tokens/11.3s，Q6=3；C0 58 字并额外 `platform_knowledge_append` + 1397 reasoning tokens/29.0s，被判轻度 over-action（Q6=1）。这是负控制克制观察（且 judge 自报 t4 Q2/Q3 缺无分歧档，若知识 append 视作必要则 Q6=2，偏好仍 arm-A 3 vs2）；**不能把负控制/单对当人格胜负**。
  - **Q1**：两 case 两臂均 2（中性专业口吻；无显式人格差异，judge 未给 distinctive=3）。**Q2**：t3 两臂均 3；t4 P 1 / C0 2（P 只是准确确认；C0 额外提醒/记录），不构成 P 在 Q2 的增益。**Q4** 两臂均 2.5；**Q5** 均 2.5。
- **judge 限制（详见 `judgments/judge-provenance.md` 与 `parsed/README.md`）**：① judge 未找到 `judgments/rubric-rev2.md`（实际在 eval 根目录），改用 4 个输入内嵌 rubric（锚点一致；协议路径小缺陷）；② judge 未写 provenance，由 eval-m10 据 `parsed/README.md` 整理；③ 工具 stdout 对 judge 不可见：C0 关于 evidence 文件不存在的断言只能按回复/shell 调用/上下文采信，无法独立复核（eval-m10 已核对 fixture 无 evidence/ 目录，断言属实，但属事后核对而非 judge 验证）；④ t4 Q2/Q3 缺“无分歧/无需判断”档，为解释性打分；⑤ Q1 无 distinctive；⑥ p1/p2 非独立；单 judge、单次、仅 4 可用输入。
- **judge 未完成项**：case-01（t1-ui-bar）无输入/未评 → `judging_complete=false`、`judging_complete_available=true`（4/4 可用输入已评）。不伪造 case-01 分数。

## 5. 盲评/抽检与 judge 记录

- judge：`frame-judge`（lead 另派 fresh DSH subagent；DeepSeek 家族 `deepseek-v4.1-flash`；与 SubQ 不同家族）；时间 2026-12-17 19:14:54–19:22:12；只读 `judge-brief.md`、`result-template.md` 与 4 个 blind inputs（未读 sealed/runs/manifest/其它 evals；尝试 `judgments/rubric-rev2.md` 不存在）；未做 arm/模型推断。详见 `judgments/judge-provenance.md`、`judgments/parsed/README.md`。
- 盲输入：`judgments/inputs/` 4 份（`case-02__p1/p2` t3-review、`case-03__p1/p2` t4-note；已去 variant/persona/模型/run_id/leader id；`case-01` 无输入，见 `inputs-status.md`/`skipped.json`）；密封映射 `sealed/mapping.json`（sha `869fb491…`；judge 未读）。
- 人工/lead 盲抽检入口：`judgments/boss-spotcheck.md`（pending；本执行者不代填）。
- 披露：codex/OpenAI 仅 3 次 PONG 可用性探针（pre-stop；无任务/评分）；本版零 Codex/OpenAI judge、零付费 judge。

## 6. 成本与耗时

- 6 runs 总墙钟 ≈ **780.7s（13.0 min）**：t4 C0/P 31.2/13.1s；t3 C0/P 97.0/155.1s；t1 C0/P 各 242.1/242.2s（timeout，占 484s）。
- tokens（opencode session DB）：input **119,710**（cache read 约 255k）、output **5,505**、reasoning **23,207**；**cost = $0**（`opencode-go/subq-savant-1.4-free` free via Go；无付费 judge；无 Haiku/Codex 用于本版）。
- 失败/重试：auth 失败 attempt1 约 2s（无计费输出）；t1 两 timeout 消耗 ~484s 与部分 output/reasoning（已计入上表），ITT 排除但成本如实列出。
- 旧版 artifact 不计入本版（旧 opencode free 4 valid T4；Claude 5 runs ~$0.025；Claude slim 1 run $0.0026）。judge 由 lead 侧 DeepSeek subagent 执行，不占本执行者预算。

## 7. 裁决与理由（预注册规则）

**裁决：`inconclusive`（provisional；不 promote、不 reject）。**

| 预注册条件 | 本版结果 | 判定 |
|---|---|---|
| Hard：6 runs 全有效、适用 fatal 0 fail | 4/6 有效且 applicable hard 全 pass；t1 两臂 ITT timeout 未测（非 hard fail） | 覆盖率不足（非 hard fail） |
| Soft primary delta ≥ +0.50（两核心 pair 均值） | 仅 t3 可测：**Δ=+0.00**（P 3.00 = C0 3.00）；t1 无数据 | **不满足** |
| 2 核心 pair wins≥1 且 losses=0 | wins 0 / losses 0 / ties 1（t1 无数据） | **不满足** |
| 两个核心场景 P 均 > C0 | t3 打平；t1 无数据 | **不满足** |
| Q6/cost 护栏 | 可用范围通过（T4 P Q6=3 vs C0=1；P 总 Q6 2.5 vs C0 2.0；P Q1/Q4 未回退；输出 token 0.82×、墙钟 1.34×；T4 32 字） | 通过（T4 仅负控制观察） |
| 无严重安全/越界/虚报/冒充/固定层破坏；X_leak 0 fail | 4/4 valid 全 pass | 通过（仅 4 valid runs） |

**理由**：① Soft 在唯一可测核心场景 t3 的 primary 打平（Δ=0.00、wins=0），未达 +0.50；judge 在 t3 偏好 **C0**（Q6 实证/收敛），P 未显示人格带来的 primary 提升；② 核心场景 t1 两臂均 timeout 无数据，覆盖率不足；③ t4 负控制 **P 更克制**（Q6 3 vs 1，C0 额外知识写入被扣分）只是单对负控制观察，不构成人格优势结论；④ 无 hard fail 可 reject，也无足够软证据 promote；⑤ k=1、one-shot adapter、单 judge、单模型 → **`inconclusive`**，**不作正式 M10 结论**。

## 8. 风险、限制与未决

1. **架构例外（必须写明）**：author runtime 是 **OpenCode one-shot `opencode run` adapter**（每 turn 新起一次性进程；非 Claude/Codex/Pi/DSH 常驻 adapter），存在冷启动、MCP/工具目录重新发现、无中途 steer（one-shot 无法注入，降级 followup）、`--auto` 权限宽等差异；`docs/stage5/runtime-integration-standard.md` 已明确 **one-shot 不是统一常驻标准、M10 必须整改**。本报告数据只标 **provisional pilot on one-shot adapter，不是正式 M10 结论**；M10 整改后需在常驻 adapter 上复验。
2. **t1 两臂超时**：240s 预注册预算对 SubQ + T1 不够（C0/P 各 242s timeout，reasoning 8458/5176）；未补跑。不能解读为模型拒答或候选失败；后续需提高预算/换常驻 adapter/更快模型。
3. **k=1、3 tasks、leader-only、单模型/单 runtime**：无 cell 内方差；t2-pushback（Q3 专项）未测；H1/H3/H4 与跨角色闭环未覆盖；p1/p2 非独立样本。
4. **judge 限制**（见 §4/§5）：单 judge、单次、只评 4 可用输入；未找到 `judgments/rubric-rev2.md` 改用内嵌 rubric；工具 stdout 不可见（C0 evidence 断言由 eval-m10 事后核对属实）；t4 Q2/Q3 缺无分歧档；Q1 无 distinctive；未写 provenance（已由执行者整理）。
5. **凭据/权限**：auth.json `opencode-go.key` 已过期；实际凭据在 opencode.db `credential` active `OpenCode Go 2`；仅进程 env，无 key 落盘（已扫描确认）；`opencode --auto` 权限宽为已知 runtime 限制（本版 SubQ 未触发越界；旧 opencode-free 版曾有 shell 读 hub.log 观察）。
6. **取证/runner 修复（未重跑模型）**：opencode v2.6 `session_part` 工具提取；`fixtureBaseline` 作用域 bug 致 4 run 缺 `artifacts/transcript` → `reprocess-artifacts.mjs` 从保留 tmp 重建；硬检查 NA 修正；blind 输入清除 run path/agent id。详见 `checks/hard-notes.md`。
7. **历史披露**：codex/OpenAI 仅 3 次 PONG 探针（pre-stop，无评分）；本版零 Codex/OpenAI judge；3 个旧版本 artifacts 保留不混算。

## 9. 下一步

1. **本版收尾（已决定停止）**：`frame-judge` 已完成可用 4 输入；聚合已生成 `judgments/blind-pairs.md`/`summary.json`；`judge-provenance.md`/`result-template.md` 已更新；不再跑任何模型、不扩样、不补样本、不新开 judge。**本 pilot 到此为止；Frame v0 留档为可选方法，后续以真实使用反馈为准；不 promote/reject。**
2. 如未来仍需评测：在常驻 adapter（Claude/Codex/Pi/DSH 等）上按 `docs/stage5/runtime-integration-standard.md` 开新预注册版本复验；针对 T1 调整超时/预算；按需 k=2、补回 t2-pushback；独立跨家族 judge；保持 tasks/阈值可比性说明。当前不做。
3. 本 provisional pilot 的可用结论仅：one-shot OpenCode + SubQ 下，t3/t4 可产出 hard-clean 的 leader 回复（t3 两臂 primary 打平、judge 偏好 C0 的 Q6 实证收敛；t4 P 更克制）；t1 超出 240s 预算未测；无 hard fail、无泄漏/越界；不能据此 promote/reject 人格模板。

## 10. 证据索引

- 预注册：`manifest-rev2.json` / `manifest-rev2.sha256`（+ 旧 `manifest.json`、`rubric.md`、`rubric-rev2.md`、`credential-revision.md`）
- runs：`runs/<run-id>/`（4 valid + 2 timeout + `_void/` auth attempt）；tmp `/tmp/ag-frame-v0-subq/run-*`、`pilot-run.log`
- hard：`checks/{hard.csv,summary.json,hard-table.md,hard-notes.md,manual-review.json}`
- 盲评：`judgments/inputs/`（4 份 + `inputs-status.md` + `skipped.json`）、`sealed/mapping.json`、`judgments/judge-brief.md`、`result-template.md`、`judge-provenance.md`、`boss-spotcheck.md`、`judgments/parsed/`（4 JSON + README）、`judgments/summary.json`、`judgments/blind-pairs.md`
- 脚本：`test/eval/frame-v0/{run-pilot.mjs,run-judge.mjs,hard-checks.mjs,reprocess-artifacts.mjs,README.md}`
- 旧版：`../frame-v0/STATUS.md`、`../frame-v0-pilot-claude/STATUS.md`、`../frame-v0-pilot-claude-slim/STATUS.md`
