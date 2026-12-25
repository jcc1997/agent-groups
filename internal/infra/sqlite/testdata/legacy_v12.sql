-- Old v12-format database fixture (user_version = 12). Used only to prove the
-- new binary refuses old data without touching the directory.
CREATE TABLE deliveries (
  id            TEXT PRIMARY KEY,
  agent_id      TEXT NOT NULL,
  created_at    TEXT NOT NULL,
  failure_class TEXT,
  requeued_at   TEXT
);
INSERT INTO deliveries (id, agent_id, created_at) VALUES ('dlv_old', 'agent-old', '2026-01-01T00:00:00Z');
PRAGMA user_version = 12;
