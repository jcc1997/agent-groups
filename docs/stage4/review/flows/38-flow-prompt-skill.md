> 2026-12-14 已确认重构方向：4 层提示词 + 固定硬规则；删除角色模板；skills hybrid（DSH 原生优先，其他 runtime 待验证/fallback）。当前文件仍记录重构前 as-built，目标见 [`prompt-skill-refactor.md`](../../remediation/prompt-skill-refactor.md)。

# 38 Flow：Skills v2 仓库、选择与提示词注入

- 对应提交：2026-12-12 skills v2 实现（Stage 4；最终 commit 见 git log）
- 入口：设置 → Skills 仓库（boss HTTP CRUD）；Leader 配置（boss PATCH `skills`）；`worker_spawn`/`worker_config`（leader 选 niuma skills）；agent 启动/热更
- 结果：`skills` 表为唯一来源；`<agentDir>/prompt/{system.md,skills.json,meta.json}` 落盘；各 runtime 注入 app 组合好的最终指令

## 1. 触发与前置

- 仓库：DB v4 `skills` 表；fresh DB seed 8 个平台 skill（中文 name、原 slug id、默认选中 5 个）；
- 选择：`agent_configs.config.skills` 存 id；leader 的由 boss 配置，niuma 的由 leader 创建/修改；**无继承**；
- 组合：app 的 `effectiveConfigFor` 从仓库 hydrate（跳过删除/停用），`buildAgentSpec` 调 `agents.FinalInstructions` 生成最终文本；
- 生效：leader config 下一次对话；niuma skills 变更由 app 对运行中 niuma 执行 Stop→Start（保留 session）热更，用户无需手动重启。

## 2. 时序图

