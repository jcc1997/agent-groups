# Prompt / Skill 生命周期与配置模型（2026-12-14）

- 状态：as-built 记录；4 层 + hybrid 已实现（2026-12-14；DSH 原生，其他 fallback）
- 对应代码：`internal/domain/agents/config.go`、`internal/app/agent_view.go`、`internal/runtime/prompt.go`、`internal/runtime/dsh.go`、`internal/platform/dshconfig`
- 关联：[D2 §12–§14](../../stage3/D2-runtime-adapters.md)、[flows/38](../review/flows/38-flow-prompt-skill.md)

## 1. 当前配置来源盘点

### 1.1 全局提示词（`config.toml [prompts]`）

| 字段 | 作用 | 空值 |
|---|---|---|
| `role_leader` | leader 通用职责 | 回退内置 leader 文案 |
| `role_niuma` | niuma 通用职责 | 回退内置 niuma 文案 |

### 1.2 内置提示词（代码内置，作为默认文案）

- `PlatformIntro()`：产品固定介绍（不进 config）；
- `RoleCommon(role)`：leader/niuma 通用职责，可被全局配置覆盖；
- `hardRules()`：固定回复/安全规则。

### 1.3 每个 agent 的配置（`agent_configs.config`）

`runtime/model/provider/prompt/roleTemplate/skills/permissions/defaultProjectId/language/workspace/inheritLeaderConfig` 等。
其中与提示词直接相关的是：

- `prompt`：Agent 专属 prompt（leader 由 boss 编辑；niuma 由 leader 创建/编辑，UI/tool 必填）；
- `skills`：共享仓库的 id 列表（无继承）；
- `roleTemplate`：已废弃；兼容读取但不参与提示词。

### 1.4 共享 skill 仓库（DB `skills`）

- `name/body/enabled/defaultSelected` 等；
- 启动时按 id hydrate；删除/停用跳过；
- 注入方式：DSH 原生发现（物化到 `<dshHome>/skills/<id>/SKILL.md`）；Claude/Codex/Pi 暂 fallback 折进 SystemPrompt。

### 1.5 Runtime 配置（不进入 prompt 文本）

- DSH：per-agent `dsh-home/profiles/ag/cordis.patch.yml`（model/provider/MCP）、`.credentials.yaml`（从本机 DSH 继承，0600）；
- Claude/Pi：CLI 默认模型/登录态，`--append-system-prompt` 注入最终文本；
- Codex：thread RPC `developerInstructions`。

## 2. 当前 4 层 + 硬规则

```
1 平台介绍        PlatformIntro()（产品固定）
2 角色通用职责    RoleCommon(role) / [prompts].role_leader|role_niuma
3 专属 prompt     agent_configs.prompt
4 Skills          native：runtime 发现；prompt：正文折进 prompt
+ 硬规则          hardRules()（固定）
```

入口：`agents.FinalInstructionsWith(eff, overrides, skillMode)`。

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
  APP->>APP: FinalInstructionsWith(..., SkillMode)
  APP->>RT: Spawn(AgentSpec{SystemPrompt,Skills,SkillMode})
  RT->>FS: prompt/system.md + skills.json + meta.json（审计）
  alt SkillMode=native
    RT->>FS: 物化 <dshHome>/skills/<id>/SKILL.md
  end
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
| 配置 | 平台→通用职责→专属 prompt | 继承 leader 的 runtime/model/权限；prompt/skills 不继承 |
| Skills 来源 | boss 在 leader 配置中选 | leader 创建/配置时选 |
| skills 变更 | 下一次 start | Stop→Start 热更 |
| 停止 | boss | leader / 验收后团队停止 |
| Prompt 差异 | leader 通用职责 + leader 专属 prompt | niuma 通用职责 + leader 写入的专属 prompt |

## 6. 目标模型（2026-12-14 已实现）

```mermaid
flowchart TD
  A[1 平台介绍<br/>Agent Groups 是什么] --> B[2 角色通用职责<br/>你是 leader 或 niuma]
  B --> C[3 Agent 专属 prompt<br/>leader 人配 / niuma leader 建]
  C --> D[4 Skills<br/>优先 runtime 原生发现]
  D --> E[硬规则<br/>固定安全边界]
```

目标配置：

```toml
[prompts]
role_leader = ""
role_niuma = ""
```

- 平台介绍产品固定，不进 config.toml；
- 专属 prompt 仍在 per-agent config；
- `roleTemplate` 废弃，不参与提示词；
- skills 由账户选择 + runtime native/fallback。

实现结果：

| 目标层 | 现状 | 差异 |
|---|---|---|
| 1 平台介绍 | `PlatformIntro()` 产品固定 | 已实现 |
| 2 角色通用职责 | `RoleCommon(role)` + `[prompts].role_*` | 已实现；角色模板删除 |
| 3 专属 prompt | `agent_configs.prompt` | 已实现；niuma UI/tool 必填，旧 HTTP caller 有安全默认 |
| 4 Skills | DSH 原生；其他 fallback | 已实现 |
| 硬规则 | `hardRules()` | 保持固定 |

### 决策（2026-12-14，已实现）

1. **删除角色模板层**：不再有 general/dev/qa 提示词层；开发/QA 分工写进 niuma 专属 prompt；旧字段兼容读取但不参与组合。
2. **skills 走 hybrid**：DSH 原生优先（`<dshHome>/skills/<id>/SKILL.md`）；Claude/Codex/Pi 验证后启用；无原生能力 fallback 折进 prompt；同一轮不得双注入。
3. **平台介绍产品固定**：不进 config.toml，不可编辑；全局只编辑 leader/niuma 通用职责。
4. **旧字段迁移**：`platform_*`/`role_*` 不自动映射，避免安全文案混层；正式数据目录未经 boss 确认不迁移。

## 7. 当前结论

- 配置来源：产品固定介绍/硬规则 + 全局 leader/niuma 通用职责 + per-agent 专属 prompt + skills 仓库；
- 提示词 4 层 + 硬规则；角色模板已删除；
- 提示词只在 start 时组合，运行中不重读；
- DSH 的自身 system prompt 与我们的 `AGENTS.md` 是两层，先 DSH profile、后我们的 instructions；
- skills 当前仅 DSH 走原生，其他 runtime 走 fallback。
