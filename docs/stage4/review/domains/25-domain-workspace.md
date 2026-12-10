# 25 · workspace 领域（项目仓库 / worktree / 容器与镜像）

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：**实际实现**分布在 `internal/app/containers.go`（9 个 image/container 工具与 async 状态机）、`internal/infra/docker/{docker.go,fake.go}`（docker 端口真实/假实现）、`internal/domain/ports/ports.go`（`DockerRunner` 与请求/结果类型、images/containers/execs 仓储方法）、`internal/infra/sqlite/{m4.go,schema_v1.sql,schema_v2.sql}`（images/containers/container_execs SQL 与 `RecoverAsyncState`）、`internal/app/knowledge_tools.go:renderToolText`（大输出 tmp 物化）、`internal/app/tools.go:init`（工具注册，`registerContainerTools`）；`internal/domain/work`/`internal/app/tools_work.go` 仅提供项目载体（workspace 的 repo/worktree 子能力**未实现**，第 9 节）。
- 相关表：`images`、`containers`、`container_execs`；相关目录：`<data>/logs/{images,execs}/`、`<data>/agents/<id>/work/.agent-groups/tmp/`；`<data>/workspaces/` 只在自动 git ignore 里出现（无创建代码）。

## 1. 职责与边界

做什么（按当前实现）：
- **项目镜像**：`image_build`（async，建 `images` 行 → 后台 `docker build` → 成功 ready / 失败 failed + 日志路径）、`image_list`（状态查询）。
- **项目容器**：`container_create`（仅允许 ready 镜像；创建即 `docker create` 并落行）、`container_start/stop/remove`、`container_list`、`container_logs`（容器日志或某次 exec 输出）。
- **容器内命令执行**：`container_exec`（async，仅 running 容器；建 `container_execs` 行 → 后台 `docker exec sh -c` → 状态/exitCode/输出文件）。
- **async 状态恢复**：hub 启动时 `Store.RecoverAsyncState` 把 building 镜像置 failed、running exec 置 unknown。
- **大输出落 tmp**：MCP 结果超过内联上限时写到 agent cwd 的 `.agent-groups/tmp`（不属于 workspace 专属，但与“agent 输出边界”绑定，见 §5/§9）。

不做什么（明确不在本域实现）：
- **项目仓库（repo）**：无 clone/init/绑定；项目创建只写 `projects` 行（`internal/app/tools_work.go:toolProjectCreate`），不创建 `<data>/workspaces/<projectId>/`。
- **worktree / branch**：无 worktree create/绑定、无 per-agent worktree、无 branch 跟踪；agent 的 runtime cwd 固定为 `<data>/agents/<id>/work`（`internal/app/agents.go:StartAgent`），不是项目 worktree。
- **repo 类工具**：D3 §2.1.1 已把 `repo_tree/log/read/search/diff/merge` 移出 v1，代码中确认不存在。
- **容器 mount/clone 语义**：`mode`/`ref` 只落库（`containers.mode/ref`），`docker.Run` 不消费二者（见 §9）。
- **容器相关 boss HTTP API / SSE**：无；容器/镜像只经 MCP 工具与 DB 暴露（boss 前端无容器页）。
- **tmp 清理任务 / workspace `.git/info/exclude`**：未实现（README 已知限制；自动 git 的 ignore 是数据目录 `.gitignore`）。

