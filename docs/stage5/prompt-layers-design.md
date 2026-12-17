# Stage 5 设计：固定协作流程 + 可编辑角色人格 / 模板 / Skills 权限

- 状态：**M9 已按方案实现并通过 boss 审阅（2026-12-17）；本稿保留为实施前设计基线（实际落地与差异以 [m9-review.md](m9-review.md) 为准）**；写作时 M10 进行中、首批评测尚无结果。**当前状态（2026-12-17 收口）：M10 已完成**——OpenCode 常驻整改完成（见 [m10-closeout.md](m10-closeout.md)）；首轮 pilot（`frame-v0-pilot-subq`，见 [report.md](evals/frame-v0-pilot-subq/report.md)）已收尾，裁决 `inconclusive`（provisional one-shot adapter；不 promote/reject），boss 已决定暂停 prompt/skill 深度测评、Frame v0 留档为可选方法；候选 prompt/skill（[prompt-skill-candidate-01.md](prompt-skill-candidate-01.md)）已交 boss 看；方法见 [`prompt-skill-frame.md`](prompt-skill-frame.md)（本稿不重复）。
- 范围：只定“放哪一层、怎么编辑、怎么存、怎么选”；具体 workflow / 人格 / skill 文案由 Frame + boss 定，本稿不写、不评。
- 对齐 boss 分层：固定 prompt 只留 **平台介绍/能力** + **协作流程**（brief / leader 经 niuma / secretary 职责 / leader→boss rollup）；必要工具/安全硬边界固定但不算人格。Secretary 人格可编辑；Leader 人格是多套模板（创建时选、改后可存自定义复用）；非平台自带 skills 由 boss / leader / secretary 自建；niuma 专属 prompt 仍由 leader 配（niuma 是否自建 skill 未定）。
- 层命名与 Frame 对齐：**L0 固定层**（PlatformIntro + CollaborationWorkflow）、**L1 执行边界**（HardRules / 工具事实 / 身份 / 审批 / 安全）、**L2 人格**（Persona / 模板）、**L3 Skills**；注入顺序见 §2（L1 虽最后注入，归属仍是执行边界、不是人格）。

## 1. 现状审计（代码事实）

### 1.1 Prompt 组装、存储与生效

