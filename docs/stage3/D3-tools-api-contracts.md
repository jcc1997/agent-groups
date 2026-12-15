# D3 工具面与接口契约

- 版本：v0.5（已通过 boss review，2026-12-08）
- 日期：2026-12-07
- 输入：D1/D2；ADR-0002/0008；Stage 1 产品定义（审批/知会是直聊里的消息卡）；MVP 工具面仅作能力对照
- 范围：共享 MCP HTTP endpoint、工具清单与 schema（sync/async）、房间消息卡、boss 侧 HTTP/SSE 契约、错误码、配置项、版本策略
- 不在本篇：SQLite DDL（D4）、OTel 指标明细（D5）

**v0.5 修订（boss 2026-12-07 review）**

1. **取消的是"通用 job 概念"**（jobId / `job_*` 工具 / jobs 表），但**工具仍分 sync / async**：async 工具是 `image_build`、`container_exec` 两个无界操作；它们返回**自己领域的句柄**（imageId / execId），状态与结果用 `image_list` / `container_logs` 查——没有通用轮询/取消族。
2. **取消 artifact 工具族**：大输出写到 agent cwd 下的 tmp 目录并返回路径，agent 用 **runtime 原生文件/bash 工具**自己读；平台不再提供 artifact_read/grep/list。
3. **审批 / 知会合并进 `room_say`**：回归 Stage 1 的「审批是直聊时间线里的消息卡」；没有 approvalId/status/list，没有两阶段句柄；boss 裁决是 `decision` 消息。
4. **`room_say` 一次可发多条消息**，并支持 `threadRootId`（`thread_say` 合并进来）。
5. **容器 / 镜像工具族保留**（v0.2 曾误删）：9 个工具，其中 2 个 async；`container_exec` 是"项目容器内的领域操作"，不是 agent 的通用 shell。
6. **repo 类工具全部移出 v1**（`repo_tree/log/read/search/diff/merge`）：仓库读写/查询/合并都交给 **agent 原生 git**；平台只在 infra 层管理 workspace/worktree 生命周期（clone/init/worktree create），不暴露成工具；boss 不看 diff，平台也不建 diff 视图。
7. **恢复 agent inbox**：`notice_list` / `notice_read` 保留——平台→agent 的**跨房间通知通道**（不占房间 seq/水位；delivery 把 pending 合并成一条推送；agent 用工具查详情/标已读）；`notice_to_boss` 仍按知会卡合并进 `room_say`。

## 1. 共享 MCP HTTP endpoint

### 1.1 形态

- 位置：hub 内置，`POST http://127.0.0.1:<port>/mcp`（streamable HTTP MCP）。
- 一个 endpoint 服务所有 agent；**每 agent 一个 bearer token** 做身份路由，不做多进程。
- 只监听本机；token 等价完整权限，服务器模式由用户负责反代/HTTPS。

### 1.2 请求/响应

请求头：

```
Authorization: Bearer <agent-token>
Content-Type: application/json
Accept: application/json
MCP-Protocol-Version: 2025-06-18   # 以 MCP 规范版本为准，落地时按客户端能力协商
```

- 每次 `initialize` 返回 `Mcp-Session-Id`，后续请求带该头；session 绑定 agentId；
- v1 工具调用**一律 JSON 响应**，不用 SSE 流式返回（见 §1.3）；
- 不提供 GET 服务端推送、不做 resource/prompt，只做 `tools`。

### 1.3 sync / async 工具，以及为什么不做流式

**工具只有两种执行模式**：

| 模式 | 判定 | 行为 |
|---|---|---|
| **sync** | 本地有界操作，预计 <30s | 工具调用内完成并返回结果 |
| **async** | 时延不可界定、依赖外部进程（当前只有 `image_build`、`container_exec`） | 参数校验后**立即入队返回领域句柄**（<1s），执行在 hub 后台，状态/结果用该领域自己的查询工具拿 |

**async 不做成通用 job 的原因**：image、container 本身就是领域对象，`image_list` / `container_list` / `container_logs` 天然就是状态与结果的查询入口；再抽一层 `jobId/job_status/job_result/job_cancel/job_list` 是重复建模，还多一张 jobs 表、一套跨重启恢复和一套轮询语义。

**async 完成后怎么拿结果（boss 已定，方案 A：各回各家）**：

- `image_build` → 用 `image_list` 看 `status`（building/ready/failed）；
- `container_exec` → 用 `container_logs {containerId, execId}` 拿输出与执行状态/退出码；
- 平台**不推送**完成消息，也不需要 agent 记住句柄：领域列表/日志本身就是恢复入口。

**为什么不用 SSE 流式**：

- 唯一需要 token 级实时输出的场景是"构建/执行日志逐行流"，v1 不需要（轮询日志即可）；
- 流式要兼容 4 种 runtime 的 MCP client，成本高、收益低；
- endpoint 契约不变，未来真需要时按 `Accept` 协商增量加。

sync 工具只能靠 30s 超时兜底（`mcp.toolTimeoutMs`）；`kb_index`（MVP 实测 10k 条 ≈372ms）、容器生命周期操作等都在秒级，超时给分页/缩小范围提示。

### 1.4 握手

```json
// initialize 请求
{"jsonrpc":"2.0","id":1,"method":"initialize","params":
 {"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"codex","version":"0.134.0"}}}

// initialize 响应
{"jsonrpc":"2.0","id":1,"result":
 {"protocolVersion":"2025-06-18",
  "capabilities":{"tools":{"listChanged":false}},
  "serverInfo":{"name":"agent-groups","version":"0.3.0","apiVersion":"1"}}}
```

- token 无效/过期 → HTTP 401 + JSON-RPC error `UNAUTHORIZED`；
- 协议版本不兼容 → `PROTOCOL_MISMATCH`，tool 调用拒绝。

### 1.5 tools/list / tools/call

- `tools/list` 返回 v1 工具（见第 2 节），schema 为 JSON Schema；
- `tools/call` 参数 `{name, arguments}`；返回：
  - 成功：`{"content":[{"type":"text","text":"<JSON>"}],"structuredContent":<JSON>}`；
  - 失败：`{"content":[...],"isError":true}` 或在 tool 结果里返回 `{ok:false,error:{code,message,hint,retryable}}`；
  - v1 统一：tool 结果文本内容为 JSON，内含 `ok` 与 `data|error`；`isError` 只在协议级失败时用。
- 幂等：写操作工具参数带 `clientRequestId`；hub 按 `(agentId, tool, clientRequestId)` 去重（窗口 5 分钟），重复调用返回同一结果。

### 1.6 并发 / 超时 / 限流

