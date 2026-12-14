# Prompt / Skill 架构重构 Technical Design

- 状态：已实现（2026-12-14）；DSH 原生 skill 已落地，Claude/Codex/Pi 暂走 fallback
- 代码：`internal/domain/agents/config.go`、`internal/app/agent_view.go`、`internal/runtime/prompt.go`、`web/src/pages/SettingsPage.vue`、`web/src/components/leader/LeaderConfigPanel.vue`、`web/src/components/settings/SkillsRepoSection.vue`
- 目标：收敛提示词层、删除角色模板层、专属 prompt 明确归属、skills 原生优先
- 关联：[`prompt-skill-lifecycle.md`](prompt-skill-lifecycle.md)、[Stage1 17](../../stage1/17-agent-configuration.md)、[Stage1 22](../../stage1/22-skills-and-prompt-requirements.md)、[D2](../../stage3/D2-runtime-adapters.md)

## 1. 目标模型

```
1. 平台介绍（产品固定）
2. 角色通用职责（全局可编辑：leader / niuma 两份）
3. Agent 专属 prompt（per-agent，leader 人配 / niuma leader 建）
4. Skills（runtime 原生优先；无原生能力时折进 prompt）
+ 硬规则（固定安全/回复边界）
```

不再有 `roleTemplate` 提示词层。

### 1.1 各层责任

| 层 | 内容 | 存储 | 可编辑 |
|---|---|---|---|
| 平台介绍 | Agent Groups 是什么、boss/leader/niuma、房间/需求/任务模型、平台边界 | 代码内置，版本随产品 | 否 |
| 角色通用职责 | leader 通用职责、niuma 通用职责 | `config.toml [prompts] role_leader / role_niuma` | 全局 |
| Agent 专属 prompt | 该 leader/niuma 的偏好、汇报方式、额外职责 | `agent_configs.config.prompt` | leader 由 boss；niuma 由 leader |
| Skills | 共享仓库条目 | `skills` + per-agent `skills` ids | 按仓库/选择 |
| 硬规则 | room_say/no_reply/审批/一次一个 boss 待办等 | 代码固定 | 否 |

## 2. 全局配置变更

### 2.1 新字段

```toml
[prompts]
role_leader = ""
role_niuma = ""
```

- 空值回退内置通用职责；
- 平台介绍不进 config.toml，由产品固定；
- 原 `platform_leader/platform_niuma/role_general/role_dev/role_qa` 废弃。

### 2.2 迁移

- 旧字段不自动映射：语义已变（平台底稿/角色模板 ≠ 平台介绍/通用职责），自动拼接会把安全文案混进职责层；
- 读取时忽略旧字段，保留原文件文本供人工迁移；
- 实现：config 结构体已删除旧 5 个字段；旧 TOML key 成为 unknown（只告警，不阻塞）；下次 PATCH settings 时按新结构重写；
- 本地开发无正式数据；正式 `~/.agent-groups` 只在 boss 明确批准后处理，禁止自动迁移/重建。

## 3. Per-agent 配置变更

### 3.1 删除 roleTemplate

- UI 已删除 leader/niuma 的角色模板选择（Leader 配置、创建 niuma、niuma 配置）；
- `FinalInstructionsWith` 不再读取 `roleTemplate`；
- `worker_spawn` schema 删除 `roleTemplate`/`role`，`prompt` 为 required；
- HTTP API 仍接受旧 `roleTemplate` 以兼容旧客户端，但不参与提示词组合；读取可返回但 UI 不展示；
- 新配置不再由 UI 写入 `roleTemplate`（旧默认字段仍可能保留在历史 config 中）；
- 旧 niuma 的 dev/qa 语义由 leader 在“专属 prompt”中表达，不做自动文本拼接。

### 3.2 专属 prompt

- leader：创建/setup 预填默认提示；Leader 配置中可编辑，placeholder 给示例；
- niuma：UI 与 `worker_spawn` schema 必填；创建后可编辑；
- HTTP `/leaders/{id}/workers` 对旧调用方保留安全默认 prompt（兼容），新 UI/tool 不会传空；
- 保存后下一次 start 生效；niuma skills/prompt 修改沿用 Stop→Start 热更。

## 4. Skills hybrid

### 4.1 能力矩阵

| Runtime | 原生 skill 发现 | 当前结论 |
|---|---|---|
| DSH | `skill-filesystem` + `tool-skill`，扫描 `<dshHome>/skills` | 已确认可用（`ag` profile 已启用） |
| Claude Code | 待验证 | 当前走 fallback（折进 prompt） |
| Codex | 待验证 | 当前走 fallback（折进 prompt） |
| Pi | 待验证 | 当前走 fallback（折进 prompt） |