- 组装在 `internal/domain/agents/config.go`：`FinalInstructionsWith` 顺序 = `PlatformIntro()`（固定）→ `RoleCommon(eff.Role)` 或 config.toml `[prompts].role_{leader,niuma,secretary}` 全局覆盖（`PromptOverrides.roleCommon`）→ `eff.Prompt`（“专属 prompt（`<role>` 配置）”）→ prompt 模式 skills 块 → `hardRules()`（assistant text 不送达；`room_say`；`no_reply`）。`FinalInstructions(eff)` = 空覆盖 + prompt 模式。
- `EffectiveLeader/EffectiveNiuma`（同文件）：leader `Prompt`=自身 cfg；niuma 默认继承 leader 的 `Prompt`（`applyConfig` 复制，再被自己非空 Prompt 覆盖）；skills 不继承（leader 层 `withSkills=false`）。
- `Effective.RoleTemplate` 是 **general/dev/qa**（`platformDefaults`/`NormalizeRoleTemplate`，用于团队角色模板标签），与人格模板无关；新字段**不得复用 `roleTemplate` 名**。
- **缺口（现状 bug）**：`internal/app/agent_view.go:69 effectiveConfigFor` 对非 niuma（含 secretary）一律 `EffectiveLeader(selfCfg)`，而 `EffectiveLeader` 的 `eff.Role` 固定为 `leader`（`applyConfig` 不复制 `cfg.Role`）→ secretary 实际注入 `RoleCommon(leader)` / `roleLeader` 覆盖，`RoleCommon(secretary)` 在 `FinalInstructionsWith` 未生效；`AG_AGENT_GUIDANCE=RoleCommon(agent.Role)` 虽对但只是 fallback。
- 注入 `internal/app/agent_view.go:335 buildAgentSpec`：`AG_AGENT_SYSTEM_PROMPT`=拼好的 `finalPrompt`，`AG_AGENT_GUIDANCE=RoleCommon(agent.Role)`；DSH 用 `SkillModeNative`（skills 不折进 prompt，Node runtime 物化 `prompt/system.md`、`skills.json` 等），其余 runtime prompt 模式折入；`internal/runtime/prompt.go` 只注入 app 最终文本（SystemPrompt 优先于 Guidance），不再重排。
- 存储：`agents` 无 prompt 列；prompt/skills 都在 `agent_configs.config` JSON（`agents.Config`）；编辑 `PATCH /api/v1/agents/{id}/config`（`UpdateAgentConfigBy` JSON merge-patch，写 `agent_config_audits` 前后快照）；创建走 `CreateAgentInput.Prompt` → `DefaultLeaderConfig`。Secretary：`CreateSecretary` 接受 `prompt`/`systemPrompt` → `cfg.Prompt`；`GET /secretary.prompt` 返回；编辑同用 PATCH config。
- 默认来源：后端**没有** leader/secretary 默认 prompt；仅前端常量 `DEFAULT_LEADER_PROMPT`（`Onboarding.vue`、`CreateLeaderDialog.vue`）与 `DEFAULT_SECRETARY_PROMPT`（`Onboarding.vue` + `web/src/lib/settingsView.ts`，供 `SecretarySection`/`SecretaryCreateDialog`；三处重复）。API 直接建 agent 不填 prompt → 只有固定层。
- 默认 skills：leader 省略 `skills` 时取 `defaultSkillSelection()`（enabled+defaultSelected）；secretary 硬编码 `DefaultSecretarySkills=["secretary-duty"]`（UI 也特判）；niuma 无默认、不继承。
- 暴露/UI：`GET /meta.promptDefaults{platformIntro,roleLeader,roleNiuma,roleSecretary}`（`shared.PromptDefaults`）；Settings → 提示词（`SettingsPage.vue` 06，`settings-section-prompts`）编辑三者 → `PATCH /settings` 写 `config.toml [prompts]`（`agent_view.promptOverrides()` 读）；`LeaderConfig.vue` / `LeaderConfigPanel.vue` 02 显示“平台介绍 + 全局 leader 通用职责 + 专属 prompt”；Onboarding 秘书/leader 两步 prompt 输入；Settings → Secretary 字段 “System prompt”；TeamPanel/CreateWorkerDialog 编辑 niuma “专属 prompt”；secretary 的 `settings_update` MCP 白名单含 `prompts.role*`。
- 生效：persona/prompt 改动只写 DB，下次 runtime spawn 才生效（唯 niuma skills 有 `reloadNiumaAfterConfig` stop+start 热更）；`StartAgent` 对 idle/running 直接 no-op（须 stop→start），现有“下一次对话/start 生效”提示不准确。

### 1.2 Skills 现状

- 表 `schema_v4.sql skills`：`id`(slug PK)/`name`/`description`/`body`/`created_by`/`created_by_kind`/`default_selected`/`enabled`/timestamps；无其他迁移。种子 `internal/infra/sqlite/db.go seedPlatformSkills`：从 `internal/domain/agents/skills/*.md` 写 9 个 `created_by_kind='platform'`；5 个 `default_selected`（platform-model、boss-alignment、team-delivery、task-execution、team-roles）；`secretary-duty` 在 v7 单独补种、不默认；正文中文。
- 服务 `internal/app/skills.go`：`Create/Update/DeleteRepoSkill(ctx, actorID, actorKind, …)`；`Update/Delete` 仅当 `actorKind=="leader"` 时校验 `created_by_kind=='leader' && created_by==actorID`；**leader 可设 `defaultSelected`/`enabled`** → 缺口：leader 能把自建条目标成全局默认，影响所有新 leader；slug rename 事务内改写全部 `agent_configs.skills` 引用；delete 后引用跳过；audit `skill.create/update/rename/delete`。
- MCP：`skill_list/get/create/update/delete` 全部经 `loadLeaderActor`（仅 `role==leader`），secretary/niuma → `TOOL_FORBIDDEN`；`tools/list` 对任何角色返回同一 65 个工具（不在列表层过滤）。leader 可读全部 enabled（含 platform），只能改删自己创建的。
- Boss：HTTP `/api/v1/skills` GET/POST/PATCH/DELETE（`hub/handlers.go`，`actorKind="boss"` 绕过归属，可改/删/重命名 platform 种子）。UI：Settings → Skills 仓库（`SkillsRepoSection`/`SkillEditorDialog`）；`SkillChecklist` 复用于 leader 创建/配置、secretary 创建/配置、niuma 创建/编辑；`stores/skills.ts selectable()`=全部 enabled、`defaultSelection`=enabled+defaultSelected；`SkillChecklist` 展示“默认”标签。现无 `created_by_kind='secretary'` 入口。
- 选择/物化：`validateSkillSelection`（存在且 enabled）；`hydrateEffectiveSkills` 跳过缺失/禁用；`CreateLeaderBy` 省略 skills 取 defaultSelected；`CreateSecretary` 默认 `secretary-duty`；niuma 仅显式；native runtime 读物化文件，prompt 模式折入并标“建议性最佳实践，不是硬规则”。

