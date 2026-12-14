# Prompt / Skill 生命周期与配置模型（2026-12-14）

- 状态：as-built 记录 + 目标模型待确认
- 对应代码：`internal/domain/agents/config.go`、`internal/app/agent_view.go`、`internal/runtime/prompt.go`、`internal/runtime/dsh.go`、`internal/platform/dshconfig`
- 关联：[D2 §12–§14](../../stage3/D2-runtime-adapters.md)、[flows/38](../review/flows/38-flow-prompt-skill.md)

## 1. 当前配置来源盘点

### 1.1 全局提示词（`config.toml [prompts]`）

| 字段 | 作用 | 空值 |
|---|---|---|
| `platform_leader` | 平台底稿 · leader | 回退内置 leader 文案 |
| `platform_niuma` | 平台底稿 · niuma | 回退内置 niuma 文案 |
| `role_general` | 角色职责 template=general | 回退内置通用管理者文案 |
| `role_dev` | 角色职责 template=dev | 回退内置开发文案 |
| `role_qa` | 角色职责 template=qa | 回退内置质量验证文案 |

### 1.2 内置提示词（代码内置，作为默认文案）

- `PlatformPrompt(role)`：平台底稿，leader/niuma 两套；
- `RoleTemplatePrompt(template)`：角色职责，general/dev/qa 三套；
- `RoleGuidance(role)`：角色工作方式，leader/niuma 两套；
- 硬规则：回复只走 `room_say`、无需回复必须 `no_reply`。

### 1.3 每个 agent 的配置（`agent_configs.config`）

`runtime/model/provider/prompt/roleTemplate/skills/permissions/defaultProjectId/language/workspace/inheritLeaderConfig` 等。
其中与提示词直接相关的是：

- `roleTemplate`：选择第二层角色职责文案；
- `prompt`：第三层个人说明（leader 由 boss 编辑；niuma 由 leader 创建/编辑）；
- `skills`：共享仓库的 id 列表（无继承）。

### 1.4 共享 skill 仓库（DB `skills`）

- `name/body/enabled/defaultSelected` 等；
- 启动时按 id hydrate；删除/停用跳过；
- **当前实现把标题+正文折进 SystemPrompt，不做 runtime 原生 skill 发现**。

### 1.5 Runtime 配置（不进入 prompt 文本）

- DSH：per-agent `dsh-home/profiles/ag/cordis.patch.yml`（model/provider/MCP）、`.credentials.yaml`（从本机 DSH 继承，0600）；
- Claude/Pi：CLI 默认模型/登录态，`--append-system-prompt` 注入最终文本；
- Codex：thread RPC `developerInstructions`。

## 2. 当前 6 层组合

```
1 平台底稿        PlatformPrompt(role) / [prompts].platform_*
2 角色职责        RoleTemplatePrompt(template) / [prompts].role_*
3 个人说明        agent_configs.prompt
4 Skills          skills 仓库条目正文（折进 prompt）
5 角色工作方式    RoleGuidance(role)
6 硬规则          固定安全/回复规则
```

入口：`agents.FinalInstructionsWith(eff, overrides)`。

## 3. 生命周期与注入时机

```mermaid
stateDiagram-v2
  [*] --> created: POST /agents 或 worker_spawn
  created --> starting: start（解析 config/skills，组合 prompt）
  starting --> idle: runtime ready
  idle --> running: 收到消息
  running --> idle: turn 完成
  running --> stalled: 超时/失联
  idle --> stopped: stop
  starting --> error: spawn/ready 失败
  stopped --> starting: 再次 start（resume）
```

- 创建 agent 时**不生成 prompt**；
- 每次 `starting` 重新读 config/skills 并组合；
- `idle/running` 中修改配置/仓库，不改变当前会话的 prompt；
- niuma skills 热更 = app 执行 Stop→Start，保留 session id；
- DSH 的 `AGENTS.md` 每次 spawn 重写（marker-owned，resume 幂等）。

## 4. DSH 初始化注入链

```mermaid
sequenceDiagram
  participant APP as app.StartAgent
  participant RT as runtime.supervisor
  participant FS as agentDir / DSH_HOME
  participant DSH as dsh Host

  APP->>APP: effectiveConfig + hydrate skills
  APP->>APP: FinalInstructionsWith
  APP->>RT: Spawn(AgentSpec{SystemPrompt,Skills})
  RT->>FS: prompt/system.md + skills.json + meta.json（审计）
  RT->>FS: 复制 .credentials.yaml；写 cordis.patch.yml
  RT->>FS: 写 AGENTS.md（最终指令）
  RT->>DSH: dsh --profile ag
  DSH->>DSH: 装配自身 profile system prompt / tools / bundles
  DSH->>FS: dsh-agent-instructions 读取 AGENTS.md
  DSH-->>RT: ready
```

