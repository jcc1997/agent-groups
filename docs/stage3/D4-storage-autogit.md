# D4 存储与自动 git


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录。

> **CR-003 / M7 目标增量（2026-12-15；2026-12-16 验收通过）**：§1–§8 是 v1–v6 as-built 历史；**§9 是 M7 target**（`agent_sites`、room kinds `boss|leader|office|meeting|acceptance`、`meetings`+`meeting_participants`、删除 `boss_memories`、审计 delegatedBy、知识目录、白板归项目）。**`boss_memories` 在 v1 目标中会被删除，不再是目标 schema**；`subscriptions`（as-built activeRoom 指针）由 `agent_sites` 取代。凡与 §9 冲突以 §9 为准。详见 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)、[D3 §13](D3-tools-api-contracts.md)。


- 版本：v0.8（CR-003 / M7 目标 2026-12-15；2026-12-16 验收通过；正文 v0.6 已通过 2026-12-08）
- 日期：2026-12-07
- 输入：D1/D2/D3；ADR-0004（SQLite）、ADR-0010（自动 git、不做备份）
- 范围：数据目录布局、SQLite schema v1 / DDL、FTS5 索引、迁移机制、自动 git 规则、tmp 输出目录清理
- 不在本篇：具体 Go 驱动性能基准（S1 已验证 pure-Go 可跑，Stage 4 选型）
- v0.2 修订：去掉 jobs / artifacts / approvals 表；messages 增加 `kind` + `data`（卡片消息）；大输出改为 agent cwd 下 tmp 目录（不建表）；acceptances.id = 验收卡消息 id。
- v0.3 修订：恢复容器/镜像/exec 的**领域状态表**（`images` / `containers` / `container_execs`，async 工具的状态存放处，不是通用 job 表）；messages 增加 decision 唯一约束。
- v0.4 修订：repo 类工具全部移出 v1（不改表结构）；`tasks` 增加 `branch` / `mr_url` 字段（Stage 1 任务展示需要，agent 自己填）。
- v0.5 修订：加 `notices` 表（agent inbox：平台→agent 跨房间通知，不占房间 seq/水位，delivery 合并推送）。
- v0.6 修订（boss review）：**删 5 张表**——`settings`（并入 `config.toml`）、`boards` / `board_pages` / `board_blocks`（白板内容真源是 markdown，不再建索引表）、`kb_docs`（知识库文档元数据从文件派生）；`kb_fts` 改为普通 FTS5 派生索引（存 path + 正文副本，`kb_index` 重建）。
- v0.7 修订（M0 实现）：`access_tokens` 增加 `kind`（boss/agent）与 `agent_id`（agent token 绑定 agent），用于区分 boss API 与 MCP 鉴权。
- **v0.8 修订（CR-003，2026-12-15；2026-12-16 验收通过）**：见 §9——`agent_sites`；room kinds/成员；meeting participants 取代 `leader_id`；drop `boss_memories`；无新 memory/open-item 表；`knowledge/agents/<id>`/`knowledge/boss`；白板目标归项目下；audit delegatedBy/source；migration v7。

## 1. 数据目录布局

> 以下为 v6 as-built 布局（历史）。CR-003 target 新增 `knowledge/` 并把白板归项目下，见 §9.1。

```text
~/.agent-groups/                    # 数据根（AG_HOME 可覆盖）
├─ config.toml                      # 实例配置 + UI 设置（唯一真源；0600；进 git）
├─ hub.db                           # SQLite（WAL；*.db/-wal/-shm 不进 git）
├─ meta.json                        # 数据格式版本/实例 id（可选，最终以 DB meta 表为准）
├─ agents/
│  └─ <agentId>/
│     ├─ dsh-home/                  # DSH 独立 HOME（仅 DSH agent）
│     ├─ work/                      # runtime cwd（或项目 worktree 下的 .agent-groups/tmp）
│     │  └─ .agent-groups/
│     │     └─ tmp/<tool>-<ts>/     # 平台工具大输出（agent 原生工具读；不进 git）
│     ├─ host.log / plugin.jsonl    # 运行日志（不进 git）
│     └─ agent.json                 # 身份/配置快照（不进 git）
├─ projects/
│  └─ <projectId>/
│     ├─ project.json               # 项目元数据快照
│     └─ knowledge/                 # 知识库 markdown（进 git）
├─ boards/
│  └─ <requirementId>/              # 需求白板 markdown（进 git）
├─ workspaces/
│  └─ <projectId>/                  # 项目 git 仓库 + agent worktrees（不进 git）
└─ logs/                            # 平台日志（不进 git）
```

规则：
- **DB 是元数据唯一真源**；文件系统放内容（知识库、白板、仓库、日志、平台工具的大输出 tmp 目录）；
- 数据目录 0700；config/token 0600；
- 自动 git 只覆盖**文件型数据**（`projects/`、`boards/`、`config.toml` 等），DB/workspaces/logs/agents 全部 ignore（ADR-0010）；
- agent 的 tmp 输出目录跟随其 runtime cwd（`<cwd>/.agent-groups/tmp/`）；hub 在 workspace 的 `.git/info/exclude` 写入 `.agent-groups/`（只影响本地，不产生提交），后台按 7 天 / 单 agent 200MB 清理。

## 2. SQLite 设计

### 2.1 连接与 PRAGMA

- 单写者（hub 进程）+ 多读（same process；WAL）；
- `PRAGMA journal_mode=WAL`、`synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=5000`；
- 写事务尽量短；避免长事务持锁；
- 驱动：Go 首版用 pure-Go（`modernc.org/sqlite`，S1 已验证），Stage 4 视性能决定是否换 cgo。

### 2.2 schema v1（DDL）

> **as-built 历史 DDL（v1–v6）**。CR-003 target 见 §9：`boss_memories` 将被 drop、`subscriptions` 被 `agent_sites` 取代、`meetings` 重建为 creator+participants、room kind 改为五类；不要把本节视为 M7 目标 schema。

> 只列 v1 核心表；字段命名 snake_case；时间统一 ISO-8601 UTC 字符串；一般 id 为前缀 + 时间 + 随机；**`agents.id` 例外：直接使用 slug（形容词 + 人名，如 `brave-alice`），展示名另存 `agents.name`（如 `Brave Alice`）**。所有表带 `created_at`，可变表带 `updated_at`。

