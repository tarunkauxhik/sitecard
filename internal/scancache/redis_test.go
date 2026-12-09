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
	for _, status := range []string{"done", "partial", "failed"} {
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
			if err := cache.Complete(ctx, keys, "completed", status); err != nil {
				t.Fatal(err)
			}
			got, err := cache.client.Get(ctx, keys.inflight).Result()
			if ownsKey && !errors.Is(err, redis.Nil) || !ownsKey && (err != nil || got != owner) {
				t.Fatalf("%s completion with owner %q left inflight=%q, %v", status, owner, got, err)
			}
			id, err := cache.Cached(ctx, keys)
			if err != nil || status == "failed" && id != "" || status != "failed" && id != "completed" {
				t.Fatalf("%s completion cached %q, %v", status, id, err)
			}
			if status != "failed" {
				ttl, err := cache.client.TTL(ctx, keys.cached).Result()
				if err != nil || ttl < 24*time.Hour-time.Second || ttl > 24*time.Hour {
					t.Fatalf("cache TTL = %s, %v", ttl, err)
				}
			}
		}
	}
}
