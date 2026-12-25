# 安装与运维（Operator Guide）

> 面向：把 Agent Groups 跑起来、升级、排障的人。产品使用见 [`boss-usage.md`](boss-usage.md)。

## 1. 安装形态（当前）

当前版本**从源码构建**（安装脚本 / 签名 / 公证 / 自动更新按 D5/D6 延后到对外发布前）：

```bash
# 依赖：Go 1.27+、Node 24 + pnpm、git
make build          # 构建前端 → 内嵌进 Go 二进制 → bin/agent-groups
make test           # 单元测试
```

产物是单文件 `bin/agent-groups`：包含 hub、内嵌 Web UI、DSH 插件的管理逻辑；运行时进程为 **hub 进程 + ag-node 执行节点进程 + agent 进程**（dsh / codex / claude / pi / opencode 本体由节点上的 runtime 拉起）。hub 是控制面；单机安装时 hub 会自动拉起本机节点（`agent-groups node run`），agent 仍由节点执行。

> 不要用裸 `go build`：前端没有内嵌时 hub 仍能启动，但 `GET /` 返回 503 `WEB_NOT_BUILT`。

## 2. 运行与停止

```bash
# 前台（推荐先用这种）
./bin/agent-groups --data-dir ./data

# 后台（hub 日志输出到 stderr，重定向保存）
nohup ./bin/agent-groups --data-dir ./data >> ./data/stdout.log 2>&1 &
```

- 默认数据目录：`--data-dir` > `$AG_HOME` > `~/.agent-groups`；
- 本机自动节点使用相邻数据目录 `<data>-node`（如默认 `~/.agent-groups-node`），与 hub 数据目录分开、不进 hub 自动 git；执行节点的工作区根默认 `~/.agent-groups-workspace`（可由 `AG_NODE_WORKSPACE_ROOT` 覆盖），每个 agent 的工作目录为 `<workspaceRoot>/<agentId>`；超过内联上限的大工具/知识结果写入该 Node 的 `<workspaceRoot>/<agentId>/.agent-groups/tmp/.../output.txt`（见 §3）；
- 启动参数：`--host`（默认 127.0.0.1）、`--port`（默认 4517）、`--data-dir`；均为启动覆盖，不写回 `config.toml`；
- 首次启动会生成 `config.toml`、初始化 `hub.db`，并打印**一次性 boss token URL**；之后启动不再打印 token（见 §4）；
- 停止：前台 `Ctrl+C`；后台 `kill <pid>`（SIGTERM 优雅退出）。

### 2.1 开发模式（Vite HMR + 热重载）

```bash
make dev        # Vite :5180 + hub :4517（改 .go 自动重建重启）
make dev-hub    # 只起 hub（热重载），不开 Vite
```

- 实现：`scripts/dev.sh` 用 0.5s 轮询 `cmd/`、`internal/**/*.go` 的 mtime，变化后 `go build` 并重启 hub；构建失败保留旧进程；
- 开发数据目录固定 `./.dev/data`（`DEV_DATA_DIR` 可覆盖），与 `make run` 的 `./data` 隔离；
- 开发界面走 `http://127.0.0.1:5180/`（`DEV_WEB_PORT` 可覆盖），Vite 代理 `/api/v1`、`/events`；token 只在 hub 首次启动打印，浏览器 localStorage 丢了就重置 `.dev/data`；
- 不开 Vite、只想验证构建产物时：`./bin/agent-groups --data-dir ./.dev/data --web-dir ./web/dist`（`--web-dir` 仅开发用；默认加载编译期 `go:embed` 的 SPA，不存在时返回 503 `WEB_NOT_BUILT`）。

### 2.2 分布式执行节点（ag-node）

Hub 与执行节点可以分机部署：Node 主动出站 `wss://<hub>/api/v1/nodes/ws`，Hub 只监听 loopback、由反向代理终结 TLS；Node 无入站端口、无 node↔node 通道。部署步骤、Caddy/Nginx TLS 反代示例、`node join/run`、systemd unit 与 launchd plist、端口/目录/权限、升级/回滚、撤销（revoke）与故障排查见 **[`distributed-node.md`](distributed-node.md)**。

