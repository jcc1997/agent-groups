# 10 工程架构

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 范围：分层与依赖规则、端口边界、进程模型、并发与锁、错误模型、数据所有权与事务边界、**设计 vs 实现偏差**、review 关注点
- 不涉及：业务域内的细节（见 domains/*）、构建链（见 11）、共享底座实现（见 12）

## 1. 分层与依赖规则

允许与禁止的依赖关系见下图与下表；每条规则都给出可执行的校验命令。

| 允许 | 禁止 | 校验命令（期望输出） |
|---|---|---|
| app → domain/ports/shared/platform/runtime | app → hub | `go list -deps ./internal/app \| grep internal/hub`（空） |
| hub → app/platform/events/static | hub → infra/sqlite（直接访问） | `go list -deps ./internal/hub \| grep internal/infra`（空） |
| infra → ports/shared/platform | domain → app/infra/hub/runtime | `go list -deps ./internal/domain/... \| grep -E 'internal/(app\|infra\|hub\|runtime)'`（空） |
| runtime → platform/adapters | 跨 domain 包互相 import | 人工检查 domain 目录 import（只允许 shared/ports） |

```mermaid
graph LR
  subgraph 入口层
    CMD["cmd/agent-groups"]
    HUB["internal/hub"]
  end
  subgraph 应用层
    APP["internal/app"]
  end
  subgraph 业务层
    DOM["internal/domain/*"]
    PORTS["internal/domain/ports"]
    SHARED["internal/domain/shared"]
  end
  subgraph 实现层
    INFRA["internal/infra/*"]
    RT["internal/runtime"]
  end
  subgraph 底座
    PLAT["internal/platform"]
  end
  CMD --> HUB --> APP
  APP --> DOM & PORTS & RT & PLAT
  DOM --> SHARED & PORTS & PLAT
  INFRA --> PORTS & PLAT
  RT --> PLAT
  HUB --> PLAT
  HUB -. "禁止直接依赖" .-> INFRA
  DOM -. "禁止反向依赖" .-> APP
```

- domain 内不 import 其他 domain 包；跨域共享放 `domain/shared`（DTO/枚举）或 `domain/ports`（接口）；
- 应用层编排跨域用例（例：验收裁决 = rooms + todos + work + agents + knowledge 的 app 编排），见 §6。

## 2. 端口与实现

| 端口 | 定义 | 实现 | 调用方 |
|---|---|---|---|
| `ports.Queries` / `ports.Store` | `internal/domain/ports/ports.go` | `internal/infra/sqlite.Store`（分域 query 文件） | app、各 domain 服务 |
| `ports.RuntimeDetector` | 同上 | `internal/infra/detect` | app.Meta |
| `ports.GitCommitter` | 同上 | `internal/infra/autogit` | app.gitTrigger / main |
| `ports.BoardStore` | 同上 | `internal/infra/boards` | app.whiteboard_tools |
| `ports.DockerRunner` | 同上 | `internal/infra/docker`（真实/ fake） | app.containers |
| `ports.Knowledge` | 同上 | `internal/infra/files` | app.knowledge_tools / 验收记忆 |
| `runtime.Port` | `internal/runtime/port.go` | `runtime.Manager`（DSH socket / 3 个 driver） | app（投递/事件/启停） |
| ToolExecutor | `app.ToolSpecs()` + `app.CallTool()` | app/tools.go | hub/mcp.go |
| EventBus | `internal/platform/events.Bus` | 进程内广播（ring 1024） | app.publish → hub SSE |

## 3. 进程模型（v0.3）

- **hub 进程**：HTTP/SSE + MCP endpoint + app/domain + SQLite + autogit + runtime manager；
- **agent 进程**（每 agent 一个）：dsh Host（含 Node 插件）、codex app-server、claude CLI、pi CLI；
- codex/claude/pi 的协议 driver 在 hub 内：`internal/runtime/driverproc.go` 为每 agent 建 `io.Pipe` + `go adapters.NewDriver(...).Run(...)`；driver 自己 spawn agent 进程（写 `agent.pid`）；
- DSH：hub 内 `dsh.go` 控制面 + `<data>/hub.sock` + 插件；插件在 dsh 进程内；
- 无 adapter 子进程/子命令（详见 D2 v0.3 §1.1.1、ADR-0003 修订）。

## 4. 并发、锁与超时

| 机制 | 位置 | 说明 / 风险 |
|---|---|---|
| SQLite WAL + busy_timeout | `internal/infra/sqlite/db.go` | 单写者；`Store.WithTx` 包多写操作；**无全局数据目录锁**（两个 hub 同目录会锁冲突） |
| 投递调度 goroutine | `internal/app/delivery.go`（`deliveryDispatcher.start/flush/deliverBatch`） | 每 agent 批次窗口合并（默认 1s）；`flush` 串行 per agent |
| runtime 事件消费 goroutine | `internal/app/runtime_events.go`（`consumeRuntimeEvents`/`handleRuntimeEvent`） | 单循环消费所有 agent 事件；**无 recover**，panic 会影响 hub（review 关注） |
| driver goroutine（每 agent） | `internal/runtime/driverproc.go`、`manager.go` | 阻塞 I/O；hub 内 driver 有 recover 边界 + 超时 + 按 `agent.pid` 强杀（见 flows/37） |
| 异步容器任务 | `internal/app/containers.go` | `buildSem(1)`、`execSem(2)` 限并发；后台 goroutine 写状态；重启恢复见 `RecoverAsyncState` |
| autogit 防抖 | `internal/infra/autogit/autogit.go` | 独立 goroutine；失败只记 lastError |
| SSE 事件总线 | `internal/platform/events/bus.go` | 每订阅者 channel + ring(1024) 回放；慢订阅者处理方式需 review |
| app 状态锁 | `internal/app/app.go`（`mu`、`inflight` map） | inflight 记录"agent 正在被投递"的 room；`setInflight/clearInflight/isInflight` |

**超时现状**：MCP 工具调用没有强制 30s 超时（D3 §1.6）；无 QPS 限流；turn 超时在 driver/supervisor 内（codex/claude/pi 有 turn watchdog；DSH 由插件/管理侧处理）。属于已知偏差。

## 5. 错误模型

- 统一 `shared.Error{Code, Message, Hint, Retryable}`（`internal/domain/shared/errors.go`）；错误码见 `shared.Code*`（BAD_ARG/UNAUTHORIZED/FORBIDDEN/NOT_FOUND/CONFLICT/ROOM_CLOSED/NOT_CAUGHT_UP/TODO_EXISTS/ASYNC_BUSY/TOOL_*/CONTAINER_UNAVAILABLE/RUNTIME_*/PROTOCOL_MISMATCH/INTERNAL）；
- HTTP：`hub.writeError` 把 `shared.Error` 映射为 HTTP status + `{"ok":false,"error":{...}}`；非 `shared.Error` 一律 INTERNAL，不泄漏内部细节；
- MCP：`hub/mcp.go` 把工具错误包成 `{"ok":false,"error":...}`；`isError=true` 只用于协议级失败（未知工具/鉴权/协议），业务错误 `isError=false`；
- 鉴权：boss token → `/api/v1/*`；agent token → `/mcp`；健康检查公开；错误码与 HTTP status 对应见 `hub/handlers.go` 的 `writeError` 分支（review 关注点：401/403/404/409 映射是否与 D3 §4 一致）；
- **不做 fail-closed 审批**：平台不代执行危险操作，审批是协作约定（D3 §2.5），不存在 approvalId/状态机——review 时不要按"平台安全边界"预期它。