- `prompt/system.md`：审计产物，DSH 不直接读取；
- `AGENTS.md`：DSH 的额外 instructions 层，不替换 DSH 自身 system prompt；
- `cordis.patch.yml`：模型/provider/MCP，不是 prompt；
- `.credentials.yaml`：本机 DSH 凭据继承，不进入 git/日志。

其它 runtime：Claude/Pi 启动参数 `--append-system-prompt`；Codex `developerInstructions`。

## 5. leader / niuma 生命周期差异

| 维度 | leader | niuma |
|---|---|---|
| 创建 | boss | leader `worker_spawn` / boss API |
| 房间 | direct | work（boss 不可见） |
| 启动 | setup/UI 触发 | 创建后自动启动 |
| 配置 | 平台→角色模板→自己 | 继承 leader 的 runtime/model/权限；skills 不继承 |
| Skills 来源 | boss 在 leader 配置中选 | leader 创建/配置时选 |
| skills 变更 | 下一次 start | Stop→Start 热更 |
| 停止 | boss | leader / 验收后团队停止 |
| Prompt 差异 | leader 版平台底稿/guidance | niuma 版平台底稿/guidance |

## 6. 目标模型（boss 2026-12-14 提议，待确认）

```mermaid
flowchart TD
  A[1 平台介绍<br/>Agent Groups 是什么] --> B[2 角色通用职责<br/>你是 leader 或 niuma]
  B --> C[3 Agent 专属 prompt<br/>leader 人配 / niuma leader 建]
  C --> D[4 Skills<br/>优先 runtime 原生发现]
  D --> E[硬规则<br/>固定安全边界]
```

目标与现状差异：

| 目标层 | 现状 | 差异 |
|---|---|---|
| 1 平台介绍 | 平台底稿混合产品介绍 + 安全边界 | 需要拆出独立“产品介绍”层 |
| 2 角色通用职责 | PlatformPrompt(role) + RoleGuidance(role) + general/dev/qa 角色模板 | 角色模板是额外第四套语义，和“只有 leader/niuma 两种通用职责”冲突 |
| 3 专属 prompt | `agent_configs.prompt` 已实现 | leader 可配；niuma 创建时由 leader 写，基本满足 |
| 4 Skills | 当前平台折进 prompt | DSH `ag` profile 已启用 `skill-filesystem`/`tool-skill`，会扫描 `<dshHome>/skills`；把共享仓库物化成 `<dshHome>/skills/<id>/SKILL.md` 即可原生发现。Claude/Codex/Pi 支持程度不同，需要 fallback |
| 硬规则 | 固定层 | 保持 |

### 待确认的设计点

1. **角色模板 general/dev/qa 是否保留**：目标只提 leader/niuma 通用职责；如果保留，需定义它是“职责细分”还是“专属 prompt 模板”。
2. **skills 原生发现范围**：DSH 的 `ag` profile 已包含并启用 `@deepseek-ai/dsh-skill-filesystem` + `@deepseek-ai/dsh-tool-skill`，默认扫描 `<dshHome>/skills`；skill 格式为 `<name>/SKILL.md` 或 `<name>.md`（YAML frontmatter 必填 `name`/`description`）。Claude/Codex/Pi 是否统一支持未知。建议采用“原生优先 + 无原生能力时折进 prompt”的 hybrid，保证 4 runtime 一致。
3. **平台介绍层**是否全局可编辑，还是产品固定文案、只允许覆盖角色职责。
4. 平台底稿拆分后，现有 `platform_leader/platform_niuma` 的迁移方式。

## 7. 当前结论

- 现状是：**4 个配置来源（全局 prompts、内置默认、per-agent config、skills 仓库）+ 6 层 prompt 组合**；
- 提示词只在 start 时组合，运行中不重读；
- DSH 的自身 system prompt 与我们的 `AGENTS.md` 是两层，先 DSH profile、后我们的 instructions；
- 目标 4 层模型需要一次重构，不能只改文案；skills 原生发现需要先做 runtime 能力矩阵再定。