> 原生能力必须逐 runtime 验证 CLI 版本与目录格式；未验证前不写死“支持”。
> 实现：`app.buildAgentSpec` 仅对 `runtime=dsh` 传 `SkillMode=native`；其他 runtime 继续 `prompt` 模式。

### 4.2 DSH 物化格式

共享仓库中每个被选中且启用的 skill：

```
<dshHome>/skills/<slug>/SKILL.md
```

`SKILL.md` frontmatter 至少：

```yaml
---
name: <slug>
description: <description>
---
<Markdown body>
```

- 只物化 per-agent 已选 + enabled 条目；
- 启动前清理 manager-owned 但已不在集合内的目录；
- 目录/文件 0700/0600，禁止路径穿越；写入 manager-owned marker；
- DSH 原生发现后，**不再把同一 skill 的正文折进 SystemPrompt**，避免重复；
- `prompt/skills.json` 保留审计，记录 id/slug、注入模式 `native|prompt`。

### 4.3 Fallback

- runtime 没有原生能力，或原生能力不可用：使用现有 `FinalInstructionsWith` 的 skills 块；
- 同一 agent 同一轮只能选择一种模式，不能 native + prompt 双注入；
- 原生能力失败时记录 warning，切 fallback，不阻断启动；
- 能力探测结果缓存到 runtime 能力对象，不在每个 turn 重试。

### 4.4 变更生效

- leader 已选/仓库正文变更：下一次 start 生效；
- niuma skills 变更：Stop→Start 热更（保留 session id）；
- DSH watcher 可能自己发现文件变化，但平台仍以 start 时的物化为准，避免不可控的中途变更；
- 运行中回合不重新注入。

## 5. Prompt 组合入口

```go
FinalInstructionsWith(eff Effective, overrides PromptOverrides, skillMode SkillMode) string
```

- 实际签名：`FinalInstructionsWith(eff, overrides, skillMode)`；
- `PlatformIntro()`：产品固定；
- `RoleCommon(role)`：全局覆盖或内置；
- `eff.Prompt`：专属；
- skills：`native` 时完全留空，`prompt` 时渲染 skills 块；
- `hardRules()`：固定；
- 不再有 `RoleTemplatePrompt`/`RoleGuidance` 提示词层。

## 6. API / UI 变更清单

### Boss HTTP

- `GET/PATCH /settings`：已改为 `prompts.roleLeader/roleNiuma`；旧 5 字段不再写入；
- `GET /meta.promptDefaults`：`platformIntro`、`roleLeader`、`roleNiuma`；
- create/update agent：`roleTemplate` 标记 deprecated；UI/`worker_spawn` 的 `prompt` 对 niuma 必填，旧 HTTP caller 缺省时有安全默认；
- `GET /agents` 不变。

### UI

- Settings → 提示词：已实现平台介绍（只读）+ leader/niuma 通用职责 textarea；
- Leader 配置 → 基础：已删除“角色模板”；
- Leader 配置 → 提示词：平台介绍只读、leader 通用职责只读、专属 prompt 可编辑；
- 创建 leader：已删除角色模板；
- 团队/创建 niuma：已删除角色选择，专属 prompt 必填；
- Skills 仓库：已改为平铺列表 + 点行打开编辑弹窗（与原型一致）；
- 注入方式不进主流程 UI。

## 7. 测试计划

- 已加单测：4 层顺序、native 模式不折 skills、role 覆盖、DSH skill 物化/清理/非法 id；
- E2E：21 项通过；新增 T8 全局提示词保存；T2-UI 校验 niuma prompt 必填；
- 兼容：旧 agent `roleTemplate` 配置可启动；旧 HTTP caller 缺 prompt 有安全默认；
- 需补：真实 DSH 环境下的 skill 发现/调用 e2e 验证（当前只有物化单测+手工启动检查）。

## 8. 风险 / 待验证

1. Claude/Codex/Pi 原生 skill 能力未知；未验证前采用 fallback，不能宣称 hybrid 已完全落地。
2. 旧 roleTemplate 数据迁移策略：不自动拼接，避免重复；需在发布说明中告知。
3. 平台介绍/通用职责的文案所有权：平台介绍固定、通用职责可编辑，需防止用户把安全规则写进职责层（硬规则仍固定）。
4. DSH 原生 skill 目录在 per-agent DSH_HOME 内，注意清理与凭据目录隔离。
5. 运行中 DSH watcher 可能发现 skill 变更，平台以 start 快照为准；需要在文档中明确。