```sql
-- ===== 平台 =====
CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
-- meta 关键项: data_format_version, app_version, adapter_protocol_version, schema_version
-- 注：实例配置 + UI 设置在 config.toml（文件，进 git），DB 不存 settings 表。

CREATE TABLE access_tokens (
  id         TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,   -- 只存哈希（SHA-256）
  kind       TEXT NOT NULL,          -- boss|agent
  agent_id   TEXT,                   -- kind=agent 时绑定 agent
  created_at TEXT NOT NULL,
  revoked_at TEXT,
  rotated_from TEXT
);

-- ===== work: project / requirement / task =====
CREATE TABLE projects (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL DEFAULT 'active',   -- active|archived
  container_config TEXT NOT NULL DEFAULT '{}',  -- JSON: dockerfile/context/ports/cpus/memory（容器默认值）
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  archived_at TEXT
);

CREATE TABLE requirements (
  id              TEXT PRIMARY KEY,
  project_id      TEXT NOT NULL REFERENCES projects(id),
  title           TEXT NOT NULL,
  goal            TEXT NOT NULL DEFAULT '',
  acceptance      TEXT NOT NULL DEFAULT '',
  constraints     TEXT NOT NULL DEFAULT '',
  owner_agent_id  TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'open',  -- draft|open|accepting|accepted|rejected|closed|cancelled
  acceptance_round INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  closed_at       TEXT
);
CREATE INDEX idx_requirements_project ON requirements(project_id, status);

CREATE TABLE tasks (
  id              TEXT PRIMARY KEY,
  requirement_id  TEXT NOT NULL REFERENCES requirements(id),
  title           TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL DEFAULT 'backlog', -- backlog|in_progress|blocked|done|cancelled
  owner_agent_id  TEXT,
  branch          TEXT NOT NULL DEFAULT '',       -- 任务分支（Stage 1 展示；agent 填）
  mr_url          TEXT NOT NULL DEFAULT '',       -- MR 链接（Stage 1 展示；agent 填）
  depends_on      TEXT NOT NULL DEFAULT '[]',     -- JSON array of task ids
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL
);
CREATE INDEX idx_tasks_requirement ON tasks(requirement_id, status);

CREATE TABLE task_notes (
  id         TEXT PRIMARY KEY,
  task_id    TEXT NOT NULL REFERENCES tasks(id),
  author_id  TEXT NOT NULL,
  text       TEXT NOT NULL,
  created_at TEXT NOT NULL
);

-- ===== rooms: room / member / message / thread / cursor =====
CREATE TABLE rooms (
  id             TEXT PRIMARY KEY,
  kind           TEXT NOT NULL,                 -- as-built: direct|meeting|acceptance|work；target: boss|leader|office|meeting|acceptance (§9.3)
  title          TEXT NOT NULL DEFAULT '',
  requirement_id TEXT,
  status         TEXT NOT NULL DEFAULT 'open',  -- open|closing|closed
  created_at     TEXT NOT NULL,
  closed_at      TEXT
);

CREATE TABLE room_members (
  id          TEXT PRIMARY KEY,
  room_id     TEXT NOT NULL REFERENCES rooms(id),
  agent_id    TEXT,
  role        TEXT NOT NULL,                    -- boss|leader|niuma
  display_name TEXT NOT NULL,
  joined_at   TEXT NOT NULL
);
CREATE INDEX idx_room_members_room ON room_members(room_id);

CREATE TABLE messages (
  id             TEXT PRIMARY KEY,
  room_id        TEXT NOT NULL REFERENCES rooms(id),
  thread_root_id TEXT,                          -- 线程层消息的根消息 id
  seq            INTEGER NOT NULL,              -- 房间层/线程层各自单调
  author_id      TEXT NOT NULL,
  author_kind    TEXT NOT NULL,                 -- boss|leader|niuma|system
  text           TEXT NOT NULL,
  kind           TEXT NOT NULL DEFAULT 'text',  -- text|notice|approval_request|acceptance|decision
  data           TEXT NOT NULL DEFAULT '{}',    -- JSON：卡片载荷（审批/裁决/验收证据）
  mentions       TEXT NOT NULL DEFAULT '[]',    -- JSON
  reference      TEXT,                          -- 引用：decision → 审批/验收卡消息 id
  client_msg_id  TEXT,                          -- 幂等键（room_say 批次第 i 条用 <clientRequestId>#<i>）
  created_at     TEXT NOT NULL,
  UNIQUE(room_id, thread_root_id, seq),
  UNIQUE(client_msg_id)
);
CREATE INDEX idx_messages_room_seq ON messages(room_id, seq);
CREATE INDEX idx_messages_thread ON messages(thread_root_id, seq);
CREATE INDEX idx_messages_reference ON messages(reference);
CREATE UNIQUE INDEX idx_messages_decision_ref ON messages(reference) WHERE kind = 'decision';

CREATE TABLE threads (
  id              TEXT PRIMARY KEY,
  room_id         TEXT NOT NULL REFERENCES rooms(id),
  root_message_id TEXT NOT NULL UNIQUE REFERENCES messages(id),
  created_at      TEXT NOT NULL
);

CREATE TABLE thread_followers (
  thread_id TEXT NOT NULL REFERENCES threads(id),
  member_id TEXT NOT NULL,
  PRIMARY KEY(thread_id, member_id)
);

CREATE TABLE cursors (
  member_id TEXT NOT NULL,
  scope     TEXT NOT NULL,                      -- room:<id> | thread:<id>
  last_seq  INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(member_id, scope)
);

-- ===== delivery =====
-- as-built：room_enter 的 activeRoom 指针；CR-003 target 由 agent_sites 取代（§9.2），subscriptions 退役
CREATE TABLE subscriptions (
  agent_id     TEXT PRIMARY KEY,
  member_id    TEXT NOT NULL,
  room_id      TEXT NOT NULL,
  state        TEXT NOT NULL,                   -- idle|catchingUp|pushing
  epoch        INTEGER NOT NULL DEFAULT 0,
  previous_room_id   TEXT,
  previous_member_id TEXT,
  entered_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL
);

CREATE TABLE deliveries (
  id             TEXT PRIMARY KEY,
  agent_id       TEXT NOT NULL,
  room_id        TEXT NOT NULL,
  thread_root_id TEXT,
  message_ids    TEXT NOT NULL,                 -- JSON
  requested_mode TEXT NOT NULL,                 -- steer|followup
  applied_mode   TEXT,
  degraded       INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL,                 -- queued|sent|applied|failed
  attempts       INTEGER NOT NULL DEFAULT 0,
  last_error     TEXT,
  created_at     TEXT NOT NULL
);
CREATE INDEX idx_deliveries_agent ON deliveries(agent_id, status);

-- agent inbox：平台→agent 的跨房间通知（不占房间 seq/水位；delivery 把 pending 合并推送）
CREATE TABLE notices (
  id           TEXT PRIMARY KEY,
  agent_id     TEXT NOT NULL,
  kind         TEXT NOT NULL,                    -- room.invited|room.mentioned|task.assigned|approval.request|approval.resolved…
  payload      TEXT NOT NULL DEFAULT '{}',       -- JSON
  priority     INTEGER NOT NULL DEFAULT 0,
  status       TEXT NOT NULL DEFAULT 'pending',  -- pending|delivered
  created_at   TEXT NOT NULL,
  delivered_at TEXT
);
CREATE INDEX idx_notices_agent ON notices(agent_id, status, priority, created_at);

-- ===== todos / meeting / acceptance（审批/知会/裁决是 messages，不单独建表） =====
CREATE TABLE todos (
  id          TEXT PRIMARY KEY,
  leader_id   TEXT NOT NULL,
  kind        TEXT NOT NULL,                    -- meeting|approval|acceptance
  title       TEXT NOT NULL,
  ref_id      TEXT,                             -- 卡片消息 id（approval/acceptance）或会议 id
  context     TEXT NOT NULL DEFAULT '{}',       -- JSON 直达上下文
  status      TEXT NOT NULL DEFAULT 'pending',  -- pending|done
  created_at  TEXT NOT NULL,
  resolved_at TEXT
);
CREATE INDEX idx_todos_leader ON todos(leader_id, status);

-- as-built 单 leader 会议；CR-003 target 重建为 meetings + meeting_participants（§9.4），去 leader_id
CREATE TABLE meetings (
  id             TEXT PRIMARY KEY,
  room_id        TEXT NOT NULL,
  leader_id      TEXT NOT NULL,
  requirement_id TEXT,
  title          TEXT NOT NULL,
  status         TEXT NOT NULL DEFAULT 'open',
  created_at     TEXT NOT NULL,
  closed_at      TEXT
);

CREATE TABLE acceptances (
  id              TEXT PRIMARY KEY,             -- = 验收卡消息 id（messages.id）
  requirement_id  TEXT NOT NULL,
  leader_id       TEXT NOT NULL,
  room_id         TEXT,
  summary         TEXT NOT NULL DEFAULT '',
  branch          TEXT NOT NULL DEFAULT '',
  evidence        TEXT NOT NULL DEFAULT '[]',   -- JSON
  round           INTEGER NOT NULL DEFAULT 1,
  status          TEXT NOT NULL DEFAULT 'submitted', -- submitted|accepted|rejected
  created_at      TEXT NOT NULL,
  resolved_at     TEXT
);

-- ===== agents =====
CREATE TABLE agents (
  id           TEXT PRIMARY KEY,
  role         TEXT NOT NULL,                   -- leader|niuma
  name         TEXT NOT NULL,
  leader_id    TEXT,                            -- niuma 所属 leader
  status       TEXT NOT NULL DEFAULT 'created', -- created|starting|idle|running|stalled|stopped|error|archived
  runtime      TEXT NOT NULL,                   -- dsh|codex|claude|pi
  model        TEXT,
  session_id   TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  archived_at  TEXT
);
CREATE INDEX idx_agents_leader ON agents(leader_id, status);

CREATE TABLE agent_configs (
  agent_id   TEXT PRIMARY KEY REFERENCES agents(id),
  config     TEXT NOT NULL,                     -- JSON（runtime/model/role/skills/tools/permissions…）
  version    INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL
);

CREATE TABLE agent_config_audits (
  id         TEXT PRIMARY KEY,
  agent_id   TEXT NOT NULL,
  changed_by TEXT NOT NULL,
  before     TEXT NOT NULL,
  after      TEXT NOT NULL,
  created_at TEXT NOT NULL
);

-- ===== knowledge / memory =====
-- 文档元数据（路径/标题/更新时间）从文件系统派生，不建 kb_docs 表；
-- kb_fts 是派生索引（存 path + 正文副本），内容真源是 projects/<id>/knowledge/** 下的 markdown。
CREATE VIRTUAL TABLE kb_fts USING fts5(
  text, path UNINDEXED, project_id UNINDEXED,
  tokenize = 'trigram'
);

-- as-built only：CR-003 M7 DROP 本表，改用 knowledge/boss/ 自由文档（§9.5）；不是 v1 目标
CREATE TABLE boss_memories (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL,
  category      TEXT NOT NULL DEFAULT '',
  text          TEXT NOT NULL,
  status        TEXT NOT NULL DEFAULT 'active', -- active|superseded
  supersedes_id TEXT,
  evidence      TEXT,
  importance    INTEGER NOT NULL DEFAULT 0,
  updated_by    TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE INDEX idx_boss_memories_project ON boss_memories(project_id, updated_at);

-- ===== whiteboard（内容在文件，无 DB 表） =====
-- 白板 = boards/<requirementId>/*.md（进 git）；页、块、^id 都在 markdown 里，
-- 读时解析、写时由 hub 单进程 mutex 序列化；跨页引用校验解析目标页。

-- ===== workspace: images / containers / execs（async 工具状态；不是通用 job 表） =====
CREATE TABLE images (
  id           TEXT PRIMARY KEY,
  project_id   TEXT NOT NULL,
  tag          TEXT NOT NULL,
  dockerfile   TEXT NOT NULL DEFAULT 'Dockerfile',
  context_path TEXT NOT NULL,
  ref          TEXT,
  status       TEXT NOT NULL DEFAULT 'building', -- building|ready|failed
  error        TEXT,
  log_path     TEXT,                             -- 构建日志 artifact（tmp 目录，可空）
  created_at   TEXT NOT NULL,
  built_at     TEXT
);
CREATE INDEX idx_images_project ON images(project_id, created_at);

CREATE TABLE containers (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL,
  image_id    TEXT NOT NULL REFERENCES images(id),
  name        TEXT,
  mode        TEXT NOT NULL,                     -- mount|clone
  ref         TEXT,
  status      TEXT NOT NULL DEFAULT 'created',   -- created|running|stopped|exited|removed|failed
  ports       TEXT NOT NULL DEFAULT '[]',        -- JSON
  created_by  TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE INDEX idx_containers_project ON containers(project_id, status);

CREATE TABLE container_execs (
  id           TEXT PRIMARY KEY,
  container_id TEXT NOT NULL REFERENCES containers(id),
  agent_id     TEXT NOT NULL,
  command      TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'running',  -- running|succeeded|failed|unknown
  exit_code    INTEGER,
  output_path  TEXT,                             -- 大输出 tmp 目录；小输出内联在 container_logs 返回
  error        TEXT,
  created_at   TEXT NOT NULL,
  finished_at  TEXT
);
CREATE INDEX idx_container_execs ON container_execs(container_id, created_at);

-- ===== 无 jobs / artifacts 表 =====
-- v0.3：取消通用 job 概念（没有 jobs 表、job_* 工具）；async 工具（image_build / container_exec）
-- 的状态存放于上面的领域表，查询走 image_list / container_logs。
-- 大输出是 agent cwd 下的 tmp 目录（文件系统，不建表，按 mtime 清理）。
-- 审批/知会/裁决是 messages（kind + data），不单独建表。

-- ===== 审计/事件 =====
-- target 增加 delegated_by / source_room_id / source_message_id（§9.6）
CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id   TEXT NOT NULL,
  action     TEXT NOT NULL,
  target     TEXT,
  detail     TEXT NOT NULL DEFAULT '{}',
  trace_id   TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_audit_actor ON audit_log(actor_id, created_at);

CREATE TABLE outbox (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  type        TEXT NOT NULL,
  payload     TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  processed_at TEXT
);
```

