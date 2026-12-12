# 20 · work 领域（项目 / 需求 / 任务）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/work`、`internal/app/tools_work.go` 的 work 类工具、`internal/app/admin.go` 的 boss 只读用例、`internal/infra/sqlite/work_acceptance.go` 的 projects/requirements/tasks 仓储、`internal/hub/handlers.go` 的 work 只读 HTTP API；验收裁决与验收记录见 `flows/34-flow-acceptance.md`。
- 阅读约定：下文 `文件:函数` 均指仓库内相对路径；读/写/事件标记用于流程文档。

## 1. 职责与边界

做什么：
- 项目（projects）、需求（requirements）、任务（tasks）的读取/创建/更新（D4 §2.2 的 work 三表）。
- 需求与 leader、项目、验收轮次的关联字段维护（`owner_agent_id`、`project_id`、`acceptance_round`）。
- 需求状态的枚举校验与持久化；任务状态/分支/MR 链接/owner 字段更新。
- boss 侧只读展示：项目列表/详情、需求列表/详情、任务列表/详情（`internal/hub/server.go` 的 `GET /api/v1/projects*`、`/requirements*`、`/tasks*`）。

不做什么：
- 不产生验收（`acceptances` 表由验收流程写入，见 `flows/34-flow-acceptance.md`）、不关闭需求（关闭动作发生在验收裁决用例 `internal/app/rooms.go:decide`）。
- 不做删除/归档动作（仅 `project_update` 可把 status 置 `archived`）。
- 不维护白板/知识库内容（只存 id 引用，见 `26-domain-knowledge.md`、`27-domain-whiteboard.md`）。
- 不写自动 git（文件变更触发由 app 层发出，见 `flows/36-flow-storage-autogit.md`）。

与其他 domain 的交互：
- rooms/todos：验收房间的 `requirement_id` 引用 work；验收记录与待办由 todos/验收流程维护（`shared.Requirement`/`shared.Acceptance` 是共享 DTO）。
- knowledge：验收通过后 `internal/app/rooms.go:writeAcceptanceKnowledge` 用 `requirement`/`project` 生成记忆文件。
- whiteboard：白板按 `requirement_id` 组织文件，写前读 work 的需求状态判断只读（`internal/app/whiteboard_tools.go:boardRequirement`）。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据表 | 对外接口 |
|---|---|---|---|
| project_create / read / update / list | `internal/app/tools_work.go:toolProjectCreate` 等；校验 `internal/domain/work/work.go:ValidateProjectCreate` | projects | MCP tool（agent token） |
| requirement_create / read / update | `internal/app/tools_work.go:toolRequirementCreate` 等；校验 `internal/domain/work/work.go:ValidateRequirementCreate`/`ValidateRequirementPatch` | requirements | MCP tool |
| task_create / read / update / list | `internal/app/tools_work.go:toolTaskCreate` 等；校验 `internal/domain/work/work.go:ValidateTaskCreate`/`ValidateTaskPatch` | tasks | MCP tool |
| boss 项目/需求/任务只读 | `internal/app/admin.go:BossProjects`/`BossProjectDetail`/`BossRequirements`/`BossRequirementDetail`/`BossTasks`/`BossTask` | 同上 | `GET /api/v1/projects*`、`/requirements*`、`/tasks*` |
| 仓储 | `internal/infra/sqlite/work_acceptance.go`（`CreateProject`…`UpdateTask`）；端口 `internal/domain/ports/ports.go` `Queries` | projects/requirements/tasks | — |
| 自动 git 触发 | `internal/app/tools_work.go:toolRequirementCreate`/`toolRequirementUpdate` 内 `gitTrigger` | — | 事件（debounce commit） |

## 3. 代码结构

