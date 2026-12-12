# 38 Flow：提示词与 skill 注入

- 对应提交：`1ffed9a`（Stage 4 整改后；本篇 2026-12-11 补写，覆盖 B1–B3）
- 入口：agent 启动（`POST /api/v1/agents/{id}/start`，niuma 创建后也会自动启动）；配置变更走 `PATCH /api/v1/agents/{id}/config`
- 结果：`<agentDir>/prompt/{system.md,skills.json,meta.json}` 落盘；各 runtime 收到 app 组合好的**最终指令**；skill 文本已折进 `SystemPrompt`，runtime 不单独注入

## 1. 触发与前置

- 配置源：`agent_configs.config`（`prompt` / `skills` / `customSkills` / `roleTemplate` / `language` 等），由 `agents.Decode`/`MergeConfig` 解析；
- 组合归属：**app 层组合**（lead ruling Q1）。`app.buildAgentSpec` 调 `agents.FinalInstructions` 生成最终文本，runtime 层只负责落盘/注入，不重排层级；
- skill 内容来源：`internal/domain/agents/skills/*.md`（`go:embed`，8 个内置）；custom skill 只有 `name` + `description` 元数据，没有正文文件；
- 生效时机：当前实现为下一次 `Spawn`（含 resume），运行中的 agent 不会因为 PATCH 立即换 prompt；**需求（2026-12-12）要求 niuma 的 skills 修改热更**（下一次对话生效、不重启），实现待补（见 §7/§9 #9）。

## 2. 时序图

```mermaid
sequenceDiagram
  participant UI as Web LeaderConfigPanel
  participant H as hub.Server
  participant APP as app.App
  participant DB as sqlite.Store
  participant RT as runtime.Manager/Supervisor
  participant AG as agent 进程

  UI->>H: PATCH /api/v1/agents/{id}/config {prompt,skills,customSkills}
  H->>APP: UpdateAgentConfig
  APP->>APP: MergeConfig → Decode → Validate（ValidateSkillIDs）
  APP->>DB: WithTx(PutAgentConfig version+1 + audit)
  APP-->>UI: 200 AgentDetail（effectiveConfig.skills）

  UI->>H: POST /api/v1/agents/{id}/start
  H->>APP: StartAgent
  APP->>DB: GetAgent / GetAgentConfig
  APP->>APP: effectiveConfigFor（EffectiveLeader / EffectiveNiuma；skills 当前仍并集，2026-12-12 需求已改为无继承）
  APP->>APP: FinalInstructions（六层）
  APP->>RT: Spawn(AgentSpec{SystemPrompt, Skills, Guidance, ...})
  RT->>RT: syncPromptArtifacts（prompt/{system.md,skills.json,meta.json}）
  alt DSH
    RT->>RT: 写 <dshHome>/AGENTS.md
  else Claude / Pi
    RT->>AG: --append-system-prompt <text>
  else Codex
    RT->>AG: thread/start|resume developerInstructions
  end
  AG-->>RT: ready
  RT-->>APP: Spawn 返回
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 配置编辑 | `hub.handleUpdateAgentConfig` → `app.UpdateAgentConfig` | merge-patch；`agents.MergeConfig`/`Decode`/`Validate`；非法 built-in skill id → `BAD_ARG`；事务内写 config 版本 + `agent_config_audits` |
| 解析配置 | `app.effectiveConfigFor` → `agents.EffectiveLeader` / `EffectiveNiuma` | 继承：平台默认 → 角色模板 → leader → niuma；同字段高层覆盖。**skills 自 2026-12-12 需求改为无继承**，当前实现仍按 id 并集、`customSkills` 追加（偏差，见 §9 #8） |
| 组合提示词 | `agents.FinalInstructions` | 六层：平台底稿 → 角色模板 → 个人 prompt → built-in skill 正文 + custom skill 元数据 → 角色 guidance → 硬规则（D2 §8.1） |
| 装配 spec | `app.buildAgentSpec` | `AgentSpec.SystemPrompt` + `Skills[]` + `Guidance`；同时写 `AG_AGENT_SYSTEM_PROMPT`/`AG_AGENT_SKILLS` 环境变量（transition fallback） |
| env fallback | `runtime.normalizeAgentSpec` | 显式 spec 字段优先，缺失时消费 `AG_AGENT_*`；消费后从 env 删除，避免泄漏给 agent 进程 |
| 落盘 | `supervisor.syncPromptArtifacts`（driverproc/DSH 启动路径都调用） | `<agentDir>/prompt/system.md`（marker + 文本，空则删除）、`skills.json`、`meta.json`；目录 0700、文件 0600 |
| DSH 注入 | `syncDSHInstructions` | `<dshHome>/AGENTS.md`，marker 归属；DSH 的 agent-instructions 链读取 |
| Claude/Pi 注入 | `adapters/claude` / `adapters/pi` | `--append-system-prompt <text>` |
| Codex 注入 | `adapters/codex:threadParams` | `developerInstructions`，thread/start 与 thread/resume 都带 |
| fake | `fakeruntime` | 忽略 prompt（仅 E2E/dev） |

## 4. Skill 管理（实现现状与需求差距）

### 4.1 当前目录（编译期）

> 需求（2026-12-12）要求“每个 leader 独立 skill 仓库（创建时复制平台默认，leader 之间不共享）+ 人与 leader 共同管理”；以下是当前实现，不是目标态。

| 项 | 现状 |
|---|---|
| 内置 skill | 固定 8 个，顺序由 `agents.BuiltinSkills` 定义：`platform-model`、`boss-alignment`、`team-delivery`、`task-execution`、`git-workflow`、`requirement-design`、`team-roles`、`review-practice` |
| 内容 | `internal/domain/agents/skills/<id>.md`，`go:embed` 进二进制；`SkillContent` 把首行 `# 标题` 解析成 title，其余为正文 |
| 新增/修改 | 改 `.md` + 更新 `BuiltinSkills` + 重新构建；无运行时上传/编辑 |
| 自定义 skill | `Config.CustomSkills: [{name,description}]`，只作为提示词里的元数据，不落独立文件 |

