# 架构总览（v1 当前实现）

本文描述当前代码的 as-built 架构；不是 v1 发布后的完整规格。历史里程碑与内部证据见 [history.md](history.md)（git 历史可查）。

## 1. 进程与边界

```mermaid
flowchart LR
  Boss["Boss 浏览器"] -->|HTTP / SSE / 一次性 token| Hub["Hub（控制面）<br/>HTTP API · MCP 69 工具 · SQLite · 自动 git"]
  Hub -->|WSS · join token · NodeBroker| N1["Node A（执行面）"]
  Hub -->|WSS| N2["Node B（远程 Linux/macOS）"]
  N1 --> A1["agent 进程 / 常驻 driver<br/>Claude · Codex · Pi · DSH · OpenCode"]
  N1 --> A2["agent 进程 / 常驻 driver"]
  N2 --> A3["agent 进程 / 常驻 driver"]
```

- **单二进制**：`agent-groups`（`hub` 为默认子命令；`node` 子命令运行执行节点）。同一台机器上 Hub 会自动拉起一个本机 Node；也可以把 Node 部署到别的机器。
- **Hub = 控制面**：HTTP/JSON API、SSE 事件、Web UI（`go:embed` 构建产物）、MCP endpoint（70 个工具）、SQLite、文件型数据与自动 git、审计、投递（delivery）与 outbox、NodeBroker。
- **Node = 执行面**：拉起/管理各 agent 的 runtime 进程（或常驻连接）、per-agent workspace、session/状态、MCP/指令注入、取消/超时/重启；通过 WSS 与 Hub 通信，使用一次性 join token 加入并受 ownership fence / 撤销约束。
- **Runtime 接入标准**：所有 runtime 均为 **per-agent 常驻 driver**；不接受 one-shot CLI，也不保留 one-shot fallback。当前 Claude/Codex/DSH/OpenCode 已符合常驻标准（OpenCode 于 M10 完成整改：`opencode serve --stdio`，`opencode run` 路径已删除、不保留 fallback；Pi 已接入常驻 driver、真机回合尚未补齐验收）。详见 [runtime-integration-standard.md](runtime-integration-standard.md) 与 [runtime.md](runtime.md)。
- **无云依赖**：数据、日志、自动 git 留在本机；默认只监听 `127.0.0.1:4517`。

## 2. 数据目录与 SQLite

- 数据根：`--data-dir` > `$AG_HOME` > `~/.agent-groups`；目录 0700、配置/DB/凭据 0600。**不要把测试数据写入 `~/.agent-groups`**。
- 关键文件：`config.toml`（唯一配置源）、`hub.db`（SQLite，WAL）、`.git/`（文件型数据自动 commit，无 remote）、`knowledge/`、`projects/`、`agents/<agentId>.json`（agent token）、`logs/`、`obs/`、`tmp/`。
- **Schema 当前 v100**（`internal/infra/sqlite/schema.sql` 为单一 schema，空库启动时执行一次；发布后的改动只追加 `db.go` 的迁移；旧格式 v1–99 数据目录启动时直接拒绝且不改动）。主要表/域：
  - agents / agent_configs / agent_config_audits；persona_templates；skills；image_pool；
  - rooms / room_members / messages / notices / deliveries / outbox / cursors；threads / thread_followers；
  - projects / issues / tasks / task_notes / acceptances；meetings / meeting_participants；agent_sites；
  - nodes / node_join_tokens；access_tokens / audit_log / meta；项目知识 FTS 表（`kb_fts*`）。
