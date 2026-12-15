package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
	"github.com/tarunkauxhik/sitecard/internal/scoring"
)

type submittedScan struct {
	ID          string `json:"scan_id"`
	Status      string `json:"status"`
	Cached      bool   `json:"cached"`
	Coalesced   bool   `json:"coalesced"`
	FreshDenied bool   `json:"fresh_denied"`
}

func TestConcurrentScanSubmissions(t *testing.T) {
	for _, mode := range []string{"redis", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newCacheFixture(t, mode)
			var slots atomic.Int32
			h := scanHandler{
				store: fixture.store, cache: fixture.cache, logger: slog.New(slog.DiscardHandler),
				guard: netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
				})}),
				reserveBrowser: func(context.Context) func(context.Context) error {
					slots.Add(1)
					return func(context.Context) error { slots.Add(-1); return nil }
				},
			}
			fixture.router = http.HandlerFunc(h.post)
			const requests = 50
			start := make(chan struct{})
			responses := make(chan *httptest.ResponseRecorder, requests)
			for i := range requests {
				go func() {
					<-start
					responses <- fixture.post(i, false)
				}()
			}
			close(start)
			var id string
			var joined int
			for range requests {
				rec := <-responses
				scan := readSubmission(t, rec, http.StatusAccepted)
				if id == "" {
					id = scan.ID
				}
				if scan.ID != id || scan.Status != "queued" || scan.Cached {
					t.Fatalf("unexpected submission: %+v, want queued scan %s", scan, id)
				}
				if scan.Coalesced {
					joined++
				}
			}
			if joined != requests-1 {
				t.Fatalf("coalesced %d of %d submissions", joined, requests)
			}
			if got := slots.Load(); got != 1 {
				t.Fatalf("%d browser slots spent for one winning insert", got)
			}
			fixture.assertCounts(t, 1, 2)
		})
	}
}

func TestReportCache(t *testing.T) {
	for _, tc := range []struct {
		name, mode, redisStatus string
		expired, wantHit        bool
		wantStatus              string
	}{
		{"Redis hit takes precedence", "redis", "partial", false, true, "partial"},
		{"empty Redis", "redis", "", false, true, "done"},
		{"Redis unavailable", "unreachable", "", false, true, "done"},
		{"failed scan ignored by both stores", "redis", "failed", false, false, ""},
		{"ignores a timed out scan even with a Redis pointer", "redis", "timeout", false, false, ""},
		{"ignores a failed check via Postgres", "disabled", "failed check", false, false, ""},
		{"ignores a missing expected check", "redis", "missing", false, false, ""},
		{"ignores a policy block via Postgres", "disabled", "policy block", false, false, ""},
		{"expired Redis and Postgres entries", "redis", "done", true, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCacheFixture(t, tc.mode)
			first := readSubmission(t, f.post(0, false), http.StatusAccepted)
			at := time.Now().Add(-time.Hour)
			if tc.expired {
				at = at.Add(-24 * time.Hour)
			}
			status := tc.redisStatus
			if status == "" {
				status = "done"
			}
			if tc.wantHit || tc.expired {
				f.finish(t, first.ID, status, at)
			} else {
				if status != "failed" {
					firstCheck := map[string]string{"timeout": "timeout", "failed check": "failed", "policy block": "blocked", "missing": ""}[status]
					if firstCheck != "" {
						f.addFinding(t, first.ID, "headers", firstCheck, false)
					}
					f.addFinding(t, first.ID, "dns_tls", "ok", false)
					f.addFinding(t, first.ID, "tech", "ok", false)
					status = "partial"
				}
				f.markCompleted(t, first.ID, status, at)
			}
			if tc.mode == "redis" && tc.redisStatus != "" {
				f.setRedis(t, f.cacheKey, first.ID)
			}
			if tc.redisStatus == "partial" {
				f.delRedis(t, f.inflightKey)
				// The newest Postgres report is different so this proves Redis was tried first.
				var newer string
				err := f.conn.QueryRow(f.ctx, `INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at, completed_at)
					SELECT gen_random_uuid(), id, $2, 'done', 'user', now(), now(), now() FROM sites WHERE domain = $1 RETURNING id`, f.domain, f.url).Scan(&newer)
				if err != nil || newer == "" {
					t.Fatalf("insert newer report: %v", err)
				}
				f.finish(t, newer, "done", time.Now())
			}
			if tc.wantHit {
				got := readSubmission(t, f.post(1, false), http.StatusOK)
				if !got.Cached || got.ID != first.ID || got.Status != tc.wantStatus || got.Coalesced {
					t.Fatalf("cache response = %+v", got)
				}
				scans := 1
				if tc.redisStatus == "partial" {
					scans++
				}
				f.assertCounts(t, scans, 1)
				return
			}
			got := readSubmission(t, f.post(1, false), http.StatusAccepted)
			if got.Cached || got.Coalesced || got.ID == first.ID {
				t.Fatalf("new scan response = %+v", got)
			}
			if scan, err := f.store.GetScan(f.ctx, first.ID); err != nil || scan.Status != status {
				t.Fatalf("original report = %+v, %v", scan, err)
			}
			f.assertCounts(t, 2, 2)
		})
	}
}