### 1.3 与旧稿/现有文档冲突

- `docs/stage5/role-layer-guidance.md`（旧分层）：角色是谁/职责写在**固定 `RoleCommon`**（英文长文人格），详细 how-to 放角色默认 skill（提出新增 `leader-duty`/`niuma-duty`，现未种）；与新决定冲突：固定只留平台介绍 + 协作流程；人格可编辑（secretary 一份、leader 模板）；skills 由角色自建，**不预置 role-duty 默认**。`docs/stage5/README.md` 的“角色层平台提供 prompt/skills”表述亦部分过时（本轮不改这两份）。
- 现有全局 `role_*` 三合一覆盖（Settings 06 + E2E `19-prompt-settings.spec.mjs`）属旧模型：一段全局文本替换整层角色，违背“每 agent 人格 / 模板可选 / 固定层不动”。

## 2. 目标 Prompt 分层与组装

| 层（Frame 名） | 内容 | 归属 / 可编辑 | 存储 | 说明 |
|---|---|---|---|---|
| L0 固定 | PlatformIntro | 产品固定（代码） | 常量 | 平台是什么 / 价值 / 能力 |
| L0 固定 | CollaborationWorkflow | 产品固定（代码；Frame/lead 定文案） | 常量 | 所有角色共享一份：brief、leader 经 niuma、secretary 职责、rollup 契约 |
| L2 人格 | Role Persona | 可编辑：leader 模板复制 / secretary 单份 / niuma 由 leader 配 | `agent_configs.config.prompt`（+ 可选来源 `personaTemplateId`） | 角色是谁、背景/审美/判断/口吻/底线；不得覆盖或删除固定层 |
| L3 Skills | 选中 skills | 选择自共享仓库；自建范围见 §3 | `config.skills` + `skills` 表 | prompt 模式折入（在 persona 之后）；DSH native 物化文件、不折入 |
| L1 执行边界 | HardRules | 产品固定（代码） | 常量 | 工具事实 / 安全 / 身份 / 审批 / `room_say` / `no_reply`；非人格；最后注入保 recency |

- **注入顺序**：`PlatformIntro → CollaborationWorkflow → Persona → Skills(prompt 模式 only) → HardRules`；建议实现 `internal/domain/agents/prompt_layers.go` 的 `FinalInstructionsFor(eff Effective, mode SkillMode)`。
- `RoleCommon`、`PromptOverrides`、`FinalInstructionsWith` 退役；`agent_view.promptOverrides()` 删除；`buildAgentSpec` 的 `AG_AGENT_GUIDANCE` 改 `CollaborationWorkflow()`（与 fallback 一致）；`effectiveConfigFor` 必须显式 `eff.Role = agent.Role`（修 §1.1 secretary bug）；`runtime/prompt.go` 与 prompt 物化逻辑不动。agent detail / preview / spec 共用同一组装函数。
- **固定 workflow 的契约点**（不写文案，Frame 写；建议所有角色共用同一段，角色侧重交给 persona）：
  1. leader→niuma 用 **brief**：目标 / 范围 / 验收标准 / 时限；niuma 回执与交付带结论、证据、未决；阻塞/变更先回报 leader；
  2. leader **通过 niuma 完成工作**：niuma 不直接对 boss/其他 leader；leader 不绕过团队单干（措辞由 Frame 定）；
  3. **secretary 工作内容**：帮助 boss 使用 Hub，并按 boss 指示做传话/文书/记录（如会议纪要→项目知识库、转达决定）；经 leader 推进、不直接指挥 niuma、不替 boss 决策、不冒充 boss；没有自主决定权；
  4. **leader→boss rollup**：结论先行、选项+建议、风险/待决、一次一个待办；
  5. 工具/审批/身份/安全等硬边界只在 L1，不在 workflow 重复。
