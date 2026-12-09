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
  kind           TEXT NOT NULL,                 -- direct|meeting|acceptance|work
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