- 远程节点使用自己的数据目录（默认 `~/.agent-groups-node`，`AG_NODE_HOME`）与 workspace 根（`~/.agent-groups-workspace`，`AG_NODE_WORKSPACE_ROOT`），不要与 Hub 数据目录混用；节点里的 `node.json`（node token）与 `agents/<agentId>/state.json` 均为 0600，绝不进 git/日志。
- 执行节点在 Hub「设置 → 执行节点」/ `GET /api/v1/nodes` 管理（状态、capabilities、重命名、撤销）；撤销后旧 node token 立即失效（401），该节点 agent → stopped（保留 session），pending dispatching 投递失败且不再 replay。
- 单机自动节点（`<data>-node`）与独立节点使用同一二进制/数据格式，见 [`distributed-node.md`](distributed-node.md) §1。

## 3. 数据目录

```text
<data>/
├─ config.toml          # 唯一配置源（0600，进自动 git）
├─ hub.db               # SQLite（WAL；不进 git）
├─ .git/                # 文件型数据自动 commit（无 remote）
├─ hub.sock             # hub ↔ agent 运行时控制通道（DSH）
├─ agents/<agentId>.json # agent token 文件（0600，不进 git；不再是 <id>/agent.json）
├─ tmp/<agentId>/.agent-groups/tmp/  # 旧版/进程内测试回退的 Hub 本地临时输出（不进 git；生产大输出写 Node 本地 workspace tmp）
├─ knowledge/agents/<agentId>/       # 自由文档：agent 自身开放项/简报等（进 git）
├─ knowledge/boss/                   # 自由文档：boss 偏好等；leader+secretary 可读/写/删，niuma 不可（进 git）
├─ projects/<projectId>/knowledge/   # 项目知识库 markdown（进 git）
├─ projects/<projectId>/requirements/<requirementId>/board/<pageId>.md  # 需求白板（进 git；旧 boards/ 不迁）
├─ images/<sha 前两位>/<sha256>  # 图片池内容寻址文件（0700/0600；不经 UI 暴露路径）
├─ logs/                # hub/节点日志、turn 记录等（不进 git）
└─ obs/                 # traces/metrics（不进 git）
```

以上是 hub 数据目录；agent 的实际工作目录/会话由执行节点管理（默认见上 `<workspaceRoot>/<agentId>`），节点自身数据在 `<data>-node`（`node.json` 0600、`agents/<agentId>/state.json` 0600、runtime 目录/节点日志等；远程独立节点见 [`distributed-node.md`](distributed-node.md)）。旧格式（v1–99）数据目录不迁移：启动时停下说明，提示先备份并用 `--data-dir` 指定一个新目录，目录里的文件不会被改动；当前 schema 为 v100（单一 `schema.sql`，发布后只追加迁移）。

**图片池**：聊天图片不再以 base64 写进消息，而是上传到 Hub 图片池（`image_pool` 表 + `images/` 文件），消息 `data.images` 只存引用。默认单张 5 MiB、池总量 1 GiB（超限拒绝且无残留），png/jpeg/gif/webp 按 magic bytes 判定，sha256 去重。下载走 `GET /api/v1/images/{id}`（boss/agent/node token；agent 需为图片绑定房间成员或上传者）；旧 base64 消息保留原样仍可读（兼容读取，不迁移）。节点投递时会把图片写到 `<workspaceRoot>/<agentId>/.agent-groups/images/` 并把可读路径注入信封。

**大工具/知识结果（Node 本地 tmp）**：超过内联上限（默认 1KB 或 100 行；`whoami`/`room_members` 的成员视图为 4KB/100 行，见 [architecture.md](../architecture.md) §4；`lines` 对带 `content` 的结果按真实内容行数计、其他结果按 pretty-print JSON 行数计，因此 100 行上限真实生效）的 MCP 工具/知识结果由 Hub 经既有 Hub↔Node 通道转给执行该 agent 的 Node，写入 `<workspaceRoot>/<agentId>/.agent-groups/tmp/<sanitizedTool>-<UTCstamp>-<rand>/output.txt`（目录 0700、文件 0600；Node 用 `os.Root` 约束在 agent workspace 内并拒绝 symlink 逃逸）。tool result envelope 返回 `{truncated:true,tmpDir,file:"output.txt",bytes,lines,tool,preview<=512B,hint}`，`tmpDir` 是节点本地路径，agent 可用自己的 read/bash 读取完整 JSON；通知方式就是该工具结果 envelope，不另发消息。`kb_read`/`knowledge_read` 默认（未传 `offsetLines`/`maxLines`）返回完整内容以落到 Node tmp，显式传 `offsetLines`/`maxLines` 返回内联窗口 + `nextOffset`（窗口能放下就直接内联），小文档默认内联。**帧上限**：单次转发的完整序列化结果必须能放入一个 4 MiB（`nodewire.MaxFrameBytes`）WebSocket 帧；更大的结果返回 `TOOL_OUTPUT_TOO_LARGE` 失败 envelope（含 `preview`/`error`/`hint`、无 `tmpDir`，不做分片传输；知识文档写入上限 256KB 故 kb/knowledge 安全，其他超大工具结果请缩小请求或分页）。节点离线、旧版节点（未声明 `toolOutput` 能力）、ack 超时（10s 有界）、ack 枚举非法或字节数不符时返回带 `preview`、`error`、`hint` 的失败 envelope：**不返回 Hub 本地 tmpDir、不回退 Hub 本地路径、不伪造成功**。**Node 本地 tmp 自动保留策略**：Node 在每次成功写入后只清理该 agent 自己的 `<workspaceRoot>/<agentId>/.agent-groups/tmp`：`AG_NODE_TOOL_TMP_RETENTION_DAYS`（默认 7 天；`0` 关闭按龄）、`AG_NODE_TOOL_TMP_MAX_MB`（默认 200 MiB/agent）、`AG_NODE_TOOL_TMP_MAX_DIRS`（默认 512 个 run 目录/agent）；按最旧优先淘汰，当前刚写入结果不在当次淘汰范围（单条超过字节上限时保留到下次写入再按最旧淘汰），不跟随 symlink、不触碰其他 agent/非 tmp 文件。Hub `[tmp]` 清理仍只覆盖 Hub 本地回退目录。