```mermaid
sequenceDiagram
  participant B as Boss UI/HTTP
  participant L as Leader (MCP)
  participant H as hub.Server
  participant APP as app.App
  participant DB as sqlite.Store
  participant RT as runtime.Manager/Supervisor
  participant AG as agent 进程

  B->>H: POST/PATCH/DELETE /api/v1/skills
  H->>APP: Create/Update/DeleteRepoSkill
  APP->>DB: WithTx(skills + audit_log)

  B->>H: PATCH /agents/{leaderId}/config {skills}
  H->>APP: UpdateAgentConfig
  APP->>DB: validateSkillSelection + PutAgentConfig + audit
  APP-->>B: AgentDetail（effectiveConfig.skills）

  L->>H: worker_spawn/worker_config {skills}
  H->>APP: CreateNiuma/WorkerConfigPatch
  APP->>DB: validate + config/audit
  alt niuma running
    APP->>RT: Stop→Start（新 AgentSpec，保留 session）
    RT->>RT: supervisor.start 重写 prompt artifacts
  end

  B->>H: POST /agents/{id}/start
  H->>APP: StartAgent
  APP->>DB: GetAgent/GetAgentConfig
  APP->>APP: effectiveConfigFor + hydrateEffectiveSkills + FinalInstructions
  APP->>RT: Spawn(AgentSpec{SystemPrompt, Skills, ...})
  RT->>AG: DSH AGENTS.md / Claude|Pi flag / Codex developerInstructions
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 仓库 CRUD | `hub.handle*Skill` → `app.CreateRepoSkill/UpdateRepoSkill/DeleteRepoSkill/ListSkillsRepo/GetSkillRepo` | slug 正则、name/body 必填、重复 409；PATCH `{slug}` 可重命名 id（同步 agent 配置引用 + `skill.rename` 审计）；写 `skills` + `audit_log`；boss 可改所有 |
| leader 工具 | `internal/app/skills.go:registerSkillTools` → `toolSkill*` | `skill_list`（紧凑）/`skill_get`（全量）/`skill_create/update/delete`；仅 leader；只能改自己创建的 |
| 选择校验 | `app.validateSkillSelection` | 未知/停用 → `BAD_ARG`；PATCH 仅请求含 `skills` 时校验 |
| 默认选择 | `app.defaultSkillSelection` | 新建 leader 未传 skills 时取 `default_selected=1 AND enabled=1` |
| hydration | `app.hydrateEffectiveSkills` | 按 id 取仓库 name/body；删除/停用跳过；`Effective.Skills` 供 `FinalInstructions` |
| 继承 | `agents.EffectiveLeader/EffectiveNiuma` | leader 层只应用非 skill 字段；niuma 自己的 skills 独立 |
| 装配 spec | `app.buildAgentSpec` | `SystemPrompt` + `Skills[]` + `Guidance`；写 `AG_AGENT_SYSTEM_PROMPT/SKILLS` fallback |
| 热更 | `app.reloadNiumaAfterConfig` | 运行中 niuma：`StopAgent`→`StartAgent`（保留 session）；失败返回 `warning`，config 已保存 |
| 落盘 | `supervisor.start` → `syncPromptArtifacts` | 所有 runtime（含 fake）在启动时同步写 prompt artifacts/DSH AGENTS.md；渲染失败使 Spawn 失败 |
| 注入 | DSH `AGENTS.md`；Claude/Pi `--append-system-prompt`；Codex `developerInstructions` | runtime 只注入，不重排层级 |

## 4. 仓库与选择语义

- **仓库统一**：全平台一个 `skills` 表；leader A 新建的条目在 leader B 的仓库可见，但不会自动进入 B 的已选集合；
- **已选独立**：每个 leader 的 `config.skills` 独立；修改 A 不影响 B；
- **niuma**：leader 在 `worker_spawn`/`worker_config` 从共享仓库选；与 leader 无继承；
- **删除/停用**：硬删除允许；hydration 跳过缺失/停用 id；不级联改 agent config；UI 标“将跳过”；
- **默认选中**：条目 `default_selected`；创建 leader 预选；不做角色推荐组合；
- **权限**：boss 可编辑/删除所有；leader 只能编辑/删除自己创建的。

## 5. 注入落点与产物

| runtime | 注入点 | 说明 |
|---|---|---|
| DSH | `<agentDir>/dsh-home/AGENTS.md` | marker 归属；resume 幂等；外部内容追加 |
| Claude | `--append-system-prompt` | in-process driver |
| Pi | `--append-system-prompt` | 同上 |
| Codex | `developerInstructions` | thread/start 与 resume |
| fake | 无外部进程 | E2E 仍写 prompt artifacts |

产物：`prompt/system.md`（marker+最终文本，空则删除）、`prompt/skills.json`（id/name/body 审计快照）、`prompt/meta.json`（identity/workspace/skills）；目录 0700、文件 0600。

## 6. 数据与安全

- `skills` 表 + `audit_log`；skill CRUD 与 config 审计分开；
- prompt 不写 `adapter-config.json`；`AG_AGENT_SYSTEM_PROMPT` 由 `normalizeAgentSpec` 消费后删除；
- DSH 外部 `AGENTS.md` 不静默覆盖；从 dsh 切到其它 runtime 时删除 marker-owned 文件；
- prompt 失效/删除不阻断 agent 启动，只是不注入该条。

## 7. 错误与边界

| 情况 | 行为 |
|---|---|
| slug 非法/重复 | `BAD_ARG`/`CONFLICT` |
| slug 重命名 | 同步所有 `agent_configs.config.skills` old→new；旧 id 404，新 id 生效 |
| 未知/停用 skill 被新选择 | `BAD_ARG` |
| 删除被引用 skill | 允许；config 保留 stale id，effective/prompt 跳过 |
| niuma 热更 stop/start 失败 | config 已保存；`hotReloaded=false` + `warning`，下一次启动生效 |
| prompt 写盘失败 | Spawn 失败（`CodeSpawnFailed`） |
| leader 修改自己的 skills | 只能由 boss HTTP；leader 工具只管理仓库条目/自己 niuma |
| 原生 skill 发现/版本/导入 | 不做（B2/B3 待确认） |

## 8. 测试

- `internal/app/skills_test.go`：仓库 CRUD/权限/默认、无继承、删除跳过、热更保留 session；
- `internal/hub/skills_test.go`：HTTP CRUD/搜索/409/400/404、config PATCH 热更、MCP 工具 leader-only、tools/list 61；
- `internal/infra/sqlite/migrations_test.go`：v4 seed/中文名/幂等修复；
- `internal/runtime/reload_test.go`：Stop→Spawn 重写 fake/DSH/Codex prompt，清理 stale AGENTS.md；
- E2E `test/e2e/tests/16-skills.spec.mjs`：S1 API + S1-UI（Settings 仓库/Leader 勾选）。

## 9. review 疑点

1. 热更实现是 Stop→Start（保留 session），不是进程内 prompt patch；UI 文案用“已热更/下一条消息生效”，不要写成“不重启”；
2. `skill_list` 因 MCP 1KB inline 上限只返回摘要，读正文需 `skill_get`；
3. seed 中文 name 修复只针对 `created_by_kind='platform' AND name=id`，不会覆盖 boss 改名；
4. 删除/停用不清理 config 中的 stale id，前端需展示“将跳过”；
5. 原生 skill 发现/版本/文件导入仍不做。

## 整改更新（2026-12-12）

- 按 Stage 1 skills 需求实现仓库、选择、默认项、删除/停用、niuma 热更与真实 UI；
- 新增/更新 D2/D3/D4/D6 As-built；新增 E2E 16-skills（2 用例）；工具面 61。

- 生命周期/配置模型补充：[`../../remediation/prompt-skill-lifecycle.md`](../../remediation/prompt-skill-lifecycle.md)
