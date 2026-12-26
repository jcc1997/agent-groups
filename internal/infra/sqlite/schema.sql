-- 新版单一 schema（PRAGMA user_version = 100）。空库启动时执行一次。
-- 发布后的改动不改本文件，只往 db.go 的 migrations 追加。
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

-- ===== work: project / issue / task =====
CREATE TABLE projects (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL DEFAULT 'active',   -- active|archived
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  archived_at     TEXT,
  repo_url        TEXT NOT NULL DEFAULT '',
  default_branch  TEXT NOT NULL DEFAULT '',
  node_id         TEXT NOT NULL DEFAULT '',
  directory       TEXT NOT NULL DEFAULT '',
  playbook        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE issues (
  id              TEXT PRIMARY KEY,
  project_id      TEXT NOT NULL REFERENCES projects(id),
  number          INTEGER NOT NULL DEFAULT 0,
  title           TEXT NOT NULL,
  goal            TEXT NOT NULL DEFAULT '',
  acceptance      TEXT NOT NULL DEFAULT '',
  constraints     TEXT NOT NULL DEFAULT '',
  owner_agent_id  TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'draft',  -- draft|open|accepted|cancelled (legacy accepting|rejected|closed)
  acceptance_round INTEGER NOT NULL DEFAULT 0,
  priority        TEXT NOT NULL DEFAULT 'medium', -- high|medium|low
  track           TEXT NOT NULL DEFAULT '',
  waiting_on_issue_id TEXT NOT NULL DEFAULT '',
  frame           TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  closed_at       TEXT,
  archived_at     TEXT
);
CREATE INDEX idx_issues_project ON issues(project_id, status);
CREATE UNIQUE INDEX idx_issues_project_number ON issues(project_id, number);

CREATE TABLE tasks (
  id                  TEXT PRIMARY KEY,
  issue_id            TEXT NOT NULL REFERENCES issues(id),
  project_id          TEXT NOT NULL DEFAULT '',    -- owning project (from the issue)
  number              INTEGER NOT NULL DEFAULT 0, -- per-project number starting at 1
  title               TEXT NOT NULL,
  description         TEXT NOT NULL DEFAULT '',    -- legacy description (kept for compatibility)
  completion_criteria TEXT NOT NULL DEFAULT '',    -- 怎样算完成
  brief               TEXT NOT NULL DEFAULT '',    -- Brief (Markdown)
  status              TEXT NOT NULL DEFAULT 'backlog', -- backlog|in_progress|blocked|done|cancelled (blocked legacy)
  owner_agent_id      TEXT,
  branch              TEXT NOT NULL DEFAULT '',       -- 任务分支（Stage 1 展示；agent 填）
  mr_url              TEXT NOT NULL DEFAULT '',       -- MR 链接（Stage 1 展示；agent 填）
  depends_on          TEXT NOT NULL DEFAULT '[]',     -- JSON array of task ids
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL
);
CREATE INDEX idx_tasks_issue ON tasks(issue_id, status);
CREATE UNIQUE INDEX idx_tasks_project_number ON tasks(project_id, number) WHERE number > 0;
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
  kind           TEXT NOT NULL,                 -- boss|leader|office|meeting|acceptance
  title          TEXT NOT NULL DEFAULT '',
  issue_id       TEXT,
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
  author_kind    TEXT NOT NULL,                 -- boss|leader|niuma|cos|system
  boss_authored  INTEGER NOT NULL DEFAULT 0,    -- 1 = Boss spoke as CoS (visible to Boss/CoS only)
  view_id        TEXT NOT NULL DEFAULT '',      -- Boss 页面窗口 id（内部，不序列化）
  view_url       TEXT NOT NULL DEFAULT '',      -- Boss 发消息时所在 Hub 页面 URL（仅 Boss/CoS 可见）
  content        TEXT NOT NULL DEFAULT '[]',    -- JSON 数组：文字字符串或卡片对象（image/link/request/decision）
  kind           TEXT NOT NULL DEFAULT 'text',  -- text|notice|approval_request|acceptance|decision
  data           TEXT NOT NULL DEFAULT '{}',    -- JSON：卡片载荷（审批/裁决/验收证据）
  mentions       TEXT NOT NULL DEFAULT '[]',    -- JSON
  reference      TEXT,                          -- 引用：decision → 审批/验收卡消息 id
  client_msg_id  TEXT,                          -- 幂等键（room_say 批次第 i 条用 <clientRequestId>#<i>）
  created_at     TEXT NOT NULL,
  UNIQUE(room_id, seq),
  UNIQUE(client_msg_id)
);
CREATE INDEX idx_messages_room_seq ON messages(room_id, seq);
CREATE INDEX idx_messages_thread ON messages(thread_root_id, seq);
CREATE INDEX idx_messages_reference ON messages(reference);
CREATE UNIQUE INDEX idx_messages_decision_ref ON messages(reference) WHERE kind = 'decision';

