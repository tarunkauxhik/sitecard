package kafka

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestConsumerRetriesPollErrors(t *testing.T) {
	brokers := os.Getenv("TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("TEST_KAFKA_BROKERS is unset")
	}
	consumer, err := NewConsumer(brokers)
	if err != nil {
		t.Fatal(err)
	}
	logs := make(pollLog, 8)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		group := "sitecard-poll-test-" + strings.ToLower(rand.Text())
		done <- consumer.Consume(ctx, "invalid/topic", group, func(context.Context, bus.Message) error {
			return errors.New("unexpected record from an invalid topic")
		})
	}()
	var first time.Time
	for range 2 {
		select {
		case logged := <-logs:
			if !first.IsZero() && logged.Sub(first) < time.Second {
				t.Fatalf("retried the poll after %v, want at least one second", logged.Sub(first))
			}
			first = logged
		case err := <-done:
			t.Fatalf("consumer exited on poll error: %v", err)
		case <-ctx.Done():
			t.Fatal("consumer did not log and retry the poll error")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("consumer did not stop after cancellation")
	}
}

type pollLog chan time.Time

func (log pollLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "poll Kafka records") {
		select {
		case log <- time.Now():
		default:
		}
	}
	return len(p), nil
}

func TestConsumerCommitsAfterSuccessAndBeforeHandoff(t *testing.T) {
	ctx, brokers, topic, admin, client := consumerTestTopic(t)
	group := topic + "-group"
	for _, value := range []string{"first", "second"} {
		if err := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Value: []byte(value)}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	consumer, err := NewConsumer(brokers)
	if err != nil {
		t.Fatal(err)
	}
	pollCtx, stop := context.WithCancel(ctx)
	defer stop()
	started := make(chan struct{}, 1)
	releaseCtx, release := context.WithCancel(ctx)
	defer release()
	done := make(chan error, 1)
	go func() {
		done <- consumer.Consume(pollCtx, topic, group, func(ctx context.Context, msg bus.Message) error {
			if string(msg.Value) != "first" {
				return fmt.Errorf("unexpected record before handoff: %s", msg.Value)
			}
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-releaseCtx.Done():
				return ctx.Err()
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("consumer stopped early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assertConsumerOffset(t, ctx, admin, group, topic, -1)
	peer, err := kgo.NewClient(kgo.SeedBrokers(splitBrokers(brokers)...), kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DisableAutoCommit())
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peerResult := make(chan kgo.Fetches, 1)
	go func() { peerResult <- peer.PollRecords(ctx, 1) }()
	for {
		groups, err := admin.DescribeGroups(ctx, group)
		if err != nil {
			t.Fatal(err)
		}
		if groups[group].State == "PreparingRebalance" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	stop()
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertConsumerOffset(t, ctx, admin, group, topic, 1)
	fetches := <-peerResult
	if err := fetches.Err(); err != nil {
		t.Fatal(err)
	}
	if records := fetches.Records(); len(records) != 1 || string(records[0].Value) != "second" {
		t.Fatalf("unexpected records after handoff: %+v", records)
	}
}

func TestConsumerDeadLetters(t *testing.T) {
	for _, tt := range []struct {
		name     string
		failure  error
		attempts int
	}{
		{"retryable", errors.New("result publish failed"), 4},
		{"poison", fmt.Errorf("%w: invalid task", bus.ErrPoison), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, brokers, topic, admin, client := consumerTestTopic(t)
			group := topic + "-group"
			record := &kgo.Record{Topic: topic, Key: []byte("scan-key"), Value: []byte("original"),
				Headers: []kgo.RecordHeader{{Key: "trace", Value: []byte("original-trace")}}}
			if err := client.ProduceSync(ctx, record).FirstErr(); err != nil {
				t.Fatal(err)
			}
			consumer, err := NewConsumer(brokers)
			if err != nil {
				t.Fatal(err)
			}
			pollCtx, stop := context.WithCancel(ctx)
			defer stop()
			var calls []time.Time
			if err := consumer.Consume(pollCtx, topic, group, func(_ context.Context, _ bus.Message) error {
				calls = append(calls, time.Now())
				if len(calls) == tt.attempts {
					stop()
				}
				return tt.failure
			}); err != nil {
				t.Fatal(err)
			}
			if len(calls) != tt.attempts {
				t.Fatalf("got %d handler calls, want %d", len(calls), tt.attempts)
			}
			for i, delay := range []time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1600 * time.Millisecond}[:len(calls)-1] {
				if got := calls[i+1].Sub(calls[i]); got < delay {
					t.Errorf("retry %d delay = %v, want at least %v", i+1, got, delay)
				}
			}
			assertConsumerOffset(t, ctx, admin, group, topic, 1)
			client.AddConsumeTopics(topic + ".dlq")
			fetches := client.PollRecords(ctx, 1)
			if err := fetches.Err(); err != nil {
				t.Fatal(err)
			}
			dead := fetches.Records()[0]
			if dead.Topic != topic+".dlq" || string(dead.Key) != "scan-key" || string(dead.Value) != "original" {
				t.Fatalf("unexpected DLQ record: %+v", dead)
			}
			if len(dead.Headers) != 2 || dead.Headers[0].Key != "trace" || string(dead.Headers[0].Value) != "original-trace" ||
				dead.Headers[1].Key != "error" || string(dead.Headers[1].Value) != tt.failure.Error() {
				t.Fatalf("unexpected DLQ headers: %+v", dead.Headers)
			}
		})
	}
}

func consumerTestTopic(t *testing.T) (context.Context, string, string, *kadm.Client, *kgo.Client) {
	t.Helper()
	brokers := os.Getenv("TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("TEST_KAFKA_BROKERS is unset")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	t.Cleanup(cancel)
	client, err := kgo.NewClient(kgo.SeedBrokers(splitBrokers(brokers)...),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	admin := kadm.NewClient(client)
	topic := "sitecard-consumer-test-" + strings.ToLower(rand.Text())
	for _, name := range []string{topic, topic + ".dlq"} {
		if _, err := admin.CreateTopic(ctx, 1, 1, nil, name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := admin.DeleteTopic(ctx, name); err != nil {
				t.Error(err)
			}
		})
	}
	return ctx, brokers, topic, admin, client
}

func assertConsumerOffset(t *testing.T, ctx context.Context, admin *kadm.Client, group, topic string, want int64) {
	t.Helper()
	offsets, err := admin.FetchOffsets(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	got := int64(-1)
	if offset, found := offsets.Lookup(topic, 0); found {
		if offset.Err != nil {
			t.Fatal(offset.Err)
		}
		got = offset.At
	}
	if got != want {
		t.Fatalf("committed offset = %d, want %d", got, want)
	}
}