### 2.3 迁移机制

> CR-003 迁移 v7 目标步骤见 §9.7；Stage 4 未发布，不承诺兼容旧 room/meeting 形状（仍 append-only + 事务 + `.bak`）。

- 迁移列表 append-only（Go slice），每条带 `version/name/up`；
- `PRAGMA user_version` 记录当前版本；新库顺序执行，老库只跑后续；
- 每条迁移在**事务**内执行，失败回滚且不推进版本；
- 只允许加表/加列/加索引；破坏性变更必须新表 + 数据搬迁 + 显式工具；
- 启动时 `user_version > 代码支持` → 拒绝启动并提示升级二进制；
- 迁移前自动 git commit（保障文件型数据）＋ DB 文件快照（本地 `.bak`，非 git）作为回滚兜底（ADR-0010 无备份，这是升级安全的临时文件，不当备份功能）。

### 2.4 FTS5（知识库检索）

> CR-003 后 `kb_fts` 仍只索引项目 `projects/<id>/knowledge/**`；`knowledge/agents` 与 `knowledge/boss` 自由文档不建 FTS（§9.5）。

- `kb_fts`（trigram）是**派生索引**：`kb_index` 扫描 `projects/<id>/knowledge/**`，事务内 `DELETE` + 批量 `INSERT`（path + 正文）；正文是派生副本，可随时重建；
- 不使用 external content / 触发器（内容真源在文件，不在表）；
- 2 字查询（trigram 不命中）用 `LIKE` 兜底（MVP 已验证：10k 规模 p95 0.79ms）；
- 一致性检查：`integrity-check(rank=1)`（MVP 结论）；收尾 `optimize` + checkpoint；
- 文档列表/标题/更新时间从文件系统派生（不建 `kb_docs`）。