-- PRD 4.4 content request/decision state: one final decision per request
-- message (the PK makes concurrent approvals race-safe). The decision message
-- itself stays a normal messages row whose content array holds decision parts.
CREATE TABLE request_decisions (
  request_message_id  TEXT PRIMARY KEY REFERENCES messages(id),
  decision_message_id TEXT NOT NULL DEFAULT '',
  status              TEXT NOT NULL,            -- approved|rejected|withdrawn
  approve             INTEGER NOT NULL DEFAULT 0,
  decided_by_id       TEXT NOT NULL DEFAULT '',
  decided_by_name     TEXT NOT NULL DEFAULT '',
  decided_by_role     TEXT NOT NULL DEFAULT '',
  decided_by_is_boss  INTEGER NOT NULL DEFAULT 0,
  decided_at          TEXT NOT NULL DEFAULT '',
  reason              TEXT NOT NULL DEFAULT '',
  result_label        TEXT NOT NULL DEFAULT '',
  result_ref_id       TEXT NOT NULL DEFAULT '',
  result_url          TEXT NOT NULL DEFAULT '',
  updated_at          TEXT NOT NULL
);
CREATE INDEX idx_request_decisions_message ON request_decisions(decision_message_id);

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
  scope     TEXT NOT NULL,                      -- room:<id> | main:<id> | thread:<id>
  last_seq  INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(member_id, scope)
);

-- ===== delivery =====
CREATE TABLE deliveries (
  id             TEXT PRIMARY KEY,
  agent_id       TEXT NOT NULL,
  room_id        TEXT NOT NULL,
  thread_root_id TEXT,
  message_ids    TEXT NOT NULL,                 -- JSON
  requested_mode TEXT NOT NULL,                 -- steer|followup
  applied_mode   TEXT,
  degraded       INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL,                 -- pending|dispatched|applied|failed
  attempts       INTEGER NOT NULL DEFAULT 0,
  last_error     TEXT,
  created_at     TEXT NOT NULL,
  seq            INTEGER NOT NULL DEFAULT 0,
  failure_class  TEXT,
  requeued_at    TEXT,
  notice_snapshot TEXT                           -- JSON snapshot for unified notice system rows
);
CREATE INDEX idx_deliveries_agent ON deliveries(agent_id, status);
CREATE UNIQUE INDEX idx_deliveries_agent_seq ON deliveries(agent_id, seq);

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

CREATE TABLE acceptances (
  id              TEXT PRIMARY KEY,             -- = 验收卡消息 id（messages.id）
  issue_id        TEXT NOT NULL,
  leader_id       TEXT NOT NULL,
  room_id         TEXT,
  summary         TEXT NOT NULL DEFAULT '',
  branch          TEXT NOT NULL DEFAULT '',
  evidence        TEXT NOT NULL DEFAULT '[]',   -- JSON
  round           INTEGER NOT NULL DEFAULT 1,
  status          TEXT NOT NULL DEFAULT 'submitted', -- submitted|accepted|rejected
  created_at      TEXT NOT NULL,
  resolved_at     TEXT,
  issue_ids       TEXT NOT NULL DEFAULT '[]'
);

-- ===== agents =====
CREATE TABLE agents (
  id           TEXT PRIMARY KEY,
  role         TEXT NOT NULL,                   -- leader|niuma|cos
  name         TEXT NOT NULL,
  leader_id    TEXT,                            -- niuma 所属 leader
  status       TEXT NOT NULL DEFAULT 'created', -- created|starting|idle|running|stalled|stopped|error|archived
  runtime      TEXT NOT NULL,                   -- dsh|codex|claude|pi
  model        TEXT,
  session_id   TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  archived_at      TEXT,
  node_id          TEXT,
  last_error       TEXT,
  last_error_kind  TEXT,
  last_error_code  TEXT,
  last_error_at    TEXT
);
CREATE INDEX idx_agents_leader ON agents(leader_id, status);
CREATE UNIQUE INDEX idx_agents_singleton_cos ON agents(role) WHERE role = 'cos';

CREATE TABLE agent_configs (
  agent_id   TEXT PRIMARY KEY REFERENCES agents(id),
  config     TEXT NOT NULL,                     -- JSON（runtime/model/role/skills/tools/permissions…）
  version    INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL
);