- 一个 agent 同一时刻只有一个 active turn；工具调用可并发，但写操作按房间/资源串行化；
- sync 工具执行超时默认 30s（`mcp.toolTimeoutMs`）；超时返回 `TOOL_FAILED`（retryable）；
- async 工具**入队即返回**，执行超时由领域配置控制（`image.buildTimeoutMs` / `container.execTimeoutMs`），结果体现在领域状态里；
- 每 agent 工具调用限流（默认 10 QPS）；async 并发上限：`container.buildConcurrency=1`、`container.execConcurrency=2`，超限返回 `ASYNC_BUSY`；
- 所有工具调用写审计（actor、tool、参数摘要、结果状态、trace_id）。

### 1.7 trace

- 请求头带 `traceparent`（W3C）；hub 为工具调用建子 span，关联到当前 turn 的 root span；
- async 工具：入队 span 结束，后台执行建独立 span（link 到入队 span），完成后落领域状态；
- 内嵌 trace_id 到审计与运行记录。

## 2. 工具面（v1 设计全集，Stage 4 分批实现）

> 原则：**工具是 agent 对 boss 可见输出的唯一通道**（`room_say`）；**文件读写与命令执行由 runtime 自带工具完成，平台不提供**；平台工具只覆盖两类东西：① **协作状态**（房间、需求/任务、待办、验收、团队），② **平台管理的数据/资源**（知识库、白板、项目容器与镜像——有校验、索引、序列化/生命周期约束）。
> 执行模式：**sync** 为主；**async** 仅 `image_build`、`container_exec`（领域句柄，无 job 概念）。

### 2.1 工具清单（v1 共 51 个）

| 分组 | 工具 | 模式 | 说明 |
|---|---|---|---|
| 身份/房间 | `whoami` | sync | 身份、角色、当前房间、`bossRoomId`（leader 用于发直聊卡片） |
| | `room_read` | sync | 读房间/线程消息（含卡片 data） |
| | `room_say` | sync | 发言；**支持一次多条消息**、`threadRootId`、卡片 kind（见 §2.5） |
| | `room_enter` | sync | 切换当前活跃房间/订阅 |
| | `no_reply` | sync | 本回合无需回复的显式声明（D2 §8.1） |
| 通知（agent inbox） | `notice_list` | sync | 列本 agent 的通知（pending/delivered，可按 kind/limit） |
| | `notice_read` | sync | 读一条通知详情并标已读（只能读自己的） |
| 会议/验收 | `meeting_request` / `meeting_close` | sync | 发起/结束会议房间 |
| | `acceptance_submit` | sync | 提交验收：建验收房间 + 首条验收卡 + 待办 |
| 团队（leader 专用） | `worker_spawn` / `worker_list` / `worker_stop` / `worker_config` | sync | 创建/列出/停止/配置 niuma |
| 项目/需求/任务 | `requirement_read` / `requirement_create` / `requirement_update` | sync | 需求 |
| | `task_read` / `task_create` / `task_update` / `task_assign` / `task_status` / `task_note` | sync | 任务（含备注） |
| 知识库/记忆 | `kb_search` / `kb_read` / `kb_context` | sync | 检索/读取/上下文装配 |
| | `kb_write` / `kb_delete` | sync | 写/删知识库文件（leader 专用） |
| | `kb_index` | sync | 重建知识库 FTS5 索引（本地有界） |
| | `memory_capture` | sync | 写记忆条目 |
| | `boss_memory_read` / `boss_memory_add` / `boss_memory_update` | sync | boss 意图记忆（add/update 仅 leader） |
| 白板 | `board_read` / `block_read` / `block_insert` / `block_patch` / `block_move` / `block_delete` | sync | 需求白板（序列化写入口） |
| | `page_create` / `page_update` / `page_delete` | sync | 白板页管理 |
| 容器/镜像 | `image_build` | **async** | 构建镜像；立即返回 imageId，用 `image_list` 查状态 |
| | `image_list` | sync | 镜像列表 + 状态（building/ready/failed） |
| | `container_create` | sync | 基于已有镜像创建容器（mount/clone） |
| | `container_exec` | **async** | 在项目容器内执行命令；立即返回 execId，用 `container_logs` 查输出/状态 |
| | `container_start` / `container_stop` / `container_remove` / `container_list` | sync | 容器生命周期与列表 |
| | `container_logs` | sync | 容器日志；带 execId 时返回该次 exec 的输出 + 状态 + exitCode |

### 2.1.1 平台不提供的工具（原则）

- 平台**不提供** bash/shell、通用文件读写、grep/find、网络、进程执行类工具；
- 工作区代码的读写、跑命令、跑测试、构建、读取 tmp 目录：**全部用 runtime 自带工具**（DSH harness 的 bash/文件工具、Codex shell、Claude Bash/Read/Write、Pi 自带工具）；
- 理由：
  1. 4 种 runtime 都已有成熟工具，平台再实现一套是退化，还要为 4 种 runtime 各调一遍；
  2. 各 runtime 的权限模型不同（sandbox、允许目录、原生审批），平台封装会绕过或吃掉这些安全边界；
  3. 平台工具面越薄，适配成本越低；
- 平台只定义**边界**：每个 agent 的 runtime cwd = 它的工作区/worktree；agent 的文件/命令工具在这个边界内工作（runtime 权限模式见 D2 §4）；
- **例外说明**：`container_exec` 不是 agent 的通用 shell，而是"在项目容器里执行一条命令"的领域操作（受容器权限/审计约束，async，结果走 `container_logs`）；容器是 Stage 1 的产品能力（`17-agent-configuration.md` 的"容器操作"）。
- 推论：**repo 类工具全部移出 v1**（tree/log/read/search/diff/merge），仓库读写/查询/合并都交给 agent 原生 git；平台只在 infra 层管理 workspace/worktree 生命周期（clone/init/worktree create），不暴露成 agent 工具。

### 2.1.2 与 MVP 工具面对照

MVP agent 工具 48 个（`mvp/hub/tools.ts` 50 个 case − `echo` − `approval_decide`）。v1 处理：

