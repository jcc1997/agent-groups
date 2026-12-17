# M9 角色层落地审核包（2026-12-17）

> **后续状态（2026-12-17 收口）**：M10 已完成——OpenCode 常驻整改收口见 [m10-closeout.md](m10-closeout.md)；首轮 pilot `frame-v0-pilot-subq` 已收尾，裁决 `inconclusive`（provisional one-shot adapter；不 promote/reject），boss 已决定暂停 prompt/skill 深度测评、Frame v0 留档为可选方法（[report.md](evals/frame-v0-pilot-subq/report.md)）。下文 M9 审阅时点记录中的“M10 已启动/进行中、首批评测尚未有结果”保留为历史。

- 状态：**M9 已通过 boss 审阅（2026-12-17）；审阅反馈已并入（managing-up / task-framing / glossary prompt-v5）；M10 已启动/进行中（2026-12-17 开始；历史状态，后续已完成，见上方）**
- 审阅结论：boss 确认「**OK 没问题；接下来下个 milestone 就行**」（此前「OKOK 很好没问题，按照你说的来做」）；M9 通过审阅，进入 M10；M11–M14 未开始，Stage 5 进行中（未完成）。
- **后续（M10，2026-12-17）**：M10 新增 `project-playbook` 为第 7 个内置 skill、leader 默认 6 → **当前 7 内置 / leader 默认 6**（见 [Stage5 README](README.md) §0.1）；M10 **prompt-v6** 追加 trust / cross-family reviewer 两条固定 L0 规范（术语定义不变）；**M10 首轮 pilot 已收尾：SubQ slim 4 valid / 2 timeout（ITT），judge 不同家族 4/4 blind inputs → t3 C0 偏好、t4 P 偏好、primary Δ0 → `inconclusive`（provisional；one-shot adapter；不 promote/reject）**；**boss 决定不再扩大 prompt/skill 深度测评，Frame v0 留档为可选方法**（[report](evals/frame-v0-pilot-subq/report.md)）；**本包为 M9 快照，仍按 6 内置 / leader 默认 5 / 退役 5 / prompt-v5 记录**。
- 范围一句话：**固定 L0（PlatformIntro + CollaborationWorkflow + hardRules + `Terms we use` glossary prompt-v5：Frame / Brief / Swarm / Handback / Rollup / Playbook）→ 可编辑 Persona 模板（5 内置）→ skills（6 内置 / 默认矩阵 / 归属权限）+ boss memory 权限 + 通用 `managing-up` skill**；Secretary 新低自主定位；niuma 不继承 leader 人格。
- **审阅反馈 addendum（2026-12-17，已实施）**：boss 审阅 M9 后两条反馈已落地——① `boss-communication` → **`managing-up`**（英文职场词，中文名仍「与 boss 沟通」；旧别名 `boss-communication` 仅清理遗留 platform 行）；② **`task-framing` 替代 `requirement-design`**（`task-framing` 接任务先定框，正文含原 requirement-design 的正式需求规则：goal/constraints/单一 acceptance、可独立验证 task、`depends_on`、只能通过验收关闭；`requirement-design` 退役）。**当前内置 6**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`review-practice`；**leader 默认 5**（platform-model / managing-up / team-delivery / task-execution / task-framing）；secretary 默认仅 `managing-up`；niuma 无默认；**退役 5**：`boss-alignment`、`team-roles`、`secretary-duty`、`git-workflow`、`requirement-design`。
- 上游：[prompt-skill-frame.md](prompt-skill-frame.md)（`frame-v0` 已冻结）、[prompt-layers-design.md](prompt-layers-design.md)（设计稿）、[M9 前序状态](README.md) §0.1。

## 1. 你可以看什么（中文审核入口）

