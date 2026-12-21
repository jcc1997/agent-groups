-- v11: Hub image pool (content-addressed files referenced by messages).
-- Adds only the images metadata table. Message rows keep their JSON data
-- (new messages store references, old base64 data stays readable as-is).
-- Rollback: this migration touches no existing table, so rolling back the
-- binary leaves old rows readable. To drop the pool, run the pre-migration
-- hub.db.bak snapshot restore (see sqlite.Open) or manually drop the images
-- table and its index and reset PRAGMA user_version to 10.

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