权限：数据目录 0700；`config.toml`/DB/agent 文件 0600。**只监听 127.0.0.1**，不要直接暴露公网；确需外部访问请自行反代 + HTTPS。

## 4. Token 管理

- **boss token**：首次启动打印一次（journal/终端里的 `open:` 链接优先用 `server.public_url`，未配置时才是本机 `127.0.0.1`），浏览器存 localStorage（跨标签页/重启保留）；设置页可轮换（旧 token 立即失效，浏览器会写入新 token）；
- **agent token**：创建 leader 时自动生成，供该 agent 调 MCP；运行时由平台注入环境变量，人不需要管；
- **token 丢失**：当前版本**没有 CLI 找回/重置**（只存哈希）；如果既无法登录也不记得 token，只能重置数据目录（见 §9）。
- token 不进日志、不写进 config.toml；自动 git 也不会提交它。

## 5. 配置（config.toml）

```toml
[server]
host = "127.0.0.1"
port = 4517

[obs]
enabled = true
log_level = "info"     # debug|info|warn|error
retention_days = 7
max_total_mb = 500

[mcp]
tool_timeout_ms = 30000

[autogit]
enabled = true
debounce_ms = 5000

[delivery]
window_ms = 1000        # 投递合并窗口
batch_limit = 20        # 单次投递信封消息上限
retry_max = 3           # 投递即时重试次数（之后仍 pending 的行由 Hub 自动退避重投，首 500ms、上限 30s）
retry_backoff_ms = 200

[tmp]
retention_days = 7      # Hub 本地回退 tmp 输出保留（进程内测试/旧版；Node 本地 tmp 由 Node 自己的 AG_NODE_TOOL_TMP_* 策略清理）
max_per_agent_mb = 200  # 单个 agent 的 Hub 本地回退 tmp 上限
```

- `[server]` 修改需重启；其余多数即时生效（设置页会提示是否需要重启）；
- 设置页修改 = 整文件重写（手工注释会丢），并用 tmp+rename 原子写；
- 未知字段会忽略并打警告；解析失败启动即报错。

## 5.1 团队（niuma）与工作区

