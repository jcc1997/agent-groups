# Stage 4 整改审计切片：hub-backend（后端 app/domain/hub/infra/platform）
> 历史基线说明：本文是 2026-12-10 整改审计快照；2026-12-12 Skills v2 已实现统一仓库/选择/热更，当前行为见 `docs/stage4/review/domains/24-domain-agents.md` §11 与 `flows/38-flow-prompt-skill.md`。

- 对应提交：`2b98148`（整改审计时工作区 HEAD；此后实现变更以新 head 为准）
- Owner：hub-backend（task-13）
- 范围：`cmd/agent-groups`、`internal/{app,domain,hub,infra,platform}`；不含 `internal/runtime/**`（runtime-layer）、`web/**`（frontend）、`test/e2e`（lead）。规格源：stage1（产品定义）、stage2（ADR）、stage3 D1/D3/D4（D2/D5/D6 仅在跨域引用处提及）。
- 状态图例：✅ 符合规格（有实现与测试）/ 🟡 部分或偏差 / ❌ 未实现 / ⚪ 待审计或规格执行细节缺失（spec-clarify）。
- 测试引用：单测=`包/测试函数`；E2E=`test/e2e/tests/*`（E1 setup+chat、E2 chat/SSE、E3 notice、E4 approval、E5 acceptance、E6 tmp、E7 containers、E8 autogit、E9 restart、E10 meeting；团队场景 T2 尚不存在）。

## 0. 结论摘要

- **P0 缺口（本批 task-13 负责）**：团队/niuma 全链路（worker_* 4 工具、role=niuma 创建/配置/继承/prompts+skills、团队房间与投递、验收通过停团队）❌；`room_enter` ❌；`task_assign/task_status/task_note` ❌（能力部分在 task_update）；`requirement_update` 可绕过验收 🟡→需修；`pageId` 非法返回 INTERNAL；autogit 未忽略 `hub.sock`。
- **P0 缺口（B4 可靠性，主要非本批但仍属后端）**：数据目录锁、MCP 超时/QPS/session 校验、delivery 持久化/重试/batchLimit/窗口配置、SSE resync、tmp/日志清理、DB `.bak`、git 每日快照/gc、Origin 校验、`hub.log` 落地。
- **已实现且 E2E 覆盖**：M1–M5 主链路（agents/rooms/delivery 窗口与信封/审批知会/验收/知识/白板/容器 async/会议/自动 git/SPA 内嵌/tmp 输出），详见下表。
- 规格执行细节缺失 14 项集中在 §13，需 lead/boss 拍板（worker_*/task_* schema、niuma 房间与状态命名、prompts/skills 注入方式、max_niuma 位置等）。

## 1. D1 §3 领域划分与领域协作

| 规格条目（出处） | 实现位置 `文件:函数` | 测试 | 状态 |
|---|---|---|---|
| work：项目/需求/任务；“需求关闭唯一途径=验收通过”（D1 §3.2） | `internal/app/tools_work.go:toolProject*/toolRequirement*/toolTask*`；`internal/infra/sqlite/work_acceptance.go` | `internal/app/tools_test.go:TestWorkToolsCRUDAndPermissions`、`admin_test.go:TestBossReadAPIsAndKnowledgeFiles` | 🟡 `requirement_update` 可直改 accepted/closed（B6 X1） |
| work：一个任务最多一个 owner；需求归属唯一 leader | `internal/app/tools_work.go:toolTaskCreate`/`toolRequirementCreate`；`internal/domain/work/work.go` | `TestWorkToolsCRUDAndPermissions` | 🟡 owner 可为空/可任意改，无“最多一个 owner”强校验（数据层保证单列，语义 OK；待澄清 Q12） |
| rooms：房间/成员/消息/线程/游标；时间线 seq 单调；关房只读；leader 常驻直聊；发言闸门（D1 §3.2） | `internal/app/rooms.go`、`internal/app/tools.go:toolRoomSay/toolRoomRead`；`internal/infra/sqlite/agents_rooms.go` | `internal/app/tools_test.go:TestRoomSayBatchSeqContiguousAndIdempotent/TestRoomSayGateRequiresCaughtUp/TestThreadMessages`；E1/E2/E4 | 🟡 threads/thread_followers 表未用（X6）；inflight 闸门豁免（偏差已记账） |
| delivery：订阅/窗口/通知；一个 agent 同一时刻只有一个活跃投递时间线；未追平不投递；notice 不占 seq/水位、合并推送（D1 §3.2） | `internal/app/delivery.go:*`、`internal/domain/delivery/delivery.go:RenderEnvelope`；`internal/infra/sqlite/todos_delivery.go` | `tools_test.go:TestDeliveryCoalescesWindow/TestNoticeInboxAndDeliveredMerge`；E2/E3 | 🟡 subscriptions/catchingUp/active-timeline 未实现（H5）；窗口/批上限/重试见 D3 §2.6 |
| todos：待办/会议/验收；每 leader 最多 1 条待办；验收通过/打回带结论（D1 §3.2） | `internal/app/meetings.go`、`internal/app/tools_work.go:toolAcceptanceSubmit`、`internal/app/rooms.go:decide`；`internal/domain/todos/todos.go` | `tools_test.go:TestMeetingFlow/TestAcceptanceSubmitFlowAndLeaderOnly/TestTodosStatusAllFilter` | ✅（DB 无唯一约束，靠事务预查；见 X6/风险） |
| agents：生命周期/配置/提示词/skills；niuma 归属唯一 leader；配置继承 niuma>leader>角色模板>平台默认（D1 §3.2） | `internal/app/agents.go:*`；`internal/domain/agents/agents.go` | `hub/server_test.go:TestCreateLeaderCreatesTokenAndDirectRoom/TestAgentStartStopSpawnsRuntimePort`；`tools_test.go:TestAgentStatusFromRuntimeEvents` | ❌ niuma 创建/配置/继承/prompts/skills 全部缺失（N1–N3）；leader 生命周期 ✅ |
| knowledge：知识库/记忆/上下文注入；boss 记忆 supersede/evidence；文件写入触发自动 git（D1 §3.2） | `internal/app/knowledge_tools.go`、`internal/infra/files`、`internal/infra/sqlite/m4.go` | `tools_test.go:TestKnowledgeAndMemoryTools`；`admin_test.go:TestBossReadAPIsAndKnowledgeFiles` | 🟡 supersede 未接线；FTS 新鲜度（X7）；kb_context 简化 |
| whiteboard：块 id 稳定、序列化唯一写入口、跨页引用失效提示、需求关闭只读（D1 §3.2） | `internal/domain/whiteboard`、`internal/infra/boards`、`internal/app/whiteboard_tools.go` | `domain/whiteboard/whiteboard_test.go`；`tools_test.go:TestWhiteboardToolsAndCrossPageRefs`；`hub/server_test.go:TestBossBoardReadAPI` | 🟡 自定义块格式、move 非原子、需求创建不建白板（X8） |
| workspace：项目仓库/worktree/容器镜像；一个 agent 一个 worktree（D1 §3.2/§3.4） | 仅容器：`internal/app/containers.go`、`internal/infra/docker`；worktree 无 | `tools_test.go:TestContainerAsyncStateMachine`；E7 | ❌ worktree/branch 生命周期（N9/N10，task-17）；容器 mount/clone 语义未生效（N11） |
| system：设置/token/runtime 检测/版本/自动 git 状态（D1 §3.2） | `internal/app/admin.go`、`internal/infra/detect`、`internal/infra/autogit`、`internal/hub/handlers.go:handleGetSettings/handleRotateToken/handleGitStatus` | `admin_test.go:TestSettingsAtomicWriteAndRestartFlag/TestRotateBossTokenRevokesOldToken`；E8 | 🟡 物理上未独立 domain 包（app/infra 承载，实现可用）；自动 git 缺每日快照/gc（H8） |
| 领域协作：跨域零代码依赖、app 编排、事件解耦（D1 §3.3/§3.4） | `internal/domain/*` 纯规则；`internal/app` 编排 + `store.WithTx` | review 文档核对 + 编译边界 | 🟡 MessagePosted→delivery 为 app 直接调用；EventBus 仅 SSE（无领域 outbox/事件总线幂等）；跨领域强一致事务边界见各 flow |

## 2. D1 §5 进程模型与生命周期