- **图片池**：文件内容寻址存于 `<data>/images/<sha 前两位>/<sha256>`（目录 0700、文件 0600，UI 只见 id/URL，不见路径）；`image_pool` 行记录 sha256/大小/类型/上传者与首个引用消息（房间权限判定用）。`POST /api/v1/images` 上传（boss token；png/jpeg/gif/webp，单张默认 5 MiB、池默认 1 GiB，sha256 去重），`GET /api/v1/images/{id}` 下载（boss/agent/node token；agent 需是图片所绑定房间的成员或上传者）。消息 `data.images` 只存引用（服务端补齐 url/sha256/size/contentType），旧 base64 消息**兼容读取、不迁移**；投递信封带图片地址，node 把图落到 `<workspaceRoot>/<agentId>/.agent-groups/images/` 并在信封里注入 agent 可读路径。
- **引用卡片（quote cards）**：消息仍是 `kind=text`，卡片载荷在 `data.ref`（`board` 白板页/块、`knowledge` 知识库文件、`file` 文件/附件），服务端校验目标存在且发送者可读（沿用 board/knowledge/image 现有权限）并重写为规范形状；只存引用、不复制内容，未知/伪造字段丢弃；旧消息与旧客户端兼容（无 `data.ref` 的消息不变，未知 ref 类型只影响卡片渲染）。
- **旧数据不保留**：旧格式（v1–99）数据目录不迁移/不转换：启动时停下说明，提示先备份并用 `--data-dir` 指定一个新目录，不改动其中任何文件；新版用单一 schema 从头开始，发布后改动只追加迁移。DB 不在自动 git 里（无备份功能）。

## 3. 领域模型

- **角色**：boss（人）；`cos`（全局唯一，低自主助理/文书）；`leader`（项目结果负责人，带 niuma）；`niuma`（执行者）。角色层见 [collaboration.md](collaboration.md)。
- **房间 kind**（代码常量）：`boss`（boss room/CoS）、`leader`（leader 直聊）、`office`（leader 与 niuma 共享办公室/团队房间；成员仅 leader+niuma，boss/cos 不是成员，但 3-T6 起 Boss 可查看该房间并发言，CoS 可只读该房间并收到其未读 notice）、`meeting`、`acceptance`（仅历史/兼容数据：验收房间不再有 UI 入口或 tab，旧 `/leaders/:id/acceptance` 链接重定向到 `/leaders/:id/direct`）。消息与卡片都落在房间时间线（**cards-as-messages**）；已取消独立 `todos` 域/表。
- **Boss 以 CoS 名义在团队房间说话（3-T6）**：Boss 在 `leader` / `office` 房间的消息以 CoS 身份写入（`AuthorID`/`AuthorKind` 为 CoS，顶层 durable `bossAuthored` 标记）；无显式 @ 默认 @Leader（只送 Leader，不广播全部 Niuma），显式 @ 只送被 @ 成员，thread 回复按 T2 参与规则投递。Boss 与 CoS 的视图/notice/投递可识别「Boss 说的」；Leader/Niuma 的所有消息视图、请求/裁决投影、冲突错误与投递信封都剥离 `bossAuthored` / Boss 身份（Boss 的 `decidedBy` 改写为实际 CoS 身份），团队看不到任何 Boss 痕迹。CoS 未创建时回到 3-T6 前 legacy Boss 规则（`IsBossMember` 校验与路由语义），不把 Boss 消息投给 office 里的 Niuma。
- **issue/task/验收**：issue 是工作对象；task 可依赖、可分配；acceptance 为验收门，issue 只能通过验收关闭（不是改终态）。验收、裁决、审批以卡片消息呈现。Boss 验收闭环在 `/acceptances` 队列（`POST /api/v1/acceptances/{id}/approve|reject|supersede`，approve 不需要验收房间/leader 成员行）；旧验收房间行只留作历史/审计。
- **issue owner 生命周期与 in-flight 保护**：issue 的 owner 仍以 `issues.owner_agent_id` 为唯一事实（无新表）；读路径派生 `ownerStatus`（active/left/archived/none）、`ownerName`、`inFlight`（**仅**当存在 `in_progress` 任务；无任务或仅 backlog/blocked/done/cancelled 时为 false）、`ownerRunning`（owner agent 当前是否 running；仅展示/审计信息，**不参与** in-flight 判定、不触发 guard、不锁定归属）与 in-flight 任务明细。leader/cos 通过 MCP `issue_owner` 完成 `claim`/`transfer`/`release`：**非 in-flight** 时任意 leader 或 cos 均可改 owner（leader `claim` 仅归自己，可 `transfer` 给 active 未归档 leader / `release`；含其他 active leader 的 owner、无主、旧 owner `left`/`archived`）；in-flight 且 owner 是另一位 active leader 时仅 owner 本人（`release`/`transfer`）或 Boss 通过 `POST /api/v1/issues/{id}/owner` 显式覆盖（必填 reason/scope、写审计、不发放绕过 token）；非 owner 的 leader/cos 对 7 个受 guard 的 MCP 工具（`issue_owner` / `issue_update` / `task_*`）的调用被拒并给出可执行错误（白板写入不在 guard 范围；owner 本人与其授权 niuma 仍可工作）。`issue_update` 不能改 owner（原始参数含 `ownerAgentId`/`owner_agent_id` → `BAD_ARG`，提示用 `issue_owner` 或 Boss 覆盖）；不得为绕过归属/in-flight 规则新建重复替换 issue 或 cancel 原单。`GET /api/v1/issues/{id}/owner/audits` 可读归属审计。
- **会议**：request → confirm → 进行中 → close；会议有 board / chat；成员经 `meeting_participants` 管理。
- **Site**：`agent_sites` 记录 agent 当前所在房间/presence；`site=currentRoomId` 影响投递边界；boss 可签发/切换 site。**Office 例外**：niuma 在 office 发言（如 `mentions=[]` 的 Handback）必须投递给该 office 的 leader，即使 leader 当前 site 在其他房间；不移动 leader site、不新增成员、不扩散到非 office 房间或无关成员（见 [collaboration.md](collaboration.md)）。
- **Knowledge**：
  - `knowledge/agents/<agentId>/`：个人自由文档（owner 读写；boss 可读）；
  - `knowledge/boss/`：boss 偏好/知识；**leader + cos 可读/写/删；niuma 不可**；
  - `projects/<projectId>/knowledge/`：项目知识（markdown + FTS 索引 `kb_*`）；
  - issue 白板：`projects/<projectId>/issues/<issueId>/board/<pageId>.md`（`page_*`/`block_*`/`board_*` 工具）。
  - 自由文档不建 DB 索引（`knowledge_search` 文件遍历）；项目知识优先 `kb_search`。写入有大小上限、路径校验（禁止 `..`/绝对路径/符号链接逃逸）。
