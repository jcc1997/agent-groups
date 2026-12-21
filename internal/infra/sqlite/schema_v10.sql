-- n:1 requirement : acceptance (req_20261221T070639_b9538eaf / Boss supplement).
-- One acceptance card may cover several requirements. requirement_id stays the
-- primary (first) requirement for compatibility, requirement_ids is the full
-- ordered JSON list. Legacy rows keep '[]' and fall back to requirement_id.
ALTER TABLE acceptances ADD COLUMN requirement_ids TEXT NOT NULL DEFAULT '[]';
