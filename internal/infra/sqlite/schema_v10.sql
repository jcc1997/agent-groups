-- v10: F2 I1/I4 delivery failure classification.
-- `abandoned` = explicit dead-letter (retry budget exhausted, missing payload).
-- `deferred`  = terminal for now but re-offered later by backlog (site changed,
--               agent stopped, runtime unavailable). NULL = legacy/unclassified.
ALTER TABLE deliveries ADD COLUMN failure_class TEXT;
