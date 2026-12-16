-- v8: M6.5 persistent per-agent delivery seq (D8 §7.2)
-- Adds deliveries.seq, mechanically backfills existing rows 1..N per agent,
-- normalizes the legacy delivery status names, and enforces (agent_id, seq)
-- uniqueness. No other table/column is added. Node lastAppliedSeq stays local.

ALTER TABLE deliveries ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;

-- Backfill: one seq per agent ordered by created_at, then insertion order
-- (rowid) as the deterministic tie-break.
UPDATE deliveries
SET seq = (
  SELECT ranked.rn
  FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY agent_id ORDER BY created_at, rowid) AS rn
    FROM deliveries
  ) AS ranked
  WHERE ranked.id = deliveries.id
);

-- Legacy status vocabulary (schema v1 queued/sent) -> canonical D8 §7.1 set.
UPDATE deliveries SET status = 'pending' WHERE status = 'queued';
UPDATE deliveries SET status = 'dispatched' WHERE status = 'sent';

CREATE UNIQUE INDEX idx_deliveries_agent_seq ON deliveries(agent_id, seq);
