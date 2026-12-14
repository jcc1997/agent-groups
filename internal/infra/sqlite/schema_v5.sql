-- v5: execution nodes (D8/M6.2)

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

ALTER TABLE agents ADD COLUMN node_id TEXT;
