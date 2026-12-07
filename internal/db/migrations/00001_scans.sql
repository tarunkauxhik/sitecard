-- +goose Up
CREATE TABLE sites (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    domain text NOT NULL UNIQUE
);

CREATE TABLE scans (
    id uuid PRIMARY KEY,
    site_id bigint NOT NULL REFERENCES sites (id),
    url text NOT NULL,
    status text NOT NULL CHECK (status IN ('queued', 'running', 'done', 'partial', 'failed')),
    trigger text NOT NULL CHECK (trigger IN ('user', 'api', 'bulk')),
    requested_at timestamptz NOT NULL,
    completed_at timestamptz,
    deadline_at timestamptz NOT NULL
);

CREATE TABLE outbox (
    id bigserial PRIMARY KEY,
    topic text NOT NULL,
    key text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_unpublished_idx ON outbox (id) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE outbox;
DROP TABLE scans;
DROP TABLE sites;
