// Command worker-fast runs Sitecard's fast checks.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/services/worker-fast/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger, os.Getenv("KAFKA_BROKERS"), os.Getenv("BLOCKED_IPS"))
	stop()
	if err != nil {
		logger.Error("worker-fast stopped", "err", err)
		os.Exit(1)
	}
	logger.Info("worker-fast stopped")
}

func run(ctx context.Context, logger *slog.Logger, brokers, blockedIPs string) error {
	var blocklist []netip.Addr
	for entry := range strings.SplitSeq(blockedIPs, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		ip, err := netip.ParseAddr(entry)
		if err != nil {
			return errors.New("BLOCKED_IPS must be a comma-separated list of IP addresses")
		}
		blocklist = append(blocklist, ip)
	}
	consumer, err := kafka.NewConsumer(brokers)
	if err != nil {
		return fmt.Errorf("configure task consumer: %w", err)
	}
	publisher, err := kafka.NewPublisher(brokers)
	if err != nil {
		return fmt.Errorf("configure result publisher: %w", err)
	}
	defer publisher.Close()
	client := netguard.New(netguard.Config{Blocklist: blocklist}).NewHTTPClient()
	defer client.CloseIdleConnections()
	w := worker.New(client, publisher, logger)
	logger.Info("worker-fast consuming tasks")
	return consumer.Consume(ctx, "scan.tasks.fast", "worker-fast", w.Handle)
}
