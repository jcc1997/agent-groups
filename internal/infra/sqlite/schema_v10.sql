-- v10: F2 I1/I4 delivery failure classification and manual requeue epoch.
-- `abandoned` = explicit dead-letter (retry budget exhausted, missing payload).
-- `deferred`  = terminal for now but re-offered later by backlog (site changed,
--               agent stopped, runtime unavailable). NULL = legacy/unclassified.
ALTER TABLE deliveries ADD COLUMN failure_class TEXT;
-- requeued_at marks the latest manual requeue (NULL for rows never requeued).
-- Age-based retry budgets use max(created_at, requeued_at), so an old
-- dead-letter gets a fresh bounded budget while created_at is preserved.
ALTER TABLE deliveries ADD COLUMN requeued_at TEXT;