## 6. 数据所有权与事务边界

| 数据 | 主写方 |
|---|---|
| projects/requirements/tasks | app `tools_work.go` + domains/work |
| rooms/room_members/messages/threads/cursors | app `rooms.go` + domains/rooms |
| deliveries/notices、delivery 调度状态 | app `delivery.go` + infra/sqlite |
| todos/meetings/acceptances | app `rooms.go`/`meetings.go`/`03` 编排 + infra/sqlite |
| agents/agent_configs/access_tokens | app `agents.go`/`admin.go` |
| images/containers/container_execs | app `containers.go` |
| kb_fts | app `knowledge_tools.go`（kb_index 重建） |
| audit_log/outbox | app 各处 `audit()`；outbox 表存在但未使用（review 关注） |

事务：多写操作通过 `Store.WithTx`（示例：CreateLeader、decide、acceptance_submit/decide、meeting close、kb_write、task 更新、admin settings/token）。跨域业务不变量（验收通过 → 关需求 + 停团队 + 写记忆 + 关房间 + todo done）在 app 编排里一次事务内完成（`rooms.go:decide` 路径）。

## 7. 设计 vs 实现偏差（review 必看）

| # | 设计（stage3） | 实现 | 影响 |
|---|---|---|---|
| 1 | D3 工具面 51 个 | 实际注册 48 个：缺 `room_enter`、`worker_spawn/list/stop/config`、`task_assign/status/note`；多出 `project_create/list/read/update`、`task_list` | 多 agent（niuma）管理、房间切换未实现；项目工具超出 D3 契约（验收/UI 需要） |
| 2 | D1 §5.2 数据目录单实例锁 | 未实现 | 两个 hub 同目录会 SQLite 锁冲突（troubleshooting 已记录） |
| 3 | D5 OTel traces/metrics/turn 记录 | 未实现；仅 slog(JSON) 到 stderr + 异步任务日志 + `/meta` 路径 | 排障能力弱于设计；已在 stage4 限制记录 |
| 4 | D6 CI（PR 单元 / main E2E） | 本地有 `make test` 与 Playwright；无远端 CI | 门禁靠人工执行 |
| 5 | D3 §2.5 审批无 fail-closed | 一致（有意不做） | 安全边界=工作区/runtime 权限 |
| 6 | D3 SSE 事件 `system.notice` | 未实现（已实现 `agent.status`/`delivery.failed`/`message.created`/`room.closed`/`room.updated`/`todo.created`/`todo.updated`） | 前端无对应处理 |
| 7 | D3 §1.2 MCP session 绑定 agentId | initialize 返回 `Mcp-Session-Id`，后续请求**不校验 session**（仍按 token 鉴权） | 协议完整性弱；本地单用户可接受 |
| 8 | D3 §1.6 30s 工具超时 + 10 QPS | 未实现 | 慢工具可能挂住请求 goroutine（driver 侧另有超时） |
| 9 | D4 的 `outbox` 表 | 建表但未使用；domain event 直接进程内发布 | 重启期间事件丢失（当前无跨重启事件需求） |
| 10 | D2 的 4 runtime 真机矩阵 | DSH/Claude/Codex 单回合真机 PASS；Pi 待凭据 | 见 stage4 限制 |
| 11 | D3 验收裁决 "stop niuma" | `agents.stopNiuma` 存在，但当前没有 niuma 创建工具，实际为空操作 | 多 agent 团队能力缺失（同 #1） |

