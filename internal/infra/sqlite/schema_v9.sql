-- v9: M9 persona templates (role-layer prompt templates)
-- Adds only the persona_templates table and its role/sort lookup index.
-- No existing table or column is changed by this migration.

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