| 处理 | 工具 | 说明 |
|---|---|---|
| 合并进 `room_say` | `thread_say`、`notice_to_boss`、`approval_request` | thread → `threadRootId` 字段；知会/审批 → 卡片 kind；`notice_to_boss` 在 MVP 里本来就是直聊【知会】消息 |
| 保留（agent inbox） | `notice_list` / `notice_read` | 平台→agent 跨房间通知通道：不占房间 seq/水位；delivery 合并推送；agent 查详情/标已读 |
| 移出 v1（原生 git 覆盖） | `repo_tree` / `repo_log` / `repo_read` / `repo_search` / `repo_diff` / `repo_merge` | 仓库读写/查询/合并全交 agent 原生 git；boss 不看 diff，平台不建 diff 视图 |
| 改造为 async | `image_build`、`container_exec` | MVP 里是同步阻塞（docker 超时 120s）；v1 改为入队立即返回领域句柄 |
| MVP 原样保留 | 37 个 | 房间/需求/任务/知识/容器生命周期/团队/会议/验收等 |
| v1 新增 | `no_reply`、`kb_write`、`kb_delete` | 3 个 |
| v1 新增（Stage 1 能力，MVP 未实现） | 白板 9 个工具 | 需求白板是 Stage 1 产品能力，MVP 未实现工具 |
| 不进工具面 | `echo`、`approval_decide` | echo 是调试工具；裁决是 boss HTTP 消息，不是 agent 工具 |

核对：MVP 48 = 37（原样保留）+ 2（改 async）+ 3（合并）+ 6（repo 全部移出）；v1 51 = 37 + 2 + 3（no_reply/kb_write/kb_delete）+ 9（白板）。

### 2.2 大输出：tmp 目录（替代 artifact）

**统一规则**：MCP 工具**内联上限 = 1KB 或 100 行，先到者为准**（`tool.maxInlineBytes=1024`、`tool.maxInlineLines=100`）；超过任一阈值的结果，由 `ToolExecutor` 整段写入 **agent cwd 下的 tmp 目录**，响应只返回路径 + 元数据 + 提示。

**目录位置**：

```
<agent-cwd>/.agent-groups/tmp/<tool>-<yyyyMMdd-HHmmss>-<rand>/
└─ output.txt        # 完整结果（JSON 或文本）
```

- **为什么放在 agent cwd 下**：4 种 runtime 的文件/bash 工具都以 cwd 为访问边界（Claude/Codex 的权限模型尤其如此），系统 `/tmp` 不保证可达；放在 cwd 下，agent 用自己的原生工具直接 `head`/`sed`/`grep` 读，**不需要平台再提供读取工具**；
- **git 干净**：hub 在 workspace 的 `.git/info/exclude` 写入 `.agent-groups/`（本地排除，不改用户 `.gitignore`、不产生提交）；
- **生命周期**：hub 后台按 mtime 清理（默认 7 天 / 单 agent 200MB）；不建 artifacts 表，**目录路径就是句柄**；目录 0700、文件 0600；
- **按工具预分页**（先让响应变小，再考虑 tmp 目录）：`room_read`/`kb_read` 必须分页、`kb_search` 只回命中文件/条目、`board_read` 按页/块读、`container_logs` 默认 tail N 行；
- **禁止**：不把二进制/图片字节塞进 tool result（返回元数据 + 文件路径）；不内联大段日志/文件；
- **async 工具的输出**：`container_exec` 的输出经 `container_logs` 读取，大输出同样落 tmp 目录。

响应示例：

```json
{"ok":true,
 "data":{"truncated":true,
         "path":"<cwd>/.agent-groups/tmp/room_read-20261207-120000-a1b2/",
         "file":"output.txt","bytes":1834202,"lines":21377},
 "meta":{"hint":"用你自己的文件/bash 工具按窗口读（head/sed/grep），不要整文件 cat"}}
```

**代价**：多一次"读文件"动作，但用的是 runtime 原生工具（没有 MCP 往返），成本低于 v0.1 的 `artifact_*` 工具族。

### 2.3 async 工具契约（image_build / container_exec）

> D8 后执行位置改为 agent 所在 Node：镜像/容器在 Node Docker，Hub 只存记录；输入 `context` 改为相对 Node workspace。详见 §13。

**通用规则**：

- 参数校验通过后**立即入队并返回领域句柄**（<1s），不阻塞 runtime 工具调用；
- 幂等：同一 `(agentId, clientRequestId)` 重放返回同一句柄；
- 状态/结果只从领域查询工具读（`image_list` / `container_list` / `container_logs`），**没有** `job_status/job_result/job_cancel/job_list`；
- 并发超限 → `ASYNC_BUSY`（提示稍后重试）；
- 审计与 sync 工具一致（发起、完成/失败都记）。

**image_build（async）**

```jsonc
// 入队
{"projectId":"proj_x","tag":"app:dev","dockerfile":"Dockerfile","context":".","ref":"main","clientRequestId":"uuid"}
→ {"ok":true,"data":{"imageId":"img_x","status":"building",
     "hint":"用 image_list {projectId} 查状态；building→ready|failed"}}

// 查询（sync）
{"projectId":"proj_x"} → image_list
→ {"ok":true,"data":{"images":[
     {"imageId":"img_x","tag":"app:dev","status":"ready","createdAt":"...","builtAt":"..."},
     {"imageId":"img_y","tag":"old:dev","status":"failed","error":"..."}]}}
```

- 同一 tag 正在 building 时重复发起 → 返回已有 imageId（不重复构建）；
- 失败原因写 `images.error`；构建日志大 → 物化为 tmp 目录并在 image 记录里留 `logPath`；
- 取消：v1 不做 `job_cancel`；构建失败/完成自然结束；需要中止时由 boss/agent 决定（v1 无平台侧强杀，列为风险）。

**container_exec（async）**

```jsonc
// 入队
{"containerId":"ct_x","command":"npm test","timeoutMs":600000,"clientRequestId":"uuid"}
→ {"ok":true,"data":{"execId":"ex_x","status":"running",
     "hint":"用 container_logs {containerId, execId} 查输出与状态"}}

// 查询（sync）
{"containerId":"ct_x","execId":"ex_x","tail":200} → container_logs
→ {"ok":true,"data":{"execId":"ex_x","status":"succeeded","exitCode":0,
     "lines":[...],"truncated":false}}
→ 失败/超时：{"execId":"ex_x","status":"failed","exitCode":1|, "lines":[...]}
```

- `container_logs` 不带 `execId` 时返回容器日志（tail/offset）；
- exec 超时（`container.execTimeoutMs`，默认 10 分钟）→ `status:"failed"`，error `EXEC_TIMEOUT`，不阻塞后续 exec；
- 取消：用 `container_stop` / `container_remove`（容器停止会中断 exec）；没有 `job_cancel`；
- hub 重启：running 的 exec 标 `unknown`（docker 里的进程可能已结束、输出不可追），提示重新执行；image_build 子进程随 hub 死掉 → 标 `failed`。Stage 4 验证孤儿 docker 进程/容器清理。

### 2.4 schema 示例（v1 关键工具）

