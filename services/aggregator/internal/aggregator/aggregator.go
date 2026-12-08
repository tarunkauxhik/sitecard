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
)

var fastChecks = [...]string{"headers", "dns_tls", "tech"}

func Run(ctx context.Context, consumer bus.Consumer, store *db.Store, logger *slog.Logger) error {
	handle, err := newResultHandler(store.RecordResult)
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
				if err := store.SweepExpired(sweepCtx); err != nil && sweepCtx.Err() == nil {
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

func newResultHandler(record func(context.Context, string, db.CheckResult, []string) error) (func(context.Context, bus.Message) error, error) {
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
		scanID := fields["scan_id"].(string)
		result := db.CheckResult{
			Check: fields["check"].(string), Status: fields["status"].(string),
			DurationMS: int32(duration), Error: message, Findings: findings,
		}
		err = record(ctx, scanID, result, fastChecks[:])
		if errors.Is(err, db.ErrScanNotFound) {
			return fmt.Errorf("%w: unknown scan ID", bus.ErrPoison)
		}
		if err != nil {
			return fmt.Errorf("record result: %w", err)
		}
		return nil
	}, nil
}
