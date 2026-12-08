// Package progress sends best-effort scan notifications over Redis.
package progress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const RedisTimeout = 200 * time.Millisecond

type Event struct {
	Type   string `json:"type"`
	Check  string `json:"check,omitempty"`
	Status string `json:"status"`
}

type Redis struct {
	client *redis.Client
}

func Open(url string) (*Redis, error) {
	if url == "" {
		return &Redis{}, nil
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		return nil, errors.New("invalid REDIS_URL configuration")
	}
	options.ContextTimeoutEnabled = true
	options.DialTimeout = RedisTimeout
	options.ReadTimeout = RedisTimeout
	options.WriteTimeout = RedisTimeout
	options.PoolTimeout = RedisTimeout
	options.DialerRetries = 1
	options.MaxRetries = -1
	options.Protocol = 2
	options.DisableIdentity = true
	return &Redis{client: redis.NewClient(options)}, nil
}

func (r *Redis) Close() {
	if r.client != nil {
		_ = r.client.Close()
	}
}

func (r *Redis) Publish(ctx context.Context, id string, event Event) error {
	if r.client == nil {
		return nil
	}
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode progress event: %w", err)
	}
	if err := r.client.Publish(ctx, channel(id), data).Err(); err != nil {
		return fmt.Errorf("publish progress: %w", err)
	}
	return nil
}

func (r *Redis) Subscribe(ctx context.Context, id string) (<-chan *redis.Message, func(), error) {
	if r.client == nil {
		return nil, nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, RedisTimeout)
	defer cancel()
	sub := r.client.Subscribe(ctx)
	unsubscribe := func() { _ = sub.Close() }
	if err := sub.Subscribe(ctx, channel(id)); err != nil {
		unsubscribe()
		return nil, nil, fmt.Errorf("subscribe to progress: %w", err)
	}
	// Redis must acknowledge the subscription before the caller reads its snapshot.
	if _, err := sub.Receive(ctx); err != nil {
		unsubscribe()
		return nil, nil, fmt.Errorf("confirm progress subscription: %w", err)
	}
	return sub.Channel(redis.WithChannelHealthCheckInterval(0), redis.WithChannelSendTimeout(RedisTimeout)), unsubscribe, nil
}

func channel(id string) string { return "scan:" + strings.ToLower(id) }