```jsonc
// whoami
{} → {"ok":true,"data":{"agentId":"ag_x","role":"leader","roomId":"room_x",
     "bossRoomId":"room_boss_1","displayName":"周"}}

// room_read（卡片消息带 kind + data）
{"roomId":"room_x","threadRootId":"msg_x?","afterSeq":0,"limit":10}
→ {"ok":true,"data":{"messages":[
     {"id":"msg_1","seq":1,"author":"boss","kind":"text","text":"...","ts":"..."},
     {"id":"msg_9","seq":9,"author":"ag_x","kind":"approval_request",
      "text":"想改工作区外的部署配置","data":{"action":"修改工作区外文件","summary":"...","risk":"...","options":["允许","拒绝"]}}],
    "latestSeq":12}}

// room_say（一次多条；卡片 kind 见 §2.5）
{"roomId":"room_x","threadRootId":"msg_1?",
 "messages":[
   {"kind":"text","text":"我先说结论：分支已就绪"},
   {"kind":"approval_request","text":"想改工作区外的部署配置",
    "data":{"action":"修改工作区外文件","summary":"修改部署配置","risk":"影响线上","options":["允许","拒绝"]}}],
 "clientRequestId":"uuid"}
→ {"ok":true,"data":{"messages":[
     {"id":"msg_10","seq":10,"kind":"text"},
     {"id":"msg_11","seq":11,"kind":"approval_request"}]}}

// no_reply
{"reason":"只是知悉，无需回复"}
→ {"ok":true,"data":{"turnId":"turn_x","marked":"no_reply"}}

// image_build（async）
{"projectId":"proj_x","tag":"app:dev","dockerfile":"Dockerfile","context":".","clientRequestId":"uuid"}
→ {"ok":true,"data":{"imageId":"img_x","status":"building"}}

// container_exec（async）
{"containerId":"ct_x","command":"npm test","clientRequestId":"uuid"}
→ {"ok":true,"data":{"execId":"ex_x","status":"running"}}

// kb_write（leader 专用；写文件后触发自动 git）
{"path":"knowledge/decisions/auth-refresh.md","content":"# ...\n","mode":"overwrite"}
→ {"ok":true,"data":{"path":"knowledge/decisions/auth-refresh.md","bytes":1234}}

// acceptance_submit（创建验收房间 + 首条验收卡 + 待办；branch/commit 作为记录证据）
{"requirementId":"req_x","branch":"feature/login","summary":"做了什么…","howVerified":"怎么验证…",
 "evidence":["commit:abc123","cmd:go test ./..."],"knownLimits":"…"}
→ {"ok":true,"data":{"acceptanceId":"msg_acc_1","roomId":"room_acc_1","messageId":"msg_acc_1"}}
```

约束：

- `room_say` 校验：agent 是房间成员；房间未关闭；游标已追平（闸门）后允许发言；
- `room_say` 的正文即 boss 可见内容，平台不再对 assistant text 做任何转换（D2 §8.2）；
- `no_reply` 只对当前 active turn 生效；同一回合已有可见 outbound 时视为冗余忽略；
- 失败返回 `{ok:false,error:{code,message,hint,retryable}}`。

### 2.5 房间消息与卡片（审批 / 知会 / 验收）

**消息 kind**：

| kind | 谁产生 | 语义 | 产生待办 |
|---|---|---|---|
| `text` | agent / boss | 普通聊天消息 | 否 |
| `notice` | agent（leader，直聊房间） | 知会卡：无需决策但要 boss 知道（Stage 1：只在直聊出现） | 否 |
| `approval_request` | agent（leader，直聊房间） | 审批卡：越界/风险/成本，等 boss 裁决 | 是 |
| `acceptance` | 平台（`acceptance_submit`） | 验收卡：验收房间首条消息 | 是 |
| `decision` | **仅 boss**（HTTP API） | 裁决：对 approval_request / acceptance 卡片的结论 | 关闭待办 |

**`room_say` 批量语义**：

- `messages[]` 按顺序在**同一事务**内落库，seq 连续；单批上限 10 条（`room.sayBatchLimit`）；
- 一个 `clientRequestId` 覆盖整批；重放返回同一批结果；
- 允许同批混合 `text` + 卡片（先说明、再请求）；
- 一次发多条的目的：减少工具往返、保证几条消息的原子性与顺序。

**审批流（聊天语义，不是状态机）**：

1. leader 调 `room_say`，目标为 `bossRoomId`（直聊），kind=`approval_request`；工具**立即返回**（不阻塞、无 approvalId）；
2. 平台落卡片消息 + 创建该 leader 的审批待办；agent 本回合可以继续别的工作，也可以自然结束回合（推荐结束，等裁决）；
3. boss 在直聊卡片上点同意/拒绝（可附理由）；boss 前端通过 HTTP 发一条 `kind="decision"` 消息（`data:{refMessageId, decision:"approved"|"rejected", note?}`）；
4. 平台校验：卡片存在且未裁决、boss 是房间成员 → 落 decision 消息、关闭待办、按普通消息投递给室内 agent（leader 新回合 / steer）；
5. leader 下一回合从投递上下文/`room_read` 看到 decision 消息，继续或放弃。**没有 approvalId、没有 approval_status/list、没有轮询、没有丢失句柄问题**。

**为什么不做 fail-closed / 平台强约束**：

- 平台不代执行命令；真正危险的操作（删文件、改工作区外、执行命令）发生在 agent 的 runtime 里，平台拦不住也不能拦；
- 审批是**协作约定**（Stage 1 的"审批待办"），安全边界是工作区权限 + runtime 沙箱 + 提示词，不是平台伪造的强制校验；
- 因此不做 approvalId 强校验，避免造一套平台无法真正执行的安全假象。

**超时**：不做平台超时/自动通过（Stage 1：boss 长时间不裁决不自动通过，卡片保持待办）；`data` 里可带 `expiresAt` 供 UI 展示，仅提示、不改变状态。

**待办规则**（Stage 1 `09-agent-behavior.md` §3）：

- 每个 leader 同时**最多一条待办**；`approval_request` / `acceptance_submit` / `meeting_request` 产生待办；
- 已有 pending 待办时再产生 → `TODO_EXISTS`（提示等当前待办处理完）；
- 同一条待办完成后才能提下一条；待办必须带一句话说明，不能空标题；
- `notice` 不产生待办（知会只在直聊出现）。

**裁决消息只能由 boss 发**：agent 通过 `room_say` 传 `kind="decision"` → `FORBIDDEN`；`acceptance` kind 也不能由 `room_say` 产生。

### 2.6 投递信封（没有异步句柄）

每次向 agent 投递消息时，平台在 system/context 中附带：

