package aggregator

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/progress"
)

func TestHandleResult(t *testing.T) {
	const id = "0542dee4-6893-46e3-858f-ce12a8375d66"
	const valid = `{"version":1,"scan_id":"` + id + `","check":"headers","status":"timeout","duration_ms":10,"error":"deadline exceeded","findings":[]}`
	temporaryFailure := errors.New("store unavailable")
	for _, tt := range []struct {
		name     string
		change   func(map[string]any)
		raw      string
		storeErr error
		wantErr  error
		calls    int
	}{
		{name: "valid", calls: 1},
		{name: "missing scan", storeErr: db.ErrScanNotFound, wantErr: bus.ErrPoison, calls: 1},
		{name: "retryable store error", storeErr: temporaryFailure, wantErr: temporaryFailure, calls: 1},
		{name: "invalid JSON", raw: "{", wantErr: bus.ErrPoison},
		{name: "trailing value", raw: valid + " {}", wantErr: bus.ErrPoison},
		{name: "version", change: setResultField("version", 2), wantErr: bus.ErrPoison},
		{name: "scan ID", change: setResultField("scan_id", "invalid"), wantErr: bus.ErrPoison},
		{name: "check", change: setResultField("check", "unknown"), wantErr: bus.ErrPoison},
		{name: "status", change: setResultField("status", "done"), wantErr: bus.ErrPoison},
		{name: "missing duration", change: func(m map[string]any) { delete(m, "duration_ms") }, wantErr: bus.ErrPoison},
		{name: "negative duration", change: setResultField("duration_ms", -1), wantErr: bus.ErrPoison},
		{name: "duration overflow", change: setResultField("duration_ms", int64(1)<<31), wantErr: bus.ErrPoison},
		{name: "missing findings", change: func(m map[string]any) { delete(m, "findings") }, wantErr: bus.ErrPoison},
		{name: "null findings", change: setResultField("findings", nil), wantErr: bus.ErrPoison},
		{name: "incomplete finding", change: setResultField("findings", []any{map[string]any{"id": "headers.hsts_missing"}}), wantErr: bus.ErrPoison},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload := []byte(valid)
			if tt.raw != "" {
				payload = []byte(tt.raw)
			}
			if tt.change != nil {
				var fields map[string]any
				if err := json.Unmarshal(payload, &fields); err != nil {
					t.Fatal(err)
				}
				tt.change(fields)
				var err error
				payload, err = json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			handle, err := newResultHandler(func(_ context.Context, scanID string, result db.CheckResult, expected []string) (bool, string, error) {
				calls++
				if scanID != id || !slices.Equal(expected, []string{"headers", "dns_tls", "tech"}) ||
					result.Check != "headers" || result.Status != "timeout" || result.DurationMS != 10 ||
					result.Error != "deadline exceeded" || string(result.Findings) != "[]" {
					t.Fatalf("unexpected result for %s: %+v; expected checks: %v", scanID, result, expected)
				}
				return tt.storeErr == nil, "", tt.storeErr
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = handle(t.Context(), bus.Message{Value: payload})
			if !errors.Is(err, tt.wantErr) || calls != tt.calls {
				t.Fatalf("handler error = %v, calls = %d, want %v and %d", err, calls, tt.wantErr, tt.calls)
			}
		})
	}
}

func TestRedisFailureDoesNotFailResultHandler(t *testing.T) {
	const id = "0542dee4-6893-46e3-858f-ce12a8375d66"
	var logOutput strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	var recorded bool
	notify := progressNotifier(logger, func(ctx context.Context, scanID string, event progress.Event) error {
		remaining, ok := ctx.Deadline()
		if !ok || time.Until(remaining) > 200*time.Millisecond {
			t.Errorf("publish does not have a 200 ms deadline: %v", remaining)
		}
		if !recorded || scanID != id || event != (progress.Event{Type: "check", Check: "headers", Status: "ok"}) {
			t.Errorf("unexpected publish for %s after record=%v: %+v", scanID, recorded, event)
		}
		return errors.New("redis unavailable")
	})
	handle, err := newResultHandler(func(context.Context, string, db.CheckResult, []string) (bool, string, error) {
		recorded = true
		return true, "", nil
	}, notify)
	if err != nil {
		t.Fatal(err)
	}
	msg := bus.Message{Value: []byte(`{"version":1,"scan_id":"` + id + `","check":"headers","status":"ok","duration_ms":10,"findings":[]}`)}
	if err := handle(t.Context(), msg); err != nil {
		t.Fatalf("Redis failure reached Kafka handler: %v", err)
	}
	if !strings.Contains(logOutput.String(), `"level":"WARN"`) || !strings.Contains(logOutput.String(), `"scan_id":"`+id+`"`) {
		t.Fatalf("publish failure did not log a warning with scan ID: %s", &logOutput)
	}
}

func TestFastScanWaitsForAllThreeChecks(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "sitecard_test" {
		t.Fatal("TEST_DATABASE_URL must name the sitecard_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var events []progress.Event
	handle, err := newResultHandler(store.RecordResult, func(ctx context.Context, id string, event progress.Event) {
		stored, err := store.GetScan(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == "completed" && (stored.Status != event.Status || stored.Score == nil) {
			t.Fatalf("completion published before committing the report: %+v", stored)
		}
		if event.Type == "check" && !slices.ContainsFunc(stored.Checks, func(check db.CheckResult) bool {
			return check.Check == event.Check && check.Status == event.Status
		}) {
			t.Fatalf("check published before committing the result: %+v", stored)
		}
		events = append(events, event)
	})
	if err != nil {
		t.Fatal(err)
	}
	domain := strings.ToLower(rand.Text()) + ".example.com"
	scan := db.Scan{URL: "https://" + domain, RequestedAt: time.Now(), Status: "queued"}
	scan.DeadlineAt = scan.RequestedAt.Add(time.Minute)
	if err := conn.QueryRow(ctx, "SELECT gen_random_uuid()").Scan(&scan.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateScan(ctx, domain, scan); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, query := range []string{
			"DELETE FROM outbox WHERE key = $1",
			"DELETE FROM findings WHERE scan_id = $1::text::uuid",
			"DELETE FROM reports WHERE scan_id = $1::text::uuid",
			"DELETE FROM scans WHERE id = $1::text::uuid",
		} {
			if _, err := conn.Exec(ctx, query, scan.ID); err != nil {
				t.Error(err)
			}
		}
		if _, err := conn.Exec(ctx, "DELETE FROM sites WHERE domain = $1", domain); err != nil {
			t.Error(err)
		}
	}()
	for _, step := range []struct {
		check, status string
		checkCount    int
	}{
		{"headers", "running", 1},
		{"headers", "running", 1},
		{"dns_tls", "running", 2},
		{"tech", "done", 3},
	} {
		payload := []byte(`{"version":1,"scan_id":"` + scan.ID + `","check":"` + step.check +
			`","status":"ok","duration_ms":10,"findings":[]}`)
		if err := handle(ctx, bus.Message{Value: payload}); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetScan(ctx, scan.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != step.status || len(got.Checks) != step.checkCount || (got.CompletedAt != nil) != (step.status == "done") {
			t.Fatalf("after %s, scan = %+v, want %s with %d checks", step.check, got, step.status, step.checkCount)
		}
		if (got.Score != nil) != (step.status == "done") {
			t.Fatalf("after %s, scan status = %s and score = %+v", step.check, step.status, got.Score)
		}
	}
	wantEvents := []progress.Event{
		{Type: "check", Check: "headers", Status: "ok"},
		{Type: "check", Check: "dns_tls", Status: "ok"},
		{Type: "completed", Status: "done"},
	}
	if !slices.Equal(events, wantEvents) {
		t.Fatalf("events = %+v, want %+v", events, wantEvents)
	}
}

func setResultField(key string, value any) func(map[string]any) {
	return func(fields map[string]any) { fields[key] = value }
}