| 规格条目（出处） | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 进程树（D1 §5.1，已由 D2 v0.3 修订为 hub+agent 两类，driver 进程内） | `cmd/agent-groups/main.go:runHub`、`internal/runtime/manager.go:NewManager` | `internal/runtime/manager_test.go`（runtime owner） | ✅（设计已更新；adapter 子命令取消） |
| hub 生命周期 init→serving→shutting down；SIGTERM 优雅退出；先停 runtime 再关 HTTP/DB（D1 §5.2） | `main.go`（listener→`httpSrv.Shutdown`→`application.Shutdown`→defer `manager.Close`/`db.Close`/`committer.Close`） | `internal/hub/server_test.go`（进程内）；E9 | ✅（顺序：HTTP→app→manager→db→committer） |
| 数据目录单实例锁（D1 §5.2） | — | — | ❌ H1：无 flock/lock 文件（两 hub 可同开 data-dir） |
| agent 生命周期状态机 created→starting→idle/running/stalled/stopped/error/archived（D1 §5.2/D4） | `internal/app/agents.go:StartAgent/StopAgent`、`internal/app/runtime_events.go:handleRuntimeEvent`、`internal/domain/agents/agents.go:CanTransition` | `hub/server_test.go:TestAgentStartStopSpawnsRuntimePort`；`tools_test.go:TestAgentStatusFromRuntimeEvents` | 🟡 状态机有定义，但 archived 无 API、idle/running 由 runtime 事件近似、niuma 生命周期未接入（N1） |
| orphan 回收（hub 启动扫描 pid/socket 清理）（D1 §5.2） | `internal/runtime/manager.go:cleanupOrphans`（runtime owner） | runtime tests | ⚪ runtime-layer 负责；本切片不复核 |
| 崩溃恢复：重启后从 SQLite 恢复 room/message/cursor/agent session，agent 按 sessionId resume（D1 §5.2） | agent session：`internal/runtime`（`SessionID`）；room/message/cursor DB 持久化；async 恢复 `internal/app/app.go:Start`→`store.RecoverAsyncState` | E9；`internal/infra/sqlite/migrations_test.go:TestOpenIsIdempotent` | 🟡 delivery pending 队列无持久化（H5）；session resume 由 runtime 验证 |
| MCP endpoint 随 hub 生命周期（D1 §5.2） | `internal/hub/server.go:Handler`（`POST /mcp`） | `hub/server_test.go:TestMCPWhoAmIAndRoomSayAndNoReply` | ✅ |

## 3. D3 §1 共享 MCP HTTP endpoint

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 1.1 本机 `POST /mcp`、每 agent bearer token 路由、只监听本机（D3 §1.1） | `internal/hub/server.go:Handler/requireKind`；`main.go:mcpEndpointURL` | `hub/server_test.go:TestMCPRequiresAgentToken`（旧例在 M0 测试集） | ✅ |
| 1.2 `initialize` 返回 `Mcp-Session-Id`，后续请求带该头、session 绑定 agentId（D3 §1.2） | `internal/hub/mcp.go:handleMCP`（只发 header） | `hub/server_test.go:TestMCPWhoAmIAndRoomSayAndNoReply`（initialize） | 🟡 H4：session 未校验也不持久；身份仅靠 token |
| 1.2 协议版本协商/不兼容拒绝（`PROTOCOL_MISMATCH`）（D3 §1.2/§1.4） | `mcp.go` 回显 `protocolVersion`，无协商/拒绝 | 无 | ❌ |
| 1.2/v1 工具调用一律 JSON 响应（不流式）（D3 §1.2/§1.3） | `mcp.go:writeRPCResult/writeRPCError` | `TestMCPToolsListEmptyAndCallFails`（M0 旧例已更新） | ✅ |
| 1.5 `tools/list`/`tools/call` schema、结果文本=JSON `{ok,data|error}`、`isError` 仅协议级（D3 §1.5） | `mcp.go:handleMCP/toolResult`；`internal/app/tools.go:ToolSpecs/CallTool` | `hub/server_test.go:TestUnknownToolIsProtocolError`；E4/E5 | ✅ |
| 1.5 写操作 `clientRequestId` 幂等，窗口 5min（`(agentId,tool,clientRequestId)`）（D3 §1.5） | `internal/app/tools.go:toolRoomSay/scopedClientID`、`internal/app/rooms.go:bossText/decide`、`internal/app/containers.go:idemGet/idemSet` | `tools_test.go:TestRoomSayBatchSeqContiguousAndIdempotent/TestClientRequestIDScopedPerActor` | 🟡 键按 actor 命名空间已实现；**无 5min 过期**（DB 永久唯一 / 容器 in-memory 不清理），与设计窗口不同（更严格但内存 map 无界） |
| 1.6 一个 agent 同一时刻一个 active turn；工具可并发、写操作按房间/资源串行（D3 §1.6） | runtime supervisor（runtime owner）+ SQLite 单写者事务 | runtime tests；`tools_test.go` 批量/事务用例 | ⚪/🟡 hub 无额外 turn 约束；写串行由 SQLite 保证 |
| 1.6 sync 工具 30s 超时（`mcp.toolTimeoutMs`），超时 `TOOL_FAILED`（D3 §1.6） | —（`app.CallTool` 无 timeout；config 有 `mcp.tool_timeout_ms` 未使用） | 无 | ❌ H2 |
| 1.6 每 agent 工具调用限流 10 QPS（`RATE_LIMITED`）（D3 §1.6） | —（`RATE_LIMITED` 常量定义未使用） | 无 | ❌ H3 |
| 1.6 audit：所有工具调用写审计（actor/tool/参数摘要/结果/trace_id）（D3 §1.6/§7） | 部分：`internal/app/*` 中 21 个写操作 `a.audit`（room_say、decision、acceptance、workspace 写等），读工具与多数工具无审计 | 无专项测试 | 🟡 覆盖不全（读工具/容器/会议等未审计） |
| 1.7 traceparent 传播 + 子 span（D3 §1.7） | — | 无 | ❌ O1（B5） |

## 4. D3 §2 工具面（v1 51 个）

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 2.1 工具清单 51 个：身份/房间 5、通知 2、会议/验收 3、团队 4、work 9、知识/记忆 11、白板 9、容器/镜像 9（D3 §2.1） | `internal/app/*.go` `registerTool` 合计 48 个；缺 `room_enter`、`worker_spawn/list/stop/config`、`task_assign/task_status/task_note`；多出 `project_create/read/update/list`、`task_list`（N7/N8） | `hub/server_test.go:TestMCPWhoAmIAndRoomSayAndNoReply`（tools/list 断言部分名字） | ❌ 8 缺 / 5 多（本批补 8；多出项由 lead/boss 决 N8） |
| 2.2 大输出 inline 上限 1KB/100 行 → agent cwd tmp 目录 + meta.hint（D3 §2.2） | `internal/app/knowledge_tools.go:limitToolResult/materializeOutput`；`internal/app/tools.go:CallTool` | `tools_test.go:TestToolResultOverflowPolicy`；E6 | ✅ H12 |
| 2.3 async：`image_build`/`container_exec` 立即返回句柄、状态用 image_list/container_logs；同 tag building 去重；重启语义（D3 §2.3） | `internal/app/containers.go:*`；`internal/app/app.go:Start`→`RecoverAsyncState` | `tools_test.go:TestContainerAsyncStateMachine/TestContainerUnavailableWithoutDocker`；E7 | ✅（mount/clone 语义见 N11；大输出落 `<data>/logs/execs` 而非设计 tmp 目录——🟡 小偏差） |
| 2.3 `ASYNC_BUSY` 并发上限 build=1/exec=2（D3 §2.3/§5） | `internal/app/containers.go:acquireAsync` | 未直接测（并发路径）；假 docker 测状态机 | 🟡 常量固定（未接 config）；超限用例未测 |
| 2.4 schema 示例：whoami/room_read/room_say/no_reply/image_build/container_exec/kb_write/acceptance_submit（D3 §2.4） | `internal/app/tools.go/tools_work.go/knowledge_tools.go/containers.go` 对应 handler | `hub/server_test.go` 多个；`tools_test.go` 知识/容器 | ✅（本切片核对已实现工具的返回字段与示例一致；`acceptanceId==messageId` ✅） |
| 2.4 `worker_*` / `task_assign|status|note` 参数与返回 schema（D3 §2.1 仅名称） | — | — | ⚪ spec-clarify Q1/Q2：D3 未给出 schema，实现前需 lead 定参数 |
| 2.5 消息 kind 与卡片：text/notice/approval_request/acceptance/decision；批量原子/seq 连续/幂等；审批→待办；decision 校验（D3 §2.5） | `internal/domain/rooms/rooms.go`、`internal/app/tools.go:toolRoomSay`、`rooms.go:decide` | `domain/rooms/rooms_test.go`；`tools_test.go` 批量/回滚/裁决；E4/E5 | ✅ 语义实现；验收 rejected/手动关房 X2、SSE clientMsgId X3 待修 |
| 2.5 通知卡不产生待办；notice/approval 仅 leader+direct；decision 仅 boss（D3 §2.5） | `internal/domain/rooms/rooms.go:ValidateSayBatch/CardTodoKind` | `tools_test.go:TestNoticeCardCreatesNoTodo`、`TestDecisionValidationAndDuplicate` | ✅ |
| 2.6 投递信封内容（room/latest_seq/unread/pending_notices/pending_todo/回复契约）（D3 §2.6） | `internal/domain/delivery/delivery.go:RenderEnvelope`；`internal/app/delivery.go:deliverBatch` | `domain/delivery/delivery_test.go`；E2/E3 | 🟡 字段齐；固定 followup、无状态闸门、batchLimit 未实现（H5） |
| 2.7 权限：默认工具集 leader/niuma；通知仅本人；卡片 kind 限制；kb 写仅 leader；worker_* 仅 leader；容器开关；越权 `TOOL_FORBIDDEN`（D3 §2.7） | `internal/app/knowledge_tools.go:requireKnowledge`、`internal/domain/rooms/rooms.go`；worker_* 缺失 | `tools_test.go` 各工具权限断言 | 🟡 已实现的角色限制 ✅；worker_* 缺失；agent allowlist/容器开关未实现；越权返回 `FORBIDDEN`（D3 权限表默认用 FORBIDDEN/TOOL_FORBIDDEN 混用，待澄清 Q10） |