| 文件 | 看什么 |
|---|---|
| [m9-builtin-personas.md](m9-builtin-personas.md) | 固定 L0 文案 + **5 套内置 Persona** 的英文原文与中文对照（模型实际只收英文原文） |
| [glossary.md](glossary.md) | Agent-facing 术语：**Frame / Brief / Swarm / Handback / Rollup / Playbook** 的完整定义与关系（已嵌入固定 L0 `Terms we use`，prompt-v5；**不是 skill**） |
| [managing-up-skill.md](managing-up-skill.md) | 通用 `managing-up` skill 英文正文 + 中文对照（已作为 M9 内置 skill 落地；由 `boss-communication` 改名，M9 审阅反馈） |
| [task-framing-skill.md](task-framing-skill.md) | `task-framing`（接任务先定框）英文正文 + 中文对照（已作为 M9 内置 skill 落地，替代 `requirement-design`；含正式需求规则） |
| [prompt-skill-candidate-01.md](prompt-skill-candidate-01.md) | 候选 01：`leader-design-veteran` 人格 + `ui-standards` skill 示例及中文对照（示例来源，非当前内置原文） |
| [project-playbook-skill.md](project-playbook-skill.md) | M10 候选：项目层生长 skill（`project-playbook`；先给看，**未 seed**；lead 已更新 Goal/范围：专业化高效 + 工具链/流程/质量 + 范围示例） |
| [prompt-layers-design.md](prompt-layers-design.md) | 分层设计稿：固定层 / Persona / Skills / 权限与存储方案 |
| [prompt-skill-frame.md](prompt-skill-frame.md) | Frame v0：M10 实测的评价方法与预注册规则（尚未运行） |

UI 入口（可点开对照）：`/leaders` → 创建 leader（模板选择/预览/另存）；`/leaders/:id/config`（02 提示词：固定层只读 + 人格编辑 + Prompt Preview）；`/settings/prompts`（06 固定层预览）；`/settings/secretary`（Secretary 人格）；`/settings/skills`（6 内置 skills / 权限 / 默认选中）。

## 2. 实际行为（以当前代码为准）

- **Schema v9**：新增 `persona_templates`（`id/name/description/body/role/builtin/enabled/sort_order/created_by/created_by_kind/timestamps`）；**5 内置**：`leader-design-veteran`（default）/ `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`。内置只读；custom 由 boss CRUD；创建 leader 时 copy-on-create + 记 provenance（`personaTemplateId`，仅来源不联动，模板更新不回写已有 agent）；`"none"` 为无人物基线（仅 API/评测使用）；`GET /api/v1/agents/{id}/prompt-preview` 返回 **5 层**（固定 L0、Persona、Skills、HardRules 等来源/文本）。
- **Prompt 组装**：`PlatformIntro → CollaborationWorkflow → Persona → Skills（prompt 模式折入；DSH native 不折）→ HardRules`；旧 `RoleCommon` / `PromptOverrides` / `role_*` 注入**已移除**；legacy `config.toml [prompts].role_*` 仍解析但忽略 + warn。**Secretary 现在使用自己的角色层**（旧 bug 修）；**niuma 不继承 leader prompt**（旧 bug 修；空时回退 `niuma-default`）。Secretary 定位改为**低自主助理 / 文书**：按 boss 指示传话、会议纪要、知识归档，不自行决策。
- **术语表（2026-12-17 审阅反馈，prompt-v5）**：`Frame / Brief / Swarm / Handback / Rollup / Playbook` 已写入固定 L0 `CollaborationWorkflow` 末尾的 **Terms we use** 段——所有角色、所有 runtime 都直接收到，**不是 skill、不占内置 skill 名额、不依赖默认选中**；`glossary.md` 是审核/说明版。`PromptVersion` 由 prompt-v1 升为 **prompt-v5**；`project-playbook` skill 仍是 how to build a Playbook（M10 候选）。
- **内置 skills 6**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、**`task-framing`**（接任务先定框；替代 `requirement-design`）、`review-practice`；**默认 leader 5**（platform-model / managing-up / team-delivery / task-execution / task-framing）、**secretary 默认仅 managing-up**、**niuma 无默认（由 leader 选）**；**退役 5**：`boss-alignment`、`team-roles`、`secretary-duty`、`git-workflow`、`requirement-design`（fresh / 旧库 platform 行清理，用户自建保留；旧别名 `boss-communication` 遗留 platform 行亦清理）；每个 skill 顶部有 `Goal`；`task-framing` 含原 `requirement-design` 的正式需求规则；`platform-model` 旧“只能一条 boss 待办”已修。
- **Skills 权限**：**secretary 可改/删 platform 固定外的一切**（leader / secretary / boss-created）；**leader 可改/删任何 leader-created**；**niuma forbidden**；**`defaultSelected` 仅 boss**；boss overrides all；`skill_list/get` 对 leader/secretary 可读全部 enabled。
- **Boss memory**：`knowledge/boss/`（旧 `boss_memories` 已删）。**leader + secretary 可读 / 写 / 删；niuma 不可**。`managing-up` 指导先读 boss 知识定位再说话、不抛内部术语、把长期信息写回（带日期 append）。
- **旧稿**：[role-layer-guidance.md](role-layer-guidance.md) 仍为**已作废历史参考**；`boss-alignment` 等 5 个旧 builtin 退役（`requirement-design` 并入 task-framing；旧别名 `boss-communication` 仅清理遗留 platform 行）。