与其他 domain 的交互：
- work：镜像/容器都挂 `projectId`，`requireProject` 校验项目存在；`projects.container_config` 字段存在但无读写语义（`internal/infra/sqlite/work_acceptance.go` 只做透传）。
- agents：工具调用身份来自 agent token（`/mcp` → `CallTool`）；`container_exec` 记录 `agent_id`；日志物化路径用 agent cwd。
- system：目录/文件权限由 hub 统一（0700/0600）；启动恢复 `RecoverAsyncState` 由 `internal/app/app.go:Start` 调；日志被自动 git ignore。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 数据表/文件 | 对外接口 |
|---|---|---|---|
| 镜像构建（async） | `internal/app/containers.go:toolImageBuild`（建行 → goroutine → `docker.Build` → `UpdateImageStatus`；30min context timeout；build 并发 1） | images；`<data>/logs/images/<imageId>.log` | MCP `image_build` |
| 镜像列表/状态 | `internal/app/containers.go:toolImageList` | images | MCP `image_list` |
| 容器创建 | `internal/app/containers.go:toolContainerCreate`（校验 image ready + docker 可用 → `docker.Run` → 落行 → audit） | containers（docker_id 见 schema v2）；`docker create <image> sleep infinity` | MCP `container_create` |
| 容器生命周期 | `toolContainerStart/Stop/Remove/List`；`docker.Start/Stop/Remove/Logs` | containers.status | MCP `container_start/stop/remove/list` |
| 容器内执行（async） | `toolContainerExec`（仅 running；建行 → goroutine → `docker.Exec` → `UpdateContainerExec`；默认 10min，可配 timeoutMs ≤1h；exec 并发 2） | container_execs；`<data>/logs/execs/<execId>.log` | MCP `container_exec` |
| 执行结果/容器日志 | `toolContainerLogs`（带 execId 读 outputPath 尾部；不带则 docker logs）；`readLogTail` | container_execs、docker logs | MCP `container_logs` |
| docker 可用性/错误 | `requireDocker`（`docker.Available`：`docker version` 5s 超时）→ `CONTAINER_UNAVAILABLE` + hint | — | 工具错误 |
| 真实 docker 端口 | `internal/infra/docker/docker.go:Runner`（Available/Build/Run/Start/Stop/Remove/Exec/Logs，全部 exec CLI） | — | 内部（`ports.DockerRunner`） |
| E2E 假 docker | `internal/infra/docker/fake.go:Fake`（内存状态；tag 含 `fail` 失败；命令含 `exit1` 返回 1；20/10ms 延迟） | — | 内部（`AG_FAKE_DOCKER=1`） |
| 状态恢复 | `internal/infra/sqlite/m4.go:RecoverAsyncState`（app.Start 调用） | images、container_execs | 启动时 |
| 幂等 | `internal/app/containers.go:idemKey/idemGet/idemSet`（内存 map，上限 2048 后清空；image_build/container_exec 支持 clientRequestId） | — | 工具参数 |
| 大输出 tmp 物化 | `internal/app/knowledge_tools.go:renderToolText/materializeOutput`（>1KB/100 行写 `<agent cwd>/.agent-groups/tmp/<tool>/output.txt`） | 文件系统 | MCP 结果形状 |
| SQL 仓储 | `internal/infra/sqlite/m4.go`：Create/Get/List Image、UpdateImageStatus、Create/Get/List Container、UpdateContainerStatus、Create/Get/UpdateContainerExec | 3 张表 | 内部 |

## 3. 代码结构

- `internal/app/containers.go`：`registerContainerTools`（9 个工具 schema）+ 9 个 handler + 公共辅助（`requireDocker`、`backgroundCtx`、`idem*`、`acquireAsync`、`writeAsyncLog`、`containerByID`、`readLogTail`）。
- `internal/infra/docker/docker.go`：真实 docker CLI 适配（不解析 JSON、不管理镜像清理；exec 固定 `sh -c`；logs 用 `--tail`）。
- `internal/infra/docker/fake.go`：确定性 fake（E2E/单测）；`BuildCount()` 供测试断言调用次数。
- `internal/domain/ports/ports.go`：`DockerRunner` 端口 + `DockerBuildRequest/DockerRunRequest/DockerExecRequest/DockerExecResult`；images/containers/execs 仓储接口在 `Queries`。
- `internal/infra/sqlite/m4.go`：三张表 SQL；`containerColumns` 含 v2 追加的 `docker_id`。
- `internal/infra/sqlite/schema_v1.sql` + `schema_v2.sql`：DDL 与 v2 迁移（`ALTER TABLE containers ADD COLUMN docker_id`）。
- `internal/domain/shared/types.go`：`Image/Container/ContainerExec` DTO + image/container/exec 状态常量。
- 入口：MCP `/mcp`（`internal/hub/mcp.go:handleMCP` → `app.CallTool`）；docker runner 在 `cmd/agent-groups/main.go:runHub` 按 `AG_FAKE_DOCKER` 选择。
- **缺失结构**：无 `internal/domain/workspace` 包、无 workspace/repo/worktree 端口与实现（`internal/domain/*` 无 workspace 目录），workspace 能力目前只剩“项目容器/镜像”。

## 4. 数据模型