```
room: room_x (direct)          # 当前活跃房间
latest_seq: 42
unread: 3 条（按队列）
pending_notices: 2 条（inbox，平台会合并成一条推送；详情用 notice_list/notice_read）
pending_todo: {"kind":"approval","cardMessageId":"msg_9","since":"..."} | null
note: 回复必须用 room_say；知会/审批卡也用 room_say；无需回复调用 no_reply；
      async 操作（image_build/container_exec）用 image_list / container_logs 自己查
```

目的：agent 上下文丢失/会话恢复后仍知道自己在哪、有没有待办/未读通知；不需要记任何异步句柄（领域列表可查）。

### 2.7 权限与角色

- 工具按 agent 配置的 allowlist 校验（Stage 1 agent 配置的工具/权限语义）；
- 默认：leader/niuma 均可 `room_read`/`room_say`/`room_enter`/`no_reply`/`notice_list`/`notice_read`；通知只能读**自己的**（`agent_id` 由 token 绑定）；
- 卡片 kind 限制：`notice`/`approval_request` 仅 **leader + 直聊房间**；`decision` 仅 boss HTTP；
- 容器操作沿用 Stage 1 的「容器操作」开关（默认开）；无权限 → `TOOL_FORBIDDEN`；
- 知识库写工具（`kb_write`/`kb_delete`）**仅 leader**；niuma 只读；
- 团队工具（worker_*）仅 leader；
- 写知识库会触发自动 git（ADR-0010）；索引更新走 `kb_index` 或后台增量；
- 越权 → `TOOL_FORBIDDEN`，不静默；
- 审计：每次调用记录 actor/tool/参数摘要/结果/trace_id，可查（运行记录）。

## 3. Boss 侧 HTTP API 契约

### 3.1 通用

- 前缀：`/api/v1`（版本化）；
- 鉴权：`Authorization: Bearer <token>`；首次 URL 可带 `?token=`，前端写入 sessionStorage 后立即 `history.replaceState` 去掉；
- 只监听 127.0.0.1；服务器模式由用户反代；
- 成功：`{"ok":true,"data":...}`；失败：`{"ok":false,"error":{"code","message","hint?","retryable?","details?"}}`；
- 写操作支持 `clientRequestId` 幂等（消息发送等）。

### 3.2 端点清单（v1 设计）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/health` | 存活探针（无鉴权，仅本机） |
| GET | `/api/v1/meta` | 版本、DB schema、数据目录、runtime 检测状态 |
| GET | `/api/v1/agents` | agent 列表（状态/角色/runtime） |
| POST | `/api/v1/agents` | 创建 agent（leader），返回 agentId |
| GET | `/api/v1/agents/{id}` | agent 详情（配置/状态/当前房间） |
| POST | `/api/v1/agents/{id}/start` | 启动 |
| POST | `/api/v1/agents/{id}/stop` | 停止 |
| PATCH | `/api/v1/agents/{id}/config` | 修改配置（下一次对话生效） |
| GET | `/api/v1/rooms` | 房间列表（可按 agentId 过滤） |
| GET | `/api/v1/rooms/{id}` | 房间详情（成员/状态/最新 seq） |
| GET | `/api/v1/rooms/{id}/messages?afterSeq=&limit=` | 消息分页（房间层或线程层用 threadRootId） |
| POST | `/api/v1/rooms/{id}/messages` | boss 发言：`{kind:"text"|"decision", text?, data?, threadRootId?, clientRequestId?}` |
| POST | `/api/v1/rooms/{id}/close` | 关闭会议/验收房间（boss 可结束） |
| GET | `/api/v1/events` | SSE 全局事件流（带 Last-Event-ID 恢复） |
| GET | `/api/v1/todos` | boss 待办列表（会议/审批/验收；投影自卡片消息） |
| GET | `/api/v1/settings` / PATCH | 设置读写 |
| POST | `/api/v1/token/rotate` | 刷新 token（旧 token 立即失效） |

说明：

- **裁决不单独开端点**：boss 的审批/验收裁决统一是 `POST /rooms/{id}/messages` 的 `kind="decision"` 消息（同一条通道、同一套审计与投递）；平台校验引用卡片与状态后才能落库；
- v1 只定义 Stage 3/4 需要用到的核心面；项目/需求/任务/知识库/白板/容器 API 在 Stage 4 按同一风格追加；
- 所有写操作校验 token + Origin/Host（防 DNS rebinding）。

### 3.3 SSE 事件契约

```
event: message
id: 1024
data: {"type":"message.created","ts":"...","data":{"roomId":"room_x","message":{...}}}
```

事件类型（v1）：`message.created`、`room.updated`、`room.closed`、`agent.status`、`todo.created`、`todo.updated`、`delivery.failed`、`system.notice`。

- 恢复：客户端带 `Last-Event-ID`（或 `?after=`），服务端补发；
- 心跳：每 15s `: ping`；
- 断线重连由前端负责（指数退避），断线期间用消息 API 补拉。

## 4. 错误码（统一）

| code | HTTP | 说明 |
|---|---|---|
| `BAD_ARG` | 400 | 参数缺失/非法（含卡片 data 校验失败） |
| `UNAUTHORIZED` | 401 | token 缺失/无效 |
| `TOKEN_REVOKED` | 401 | token 已刷新失效 |
| `FORBIDDEN` | 403 | 非成员/角色不允许（含 agent 发 decision） |
| `NOT_FOUND` | 404 | 资源不存在 |
| `CONFLICT` | 409 | 状态冲突（重复裁决等） |
| `ROOM_CLOSED` | 409 | 房间已关闭 |
| `NOT_CAUGHT_UP` | 409 | 未追平房间/线程，禁止发言 |
| `TODO_EXISTS` | 409 | 该 leader 已有 pending 待办 |
| `ASYNC_BUSY` | 429 | async 工具并发超限 |
| `RATE_LIMITED` | 429 | 工具/接口限流 |
| `TOOL_FAILED` | 200/500 | 工具执行失败（tool 结果内 error） |
| `TOOL_FORBIDDEN` | — | 工具不在 agent allowlist |
| `CONTAINER_UNAVAILABLE` | 503 | docker 不可用（未安装/未运行） |
| `RUNTIME_UNAVAILABLE` | 503 | runtime 不可用/未安装 |
| `RUNTIME_VERSION_UNSUPPORTED` | 503 | 版本不支持 |
| `PROTOCOL_MISMATCH` | 400 | MCP/adapter 协议不匹配 |
| `INTERNAL` | 500 | 未预期错误（不带堆栈/密钥） |

## 5. 配置项（v1 草案）