- **Skills 与 Persona**：`skills` 表存内置与自建 skill；`persona_templates` 存 5 个内置 + boss 自建模板（内置只读）；agent 配置可存 `personaTemplateId` 来源。详见 [collaboration.md](collaboration.md)。

## 4. MCP 与工具

- Hub 内置一个 MCP HTTP endpoint（不是独立进程），**70 个工具**按 actor 权限过滤/校验；工具覆盖 room 读写、成员查询与回复、agent 管理、worker（niuma）管理、task/issue/acceptance、issue ownership（`issue_owner`）、knowledge/kb/board、meeting、skill、settings、audit/notice 等。
- Agent token（`agb_...` 风格）由平台在创建 agent 时生成并注入 runtime 环境变量；token 不进日志/config/自动 git。工具调用按 actor 身份鉴权，参数不信任调用方伪造 actor。
- 主要工具族示例：`whoami`、`room_members`、`room_say`/`room_read`/`room_enter`、`agent_*`、`worker_*`、`task_*`、`issue_*`、`acceptance_submit`、`knowledge_*`、`kb_*`、`page_*`/`block_*`、`meeting_*`、`skill_*`、`settings_*`、`project_*`。
- **房间成员可见性**：MCP `room_members`（可选 `roomId`，默认调用方当前房间；仅房间成员可查，未知房间 `NOT_FOUND`、非成员 `FORBIDDEN`；只读、不写审计）与 `whoami.currentRoomMembers` 返回同一紧凑成员视图：`role`、`displayName`、`joinedAt`，agent 成员另含 `agentId` 与 `status`（agent 生命周期状态，如 `idle`/`running`/`stopped`/`error`/`archived`；归档成员的 `room_members` 行保留并显示 `archived`，缺失 agent 记录的遗留行显示 `left`；boss 行无 `agentId`/`status`）。顺序固定为 `joinedAt`→角色（boss/leader/cos/niuma）→`agentId`→`displayName`→`status`；不返回 token、session、config 等。两成员视图共用 **4KB/100 行**内联预算（普通房间保持内联、`whoami` 旧字段向后兼容）；其他 MCP 结果仍为 1KB/100 行，超限按既有策略写节点本地 tmp 并返回 envelope。
- DSH 由 Hub 的 Unix socket + DSH Host 插件连接；其他 runtime 通过 Node driver 启动并注入 MCP 配置。

