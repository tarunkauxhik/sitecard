package db

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestScanTraceWithUnreachableCollectorPostgres(t *testing.T) {
	store, ctx := openTestStore(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	flush := telemetry.Setup(ctx, "test", slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		otel.SetTracerProvider(tracenoop.NewTracerProvider())
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	started := time.Now()

	requestCtx, span := telemetry.Tracer().Start(ctx, "POST /v1/scans")
	want := telemetry.Traceparent(requestCtx)
	finished := createResultTestScan(t, requestCtx, store, time.Minute)
	expired := createResultTestScan(t, requestCtx, store, -time.Minute)
	span.End()
	if want == "" {
		t.Fatal("telemetry did not start")
	}
	if got := outboxTraceparent(t, ctx, store, finished.ID, "scan.tasks.fast"); got != want {
		t.Fatalf("task row traceparent = %q, want %q", got, want)
	}

	// Result path: the result handler's ctx carries the scan's trace into the completion row.
	for _, check := range ScanChecks(false) {
		if _, _, err := store.RecordResult(requestCtx, finished.ID, CheckResult{Check: check, Status: "ok", Findings: json.RawMessage("[]")}); err != nil {
			t.Fatal(err)
		}
	}
	assertScanOutcome(t, ctx, store, finished.ID, "done", 3)
	if got := outboxTraceparent(t, ctx, store, finished.ID, "scan.completed"); got != want {
		t.Fatalf("completion row traceparent = %q, want %q", got, want)
	}

	// Deadline path: the sweeper has no trace in ctx and continues the task row's trace.
	if err := store.SweepExpired(ctx, func(string, string) {}); err != nil {
		t.Fatal(err)
	}
	assertScanOutcome(t, ctx, store, expired.ID, "failed", 0)
	if got := outboxTraceparent(t, ctx, store, expired.ID, "scan.completed"); got != want {
		t.Fatalf("swept completion traceparent = %q, want %q", got, want)
	}

	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("an unreachable collector slowed the scan path to %s", elapsed)
	}
	flushStarted := time.Now()
	flush()
	if elapsed := time.Since(flushStarted); elapsed > 4*time.Second {
		t.Fatalf("flush took %s, want it bounded by the flush timeout", elapsed)
	}
}

func outboxTraceparent(t *testing.T, ctx context.Context, store *Store, key, topic string) string {
	t.Helper()
	var traceparent *string
	if err := store.pool.QueryRow(ctx, `SELECT traceparent FROM outbox WHERE key = $1 AND topic = $2`, key, topic).Scan(&traceparent); err != nil {
		t.Fatal(err)
	}
	if traceparent == nil {
		return ""
	}
	return *traceparent
}
