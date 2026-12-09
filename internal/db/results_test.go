package db

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCompletedSchema(t *testing.T) {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	schema, err := compiler.Compile("../../contracts/completed.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	const id = "0542dee4-6893-46e3-858f-ce12a8375d66"
	at := time.Date(2026, 12, 7, 10, 0, 30, 125000000, time.FixedZone("IST", 5*3600+30*60))
	for _, status := range []string{"done", "partial", "failed"} {
		payload, err := marshalCompleted(id, status, at)
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal(payload, &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); err != nil {
			t.Fatal(err)
		}
		if value["scan_id"] != id || value["status"] != status || value["completed_at"] != "2026-12-07T04:30:30.125Z" {
			t.Fatalf("unexpected payload: %s", payload)
		}
	}
}

func TestRecordResultPostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	headers := CheckResult{Check: "headers", Status: "ok", DurationMS: 37, Findings: json.RawMessage(`[{"id":"headers.hsts_missing","severity":"warning","title":"HSTS is missing"}]`)}
	timeout := CheckResult{Check: "headers", Status: "timeout", DurationMS: 10000, Error: "deadline exceeded", Findings: json.RawMessage("[]")}
	dnsTimeout := timeout
	dnsTimeout.Check = "dns_tls"

	for _, tt := range []struct {
		name     string
		expected []string
		results  []CheckResult
		score    string
	}{
		{"done", []string{"headers"}, []CheckResult{headers}, `{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}`},
		{"partial", []string{"headers", "dns_tls"}, []CheckResult{headers, dnsTimeout}, `{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}`},
		{"failed", []string{"headers"}, []CheckResult{timeout}, noScores},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scan := createResultTestScan(t, ctx, store, time.Minute)
			if _, err := store.pool.Exec(ctx, `UPDATE scans SET expected_checks = $2 WHERE id = $1::text::uuid`, scan.ID, tt.expected); err != nil {
				t.Fatal(err)
			}
			for i, result := range tt.results {
				saved, completed, err := store.RecordResult(ctx, scan.ID, result)
				if err != nil || !saved || (i+1 == len(tt.results) && completed != tt.name) || (i+1 < len(tt.results) && completed != "") {
					t.Fatalf("record result: saved=%v completed=%q err=%v", saved, completed, err)
				}
				if i+1 < len(tt.results) {
					assertScanOutcome(t, ctx, store, scan.ID, "running", 1)
					assertReport(t, ctx, store, scan.ID, "")
					var received time.Time
					if err := store.pool.QueryRow(ctx, `SELECT received_at FROM findings WHERE scan_id = $1::text::uuid AND "check" = 'headers'`, scan.ID).Scan(&received); err != nil {
						t.Fatal(err)
					}
					if saved, completed, err := store.RecordResult(ctx, scan.ID, timeout); err != nil || saved || completed != "" {
						t.Fatalf("duplicate result: saved=%v completed=%q err=%v", saved, completed, err)
					}
					var unchanged bool
					if err := store.pool.QueryRow(ctx, `SELECT status = 'ok' AND duration_ms = 37 AND received_at = $2
						FROM findings WHERE scan_id = $1::text::uuid AND "check" = 'headers'`, scan.ID, received).Scan(&unchanged); err != nil || !unchanged {
						t.Fatalf("duplicate changed the first result: unchanged=%v, err=%v", unchanged, err)
					}
				}
			}
			before := assertScanOutcome(t, ctx, store, scan.ID, tt.name, len(tt.results))
			for _, late := range []CheckResult{tt.results[0], {Check: "tech", Status: "ok", Findings: json.RawMessage("[]")}} {
				if saved, completed, err := store.RecordResult(ctx, scan.ID, late); err != nil || saved || completed != "" {
					t.Fatalf("late result: saved=%v completed=%q err=%v", saved, completed, err)
				}
			}
			after := assertScanOutcome(t, ctx, store, scan.ID, tt.name, len(tt.results))
			assertReport(t, ctx, store, scan.ID, tt.score)
			if !after.CompletedAt.Equal(*before.CompletedAt) {
				t.Fatalf("late result changed completion time from %v to %v", before.CompletedAt, after.CompletedAt)
			}
			for _, result := range tt.results {
				for _, check := range after.Checks {
					if check.Check == result.Check && (check.Status != result.Status || check.DurationMS != result.DurationMS ||
						check.Error != result.Error || len(check.Findings) == 0) {
						t.Fatalf("check = %+v, want %+v", check, result)
					}
				}
			}
		})
	}
	if _, _, err := store.RecordResult(ctx, "00000000-0000-0000-0000-000000000000", headers); !errors.Is(err, ErrScanNotFound) {
		t.Fatalf("record result for absent scan: %v", err)
	}
}

func TestBotProtectionResultPostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	scan := createResultTestScan(t, ctx, store, time.Minute)
	if _, err := store.pool.Exec(ctx, `UPDATE scans SET expected_checks = '{headers,dns_tls}' WHERE id = $1::text::uuid`, scan.ID); err != nil {
		t.Fatal(err)
	}
	for _, check := range []CheckResult{
		{Check: "headers", Status: "ok", BlockedByBotProtection: true, Findings: json.RawMessage(`[{"id":"bot_protection.blocked","severity":"warning","title":"Bot protection blocked the scan (Cloudflare)","evidence":"Cloudflare"}]`)},
		{Check: "dns_tls", Status: "ok", Findings: json.RawMessage(`[]`)},
	} {
		if saved, _, err := store.RecordResult(ctx, scan.ID, check); err != nil || !saved {
			t.Fatalf("record %s: saved=%v, err=%v", check.Check, saved, err)
		}
	}
	got := assertScanOutcome(t, ctx, store, scan.ID, "done", 2)
	if got.Checks[0].BlockedByBotProtection || !got.Checks[1].BlockedByBotProtection {
		t.Fatalf("unexpected flags: %+v", got.Checks)
	}
	assertReport(t, ctx, store, scan.ID, `{"overall":100,"grade":"A","checks":{"headers":null,"dns_tls":100}}`)
}

func TestSweepExpiredPostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	queued := createResultTestScan(t, ctx, store, -time.Minute)
	running := createResultTestScan(t, ctx, store, -time.Minute)
	locked := createResultTestScan(t, ctx, store, -time.Minute)
	inGrace := createResultTestScan(t, ctx, store, time.Minute)
	if _, _, err := store.RecordResult(ctx, running.ID, CheckResult{Check: "headers", Status: "ok", Findings: json.RawMessage("[]")}); err != nil {
		t.Fatal(err)
	}
	lock, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, `SELECT id FROM scans WHERE id = $1::text::uuid FOR UPDATE`, locked.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE scans SET deadline_at = now() - interval '1 second' WHERE id = $1::text::uuid`, inGrace.ID); err != nil {
		t.Fatal(err)
	}
	completed := map[string]string{}
	notify := func(id, status string) {
		if _, ok := completed[id]; ok {
			t.Fatalf("sweeper repeated %s", id)
		}
		completed[id] = status
		got, err := store.GetScan(ctx, id)
		if err != nil || got.Status != status || got.Score == nil {
			t.Fatalf("sweeper reported before commit: scan = %+v, err = %v", got, err)
		}
	}
	if err := store.SweepExpired(ctx, notify); err != nil {
		t.Fatal(err)
	}
	assertScanOutcome(t, ctx, store, inGrace.ID, "queued", 0)
	assertScanOutcome(t, ctx, store, queued.ID, "failed", 0)
	assertScanOutcome(t, ctx, store, running.ID, "partial", 1)
	assertScanOutcome(t, ctx, store, locked.ID, "queued", 0)
	assertReport(t, ctx, store, inGrace.ID, "")
	assertReport(t, ctx, store, locked.ID, "")
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SweepExpired(ctx, notify); err != nil {
		t.Fatal(err)
	}
	assertScanOutcome(t, ctx, store, locked.ID, "failed", 0)
	assertScanOutcome(t, ctx, store, queued.ID, "failed", 0)
	assertScanOutcome(t, ctx, store, running.ID, "partial", 1)
	assertReport(t, ctx, store, locked.ID, noScores)
	if len(completed) != 3 || completed[queued.ID] != "failed" || completed[running.ID] != "partial" || completed[locked.ID] != "failed" {
		t.Fatalf("unexpected sweep completions: %+v", completed)
	}
	assertReport(t, ctx, store, queued.ID, noScores)
	assertReport(t, ctx, store, running.ID, `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":null}}`)
}

func TestReportCompletionRollsBackPostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	scan := createResultTestScan(t, ctx, store, time.Minute)
	if _, err := store.pool.Exec(ctx, `UPDATE scans SET expected_checks = '{headers}' WHERE id = $1::text::uuid`, scan.ID); err != nil {
		t.Fatal(err)
	}
	lock, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	// The advisory lock keeps the aggregator package's tests, which go test runs in parallel, from inserting meanwhile.
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_xact_lock(7262); LOCK TABLE outbox IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	result := CheckResult{Check: "headers", Status: "ok", Findings: json.RawMessage("[]")}
	saved, completed, err := store.RecordResult(ctx, scan.ID, result)
	if saved || completed != "" || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "insert completion outbox") {
		t.Fatalf("record result: saved=%v completed=%q err=%v, want a timeout inserting the completion outbox row", saved, completed, err)
	}
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	assertScanOutcome(t, ctx, store, scan.ID, "queued", 0)
	assertReport(t, ctx, store, scan.ID, "")
	if _, _, err := store.RecordResult(ctx, scan.ID, result); err != nil {
		t.Fatal(err)
	}
	assertReport(t, ctx, store, scan.ID, `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":null}}`)
}

const noScores = `{"overall":null,"grade":null,"checks":{"headers":null,"dns_tls":null}}`

func assertReport(t *testing.T, ctx context.Context, store *Store, id, want string) {
	t.Helper()
	var count int
	var matches bool
	if err := store.pool.QueryRow(ctx, `SELECT count(*), COALESCE(bool_and(score_version = 2 AND created_at IS NOT NULL
		AND scores = NULLIF($2, '')::jsonb), false) FROM reports WHERE scan_id = $1::text::uuid`, id, want).Scan(&count, &matches); err != nil {
		t.Fatal(err)
	}
	scan, err := store.GetScan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if want == "" {
		if count != 0 || scan.Score != nil {
			t.Fatalf("found %d reports and scan score %+v before completion", count, scan.Score)
		}
		return
	}
	if count != 1 || !matches || scan.Score == nil || scan.Score.Version != 2 {
		t.Fatalf("report count = %d, scores match = %t, scan score = %+v, want one version 2 report with %s", count, matches, scan.Score, want)
	}
	scores, err := json.Marshal(scan.Score.Scores)
	if err != nil || string(scores) != want {
		t.Fatalf("scan scores = %s, err = %v, want %s", scores, err, want)
	}
}

func createResultTestScan(t *testing.T, ctx context.Context, store *Store, untilDeadline time.Duration) Scan {
	t.Helper()
	domain := strings.ToLower(rand.Text()) + ".example.com"
	requested := time.Now().UTC()
	scan := Scan{URL: "https://" + domain, Status: "queued", RequestedAt: requested, DeadlineAt: requested.Add(untilDeadline)}
	if err := store.pool.QueryRow(ctx, `SELECT gen_random_uuid()`).Scan(&scan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateScan(ctx, domain, scan); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, query := range []string{
			`DELETE FROM outbox WHERE key = $1`,
			`DELETE FROM findings WHERE scan_id = $1::text::uuid`,
			`DELETE FROM reports WHERE scan_id = $1::text::uuid`,
			`DELETE FROM scans WHERE id = $1::text::uuid`,
		} {
			if _, err := store.pool.Exec(ctx, query, scan.ID); err != nil {
				t.Error(err)
			}
		}
		if _, err := store.pool.Exec(ctx, `DELETE FROM sites WHERE domain = $1`, domain); err != nil {
			t.Error(err)
		}
	})
	return scan
}

func assertScanOutcome(t *testing.T, ctx context.Context, store *Store, id, status string, checkCount int) Scan {
	t.Helper()
	scan, err := store.GetScan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	terminal := status != "running" && status != "queued"
	if scan.Status != status || (scan.CompletedAt != nil) != terminal || len(scan.Checks) != checkCount {
		t.Fatalf("scan = %+v, want status %s, terminal=%v and %d checks", scan, status, terminal, checkCount)
	}
	var count int
	var matches bool
	if err := store.pool.QueryRow(ctx, `SELECT count(*), COALESCE(bool_and(payload->>'scan_id' = $1
		AND payload->>'status' = $2 AND (payload->>'completed_at')::timestamptz = $3::timestamptz), false)
		FROM outbox WHERE topic = 'scan.completed' AND key = $1`, id, status, scan.CompletedAt).Scan(&count, &matches); err != nil {
		t.Fatal(err)
	}
	if terminal && (count != 1 || !matches) || !terminal && count != 0 {
		t.Fatalf("completion count = %d, payload matches = %v, terminal = %v", count, matches, terminal)
	}
	return scan
}
