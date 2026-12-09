-- +goose Up
ALTER TABLE reports
    ADD COLUMN ai_report jsonb,
    ADD COLUMN ai_source text CHECK (ai_source IN ('llm', 'fallback', 'cache')),
    ADD COLUMN model text,
    ADD COLUMN prompt_version int,
    ADD COLUMN ai_created_at timestamptz;

-- +goose Down
ALTER TABLE reports
    DROP COLUMN ai_report,
    DROP COLUMN ai_source,
    DROP COLUMN model,
    DROP COLUMN prompt_version,
    DROP COLUMN ai_created_at;
