-- v2 (M4): keep the docker CLI container id so async container tools can talk
-- to the real container after hub restart. Append-only addition (D4 §2.3).
ALTER TABLE containers ADD COLUMN docker_id TEXT NOT NULL DEFAULT '';