func TestReportCacheIgnoresOldScoreVersion(t *testing.T) {
	for _, mode := range []string{"redis", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			f := newCacheFixture(t, mode)
			first := readSubmission(t, f.post(0, false), http.StatusAccepted)
			f.finish(t, first.ID, "done", time.Now())
			f.setReportVersion(t, first.ID, scoring.ScoreVersion-1)
			if mode == "redis" {
				f.setRedis(t, f.cacheKey, first.ID)
				f.delRedis(t, f.inflightKey)
			}
			got := readSubmission(t, f.post(1, false), http.StatusAccepted)
			if got.Cached || got.Coalesced || got.ID == first.ID {
				t.Fatalf("new scan response = %+v", got)
			}
			f.assertCounts(t, 2, 2)
		})
	}
}

func TestFreshScan(t *testing.T) {
	f := newCacheFixture(t, "redis")
	first := readSubmission(t, f.post(0, false), http.StatusAccepted)
	f.finish(t, first.ID, "done", time.Now())
	f.setRedis(t, f.cacheKey, first.ID)
	f.delRedis(t, f.inflightKey)
	fresh := readSubmission(t, f.post(1, true), http.StatusAccepted)
	if fresh.ID == first.ID || fresh.Cached || fresh.FreshDenied {
		t.Fatalf("fresh response = %+v", fresh)
	}
	got := readSubmission(t, f.post(2, true), http.StatusOK)
	if got.ID != first.ID || !got.Cached || !got.FreshDenied {
		t.Fatalf("denied response = %+v", got)
	}
	f.assertCounts(t, 2, 2)
}

func TestFreshScanStillCoalesces(t *testing.T) {
	f := newCacheFixture(t, "redis")
	first := readSubmission(t, f.post(0, false), http.StatusAccepted)
	got := readSubmission(t, f.post(1, true), http.StatusAccepted)
	if got.Cached || got.FreshDenied || !got.Coalesced || got.ID != first.ID {
		t.Fatalf("fresh coalesced response = %+v", got)
	}
	f.assertCounts(t, 1, 1)
}

func TestLongNormalizedURL(t *testing.T) {
	var path strings.Builder
	path.WriteByte('/')
	for i := range 1850 {
		path.WriteRune(rune(256 + (i*157)%1709))
	}
	f := newCacheFixtureForPath(t, "redis", path.String())
	if len(f.url) <= 2704 {
		t.Fatalf("fixture normalized to only %d bytes", len(f.url))
	}
	first := readSubmission(t, f.post(0, false), http.StatusAccepted)
	joined := readSubmission(t, f.post(1, false), http.StatusAccepted)
	if !joined.Coalesced || joined.ID != first.ID {
		t.Fatalf("long URL coalescing = %+v", joined)
	}
	var storedHash string
	err := f.conn.QueryRow(f.ctx, `SELECT encode(url_hash, 'hex') FROM scans WHERE id = $1`, first.ID).Scan(&storedHash)
	if err != nil || "cache:url:"+storedHash != f.cacheKey {
		t.Fatalf("Postgres URL hash = %s, Redis key = %s, err = %v", storedHash, f.cacheKey, err)
	}
	f.finish(t, first.ID, "done", time.Now())
	cached := readSubmission(t, f.post(2, false), http.StatusOK)
	if !cached.Cached || cached.ID != first.ID {
		t.Fatalf("long URL Postgres cache result = %+v", cached)
	}
	f.assertCounts(t, 1, 1)
}

func BenchmarkCachedScanLookup(b *testing.B) {
	for _, tc := range []struct {
		name, mode string
		hit        bool
	}{
		{"redis_hit", "redis", true},
		{"postgres_hit", "disabled", true},
		{"miss", "redis", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			f := newCacheFixture(b, tc.mode)
			var id string
			if tc.hit {
				scan := readSubmission(b, f.post(0, false), http.StatusAccepted)
				id = scan.ID
				f.finish(b, id, "done", time.Now())
				if f.redis != nil {
					f.setRedis(b, f.cacheKey, id)
				}
			}
			h := scanHandler{store: f.store, cache: f.cache}
			keys := scancache.KeyForURL(f.url)
			for b.Loop() {
				got, _, err := h.findCachedScan(f.ctx, f.url, keys, f.cache.Enabled())
				if err != nil || got.ID != id {
					b.Fatalf("cache lookup = %+v, %v", got, err)
				}
			}
		})
	}
}

