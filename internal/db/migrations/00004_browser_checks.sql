-- +goose Up
ALTER TABLE scans
    ADD COLUMN expected_checks text[] NOT NULL DEFAULT '{headers,dns_tls,tech}',
    ADD COLUMN browser_skipped boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE scans DROP COLUMN browser_skipped, DROP COLUMN expected_checks;