### 4.2 选择、校验与隔离（无继承；实现现状）

- 选择：leader/niuma 的 `config.skills` 是 built-in id 列表；`agents.Validate` → `ValidateSkillIDs` 拒绝未知 id（`BAD_ARG`）；创建 agent（`DefaultLeaderConfig`）和 PATCH 都走校验；
- **需求（2026-12-12）**：**每个 leader 有独立 skill 仓库**（创建时复制平台默认模板，leader 之间不共享；先选 leader，列表 + 搜索 + 详情编辑；leader 只改自己创建的、boss 改所有；允许删除，启动时缺失即不再包含）；leader 的已选 skills 由人配置；leader 创建 niuma 时从**所属 leader 的仓库**选择，创建后可改并热更（下一次对话生效，不重启）；leader/niuma 无继承、无推荐组合；创建 leader 时默认选中、由人调整；
- **当前实现**：`EffectiveNiuma(leader, niuma)` 仍把 leader 的 `skills` 用 `unionSkills` 并集、`customSkills` 追加；与最新需求不一致，登记为 §9 #8 待修；
- **当前差距**：没有按 leader 隔离的仓库/仓库管理 UI 或工具、没有停用/删除语义；仍有 `ROLE_SKILL_PRESETS` 推荐组合；niuma 的 skills 选择链路不完整（见 §9 #9 与 24 §9 #15–#17）；
- 读投影：`GET /api/v1/agents/{id}` 的 `effectiveConfig.skills` 返回 id 列表、`customSkills` 返回元数据；`inheritedFlags` 给 UI 标“继承自 leader/平台默认”；
- UI：`LeaderConfigPanel.vue` 的 Skills 区（勾选内置、按 `roleTemplate` 推荐 preset、增删自定义 skill 行）→ 同一个 PATCH 接口；
- 审计：config 每次变更写 `agent_config_audits`（before/after、版本 +1），可在配置历史/回滚接口看到。

### 4.3 “管理”的边界

- **需求**：每个 leader 有独立 skill 仓库（人与 leader 共同管理，leader 之间不共享）；**实现现状**没有仓库 CRUD/管理通道；启用/停用只发生在 agent 配置勾选（见 §4.2）；没有 skill 市场；
- 没有原生 skill 发现（不扫描 DSH/Claude 的 skill 目录）：v1 明确由平台组合注入（D2 as-built 增补）；
- 实现现状：skill 内容变更必须重新构建二进制；custom skill 只有名称/描述，不能附正文；需求要求仓库条目有正文并可在线管理；
- 无 skill 使用情况/命中率遥测。

需求依据：Stage1 `17-agent-configuration.md` §3（每个 leader 独立 skill 仓库、创建时复制平台默认、leader 之间不共享、人与 leader 共同管理、leader 的已选 skills 由人配置、niuma 从所属 leader 仓库选择、无继承、无推荐组合、创建 leader 默认选中）；`21-open-decisions.md` B6（skills 无继承）、B7（按 leader 独立仓库）、B8（配置权）、B9（不做推荐组合）、B10–B13（管理形态/权限/删除/热更）；B2（版本/来源）与 B3（导入文件）仍待确认。**“原生 skill 发现”没有需求条目**，是 Stage 4 的 as-built 决策；当前实现没有仓库，仍是内置 embed + 每 agent 自定义元数据。

## 5. 注入落点与产物

| runtime | 注入点 | 说明 |
|---|---|---|
| DSH | `<agentDir>/dsh-home/AGENTS.md` | `dsh-agent-instructions` 读取；marker 归属，正常路径整块重写（resume 幂等）；外部内容存在时追加受管块（见 §7） |
| Claude | `--append-system-prompt` | 由 in-process driver 传入 vendor CLI |
| Pi | `--append-system-prompt` | 同上 |
| Codex | `developerInstructions` | app-server `thread/start`/`thread/resume` 参数 |
| fake | 无 | 仅测试用 |

