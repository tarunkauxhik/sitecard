-- +goose Up
-- The W3C traceparent of the request or result that wrote the row. The relay continues the
-- scan's trace from it. NULL when telemetry is off or the row predates tracing.
ALTER TABLE outbox ADD COLUMN traceparent text;

-- +goose Down
ALTER TABLE outbox DROP COLUMN traceparent;
