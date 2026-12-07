package kafka

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestPublisherKafka(t *testing.T) {
	brokers := os.Getenv("TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("TEST_KAFKA_BROKERS is unset")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	topic := "sitecard-outbox-test-" + rand.Text()
	consumer, err := kgo.NewClient(kgo.SeedBrokers(splitBrokers(brokers)...),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	admin := kadm.NewClient(consumer)
	if _, err := admin.CreateTopic(ctx, 3, 1, nil, topic); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.DeleteTopic(ctx, topic); err != nil {
			t.Error(err)
		}
	}()
	producer, err := NewPublisher(brokers)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()

	const key = "same-scan-id"
	values := []string{`{"check":"headers"}`, `{"check":"tls"}`}
	for _, value := range values {
		if err := producer.Publish(ctx, topic, key, []byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	consumer.AddConsumeTopics(topic)
	var records []*kgo.Record
	for len(records) < len(values) {
		fetches := consumer.PollRecords(ctx, len(values)-len(records))
		if err := fetches.Err(); err != nil {
			t.Fatal(err)
		}
		records = append(records, fetches.Records()...)
	}
	for i, record := range records {
		if record.Topic != topic || string(record.Key) != key || string(record.Value) != values[i] {
			t.Fatalf("unexpected record: %q %q %s", record.Topic, record.Key, record.Value)
		}
		if record.Partition != records[0].Partition {
			t.Fatalf("same key landed on partitions %d and %d", records[0].Partition, record.Partition)
		}
	}
}