func TestInflightScan(t *testing.T) {
	for _, mode := range []string{"missing", "commits shortly", "create failure", "ownership changed"} {
		t.Run(mode, func(t *testing.T) {
			f := newCacheFixture(t, "redis")
			id := newScanID()
			switch mode {
			case "missing", "commits shortly":
				f.setRedis(t, f.inflightKey, id)
				if mode == "commits shortly" {
					tx, err := f.conn.Begin(f.ctx)
					if err != nil {
						t.Fatal(err)
					}
					defer tx.Rollback(f.ctx)
					_, err = tx.Exec(f.ctx, `INSERT INTO sites (domain) VALUES ($1)`, f.domain)
					if err != nil {
						t.Fatal(err)
					}
					_, err = tx.Exec(f.ctx, `INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at)
						SELECT $3, id, $2, 'queued', 'user', now(), now() + interval '30 seconds' FROM sites WHERE domain = $1`, f.domain, f.url, id)
					if err != nil {
						t.Fatal(err)
					}
					done := make(chan error, 1)
					go func() {
						time.Sleep(80 * time.Millisecond)
						done <- tx.Commit(f.ctx)
					}()
					scan := readSubmission(t, f.post(0, false), http.StatusAccepted)
					if err := <-done; err != nil {
						t.Fatal(err)
					}
					if !scan.Coalesced || scan.ID != id {
						t.Fatalf("coalesced response = %+v, want committed scan %s", scan, id)
					}
					f.assertCounts(t, 1, 0)
					return
				}
				scan := readSubmission(t, f.post(0, false), http.StatusAccepted)
				if scan.Coalesced || scan.ID == id {
					t.Fatalf("stale key response = %+v", scan)
				}
				f.assertCounts(t, 1, 1)
			case "create failure", "ownership changed":
				store := failingCreateStore{ScanStore: f.store, beforeFailure: func(candidate string) {
					if value, err := f.redis.Get(f.ctx, f.inflightKey).Result(); err != nil || value != candidate {
						t.Errorf("inflight before create = %q, %v; want %s", value, err, candidate)
					}
					if mode == "ownership changed" {
						f.setRedis(t, f.inflightKey, id)
					}
				}}
				f.router = cacheTestRouter(store, f.cache)
				checkJSONResponse(t, f.post(0, false), http.StatusServiceUnavailable, "unavailable")
				value, err := f.redis.Get(f.ctx, f.inflightKey).Result()
				if mode == "ownership changed" {
					if err != nil || value != id {
						t.Fatalf("inflight changed owner = %q, %v", value, err)
					}
				} else if !errors.Is(err, redis.Nil) {
					t.Fatalf("failed scan retained inflight key = %q, %v", value, err)
				}
				f.assertCounts(t, 0, 0)
			}
		})
	}
}

type failingCreateStore struct {
	ScanStore
	beforeFailure func(string)
}

func (f failingCreateStore) CreateScan(_ context.Context, _ string, scan db.Scan) (db.Scan, error) {
	f.beforeFailure(scan.ID)
	return db.Scan{}, errors.New("create failed")
}

type cacheFixture struct {
	ctx                   context.Context
	conn                  *pgx.Conn
	store                 *db.Store
	cache                 *scancache.Redis
	redis                 *redis.Client
	router                http.Handler
	domain, rawURL, url   string
	cacheKey, inflightKey string
}

func newCacheFixture(t testing.TB, mode string) *cacheFixture {
	t.Helper()
	return newCacheFixtureForPath(t, mode, "/report")
}