## 3. 验证证据（2026-12-17）

- **E2E：32/32 passed**（QA 单 runner，`E2E_HUB_PORT=45990`，1.3m；24 spec 文件 / 32 tests）：从旧 21/29 基线修复 + 适配到 32/32；新增 `21-m9-role-layer.spec.mjs` 2 条、19 重写等；唯一生产缺陷 onboarding `secretary-duty` 旧 id 400 已由 **fe-m9 task-105** 修复。
- **Go tests**：`go test ./... -count=1` 全绿（be-opencode / be-core 实测）；`go build ./...`、`gofmt` / `go vet` 干净；M9 新增 Go 测试覆盖 prompt 层组装、模板 CRUD / 创建复制 / provenance / fallback、skills 权限、boss memory。
- **最终门禁（M9 审阅反馈 addendum 后，lead clean 复跑）**：`make check` **PR gate OK**；E2E **32/32 passed**（单 runner，1.3m）；distributed **F1–F11 ALL PASS 65.1s**（无残留进程）；`go test ./... -count=1` 全绿。

## 4. 已知 / 观察（不阻塞 M9 审阅；M10 / 后续看）

- **M10 进行中（2026-12-17 开始），首批评测尚未有结果（历史）**：Frame v0 + OpenCode 免费模型（可加 Claude）首批评测（Leader 设计型模板 vs 无人物基线、2–3 场景 × k 次 + 负控制）+ `project-playbook` 交付与实测 + 真实 runtime 覆盖；`managing-up` / `project-playbook` 内容待评测。
- 模板“用于 N 个 leader”计数未显示（agent 列表暂无 provenance 反向查询）；persona 保存无自动热更（下次启动 / Stop→Start 生效）；旧 `[prompts].role_*` 仍 parse + GET settings 显示但忽略；obs start/end 记录顺序倒置（14-obs 已改成等两者；非 M9 阻塞）；旧 DB 已存在 builtin 文案不自动刷新（旧数据不保留；fresh 正确）；`platform-model` `skill_get` 可能 >1KB 走 tmp（既有策略）。
- D1 / D3 / D4 / D5 旧 `knowledge/boss/` 权限与旧 skills 清单已按 M9 调整同步（见各文 Stage5 注）；旧 Stage4 验收/ historical 记录未改。

## 5. 审阅结论 / 已确认（2026-12-17）

boss 确认 M9 并指示进入下一 milestone：**「OK 没问题；接下来下个 milestone 就行」**（此前「OKOK 很好没问题，按照你说的来做」）。

已确认（反馈已并入）：
1. 5 套人格文案与默认（`leader-design-veteran` 默认）；
2. 固定 workflow 文案与 Secretary 低自主 / 文书定位；
3. **6 内置 skills**：platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；**leader 默认 5**（platform-model / managing-up / team-delivery / task-execution / task-framing）；secretary 默认仅 `managing-up`；niuma 无默认；**退役 5**：boss-alignment / team-roles / secretary-duty / git-workflow / requirement-design；旧别名 `boss-communication` 遗留 platform 行清理；`task-framing` 替代 `requirement-design`、`boss-communication`→`managing-up`；
4. skills 权限矩阵（secretary 可改 platform 固定外一切；leader 可改 leader-created；defaultSelected 仅 boss；niuma forbidden）与 `knowledge/boss/` leader+secretary 读写；
5. 术语固定 L0 `Terms we use`（glossary **prompt-v5**）：**Frame / Brief / Swarm / Handback / Rollup / Playbook**；Swarm 是 leader 并行打法、Rollup 含持续汇报、Handback 替代 Report；术语表不是 skill（见 [glossary.md](glossary.md)）；
6. 最终门禁：`make check` PR gate OK、E2E **32/32 passed**、distributed **F1–F11 ALL PASS 65.1s**、go test 全绿。

**结论**：M9 已通过 boss 审阅（2026-12-17）；审阅反馈已全部并入。**M10 已启动/进行中（2026-12-17 开始；历史）**：Frame v0 + OpenCode 免费模型首批真实评测 + `project-playbook` 交付与实测 + 真实 runtime 覆盖；尚未有评测结论/交付，下一审核/交付 gate 待 M10 评测结果回写。M11–M14 未开始；Stage 5 进行中、尚未完成。
