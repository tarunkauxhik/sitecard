-- +goose Up
CREATE TABLE reports (
    scan_id uuid PRIMARY KEY REFERENCES scans (id),
    scores jsonb NOT NULL,
    score_version int NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE reports;