## 5. D3 §3 Boss HTTP API / SSE

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 3.1 前缀 `/api/v1`、bearer、`?token=` 引导、统一 `{ok,data|error}` 信封、写操作 clientRequestId（D3 §3.1） | `internal/hub/server.go`（路由/requireKind/writeOK/writeError）、`handlers.go`；`internal/app/*` | `hub/server_test.go` 全套；E1–E10 | ✅（clientRequestId 支持 boss 消息/decision） |
| 3.2 端点清单：health/meta/agents(6)/rooms(5)/events/todos/settings/token（D3 §3.2） | `internal/hub/server.go:Handler` | `hub/server_test.go` 各测试 | ✅ 全部实现（另加 work/knowledge/board/autogit 只读/状态 API，见 §4 N8/Q4） |
| 3.2 写操作校验 token + Origin/Host（防 DNS rebinding）（D3 §3.2/§7） | `internal/hub/server.go:guardLocalHost`（仅 Host 回环校验） | `hub/server_test.go` 无 Origin 用例 | 🟡 H10：Host 校验有，**Origin 未校验** |
| 3.3 SSE：`event: message` + id + JSON `{type,ts,data}`；事件类型 8 种；Last-Event-ID/`?after=` 补发；15s 心跳（D3 §3.3） | `internal/hub/sse.go:handleEvents/writeSSE`；`internal/platform/events/bus.go` | `hub/server_test.go:TestSSEStreamsEventWithLastEventID`；E2 | 🟡 已实现 7/8 类（缺 `system.notice`）；ring 1024；**过旧 Last-Event-ID 无显式 resync**（H6） |

## 6. D3 §4 / §5 / §6 / §7 错误码、配置、版本、审计安全

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 4 错误码全集与 HTTP 状态（D3 §4） | `internal/domain/shared/errors.go:HTTPStatus` | 各测试断言 code | 🟡 码表齐全；偏差：revoked token 返回 `UNAUTHORIZED`（设计 `TOKEN_REVOKED`）；非法 pageId 500 `INTERNAL`（X4）；多出 `TOOL_NOT_FOUND`/`METHOD_NOT_ALLOWED`；`RATE_LIMITED`/`TOOL_FORBIDDEN`/`RUNTIME_VERSION_UNSUPPORTED`/`PROTOCOL_MISMATCH` 定义未使用 |
| 5 配置项（D3 §5：data.dir/security.token/runtime.*/mcp.endpoint/tool.maxInline*/room.*/todo.maxPendingPerLeader/container.*/image.buildTimeoutMs/container.execTimeoutMs/tmp.*/delivery.*/turn.idleTimeoutMs/obs.otel.*（D3 §5） | `internal/platform/config/config.go` 仅 server/obs/mcp.tool_timeout_ms/autogit；其余硬编码（`internal/app/knowledge_tools.go` const、`internal/app/delivery.go` 默认窗口、`internal/app/containers.go` 常量） | `config_test.go` 仅现有字段 | ❌ 大部分配置键未接线（H5 等；本批不全部实现，按 gap register B4 排期） |
| 6 版本策略：HTTP `/api/v1`、MCP apiVersion 1、tool schema 版本（D3 §6） | `hub/server.go` 前缀；`mcp.go:serverInfo.apiVersion="1"` | `TestMeta...` | ✅ URL/API 版本；工具 schema 版本仅声明 |
| 7 审计与安全：token 分离/不进日志/参数脱敏/限流超时（D3 §7） | `internal/platform/token`（哈希存储）、`hub/requireKind`；audit 部分 | `token_test.go`；`hub/server_test.go:TestMCPRequiresAgentToken` | 🟡 token 分离与哈希 ✅；审计覆盖不全（§3）；限流/超时 ❌（H2/H3）；脱敏未系统化 |

## 7. D4 §1 数据目录布局