- leader 是团队负责人，可通过 UI（Leader 配置 → 团队）或 MCP 工具 `worker_spawn/list/stop/config` 管理 niuma；niuma 继承 leader 的 runtime/model/权限（可覆盖），**skills 不继承**，由 leader 在创建/配置 niuma 时从共享仓库选择，**同时运行的 niuma 进程数**上限 `max_niuma`（默认 5，1–20；stopped/archived 不占名额，可继续新建）；
- niuma 与 leader 的沟通在每个 leader 的共享 office 房间（kind=office，多 niuma 共处；boss/secretary 不可见、不可读，只可见 niuma 状态/任务）；
- 项目仓库：项目可配置 `repo_url/default_branch`，仅作为**元数据**（Hub 不 clone、不管理 repo/worktree/项目仓库目录）；agent 的工作目录由执行节点所有（节点工作区根默认 `~/.agent-groups-workspace`，每个 agent 为 `<workspaceRoot>/<agentId>`，见 [`distributed-node.md`](distributed-node.md)）；
- **角色层与 Skills（当前 prompt-v8）**：固定 L0（平台介绍 + 协作流程 + `Terms we use` 术语表 + hardRules）→ 可编辑 Persona（5 内置模板，schema v9；leader 创建时选、可另存；secretary 默认 `secretary-default`，低自主助理/文书；niuma 不继承 leader 人格）→ Skills（**7 内置**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`project-playbook`、`review-practice`；**leader 默认 6**（除 `review-practice`）、secretary 仅 `managing-up`、niuma 无默认；退役 6 见 [collaboration.md](../collaboration.md)）。prompt-v7 追加：固定流程对所有角色（leader/secretary/niuma）注入先回复再干活、`room_members`/`whoami.currentRoomMembers` 成员可见与直接协作、`requirement_owner`/Boss 覆盖归属指引；`managing-up` 补入 decision-first 与 in-your-own-words 原文；MCP 工具面 69（含 `room_members`、`acceptance_withdraw`/`acceptance_supersede`）。prompt-v8 追加：先回执再干活明确对 leader 与 niuma 同样适用（收到需行动/回应的消息先 `room_say` 回执 = 收到 + 自己的话复述 + 下一步，再开工；`no_reply` 仅纯通知/无关消息）；Hub working/thinking 指示为状态、不替代回执；固定 L0/glossary Rollup 对齐按任务逐项状态（验收 Rollup 另算）；`managing-up`/`task-framing`/`team-delivery`/`platform-model`/`review-practice` 同步 ack-first 提醒。权限：secretary 可改/删 platform 固定外一切；leader 可改/删 leader-created；`defaultSelected` 仅 boss；niuma 不可。`knowledge/boss/` 为 leader+secretary 可读/写/删（niuma 不可）。详见 [collaboration.md](../collaboration.md)、[glossary.md](../glossary.md)。
- **平台技能更新发布**：boss 更新 `createdByKind=platform` 技能（`body`/`name`/`description`/`enabled`/slug rename）成功后，自动发布给现有非 archived 且 `config.skills` 选中该 id 的 agent（leader/secretary/niuma），不逐个改 agent 配置。**安全规则：只对 `idle` 的选中 agent 立即 Stop→Start 热更（保留 session；不打断回合）；`running`/`starting`/`stalled` 绝不 Stop/Start 或重载，保持原状态/会话/运行中 spec；它们与 `stopped`/`error`/`created` 一起记为 `deferred`，`archived` 跳过。**deferred 在各自下一次显式 restart/Stop→Start（busy）或 Start（stopped/error/created）生效，不会在 busy agent 之后变 idle 时自动补热更。`defaultSelected` 变化与新建/删除平台技能不追溯现有 agent；禁用期间修改不热更，重新启用时发布；非平台技能不自动发布/热更。每次有效更新落 `skill.publish` 审计（`eligibleAgents`/`hotReloaded`/`deferred`/`skippedArchived`/`failed`/`warnings`）；单个 agent 热更失败只记 warning/failed 并写日志，不回滚技能保存。详见 [collaboration.md](../collaboration.md) §4。
- **运行状态**：**当前生产 `v1.0.1-m14fix13`（2026-12-19；Hub/VM 内置 local node 已更新；Mac 独立 node 保持 `m14fix9` 兼容，未强制更新）**；prompt/skill 深度测评已暂停（首轮 `inconclusive`，Frame v0 仅留档）；OpenCode 为 per-agent 常驻 `opencode serve --stdio`（one-shot 路径已删除，不接受 fallback）。详见 [runtime.md](../runtime.md)、[CHANGELOG.md](../../CHANGELOG.md) 与 [history.md](../history.md)（历史记录）。

### 5.2 任务与投递可信（H2，2026-12-19）

> 需求 `req_20261219T103151_eb8491ec`（task 即工作 token + 不可运行目标显式失败与失败可见）。**不自动重启/唤醒、不自动改派/重分配**；所有自动变化都有审计。

**任务指派（`task_assign`）**

