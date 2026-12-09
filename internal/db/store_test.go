package db

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestScanTaskSchema(t *testing.T) {
	const schemaPath = "../../contracts/task.schema.json"
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	schema, err := compiler.Compile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	// Verify the deadline is converted to UTC without losing fractional seconds.
	scan := Scan{
		ID:         "0542dee4-6893-46e3-858f-ce12a8375d66",
		URL:        "https://example.com/path",
		DeadlineAt: time.Date(2026, 12, 7, 10, 0, 30, 125000000, time.FixedZone("IST", 5*3600+30*60)),
	}
	for _, kind := range []string{"fast", "browser"} {
		t.Run(kind, func(t *testing.T) {
			payload, err := marshalTask(scan, kind)
			if err != nil {
				t.Fatal(err)
			}
			var task map[string]any
			if err := json.Unmarshal(payload, &task); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(task); err != nil {
				t.Fatal(err)
			}
			if task["scan_id"] != scan.ID || task["url"] != scan.URL || task["kind"] != kind || task["attempt"] != float64(1) || task["deadline"] != "2026-12-07T04:30:30.125Z" {
				t.Fatalf("unexpected payload: %s", payload)
			}
		})
	}
}

func TestStorePostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	pool := store.pool

	token := strings.ToLower(rand.Text())
	domain := token + ".example.com"
	rollbackDomain := "rollback-" + domain
	requested := time.Now().UTC().Truncate(time.Microsecond)
	var firstID, secondID, rollbackID string
	if err := pool.QueryRow(ctx, `SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid()`).Scan(&firstID, &secondID, &rollbackID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, `DELETE FROM outbox WHERE key IN ($1, $2, $3)`, firstID, secondID, rollbackID); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM scans WHERE id IN ($1::text::uuid, $2::text::uuid, $3::text::uuid)`, firstID, secondID, rollbackID); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM sites WHERE domain IN ($1, $2)`, domain, rollbackDomain); err != nil {
			t.Error(err)
		}
	})

	// The apostrophe must round-trip as data through the SQL parameters.
	scan := Scan{ID: firstID, URL: "https://" + domain + "/reader's-guide", Status: "queued", RequestedAt: requested, DeadlineAt: requested.Add(30 * time.Second)}
	if _, err := store.CreateScan(ctx, domain, scan); err != nil {
		t.Fatal(err)
	}
	second := scan
	second.ID = secondID
	second.ExpectedChecks = []string{"headers", "dns_tls", "tech", "perf", "screenshot"}
	if active, err := store.CreateScan(ctx, domain, second); err != nil || active.ID != firstID {
		t.Fatalf("conflict returned %+v, %v; want active scan %s", active, err, firstID)
	}
	second.URL += "/browser"
	if _, err := store.CreateScan(ctx, domain, second); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetScan(ctx, scan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.ExpectedChecks, []string{"headers", "dns_tls", "tech"}) || got.BrowserSkipped {
		t.Fatalf("fast scan defaults = %+v", got)
	}
	if got.ID != scan.ID || got.URL != scan.URL || got.Status != "queued" || !got.RequestedAt.Equal(requested) || got.CompletedAt != nil || len(got.Checks) != 0 {
		t.Fatalf("unexpected scan: %+v", got)
	}
	var scanCount int
	var trigger string
	var deadline time.Time
	if err := pool.QueryRow(ctx, `SELECT count(*), min(scans.trigger), min(scans.deadline_at)
		FROM scans JOIN sites ON sites.id = scans.site_id WHERE sites.domain = $1`, domain).Scan(&scanCount, &trigger, &deadline); err != nil {
		t.Fatal(err)
	}
	if scanCount != 2 || trigger != "user" || !deadline.Equal(scan.DeadlineAt) {
		t.Fatalf("scan count = %d, trigger = %q, deadline = %s", scanCount, trigger, deadline)
	}
	var outboxCount int
	var matches bool
	payload, err := marshalTask(scan, "fast")
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*), bool_and(topic = 'scan.tasks.fast' AND payload = $2::jsonb
		AND published_at IS NULL AND created_at IS NOT NULL) FROM outbox WHERE key = $1`, scan.ID, payload).Scan(&outboxCount, &matches); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 1 || !matches {
		t.Fatalf("outbox count = %d, message matches = %v", outboxCount, matches)
	}
	got, err = store.GetScan(ctx, secondID)
	if err != nil || !slices.Equal(got.ExpectedChecks, second.ExpectedChecks) || got.BrowserSkipped {
		t.Fatalf("browser scan = %+v, err = %v", got, err)
	}
	for _, kind := range []string{"fast", "browser"} {
		payload, err := marshalTask(second, kind)
		if err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*), COALESCE(bool_and(payload = $3::jsonb AND published_at IS NULL), false)
			FROM outbox WHERE key = $1 AND topic = $2`, secondID, "scan.tasks."+kind, payload).Scan(&outboxCount, &matches); err != nil {
			t.Fatal(err)
		}
		if outboxCount != 1 || !matches {
			t.Fatalf("%s outbox count = %d, message matches = %v", kind, outboxCount, matches)
		}
	}

	// Hold a lock that allows reads while forcing the outbox insert to time out.
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	// The advisory lock keeps the aggregator package's tests, which go test runs in parallel, from inserting meanwhile.
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_xact_lock(7262); LOCK TABLE outbox IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	failed := scan
	failed.ExpectedChecks = second.ExpectedChecks
	failed.ID = rollbackID
	failed.URL = "https://" + rollbackDomain
	_, err = store.CreateScan(ctx, rollbackDomain, failed)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "insert outbox") {
		t.Fatalf("outbox insert error = %v, want a timeout", err)
	}
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetScan(ctx, rollbackID); !errors.Is(err, ErrScanNotFound) {
		t.Fatalf("get rolled back scan = %v, want ErrScanNotFound", err)
	}
	var siteExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE domain = $1)`, rollbackDomain).Scan(&siteExists); err != nil {
		t.Fatal(err)
	}
	if siteExists {
		t.Fatal("site survived failed transaction")
	}
}

func openTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	if config.ConnConfig.Database != "sitecard_test" {
		t.Fatal("TEST_DATABASE_URL must name the sitecard_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var database string
	if err := pool.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal(err)
	}
	if database != "sitecard_test" {
		t.Fatalf("connected to %q, want sitecard_test", database)
	}
	return &Store{pool: pool}, ctx
}
