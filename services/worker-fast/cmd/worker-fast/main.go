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
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/tarunkauxhik/sitecard/services/worker-fast/internal/worker"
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	flushTelemetry := telemetry.Setup(ctx, "worker-fast", logger)
	go heartbeat(ctx)
	err := run(ctx, logger, os.Getenv("KAFKA_BROKERS"), os.Getenv("BLOCKED_IPS"))
	stop()
	flushTelemetry()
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
	guard := netguard.New(netguard.Config{Blocklist: blocklist})
	client := guard.NewHTTPClient()
	defer client.CloseIdleConnections()
	w := worker.New(guard, client, publisher, logger)
	logger.Info("worker-fast consuming tasks")
	return consumer.Consume(ctx, "scan.tasks.fast", "worker-fast", w.Handle)
}

// The container healthcheck runs "worker-fast healthcheck", which checks that the
// running process touched this file recently, so the service needs no port.
// ponytail: proves the process is alive, not that Kafka polling makes progress.
var heartbeatPath = filepath.Join(os.TempDir(), "worker-fast.heartbeat")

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
