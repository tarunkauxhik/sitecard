// Command aggregator persists scan results and finalizes scans.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/progress"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/tarunkauxhik/sitecard/services/aggregator/internal/aggregator"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		if err := checkHeartbeat(heartbeatPath, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	flushTelemetry := telemetry.Setup(ctx, "aggregator", logger)
	go heartbeat(ctx)
	err := run(ctx, logger, os.Getenv("DATABASE_URL"), os.Getenv("KAFKA_BROKERS"), os.Getenv("REDIS_URL"))
	stop()
	flushTelemetry()
	if err != nil {
		logger.Error("aggregator stopped", "err", err)
		os.Exit(1)
	}
	logger.Info("aggregator stopped")
}

func run(ctx context.Context, logger *slog.Logger, dsn, brokers, redisURL string) error {
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	updates, err := progress.Open(redisURL)
	if err != nil {
		return fmt.Errorf("configure scan progress: %w", err)
	}
	defer updates.Close()
	cache, err := scancache.Open(redisURL)
	if err != nil {
		return fmt.Errorf("configure scan cache: %w", err)
	}
	defer cache.Close()
	consumer, err := kafka.NewConsumer(brokers)
	if err != nil {
		return fmt.Errorf("configure result consumer: %w", err)
	}
	store, err := db.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	return aggregator.Run(ctx, consumer, store, logger, updates.Publish, cache)
}

// The container healthcheck runs "aggregator healthcheck", which checks that the
// running process touched this file recently, so the service needs no port.
// ponytail: proves the process is alive, not that Kafka polling makes progress.
var heartbeatPath = filepath.Join(os.TempDir(), "aggregator.heartbeat")

const heartbeatEvery = 10 * time.Second

func heartbeat(ctx context.Context) {
	ticker := time.NewTicker(heartbeatEvery)
	defer ticker.Stop()
	for {
		// A failed write shows up as a failed healthcheck, which is where it matters.
		_ = os.WriteFile(heartbeatPath, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func checkHeartbeat(path string, now time.Time) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("heartbeat: %w", err)
	}
	if age := now.Sub(info.ModTime()); age > 3*heartbeatEvery {
		return fmt.Errorf("heartbeat is %s old", age.Round(time.Second))
	}
	return nil
}