- `images`：id、project_id、tag、dockerfile、context_path、ref、status(building|ready|failed)、error、log_path、created_at、built_at；索引 `(project_id, created_at)`。
- `containers`：id、project_id、image_id(FK images)、docker_id（v2 迁移追加，NOT NULL DEFAULT ''）、name、mode(mount|clone)、ref、status(created|running|stopped|exited|removed|failed)、ports(JSON)、created_by、created_at、updated_at；索引 `(project_id, status)`。
- `container_execs`：id、container_id(FK containers)、agent_id、command、status(running|succeeded|failed|unknown)、exit_code、output_path、error、created_at、finished_at；索引 `(container_id, created_at)`。
- Go DTO：`shared.Image`、`shared.Container`（`Ports` 是 JSON 字符串）、`shared.ContainerExec`（`ExitCode *int`）；状态常量见 `internal/domain/shared/types.go`。
- 文件：构建/执行输出 `<data>/logs/images/<id>.log`、`<data>/logs/execs/<id>.log`（`writeAsyncLog`，0600）；大工具输出在 `<data>/agents/<id>/work/.agent-groups/tmp/`。
- `projects.container_config`：TEXT 列 + `shared.Project.ContainerConfig` 字段，但目前无写入 schema（项目创建不设置）也无消费者（`待核对`是否废弃）。

## 5. 对外接口

- MCP tools（9 个，均要求合法 agent token；leader/niuma 无角色限制，`loadAgent` 只校验存在）：
  - `image_build{projectId,tag,dockerfile?,context?,ref?,clientRequestId?}` → `{imageId,status:"building",hint}`（同 tag 正在 building 则返回 existing imageId；`clientRequestId` 重放返回同一 imageId）；
  - `image_list{projectId}` → `{images:[Image]}`；
  - `container_create{projectId,imageId,mode?,name?,ref?,ports?}` → `Container`（image 非 ready → CONFLICT；docker 不可用 → CONTAINER_UNAVAILABLE；docker 失败 → TOOL_FAILED retryable）；
  - `container_start|stop|remove{containerId}` → 更新后的 `Container`；
  - `container_list{projectId}` → `{containers:[Container]}`；
  - `container_exec{containerId,command,timeoutMs?,clientRequestId?}` → `{execId,status:"running",hint}`（容器非 running → CONFLICT；并发满 → ASYNC_BUSY）；
  - `container_logs{containerId,execId?,tail?}` → 有 execId 时 `{execId,status,exitCode,error,outputPath,lines,truncated}`，否则 `{containerId,lines}`；大结果经 `renderToolText` 物化成 tmp 路径。
- Boss HTTP：**无容器/镜像端点**；`GET /api/v1/projects` 会带 `containerConfig` 字段（无写入口）。
- SSE：**无** image/container 事件（`containers.go` 无 `publish` 调用）；状态只能轮询工具查询。
- 内部端口：`ports.DockerRunner`（8 方法）；async 并发：`App.buildSem=1`、`App.execSem=2`（`internal/app/app.go:New`，硬编码）。
- 错误码：`CONTAINER_UNAVAILABLE`、`ASYNC_BUSY`、`CONFLICT`、`NOT_FOUND`、`BAD_ARG`、`TOOL_FAILED`（docker 失败 retryable）。

## 6. 状态机与不变量

```mermaid
stateDiagram-v2
  [*] --> building: image_build
  building --> ready: docker build ok
  building --> failed: build error / hub restart(Restore)
  ready --> running: container_start
  created --> running: container_start
  running --> stopped: container_stop
  stopped --> running: container_start（允许，docker start）
  created/running/stopped --> removed: container_remove
  running --> exec_running: container_exec
  exec_running --> succeeded: exitCode==0
  exec_running --> failed: err/exitCode!=0
  exec_running --> unknown: hub restart(RecoverAsyncState)
```

- 不变量（实现层面）：
  - `container_create` 要求 image.status=ready；`container_exec` 要求 container.status=running（均 app 校验，非 DB 约束）。
  - image 状态由后台 goroutine 单向推进（building→ready/failed），无取消/重试工具；同一 tag 并发 build 返回 existing（预查 + 内存幂等）。
  - 容器/exec 行先落库再异步执行；执行结果以 `UpdateImageStatus/UpdateContainerExec` 回写（background ctx，hub 停机时可能丢失，重启由 RecoverAsyncState 兜底）。
  - async 并发上限：build 1、exec 2（`acquireAsync` 非阻塞，满则 ASYNC_BUSY）。
