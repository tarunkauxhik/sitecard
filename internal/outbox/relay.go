// Package outbox delivers committed outbox rows to the message bus.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tarunkauxhik/sitecard/internal/bus"
)

const (
	pollInterval = 500 * time.Millisecond
	maxBackoff   = 30 * time.Second
	batchTimeout = 15 * time.Second
	queryTimeout = 5 * time.Second
)

type Relay struct {
	pool      *pgxpool.Pool
	publisher bus.Publisher
	logger    *slog.Logger
}

func New(pool *pgxpool.Pool, publisher bus.Publisher, logger *slog.Logger) *Relay {
	return &Relay{pool: pool, publisher: publisher, logger: logger}
}

// Run polls until ctx is canceled. A batch already in progress keeps its own deadline.
func (r *Relay) Run(ctx context.Context) {
	poll := time.NewTimer(pollInterval)
	defer poll.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	backoff := pollInterval
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			if err := r.prune(ctx); err != nil && ctx.Err() == nil {
				r.logger.Warn("outbox cleanup failed", "err", err)
			}
		case <-poll.C:
			if ctx.Err() != nil {
				return
			}
			count, err := r.publishBatch(context.WithoutCancel(ctx))
			if count > 0 || err != nil {
				r.logBatch(ctx, count, err)
			}
			if err == nil {
				backoff = pollInterval
			} else {
				backoff = min(backoff*2, maxBackoff)
			}
			poll.Reset(backoff)
		}
	}
}

type message struct {
	id         int64
	topic, key string
	payload    []byte
}

func (r *Relay) publishBatch(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()
	count := 0
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, topic, key, payload FROM outbox
			WHERE published_at IS NULL ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED`)
		if err != nil {
			return relayError{operation: "select unpublished rows", cause: err}
		}
		messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (message, error) {
			var msg message
			err := row.Scan(&msg.id, &msg.topic, &msg.key, &msg.payload)
			return msg, err
		})
		if err != nil {
			return relayError{operation: "read unpublished rows", cause: err}
		}
		if len(messages) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(messages))
		for _, msg := range messages {
			if err := r.publisher.Publish(ctx, msg.topic, msg.key, msg.payload); err != nil {
				return relayError{operation: "publish outbox row", scanID: msg.key, cause: err}
			}
			ids = append(ids, msg.id)
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`, ids); err != nil {
			return relayError{operation: "mark outbox rows published", cause: err}
		}
		count = len(ids)
		return nil
	})
	if err != nil {
		var operationErr relayError
		if !errors.As(err, &operationErr) {
			return 0, relayError{operation: "outbox transaction", cause: err}
		}
		return 0, operationErr
	}
	return count, nil
}

func (r *Relay) prune(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if _, err := r.pool.Exec(ctx, `DELETE FROM outbox WHERE published_at < now() - interval '24 hours'`); err != nil {
		return relayError{operation: "delete old published rows", cause: err}
	}
	return nil
}

func (r *Relay) logBatch(ctx context.Context, count int, batchErr error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	attrs := []slog.Attr{slog.Int("rows_published", count)}
	var ageSeconds float64
	err := r.pool.QueryRow(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM (now() - min(created_at))), 0)::double precision
		FROM outbox WHERE published_at IS NULL`).Scan(&ageSeconds)
	if err != nil {
		attrs = append(attrs, slog.Any("age_err", relayError{operation: "read oldest unpublished age", cause: err}))
	} else {
		attrs = append(attrs, slog.Float64("oldest_unpublished_age_seconds", ageSeconds))
	}
	if batchErr != nil {
		attrs = append(attrs, slog.Any("err", batchErr))
		r.logger.LogAttrs(ctx, slog.LevelWarn, "outbox batch failed", attrs...)
	} else {
		r.logger.LogAttrs(ctx, slog.LevelInfo, "outbox batch published", attrs...)
	}
}

type relayError struct {
	operation string
	scanID    string
	cause     error
}

func (e relayError) Error() string { return fmt.Sprintf("%s: %v", e.operation, e.cause) }
func (e relayError) Unwrap() error { return e.cause }

// LogValue keeps connection settings and database values out of the logs.
func (e relayError) LogValue() slog.Value {
	attrs := []slog.Attr{slog.String("operation", e.operation)}
	if e.scanID != "" {
		attrs = append(attrs, slog.String("scan_id", e.scanID))
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.As(e.cause, &pgErr):
		attrs = append(attrs, slog.String("sqlstate", pgErr.Code))
	case errors.Is(e.cause, context.DeadlineExceeded):
		attrs = append(attrs, slog.String("reason", "deadline exceeded"))
	case errors.Is(e.cause, context.Canceled):
		attrs = append(attrs, slog.String("reason", "canceled"))
	default:
		attrs = append(attrs, slog.String("type", fmt.Sprintf("%T", e.cause)))
	}
	return slog.GroupValue(attrs...)
}
