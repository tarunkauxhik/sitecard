// Package ratelimit applies fixed-window quotas to scan requests.
package ratelimit

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const redisTimeout = 100 * time.Millisecond

type bucket struct {
	key    string
	limit  int
	window time.Duration
}

// Limiter is safe for concurrent use. Its zero value limits requests in memory.
type Limiter struct {
	redis  *redisStore
	logger *slog.Logger
	down   atomic.Bool
	memory memoryStore
}

func New(redisURL string, logger *slog.Logger) (*Limiter, error) {
	limiter := &Limiter{logger: logger}
	if redisURL == "" {
		return limiter, nil
	}
	store, err := newRedisStore(redisURL)
	if err != nil {
		return nil, err
	}
	limiter.redis = store
	return limiter, nil
}

func (l *Limiter) Close() error {
	if l.redis == nil {
		return nil
	}
	return l.redis.client.Close()
}

// AllowPost returns zero for an admitted request, or the time until it can retry.
func (l *Limiter) AllowPost(ctx context.Context, ip netip.Addr) time.Duration {
	client := clientKey(ip)
	return l.allow(ctx, []bucket{
		{key: "post:minute:" + client, limit: quota("RATE_LIMIT_POST_PER_MINUTE", 5), window: time.Minute},
		{key: "post:hour:" + client, limit: quota("RATE_LIMIT_POST_PER_HOUR", 30), window: time.Hour},
		{key: "post:global", limit: quota("RATE_LIMIT_POST_GLOBAL_PER_HOUR", 300), window: time.Hour},
	})
}

// AllowGet returns zero for an admitted request, or the time until it can retry.
func (l *Limiter) AllowGet(ctx context.Context, ip netip.Addr) time.Duration {
	return l.allow(ctx, []bucket{{key: "get:minute:" + clientKey(ip), limit: quota("RATE_LIMIT_GET_PER_MINUTE", 120), window: time.Minute}})
}

// BrowserQuota is how many browser scans the API admits per hourly window.
const BrowserQuota = 120

// ReserveBrowser returns a refund for an admitted scan, or nil if admission failed.
func (l *Limiter) ReserveBrowser(ctx context.Context) func(context.Context) error {
	if l.redis == nil {
		return nil
	}
	redisCtx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	keys := []string{l.redis.prefix + "browser:global"}
	expiration, err := reserveBrowserQuota.Run(redisCtx, l.redis.client, keys, BrowserQuota, time.Hour.Milliseconds()).Int64()
	if err != nil || expiration <= 0 {
		return nil
	}
	var once sync.Once
	var refundErr error
	return func(ctx context.Context) error {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(ctx, redisTimeout)
			defer cancel()
			refundErr = refundBrowserQuota.Run(ctx, l.redis.client, keys, expiration).Err()
		})
		return refundErr
	}
}

// BrowserQuotaUsed returns the browser slots spent in the current hourly window.
func (l *Limiter) BrowserQuotaUsed(ctx context.Context) (int64, error) {
	if l.redis == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	used, err := l.redis.client.Get(ctx, l.redis.prefix+"browser:global").Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return used, err
}

func clientKey(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

func (l *Limiter) allow(ctx context.Context, buckets []bucket) time.Duration {
	if l.redis != nil {
		redisCtx, cancel := context.WithTimeout(ctx, redisTimeout)
		retry, err := l.redis.take(redisCtx, buckets)
		cancel()
		if err == nil {
			l.down.Store(false)
			if retry == 0 {
				// Carry recent admissions into an outage on this process.
				l.memory.take(buckets, true)
			}
			return retry
		}
		if ctx.Err() == nil && !l.down.Swap(true) && l.logger != nil {
			l.logger.Warn("Redis rate limiter unavailable, using in-memory rate limits")
		}
	}
	return l.memory.take(buckets, false)
}

type counter struct {
	count   int
	expires time.Time
}

type memoryStore struct {
	mu        sync.Mutex
	counters  map[string]counter
	nextPurge time.Time
}

func (m *memoryStore) take(buckets []bucket, alreadyAdmitted bool) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.counters == nil {
		m.counters = make(map[string]counter)
	}
	if !now.Before(m.nextPurge) {
		for key, entry := range m.counters {
			if !now.Before(entry.expires) {
				delete(m.counters, key)
			}
		}
		m.nextPurge = now.Add(time.Minute)
	}
	if !alreadyAdmitted {
		var retry time.Duration
		for _, b := range buckets {
			if entry := m.counters[b.key]; entry.count >= b.limit {
				retry = max(retry, entry.expires.Sub(now))
			}
		}
		if retry > 0 {
			return retry
		}
	}
	for _, b := range buckets {
		entry := m.counters[b.key]
		if !now.Before(entry.expires) {
			entry = counter{expires: now.Add(b.window)}
		}
		entry.count++
		m.counters[b.key] = entry
	}
	return 0
}
