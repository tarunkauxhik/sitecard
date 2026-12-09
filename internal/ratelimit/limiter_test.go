package ratelimit

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRedisLimits(t *testing.T) {
	t.Run("post per minute and IPv6 subnet", func(t *testing.T) {
		limiter := redisLimiter(t)
		for i := range 5 {
			ip := netip.MustParseAddr(fmt.Sprintf("2001:db8:1:2::%x", i+1))
			requireAllowed(t, limiter.AllowPost(t.Context(), ip))
		}
		if retry := limiter.AllowPost(t.Context(), netip.MustParseAddr("2001:db8:1:2::ffff")); retry <= 0 || retry > time.Minute {
			t.Fatalf("same /64 retry = %v, want within one minute", retry)
		}
		requireAllowed(t, limiter.AllowPost(t.Context(), netip.MustParseAddr("2001:db8:1:3::1")))
	})
	t.Run("post per hour", func(t *testing.T) {
		limiter := redisLimiter(t)
		ip := netip.MustParseAddr("192.0.2.1")
		for range 6 {
			for range 5 {
				requireAllowed(t, limiter.AllowPost(t.Context(), ip))
			}
			// Move to the next per-minute window without waiting six minutes.
			key := limiter.redis.prefix + "post:minute:" + ip.String()
			if err := limiter.redis.client.Del(t.Context(), key).Err(); err != nil {
				t.Fatalf("reset minute window: %v", err)
			}
		}
		if retry := limiter.AllowPost(t.Context(), ip); retry <= time.Minute || retry > time.Hour {
			t.Fatalf("hourly retry = %v, want between one minute and one hour", retry)
		}
		requireAllowed(t, limiter.AllowPost(t.Context(), netip.MustParseAddr("192.0.2.2")))
	})
	t.Run("post global cap", func(t *testing.T) {
		checkGlobalCap(t, redisLimiter(t))
	})
	t.Run("get per minute", func(t *testing.T) {
		limiter := redisLimiter(t)
		ip := netip.MustParseAddr("192.0.2.1")
		for range 120 {
			requireAllowed(t, limiter.AllowGet(t.Context(), ip))
		}
		if retry := limiter.AllowGet(t.Context(), ip); retry <= 0 || retry > time.Minute {
			t.Fatalf("GET retry = %v, want within one minute", retry)
		}
		requireAllowed(t, limiter.AllowPost(t.Context(), ip))
		requireAllowed(t, limiter.AllowGet(t.Context(), netip.MustParseAddr("192.0.2.2")))
	})
}

func TestRedisWindowExpires(t *testing.T) {
	limiter := redisLimiter(t)
	buckets := []bucket{{key: "expiry", limit: 1, window: time.Second}}
	take := func() time.Duration {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		retry, err := limiter.redis.take(ctx, buckets)
		if err != nil {
			t.Fatalf("take Redis quota: %v", err)
		}
		return retry
	}
	requireAllowed(t, take())
	if retry := take(); retry <= 0 || retry > time.Second {
		t.Fatalf("retry = %v, want within one second", retry)
	}
	key := limiter.redis.prefix + buckets[0].key
	ttl, err := limiter.redis.client.PTTL(t.Context(), key).Result()
	if err != nil || ttl <= 0 || ttl > time.Second {
		t.Fatalf("counter TTL = %v, err = %v", ttl, err)
	}
	time.Sleep(ttl + 20*time.Millisecond)
	requireAllowed(t, take())
}

func TestRedisUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	limiter := newTestLimiter(t, "redis://"+addr, slog.New(slog.NewJSONHandler(&logs, nil)))
	checkGlobalCap(t, limiter)
	ip := netip.MustParseAddr("192.0.2.1")
	for range 120 {
		requireAllowed(t, limiter.AllowGet(t.Context(), ip))
	}
	if retry := limiter.AllowGet(t.Context(), ip); retry <= 0 || retry > time.Minute {
		t.Fatalf("fallback GET retry = %v, want within one minute", retry)
	}
	if message := logs.String(); strings.Count(message, `"level":"WARN"`) != 1 || strings.Contains(message, ip.String()) {
		t.Fatalf("expected one warning without a client address, got %q", message)
	}
}

