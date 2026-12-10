package kafka

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
)

const requestTimeout = 10 * time.Second

type Publisher struct {
	client *kgo.Client
}

var _ bus.Publisher = (*Publisher)(nil)

func NewPublisher(brokers string) (*Publisher, error) {
	seeds := splitBrokers(brokers)
	if len(seeds) == 0 {
		return nil, errors.New("Kafka broker list is empty")
	}
	// franz-go enables idempotence and hashes record keys by default.
	client, err := kgo.NewClient(
		kgo.SeedBrokers(seeds...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(requestTimeout),
		kgo.RecordDeliveryTimeout(requestTimeout),
	)
	if err != nil {
		return nil, fmt.Errorf("configure Kafka producer: %w", err)
	}
	return &Publisher{client: client}, nil
}

func (p *Publisher) Publish(ctx context.Context, topic, key string, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ack := make(chan error, 1)
	// An idempotent send in flight can outlive its context. Own the bytes and let
	// the caller release its database transaction even if the broker replies later.
	record := &kgo.Record{Topic: topic, Key: []byte(key), Value: bytes.Clone(value)}
	otel.GetTextMapPropagator().Inject(ctx, (*headerCarrier)(&record.Headers))
	p.client.Produce(ctx, record, func(_ *kgo.Record, err error) { ack <- err })
	select {
	case err := <-ack:
		if err != nil {
			return fmt.Errorf("produce Kafka record: %w", err)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for Kafka acknowledgment: %w", ctx.Err())
	}
}

func (p *Publisher) Close() { p.client.Close() }

func splitBrokers(brokers string) []string {
	var seeds []string
	for broker := range strings.SplitSeq(brokers, ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			seeds = append(seeds, broker)
		}
	}
	return seeds
}