- **旧 `role_*` 全局覆盖**：从组装与 UI **移除**（不保留、不映射成模板）：`config.toml [prompts]` 三字段仅保留解析一版并忽略（启动 warn）；Settings 06 去掉三个 textarea；`/meta.promptDefaults` 去掉 role*；`settings_update` 白名单/文案移除 prompts；不把旧职责文本灌进 persona（会与固定 workflow 重复并夹带规则）。
- **Secretary**：Settings → Secretary 的 “System prompt” 改名“Secretary 人格（Persona）”，仍存 `agent_configs.prompt`、仍走 `PATCH /agents/secretary/config`；默认来自后端 `DefaultSecretaryPersona()`（新建时写入；旧空值组装时回退）；固定层始终注入；可加“恢复默认人格”。
- **Leader 模板**：新表 `persona_templates`（§3）。内置 3–5 套（示例 id：`leader-design-veteran`、`leader-eng-pragmatic`、`leader-product-delivery`；正文 Frame/boss 填）`builtin=1, role='leader'` 只读不可删；custom 由 boss 建（“另存为我的模板”= 复制 body POST 新建）。
  - 创建 leader：UI 选模板 → 预填**可编辑** textarea → 提交 `prompt` + `personaTemplateId`；后端优先级：`prompt` 非空用之；否则 `personaTemplateId` 模板 body；否则默认内置模板 body。
  - `personaTemplateId` 仅作 provenance 存 `config` JSON（不建 FK、不联动）；**模板更新永不回写既有 agent**；只有显式“从模板重新套用”才覆盖当前 prompt；已有 leader prompt 原样保留为自选人格，空 prompt 组装时回退默认内置模板。
  - **Frame 的“无人物模板”基线**：`personaTemplateId:"none"`（或 `noPersona:true`）显式跳过 persona 与默认回退；仅 API/评测使用，默认创建仍用内置默认模板。
- **Niuma**：不做模板库；`worker_spawn`/TeamPanel 的 prompt 即 leader 为它配的专属人格；**改掉“空 prompt 继承 leader Prompt”**（否则 niuma 扮演 leader 人格），persona 与 skills 一样不继承；空时回退内嵌 `DefaultNiumaPersona()`（Frame 文案，非模板库）。

## 3. 数据 / API / UI / MCP 最小改动

- **Schema v9（唯一新表；推荐，不复用 skills/config）**：
  `persona_templates(id TEXT PK, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', body TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'leader', builtin INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, sort_order INTEGER NOT NULL DEFAULT 0, created_by TEXT NOT NULL, created_by_kind TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`。
  - `schema_v9.sql` 纯 additive + 内嵌种子（`internal/domain/agents/personas/*.md`，`INSERT OR IGNORE` by id）。
  - `skills` 表**不改**（`created_by_kind` 直接接受 `secretary`/`boss`）；`agent_configs.config` 增可选 `personaTemplateId`（仅来源）；`agents` 不变；不删 `[prompts]` 解析字段。回滚 v8 二进制忽略新表；旧数据不迁移。
- **HTTP**：
  - 新增 `/api/v1/persona-templates`：`GET`（boss；`?role=leader&includeDisabled=`）、`POST`（custom）、`PATCH /{id}`（custom；builtin 推荐全只读）、`DELETE /{id}`（仅 custom；已用 agent 保留其 prompt 副本）；audit `persona_template.*`。
  - `POST /api/v1/agents` 增 `personaTemplateId`（`CreateAgentInput` 新字段，勿复用 `RoleTemplate`；MCP `agent_create` 可选透传；`"none"` 为无人物基线）。
  - `GET /api/v1/agents/{id}/prompt-preview`：返回 5 层 key/来源/文本 + workflow version / personaTemplateId；或并入 detail 派生字段（推荐独立只读 endpoint）。
  - `/meta.promptDefaults` 改为 `{platformIntro, collaborationWorkflow, hardRules, defaultSecretaryPersona, defaultNiumaPersona, defaultLeaderTemplateId, promptVersion}`（删 role*）；`/api/v1/settings` 的 prompts 弃用；`/api/v1/secretary`、`/api/v1/skills` 契约不变。
