// Package telemetry sets up OpenTelemetry tracing and metrics for Sitecard's Go services.
package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	scope = "github.com/tarunkauxhik/sitecard"
	// Export runs on SDK goroutines, so these bound only how long telemetry holds its own data.
	exportTimeout  = 5 * time.Second
	metricInterval = 60 * time.Second
	queueSize      = 2048
	// Docker's default stop grace period is 10 s, and the API already spends part of it draining.
	flushTimeout = 3 * time.Second
)

// Setup installs OTLP/HTTP export when OTEL_EXPORTER_OTLP_ENDPOINT is set and returns a
// flush to call on shutdown. Without the endpoint nothing is installed: the global
// providers stay no-op and no trace headers are written to Kafka or the outbox.
// A setup failure logs a warning and leaves telemetry off; it never stops the service.
// service is the default service.name; OTEL_SERVICE_NAME overrides it.
func Setup(ctx context.Context, service string, logger *slog.Logger) (flush func()) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func() {}
	}
	flush, err := setup(ctx, service, logger)
	if err != nil {
		// Exporter errors can repeat the endpoint, so only the type is logged.
		logger.Warn("telemetry disabled after a setup error", "type", fmt.Sprintf("%T", err))
		return func() {}
	}
	return flush
}

func setup(ctx context.Context, service string, logger *slog.Logger) (func(), error) {
	// OTEL_RESOURCE_ATTRIBUTES carries the version and environment; env values win over the default name.
	res, err := resource.New(ctx, resource.WithAttributes(attribute.String("service.name", service)),
		resource.WithFromEnv(), resource.WithTelemetrySDK())
	if err != nil {
		return nil, err
	}
	// Retries stop at the export timeout so a dead collector cannot pile up work.
	traceExporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(exportTimeout),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: true, InitialInterval: time.Second,
			MaxInterval: 2 * time.Second, MaxElapsedTime: exportTimeout}))
	if err != nil {
		return nil, err
	}
	metricExporter, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithTimeout(exportTimeout),
		otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{Enabled: true, InitialInterval: time.Second,
			MaxInterval: 2 * time.Second, MaxElapsedTime: exportTimeout}))
	if err != nil {
		return nil, err
	}
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(SampleRatio(os.Getenv("OTEL_TRACES_SAMPLER_ARG"))))),
		// The batcher never blocks span.End: a full queue drops spans.
		sdktrace.WithBatcher(traceExporter, sdktrace.WithMaxQueueSize(queueSize), sdktrace.WithExportTimeout(exportTimeout)),
	)
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(
		sdkmetric.NewPeriodicReader(metricExporter, sdkmetric.WithInterval(metricInterval), sdkmetric.WithTimeout(exportTimeout))))
	otel.SetErrorHandler(quietErrors(logger))
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
		defer cancel()
		_ = tracerProvider.Shutdown(ctx)
		_ = meterProvider.Shutdown(ctx)
	}, nil
}

// SampleRatio reads OTEL_TRACES_SAMPLER_ARG. Missing or invalid values sample every trace.
func SampleRatio(value string) float64 {
	ratio, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || ratio < 0 || ratio > 1 {
		return 1
	}
	return ratio
}

// quietErrors logs export failures at most once a minute and without the error text,
// which can contain the collector URL.
func quietErrors(logger *slog.Logger) otel.ErrorHandlerFunc {
	var last atomic.Int64
	return func(error) {
		now := time.Now().Unix()
		if prev := last.Load(); now-prev >= 60 && last.CompareAndSwap(prev, now) {
			logger.Warn("telemetry export or collection failed")
		}
	}
}

func Tracer() trace.Tracer { return otel.Tracer(scope) }
func Meter() metric.Meter  { return otel.Meter(scope) }

// Traceparent returns the W3C traceparent for ctx, or "" when telemetry is off.
func Traceparent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier["traceparent"]
}

// WithTraceparent returns ctx with the remote span context from a stored traceparent.
func WithTraceparent(ctx context.Context, traceparent string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// A heartbeat proves the process runs; this proves a consumer group finished real work.
var lastSuccess sync.Map // consumer group -> *atomic.Int64 unix seconds

var _, _ = Meter().Int64ObservableGauge("sitecard.worker.last_success",
	metric.WithDescription("Unix time of the last message a consumer group handled successfully"),
	metric.WithUnit("s"),
	metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
		lastSuccess.Range(func(group, at any) bool {
			o.Observe(at.(*atomic.Int64).Load(), metric.WithAttributes(attribute.String("group", group.(string))))
			return true
		})
		return nil
	}))

// MarkSuccess records that group finished a message.
func MarkSuccess(group string) {
	at, _ := lastSuccess.LoadOrStore(group, new(atomic.Int64))
	at.(*atomic.Int64).Store(time.Now().Unix())
}