- 目标必须**可运行**：`starting`/`idle`/`running`/`stalled`。`created`/`stopped`/`error`/`archived` 或缺失目标一律显式失败（`CONFLICT` / `NOT_FOUND`），错误带 `hint`（先由 Secretary/Boss `agent_start` 或 UI 启动后重试，或改派给其他可运行 niuma）与 `details`（`ownerAgentId`/`ownerName`/`ownerStatus`/`runnable:false`/`assigned:false`/`autoRestart:false`/`autoReassign:false`）；任务 owner/status 不变、不写成功 `task.assign` 审计。
- 拒绝落 `audit_log`：action **`task.assign.rejected`**，actor=调用者，target=任务 id（`task_create` 显式 owner 被拒时 target=需求 id、detail `taskId:""`），detail 含 `taskId`/`requirementId`/`ownerAgentId`/`ownerName`/`ownerStatus`/`reason`/`errorCode`/`source`（`task_assign`|`task_update`|`task_create`）/`runnable:false`/`assigned:false`/`autoRestart:false`/`autoReassign:false`；同时 hub.log WARN `task assignment rejected: owner not runnable`（带 actorId/source/taskId/ownerAgentId/ownerStatus/reason）。
- 成功指派到可运行目标：owner 写入且任务**自动置 `in_progress`**（不留在 `backlog`；`inFlight` 随之为 true）。`audit_log` action **`task.assign`**（actor=调用者，target=任务 id）detail 含 `ownerAgentId`/`previousOwnerAgentId`/`ownerStatus`/`fromStatus`/`toStatus`/`autoInProgress`/`autoBacklog`/`assigned`/`runnable`/`autoRestart:false`/`autoReassign:false`。`ownerAgentId` 置空（回收）时 `in_progress` 任务回 `backlog`（`autoBacklog:true`）。`task_create` 显式 `ownerAgentId`、`task_update` 的 `ownerAgentId` 走同一可运行校验（各自 `source`）；`task_create` 显式 owner 直接 `in_progress`，隐式 creator 默认仍 `backlog`。**旧行区分**：旧 `task.assign` detail 只有 `ownerAgentId`，缺 `toStatus`/`autoInProgress`；旧 `task.assign.rejected` 不存在。

**投递失败可见（发送者通知 + 审计 + 日志）**

- 房间消息终态投递失败（目标 `stopped`/`error`/`archived`/缺失、运行时/配置错误等导致 row=`failed`）时，除既有 failed row + SSE `delivery.failed` 外：
  - 给消息作者（agent 发送者；boss 作者仍走 SSE toast；系统/作者为接收方本身除外）插入**持久 Notice** `kind='delivery.failed'`（`notices` 表，`agent_id`=发送者；下一次投递 envelope 的 `pending_notices` 可见，也可 `notice_list`/`notice_read`）；payload 含 `deliveryId`/`roomId`/`agentId`(未收到者)/`agentName`/`agentStatus`/`error`(why)/`messageIds`/`message`/`hint`/`autoRestart:false`/`autoReassign:false`。发送者自身 stopped 时 Notice 保持 pending 持久保存。
  - `audit_log` action **`delivery.failed`**，actor=首个 agent 发送者（无 agent 发送者时 `boss`），target=未收到消息的接收方 agent id，`source_room_id`=房间 id、`source_message_id`=首条失败消息 id；detail 含 `deliveryId`/`roomId`/`agentId`/`agentName`/`agentStatus`/`error`/`messageIds`/`senderIds`/`notifiedSenderIds`/`noticeIds`/`messagesMissing`/`autoRestart:false`/`autoReassign:false`。
  - hub.log WARN `delivery failed: failure visible to sender(s) in notice inbox + audit`（字段 deliveryId/roomId/agentId/agentName/agentStatus/error/senderIds/noticeIds/autoRestart/autoReassign）；既有 INFO `delivery failed terminally` 保留。
- 消息行、广播/群发、failed row、replay/cursor 语义不变；不解析 `@Name` 文本，接收方取投递行 `agent_id`、发送者取消息真实 `author_id`；消息不删除。恢复路径：启动/唤醒目标（Secretary/Boss `agent_start` 或 UI）后重发，或改派给其他可运行 niuma；平台不自动做其中任何一步。**旧行区分**：`notices.kind='delivery.failed'`、`audit_log.action='delivery.failed'` 与上述 WARN 均为新行。

**任务真值只读投影（`shared.Task` 派生字段，不落库）**

所有任务读取（`GET /api/v1/requirements/{id}` 的 `tasks`、`GET /api/v1/tasks?requirementId=&assigneeAgentId=`、`GET /api/v1/tasks/{id}`、MCP `task_read`/`task_list`/`requirement_read` 与 `task_*` 返回）带派生字段：

| 字段 | 含义 |
|---|---|
| `ownerAgentStatus` | owner agent 当前状态；无 owner=`none`，记录不存在=`missing` |
| `ownerRunnable` | owner 存在且状态为 `starting`/`idle`/`running`/`stalled` |
| `unowned` | `ownerAgentId` 为空 |
| `awaitingAcceptance` | 需求 `status=accepting` 且任务 `status=backlog`（已交验收待 Boss 裁决仍记 backlog） |
| `stale` / `staleReasons` | 需要显式清理/改派的陈旧状态；reason：`unowned_in_progress`（in_progress 无 owner）、`owner_not_runnable`（in_progress owner 缺失/created/stopped/error/archived）、`backlog_awaiting_acceptance`、`requirement_closed_with_open_task`（需求 accepted/closed/cancelled 但任务未终态） |

