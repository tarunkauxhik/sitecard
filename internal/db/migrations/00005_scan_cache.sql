-- +goose Up
LOCK TABLE scans IN SHARE ROW EXCLUSIVE MODE;

-- The UTF-8 conversion of normalized URL text is fixed. Postgres marks
-- convert_to as STABLE because it also supports catalog-defined conversions.
CREATE FUNCTION sitecard_url_hash(text) RETURNS bytea
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    RETURN pg_catalog.sha256(pg_catalog.convert_to($1, 'UTF8'));

ALTER TABLE scans ADD COLUMN url_hash bytea
    GENERATED ALWAYS AS (sitecard_url_hash(url)) STORED;

-- Earlier API versions could queue duplicates. Keep an active scan for each URL
-- and close the others so their IDs and existing findings remain available.
WITH ranked AS (
    SELECT id, row_number() OVER (
        PARTITION BY url ORDER BY (status = 'running') DESC, requested_at, id
    ) AS position
    FROM scans
    WHERE status IN ('queued', 'running')
), cancelled AS (
    UPDATE scans SET status = 'failed', completed_at = statement_timestamp()
    FROM ranked WHERE scans.id = ranked.id AND ranked.position > 1
    RETURNING scans.id, scans.completed_at
)
INSERT INTO outbox (topic, key, payload)
SELECT 'scan.completed', id::text, jsonb_build_object(
    'version', 1, 'scan_id', id, 'status', 'failed', 'completed_at', completed_at
)
FROM cancelled;

CREATE UNIQUE INDEX scans_active_url_idx ON scans (url_hash)
    WHERE status IN ('queued', 'running');

CREATE INDEX scans_url_completed_idx ON scans (url_hash, completed_at DESC)
    WHERE status IN ('done', 'partial') AND completed_at IS NOT NULL;

-- +goose Down
DROP INDEX scans_url_completed_idx;
DROP INDEX scans_active_url_idx;
ALTER TABLE scans DROP COLUMN url_hash;
DROP FUNCTION sitecard_url_hash(text);
