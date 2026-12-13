package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

var retryDelays = [...]time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1600 * time.Millisecond}

type Consumer struct {
	seeds []string
}

var _ bus.Consumer = (*Consumer)(nil)

func NewConsumer(brokers string) (*Consumer, error) {
	seeds := splitBrokers(brokers)
	if len(seeds) == 0 {
		return nil, errors.New("Kafka broker list is empty")
	}
	return &Consumer{seeds: seeds}, nil
}

func (c *Consumer) Consume(ctx context.Context, topic, group string, handler func(context.Context, bus.Message) error) error {
	// Polling gates the revocation callback until the record is handled and its
	// commit is attempted. Only a finished record can be pending at revocation.
	var pending *kgo.Record
	client, err := kgo.NewClient(
		kgo.SeedBrokers(c.seeds...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		// A worker can finish its deadline, publish retries, and a DLQ write before yielding.
		kgo.RebalanceTimeout(2*time.Minute),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(requestTimeout),
		kgo.RecordDeliveryTimeout(requestTimeout),
		kgo.RetryTimeout(requestTimeout),
		kgo.OnPartitionsRevoked(func(ctx context.Context, cl *kgo.Client, revoked map[string][]int32) {
			if pending != nil && slices.Contains(revoked[pending.Topic], pending.Partition) {
				// The consume loop already returns the commit error if this retry also fails.
				_ = commitRecord(ctx, cl, pending)
			}
		}),
	)
	if err != nil {
		return fmt.Errorf("configure Kafka consumer: %w", err)
	}
	defer client.CloseAllowingRebalance()
	// Export zero first: increase() misses a counter that starts at 1.
	dlqMessages.Add(ctx, 0, metric.WithAttributes(topicAttr(topic+".dlq")))

	for ctx.Err() == nil {
		fetches := client.PollRecords(ctx, 1)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return nil
		}
		pollErr := fetches.Err()
		if pollErr != nil {
			slog.WarnContext(ctx, "poll Kafka records", "topic", topic, "group", group, "err", pollErr)
		}
		// A fetch can include a record from one partition and an error from another.
		for _, record := range fetches.Records() {
			// Cancellation stops the poll loop. The active record keeps its own I/O deadlines.
			workCtx := context.WithoutCancel(ctx)
			handled, err := handleRecord(workCtx, client, record, handler)
			if err != nil {
				return err
			}
			pending = record
			if err := commitRecord(workCtx, client, pending); err != nil {
				return fmt.Errorf("commit Kafka record: %w", err)
			}
			pending = nil
			if handled {
				telemetry.MarkSuccess(group)
			}
		}
		client.AllowRebalance()
		if pollErr != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
		}
	}
	return nil
}

// handleRecord reports whether the handler succeeded; false with a nil error means the record went to the DLQ.
func handleRecord(ctx context.Context, client *kgo.Client, record *kgo.Record, handler func(context.Context, bus.Message) error) (bool, error) {
	// Producers write the scan's traceparent into the headers, so this span joins the scan's trace.
	ctx = otel.GetTextMapPropagator().Extract(ctx, (*headerCarrier)(&record.Headers))
	ctx, span := telemetry.Tracer().Start(ctx, "consume "+record.Topic, trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.system", "kafka"), topicAttr(record.Topic),
			attribute.String("sitecard.scan_id", string(record.Key))))
	defer span.End()
	message := bus.Message{Key: string(record.Key), Value: record.Value}
	err := handler(ctx, message)
	for _, delay := range retryDelays {
		if err == nil || errors.Is(err, bus.ErrPoison) {
			break
		}
		time.Sleep(delay)
		err = handler(ctx, message)
	}
	if err == nil {
		return true, nil
	}
	// Handler errors can carry database detail, so the span gets a fixed description.
	span.SetStatus(codes.Error, "dead-lettered")
	dead := &kgo.Record{
		Topic: record.Topic + ".dlq", Key: record.Key, Value: record.Value,
		Headers: append(slices.Clone(record.Headers), kgo.RecordHeader{Key: "error", Value: []byte(err.Error())}),
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := client.ProduceSync(ctx, dead).FirstErr(); err != nil {
		return false, fmt.Errorf("publish Kafka dead-letter record: %w", err)
	}
	dlqMessages.Add(ctx, 1, metric.WithAttributes(topicAttr(dead.Topic)))
	return false, nil
}

func commitRecord(ctx context.Context, client *kgo.Client, record *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return client.CommitRecords(ctx, record)
}