- 边界：docker 不可用时所有容器/镜像工具返回 CONTAINER_UNAVAILABLE（含 hint），不落行（image_build 在 docker 校验后建行）。

## 7. 相关流程

- 容器 async 主线：`flows/32-flow-message-turn.md`（agent 回合中调工具）→ 本域 9 个工具；E2E 证据见 `test/e2e/tests/06-containers.spec.mjs`（E7：build→image_list→container_create/start→exec→logs→stop→remove）。
- 启动恢复：30（`app.Start` 的 RecoverAsyncState）。
- 自动 git：08/28（logs/workspaces 被 ignore；workspace 文件本身未实现）。

## 8. 测试

- `internal/app/tools_test.go`：
  - `TestContainerAsyncStateMachine`：fake docker 全链路（image_build 幂等/ready、container create/start/exec/status/logs/stop/remove、stopped 容器 exec CONFLICT、failed build）。
  - `TestContainerUnavailableWithoutDocker`：未配置 docker → CONTAINER_UNAVAILABLE。
- `internal/infra/docker`：无单测（真实 CLI 路径未测）；fake 被 app/E2E 覆盖。
- E2E：`test/e2e/tests/06-containers.spec.mjs`（E7，`AG_FAKE_DOCKER=1`）。
- 缺口/未测：真实 docker 行为（create/exec 错误语义、镜像清理）、hub 重启时 building/running 的恢复路径（`RecoverAsyncState` 无单测）、并发上限（ASYNC_BUSY 路径）、幂等 map 清空后的旧请求重放、tmp 输出物化的本地文件断言（E6 覆盖 kb 结果，不覆盖 container_logs）。

## 9. 设计 vs 实现偏差

1. **repo/worktree/branch 子能力完全缺失（本域最大缺口）**：D1 §3.1/§3.2 定义 workspace 管“项目仓库/worktree/容器与镜像”，D3 §2.1.1 说平台在 infra 层管理 clone/init/worktree create，D4 §1 数据目录有 `<data>/workspaces/<projectId>/`；代码中无 workspace 包/端口/表/目录创建，agent cwd 是 `<data>/agents/<id>/work` 而非项目仓库或 worktree，项目也没有 repo URL/branch 字段。`acceptance_submit` 的 `branch` 仅作为验收证据字符串（`internal/domain/shared/types.go:AcceptanceSubmitInput`）。→ **待核对是否 Stage 5 补**。
2. **mount/clone 只存不生效**：`container_create` 校验并落 `mode/ref`，但 `internal/infra/docker/docker.go:Runner.Run` 只用 name/ports/image，忽略 mode/ref；README 也记录“mount/clone 语义只记录未实现”。
3. **docker.Run 固定启动命令**：`docker create ... <image> sleep infinity`，无法自定义容器入口；与“项目容器”通用语义有差异。
4. **async 配置未接线**：D3 §5 的 `image.buildTimeoutMs`、`container.execTimeoutMs`、`container.buildConcurrency/execConcurrency` 在 `config.toml` 中不存在；实现为硬编码 30min（build）/10min 默认 + 参数（exec）/并发 1+2（`internal/app/app.go:New`、`containers.go:toolImageBuild`）。
5. **幂等语义弱于设计**：D3 §1.5 要求按 `(agentId, tool, clientRequestId)` 去重、窗口 5 分钟；实现是进程内 map（`idemSet` 上限 2048 后整体清空），无 TTL、重启丢失；且 map 键不含参数，参数不同但 clientRequestId 相同时会返回旧结果。
6. **无持久状态事件 / 无 boss API**：设计给 async 工具“领域句柄 + 查询”即可，但实现完全没有 SSE/HTTP 暴露 image/container 状态，boss 前端无法直接查看（只能通过 agent 回合或 MCP 手工调用）；`/meta` 也无容器状态。
7. **启动恢复不完整**：`RecoverAsyncState` 只把 images.building→failed、execs.running→unknown；容器状态（running）在 hub 重启后不校正（真实 docker 里可能已退出），且无孤儿容器/docker 进程清理（D4 §5.7 风险项）。
8. **审计不完整**：只对 container.create/start/stop/remove 写 `audit_log`；image_build/image_list/container_exec/container_logs 不审计（D3 §1.6 要求“所有工具调用写审计”）。
9. **docker 真实路径未验收**：E2E 只用 fake；真实 `docker` CLI 的错误映射（create 输出解析、exec 超时被 context kill）未测试。
10. **`projects.container_config` 悬空**：列 + DTO 存在但无写入/消费（`internal/infra/sqlite/work_acceptance.go` 仅透传），`待核对`是否应删除或接入容器默认配置。
11. **tmp 输出边界**：设计写 workspace 的 `.git/info/exclude` 并 7 天/200MB 清理；实现只在 agent cwd 下 `materializeOutput`，无清理、无 exclude 写入（README 已知限制）。
12. **工具顺序非稳定**：`internal/app/tools.go:ToolSpecs` 只对前 7 个工具定序，其余（含 9 个容器/镜像工具）按 map 遍历顺序输出，与注释“stable order”不符（影响 tools/list 的可复现性，见 35）。