| 配置 | 默认 | 说明 |
|---|---|---|
| `server.host` | `127.0.0.1` | 监听地址 |
| `server.port` | 待定（如 4517） | 冲突时 `--port` |
| `data.dir` | `~/.agent-groups` | 数据目录 |
| `security.token` | 首次生成 | 哈希存储 |
| `runtime.*.bin` | PATH 检测 | DSH/Codex/Claude/Pi 路径 |
| `runtime.*.versionRange` | pin 范围 | 版本检测 |
| `mcp.endpoint` | `http://127.0.0.1:<port>/mcp` | 共享 MCP |
| `mcp.toolTimeoutMs` | 30000 | sync 工具超时 |
| `tool.maxInlineBytes` | 1024 | 单次工具内联上限（超出整段写 tmp 目录） |
| `tool.maxInlineLines` | 100 | 单次工具内联行数上限（与 bytes 先到者为准） |
| `room.sayBatchLimit` | 10 | `room_say` 单次最多消息条数 |
| `room.maxTextBytes` | 16384 | 单条消息正文上限 |
| `todo.maxPendingPerLeader` | 1 | 待办互斥（Stage 1 规则） |
| `container.buildConcurrency` | 1 | 每 agent 并发镜像构建上限 |
| `container.execConcurrency` | 2 | 每 agent 并发容器 exec 上限 |
| `image.buildTimeoutMs` | 1800000 | 镜像构建超时 |
| `container.execTimeoutMs` | 600000 | 容器 exec 超时 |
| `tmp.retentionDays` | 7 | tmp 输出目录保留期 |
| `tmp.maxPerAgentMB` | 200 | 单 agent tmp 空间上限 |
| `delivery.windowMs` | 1000 | 投递窗口（D1 delivery） |
| `delivery.batchLimit` | 20 | 单批上限 |
| `turn.idleTimeoutMs` | 1800000 | 回合空闲超时 |
| `obs.otel.export` | local-file | 本地 OTel 导出（无远程） |
| `obs.sampleRatio` | 1.0 | 采样率 |
| `autogit.enabled` | true | 自动 git（ADR-0010） |
| `autogit.debounceMs` | 5000 | 防抖 |

## 6. 版本策略

| 项 | 版本 | 规则 |
|---|---|---|
| HTTP API | `/api/v1` | URL 版本；破坏性变更新前缀 |
| MCP 协议 | 规范版本协商 | 不匹配拒绝 |
| 工具 schema | `apiVersion:1` | 工具增删/字段变更升版本 |
| adapter 协议 | `protocol:1` | 握手不匹配拒绝该 agent |

## 7. 审计与安全

- 所有工具调用/消息/裁决/写操作写审计（actor、tool/action、参数摘要、结果、trace_id、ts）；
- token 不进日志；参数中的敏感字段脱敏；
- MCP token 与 boss token 分离（agent token 只用于 MCP；boss token 只用于 API）；
- 限流与超时默认开启；异常不返回堆栈/内部路径。

## 8. 待评审 / 风险

1. **原生工具可达性**：tmp 目录放在 agent cwd 下，依赖 4 种 runtime 的原生文件/bash 工具能读到；Stage 4 必须在 4 种 runtime 下逐一验证（Claude 允许目录 / Codex sandbox / DSH 工具路径 / Pi 工具）。若某 runtime 未启用文件工具，属于 runtime 配置问题，文档给检查项，不退回平台工具。
2. **async 工具的重启语义**：hub 重启时 running 的 image_build 子进程随 hub 死掉（标 failed）；container_exec 的 docker 进程可能已结束但输出不可追（标 unknown，提示重跑）。Stage 4 验证孤儿 docker 进程/容器清理。
3. **async 工具无取消**：v1 只有领域句柄，没有 `job_cancel`；`container_exec` 靠 `container_stop` 中断，`image_build` 无平台侧取消。是否够用要看实测。
4. **async 轮询成本**：方案 A（各回各家）需要 agent 自己用 `image_list`/`container_logs` 轮询；提示词给策略（先做别的、过一会儿查），并给最小轮询间隔建议。
5. **审批社交化**：平台不强制 fail-closed；风险是 agent 在 pending 时继续危险操作。约束靠提示词 + 工作区权限 + runtime 沙箱；Stage 4 用弱模型验证 agent 是否遵守"先发卡再等裁决"。
6. **卡片类型可能被绕过**：agent 可能用 `text` 代替 `notice/approval_request`（不进待办）；平台无法识别意图，只能靠提示词 + 审计。接受此风险。
7. **待办互斥**：Stage 1 规定一 leader 一条待办；长等待时 agent 可能被卡住，`TODO_EXISTS` 的提示要给出可操作建议（等裁决/先做别的）。
8. **DSH 的 HTTP MCP 支持**：需 Stage 4 验证；不支持时加 DSH 专用 stdio→HTTP bridge。
9. **sync 工具 30s 超时**：`container_create/start` 等 docker 操作在慢机器可能超时（retryable）；`kb_index`（10k≈372ms）需在 Stage 4 压测。
10. **tmp 目录清理与 `.git/info/exclude` 副作用**：平台会改 workspace 的本地 exclude（不产生提交）；workspace 非 git 仓库时跳过并日志提示。
11. **`room_say` 批量原子性**：整批同事务；失败不留半批；seq 连续由领域服务保证。
12. **验收仍保留专用工具**：`acceptance_submit` 需要校验需求状态、建房间、生成首条卡，属于平台状态操作，不并入 `room_say`；裁决仍走 decision 消息。
13. **no_reply 与卡片**：同回合既有卡片又有 `no_reply` → 以可见消息为准（D2 §8.1）。
14. **git 操作在平台外**：平台建 workspace/worktree，但之后的 commit / branch / merge 都在 agent 原生 git 里，平台不跟踪、不审计；验收证据只来自 agent 提交的 branch/commit/命令输出。接受这一点。
15. **通知事件清单**：哪些事件进 inbox（`room.invited` / `room.mentioned` / `task.assigned` / `approval.request` / `approval.resolved` 等）、哪些直接发房间消息，需要在 Stage 4 前定清单；推送时机沿用 MVP 规则（会议中攒着，空闲/离开会议时合并推送）。

## 9. ADR / D1 / D2 映射

