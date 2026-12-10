-- v3 (B2 workspace): project repository binding. Append-only additions (D4 §2.3).
ALTER TABLE projects ADD COLUMN repo_url TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN default_branch TEXT NOT NULL DEFAULT '';