- **MCP / 权限**：
  - `loadLeaderActor` → `loadSkillActor` 允许 `leader|secretary`；handlers 以 `actorKind=actor.Role` 调 service；`Update/DeleteRepoSkill` 权限（**2026-12-17 boss 调整**）：**secretary 可改/删除 platform 固定 skill 以外的一切**（leader / secretary / boss-created）；**leader 可改/删任何 leader 创建的 skill**（含其他 leader 的；不能 platform / secretary / boss-created）；boss HTTP 不变（overrides all）；niuma `TOOL_FORBIDDEN`。
  - **`defaultSelected` 仅 boss 可设**：leader/secretary 创建强制 false、更新传 true → `TOOL_FORBIDDEN`（推荐显式拒绝）；`enabled` 按上述改/删权限可改；`skill_list/get` 对 leader 与 secretary 均可读全部 enabled（含 platform/他人条目，供选用）；niuma 维持 `TOOL_FORBIDDEN`。
  - 工具总数仍 65、`tools/list` 不按角色过滤，工具描述说明新权限矩阵（leader 可改 leader-created；secretary 可改除平台固定外；niuma 不可用；defaultSelected 仅 boss）；audit 沿用 `skill.*`（actor=操作 agent id）；暂不新增 secretary 自选/改自己 config 的 MCP（选择仍由 boss 界面，见 §6）。
- **UI**：
  - 共享 `PersonaTemplatePicker`/“保存为我的模板”对话框（下拉+预览+可编辑 textarea+另存），接 `CreateLeaderDialog`、`Onboarding` leader 步骤、`LeaderConfig`/`LeaderConfigPanel` 02；02 = 固定层只读预览 + 人格 textarea（保留 `config-prompt-input`）+ 从模板选/另存为模板；niuma TeamPanel 文案改“niuma 人格/分工（仅此 niuma，由 leader 配置）”。
  - Onboarding secretary / Settings → Secretary：改用后端默认人格（`/meta`），字段标签“Secretary 人格（Persona）”，固定层只读预览；删除三处重复 prompt 常量。
  - Settings 06（`/settings/prompts` 路由保留）：固定提示词只读预览 + 模板库管理入口（或并入“提示词与人格模板”section）；`SkillsRepoSection`/`SkillEditorDialog` 增加归属标签（平台自带 / 老板 / Leader / Secretary）并锁定非 boss 的“默认选中”。
  - 前端 `meta.ts`/`settingsView.ts` 类型与默认常量同步；旧 `role*` 编辑删掉；E2E 19 重写。
- **生效**：persona 保存后对 **idle** 的 leader/secretary 复用 `reloadNiumaAfterConfig` 式 stop→start（保留 session）热更；running 时提示“下一回合/下次启动生效”；niuma skills 现有热更保留（代码量小，Frame 改 prompt 可立即 A/B）。

## 4. 迁移与默认内容策略

- 现有验收/开发库：只跑 v9 增表 + 种子；所有既有 leader/secretary/niuma 的 `config.prompt` 原样视为已选人格（不再叠加 `RoleCommon`/`role_*`）；空 prompt：leader → 默认内置 leader 模板 body、secretary → `DefaultSecretaryPersona()`、niuma → `DefaultNiumaPersona()`（不继承 leader）；旧 `[prompts].role_*` 非空仅 warn 忽略。v1 首次发布，不做旧 role 文本迁移。
- 默认内容 **owner = Frame/boss**：workflow 文案、3–5 套 leader 内置人格、secretary 默认人格、niuma 默认人格；本设计只给槽位/ID/约束：每套 persona 建议 120–250 词、第一人称人物设定（背景/审美/判断/口吻/底线/与 boss 的相处），不复述固定流程与工具规则、不写安全边界；与 skills 一样内嵌 markdown、随版本走；套内模板/技能正文语言统一（§6），UI 文案中文。