## 3. 自动 git（ADR-0010）

### 3.1 规则

- 平台维护 `~/.agent-groups/.git`；**无 remote，不上传**；
- 触发：配置保存、知识库/白板文件写入、需求创建/关闭、验收通过/打回、引导完成、每日兜底快照；
- 防抖 5–10s；同一分钟内合并；写盘顺序：先落文件 → 再 commit；
- 失败不阻塞业务：只记日志/设置页提示；不无限重试；
- 恢复：用户自行 `git checkout`（平台不提供 restore 命令）；
- DB 不进 git（`*.db` / `*.db-wal` / `*.db-shm`），git 只版本化文件型数据。

### 3.2 ignore

```gitignore
*.db
*.db-wal
*.db-shm
*.db.bak
*.lock
logs/
workspaces/
agents/
tmp/
cache/
.DS_Store
```

说明：`agents/`（含 dsh-home、work 及 work 下 `.agent-groups/tmp/`）与 `workspaces/` 不进 git；知识库/白板/配置进 git。

### 3.3 commit 约定

- message：`auto: <触发类型> <摘要>`，例如 `auto: kb-write knowledge/decisions/x.md`；
- 提交作者固定为平台（`Agent Groups <local>`）；
- 仓库体积：定期 `git gc --auto`；DB 排除后主要增长来自知识库/白板，正常可控。

### 3.4 与升级/迁移的关系

- 升级前：先自动 commit（文件型数据）；
- DB 迁移失败：回滚事务 + 保留旧 DB；文件型数据可 `git checkout` 回退；
- 不提供自动备份 / 恢复向导（ADR-0010）。

## 4. 持久化边界

| 数据 | 存储 | 进 git |
|---|---|---|
| 项目/需求/任务/房间/消息（含卡片）/待办/验收/agent 状态与配置/容器与镜像状态/通知 inbox | SQLite | 否 |
| 知识库 markdown | `projects/<id>/knowledge/**` | **是**（`kb_fts` 为派生索引，在 DB） |
| 需求白板 markdown（页/块/`^id`） | `boards/<requirementId>/*.md` | **是** |
| 实例配置 + UI 设置 | `config.toml` | **是** |
| 工作区仓库/worktree | `workspaces/` | 否（各自 git 管） |
| agent 运行时目录/tmp 输出 | `agents/`、workspace 下 `.agent-groups/` | 否 |
| 日志 | `logs/` | 否 |

## 5. 风险 / 评审记录

1. **单 DB + 文件型数据**的边界是否 OK（知识库/白板走文件、其余走 DB）；
2. **FTS5 派生索引**：v1 用普通 FTS5（存正文副本，`kb_index` 重建最简单）；contentless 更省空间但重建/删除更绕，Stage 4 视体积决定；
3. **DB 与自动 git 的解耦**：DB 不回滚，迁移失败只靠事务 + `.bak` 临时文件，是否接受；
4. **tmp 输出目录清理**（7 天/单 agent 200MB）与 workspace `.git/info/exclude` 写入需要 Stage 4 压测/验证（workspace 非 git 仓库时跳过并提示）；
5. **白板/知识库无 DB 索引表**：白板读写 = 解析 markdown + 单进程 mutex，知识库文档列表 = 扫文件；规模小可接受，Stage 4 压测板子/文档数量上限；
6. **冷启动/并发写**：单写者模型是否足够（消息/卡片/待办写入频率高；「落裁决消息 + 关待办 + 投递入队」需要明确事务边界）。
7. **async 状态的重启语义**：hub 重启时 `images.status=building` / `container_execs.status=running` 的收尾处理（标 failed/unknown 并提示重试）；孤儿 docker 进程/容器的清理策略需 Stage 4 验证。
8. **inbox 合并推送**：notices 的 flush 时机（会议中攒着 / 空闲合并）沿用 MVP 规则，需 Stage 4 在 4 runtime 下验证；notices 表量小，随 DB 保留。
9. **config.toml 写入**：UI 修改会整文件重写（手工注释/格式可能丢失）；用 tmp+rename 原子写，手工编辑与 UI 并发冲突按 last-write-wins，auto-git 历史兜底。

## 6. As-built 增补（Stage 4 整改，2026-12-10）

- **迁移 v3（append-only）**：`projects` 增加 `repo_url`、`default_branch`（外部仓库克隆/初始分支）。
- **workspaces 布局**：`<data>/workspaces/<projectId>/repo`（git clone 或 init+README 初始 commit）、`wt/<agentId>`（`git worktree add -b agent/<agentId>`，一 agent 一 worktree）；archive 清理 worktree；不进 git（沿用 ignore）。
- **config 新增**：`[delivery] window_ms=1000 / batch_limit=20 / retry_max=3 / retry_backoff_ms=200`；`[tmp] retention_days=7 / max_per_agent_mb=200`；`[obs]` 增加 log/turn/trace/metrics 路径声明（见 D5）。
- **自动 git**：每日 snapshot（`auto: daily snapshot`）+ `git gc --auto`；ignore 补 `*.sock`（hub.sock）；迁移前 checkpoint 保留；扫描体积策略沿用 500MB 目录上限外的清理由 maintenance 处理。
- **迁移安全**：迁移前 WAL checkpoint + `hub.db.bak`（0600、不进 git、失败仅 warn）。
- **清理**：启动 + 每小时清理 agent tmp（7 天/单 agent 200MB）、`logs/`、`obs/` 过期文件。
- **FTS5 新鲜度**：kb_write/kb_delete 触发增量索引（整改项，待 B6 X7 完成后生效）。


## 7. 整改收尾 As-built（2026-12-10，commit c68ef0d 前后）

### 7.1 保留表（X6 裁定）

以下表保留为 **reserved**（无代码路径，不做删除迁移；避免破坏 append-only 迁移与历史数据）：
- `threads`、`thread_followers`：线程跟随/未读投影未实现（threads 由消息 `thread_root_id` 字段实际承载）；
- `outbox`：进程内事件即可满足当前需求（重启不补发），保留备用；
- `meta`：数据格式版本标记预留；
- `closing` 状态：房间/需求关闭用 `closed_at`/`status=closed` 表达，保留枚举占位。

在用表（不 reserved）：`subscriptions`（room_enter 活跃房间；**M7 target 退役 → `agent_sites`，§9.2**）、`task_notes`（task_note）、`agent_config_audits`（配置审计/回滚）。