## 10. review 关注点 / 风险

- **workspace 域名不副实**：只有“容器/镜像”，项目仓库/worktree/branch 未实现；如果产品要“agent 在项目仓库里干活”，当前 cwd/隔离与验收证据链（branch）都不可用，需尽快决定 Stage 5 补或从 v1 范围移除。
- **异步状态与真实 docker 漂移**：DB 行是状态真源但无对账；hub 崩溃/重启、docker daemon 重启、手工 docker 操作都会让 DB 与真实容器不一致（`RecoverAsyncState` 只覆盖两类）。
- **无取消/超时查询**：build/exec 没有 cancel 工具，exec 超时由 context 控制但 docker exec 客户端被 kill 后容器内进程可能残留（真实 docker 风险，未验证）。
- **权限模型**：任何 agent token 都能对任意项目创建/操作容器（只校验项目存在，不校验 agent 角色/项目归属），容器执行等价于平台侧命令执行入口，与 D3 “受容器权限/审计约束”的表述存在差距（审计也只覆盖部分动作）。
- **镜像 tag 冲突**：同 tag 并发 build 由预查+内存幂等收敛，但多实例/重启后可能重复构建；docker build 失败信息只落 error 字段+日志文件。
- **并发上限与背压**：build 1/exec 2 硬编码；ASYNC_BUSY 无排队，agent 需要重试；exec 输出全量读入内存后写文件（大输出内存风险）。
- **fake 与真实的语义差**：E2E 全绿很大程度依赖 fake 的确定性（tag 含 fail、命令含 exit1），真实 docker 的失败模式（权限、镜像不存在、daemon 未启动）未在 CI 覆盖。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

原"未实现"项已在整改变更中落地：

- 新包 `internal/infra/workspace`（`workspace.go`）+ `ports.WorkspaceManager`：`EnsureRepo`（`<data>/workspaces/<projectId>/repo`：repo_url 存在则 clone，否则 git init+README 初始 commit，tmp+rename）、`EnsureWorktree`（`wt/<agentId>`，`git worktree add -b agent/<agentId>`，幂等/prune/复用）、`RemoveWorktree`/`RemoveProjectWorktrees`；
- app 接线路：`project_create` 接受 `repoUrl/defaultBranch/containerConfig` 并先建 repo；`StartAgent`/`worker_spawn` 按 effective defaultProjectId ensure repo+worktree，`runtime.AgentSpec.WorktreePath/Branch`，cwd=worktree；`task_assign` 跨项目切 owner worktree（下一次 spawn 生效）；project archive 清理 worktree；requirement close 保留；
- 读面：`GET /agents/{id}` 返回 `workspace{projectId,path,branch}`、顶层 `worktree/branch`、`effectiveConfig.workspace`；
- 容器：`container_create` `mode=mount` bind 项目 repo → `/workspace`，`mode=clone` `docker cp` 进容器；宿主端口从项目 `container_config.ports` 分配（无则 OS 临时）并做项目内冲突 409，`containers.ports` 返回数组；Docker context/dockerfile 解析为项目 repo 绝对路径，构建失败日志含 docker 输出；
- 真机：mount/clone 均 PASS（[`real-smoke.md`](../../remediation/real-smoke.md)）；**数据目录须在 Docker Desktop 共享路径**（默认 `~/.agent-groups` 可；`/tmp` 下 mount 为空目录）。
