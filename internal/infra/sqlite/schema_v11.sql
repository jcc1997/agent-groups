-- v11: F2 I1/I4 manual requeue budget epoch (review fix).
-- requeued_at marks when a failed row was manually requeued back to pending,
-- NULL for rows that were never requeued. Age-based retry budgets use
-- max(created_at, requeued_at), so an old dead-letter gets a fresh bounded
-- budget without losing its original created_at.
ALTER TABLE deliveries ADD COLUMN requeued_at TEXT;
