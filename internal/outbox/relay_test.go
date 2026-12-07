package outbox

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/tarunkauxhik/sitecard/internal/db/migrations"
)

type publishFunc func(context.Context, string, string, []byte) error

func (f publishFunc) Publish(ctx context.Context, topic, key string, value []byte) error {
	return f(ctx, topic, key, value)
}

func TestRelayPostgres(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Run("publishes and marks rows in order", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "one", "two")
		var keys []string
		relay := New(pool, publishFunc(func(_ context.Context, topic, key string, value []byte) error {
			var payload map[string]string
			if err := json.Unmarshal(value, &payload); err != nil {
				return err
			}
			if topic != "scan.tasks.fast" || payload["scan_id"] != key {
				t.Errorf("unexpected message: %q %q %s", topic, key, value)
			}
			keys = append(keys, key)
			return nil
		}), logger)
		if count, err := relay.publishBatch(ctx); count != 2 || err != nil {
			t.Fatalf("publishBatch = (%d, %v), want (2, nil)", count, err)
		}
		if !reflect.DeepEqual(keys, []string{"one", "two"}) {
			t.Fatalf("published keys = %v", keys)
		}
		checkPublished(t, ctx, pool, "one", "two")
	})

	t.Run("rolls back the whole batch on publish failure", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "one", "two")
		publishErr := errors.New("broker unavailable")
		var attempts []string
		relay := New(pool, publishFunc(func(_ context.Context, _, key string, _ []byte) error {
			attempts = append(attempts, key)
			if key == "two" && len(attempts) == 2 {
				return publishErr
			}
			return nil
		}), logger)
		if count, err := relay.publishBatch(ctx); count != 0 || !errors.Is(err, publishErr) {
			t.Fatalf("publishBatch = (%d, %v), want (0, %v)", count, err, publishErr)
		}
		checkPublished(t, ctx, pool)
		if count, err := relay.publishBatch(ctx); count != 2 || err != nil {
			t.Fatalf("retry = (%d, %v), want (2, nil)", count, err)
		}
		if !reflect.DeepEqual(attempts, []string{"one", "two", "one", "two"}) {
			t.Fatalf("publish attempts = %v", attempts)
		}
		checkPublished(t, ctx, pool, "one", "two")
	})

	t.Run("a canceled batch releases its row locks", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "pending")
		batchCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		publisher := publishFunc(func(ctx context.Context, _, _ string, _ []byte) error {
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
				t.Error("publish context has no 15-second batch deadline")
			}
			cancel()
			return ctx.Err()
		})
		if count, err := New(pool, publisher, logger).publishBatch(batchCtx); count != 0 || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled batch = (%d, %v), want (0, context.Canceled)", count, err)
		}
		checkPublished(t, ctx, pool)
		publisher = func(context.Context, string, string, []byte) error { return nil }
		if count, err := New(pool, publisher, logger).publishBatch(ctx); count != 1 || err != nil {
			t.Fatalf("retry = (%d, %v), want (1, nil)", count, err)
		}
	})

	t.Run("concurrent relays skip locked rows", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "locked")
		locked := make(chan string, 1)
		release := make(chan struct{})
		defer close(release)
		first := New(pool, publishFunc(func(ctx context.Context, _, key string, _ []byte) error {
			locked <- key
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}), logger)
		firstDone := make(chan error, 1)
		go func() {
			_, err := first.publishBatch(ctx)
			firstDone <- err
		}()
		select {
		case key := <-locked:
			if key != "locked" {
				t.Fatalf("first relay published %q", key)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		insertRows(t, ctx, pool, "available")
		var keys []string
		second := New(pool, publishFunc(func(_ context.Context, _, key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}), logger)
		if count, err := second.publishBatch(ctx); count != 1 || err != nil {
			t.Fatalf("second relay = (%d, %v), want (1, nil)", count, err)
		}
		if !reflect.DeepEqual(keys, []string{"available"}) {
			t.Fatalf("second relay published %v", keys)
		}
		checkPublished(t, ctx, pool, "available")
		// Unblock the first relay and verify it commits its own row.
		select {
		case release <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := <-firstDone; err != nil {
			t.Fatal(err)
		}
		checkPublished(t, ctx, pool, "locked", "available")
	})

	t.Run("shutdown finishes the active batch", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "active")
		started, release := make(chan struct{}, 1), make(chan struct{})
		defer close(release)
		relay := New(pool, publishFunc(func(ctx context.Context, _, _ string, _ []byte) error {
			started <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}), logger)
		runCtx, stop := context.WithCancel(ctx)
		defer stop()
		done := make(chan struct{})
		go func() {
			defer close(done)
			relay.Run(runCtx)
		}()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		stop()
		insertRows(t, ctx, pool, "later")
		select {
		case release <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		checkPublished(t, ctx, pool, "active")
	})

	t.Run("prunes only old published rows", func(t *testing.T) {
		ctx, pool := testOutbox(t)
		insertRows(t, ctx, pool, "pending", "recent", "expired")
		if _, err := pool.Exec(ctx, `UPDATE outbox SET published_at = now() - interval '25 hours' WHERE key = 'expired';
			UPDATE outbox SET published_at = now() WHERE key = 'recent';
			UPDATE outbox SET created_at = now() - interval '48 hours' WHERE key = 'pending'`); err != nil {
			t.Fatal(err)
		}
		if err := New(pool, nil, logger).prune(ctx); err != nil {
			t.Fatal(err)
		}
		rows, err := pool.Query(ctx, `SELECT key FROM outbox ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || !reflect.DeepEqual(keys, []string{"pending", "recent"}) {
			t.Fatalf("remaining keys = %v, err = %v", keys, err)
		}
	})
}

func testOutbox(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil || config.ConnConfig.Database != "sitecard_test" {
		t.Fatal("TEST_DATABASE_URL must name the sitecard_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	schema := "outbox_test_" + strings.ToLower(rand.Text())
	identifier := pgx.Identifier{schema}.Sanitize()
	admin, err := pgx.ConnectConfig(ctx, config.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = admin.Close(ctx)
	})
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+identifier+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config.ConnConfig.RuntimeParams["search_path"] = schema
	conn := stdlib.OpenDB(*config.ConnConfig)
	defer conn.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

func insertRows(t *testing.T, ctx context.Context, pool *pgxpool.Pool, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, err := pool.Exec(ctx, `INSERT INTO outbox (topic, key, payload)
			VALUES ('scan.tasks.fast', $1::text, jsonb_build_object('scan_id', $1::text))`, key); err != nil {
			t.Fatal(err)
		}
	}
}

func checkPublished(t *testing.T, ctx context.Context, pool *pgxpool.Pool, want ...string) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT key FROM outbox WHERE published_at IS NOT NULL ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(keys, want) {
		t.Fatalf("published rows = %v, err = %v, want %v", keys, err, want)
	}
}