## 5. 投递、节点与恢复

- 所有 agent 只经 Hub；消息入 room 后形成 delivery，经 NodeBroker 下发；支持 SSE 事件、pending/dispatched/failed 状态、重试、离线 pending/replay/ack、`deliveries.seq` 与 `UNIQUE(agent_id, seq)`；Node 维护 `lastAppliedSeq`。回压（`QUEUE_FULL`）或可重试传输失败留下的 pending 由 Hub 有界退避自动重投（runtime turn 结束/idle 事件加速），不依赖节点重连。
- Node 注册：`node` 子命令 + 一次性 join token；Hello/snapshot 对齐；revoke 后拒绝继续执行；节点与 agent 有 ownership/放置校验。
- **构建兼容与节点自更新（M14）**：`internal/version/compat.go` 声明 Hub 兼容的 Node 构建范围（当前 `>=1.0.1 <1.1.0`，同构建标签视为兼容）；不兼容节点仍可连接但禁止创建/启动新 agent（`NODE_VERSION_INCOMPATIBLE`）。Hub 从 `<data>/node-dist/<version>/`（manifest + 各平台二进制）托管 Node 产物，boss 通过 `POST /api/v1/nodes/{id}/update` 下发 `node.update`；Node 用自身 token 从 `GET /api/v1/node-dist/{version}/{platform}` 下载、校验 sha256/size、原子替换并 `syscall.Exec` 原地更新（旧节点需手工升级一次）。
- 单实例：启动时 `<data>/.lock` flock；同一数据目录不允许两个 Hub 同时运行。
- 自动 git：覆盖文件型数据（`config.toml`、知识库、白板、issue/验收更新等）；DB/logs/tmp/agents token 文件/obs 不进 git。**没有备份功能**；文件可用 `git checkout` 回退。

## 6. 安全、权限与观测

- 默认本地监听；公网访问需经反代 + HTTPS。v1 生产部署已用 Caddy + Let's Encrypt（`43-153-79-19.sslip.io`）；不要直接暴露 127.0.0.1 端口。
- Boss 登录使用一次性显示 token（浏览器 localStorage，跨标签页/重启保留）；设置页可轮换。**当前没有 CLI 找回/重置 token**。
- 人工权限通过 boss 身份/agent 角色校验；cos / leader / niuma 的权限与知识边界见 [collaboration.md](collaboration.md)。运行时隔离（per-agent HOME/XDG、workspace、凭据只走 env/0600）见 [runtime-integration-standard.md](runtime-integration-standard.md)。
- **日志/观测**：`<data>/logs/hub.log`（JSON、轮转、脱敏）、turn records、`<data>/obs/traces.jsonl` / `metrics.jsonl`、`/api/v1/meta`（schema、数据路径、runtime 检测）；完整 OTel 后端尚未落地（以结构化日志 + DB 状态为准）。

## 7. 与旧文档的关系

历史设计/验收、CR 变更、早期 `mvp/` 与评测归档已移出当前工作树（git 历史可查，见 [history.md](history.md)）。本文与 [collaboration.md](collaboration.md)、[runtime.md](runtime.md) 是当前态摘要。
