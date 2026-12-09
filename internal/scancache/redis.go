// Package scancache stores disposable scan pointers and refresh limits in Redis.
package scancache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	ReportTTL    = 24 * time.Hour
	inflightTTL  = time.Minute
	freshTTL     = 10 * time.Minute
	redisTimeout = 200 * time.Millisecond
)

type Keys struct {
	cached, inflight, fresh string
}

func KeyForURL(url string) Keys {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(url)))
	return Keys{"cache:url:" + digest, "inflight:url:" + digest, "fresh:url:" + digest}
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
	options.DialTimeout = redisTimeout
	options.ReadTimeout = redisTimeout
	options.WriteTimeout = redisTimeout
	options.PoolTimeout = redisTimeout
	options.DialerRetries = 1
	options.MaxRetries = -1
	options.Protocol = 2
	options.DisableIdentity = true
	return &Redis{client: redis.NewClient(options)}, nil
}

func (r *Redis) Enabled() bool { return r != nil && r.client != nil }

func (r *Redis) Close() {
	if r.Enabled() {
		_ = r.client.Close()
	}
}

func (r *Redis) Cached(ctx context.Context, keys Keys) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	id, err := r.client.Get(ctx, keys.cached).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read cached scan ID: %w", err)
	}
	return id, nil
}

func (r *Redis) AllowFresh(ctx context.Context, keys Keys) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	allowed, err := r.client.SetNX(ctx, keys.fresh, "1", freshTTL).Result()
	if err != nil {
		return false, fmt.Errorf("reserve scan refresh: %w", err)
	}
	return allowed, nil
}

func (r *Redis) Claim(ctx context.Context, keys Keys, id string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	won, err := r.client.SetNX(ctx, keys.inflight, id, inflightTTL).Result()
	if err != nil {
		return false, "", fmt.Errorf("claim in-flight scan: %w", err)
	}
	if won {
		return true, "", nil
	}
	other, err := r.client.Get(ctx, keys.inflight).Result()
	if errors.Is(err, redis.Nil) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("read in-flight scan ID: %w", err)
	}
	return false, other, nil
}

var releaseOwner = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`)

func (r *Redis) Release(ctx context.Context, keys Keys, id string) error {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	if err := releaseOwner.Run(ctx, r.client, []string{keys.inflight}, id).Err(); err != nil {
		return fmt.Errorf("release in-flight scan: %w", err)
	}
	return nil
}

func (r *Redis) Complete(ctx context.Context, keys Keys, id, status string) error {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	var cacheErr error
	if status == "done" || status == "partial" {
		if err := r.client.Set(ctx, keys.cached, id, ReportTTL).Err(); err != nil {
			cacheErr = fmt.Errorf("cache completed scan ID: %w", err)
		}
	}
	return errors.Join(cacheErr, r.Release(ctx, keys, id))
}