- `internal/domain/work/work.go`：纯校验/枚举（`ValidRequirementStatus`、`ValidTaskStatus`、`ValidProjectStatus`、`RequirementClosed`、`Validate*`、`CanEdit`）。不依赖存储/HTTP。
- `internal/app/tools_work.go`：MCP 工具注册（`registerWorkTools`）与用例编排；权限判断（leader/owner）与 `audit` 写审计；验收工具 `toolAcceptanceSubmit` 也在此文件但不属于 work 领域（见 23/34）。
- `internal/app/admin.go`：boss 只读用例与 settings/token 用例（同文件混合，见 review 关注点）。
- `internal/infra/sqlite/work_acceptance.go`：projects/requirements/tasks/acceptances 的 SQL 实现（acceptances 属验收域）。
- `internal/domain/shared/types.go`：`Project`/`Requirement`/`Task`/`RequirementDetail`/`ProjectDetail` DTO。
- `internal/hub/handlers.go`：`handleListProjects`…`handleGetTask`（boss token 鉴权由 `requireBoss` 统一完成）。

## 4. 数据模型

表（schema `internal/infra/sqlite/schema_v1.sql`）：
- `projects`：id、name、description、status(active|archived)、container_config(JSON，当前未被容器工具使用)、created_at/updated_at/archived_at。
- `requirements`：id、project_id(FK)、title、goal、acceptance(验收口径文本)、constraints、owner_agent_id、status、acceptance_round、时间字段、closed_at。
- `tasks`：id、requirement_id(FK)、title、description、status、owner_agent_id、branch、mr_url、depends_on(JSON 字符串)、时间字段。
- `task_notes`：表存在（schema v1），当前无工具/代码写入，属未使用表。

Go 值对象：
- `shared.Project`、`shared.Requirement`、`shared.Task`（JSON tag 为 camelCase；`DependsOn`/`ContainerConfig` 保持字符串形态）。
- 组合 DTO：`shared.ProjectDetail{Project, Requirements}`、`shared.RequirementDetail{Requirement, Tasks}`。

## 5. 对外接口

MCP tools（全部 sync；`/mcp` + agent token；返回 `{ok:true,data}` / `{ok:false,error:{code,message,hint,retryable}}`）：
- `project_create{name,description?}` → Project；`project_read{projectId}` → `{project,requirements}`；`project_update{projectId,name?,description?,status?}` → Project；`project_list{}` → `{projects}`。
- `requirement_create{projectId,title,goal?,acceptance?,constraints?}` → Requirement（owner=调用 leader）；`requirement_read{requirementId}` → `{requirement,tasks}`；`requirement_update{requirementId,title?,goal?,acceptance?,constraints?,status?}` → Requirement。
- `task_create{requirementId,title,description?,ownerAgentId?,branch?}` → Task（status=backlog）；`task_read{taskId}` → Task；`task_update{taskId,title?,description?,status?,ownerAgentId?,branch?,mrUrl?}` → Task；`task_list{requirementId}` → `{tasks}`。

Boss HTTP（boss token；`{"ok":true,"data":…}`）：
- `GET /api/v1/projects`、`GET /api/v1/projects/{id}`（含 requirements）、`GET /api/v1/requirements?projectId=`、`GET /api/v1/requirements/{id}`（含 tasks）、`GET /api/v1/tasks?requirementId=`、`GET /api/v1/tasks/{id}`。
- 缺失参数/未知 id 返回 400 `BAD_ARG` / 404 `NOT_FOUND`；boss 侧无写接口（M4 设计为只读）。

错误：`BAD_ARG`（缺参/超长/枚举非法）、`FORBIDDEN`（非 leader 创建、非 owner/leader 更新需求、非 owner/leader 更新任务）、`NOT_FOUND`（project/requirement/task/owner agent）、`INTERNAL`。

## 6. 状态机与不变量

需求状态：`draft|open|accepting|accepted|rejected|closed|cancelled`（D4）。实现的不变量：
- 创建时 status 固定 `open`、owner 固定为调用 leader（`toolRequirementCreate`）。
- `RequirementClosed(status)` 把 `accepted|closed|cancelled` 视为关闭（供验收/白板只读判断）。
- 验收提交把 status 置 `accepting`、`acceptance_round+1`（`toolAcceptanceSubmit`）；验收裁决把 status 置 `accepted`（approved）或 `rejected`（rejected，见 `internal/app/rooms.go:decide`）。
- `requirement_update` 只校验枚举，**不限制状态转移**（可绕过验收直接置 `accepted/closed`）——见第 9 节偏差。
任务状态：`backlog|in_progress|blocked|done|cancelled`；实现允许任意枚举更新，无“最多一个 owner”的强制（owner 字段可为空、可改成任意存在的 agent）。项目状态：`active|archived`；无级联。
其他不变量：需求必须挂在存在的项目下；任务必须挂在存在的需求下；`task_create` 的 owner 缺省为调用者且必须是已存在 agent。