### 7.2 FTS5 增量（X7）

- `kb_write` 成功后：读文件 → `KBIndexUpsert`（按 project+path 先删后插 `kb_fts`）；
- `kb_delete` 成功后：`KBIndexDelete`；
- 索引失败只 Warn，不影响工具结果；`kb_index` 仍保留作为全量重建兜底。

### 7.3 白板格式与原子性（X8）

- 页文件格式固定：首行 `# 标题`（可选）；每块以 `^<blockId>` 行开始，块内一行或多行正文，**空行结束块**（块内不能有空行）；跨页引用 `((pageId#blockId))`；
- `requirement_create` 现在自动创建 `boards/<requirementId>/main.md`（空块占位，Warn 不阻塞）；
- `block_move` 跨页移动：若该块被其他页引用 → `409 CONFLICT` + hint；两文件写入采用"先写目标、失败回滚目标原文件"的 best-effort 原子（非 DB 事务，文档化）。

### 7.4 配置审计/回滚（N16）

- `GET /api/v1/agents/{id}/config/audits?limit=`（默认 20，1..100，最新在前）；
- `POST /api/v1/agents/{id}/config/rollback {auditId, confirm:true}`：恢复该审计行的 `after` 快照，事务写入并追加新的审计行；`confirm!==true → 400`；跨 agent/不存在 → 404。

### 7.5 观测文件（B5）

- `obs/traces.jsonl`、`obs/metrics.jsonl`、`logs/turns/<agentId>/<date>.jsonl`（见 D5 §12）；均为 0600、不进自动 git、按 retention 清理。

### 7.6 Skills 仓库 v4（2026-12-12）

- `schema_v4.sql` 新增 `skills` 表：`id,name,description,body,created_by,created_by_kind,default_selected,enabled,created_at,updated_at` + `idx_skills_created_by`；append-only，`LatestVersion=4`；
- fresh DB 到 v4 后从 `agents.BuiltinSkills`/`SkillContent` seed 8 条平台 skill（中文 name、原 slug id；默认选中 5 条）；对修复前已 seed 成 id 的平台行做幂等修复（只改 `created_by_kind='platform' AND name=id`，不覆盖 boss 改名）；
- 删除为硬删除，不级联 agent config；prompt 解析时跳过缺失/停用 id；
- 仓库 CRUD 写 `audit_log`（`skill.create|update|delete`），actor=boss 或 leader agent id；
- 迁移前 `.bak`/WAL checkpoint 逻辑不变；v1–v3 fixture 升级到 v4 后仍可读。

### 7.7 Agent 命名 As-built（2026-12-12）

- `agents.id` = slug（形容词 + 人名，`adjective-personname`，如 `brave-alice`；词库在 Go `internal/platform/names`，2026-12-15 起不再使用 compadre）；全局唯一、不可变，用于 URL/API/文件目录/外键；
- `agents.name` = 展示名（如 `Brave Alice`），可由人 PATCH 修改；创建时留空则从 slug 派生 title-case；secretary 的 `name` 默认 `Old Humpy`（role=`secretary` 单例；不因 name 变化生成新 id/实例）；
- 无 schema 变更；`id` 仍是主键，外键值自然变为 slug；旧测试数据已清空，不做旧 id 迁移。

### 7.8 Setup 状态 As-built（2026-12-13）

- config.toml 新增 `[onboarding] completed = false`；设置 PATCH 深合并持久化；无 DB schema 变更；
- 首次 setup 完成/跳过写 `onboarding.completed=true`；App boot 用 `/meta.onboardingCompleted` 判断是否强制进入 `/setup`（零数据但已完成时进入空 Leader 页）；
- 首个项目由 boss `POST /api/v1/projects` 创建，复用 `ensureProjectRepo` 与 `project.create` 审计；项目 id 仍 `proj_*`。

### 7.9 DSH 凭据继承（2026-12-13）

- 不新增 DB 表；本机 DSH 的 `.credentials.yaml` 在 agent 启动前复制到 `<data>/agents/<id>/dsh-home/.credentials.yaml`（0600）；
- `agents/` 已在数据目录 `.gitignore` 中，凭据不进入自动 git；不写 config.toml/日志；
- 默认 model/provider 来自本机 DSH profile 的 `agent-default-model`，只读解析，不修改用户 DSH 配置。

### 7.10 全局提示词覆盖（2026-12-14）

- config.toml `[prompts]` 收敛为 `role_leader / role_niuma`；空字符串回退内置通用职责；平台介绍产品固定；旧 5 字段废弃不自动迁移；
- agent config 的 `roleTemplate` 保留兼容读取，但不参与提示词；新 UI 不再写入；
- 详见 `stage4/remediation/prompt-skill-refactor.md`；
- PATCH `/settings` 深合并持久化；不新增 DB 表；
- `GET /meta.promptDefaults` 暴露内置文案供设置页编辑。


## 8. D8 增量：Node / placement / delivery seq（2026-12-15）

### 8.1 schema v5 已实现

```sql
CREATE TABLE nodes (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  version TEXT NOT NULL DEFAULT '',
  platform TEXT NOT NULL DEFAULT '',
  arch TEXT NOT NULL DEFAULT '',
  capabilities TEXT NOT NULL DEFAULT '{}',
  last_seen_at TEXT,
  created_at TEXT NOT NULL,
  revoked_at TEXT
);
CREATE TABLE node_join_tokens (
  token_hash TEXT PRIMARY KEY,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  used_at TEXT
);
ALTER TABLE agents ADD COLUMN node_id TEXT;  -- 当前 nullable；M6.3 对新 agent 必填
```

- `node_id` 暂不做旧行回填；Stage4 未发布；
- `node token` 只存 hash；join token 一次性/短过期；
- 不新增 repo/worktree/project_node_binding/run 表；
- 不兼容旧 workspace.Manager/repo 字段。

### 8.1.1 schema v6：移除容器能力（2026-12-15）

- `DROP TABLE container_execs; DROP TABLE containers; DROP TABLE images;`
- `ALTER TABLE projects DROP COLUMN container_config;`
- 迁移 append-only；fresh DB 先 v1 建表后在 v6 删除；最终 27 张普通表 + kb_fts；
- 当前 as-built 已无容器工具/镜像/容器表；旧 v1 结构仅保留在历史迁移中。

### 8.2 目标（M6.3–M6.5）

- `agents.node_id` 新 agent 必填，PATCH 仅启动前允许；
- `deliveries` 增加 per-agent `seq`、`status`（pending/dispatched/applied/failed）、`attempts/lastError`；
- Node 本地持久化 `lastAppliedSeq` + runtime session id；Hub `agents.session_id` 只是投影/恢复指针；
- Node 重启后按 `lastAppliedSeq` replay，不依赖 Hub transcript。


## 9. CR-003 / M7 目标 schema 与文件布局（2026-12-15；2026-12-16 验收通过）

