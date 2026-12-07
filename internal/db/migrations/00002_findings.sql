-- +goose Up
CREATE TABLE findings (
    scan_id uuid NOT NULL REFERENCES scans (id),
    "check" text NOT NULL,
    status text NOT NULL,
    payload jsonb NOT NULL,
    duration_ms int NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (scan_id, "check")
);

CREATE INDEX scans_site_requested_idx ON scans (site_id, requested_at DESC);

-- +goose Down
DROP INDEX scans_site_requested_idx;
DROP TABLE findings;
