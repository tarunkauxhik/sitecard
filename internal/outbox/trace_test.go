package outbox

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/bus/kafka"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// The scan's trace must survive the outbox row, the relay, the Kafka headers and the consumer.
func TestTraceparentSurvivesOutboxToConsumer(t *testing.T) {
	brokers := os.Getenv("TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("TEST_KAFKA_BROKERS is unset")
	}
	ctx, pool := testOutbox(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	flush := telemetry.Setup(ctx, "test", logger)
	t.Cleanup(func() {
		flush()
		otel.SetTracerProvider(tracenoop.NewTracerProvider())
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})

	admin, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(brokers, ",")...))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	topics := kadm.NewClient(admin)
	topic := "sitecard-trace-test-" + strings.ToLower(rand.Text())
	if _, err := topics.CreateTopic(ctx, 1, 1, nil, topic); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = topics.DeleteTopic(ctx, topic)
	})

	requestCtx, span := telemetry.Tracer().Start(ctx, "POST /v1/scans")
	span.End()
	if _, err := pool.Exec(ctx, `INSERT INTO outbox (topic, key, payload, traceparent) VALUES ($1, 'scan-1', '{}', $2)`,
		topic, telemetry.Traceparent(requestCtx)); err != nil {
		t.Fatal(err)
	}
	publisher, err := kafka.NewPublisher(brokers)
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	if count, err := New(pool, publisher, logger).publishBatch(ctx); count != 1 || err != nil {
		t.Fatalf("publishBatch = (%d, %v), want (1, nil)", count, err)
	}

	consumer, err := kafka.NewConsumer(brokers)
	if err != nil {
		t.Fatal(err)
	}
	consumeCtx, stop := context.WithCancel(ctx)
	defer stop()
	got := make(chan trace.SpanContext, 1)
	go func() {
		_ = consumer.Consume(consumeCtx, topic, topic+"-group", func(ctx context.Context, _ bus.Message) error {
			got <- trace.SpanContextFromContext(ctx)
			stop()
			return nil
		})
	}()
	select {
	case consumed := <-got:
		if consumed.TraceID() != span.SpanContext().TraceID() || consumed.SpanID() == span.SpanContext().SpanID() {
			t.Fatalf("consumer span %v is not a descendant of the request trace %v", consumed, span.SpanContext())
		}
	case <-ctx.Done():
		t.Fatal("the message was not consumed")
	}
}