| 来源 | D3 落点 |
|---|---|
| ADR-0002（工具统一 MCP、审批不在 adapter 契约） | §1 共享 MCP、§2 工具面、§2.5 审批=消息卡（仍不经 adapter） |
| ADR-0008 token-only | §1.2 agent token、§3.1 boss token、§7 审计 |
| D1 §6.3 工具调用 | §1 MCP HTTP endpoint、§2 ToolExecutor |
| D1 §6.2 审批 | §2.5 卡片消息 + decision 消息 |
| D1 §3 delivery / Notice（inbox） | §2.1 notice_list/read、§2.6 投递信封 |
| D1 §3 workspace / 容器 | §2.1 容器/镜像工具、§2.3 async 契约 |
| D2 §8 no_reply / assistant text | §2.1 no_reply、§2.4 约束 |
| Stage 1 §4 审批是直聊消息卡 / §5 验收房间 | §2.5 消息 kind、§3.2 裁决走消息接口 |
| Stage 1 `17-agent-configuration.md` 容器操作权限 | §2.7 权限 |

## 10. 参考（外部方案）

- SWE-agent ACI（Agent-Computer Interface）：文件查看器每轮只展示窗口、搜索只列命中文件——本方案沿用"小内联 + 大输出落文件、按需读"的纪律。https://swe-agent.com/latest/background/aci/

## 11. As-built 增补（Stage 4 整改，2026-12-10）

> 本节记录实施与本文设计的差异（以代码为准，D2/D4/D5 同理）；来源：`docs/stage4/remediation/gap-register.md` + 代码 review。

### 11.1 工具面（最终 56 个）

原设计 51 个；整改后实现 56 个：
- **补齐设计缺项**：`worker_spawn/worker_list/worker_stop/worker_config`、`room_enter`、`task_assign/task_status/task_note`；
- **保留并回写设计**（原 D3 未列）：`project_create/project_read/project_update/project_list`、`task_list`；
- 其余 D3 工具不变；工具总数 56。

新增工具 schema（简要）：`worker_spawn{name,runtime?,model?,projectId,prompt,skills?,inherit?,config?}→{agent,token,roomId}`；`prompt` 必填；`roleTemplate` 已从 schema 删除；`worker_list{status?}→{leaderId,workers[]}`；`worker_stop{agentId}`；`worker_config{agentId,...}`；`room_enter{roomId}→{roomId,previousRoomId,state,epoch,room}`；`task_assign{taskId,ownerAgentId?}`；`task_status{taskId,status,reason?}`；`task_note{taskId,text}→{noteId,...}`。

### 11.2 MCP 协议与限制（§1.4–1.7）

- `initialize` 签发 `Mcp-Session-Id` 并绑定 agent；后续 `tools/call` 若带该头则校验（错/伪造/错配 agent → 401），不带则兼容 legacy 客户端；
- sync 工具 30s 超时（`[mcp] tool_timeout_ms`）；每 agent 10 QPS（滑动窗口）→ `RATE_LIMITED`（retryable）；
- traceparent：HTTP/MCP 入口提取；vendor CLI 无法带 header 时 `trace.degraded=true`（D5）。

### 11.3 Boss HTTP 增补（§3.2）

- `GET /agents?leaderId=&role=` 返回 `lastMessage`（房间最后一条可见消息）与 `unreadCount`（boss 未读游标之后）；`POST /agents` 接受 `role:"niuma"+leaderId`（默认 leader 路径不变；UI/tool `prompt` 必填，旧 HTTP caller 缺省时有安全默认；`roleTemplate` deprecated）；`GET /agents/{id}` 增加 `role/leaderId/roomId/currentRoomId/activeRoomId/lastTurn/effectiveConfig/inherited/workspace`；
- `GET|POST /leaders/{id}/workers`；`GET /api/v1/tasks?requirementId=&assigneeAgentId=`；
- `POST /requirements/{id}/cancel {reason?}`、`POST /requirements/{id}/reopen`（仅 accepted/closed，acceptance_round+1）；
- **work 房对 boss 不可见**：`GET /rooms` 不含 kind=work；work 房 detail/messages/close → 403；SSE 过滤 work 房事件；
- 错误码：角色/策略禁用工具 → `TOOL_FORBIDDEN`；业务权限 → `FORBIDDEN`；撤销 token → `TOKEN_REVOKED`。

### 11.4 SSE（§3.3）

- 实现事件：`message.created`、`room.updated`、`room.closed`、`agent.status`（含 reason、lastTurn）、`todo.created`、`todo.updated`、`delivery.failed`；
- Last-Event-ID 超出 ring（1024）时返回合成 `system.notice{reason:"resync",...}`（无 id），前端据此 REST 补拉；
- 含 `system.notice` 仅用于 resync（原设计泛化为通知事件，实际用途收窄，记录为差异）。

### 11.5 房间/验收语义（§2.5）

- 需求关闭唯一途径 = 验收通过（`requirement_update` 不再能置 accepted/closed）；
- `accepted` → 需求 `accepted` + `closed_at` + 关验收房 + todo done + 停 niuma 团队 + 写验收记忆；
- `rejected` → 需求回 `open`（closed_at 空）+ 关验收房 + todo done，可重新提交（acceptance_round+1）；
- boss 手动关验收房视同 rejected（note="closed by boss"）；
- 审批/验收裁决唯一性校验（重复 decision 409）。

### 11.6 投递（§2.6）

- `[delivery] window_ms/batch_limit/retry_max/retry_backoff_ms` 接线；批次 ≤ batch_limit 拆分；
- 投递用稳定 requestId + 退避重试；queued 记录重启后恢复（at-least-once），最终失败 `delivery.failed`；
- 未回复链路（D2 §8.1）落地：`lastTurn{status:replied|no_reply|deliveredNoReply}` + 系统提醒一次（非房间，冷却 10min）+ boss 重试=重发。

### 11.7 Skills v2（2026-12-12）

- 工具面 56 → **61**：新增 leader-only `skill_list`、`skill_get`、`skill_create`、`skill_update`、`skill_delete`；
  - `skill_list` 只返回 id/name/enabled/defaultSelected（1KB inline 上限）；详情用 `skill_get{id}`；
  - create/update/delete 仅允许 leader 管理 `created_by_kind=leader && created_by=agentId` 的条目；niuma 调这些工具 → `TOOL_FORBIDDEN`；
  - `worker_spawn`/`worker_config` 的 `skills` 从共享仓库校验（未知/停用 → `BAD_ARG`）；`worker_config` 返回值可带 `hotReloaded`/`warning`；
