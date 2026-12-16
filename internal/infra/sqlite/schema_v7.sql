-- v7: M7 SECRETARY / site presence / global meetings + CR-004 cards-as-messages
-- (Stage 4 refactor. Old todos/meetings/boss_memories/subscriptions data is discarded)

-- ===== site: one row per principal (boss or agents.id) =====
CREATE TABLE agent_sites (
  agent_id        TEXT PRIMARY KEY,
  current_room_id TEXT NOT NULL REFERENCES rooms(id),
  updated_at      TEXT NOT NULL
);
CREATE INDEX idx_agent_sites_room ON agent_sites(current_room_id);

-- ===== rebuild meetings: creator + participants, no single leader_id =====
DROP TABLE meetings;
CREATE TABLE meetings (
  id             TEXT PRIMARY KEY,
  room_id        TEXT UNIQUE,
  title          TEXT NOT NULL,
  agenda         TEXT NOT NULL DEFAULT '',
  created_by     TEXT NOT NULL,
  project_id     TEXT,
  requirement_id TEXT,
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

-- ===== CR-004: todos are derived from messages. Legacy state is dropped =====
DROP TABLE todos;
DROP TABLE boss_memories;
DROP TABLE subscriptions;

-- ===== audit: delegated_by + server-verifiable source refs (D5 §14) =====
ALTER TABLE audit_log ADD COLUMN delegated_by TEXT;
ALTER TABLE audit_log ADD COLUMN source_room_id TEXT;
ALTER TABLE audit_log ADD COLUMN source_message_id TEXT;

-- ===== room kind remap: direct -> leader, work -> office =====
UPDATE rooms SET kind = 'leader' WHERE kind = 'direct';
UPDATE rooms SET kind = 'office' WHERE kind = 'work';

CREATE UNIQUE INDEX idx_rooms_boss_singleton ON rooms(kind) WHERE kind = 'boss';
CREATE UNIQUE INDEX idx_agents_singleton_secretary ON agents(role) WHERE role = 'secretary';

-- ===== agent_sites mechanical backfill (best effort, pure SQL) =====
-- boss: boss room when present, otherwise the earliest room the boss is a member of.
INSERT OR IGNORE INTO agent_sites (agent_id, current_room_id, updated_at)
SELECT 'boss', r.id, strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
FROM rooms r JOIN room_members m ON m.room_id = r.id
WHERE m.role = 'boss'
ORDER BY CASE WHEN r.kind = 'boss' THEN 0 ELSE 1 END, r.created_at
LIMIT 1;

-- leaders -> their leader room, niuma -> their office room.
INSERT OR IGNORE INTO agent_sites (agent_id, current_room_id, updated_at)
SELECT a.id,
       (SELECT r.id FROM rooms r JOIN room_members m ON m.room_id = r.id
         WHERE m.agent_id = a.id
           AND r.kind = CASE a.role WHEN 'leader' THEN 'leader' ELSE 'office' END
         ORDER BY r.created_at LIMIT 1),
       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
FROM agents a
WHERE a.role IN ('leader', 'niuma')
  AND EXISTS (SELECT 1 FROM rooms r JOIN room_members m ON m.room_id = r.id
              WHERE m.agent_id = a.id
                AND r.kind = CASE a.role WHEN 'leader' THEN 'leader' ELSE 'office' END);

-- fallback: any remaining agent with a membership gets its earliest room.
INSERT OR IGNORE INTO agent_sites (agent_id, current_room_id, updated_at)
SELECT a.id,
       (SELECT r.id FROM rooms r JOIN room_members m ON m.room_id = r.id
         WHERE m.agent_id = a.id ORDER BY r.created_at LIMIT 1),
       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
FROM agents a
WHERE EXISTS (SELECT 1 FROM rooms r JOIN room_members m ON m.room_id = r.id
              WHERE m.agent_id = a.id);
