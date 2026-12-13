// Command api is Sitecard's public HTTP API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/outbox"
	"github.com/tarunkauxhik/sitecard/internal/progress"
	"github.com/tarunkauxhik/sitecard/internal/ratelimit"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/tarunkauxhik/sitecard/services/api/internal/httpapi"
	"go.opentelemetry.io/otel/metric"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	flushTelemetry := telemetry.Setup(context.Background(), "api", logger)

	addr := os.Getenv("API_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8090"
	}

	blockedIPs, err := parseBlockedIPs(os.Getenv("BLOCKED_IPS"))
	if err != nil {
		logger.Error("invalid BLOCKED_IPS configuration", "err", err)
		os.Exit(1)
	}
	guard := netguard.New(netguard.Config{Blocklist: blockedIPs})
	limits, err := ratelimit.New(os.Getenv("REDIS_URL"), logger)
	if err != nil {
		logger.Error("configure API rate limiter", "err", err)
		os.Exit(1)
	}
	defer limits.Close()
	updates, err := progress.Open(os.Getenv("REDIS_URL"))
	if err != nil {
		logger.Error("configure scan progress", "err", err)
		os.Exit(1)
	}
	defer updates.Close()
	cache, err := scancache.Open(os.Getenv("REDIS_URL"))
	if err != nil {
		logger.Error("configure scan cache", "err", err)
		os.Exit(1)
	}
	defer cache.Close()
	trustCF := os.Getenv("TRUST_CF_CONNECTING_IP") == "true"
	browserScansEnabled := os.Getenv("BROWSER_SCANS_ENABLED") == "true"
	allowedOrigins := httpapi.ParseAllowedOrigins(os.Getenv("ALLOWED_ORIGINS"))
	if browserScansEnabled {
		_, _ = telemetry.Meter().Int64ObservableGauge("sitecard.browser.quota_used",
			metric.WithDescription("Browser scan slots spent in the current hourly window"),
			metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
				used, err := limits.BrowserQuotaUsed(ctx)
				if err != nil {
					return err
				}
				o.Observe(used)
				return nil
			}))
		_, _ = telemetry.Meter().Int64ObservableGauge("sitecard.browser.quota_limit",
			metric.WithDescription("Browser scan slots available per hourly window"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				o.Observe(ratelimit.BrowserQuota)
				return nil
			}))
	}

	// Stop cleanly on Ctrl+C or SIGTERM (docker stop), finishing in-flight requests.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var scanStore httpapi.ScanStore
	var relayDone <-chan struct{}
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		store, err := db.Open(ctx, dsn)
		if err != nil {
			logger.Error("configure API", "err", err)
			os.Exit(1)
		}
		defer store.Close()
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			logger.Error("configure AI report storage")
			os.Exit(1)
		}
		defer pool.Close()
		scanStore = scanReportStore{Store: store, pool: pool}
		if brokers := os.Getenv("KAFKA_BROKERS"); brokers != "" {
			relayDone, err = startRelay(ctx, pool, brokers, logger)
			if err != nil {
				logger.Error("configure outbox relay", "err", err)
				os.Exit(1)
			}
		}
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.NewRouter(scanStore, guard, logger, allowedOrigins, limits, trustCF, httpapi.NewScanStreams(updates.Subscribe, ctx.Done()), browserScansEnabled, cache),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("api listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", "err", err)
	}
	if relayDone != nil {
		select {
		case <-relayDone:
		case <-shutdownCtx.Done():
			logger.Warn("outbox relay shutdown timed out")
			os.Exit(1)
		}
	}
	flushTelemetry()
	logger.Info("api stopped")
}

func startRelay(ctx context.Context, pool *pgxpool.Pool, brokers string, logger *slog.Logger) (<-chan struct{}, error) {
	publisher, err := kafka.NewPublisher(brokers)
	if err != nil {
		return nil, errors.New("invalid relay Kafka configuration")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer publisher.Close()
		outbox.New(pool, publisher, logger).Run(ctx)
	}()
	return done, nil
}

func parseBlockedIPs(value string) ([]netip.Addr, error) {
	var addrs []netip.Addr
	for entry := range strings.SplitSeq(value, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, errors.New("expected a comma-separated list of IP addresses")
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}