## 7. 相关流程

- `flows/34-flow-acceptance.md`：验收提交/裁决会改需求状态并关闭房间，是需求关闭的唯一实现路径（但见上一条可绕过风险）。
- `flows/36-flow-storage-autogit.md`：需求创建/更新触发自动 git（`gitTrigger("requirement-create"/"requirement-update")`），文件型数据版本化。
- 审批/知会流程（`flows/33-flow-approval-notice.md`）在 work 领域只用到需求/任务 id，不直接写 work 表。

## 8. 测试

- `internal/app/tools_test.go:TestWorkToolsCRUDAndPermissions`：项目/需求/任务 CRUD、owner 默认、niuma 创建被拒（FORBIDDEN）。
- `internal/app/admin_test.go:TestBossReadAPIsAndKnowledgeFiles`：boss 项目/需求/任务只读 API 返回结构与 404。
- `internal/hub/server_test.go:TestM4BossReadAPIsSettingsAndTokenRotate`：HTTP 层只读 API + 缺参 400。
- `internal/app/tools_test.go:TestAcceptanceSubmitFlowAndLeaderOnly`：需求 `accepting`/轮次推进、`accepted`/`rejected` 之后的 work 字段（经 app 层断言）。
- 迁移覆盖：`internal/infra/sqlite/migrations_test.go:TestOpenMigratesToLatest`（表存在/计数）。
- 未覆盖：`requirement_update` 直接改 status 的越权路径、并发更新、depends_on 校验。

## 9. 设计 vs 实现偏差

1. **D3 的 `task_note` / `task_assign` / `task_status` 工具未实现**：实现用 `task_update` 覆盖 owner/status/branch/mrUrl；`task_notes` 表无写入方（待核对：是否属于 M4/M5 范围）。
2. **需求关闭唯一途径被削弱**：D1 §3.2「需求关闭的唯一途径是验收通过」，但 `requirement_update` 可把 status 直接改为 `accepted|closed`（`internal/domain/work/work.go:ValidateRequirementPatch` 只校验枚举；`internal/app/tools_work.go:toolRequirementUpdate` 未拦截）→ 业务不变量只在应用层“建议”，不是强约束。
3. **`projects.container_config` 未被使用**：容器工具使用 `images.tag` 直接 `docker create`（`internal/app/containers.go:toolContainerCreate`），项目级容器默认值（dockerfile/context/ports/cpus/memory）没有接线（待核对是否列入 Stage 5）。
4. **boss 侧只读**：D3 §3.2 说明项目/需求/任务 API “按同一风格追加”，实现只做 GET（M4 计划如此）；boss 无创建/编辑入口。
5. **需求关闭状态命名**：验收通过写 `status=accepted` 且 `closed_at`（不是 `closed`），由 `RequirementClosed()` 统一判定；与 D4 枚举兼容，但与“close requirement”字面不同（`internal/app/rooms.go:decide`）。
6. **需求 rejected 后的返工语义**：裁决 rejected 写 `status=rejected`，`RequirementClosed` 不含 rejected，因此可再次 `acceptance_submit`（轮次+1、新房间）；D1 描述“打回→需求返工”，实现以此满足，但未显式清理旧验收房（旧房已在裁决时关闭）。

## 10. review 关注点 / 风险