func checkGlobalCap(t *testing.T, limiter *Limiter) {
	t.Helper()
	for i := 1; i <= 60; i++ {
		ip := netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})
		for range 5 {
			requireAllowed(t, limiter.AllowPost(t.Context(), ip))
		}
		if retry := limiter.AllowPost(t.Context(), ip); retry <= 0 || retry > time.Hour {
			t.Fatalf("denied POST retry = %v, want within one hour", retry)
		}
	}
	if retry := limiter.AllowPost(t.Context(), netip.MustParseAddr("192.0.2.61")); retry <= time.Minute || retry > time.Hour {
		t.Fatalf("global retry = %v, want between one minute and one hour", retry)
	}
}

func requireAllowed(t *testing.T, retry time.Duration) {
	t.Helper()
	if retry != 0 {
		t.Fatalf("request denied with retry = %v", retry)
	}
}

func redisLimiter(t *testing.T) *Limiter {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL is unset")
	}
	limiter := newTestLimiter(t, url, slog.New(slog.DiscardHandler))
	limiter.redis.prefix = "sitecard:test:ratelimit:" + rand.Text() + ":"
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := limiter.redis.client.Ping(ctx).Err(); err != nil {
		t.Fatalf("connect to test Redis: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		keys := limiter.redis.client.Scan(ctx, 0, limiter.redis.prefix+"*", 1000).Iterator()
		for keys.Next(ctx) {
			if err := limiter.redis.client.Del(ctx, keys.Val()).Err(); err != nil {
				t.Errorf("delete test counter: %v", err)
				return
			}
		}
		if err := keys.Err(); err != nil {
			t.Errorf("find test counters: %v", err)
		}
	})
	return limiter
}

func TestBrowserQuotaIsSharedAndIndependent(t *testing.T) {
	first, second := redisLimiter(t), redisLimiter(t)
	second.redis.prefix = first.redis.prefix
	for i := range 120 {
		limiter := []*Limiter{first, second}[i%2]
		if limiter.ReserveBrowser(t.Context()) == nil {
			t.Fatalf("browser request %d was denied", i+1)
		}
	}
	for _, limiter := range []*Limiter{first, second} {
		if limiter.ReserveBrowser(t.Context()) != nil {
			t.Fatal("browser quota allowed more than 120 scans")
		}
		if limiter.AllowPost(t.Context(), netip.MustParseAddr("203.0.113.1")) != 0 {
			t.Fatal("browser quota affected fast scan admission")
		}
	}
	ttl, err := first.redis.client.PTTL(t.Context(), first.redis.prefix+"browser:global").Result()
	if err != nil || ttl < 59*time.Minute || ttl > time.Hour {
		t.Fatalf("browser quota TTL = %v, err = %v", ttl, err)
	}
}

func TestBrowserQuotaWithoutRedis(t *testing.T) {
	if (&Limiter{}).ReserveBrowser(t.Context()) != nil {
		t.Fatal("admitted a browser scan without a global quota store")
	}
}

func TestBrowserQuotaRefundOnlyAffectsItsWindow(t *testing.T) {
	limiter := redisLimiter(t)
	ctx := t.Context()
	key := limiter.redis.prefix + "browser:global"
	release := limiter.ReserveBrowser(ctx)
	if release == nil {
		t.Fatal("browser quota denied the first reservation")
	}
	if err := release(ctx); err != nil {
		t.Fatal(err)
	}
	if count, err := limiter.redis.client.Get(ctx, key).Int(); err != nil || count != 0 {
		t.Fatalf("quota after refund = %d, %v, want 0", count, err)
	}
	oldReservation := limiter.ReserveBrowser(ctx)
	if oldReservation == nil {
		t.Fatal("browser quota did not return the slot")
	}
	// A changed expiration represents a new window even when the key is the same.
	if err := limiter.redis.client.Set(ctx, key, 1, 30*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := oldReservation(ctx); err != nil {
		t.Fatal(err)
	}
	if count, err := limiter.redis.client.Get(ctx, key).Int(); err != nil || count != 1 {
		t.Fatalf("quota in replacement window = %d, %v, want 1", count, err)
	}
}

func newTestLimiter(t *testing.T, url string, logger *slog.Logger) *Limiter {
	t.Helper()
	limiter, err := New(url, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = limiter.Close() })
	return limiter
}