- `inFlight` **保持原定义**=`至少一个 in_progress 任务`（陈旧/无主 in_progress 仍计入）；读投影绝不改写任务状态。
- Boss 查询：`GET /api/v1/tasks/stale`（Boss token）返回带关注标记的任务（`stale=true` 或 `awaitingAcceptance=true` 或非终态且 `unowned=true`）。
- SQL 对照（flag 为派生值，SQL 只做等价快照；精确值以 API/JSON 为准）：
  ```sql
  -- 陈旧 in_progress（无 owner / owner 缺失 / owner 不可运行）
  SELECT t.id, t.requirement_id, t.title, t.owner_agent_id, a.status AS owner_status
    FROM tasks t LEFT JOIN agents a ON a.id = t.owner_agent_id
   WHERE t.status = 'in_progress'
     AND (t.owner_agent_id IS NULL OR t.owner_agent_id = '' OR a.id IS NULL
          OR a.status NOT IN ('starting','idle','running','stalled'));
  -- 已交验收仍 backlog
  SELECT t.id, t.requirement_id, t.title FROM tasks t JOIN requirements r ON r.id = t.requirement_id
   WHERE t.status = 'backlog' AND r.status = 'accepting';
  -- 需求已终态但任务未终态（旧数据）
  SELECT t.id, t.requirement_id, t.status, r.status AS requirement_status
    FROM tasks t JOIN requirements r ON r.id = t.requirement_id
   WHERE r.status IN ('accepted','closed','cancelled') AND t.status NOT IN ('done','cancelled');
  -- 非终态无主任务
  SELECT id, requirement_id, status FROM tasks
   WHERE (owner_agent_id IS NULL OR owner_agent_id = '') AND status NOT IN ('done','cancelled');
  ```

**验收/关闭收敛与显式审计清理**

- **自动收敛**（最小 hook）：验收 **approved**（旧房间 `decision` 或 Boss `POST /api/v1/acceptances/{id}/approve` 事务内）→ 需求 `accepted`，关联未终态任务（backlog/in_progress/blocked）→ `done`；Boss **cancel** 或 `requirement_update status=cancelled` → 需求 `cancelled`，未终态任务 → `cancelled`；**rejected** 需求回 `open` 返工，任务保持不动；已 `done`/`cancelled` 任务不改；不改 task owner/branch/mrUrl/历史。每个变化任务写 `audit_log action='task.status'`：`{status, fromStatus, reason, auto:true, source:"acceptance"|"cancel"|"requirement_update", requirementId, requirementStatus}`，并写一条 summary **`requirement.tasks.converged`**（target=需求 id，actor=裁决者，detail `{requirementId, requirementStatus, toStatus, changes:[{taskId,title,from,to,reason}], changedCount, source, auto:true}`）；无变化不写 summary。既有 `decision`/`requirement.cancel` 审计保留。Boss 验收在 `/acceptances` 队列；旧验收房间只留历史数据，UI 不暴露，`approve` 不需要验收房间或 leader 成员行。
- **显式审计清理旧数据**（`POST /api/v1/requirements/{id}/tasks/reconcile`，Boss token，body `{reason, dryRun?}`）：需求 accepted/closed → 未终态任务 `done`；cancelled → 未终态任务 `cancelled`；非终态需求 → 仅把陈旧 in_progress（无主或 owner 缺失/不可运行）重置 `backlog`（健康 in_progress 与所有 owner/历史保留）。`dryRun:true` 只返回 `changed` 计划不写库不写审计；非 dry-run 必填 `reason`（缺省 `BAD_ARG`）。每条变更任务写 `task.status`（`auto:true, source:"reconcile"`），并写 **`requirement.tasks.reconcile`**（actor=`boss`，target=需求 id，detail `{requirementId, requirementStatus, reason, changes, changedCount, dryRun:false, autoRestart:false, autoReassign:false}`）；幂等，零变化也写 summary 审计。**只在该显式调用时清理，读取/启动不自动重写旧数据。**
- **旧/新行区分**：新 audit action=`task.assign.rejected`/`delivery.failed`/`requirement.tasks.converged`/`requirement.tasks.reconcile`；`task.assign` 新行有 `toStatus`/`fromStatus`/`autoInProgress`；`task.status` 新自动行 `detail.auto=true` 且有 `source`（旧 `task.status` 只有 `status`/`reason`）；`notices.kind='delivery.failed'`。SQL 例：
  ```sql
  SELECT id, actor_id, action, target, created_at, detail FROM audit_log
   WHERE action IN ('task.assign.rejected','delivery.failed','requirement.tasks.converged','requirement.tasks.reconcile')
      OR (action = 'task.assign' AND json_extract(detail,'$.toStatus') IS NOT NULL)
      OR (action = 'task.status' AND json_extract(detail,'$.auto') = 1)
   ORDER BY id DESC;
  SELECT id, agent_id, kind, status, created_at, payload FROM notices
   WHERE kind = 'delivery.failed' ORDER BY created_at DESC;
  ```
  以 `created_at >= '<上线时间>'` 或新 action/新 detail 键区分上线前后；历史任务仅靠派生 flags 识别，不因部署被改写。