- **状态转移敞口**：`requirement_update` 可绕过验收关闭需求，且 `status` 与 `acceptance_round/closed_at` 不同步（可能 accepted 但 closed_at 为空/已有验收待办未清）。建议：只允许 `draft/open/accepting` 等非终态，或把终态改走验收用例。
- **owner 校验依赖非空**：`toolRequirementUpdate`/白板用例都是 `owner_agent_id != ""` 才校验；若有历史空 owner 数据，任何 leader 都可改。
- **没有乐观锁**：boss/agent 并发更新覆盖（last-write-wins），无 `updated_at` CAS。
- **`depends_on` 是自由 JSON 字符串**，无解析/存在性校验。
- **task_notes 表悬空**：schema 有表无写入/展示工具，后续接入时需补迁移或删除（D4 允许加表；删除需新表迁移）。
- **`requirement_update` 会触发 autogit**（每个更新都 commit 一次 debounce 内合并），高频更新可能造成仓库提交噪声。
- 需求列表无分页（`ListRequirements`/`ListTasks` 全量返回），大项目下 API 可能过大；MCP 结果有 1KB/100 行 tmp 溢出策略兜底（`internal/app/knowledge_tools.go:limitToolResult`）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文相对 `beedc49` 的过时表述；未特别说明处前文仍有效。

- **项目仓库字段（migration v3）**：`projects` 新增 `repo_url`、`default_branch`（`internal/infra/sqlite/schema_v3.sql`、`work_acceptance.go` 的 projectColumns/scan/Create/Update）；`shared.Project` 暴露 `repoUrl/defaultBranch`。`internal/app/tools_work.go:toolProjectCreate` 新增参数 `repoUrl/defaultBranch/containerConfig`：有仓库 URL 走 `internal/infra/workspace:Manager.EnsureRepo` clone，空则本地 `git init` + 初始 commit；`project_create`/`image_build`/`container_create` 前都会确保项目基仓存在。
- **项目归档清理**：`internal/app/tools_work.go:toolProjectUpdate` 在 status=archived 后调用 `workspace.Manager.RemoveProjectWorktrees` 清理该项目所有 agent worktree；需求关闭不清理 worktree。
- **需求状态机收口（B6/X1）**：`internal/app/tools_work.go:toolRequirementUpdate` 禁止直接置 `accepted/closed`（返回 `CONFLICT`）；accepted 只能经 `internal/app/rooms.go:decide`（验收 approved）；rejected 后需求回到 `open`（不再出现 `rejected` 终态，见 34 流程）。
- **boss 需求运维 API（N14/N16）**：`internal/app/admin.go:BossCancelRequirement`/`BossReopenRequirement`（reopen 仅 accepted/closed，acceptance_round+1）；`internal/hub/server.go` 注册 `POST /api/v1/requirements/{id}/cancel|reopen`；`GET /api/v1/tasks?assigneeAgentId=` 过滤；配置审计/回滚见 28 域（N16）。
- **任务工具补齐（B3）**：`internal/app/tools_work.go:toolTaskAssign`（leader-only；只能指派自己/自己的 niuma；空值清空 owner）、`toolTaskStatus`（leader 或 owner；blocked 必填 reason 并写 `task_notes`）、`toolTaskNote`（写 `task_notes` 返回 noteId）、`task_list`；`task_assign` 会调用 `internal/app/workspace.go:ensureTaskOwnerWorkspace` 将 owner worktree 切到任务需求项目（下一回合生效，运行中进程保持当前 cwd）。
- **需求自动白板页（X8）**：`toolRequirementCreate` 创建需求后自动写 `boards/<requirementId>/main.md`（`BoardStore.WritePage`，失败仅告警），反映 Stage1 16 §9「平台随需求创建 board」。
- **工具总数**：生产工具 61 = D3 51 + `project_*` 4 + `task_list` + Skills v2 的 `skill_*` 5；`worker_*` 4 / `room_enter` / `task_*` 3 已含在 51 契约内。（`test_sleep` 仅测试注册，不计入。）
- **测试证据**：`internal/app/tools_test.go`、`internal/app/team_test.go`（任务工具/需求生命周期/自动白板）、`internal/app/workspace_test.go`（项目仓库/worktree）、`internal/hub/team_test.go`（需求 cancel/reopen、任务过滤）；E2E `test/e2e/tests/12-team.spec.mjs`、`15-admin-requirements.spec.mjs`。