> **Stage 5 M9 调整（2026-12-17，M9 已通过 boss 审阅）**：schema 当前为 **v9**（`schema_v9.sql` 新增 `persona_templates`：5 内置 Persona 模板；不新增表/列以外变更）；内置 skills 为 **6 个**（platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；默认 leader 5、secretary `managing-up`；`secretary-duty`/`boss-alignment`/`team-roles`/`git-workflow`/`requirement-design` 退役；`task-framing` 替代 `requirement-design`）；**`knowledge/boss/` 当前权限：leader + secretary 可读/写/删，niuma 不可**。当前实现见 [M9 审核包](../stage5/m9-review.md)。
> **M10（2026-12-17，进行中）**：新增内置 skill `project-playbook` 为第 7 个；当前内置 **7** / leader 默认 **6**（除 `review-practice`）、secretary 仍仅 `managing-up`、niuma 无默认、退役 **6**（含旧别名 `boss-communication`）；M9 通过时快照为 6/5（末尾计数为上条 M9 快照）。**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。评测进行中，尚无结果；见 [Stage 5 README](../stage5/README.md) §0.1。
>
> **本节历史（M7/M6）已实现并随 Stage 4 验收通过（2026-12-17；2026-12-16 Stage 4 重构，E2E 29/29 通过）**：`schema_v7.sql` 单 append-only（**M7 落地时为 v7，`LatestVersion=7`**），迁移后 **26 普通表 + `kb_fts` = 27 个对象**（v6 27+1 → 去 3 加 2：删 `todos`/`boss_memories`/`subscriptions`，加 `agent_sites`/`meeting_participants`；重建 `meetings`、`audit_log` 加 3 列、boss/secretary partial unique、seed 9 skills/默认 5）。**M6.5 起**：`schema_v8.sql` 将 `LatestVersion` 升为 **8**（`deliveries` 增加 `seq` 并按 agent 回填 1..N；旧 `queued/sent` 归一为 `pending/dispatched`；`UNIQUE(agent_id, seq)`；不新增表/列）；fresh DB 仍 **v1→v8**，M7 迁移 v7 作为历史步骤保留。§1–§8 是 v1–v6 as-built 历史；其中 `boss_memories`、`subscriptions`、`direct|work` room kind、`meetings.leader_id`、`memory_capture` 相关结构均**不代表 v1 目标**。目标态删除 `boss_memories`、不新建 open_items/leader_briefs/记忆表；旧数据不保留（todos/旧 meeting/memory/subscription 丢弃），白板新路径 `projects/<pid>/requirements/<rid>/board/<pageId>.md`，旧 `boards/` 不迁。
>
> **表数量**：as-built v6 = 27 普通表 + `kb_fts`；M7 是结构性变更（新增/删除/重建），**本设计不冻结新的精确表数**，M7 migration 落地后回写 D4 表计数。禁止把 as-built 的 27 当作 M7 目标数。

### 9.1 数据目录（target）

```text
~/.agent-groups/                         # 数据根（AG_HOME 可覆盖）
├─ config.toml                           # 配置唯一真源；[prompts] 增加 role_secretary；进 git
├─ hub.db                                # SQLite（WAL）；不进 git
├─ knowledge/                            # CR-003 新目录（进 git）
│  ├─ agents/<agentId>/                  # 个人长期知识；secretary 也用 knowledge/agents/<secretaryId>/
│  │  └─ (open items / leader briefs 约定，不是表；原 secretary-duty M9 已退役)
│  └─ boss/                              # boss 偏好记忆：leader + secretary 可读/写/删；boss 读；niuma 不可（M9 2026-12-17）
├─ projects/<projectId>/
│  ├─ knowledge/                         # 项目知识（既有；kb_* + kb_fts 派生索引）
│  └─ requirements/<requirementId>/board/<pageId>.md   # M7 目标：白板归项目下，保持 markdown 页
├─ boards/                               # as-built 旧白板路径：data/boards/<requirementId>/<pageId>.md
├─ agents/<agentId>/                     # Node/Hub 运行时目录（dsh-home、日志等；不进 git）
├─ workspaces/<projectId>/               # 仓库/worktree（不进 git）
├─ logs/ / obs/ / tmp/、cache/           # 日志/观测/临时（不进 git）
```

- **没有** `data/knowledge/secretary/`；secretary 复用 `data/knowledge/agents/<secretaryId>/`。
- 白板：**旧 as-built** = `data/boards/<requirementId>/<pageId>.md`（历史，不迁移）；**现实现（2026-12-16）** = `data/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md`；页/块/`^id` 与 `((pageId#blockId))` 引用语义不变（引用用 pageId，不依赖文件路径）。
- **gitignore 注意**：as-built `.gitignore` 的 `agents/` 模式可能匹配任意层的 `agents/` 目录，导致 `knowledge/agents/**` 被错误忽略；M7 应把运行时目录 anchored 为 `/agents/`（并验证 `knowledge/agents/**`、`knowledge/boss/**`、`projects/**/requirements/**/board/**` 进 git）。`workspaces/`、`logs/`、`obs/`、`*.db*` 继续 ignore。
- 自动 git 覆盖：`knowledge/**`、`projects/**/knowledge/**`、白板 markdown、`config.toml`；文档文件写入触发 `knowledge-write` / `kb-write` 等 auto commit。

### 9.2 site：`agent_sites`（目标，替代 `subscriptions`/`activeRoomId`）

```sql
-- CR-003 target：每个 principal（boss + agents）恰好一个 site；API 投影 currentRoomId
CREATE TABLE agent_sites (
  agent_id        TEXT PRIMARY KEY,          -- 'boss'（boss principal）或 agents.id
  current_room_id TEXT NOT NULL REFERENCES rooms(id),
  updated_at      TEXT NOT NULL
);
CREATE INDEX idx_agent_sites_room ON agent_sites(current_room_id);
```

- **为什么不用 `agents.current_room_id` 列**：boss 不是 `agents` 行（as-built 只有 leader/niuma），无法覆盖“每个角色含 boss 都有 site”；独立表把 boss 与 agent 放在同一不变式里，也把 presence 与 agent 配置解耦。
- 默认/回填：boss → boss room（无 secretary 的旧实例见 §9.7 回退）；leader → 自己的 leader room；niuma → office room；secretary → boss room，且**每次 boss site 变化同事务同步**，恒等 `secretary.currentRoomId == boss.currentRoomId`。
- `subscriptions` 退役（as-built 的 room_enter activeRoomId / previous_room_id 不再作为 site）；v7 可 drop 或保留为 reserved（不得有代码路径）。`cursors` 保留（按 member/scope 的阅读水位）；backlog 可读。
- 发送成功 → site 更新（secretary 例外：恒随 boss）；强制召回/会议出入场/room_enter → 更新；**打开/查看不写 site**。所有 site 变更审计 + `site.changed` SSE。
- pre-meeting 站点存在 `meeting_participants.pre_meeting_site_id`，不放在 `agent_sites`（见 §9.4）。
- **delivery 选批**：仅当 `agent_sites.current_room_id == message.room_id` 才实时投递；其他 room 消息为 backlog（`cursors` 未追平），`room_read` 可读；site 变化后 Hub 重算可投递 backlog。`deliveries` 的 M6.5 seq/checkpoint/replay 继续使用，但以 site 过滤为前置（实现时注意旧 site 的 pending 不得误投）。

### 9.3 房间与成员（target）

