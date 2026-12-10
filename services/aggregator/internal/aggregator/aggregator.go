package aggregator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/tarunkauxhik/sitecard/contracts"
	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/progress"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// Both workers report duration_ms, so one histogram here covers every check.
var checkDuration, _ = telemetry.Meter().Int64Histogram("sitecard.check.duration",
	metric.WithDescription("Check run time reported by the workers, by check and status"),
	metric.WithUnit("ms"),
	metric.WithExplicitBucketBoundaries(50, 100, 250, 500, 1000, 2500, 5000, 10000, 20000, 30000, 45000))

type publishProgress func(context.Context, string, progress.Event) error
type notifyProgress func(context.Context, string, progress.Event)

func Run(ctx context.Context, consumer bus.Consumer, store *db.Store, logger *slog.Logger, publish publishProgress, cache *scancache.Redis) error {
	notify := scanNotifier(store, logger, publish, cache)
	handle, err := newResultHandler(store.RecordResult, notify)
	if err != nil {
		return fmt.Errorf("configure result handler: %w", err)
	}

	sweepCtx, stop := context.WithCancel(ctx)
	sweeperDone := make(chan struct{})
	go func() {
		defer close(sweeperDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sweepCtx.Done():
				return
			case <-ticker.C:
				err := store.SweepExpired(sweepCtx, func(id, status string) {
					notify(sweepCtx, id, progress.Event{Type: "completed", Status: status})
				})
				if err != nil && sweepCtx.Err() == nil {
					logger.ErrorContext(sweepCtx, "sweep expired scans", "err", err)
				}
			}
		}
	}()
	logger.Info("aggregator consuming results")
	err = consumer.Consume(ctx, "scan.results", "aggregator", handle)
	stop()
	<-sweeperDone
	return err
}

func scanNotifier(store *db.Store, logger *slog.Logger, publish publishProgress, cache *scancache.Redis) notifyProgress {
	notify := progressNotifier(logger, publish)
	return func(ctx context.Context, id string, event progress.Event) {
		if event.Type == "completed" && cache.Enabled() {
			scan, err := store.GetScanSummary(ctx, id)
			if err != nil {
				logger.WarnContext(ctx, "read scan for cache failed", "scan_id", id, "err", err)
			} else if err := cache.Complete(ctx, scancache.KeyForURL(scan.URL), id, scan.CacheEligible); err != nil {
				logger.WarnContext(ctx, "update completed scan cache failed", "scan_id", id)
			}
		}
		notify(ctx, id, event)
	}
}

func progressNotifier(logger *slog.Logger, publish publishProgress) notifyProgress {
	return func(ctx context.Context, id string, event progress.Event) {
		ctx, cancel := context.WithTimeout(ctx, progress.RedisTimeout)
		defer cancel()
		if err := publish(ctx, id, event); err != nil {
			logger.WarnContext(ctx, "publish scan progress failed", "scan_id", id, "event_type", event.Type)
		}
	}
}

func newResultHandler(record func(context.Context, string, db.CheckResult) (bool, string, error), notify notifyProgress) (func(context.Context, bus.Message) error, error) {
	document, err := jsonschema.UnmarshalJSON(strings.NewReader(contracts.ResultSchema))
	if err != nil {
		return nil, fmt.Errorf("decode result schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	const schemaName = "result.schema.json"
	if err := compiler.AddResource(schemaName, document); err != nil {
		return nil, fmt.Errorf("register result schema: %w", err)
	}
	schema, err := compiler.Compile(schemaName)
	if err != nil {
		return nil, fmt.Errorf("compile result schema: %w", err)
	}

	return func(ctx context.Context, msg bus.Message) error {
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(msg.Value))
		if err != nil {
			return fmt.Errorf("%w: cannot decode result", bus.ErrPoison)
		}
		if err := schema.Validate(value); err != nil {
			return fmt.Errorf("%w: invalid result", bus.ErrPoison)
		}
		fields := value.(map[string]any)
		duration, err := fields["duration_ms"].(json.Number).Float64()
		if err != nil || duration > math.MaxInt32 {
			return fmt.Errorf("%w: result duration exceeds storage range", bus.ErrPoison)
		}
		findings, err := json.Marshal(fields["findings"])
		if err != nil {
			return fmt.Errorf("%w: cannot encode findings", bus.ErrPoison)
		}
		message, _ := fields["error"].(string)
		botProtection, _ := fields["blocked_by_bot_protection"].(bool)
		scanID := fields["scan_id"].(string)
		check := fields["check"].(string)
		result := db.CheckResult{
			Check: check, Status: fields["status"].(string),
			DurationMS: int32(duration), Error: message, Findings: findings,
			BlockedByBotProtection: botProtection && check != "dns_tls",
		}
		ctx, span := telemetry.Tracer().Start(ctx, "aggregate result", traceAttrs(scanID, result))
		defer span.End()
		saved, completed, err := record(ctx, scanID, result)
		if errors.Is(err, db.ErrScanNotFound) {
			return fmt.Errorf("%w: unknown scan ID", bus.ErrPoison)
		}
		if err != nil {
			return fmt.Errorf("record result: %w", err)
		}
		if saved {
			// Counted once per stored result, so redelivered messages do not skew it.
			checkDuration.Record(ctx, int64(result.DurationMS), metric.WithAttributes(
				attribute.String("check", result.Check), attribute.String("status", result.Status)))
			span.SetAttributes(attribute.Bool("sitecard.saved", true), attribute.String("sitecard.completed", completed))
		}
		if saved && notify != nil {
			event := progress.Event{Type: "check", Check: result.Check, Status: result.Status}
			if completed != "" {
				// The terminal update includes the result that completed the scan.
				event = progress.Event{Type: "completed", Status: completed}
			}
			notify(ctx, scanID, event)
		}
		return nil
	}, nil
}

func traceAttrs(scanID string, result db.CheckResult) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String("sitecard.scan_id", scanID),
		attribute.String("sitecard.check", result.Check), attribute.String("sitecard.check.status", result.Status))
}
