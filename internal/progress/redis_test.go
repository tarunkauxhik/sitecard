package progress

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestRedisProgress(t *testing.T) {
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL is unset")
	}
	broker, err := Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	const id = "0542dee4-6893-46e3-858f-ce12a8375d66"
	messages, unsubscribe, err := broker.Subscribe(ctx, "0542DEE4-6893-46E3-858F-CE12A8375D66")
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if err := broker.Publish(ctx, id, Event{Type: "check", Check: "headers", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		if message == nil || message.Channel != "scan:"+id || message.Payload != `{"type":"check","check":"headers","status":"ok"}` {
			t.Fatalf("unexpected message: %v", message)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	unsubscribe()
	select {
	case _, open := <-messages:
		if open {
			t.Fatal("subscription channel remained open")
		}
	case <-ctx.Done():
		t.Fatal("closing the subscription did not unblock the channel")
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		subscribers, err := broker.client.PubSubNumSub(ctx, channel(id)).Result()
		if err != nil {
			t.Fatal(err)
		}
		if subscribers[channel(id)] == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Redis still reports a subscriber after disconnect")
		case <-ticker.C:
		}
	}
}