- `rooms.kind` 允许值：`boss | leader | office | meeting | acceptance`；不再写 `direct` / `work`。as-built → target 重映射：`direct → leader`，`work → office`。
- `rooms` 结构本身无需为 kind 加列；建议：
  ```sql
  CREATE UNIQUE INDEX idx_rooms_boss_singleton ON rooms(kind) WHERE kind = 'boss';
  -- room_members (room_id, agent_id) 对非 boss 成员唯一（可选，M7 落）
  ```
- `room_members.role` 增加 `secretary`（无 DB CHECK 时由代码枚举校验）；`room_members.agent_id` 仍对 boss 行为 NULL（boss principal）。成员边界：
  - boss room：boss + secretary（唯一、持久）；
  - leader room：boss + leader + secretary（持久；替代 direct；secretary 自动加入所有既有/新建 leader room）；
  - office room：leader + niuma（持久；替代 work/team；boss/secretary 不是成员、不可读）；
  - meeting room：participants（boss + secretary 必有；多 leader；可选 niuma）；
  - acceptance room：boss + leader + secretary；**niuma 不可**；关闭/回退沿用原流程。
- 创建 secretary 时一次性回填：boss room；把 secretary 加入全部既有 leader room、既有 acceptance room、仍 open 的 meeting room（如存在）；之后新建 leader room 自动含 secretary。
- 没有 `room_presence` 之类的“多 room 并存”表；site 见 §9.2；没有嵌套会议模型。

### 9.4 会议：`meetings` + `meeting_participants`（target）

```sql
-- 重建 meetings：去 leader_id 单 leader 模型；request = status=requested，无需单独 meeting_request 表
CREATE TABLE meetings (
  id             TEXT PRIMARY KEY,
  room_id        TEXT UNIQUE,                  -- NULL until confirmed；open/closed 指向 rooms(id)
  title          TEXT NOT NULL,
  agenda         TEXT NOT NULL DEFAULT '',
  created_by     TEXT NOT NULL,                -- leader agent id（request）或 secretary/boss（直接创建）
  project_id     TEXT,
  requirement_id TEXT,
  status         TEXT NOT NULL DEFAULT 'requested', -- requested|open|closed|cancelled
  created_at     TEXT NOT NULL,
  confirmed_at   TEXT,
  confirmed_by   TEXT,
  closed_at      TEXT,
  closed_by      TEXT,
  minutes        TEXT NOT NULL DEFAULT '',     -- 可选；close 绝不要求非空
  decisions      TEXT NOT NULL DEFAULT '[]',   -- 可选 JSON；非 close 前置
  unresolved     TEXT NOT NULL DEFAULT '[]'    -- 可选 JSON；非 close 前置
);
CREATE INDEX idx_meetings_status ON meetings(status, created_at);

CREATE TABLE meeting_participants (
  meeting_id          TEXT NOT NULL REFERENCES meetings(id),
  member_id           TEXT NOT NULL,              -- 'boss' 或 agents.id
  role                TEXT NOT NULL,              -- boss|secretary|leader|niuma
  pre_meeting_site_id TEXT,                       -- confirm 时记录；close 回位用
  joined_at           TEXT NOT NULL,
  PRIMARY KEY (meeting_id, member_id)
);
```

- **不再有** `meetings.leader_id`；creator + participants 模型；participants 必含 `boss` 与 secretary，可多 leader，可选 niuma。
- `meeting_request` 创建 `status=requested` 的 meeting 行（room_id NULL）+ leader room 的 `meeting_request` 消息卡 + leader 的 meeting 待办；**不建 room、不改 site**。
- `meeting_confirm`：建 `meetings.room_id`（rooms.kind=meeting）与 room_members；写入 `meeting_participants`（pre_meeting_site_id=当前 site）；全员 `agent_sites.current_room_id=room_id`（secretary 随 boss）同事务；status=open。
- `meeting_close`：status=closed，room 只读；仅 site 仍在 meeting room 的 participants 回 `pre_meeting_site_id`（pre 已关闭 → home room）；被召回者保持当前 site；status=requested 时 close 视作取消（cancelled，不建 room/不改 site）。**分钟字段不参与 close 校验**。
- 取消/拒绝可直接 `meeting_close`（requested→cancelled）；不新增独立 request 表。
- 会议纪要主路径仍是 room 消息 + 项目 knowledge markdown；`minutes/decisions/unresolved` 只是可选存储（若保留），**不得成为 close 门禁，也不得新增 summarizer/summary 表/LLM**。
- `todos`：**CR-004 target 删除 `todos` 表/domain**；会议请求、审批、验收请求全部作为消息卡，待办由消息派生；当前 as-built 的 pending 规则不是目标。

### 9.5 记忆/知识：删除 `boss_memories`，无新 memory 表

- **DROP** `boss_memories`（as-built 的 `boss_memories` 索引随表删除）。目标 v1 不再有该表、不再有 `memory_capture` / `boss_memory_read|add|update`（D3 §13.6）；目标不新建 `open_items`、`leader_briefs`、`memory_*`、`agent_memories` 等表。
- 文件根与权限（同 D3 §13.6）：
  - `knowledge/agents/<agentId>/`：owner 读写；boss 可读；其他 agent（含 secretary 读其它 leader 目录）默认不可读；secretary 用自己 id 目录；
  - `knowledge/boss/`：**leader + secretary 可读/写/删**；boss 读；niuma 不可（**Stage5 M9 2026-12-17 调整**，原仅 secretary 写）；
  - `projects/<projectId>/knowledge/`、需求白板：沿用项目/需求成员权限（secretary 具 boss 级项目访问）。
- `kb_fts` 仍是**项目 knowledge** 的派生索引（不变）；`knowledge/agents`、`knowledge/boss` **不建 FTS 表**；`knowledge_search` 文件遍历/匹配，规模风险见 §9.9。
- 没有 `data/knowledge/secretary/`；secretary 的 open items / leader briefs 是 `knowledge/agents/<secretaryId>/` 下由 skill 约定的文档；没有自动 curator / 自动记忆注入。
- 白板：保持 markdown 页（页/块/`^id`），不改成单个 JSON；目标路径归项目下（§9.1）。迁移时保持 pageId 稳定（跨页引用用 pageId）。
- `agent_config_audits` 继续用于 agent/secretary 配置审计（before/after）。

### 9.6 其他 schema / 数据增量

- `agents`：`role` 允许 `leader|niuma|secretary`；secretary 全局唯一建议 partial unique index：
  ```sql
  CREATE UNIQUE INDEX idx_agents_singleton_secretary ON agents(role) WHERE role = 'secretary';
  ```
  - secretary `leader_id` 为 NULL；无 niuma；`archived_at` 不用于 secretary（不可删除/归档；`DELETE /agents/{id}` 对 secretary 报 `SECRETARY_UNDELETABLE`）。
  - `agents.node_id` 由 M6.3 放置（secretary 同样要选 Node；默认本地/自动；启动后锁定）。