产物（每次 Spawn 覆盖写，resume 同路径同内容保持稳定）：

- `prompt/system.md`：`promptMarker + 最终文本`；最终文本为空则删除该文件；
- `prompt/skills.json`：resolved `[]Skill`（id/title/content）审计快照，**不单独注入**；
- `prompt/meta.json`：`PromptMeta`（role/leaderId/projectId/worktree/branch/injected/bytes/skills 等）。

## 6. 数据与安全

- 只写文件，不写 DB（config 除外）；`prompt/` 目录 0700、文件 0600；
- 不写 `adapter-config.json`/agent 进程环境变量（`AG_AGENT_SYSTEM_PROMPT` 会被 `normalizeAgentSpec` 消费并删除）；
- DSH 的 `AGENTS.md` 由 marker 标识归属；不属于平台的同名文件不会被静默覆盖；
- 权限边界与 prompt 无关：写操作仍走审批/工具面（D3/D5）。

## 7. 错误与边界

| 情况 | 行为 |
|---|---|
| 未知 built-in skill id | `BAD_ARG`（创建或 PATCH 时即失败，不会启动） |
| custom skill 空 name | 后端不报错；`FinalInstructions` 跳过该条（UI 会滤空行） |
| 内置 skill 文件缺失 | `SkillContent` 返回 `(id,"")`，不报错（只在改 `BuiltinSkills` 但漏文件时发生） |
| prompt 为空 | 删除 `system.md`；`meta.Injected=false`；DSH 仅在 marker 归属时删除 `AGENTS.md` |
| prompt 写盘失败 | Spawn 失败（`CodeSpawnFailed`），agent 置 error |
| PATCH 后运行中 agent | 不热更；下一回合仍用旧 AgentSpec，重启/下次 start 才生效（review 疑点）；niuma skills 热更为 2026-12-12 新增需求，当前未实现 |
| DSH 外部 `AGENTS.md` | 追加受管块；若外部内容一直在，后续 spawn 会再次追加（见 review 疑点） |

## 8. 测试

- `internal/domain/agents/config_test.go`：`ValidateSkillIDs`、`SkillContent`、`resolveSkills` 顺序、`EffectiveNiuma` 的 skill 并集（当前实现；需求已改为无继承）、`FinalInstructions` 六层顺序、空 custom skill 跳过；
- `internal/runtime/remediation_test.go`：`TestPromptInjectionWorktreeDSH`（prompt 产物 + DSH `AGENTS.md` + env）、`TestPromptInjectionDrivers`（Claude/Pi flag、Codex `developerInstructions`）、`TestEnvFallbackAgentSpec`（env fallback 不泄漏）；
- E2E 未直接断言 prompt 内容；Leader 配置页的 Skills 区目前无 E2E 用例（review 缺口）。

## 9. 设计 vs 实现 / review 疑点

1. **职责分布与 D1 表述**：D1 §3.1 写“agents 域管提示词/skills”；实现是“domain 管目录/校验/继承 + app 组合 + runtime 注入”的分布式结果，不是单一包。属实现分层，不是能力缺失；
2. **原生 skill 发现未做**：D2 as-built 已登记，v1 以平台组合为准；
3. **customSkills 无后端长度/空名校验**：UI 会清理，但 API 直接 PATCH 可写入超长描述/空 name（空 name 渲染时被跳过）；
4. **配置生效时机**：`UpdateAgentConfig` 只改 DB/config 与审计，不重启 runtime；对运行中 agent 是“下次生效”，与 UI 暗示可能不一致；
5. **DSH 外部内容追加**：`syncDSHInstructions` 的防御分支每次 spawn 都会追加受管块，若 `<dshHome>/AGENTS.md` 有外部内容可能重复膨胀；
6. **skills.json 仅审计**：目前没有读取者，也不是注入源；native discovery 若后续落地可复用。
7. **需求措辞与实现**：`screens/leader-config.md` §3 写自定义 skill “名称 + 描述/正文”，实现只存 `description`；没有正文 `body`。属需求文案与实现的差异，需决定改文案还是补字段。
8. **skills 继承与最新需求冲突**：2026-12-12 boss 裁定 leader/niuma skills 无继承；实现仍并集（见 §4.2）。本次只更新需求/文档，未改代码。
9. **按 leader 隔离的 skill 仓库/已选 skills 与实现**：需求要求每个 leader 独立仓库（列表/搜索/详情编辑/权限/删除/不跨 leader）、leader 的已选 skills 由人配置、niuma 由 leader 创建时决定并可热更、无推荐组合；当前实现无仓库/管理通道、仍保留推荐组合、niuma skills 并集、无热更，详见 24 §9 #15–#18。

## 整改更新（2026-12-11）

- 新增本篇（此前提示词/skill 只在 `domains/24` 的整改增补与 D2 as-built 里零散记录，没有独立 flow）；
- 补 `internal/domain/agents/config_test.go`（原“无独立单测”缺口关闭）；
- `domains/24-domain-agents.md` 增补 §11「提示词与 skill 管理」，并修正“未实现”旧结论。