## 6. Runtime 准备

平台在 `/api/v1/meta` 与 `/setup` 页展示检测结果（PATH + 常见安装位置，缓存 30s；设置页可重新检测）。至少装一个：

| runtime | 准备 | 备注 |
|---|---|---|
| **Claude Code** | 安装 `claude` CLI，并在终端完成登录（`claude` 首次登录） | 平台按 agent 隔离工作目录；使用本机已有登录态 |
| **Codex** | 安装 `codex` CLI，`codex login` | 每 agent 独立 `CODEX_HOME`；只读复制用户 `~/.codex/config.toml`（provider 路由）+ 登录态，不写用户目录 |
| **DSH** | 安装 `dsh` CLI；创建 leader 时默认继承本机 DSH 的 model/provider 与凭据（per-agent DSH_HOME 隔离）；也可显式覆盖 model/provider，并在 hub 环境提供 provider 凭据 | hub 直连 DSH Host + Node 插件（控制面）；provider 凭据环境变量：`opencode-go → OPENCODE_GO_API_KEY`、`opencode → OPENCODE_API_KEY`、`deepseek → DEEPSEEK_API_KEY`、`openai → OPENAI_API_KEY`、`anthropic → ANTHROPIC_API_KEY` 等；provider 可在创建/配置表单（model + provider）填写或 `PATCH /api/v1/agents/{id}/config` 设置 |
| **Pi** | 安装 `pi` CLI + 提供 provider 凭据环境变量 | 当前开发机未安装/未配置，真机回合待补验收 |
| **OpenCode** | 安装 `opencode` CLI（v2，`opencode --version` 应输出 `opencode v2.x`，M10 实测 v2.6.0）；**免费模型无需登录/API Key** | 每 agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1`（v2 HTTP+SSE；随机 loopback 端口 + 随机 password），隔离 OpenCode home（`<nodeData>/agents/<id>/opencode-home`）与 `opencode/opencode.json`（0600）；默认空 model 使用免费 `opencode/deepseek-v4.1-flash-free`，model 可写 `provider/model` 或裸模型名（provider 缺省 `opencode`）；**不读取**全局 `opencode auth login` 登录态，付费 provider 凭据用 hub/node 环境变量（如 `OPENCODE_API_KEY`、`DEEPSEEK_API_KEY`、`ANTHROPIC_API_KEY`）；**已符合常驻标准（M10 完成）；`opencode run` 路径已删除，不保留 fallback**；leader/niuma 默认 `danger-full-access`（全工具含 shell、无需逐次审核；敏感读取仍 deny），secretary 默认 `workspace-write` 拒绝 bash/shell；`permissionMode` 可显式配置/降级；细节见 [runtime.md](../runtime.md)（[runtime 接入标准](../runtime-integration-standard.md)、[history.md](../history.md)） |

权限模式（所有 runtime）：leader/niuma 默认 `danger-full-access`（产品决策：需直接 shell/git/测试，不能逐次等待审批），secretary 默认 `workspace-write`；`permissionMode` 可显式配置为 `workspace-write` / `danger-full-access` / `read-only`，受限模式不被缺省提升。Claude / Codex / OpenCode 的映射、风险取舍与 fake CLI 参数级证据见 [runtime.md](../runtime.md)。

模型选择：创建 leader 时可填 model（留空用 runtime 默认；OpenCode 留空 = 免费默认 `opencode/deepseek-v4.1-flash-free`）；每个 runtime 自己负责模型/provider 路由。

**开发/演示**：`AG_E2E_FAKE_RUNTIME=1` 会在 `/meta` 暴露一个 `fake` runtime（进程内假 agent，走完整消息/审批/验收链路，不调模型）。

## 8. 自动 git 与数据恢复

- 自动 git 覆盖**文件型数据**：`projects/`（项目知识库 + 白板新路径 `projects/<pid>/requirements/<rid>/board/`）、`knowledge/agents/`、`knowledge/boss/`、`config.toml`；**DB / workspaces / logs / tmp / 根 `agents/`（token 文件）/ `obs/` 全部 ignore**（`.gitignore` 用 anchored `/agents/`，确保 `knowledge/agents/**` 进入 git）；旧裸 `agents/` 规则会被自动修正为 `/agents/`；
- 触发：配置保存、知识库/白板写入、需求创建/更新、验收裁决、agent 创建、迁移前 checkpoint、每日快照；防抖 5s，commit message `auto: <trigger> <summary>`；
- 查看：`git -C <data> log --oneline`；状态：设置页或 `GET /api/v1/autogit/status`；
- 恢复文件型数据：`git -C <data> checkout -- <path>`；**DB 无备份**（ADR-0010），DB 恢复只能靠重装/迁移脚本；
- 依赖本机 `git`：缺失时自动 git 只记 `lastError`，业务不受影响。

## 9. 升级 / 回滚 / 重置

- **升级**：停 hub → 替换二进制 → 启动；发布后的 DB 迁移 append-only、启动时自动执行，迁移前自动 git checkpoint；自动 git 每日 snapshot + `git gc --auto`；
- **回滚**：旧二进制 + 文件型数据 `git checkout`；DB 无内置备份/快照（升级前请自行备份数据目录）；旧格式（v1–99）数据目录启动时直接拒绝且不改动；
- **重置**（会丢数据）：停 hub → `rm -rf <data>` → 重新启动，重新走首次 token；
- **单实例**：启动时对 `<data>/.lock` 加 flock；同一数据目录第二次启动会直接报错退出（不会损坏 DB）。

## 10. 日志与排障入口

- hub 结构化日志（JSON）**同时写 `<data>/logs/hub.log`（rotating：20MB×5、7 天、总上限 500MB）和 stderr**；后台运行时 stderr 可重定向（§2）；token/密钥/正文已脱敏；
- 观测文件（B5）：`<data>/obs/traces.jsonl`（span JSONL）、`<data>/obs/metrics.jsonl`（10s 快照）、`<data>/logs/turns/<agentId>/<date>.jsonl`（回合记录，不含正文）；runtime 日志 `<data>/logs/{adapter,dsh}-<agentId>.log`（OpenCode 的适配器日志同样写 `adapter-<agentId>.log`；OpenCode 自身的 `opencode.log` 在 `<nodeData>/agents/<id>/opencode-home/.local/share/opencode/log/`）；
- `/api/v1/meta` 提供 `data_dir`、`log_dir`、`logs: {hub, turns}`、runtime 检测结果、DB schema 版本；
- 异步构建/exec 日志：`<data>/logs/{images,execs}/<id>.log`；
- 排障顺序：找 agent/房间最近 turn 记录拿 traceId → 按 traceId grep hub.log/adapter 日志 → 看 tool.call/delivery 失败码；
- 清理：启动+每小时清理 **Hub 本地回退** agent tmp（7 天/单 agent 200MB；仅覆盖 `<data>/tmp`）与过期 logs/obs；Node 本地 `<workspaceRoot>/<agentId>/.agent-groups/tmp` 由 Node 在每次成功写入后按 `AG_NODE_TOOL_TMP_RETENTION_DAYS`（默认 7 天）/`AG_NODE_TOOL_TMP_MAX_MB`（默认 200 MiB/agent）/`AG_NODE_TOOL_TMP_MAX_DIRS`（默认 512 run 目录/agent）清理；
- 大结果 relay 日志：失败在 `<data>/logs/hub.log` 记 **WARN `tool output relay failed`**（字段 `agentId`/`tool`/`bytes`/`error`/`detail`，不含结果正文/token），成功记 DEBUG `tool output relayed to node-local tmp`（`agentId`/`tool`/`bytes`/`lines`）；Node 侧写入/清理失败见 Node 日志（`tool output persist failed` / `tool output tmp prune failed`）；
- Node 日志：前台 stderr；systemd 用 `journalctl -u agent-groups-node`，launchd 见 plist 的 `StandardOutPath`；部署与排障见 [`distributed-node.md`](distributed-node.md)。

排障见 [`troubleshooting.md`](troubleshooting.md)。