CREATE TABLE agent_error_events (
  id              TEXT PRIMARY KEY,
  agent_id        TEXT NOT NULL,
  role            TEXT NOT NULL DEFAULT '',
  runtime         TEXT NOT NULL DEFAULT '',
  model           TEXT NOT NULL DEFAULT '',
  node_id         TEXT NOT NULL DEFAULT '',
  kind            TEXT NOT NULL DEFAULT 'other',
  code            TEXT NOT NULL DEFAULT '',
  message         TEXT NOT NULL DEFAULT '',
  at              TEXT NOT NULL,
  attempts        INTEGER NOT NULL DEFAULT 1,
  recovery_action TEXT NOT NULL DEFAULT '',
  recovery_result TEXT NOT NULL DEFAULT '',
  recovered_at    TEXT
);
CREATE INDEX idx_agent_error_events_agent ON agent_error_events(agent_id, at DESC);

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

-- ===== 审计/事件 =====
CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id   TEXT NOT NULL,
  action     TEXT NOT NULL,
  target     TEXT,
  detail     TEXT NOT NULL DEFAULT '{}',
  trace_id   TEXT,
  created_at TEXT NOT NULL,
  delegated_by     TEXT,
  source_room_id   TEXT,
  source_message_id TEXT
);
CREATE INDEX idx_audit_actor ON audit_log(actor_id, created_at);

CREATE TABLE outbox (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  type        TEXT NOT NULL,
  payload     TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  processed_at TEXT
);

-- ===== skills repository =====
CREATE TABLE skills (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT 'platform',
  created_by_kind TEXT NOT NULL DEFAULT 'platform',
  default_selected INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX idx_skills_created_by ON skills(created_by_kind, created_by);

-- ===== execution nodes =====
CREATE TABLE nodes (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  token_hash    TEXT NOT NULL UNIQUE,
  version       TEXT NOT NULL DEFAULT '',
  platform      TEXT NOT NULL DEFAULT '',
  arch          TEXT NOT NULL DEFAULT '',
  capabilities  TEXT NOT NULL DEFAULT '{}',
  last_seen_at  TEXT,
  created_at    TEXT NOT NULL,
  revoked_at    TEXT
);

CREATE TABLE node_join_tokens (
  token_hash  TEXT PRIMARY KEY,
  expires_at  TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  used_at     TEXT
);

CREATE INDEX idx_nodes_last_seen ON nodes(last_seen_at);
CREATE INDEX idx_nodes_revoked ON nodes(revoked_at);

-- ===== site: one row per principal (boss or agents.id) =====
CREATE TABLE agent_sites (
  agent_id        TEXT PRIMARY KEY,
  current_room_id TEXT NOT NULL REFERENCES rooms(id),
  updated_at      TEXT NOT NULL
);
CREATE INDEX idx_agent_sites_room ON agent_sites(current_room_id);

CREATE UNIQUE INDEX idx_rooms_boss_singleton ON rooms(kind) WHERE kind = 'boss';

-- ===== meetings =====
CREATE TABLE meetings (
  id             TEXT PRIMARY KEY,
  room_id        TEXT UNIQUE,
  title          TEXT NOT NULL,
  agenda         TEXT NOT NULL DEFAULT '',
  created_by     TEXT NOT NULL,
  project_id     TEXT,
  issue_id       TEXT,
  status         TEXT NOT NULL DEFAULT 'requested',
  created_at     TEXT NOT NULL,
  confirmed_at   TEXT,
  confirmed_by   TEXT,
  closed_at      TEXT,
  closed_by      TEXT,
  minutes        TEXT NOT NULL DEFAULT '',
  decisions      TEXT NOT NULL DEFAULT '[]',
  unresolved     TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX idx_meetings_status ON meetings(status, created_at);

CREATE TABLE meeting_participants (
  meeting_id          TEXT NOT NULL REFERENCES meetings(id),
  member_id           TEXT NOT NULL,
  role                TEXT NOT NULL,
  pre_meeting_site_id TEXT,
  joined_at           TEXT NOT NULL,
  PRIMARY KEY (meeting_id, member_id)
);

-- ===== persona templates =====
CREATE TABLE persona_templates (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  body            TEXT NOT NULL,
  role            TEXT NOT NULL DEFAULT 'leader',
  builtin         INTEGER NOT NULL DEFAULT 0,
  enabled         INTEGER NOT NULL DEFAULT 1,
  sort_order      INTEGER NOT NULL DEFAULT 0,
  created_by      TEXT NOT NULL,
  created_by_kind TEXT NOT NULL,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL
);
CREATE INDEX idx_persona_templates_role ON persona_templates(role, enabled, sort_order);

-- ===== image pool =====
CREATE TABLE image_pool (
  id           TEXT PRIMARY KEY,
  sha256       TEXT NOT NULL UNIQUE,
  size         INTEGER NOT NULL,
  content_type TEXT NOT NULL,
  created_by   TEXT NOT NULL,
  room_id      TEXT NOT NULL DEFAULT '',
  message_id   TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL
);
CREATE INDEX idx_image_pool_room ON image_pool(room_id);
