package scancache

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestCompleteRedis(t *testing.T) {
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL is unset")
	}
	cache, err := Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cache.Close)
	for _, eligible := range []bool{true, false} {
		for _, ownsKey := range []bool{true, false} {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			keys := KeyForURL("https://" + rand.Text() + ".example.com")
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := cache.client.Del(ctx, keys.cached, keys.inflight).Err(); err != nil {
					t.Error(err)
				}
			})
			owner := "other"
			if ownsKey {
				owner = "completed"
			}
			if acquired, _, err := cache.Claim(ctx, keys, owner); err != nil || !acquired {
				t.Fatalf("claim = %t, %v", acquired, err)
			}
			if err := cache.Complete(ctx, keys, "completed", eligible); err != nil {
				t.Fatal(err)
			}
			got, err := cache.client.Get(ctx, keys.inflight).Result()
			if ownsKey && !errors.Is(err, redis.Nil) || !ownsKey && (err != nil || got != owner) {
				t.Fatalf("completion (eligible=%t) with owner %q left inflight=%q, %v", eligible, owner, got, err)
			}
			id, err := cache.Cached(ctx, keys)
			if err != nil || !eligible && id != "" || eligible && id != "completed" {
				t.Fatalf("completion (eligible=%t) cached %q, %v", eligible, id, err)
			}
			if eligible {
				ttl, err := cache.client.TTL(ctx, keys.cached).Result()
				if err != nil || ttl < 24*time.Hour-time.Second || ttl > 24*time.Hour {
					t.Fatalf("cache TTL = %s, %v", ttl, err)
				}
			}
		}
	}
}
