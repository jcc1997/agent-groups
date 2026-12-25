-- Old v1-format database fixture (user_version = 1). Used only to prove the
-- new binary refuses old data without touching the directory.
CREATE TABLE projects (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
);
INSERT INTO projects (id, name, created_at) VALUES ('proj_old', '旧项目', '2026-01-01T00:00:00Z');
PRAGMA user_version = 1;
