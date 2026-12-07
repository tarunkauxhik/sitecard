// Command aggregator persists scan results and finalizes scans.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/services/aggregator/internal/aggregator"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger, os.Getenv("DATABASE_URL"), os.Getenv("KAFKA_BROKERS"))
	stop()
	if err != nil {
		logger.Error("aggregator stopped", "err", err)
		os.Exit(1)
	}
	logger.Info("aggregator stopped")
}

func run(ctx context.Context, logger *slog.Logger, dsn, brokers string) error {
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	consumer, err := kafka.NewConsumer(brokers)
	if err != nil {
		return fmt.Errorf("configure result consumer: %w", err)
	}
	store, err := db.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	return aggregator.Run(ctx, consumer, store, logger)
}