> 其他域内偏差（如 workspace 的 worktree/repo、system 的版本检查）在各 domain 文档里单独列。

## 8. Review 关注点

1. `deliveryDispatcher` 与 `consumeRuntimeEvents` 都是单 goroutine 循环，**无 recover**——一次 panic 会带崩 hub；是否该加 recover + 重启循环？
2. SQLite 事务边界：验收裁决等跨域编排是否真的在一个事务里（`rooms.go:decide` 路径），失败时各表是否一致；
3. 并发写：同一 room 的 seq 分配、同一 agent 的 inflight 标记、async 容器状态更新与重启恢复的竞态；
4. 鉴权映射：`hub.requireBoss/requireAgent` 与 handler 内二次校验（如 mcp 内 identity 检查）是否覆盖全部入口；
5. 错误码/HTTP status 与 D3 §4 的一致性；
6. 缺失工具（#1）是否影响产品验收口径（尤其 niuma 团队能力）；
7. `/meta` 的 runtime 检测缓存 30s 与 UI "重新检测" 的交互；
8. 依赖规则校验命令是否在 CI/本地跑过（当前无 CI，建议加入 `make lint-deps`）。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

原 §7「设计 vs 实现偏差」大部分已消除，当前状态：

- **工具面**：61 个（D3 51 + project_*4 + task_list 1 + worker_*/room_enter/task_* + skill_*5）；D3 as-built §11 已回写；
- **进程模型**：不变（hub+agent 两类；无 adapter 进程）；
- **可靠性**：数据目录锁 `<data>/.lock`、MCP 30s 超时 + 10 QPS + session 绑定、delivery 持久化/重试/batchLimit/窗口、SSE resync（system.notice）、Origin 校验、tmp/日志清理、git daily snapshot+gc、迁移前 `.bak`、`hub.log`；
- **可观测**：OTel SDK（无网络 exporter）+ traces.jsonl、turn 记录、metrics.jsonl、`/meta.obs`；
- **workspace**：`internal/infra/workspace` 实现 repo init/clone、worktree、runtime cwd、容器 mount/clone/端口分配（D3/D4 as-built 已回写）；
- **未完成/外部阻塞**：Pi 真机（无 CLI/凭据）、DSH 真机（需 model/provider + 凭据；已 fail-fast `RUNTIME_CONFIG_REQUIRED`）；无远端 CI runner（本地 `make check`/`make e2e` 已就绪）；
- 平台新增依赖：`go.opentelemetry.io/otel` + `otel/sdk/trace`（仅本地 JSONL exporter，无 OTLP）。