- `messages`：`author_kind` 增加 `secretary`；`kind` 增加 `meeting_request`（leader 在 leader room 发起）；`decision` 可由 secretary 以 authorKind=secretary 发出（仍仅 boss/secretary）。现有 `UNIQUE` 约束不变（`decision` 针对 `reference` 的唯一索引仍防重复裁决）。
- `audit_log` 增加：
  ```sql
  ALTER TABLE audit_log ADD COLUMN delegated_by TEXT;       -- secretary 写操作 = 'boss'
  ALTER TABLE audit_log ADD COLUMN source_room_id TEXT;    -- 来源 room（能从触发投递定位时）
  ALTER TABLE audit_log ADD COLUMN source_message_id TEXT; -- 触发消息（boss 原始指令引用）
  ```
  - secretary 写操作 `actor_id=secretary agentId`、`delegated_by='boss'`；消息作者/动作/结果/高风险原指令引用按 D5 §14。
- `skills`（历史 M7）：seed 平台 skill `secretary-duty`；**Stage5 M9 2026-12-17 起**改为 6 个内置 skills（platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；默认 leader 5、secretary `managing-up`、niuma 由 leader 选）；`secretary-duty`/`boss-alignment`/`team-roles`/`git-workflow`/`requirement-design` 退役（`task-framing` 替代 `requirement-design`）；`knowledge/boss/` 当前 leader+secretary 可读/写/删。见 [m9-review](../stage5/m9-review.md)。
- `config.toml [prompts]`：增加 `role_secretary`；`role_leader`/`role_niuma` 不变；`GET /meta.promptDefaults` 增加 `roleSecretary`。
- `access_tokens`：secretary 与其它 agent 相同（agent token，绑定 agent_id）；无 schema 变更；不复用 boss token。
- `todos`：**已按 v7 DROP 本表，改为消息卡派生（CR-004；2026-12-16 Stage 4 重构实现）**；`internal/domain/todos`、SQLite todo 读写、`GET /todos`、`todo.*` SSE、one-pending 校验同步删除。
- `announce`/`outbox` 等既有保留不变；无新 job/summary 表。

### 9.7 迁移 v7（proposed，append-only）

Stage 4 尚未发布；**不承诺兼容旧 room/meeting/记忆形状**；但按 CR-003 G 对“已有旧数据/升级实例”提供 upgraded 路径。建议 migration v7（编号以实际 schema 为准）分步：

1. 建 `agent_sites`；对现有 leader/niuma 回填（leader → 其 direct/leader room；niuma → 其 work/office room）；boss 回填到其最近 active/首个 leader room（无 secretary 的旧实例），有 secretary 的实例 → boss room。
2. rooms kind 重映射：`UPDATE rooms SET kind='leader' WHERE kind='direct'; UPDATE rooms SET kind='office' WHERE kind='work';` 并确保每个 leader 有 leader room、每个 leader 有 office room（存在 niuma 必先有 office）。
3. 重建 meetings：新建 `meetings` + `meeting_participants`；**旧单 leader 会议数据默认不兼容迁移**（Stage4 未发布，可重建；若要保留，M7 另行一次性转换 creator=leader_id + participants=boss/secretary/leader + preMeetingSiteId=…，并在 D4 回写）。旧 `meetings.leader_id` 移除。
4. `DROP TABLE boss_memories;` 如 `subscriptions` 不再有代码路径，`DROP TABLE subscriptions;`（或保留 reserved 但不得使用）。不新建 open_items/leader_briefs。
5. `messages.author_kind`/`kind` 枚举扩展（无 CHECK 时仅代码校验）；`audit_log` 加 3 列；`skills` seed（M7 当时 `secretary-duty`；**Stage5 M9 起 6 内置 skills，见上**）。
6. 白板文件：**已定且已实现**——新路径 `data/projects/<projectId>/requirements/<reqId>/board/<pageId>.md`；**旧 `data/boards/` 不迁移/不转换**（Stage 4 未发布，旧文件随 dataDir 丢弃），代码只认新路径。
7. 知识目录：创建 `knowledge/agents/<existing agents>/` 与 `knowledge/boss/`（空目录可惰性创建）；旧 `memory_capture` 写入的 `projects/.../knowledge/memory/**` **不自动迁入 agent 目录**（旧实现是项目共享 memory，保留原文件或按 M7 决定）。
8. secretary 生命周期：migration **不自动创建 secretary**。已有实例无 secretary → 秘书 tab/Settings 一次性创建（POST /secretary）；创建时建 boss room、加入全部既有 leader room/acceptance room/open meeting room、把 boss/secretary site 设 boss room。新建实例走 onboarding 06。
9. `.gitignore` 调整：anchored 运行时 `agents/` → `/agents/`，确保 `knowledge/agents/**` 进自动 git；迁移前自动 commit + `.bak` 沿用 as-built 安全流程。

- 迁移必须：事务、`user_version`、失败回滚、`user_version` 过新拒绝启动；append-only；详细 DDL/回填测试见 D6 §15。
- **精确最终表数**：迁移后再回写；当前只列 delta：+`agent_sites`、+`meeting_participants`、重建 `meetings`、−`boss_memories`、`subscriptions`（drop 或 reserved）、其它既有表保留。

### 9.8 持久化边界（target）

| 数据 | 存储 | 进 git |
|---|---|---|
| 项目/需求/任务/房间/消息（含 meeting_request/decision）/待办/验收/agent 状态与配置/meeting 行与 participants/通知 inbox/审计 | SQLite | 否 |
| 项目知识、需求白板（target 项目下 markdown） | `projects/<id>/knowledge/**`、`projects/<id>/requirements/<reqId>/board/*.md` | 是 |
| 个人/自由文档记忆 | `knowledge/agents/<agentId>/**`、`knowledge/boss/**` | 是 |
| 实例配置 + UI 设置 + `[prompts] role_secretary` | `config.toml` | 是 |
| 工作区仓库/worktree | `workspaces/` | 否（各自 git） |
| agent 运行时目录 / tmp 输出 / 日志 / obs | `agents/`、`logs/`、`obs/`、workspace `.agent-groups/` | 否 |

### 9.9 风险 / M7 实施落定项（D4）

1. **表数不冻结**：M7 实现迁移后回写 D4 精确表数；不得把 27 当最终值。
2. **site 与 M6.5 delivery**：site 过滤需与 delivery seq/ack/replay 对齐；旧 site pending 不得误投；需新增测试（D6 §15）。
3. **`knowledge/agents` gitignore**：必须 anchored 忽略运行时 `/agents/`，否则个人文档不会进自动 git；M7 需实测。
4. **白板路径迁移**：移动文件 + 保留 pageId；若已有跨页引用/外部链接指向旧路径，需要 M7 定兼容策略（Stage4 未发布可重建）。
5. **旧 meeting/旧 memory 数据**：不做兼容迁移，旧数据不保留（**2026-12-16 boss 已确认：均为测试数据，无需迁移兼容；`boss_memories` 不转 markdown**）。
6. **自由文档无索引**：`knowledge_search` 文件遍历；文档量大时性能/权限扫描成本；无 curator 自动整理；依赖 skill 约定。
7. **`agent_sites` 与 `agents.current_room_id`**：选独立表（boss 非 agents 行）；若实现坚持列方案，必须为 boss 另设 site 存储并保持同一不变式——当前设计不采用。
8. **preMeetingSiteId 已关闭**：回退 home room；多会议重叠/验收关闭期间需测。
9. **secretary 无删除**：DB 层不强制（无 FK 阻断），应用层拒绝 + unique 索引；绕过 API 直接删库不在威胁模型内。