## 5. 测试与验收影响

- 单测：`agents/config_test.go` 重写（新层序、固定层恒在且不可被 persona 遮蔽、移除 overrides、niuma 不继承 leader prompt、secretary 用自身 role、native 不折 skills、`"none"` 无人物基线）；新 `persona_templates` 仓储/种子/CRUD/只读内置/复制/审计 + `agent_configs` provenance；`app/skills_test.go` 增 secretary 自建、改删自己、不能改他人/platform、`defaultSelected` 被拒、niuma 仍 forbidden；保留 rename 引用改写与 audit；`admin_tools_m7_test`/onboarding 测试去掉 prompts；`effectiveConfigFor` secretary 回归；prompt-preview 层序/来源；sqlite v8→v9 迁移/种子/重复 seed 测试。
- E2E/接口：`19-prompt-settings.spec.mjs` 重写（固定层只读 + 模板 CRUD + 创建 leader 选模板/另存/自定义 persona）；`16-skills.spec.mjs` 适配归属标签/默认锁；`m7-03-settings-secretary.spec.mjs` 标签与默认人格；Onboarding/LeaderConfig/TeamPanel 文案与契约；其余 E2E 29/29 基线保持。`make check` + 单 runner E2E；distributed F1–F11 不依赖 prompt 文案，回归确认。

## 6. 开放问题（默认推荐）

1. **niuma 是否自建 skill**：默认否（保持 leader 管 niuma + `skill_*` forbidden）；要开只需把 niuma 加入 `loadSkillActor` + ownership。
2. **模板库作用域**：默认实例全局（当前单 boss/单 workspace）；`role` 字段预留，不做 per-boss 隔离。
3. **Secretary 模板**：默认只一份可编辑人格 + 默认常量；若以后要“创建时选秘书人格”，复用 `persona_templates(role='secretary')` 即可。
4. **模板变更是否联动既有 agent**：默认不联动（复制 + provenance）；仅显式“重新套用”覆盖。
5. **语言**：模型可见的 workflow / persona / skills 统一单一语言、不混；推荐先沿用 2026-12-16 反馈的英文 prompt/skill 正文（现有 platform skills 中文，待 Frame 统一），最终 Frame 定；UI 中文。
6. **平台自带 skills 是否允许 boss 改删**：默认保留现状（boss HTTP 可管理，UI 标“平台自带”）；leader/secretary 不可改删。**leader/secretary 是否要 MCP 自选自己 skills**：默认沿用 boss 界面选择，本轮不加自选工具。

## 7. 与 Frame 的接口（控制面 / 快照，不重复评测方法）

- **可变候选**：① 固定 `CollaborationWorkflow`（代码常量 + `PromptWorkflowVersion`；Frame 以构建变体/分支切换，不设 UI 编辑；可加 dev/eval-only env 覆盖便于 A/B）；② 内置 `persona_templates` body（内嵌种子，可按构建/分支替换）与默认 secretary/niuma persona；③ 运行时 custom template / agent persona（`POST /persona-templates`、`POST /agents` 的 `personaTemplateId/prompt`、`PATCH /agents/{id}/config`、`PATCH /agents/secretary/config`、`"none"` 无人物）；④ skills 选中集合/自建（`/api/v1/skills` CRUD、config `skills`、leader/secretary MCP `skill_*`）；⑤ skills 注入模式由 runtime 决定（DSH native / 其它 prompt）。
- **版本/快照/导出**：`/meta.promptVersion{platformIntro, workflow}`；`/agents/{id}/prompt-preview` 逐层文本+来源（workflow 版本、personaTemplateId、skills ids）；`GET /agents/{id}` config 可复现输入；Node `prompt/system.md` + `meta.json` 是实际注入物（可扩展 layers/version）；建议加 boss-only `GET /api/v1/prompt-config/export`（固定层正文+版本、全部 templates、全部 skills、选定 agents 的 config）供 Frame 固化候选快照与复现。评测结果记录 workflow 版本 + template id/body hash + skill ids。