- Boss HTTP 新增（§3.2）：`GET /skills?q=&includeDisabled=`、`POST /skills`、`GET|PATCH|DELETE /skills/{id}`；boss 可编辑所有条目，写审计 `skill.create|update|delete`；PATCH 可带 `slug` 重命名 id，同步更新所有 agent 配置引用并写 `skill.rename` 审计；
- `PATCH /agents/{id}/config` 与 `worker_config` 的 `skills`：leader 的已选集合由人配置；niuma 的由 leader 配置；无继承；niuma 变更触发 Stop→Start 热更（保留 session，失败返回 warning；配置已保存）；
- `AgentDetail` 增加顶层 `hotReloaded`/`warning`（omitempty）；`effectiveConfig.skills` 为已过滤（删除/停用跳过）的 id 数组，`customSkills` 保留字段但不再渲染/生效；
- 平台 seed：8 个内置 skill 以中文 name 落库（`平台模型`…`评审实践`），id 保持原 slug；默认选中 5 个。

### 11.8 Agent slug/name（2026-12-12）

- `Agent.id` 即 slug（`brave-otter`），`Agent.name` 为展示名（`Brave Otter`）；`POST /agents` 与 `worker_spawn` 的 `name` 可选，空则后端用 `internal/platform/names` 生成 slug 并派生展示名；
- 显式 name 保留为展示名；`PATCH /agents/{id}/config {name}` 只改展示名，slug 不变；URL `?leader=<slug>`、API 路径 `{id}` 均使用 slug；
- 旧 `ag_...` 测试数据已清空，不做迁移；新数据无 `ag_` 前缀。

### 11.9 Setup / onboarding APIs（2026-12-13）

- `GET /api/v1/meta` 增 `onboardingCompleted`、`dshDefaults`（本机 DSH 默认值，无密钥）与 `promptDefaults{platformIntro,roleLeader,roleNiuma}`。
- `GET /api/v1/agents/name-suggestion` → `{slug,name}`（boss；names 生成器，不写 DB，供 setup refresh）；
- `POST /api/v1/projects {name,description?}`（boss）→ `{project}`；生成 `proj_*`、ensureProjectRepo、写 `project.create` 审计；与 leader MCP `project_create` 共用创建逻辑；
- `PATCH /api/v1/settings` 接收 `onboarding:{completed}`、`autogit:{enabled}` 与 `prompts{roleLeader,roleNiuma}`；平台介绍不可配；config.toml 原子保存并 reload；
- 首个 leader 仍用 `POST /api/v1/agents`（name 可空、`prompt` 字段），setup 不传 skills（后端默认 `default_selected`）。


## 12. D8 增量：Nodes / Node placement API（2026-12-15）

### 12.1 Node 注册（已实现）

```text
POST /api/v1/nodes/join-token      boss token
  → { token, expiresAt }           一次性 join token，15 分钟

POST /api/v1/nodes/join            bootstrap，无 boss token
  body { token, name, version, platform, arch, capabilities }
  → { node, token }                 node token 只返回一次

POST /api/v1/nodes/{id}/heartbeat  node token
  body { version, platform, arch, capabilities }
  → { node }                        HTTP fallback/--once；正常走 WSS
```

### 12.2 Node 管理（已实现）

```text
GET    /api/v1/nodes               boss token → { nodes: Node[] }
GET    /api/v1/nodes/{id}          boss token → { node }
PATCH  /api/v1/nodes/{id}          { name } → { node }
DELETE /api/v1/nodes/{id}          revoke → { ok }
GET    /api/v1/nodes/{id}/capabilities → { nodeId,status,version,platform,arch,capabilities }
GET    /api/v1/nodes/join-command  → { command }
```

`Node`：

```json
{
  "id": "node_...",
  "name": "MacBook Pro",
  "version": "0.1.0",
  "platform": "darwin",
  "arch": "arm64",
  "capabilities": { "runtimes": [{"id":"claude","version":"2.1.333"}] },
  "lastSeenAt": "2026-12-15T02:00:00Z",
  "createdAt": "...",
  "revokedAt": "",
  "status": "online|recently_lost|offline|revoked"
}
```

### 12.3 Node WSS（已实现连接层）

```text
GET /api/v1/nodes/ws
Authorization: Bearer <node token>
```

帧：`{id,type,payload}`。已实现 `node.hello` / `node.welcome` / `node.heartbeat` / `node.ack` 骨架；agent 指令帧在 M6.3 接。

### 12.4 placement（目标，M6.3）

- `POST /agents` / `PATCH /agents/{id}/config` 增加 `nodeId`；
- `GET /agents` 增加 `nodeId/nodeName/nodeStatus/processState/sessionState` 投影；
- 创建 leader 必选 Node；niuma 默认 leader Node，可改选；
- 启动后 PATCH nodeId → `NODE_IMMUTABLE`；
- start 前校验 Node online/runtime；Node 离线 → `NODE_OFFLINE`；
- wake 超时 → `WAKE_TIMEOUT`；agent 未运行 → `AGENT_NOT_RUNNING`；
- `/meta` 不再代表全局机器能力；runtime/model 由选中 Node 能力决定。


## 13. D8 容器/镜像工具执行契约（2026-12-15）

### 13.1 路由

- 工具调用仍由 agent 发到 Hub MCP；
- Hub `ToolExecutor` 根据 `agent.nodeId` 经 NodeBroker 发到对应 ag-node；
- ag-node 调本机 Docker，返回 `imageId/containerId/execId/status/output`；
- agent 不能把工具路由到其他 Node；跨 Node 镜像/容器不可见。

### 13.2 输入变化

`image_build`：

```json
{
  "projectId": "proj_x",
  "tag": "app:dev",
  "dockerfile": "Dockerfile",
  "context": ".",
  "clientRequestId": "uuid"
}
```

- `context` / `dockerfile` 相对 **agent workspace**（Node 本地），不是 Hub 路径；
- `ref`（项目仓库分支）删除：AG 不再管理 repo/worktree；
- 返回 `imageId`；镜像只存在该 Node 的 Docker daemon。

`container_create` / `container_exec` / `container_logs`：

- `imageId` / `containerId` 是 Node 作用域；Hub 记录带 `nodeId`；
- mount 只能使用 Node 本地路径；
- Node 离线时 sync 工具返回 `NODE_OFFLINE`；async 结果标 `unknown`/待 Node 恢复；
- 无 Docker 的 Node 返回 `CONTAINER_UNAVAILABLE`。

### 13.3 Hub 记录

Hub 的 `images/containers/container_execs` 表保留，但只存控制面记录：

- `node_id`、`docker_id`（构建/容器/exec）、`image_ref/tag`、`status`、`agent_id/project_id`；
- 不存镜像层/容器文件系统；
- `image_list/container_list` 以 Node Docker 实际状态为准，Hub 记录用于审计与离线展示。

### 13.4 当前 as-built

当前 Hub 本机 Docker 执行；M6.3 迁移为 Node daemon 执行，Hub 只保留 ToolExecutor/Broker/记录。