| 规格条目 | 实现位置 | 状态 |
|---|---|---|
| config.toml 唯一真源、0600、进 git（D4 §1） | `internal/platform/config/config.go:WriteDefault/Save`；`internal/app/admin.go:UpdateSettings` | ✅ |
| hub.db（WAL、不进 git）+ meta.json（可选） | `internal/infra/sqlite/db.go:Open`；meta.json 无 | ✅ DB；⚪ meta.json 可选未做（DB meta 表亦未写，见 §8） |
| agents/<id>/{dsh-home,work,logs,agent.json} | `internal/app/agents.go:agentDir/writeAgentFile`（agent.json 0600）；work 目录；dsh-home runtime 写 | ✅（配置快照字段将在 B1 扩展 prompts/skills/inherit）；dsh-home runtime-layer |
| projects/<id>/{project.json,knowledge} | knowledge ✅（`internal/infra/files`）；project.json ❌ | 🟡 project.json 快照缺失 |
| boards/<requirementId>/*.md | `internal/infra/boards` | ✅ |
| workspaces/<projectId>/（仓库+worktree） | — | ❌ N9（task-17） |
| logs/（hub.log、turns） | 仅 async 工具日志 `logs/images|execs`（`internal/app/containers.go:writeAsyncLog`）；`hub.log` 未写（H11） | 🟡/❌ |

## 8. D4 §2 SQLite schema / 迁移 / FTS

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 27 普通表 + kb_fts FTS5（trigram）；`access_tokens.kind/agent_id`；agents/rooms/messages/todos/acceptances/meetings/workspace 表（D4 §2.2） | `internal/infra/sqlite/schema_v1.sql` + `schema_v2.sql`（containers.docker_id） | `migrations_test.go:TestOpenMigratesToLatest`（28 表计数/关键表/28=27+1） | ✅ 表齐全；**使用率**：`task_notes`、`threads`、`thread_followers`、`subscriptions`、`outbox`、`meta` 无写入方（X6）；`meetings`/`acceptances`/`images`/`containers`/`container_execs`/`audit_log`/`kb_fts`/`boss_memories` 已用 |
| 连接/PRAGMA：WAL、synchronous=NORMAL、foreign_keys=ON、busy_timeout=5000、写事务短（D4 §2.1） | `internal/infra/sqlite/db.go:Open`（另加 `_txlock=immediate`）、`internal/infra/sqlite/store.go:WithTx` | `migrations_test.go:TestOpenIsIdempotent`；app 事务用例 | ✅（单写者串行） |
| append-only 迁移、事务内执行、user_version、版本过高拒绝启动（D4 §2.3） | `db.go:migrations/Migrate/apply` | `TestOpenMigratesToLatest`、`TestOpenIsIdempotent` | ✅ |
| 迁移前自动 git commit + DB `.bak` 快照（D4 §2.3/§3.4） | git：`cmd/agent-groups/main.go:runHub`→`autogit.Checkpoint("pre-migration")` ✅；`.bak`：无 | `internal/infra/autogit/autogit_test.go:TestAutoGitCheckpointAndDisabled` | 🟡 H9：`.bak` 缺失 |
| FTS5 派生索引：kb_index 事务 DELETE+INSERT、trigram、2 字 LIKE 兜底、无 kb_docs、integrity-check/optimize（D4 §2.4） | `internal/infra/sqlite/m4.go:KBIndexReplace/KBSearch`；`internal/app/knowledge_tools.go:toolKBIndex` | `migrations_test.go:TestFTS5Works`；`tools_test.go:TestKnowledgeAndMemoryTools` | 🟡 索引重建/LIKE ✅；无 integrity-check/optimize/增量（X7） |
| 数据所有权/事务边界（D4 §5.6 风险）：单 DB、消息/裁决跨表事务（D4 §5.6） | `internal/app/rooms.go:decide` 等 `WithTx`；notice/知识/停 niuma 在事务外 | `tools_test.go:TestDecisionValidationAndDuplicate`；`TestAcceptanceSubmitFlowAndLeaderOnly` | 🟡 主数据强一致；跨域副作用事务外（偏差已记账，可接受但需 review） |

## 9. D4 §3 自动 git / §4 持久化边界

| 规格条目 | 实现位置 | 测试 | 状态 |
|---|---|---|---|
| 触发：配置保存、知识/白板文件写、需求创建/关闭、验收裁决、引导完成、每日快照（D4 §3.1） | `internal/app/app.go:gitTrigger` 调用点：config/onboarding/requirement-create/update/kb-write/kb-delete/memory-capture/board-write×7/acceptance（`grep gitTrigger` 可核） | `autogit_test.go` ×3；E8 | 🟡 缺每日快照（H8）；需求关闭经 acceptance 覆盖 |
| 防抖 5–10s、同分钟合并、失败不阻塞、无 remote、message `auto: <trigger> <summary>`、作者平台（D4 §3.1/§3.3） | `internal/infra/autogit/autogit.go:Trigger/commit` | `autogit_test.go:TestAutoGitDebounceCoalescesTriggers` | ✅ |
| ignore：`*.db*`、logs/、workspaces/、agents/、tmp/、cache/（D4 §3.2） | `autogit.go:ignoreFile` | `TestAutoGitCommitsFileDataAndIgnoresRuntimeFiles` | 🟡 规则齐但**未 ignore `hub.sock`/`*.sock`**（X5） |
| 仓库体积：定期 `git gc --auto`（D4 §3.3） | — | — | ❌ H8 |
| 持久化边界：DB 不进 git；知识/白板/配置进 git；workspaces/agents/logs 不进（D4 §4） | 同 ignore + 目录实现 | E8 | ✅ |

## 10. Gap Register 对齐（本 owner 负责部分）

| Gap# | 条目 | 本审计状态 | 本批处理 |
|---|---|---|---|
| N1 | worker_* 4 工具 + niuma 角色 | ❌ | task-13 实现 |
| N2 | niuma 配置继承顺序 | ❌ | task-13 实现（hub 侧合并/生效；runtime 注入见 N3） |
| N3 | prompts/skills 配置与注入 | ❌ | task-13 实现配置/继承/信封注入；runtime 原生注入需 task-14（spec-clarify Q1） |
| N4 | 团队房间/投递/可见性 | 🟡/❌ | task-13 实现团队房间 + 投递 + agents API 可见性 |
| N5 | 验收通过停团队真实生效 | ❌（无对象） | task-13 实现（配合 N1） |
| N6 | room_enter | ❌ | task-13（B3） |
| N7 | task_assign/status/note | ❌（能力在 task_update） | task-13（B3） |
| N8 | project_* 超出 D3 | 🟡 | §13 Q4 待 lead/boss |
| X1 | requirement_update 绕过验收 | 🟡 | task-13 修（关闭仅经验收） |
| X3 | SSE clientMsgId 前缀 | 🟡 | task-13 修（发布原始 clientRequestId） |
| X4 | pageId 非法 INTERNAL | 🟡 | task-13 修（BAD_ARG） |
| X5 | autogit hub.sock | 🟡 | task-13 修（ignore 增加 socket） |
| H2/H3/H4/H5/H6/H9/H10/H11 | MCP timeout/QPS/session、delivery 持久化、SSE resync、DB .bak、Origin、hub.log | ❌/🟡 | B4 排期（非 task-13，除非 lead 指派） |
| H8 | git 每日快照/gc | ❌ | B4/B6 排期 |
| X7/X8 | FTS 新鲜度、白板格式 | 🟡 | B6 排期 |

## 11. 已确认缺失/偏差清单（本切片新增，供 gap register 合并）

1. **团队能力缺失**：无 niuma 创建路径 → `stopNiuma` 实为空操作；D3 §2.1 团队 4 工具、D1 §3.2 niuma 继承/prompts/skills 全部 ❌。
2. **D3 工具面 48/51**：缺 8、多 5（§4）；`task_notes` 表无工具写入（D4 schema 悬空）。
3. **MCP 规约未落实**：30s 超时、10 QPS、session 校验、协议版本拒绝均 ❌（D3 §1.2/§1.4/§1.6）。
4. **审计覆盖不全**：只 21 个写操作写 audit_log；读工具与多数容器/知识读操作无审计（D3 §1.6/§7）。
5. **可靠性**：无 data-dir 锁、delivery 仅内存队列无重试/无 batchLimit/固定 followup、窗口不可配、SSE 无 resync、tmp/log 无清理、DB 无 .bak、无每日 git 快照/gc、Origin 未校验、hub.log 未落地（H1/H5/H6/H7/H8/H9/H10/H11）。
6. **一致性 bug**：requirement_update 可绕过验收（X1）；acceptance rejected 关房/手动关验收房不同步（X2）；SSE clientMsgId 前缀（X3）；pageId 500（X4）；hub.sock 未 ignore（X5）；未用表（X6）；FTS 新鲜度（X7）；白板自定义格式/move 非原子/需求不自动建白板（X8）。
7. **D3 §5 配置**：仅 5 组键接线，其余硬编码（delivery.windowMs/batchLimit、tool.maxInline*、room.sayBatchLimit/maxTextBytes、todo.maxPendingPerLeader、container.*、image/exec timeout、tmp.*、turn.idleTimeoutMs、obs.otel.*）。
8. **D4 目录**：workspaces/、project.json、hub.log/turns 缺失；async 工具日志在 `logs/{images,execs}`（非设计 tmp 目录）。
9. **D1 §3 结构漂移**：workspace/system 无独立 domain 包（功能散在 app/infra，可工作）；EventBus 仅 SSE，非领域事件总线/outbox。
10. **§2.3 小偏差**：container_exec 大输出落 `logs/execs/<id>.log`（D3 说 tmp 目录）；idempotency 无 5min 窗口；`ASYNC_BUSY`/并发上限未接配置。

## 12. 本批（task-13）计划与验收

1. **B1 团队（主）**：worker_spawn/list/stop/config + niuma 角色/DB/domain/config（继承/prompts/skills/permissions）/token/团队房间/投递/leader guidance + 验收停止团队 + 单测（团队生命周期）。API/DB/工具 shape 先发 lead+frontend；runtime 注入按 §13 Q1 落地路径。
2. **B3 工具补齐**：room_enter（活跃房间指针 + whoami/room_read 受影响；subscriptions 表复用程度见 Q6）、task_assign/task_status/task_note（参数待 Q2 或按 D3 语义设计后由 lead 确认）。
3. **B6 小修**：requirement_update 关闭仅经验收（X1）、SSE clientMsgId（X3）、pageId BAD_ARG（X4）、autogit ignore socket（X5）。
4. 每批 `gofmt` + `go test ./...` 绿后再报告；E2E 团队场景由 lead 的 T2 覆盖（本批提供 MCP/HTTP 形状与 fake runtime 路径）。

## 13. spec-clarify 问题（需 lead/boss 拍板，禁止实现自猜）

| # | 问题 | 影响 |
|---|---|---|
| Q1 | prompts/skills 的存储布局与注入方式：D1 只说分层与继承顺序，D2 未定义 agent prompt 文件/字段；是 AgentSpec 新字段、固定 Env key、还是平台在投递信封注入？ | B1/N3（runtime 侧 task-14） |
| Q2 | `worker_spawn`/`worker_list`/`worker_stop`/`worker_config` 的参数与返回 schema（D3 只有名称与一句话）；spawn 是否同时启动进程、是否返回 raw token？stop 是 stopped 还是 archived？list 过滤字段？ | B1/N1 |
| Q3 | niuma 的房间形态与可见性：niuma 与 leader 的通信房间用 `kind=direct`（仅 leader+niuma，无 boss）还是 `kind=work`（D4 枚举存在）？boss 是否可在 UI 查看该房间消息？ | B1/N4 |
| Q4 | niuma 状态命名：stage1 用 idle/busy/stalled/stopped/error/archived，D4/D1 用 created/starting/idle/running/stalled/stopped/error/archived；以哪个为准（建议 D4）？ | B1/N1 |
| Q5 | `max_niuma` / `allowCreateNiuma` 落在哪里（leader agent_config JSON？config.toml？），默认 5/开，超限错误码？ | B1/N1/N2 |
| Q6 | `room_enter` 语义：D3 说“切换当前活跃房间/订阅”，但 subscriptions 状态机未实现（H5）；本批只做 active-room 指针（影响 whoami/room_read/room_say 默认房间）是否够？ | B3/N6 |
| Q7 | `task_assign`/`task_status`/`task_note` 参数（尤其 note 文本是否写 `task_notes` 表；assign 是否仅 leader 可指派 niuma；status 是否含 blocked 原因）？ | B3/N7 |
| Q8 | `project_*`（4 个）与 D3 51 工具不一致：回写 D3（推荐，UI/验收需要）还是移除？ | B3/N8 |
| Q9 | prompts/skills 文件布局（Q1 关联）：`agents/<id>/agent.json` 是否作为配置快照唯一载体，还是另有 profiles/prompts/*.md？ | B1/N2 |
| Q10 | 错误码口径：角色越权返回 `FORBIDDEN` 还是 `TOOL_FORBIDDEN`（D3 §4 两者都列，语义不同）；revoked token 是否必须 `TOKEN_REVOKED`？ | B6 |
| Q11 | 验收 rejected 的房间关闭语义：D3 只说 approved 关闭验收房（打回→需求返工）；实现当前 rejected 也关房，是否保留？手动 boss 关验收房是否允许（需同步 acceptances/todos）？ | B6/X2 |
| Q12 | 任务 owner：D1 “一个任务最多一个 owner”；`task_assign` 是否允许把 owner 置空（回收）；是否需要 owner 必须是该 leader 的 niuma？ | B3/N7 |
| Q13 | niuma 的验收后行为：D1 “验收通过→停 niuma；打回→继续；待办完成后恢复 agent 状态”——approved 后 niuma 是 stopped 等下次验收/任务再启动，还是 archived？打回后是否需自动重启（当前不动作）？ | B1/N5 |
| Q14 | 团队投递模式：niuma 任务消息用 followup（当前固定）是否够；是否需要 niuma idle 才投递的闸门（delivery→agents 状态闸门 H5 的一部分）？ | B1/N4 |

## 14. 备注

- 本切片只审计我负责的代码域；runtime 生命周期/session/孤儿清理、frontend、E2E 由对应 owner 的切片覆盖。
- 所有状态判断均对照当前工作区代码（`2b98148`）与现有测试；`spec-clarify` 项未实现前不宣布 ✅。

## 15. 整改记录：B1 niuma 团队 + B3 工具补齐 + B6 小修（2026-12-10，task-13）

> 本节为审计之后的实现记录（代码状态在此后 head）；测试证据：`go test ./...`（全包）与 `go vet ./...` 绿。

### 15.1 Lead rulings 落地对照

| Ruling | 实现 | 测试 |
|---|---|---|
| Q1 prompts/skills：FinalInstructions=platform+roleTemplate+prompt+skills+customSkills+role guidance+D2 §8.1 硬规则；内置 skill 内容 `internal/domain/agents/skills/*.md`（go:embed）；AgentSpec.SystemPrompt 注入（DSH AGENTS.md / Claude/Pi --append-system-prompt / Codex developerInstructions）；native skill discovery 延后 | `internal/domain/agents/config.go:FinalInstructions/PlatformPrompt/RoleTemplatePrompt/RoleGuidance/SkillContent`；`internal/app/agent_view.go:buildAgentSpec`（AgentSpec.{Role,LeaderID,RoleTemplate,ProjectID,MaxNiuma,SystemPrompt,Skills,Guidance}） | `internal/app/team_test.go:TestWorkerLifecycleConfigInheritanceAndSpawnSpec`（SystemPrompt 含个人说明与 skill 文本） |
| Q2 worker_* shapes（spawn 返回 token once；list 含 effective config/currentTask/room/status；stop→stopped；config 同字段合并；max_niuma 1..20 默认 5） | `internal/app/team.go`（toolWorkerSpawn/List/Stop/Config + CreateNiuma/ListWorkers/WorkerConfigPatch/WorkerStop） | `TestWorkerLifecycleConfigInheritanceAndSpawnSpec`、`TestWorkerPermissionsAndMaxNiuma`、`internal/hub/team_test.go:TestBossTeamEndpoints` |
| Q3 niuma 团队房 kind=work（leader+niuma，无 boss）；boss 不可读 work room；boss 状态/任务走 agents API | `CreateNiuma` 建房；`internal/app/admin.go:BossRooms/RoomVisibleToBoss/BossEventVisible`；`internal/hub/handlers.go:bossRoomAllowed`；`internal/hub/sse.go` 过滤 | `team_test.go`（团队房成员/可见性）、`hub/team_test.go:TestBossTeamEndpoints`（403/房间列表）、`TestSSEFiltersWorkRoomMessages` |
| Q4 状态命名 D4/D1；busy=UI 映射 running | 沿用 shared.Agent* 常量 | 既有 lifecycle 测试 |
| Q5 权限（allowCreateNiuma=false→TOOL_FORBIDDEN；超 max→CONFLICT+hint；max 1..20） | `internal/app/team.go:CreateNiuma`；`internal/domain/agents/config.go:Validate` | `TestWorkerPermissionsAndMaxNiuma` |
| Q6 room_enter = subscriptions active-room 指针；whoami 返回 activeRoomId/bossRoomId/rooms[]；room_read/room_say 默认活跃房；closed→ROOM_CLOSED；previous_room_id 记录 | `internal/app/room_enter.go:RoomEnter/toolRoomEnter`；`internal/app/tools.go:currentRoom` 优先 subscription；`toolWhoAmI` 扩展 | `TestTeamDeliveryAndRoomEnter`（room_enter/whoami/默认房间/投递） |
| Q7 task_assign（leader-only，own niuma/self，null 清空）/task_status（blocked 需 reason→写 task_notes）/task_note（写 task_notes，返回 noteId） | `internal/app/tools_work.go:toolTaskAssign/toolTaskStatus/toolTaskNote`；`internal/app/ports`+`infra/sqlite`：`ListTasksByOwner/InsertTaskNote` | `TestTaskAssignStatusNote` |
| Q8 project_* 保留（lead 回写 D3） | 保留 4 工具；工具总数 56（D3 51 + project_*4 + task_list） | 既有测试 |
| Q9 agent_configs 为唯一配置源；agent.json 只存 token | `internal/app/agent_view.go:agentFile/writeAgentFile`（{agentId,role,token}） | `TestWorkerLifecycleConfigInheritanceAndSpawnSpec`（agent.json 不含 roleTemplate） |
| Q10 错误码：TOOL_FORBIDDEN（角色/策略）/FORBIDDEN（业务权限）/TOKEN_REVOKED（撤销 token） | `internal/domain/shared/errors.go:ForbiddenTool`；角色拒绝点改用 TOOL_FORBIDDEN；`internal/hub/server.go:requireKind` 用 `LookupTokenAny` 区分撤销 | 既有权限测试更新 + `TestBossTeamEndpoints` |
| Q11 验收裁决：approved→accepted+closed_at/关房/todo done/停团队/知识；reject→requirement **open**（closed_at 空）/关房/todo done/可重提交；boss 手关验收房=equivalent reject(note "closed by boss") | `internal/app/rooms.go:decide`（rejected→RequirementOpen）、`CloseRoom` acceptance 分支 | `tools_test.go:TestAcceptanceSubmitFlowAndLeaderOnly`（rejected→open）、`TestAcceptanceFlowClosesRequirementAndRoom`、`TestAcceptanceApprovedStopsRealTeam` |
| 新增 boss requirement cancel/reopen | `internal/app/admin.go:BossCancelRequirement/BossReopenRequirement`；`internal/hub/server.go` 路由 POST /requirements/{id}/cancel|reopen | `hub/team_test.go:TestBossRequirementCancelReopenEndpoints` |
| agent 读面：role/leaderId/roomId/currentRoomId/effectiveConfig/inherited/lastTurn；SSE agent.status reason；work room 排除 | `internal/app/agent_view.go:decorateAgent/effectiveConfigJSON/inheritedFlags`；`internal/app/turns.go`；`internal/hub/handlers.go` | `TestBossTeamEndpoints`、`TestTurnReplyContractLastTurnAndReminder` |
| D2 §8.1 no_reply 提醒：turn-end 检查 visible/no_reply/否则提醒一次（system delivery，冷却窗），lastTurn status replied|no_reply|deliveredNoReply，SSE agent.status reason，手动重试=重发 boss 消息 | `internal/app/turns.go`（turnStarted/markTurnVisible/markTurnNoReply/turnFinished）；`internal/app/delivery.go:enqueueSystem`（system 投递 + SendWithRequestID 优先） | `TestTurnReplyContractLastTurnAndReminder` |
| B6 X1/X3/X4/X5 | X1 `requirement_update` 禁 accepted/closed → CONFLICT；X3 room_say 先 strip scope 再 publish（SSE clientMsgId 原始值）；X4 非法 pageId→BAD_ARG（validatePageID）；X5 autogit ignore `hub.sock`/`*.sock` | 各专项测试/回归 |

### 15.2 变更文件（task-13）

- domain：`internal/domain/shared/{types,errors}.go`、`internal/domain/agents/{agents.go,config.go,skills/*.md}`、`internal/domain/ports/ports.go`
- infra：`internal/infra/sqlite/{agents_rooms,work_acceptance}.go`、`internal/infra/autogit/autogit.go`（ignore sockets）
- app：`agents.go`、`agent_view.go`（新）、`team.go`（新）、`room_enter.go`（新）、`turns.go`（新）、`tools.go`、`tools_work.go`、`rooms.go`、`admin.go`、`delivery.go`、`runtime_events.go`
- hub：`server.go`、`handlers.go`、`sse.go`
- tests：`internal/app/team_test.go`（新）、`internal/app/tools_test.go`（权限/验收语义更新）、`internal/hub/team_test.go`（新）
- 无 DB 迁移：复用 agents/agent_configs/access_tokens/rooms/room_members/subscriptions/task_notes；`subscriptions` 由 room_enter 首次写入（此前未用）。

### 15.3 工具面现状（56）

D3 51 = 已实现 48 + 本轮补齐 8（worker_spawn/list/stop/config、room_enter、task_assign/task_status/task_note）− 5 extras？核对：现有 56 = 51 契约全集 + `project_create/list/read/update` + `task_list`（lead 批准保留并回写 D3）。
新增工具参数/返回：见 `internal/app/team.go`、`internal/app/room_enter.go`、`internal/app/tools_work.go` 的 schema 与 handler；MCP 大输出 >1KB 仍走 tmp 目录（worker_* 已压缩 payload 避免误触）。

### 15.4 仍未覆盖（后续批次）

- B4 可靠性：数据目录锁 H1、MCP 超时 H2/QPS H3/session H4、delivery 持久化/重试/batchLimit/窗口 H5、SSE resync H6、tmp/日志清理 H7、git snapshot/gc H8、DB `.bak` H9、Origin H10、hub.log H11。
- B5 可观测性：读 `docs/stage4/remediation/obs-shape.md` 落地（hub.log/turns/traces/metrics/lastTurn 已备）。
- B6 剩余：X2 手动关验收房已对齐（本轮）；X6 未用表处置、X7 FTS 新鲜度、X8 白板格式/自动建板。
- B2 workspace（task-17）：WorktreePath/Branch 字段未传（AgentSpec.WorktreePath 留空，runtime 用 Cwd）；mount/clone 真实语义。

## 16. 整改记录：B2 workspace + B4 首批硬化（2026-12-10）

### 16.1 B2 workspace（migration v3）

- DB：`internal/infra/sqlite/schema_v3.sql`（append-only：`projects.repo_url`、`projects.default_branch`，migration v3）。
- 仓储：`work_acceptance.go` projectColumns/scan/Create/Update 增加两列；`shared.Project` 增加 `repoUrl/defaultBranch`。
- 仓库/worktree：`internal/infra/workspace/workspace.go`（`EnsureRepo`：repo_url→clone（tmp+rename）/空→git init+初始 commit；`EnsureWorktree`：`wt/<agentId>` + 分支 `agent/<agentId>`；`RemoveWorktree`/`RemoveProjectWorktrees`；git 命令 120s 超时、GIT_TERMINAL_PROMPT=0）。
- 端口：`internal/domain/ports/ports.go:WorkspaceManager`。
- app：`internal/app/workspace.go`（`ensureProjectRepo`、`ensureAgentWorkspace`、`ensureAgentWorkspaceForStart`、`ensureTaskOwnerWorkspace`、`worktreeProjection`、binding 写入 agent_config JSON `workspace{projectId,path,branch}`）；`project_create` 支持 `repoUrl/defaultBranch/containerConfig` 并先建 repo；`project_update archived` 清理项目 worktree；`task_assign` 切换 owner worktree 到任务需求项目（下一次对话生效，文档 hint）；`StartAgent` spawn 前确保 worktree 并传 `AgentSpec.WorktreePath/Branch`（runtime-layer 已支持并要求路径存在）。
- 读面：`Agent`/`AgentDetail` 增加 `workspace{projectId,path,branch}` + detail 顶层 `workspace/worktree/branch`；`effectiveConfig.workspace` 同源。
- 容器：`container_create` 按 D3 语义 mount（`-v <repo>:/workspace`）/clone（创建后 `docker cp <repo>/. <id>:/workspace`）；端口分配：项目 `container_config.ports` 或 OS ephemeral，host 端口项目内唯一（冲突 409 CONFLICT），最终映射写 `containers.ports`（JSON 数组）；`DockerRunRequest` 增加 `Mounts/CloneFrom`；fake runner 记录 Run 请求供测试。
- 测试：`internal/infra/workspace/workspace_test.go`（git fixture：init/clone/worktree 幂等/移除/项目清理）；`internal/app/workspace_test.go`（clone+本地 init、leader/niuma worktree cwd+分支、detail workspace、task_assign 跨项目切换、archive 清理、mount/clone/端口冲突/ephemeral）；migration 测试随 v3 通过。

### 16.2 B4 首批硬化（已完成项）

- H1 `internal/platform/lock` + main 启动获取 `<data>/.lock`（双实例 actionable error）；测试 `lock_unix_test.go`。
- H2 MCP sync 30s 超时（`app.Deps.MCPToolTimeout` ← `mcp.tool_timeout_ms`；超时 retryable TOOL_FAILED）；测试 `hardening_test.go:TestMCPToolTimeout`。
- H3 per-agent 10 QPS（滑窗，`RATE_LIMITED` retryable；test env 提高上限）；测试 `TestMCPQPSLimit`。
- H4 MCP session：initialize 绑定 `Mcp-Session-Id`→agentId；tools/call 带 session 时校验（错误/不匹配 401；缺省兼容旧客户端）；测试 `hub/hardening_test.go:TestMCPHardeningSessions`。
- H6 SSE resync：Last-Event-ID 超出 ring（或新 server 上 id 更大）时先发送无 id 的 `system.notice{reason:"resync",...}`；测试 `TestSSEResyncOnStaleLastEventID`。
- H10 Origin：`originAllowed`（loopback/配置 host；无 Origin 允许；跨域 403）；测试 `TestOriginCheckRejectsCrossOrigin`。
- H11 hub.log：`internal/platform/obs`（RotatingWriter 20MB×5/7d/500MB、Handler 注入 component/agent_id/trace_id/span_id 并脱敏 token/secret/api_key/authorization/password/cookie；Setup 文件+stderr）；main 使用；`/meta.obs` 全路径（obs-shape §1）；测试 `obs_test.go` ×3 + `TestMetaObsBlock`。
- 仍未完成：H5 delivery 持久化/重试/batchLimit/window 接线；H9 DB `.bak`；H7 tmp/log 清理；H8 git 每日快照/gc；B5 turn 记录/traces/metrics（obs-shape §3–§5）。

## 17. 整改记录：H5 delivery 可靠性 + H9 DB `.bak` + H7 tmp/log 清理 + H8 git 快照/gc（2026-12-10）

- H5 delivery（D1 delivery/D3 §2.6，gap H5）：
  - 配置接线：`config.toml` 新增 `[delivery] window_ms=1000,batch_limit=20,retry_max=3,retry_backoff_ms=200`（`internal/platform/config`），main → `app.Deps.{DeliveryWindow,DeliveryBatchLimit,DeliveryRetryMax,DeliveryRetryBackoff}`。
  - batchLimit：`internal/app/delivery.go:deliverBatch` 对超限批次按 20 拆分多个信封（首块携带 notices/system，其余仅消息）；测试 `internal/app/delivery_test.go:TestDeliveryBatchLimitSplitsEnvelopes`。
  - 重试：`deliverChunk`→`sendWithRetry` 稳定 requestId（优先 `Manager.SendWithRequestID`，重试不产生重复回合），退避 `retry_backoff_ms*attempt`；每次失败 `UpdateDelivery(queued,last_error)` 累加 attempts，成功/最终失败 `FinalizeDelivery`（不重复累加）；最终失败发布 `delivery.failed`。测试 `TestDeliveryRetryFailsAfterAttempts`（attempts=2、status=failed、无成功 send）。
  - 持久化/重启恢复：`App.Start` → `recoverQueuedDeliveries`（`ports.ListDeliveriesByStatus("queued")` + `MessagesByIDs` 按原顺序重建批次 → 旧行标 failed("recovered … requeued") → dispatcher 立即重投，at-least-once）。测试 `TestDeliveryRecoveredAfterRestart`。
- H9 迁移前 DB `.bak`（D4 §2.3/§3.4）：`internal/infra/sqlite/db.go:openWithMigrations` 在 `current>0 && current<LatestVersion` 时 `PRAGMA wal_checkpoint(TRUNCATE)` 后复制 `hub.db`→`hub.db.bak`（0600，非 git；失败仅 Warn）；测试 `migrations_test.go:TestMigrationCreatesDatabaseSnapshot`（v2 fixture→Open→v3 且 .bak 存在）。
- H7 tmp/日志清理（D3 §2.2/D4 §5.4）：`internal/app/maintenance.go`（启动即跑 + 每小时）：`<data>/agents/*/work/.agent-groups/tmp` 按 `[tmp] retention_days`（默认 7）整目录删除 + 单 agent `max_per_agent_mb`（默认 200，最旧优先）；`<data>/logs/{images,execs}` 与 `<data>/obs` 过期 `.log/.jsonl` 清理；测试 `maintenance_test.go`（旧 tmp 清理/新 tmp 保留/旧日志清理/200MB→1MB 预算淘汰最旧）。
- H8 git 每日快照/gc（D4 §3.1/§3.3）：`internal/infra/autogit`：`DailySnapshot`（trigger=daily snapshot）、`GCAuto`（`git gc --auto`）、`StartScheduler(ctx,interval)`（24h，返回 wait；main 启动 + defer wait）；测试 `TestAutoGitDailySnapshotAndGC`（snapshot commit/ gc auto / 短间隔调度至少两次 daily commit；可停止避免 TempDir 竞态）。
- B1/B2 投影修（frontend 反馈）：leader detail 顶层 `inherited`（`inheritedLeaderFlags`）与 `effectiveConfig.customSkills`（`applyConfig` 合并 customSkills，去掉 EffectiveNiuma 重复拼接）；`Agent` 投影新增顶层 `roleTemplate/language`（niuma 列表/详情对称）；`AgentDetail.Inherited` 始终按非空输出。
- 仍缺（B5，需确认依赖路线）：obs-shape §3 traces（OTel SDK + `obs/traces.jsonl`，需 go.mod 依赖或自研 W3C trace JSONL exporter）、§4 turn 记录写盘（`logs/turns/<agentId>/<date>.jsonl` start/end + toolCalls 摘要）、§5 metrics 10s 快照（`obs/metrics.jsonl`）。/meta.obs 路径与 hub.log 已就绪。

## 18. 整改记录：B5 可观测性（obs-shape §1–§6，2026-12-10）

- 依赖（lead 批准 A，紧预算）：go.mod 仅新增 `go.opentelemetry.io/otel` / `otel/sdk`（+ transitive `otel/trace`、`otel/metric`、`go-logr/logr`、`go-logr/stdr`）；无 OTLP/网络 exporter；`go mod tidy` 通过。
- Traces（§3）：`internal/platform/obs/tracer.go`：`NewTracer(dataDir)` → `sdktrace.TracerProvider{AlwaysSample, SimpleSpanProcessor}` + 自定义 `jsonLineExporter`（每 span 一行 JSON：trace_id/span_id/parent_span_id/name/start/end/attributes/status，0600，`<data>/obs/traces.jsonl`，Shutdown flush）；W3C `propagation.TraceContext` Extract/Inject + `TraceparentFromContext`（runtime 帧传播）；`TraceIDFrom`。
- Span 落点：`http.request`（hub `traceHTTP` 中间件，method/path/status/duration；statusRecorder 兼容 SSE Flush）；`tool.call`（`App.CallTool`，agent.id/tool.name/status/error.code/duration_ms/argsSummary≤200）；`delivery.flush`（`deliverChunk`，agent/room/batchSize/outcome/duration）；`agent.turn`（delivery 成功→回合结束，agent/room/delivery/mode/outcome/duration）；`runtime.send`（runtime-layer `ManagerDeps.Tracer` 由 main 用 adapter 注入 + `TraceparentFromContext`）；`autogit.commit`（autogit `SetTracer` 注入，trigger/duration）。
- Turn records（§4）：`internal/platform/obs/records.go:TurnRecorder` → `<data>/logs/turns/<agentId>/<YYYY-MM-DD>.jsonl`（0600）；app：delivery 成功写 `phase:"start"`（deliveryId/agentId/roomId/mode/messages[{roomId,seq,kind}]/traceId），回合结束写 `phase:"end"`（turn{endedAt,outcome completed|no_reply,durationMs,roomId,deliveryIds,sessionId,runtime,runtimeVersion},toolCalls[{name,status,errorCode,durationMs,argsSummary}],deliveredNoReply）；不含消息正文；`Manager.RuntimeVersion` 可选接口。
- Metrics（§5）：`obs.NewMetricsWriter(<data>/obs/metrics.jsonl)`；`App.metricsLoop` 立即+每 10s+shutdown flush；字段 ts/agents{idle,running,stalled,error}/deliveryQueueDepth(dispatcher pendingCount)/errorsTotal{hub:0,app:tool+delivery errors,runtime:0}/runtimeRestarts{dsh,codex,claude,pi:0（runtime 待接）}/sseConnections（hub SSE 连接计数）；无 HTTP 端点。
- `/meta.obs`（§1）沿用：enabled/log_dir/logs{hub,adapter_tpl,dsh_tpl}/turns_dir/traces_file/metrics_file。
- 测试：`internal/platform/obs/tracer_test.go:TestTracerExportsJSONLAndPropagatesTraceparent`（JSONL 字段/0600/traceparent extract 一致）；`internal/app/obs_records_test.go:TestTurnRecordsAndMetricsSnapshot`（start/end 两行、messages ids 不含正文、toolCalls room_say、traceId、metrics 字段）；`TestObsSpanNamesAndTraceIDs`（tool.call/delivery.flush/agent.turn span 出现 + trace_id）；obs handler/rotation、lastTurn/reminder（B1）已有测试。
- 备注/偏差：runtime-layer 的 adapter 日志路径改造（`logs/adapter-*`/`dsh-*`）与 runtimeRestarts 计数属 runtime owner；当前 metrics 中 runtimeRestarts 恒 0（待 runtime 提供计数接口）；`agent.turn` span 依赖 runtime 回合事件（无 turn 事件的 fake 场景仅 delivery.flush/tool.call 被导出）。

## 19. 当前剩余队列（供 lead 后续任务）

- X6 未用表处置（threads/thread_followers/subscriptions（room_enter 已用）/task_notes（B3 已用）/outbox/meta）：建议按 lead 意见保留 reserved + 文档说明，不删除。
- X7 FTS 增量索引：`kb_write`/`kb_delete` 后自动更新对应 path 的 kb_fts 行（或标脏 + 下次 kb_index）；需实现 + 测试（当前仅手动 kb_index）。
- X8 白板：跨页 move 两文件非原子（建议 tmp/回滚）、需求创建自动建 main 页（D1 §3.4）；需 design 确认后实现 + 测试。
- N16 config 审计查询/回滚 API：`agent_config_audits` 已写入（version/ before/after），缺 boss 读 API（GET /agents/{id}/config/audits + rollback 到指定版本）；需实现 + 测试。
- 其他 owner：workspace runtime 联动（WorktreePath 已通）、runtime 真机矩阵/Pi 凭据、CI、文档 review 材料重出。

## 20. 整改记录：N16 / X7 / X8 / X6 / runtimeRestarts / obs 接线复核（2026-12-10）

- **N16 配置审计查询 + 回滚 API**：新 ports `ListAgentConfigAudits/GetAgentConfigAudit`（sqlite：`agent_config_audits` 按 created_at DESC,id DESC，limit 1..100 默认 20，before/after 输出 JSON 对象）；app `BossConfigAudits`（agent 存在校验）+ `BossConfigRollback(ctx, agentID, auditID, confirm bool)`：confirm=false→BAD_ARG，audit 不存在或跨 agent→NOT_FOUND，**回滚到该审计行的 `after` 快照**（Decode+Validate→事务内 PutAgentConfig(changedBy="boss", before/after)+runtime/model 同步），并写一条新的回滚审计行；返回 `AgentDetail`。Hub：`GET /api/v1/agents/{id}/config/audits?limit=`、`POST /api/v1/agents/{id}/config/rollback {auditId, confirm}`（boss token）。测试：`app/remediation_test.go:TestConfigAuditsAndRollback`（列表/confirm 语义/未知 audit/回滚配置内容/回滚写新审计行）＋`hub/team_test.go:TestConfigAuditAndRollbackEndpoints`（HTTP 200/400/404）。
- **X7 FTS 增量索引**：ports `KBIndexUpsert/KBIndexDelete`（sqlite：按 project_id+path 先 DELETE 再 INSERT `kb_fts`，delete 仅删路径行）；`kb_write` 成功后 `refreshKnowledgeIndex`（读文件→upsert，失败仅 Warn）；`kb_delete` 成功后 `KBIndexDelete`。无需 kb_index 全量重建即可搜索/删除即失效。测试：`TestKnowledgeIncrementalFTS`。
- **X8 白板**：① `requirement_create` 自动创建 `<data>/boards/<requirementId>/main.md`（Stage1 16 §9 "平台随需求创建 board"），失败仅 Warn，成功触发 autogit `board-write`；② `block_move` 跨页前做引用校验：目标块被其它页引用（`((page#block))`）→ 409 CONFLICT+hint（引用会失效）；③ 两文件更新加回滚：先写目标页，源页写失败时恢复目标页原内容（文件系统无事务的 best-effort 原子性），失败返回 INTERNAL。测试：`TestRequirementAutoBoardAndMoveReferenceValidation`（auto main 页、被引用块跨页 409、同页移动保留 block id）；既有 board 测试已适配 auto main 页（页数 +1）。
- **X6 未用表处置（lead ruling：保留 reserved + 文档说明，不删表）**：保留 `threads`（thread 功能 reserved）、`thread_followers`（reserved）、`outbox`（delivery 持久化由 `deliveries` 承担，outbox reserved）、`meta`（kv 预留）；**已使用**：`subscriptions`（room_enter active room/epoch，B3）、`task_notes`（task_status/task_note，B3）、`agent_config_audits`（N16 本体）。本轮不写迁移、不删表；建议 D4 as-built 增列 reserved 说明（lead 回写文档）。
- **runtimeRestarts 计数接线**：`runtime EventFatal` → app `runtimeFatal[agent.Runtime]++`（mutex），metrics `runtimeRestarts{dsh,codex,claude,pi}` 由计数派生（无事件为 0）；测试 `TestMetricsRuntimeRestartsFromFatalEvents`（dsh>=1）。说明：runtime-layer 无独立 restart 事件，采用 fatal 计数近似；如 runtime 后续暴露 RestartCount 可替换。turn records 的 session 取 agent.session_id、runtimeVersion 走可选 `Manager.RuntimeVersion(agentID)`（真实 manager 已实现，fake 为空）。
- **runtime adapter/dsh 日志路径复核**：runtime-layer 已实现（`internal/runtime/manager_internal.go:adapterLogPath`=`<data>/logs/adapter-<agentId>.log`、`dshLogPath`=`<data>/logs/dsh-<agentId>.log`；manager 创建 `<data>/logs`），与 obs-shape §1/`/meta.obs.logs` 模板一致，无可改项（owner runtime）。
- **fake-turn agent.turn span**：真实 fake runtime（runtime 包）会发 turn.started/finished，span 正常结束；app 包测试内的 `fakeRuntime` 不发回合事件，仅导出 delivery.flush/tool.call——按 lead 意见 document（不为测试 fake 改变回合语义）。
- **obs 接线复核**：main 已同时传 `app.Deps{Tracer, TurnRecords:true, Metrics:true}`（lead 修复）+ hub/manager tracer；`/meta.obs` 路径稳定（hub.log/turns/traces/metrics），E2E 14-obs 断言沿用。
- **测试稳定性**：默认测试 delivery window 20ms→80ms，`waitCaughtUp` helper 消除"Send 已记录但 cursor 未推进"竞态（gate/thread 测试）；全量 `go test ./...` 绿、`go vet`/gofmt 干净。

## 21. 整改记录：B7 真机 smoke（docker image_build 路径/诊断 + DSH model/provider 缺口，2026-12-10）

- **Docker image_build context 解析（hub-backend）**：`app/containers.go:toolImageBuild` 先加载 project + `ensureProjectRepo`，以 `<data>/workspaces/<projectId>/repo` 为根解析 `dockerfile`（默认 `Dockerfile`）与 `context`（默认 `.`）：相对路径→repo 内绝对路径；用户提供的绝对路径原样保留；解析后的绝对路径写入 image 记录并传给 `ports.DockerBuildRequest`（docker 进程 cwd=hub cwd 不再影响）。`resolveRepoPath` 单测覆盖 default/相对子目录/绝对路径。
- **Docker build 诊断**：`internal/infra/docker/docker.go:Build` 捕获 stdout+stderr，失败返回 `docker build failed (exit N): <err>\n<输出 tail 16KB>`；fake runner 同结构（含 "Step 1/2"/"Dockerfile not found" 样例）；app 失败时把完整 error 写入 `logs/images/<id>.log`（status/tag/error）并更新 image.failed/log_path。测试 `b7_smoke_test.go:TestImageBuildResolvesProjectRepoPathsAndLogsDiagnostics`（fake builds 请求断言绝对路径/默认值/绝对路径保留 + 失败日志含 docker 输出）。
- **DSH model/provider 必填（产品缺口）**：新增 agent config 字段 `provider`（`agents.Config/Effective`、`shared.CreateAgentInput.Provider`、`WorkerCreateInput.Provider`；PATCH config 支持；effective 继承 niuma←leader；effectiveConfig JSON 增 `provider`；AgentSpec.Provider + env `AG_AGENT_PROVIDER` 传给 runtime）。`App.StartAgent`：runtime=dsh 且 effective（或顶层 agent.Model 回退）model 为空 → `RUNTIME_CONFIG_REQUIRED`（"runtime dsh requires explicit model before start"，hint=PATCH config 设置 model/provider）；provider 为空同理。codex/claude/pi 空 model/provider 仍走 CLI 默认（允许）。新增错误码 `RUNTIME_CONFIG_REQUIRED`（retryable+hint）。测试 `TestDSHStartRequiresModelAndProvider`（缺 provider→错误码、PATCH provider 后 start 成功且 spec model/provider 正确、缺 model→错误、其它 runtime 空配置可启动）。DSH provider key 依赖 `*_API_KEY` env 已在 hint 说明；docs/guide/operator 由 lead 更新（建议原文：DSH runtime 需在 agent config 设 model+provider，provider 需对应 `*_API_KEY` 环境变量，否则 /start 返回 RUNTIME_CONFIG_REQUIRED）。
- **测试适配**：hub/app testenv 创建 dsh agent 默认带 `provider=test-provider`（model 缺省 `test-model-dsh`）；frontend/真实 E2E 创建 dsh leader 需传/ patch provider（fake runtime 场景不受影响，runtime=fake 不校验）。
- **Claude MCP allowedTools**：runtime-layer 修复项，不在本 scope（本轮全量测试其单测已绿）。
- 证据：`docs/stage4/remediation/real-smoke.md` §修复项 3/4 对应本记录；全量 `go test ./...` 18/18 绿。