func newCacheFixtureForPath(t testing.TB, mode, path string) *cacheFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "sitecard_test" {
		t.Fatal("TEST_DATABASE_URL must name the sitecard_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	// Coordinate with tests that lock the outbox table to force transaction failures.
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(7262)"); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	domain := strings.ToLower(rand.Text()) + ".example.com"
	rawURL := strings.ToUpper(domain) + path + "?secret=discard#fragment"
	url, err := netguard.NormalizeURL(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	f := &cacheFixture{ctx: ctx, conn: conn, store: store, domain: domain, rawURL: rawURL, url: url}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(f.url)))
	f.cacheKey = "cache:url:" + digest
	f.inflightKey = "inflight:url:" + digest
	var redisURL string
	switch mode {
	case "redis":
		redisURL = os.Getenv("TEST_REDIS_URL")
		if redisURL == "" {
			t.Skip("TEST_REDIS_URL is unset")
		}
		opts, err := redis.ParseURL(redisURL)
		if err != nil {
			t.Fatal("invalid TEST_REDIS_URL")
		}
		f.redis = redis.NewClient(opts)
		t.Cleanup(func() { _ = f.redis.Close() })
	case "unreachable":
		redisURL = "redis://127.0.0.1:1/0"
	}
	f.cache, err = scancache.Open(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.cache.Close)
	f.router = cacheTestRouter(store, f.cache)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, q := range []string{
			"DELETE FROM outbox WHERE key IN (SELECT id::text FROM scans WHERE url = $1)",
			"DELETE FROM findings WHERE scan_id IN (SELECT id FROM scans WHERE url = $1)",
			"DELETE FROM reports WHERE scan_id IN (SELECT id FROM scans WHERE url = $1)",
			"DELETE FROM scans WHERE url = $1",
		} {
			if _, err := conn.Exec(cleanup, q, f.url); err != nil {
				t.Error(err)
			}
		}
		if _, err := conn.Exec(cleanup, "DELETE FROM sites WHERE domain = $1", f.domain); err != nil {
			t.Error(err)
		}
		if f.redis != nil {
			if err := f.redis.Del(cleanup, f.cacheKey, f.inflightKey, "fresh:url:"+digest).Err(); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func cacheTestRouter(store ScanStore, cache *scancache.Redis) http.Handler {
	guard := netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	})})
	return NewRouter(store, guard, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, false, nil, false, cache)
}

func (f *cacheFixture) post(ip int, fresh bool) *httptest.ResponseRecorder {
	body, _ := json.Marshal(struct {
		URL   string `json:"url"`
		Fresh bool   `json:"fresh"`
	}{f.rawURL, fresh})
	req := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(string(body))).WithContext(f.ctx)
	req.RemoteAddr = fmt.Sprintf("192.0.2.%d:12345", ip+1)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func readSubmission(t testing.TB, rec *httptest.ResponseRecorder, status int) submittedScan {
	t.Helper()
	checkJSONResponse(t, rec, status, "")
	var scan submittedScan
	if err := json.Unmarshal(rec.Body.Bytes(), &scan); err != nil || scan.ID == "" {
		t.Fatalf("response = %s, decode error = %v", rec.Body, err)
	}
	return scan
}

func (f *cacheFixture) finish(t testing.TB, id, status string, at time.Time) {
	t.Helper()
	if status == "partial" {
		f.addFinding(t, id, "headers", "blocked", true)
	} else {
		f.addFinding(t, id, "headers", "ok", false)
	}
	f.addFinding(t, id, "dns_tls", "ok", false)
	f.addFinding(t, id, "tech", "ok", false)
	f.markCompleted(t, id, status, at)
}

func (f *cacheFixture) addFinding(t testing.TB, id, check, status string, botBlocked bool) {
	t.Helper()
	if _, err := f.conn.Exec(f.ctx, `INSERT INTO findings (scan_id, "check", status, payload, duration_ms)
		VALUES ($1, $2, $3, jsonb_build_object('blocked_by_bot_protection', $4::boolean), 0)`, id, check, status, botBlocked); err != nil {
		t.Fatal(err)
	}
}

func (f *cacheFixture) markCompleted(t testing.TB, id, status string, at time.Time) {
	t.Helper()
	if _, err := f.conn.Exec(f.ctx, "UPDATE scans SET status = $2, completed_at = $3 WHERE id = $1", id, status, at); err != nil {
		t.Fatal(err)
	}
	f.setReportVersion(t, id, scoring.ScoreVersion)
}

func (f *cacheFixture) setReportVersion(t testing.TB, id string, version int) {
	t.Helper()
	if _, err := f.conn.Exec(f.ctx, `INSERT INTO reports (scan_id, scores, score_version) VALUES ($1, '{}', $2)
		ON CONFLICT (scan_id) DO UPDATE SET score_version = EXCLUDED.score_version`, id, version); err != nil {
		t.Fatal(err)
	}
}

func (f *cacheFixture) setRedis(t testing.TB, key, value string) {
	t.Helper()
	if err := f.redis.Set(f.ctx, key, value, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
}

func (f *cacheFixture) delRedis(t *testing.T, key string) {
	t.Helper()
	if err := f.redis.Del(f.ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
}

func (f *cacheFixture) assertCounts(t *testing.T, scans, tasks int) {
	t.Helper()
	var actualScans, outbox int
	err := f.conn.QueryRow(f.ctx, `SELECT count(*), (SELECT count(*) FROM outbox WHERE key IN
		(SELECT id::text FROM scans WHERE url = $1)) FROM scans WHERE url = $1`, f.url).Scan(&actualScans, &outbox)
	if err != nil || actualScans != scans || outbox != tasks {
		t.Fatalf("scans=%d tasks=%d err=%v, want scans=%d tasks=%d", actualScans, outbox, err, scans, tasks)
	}
}
