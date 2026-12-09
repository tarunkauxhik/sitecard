package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"

	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		cf           []string
		trustCF      bool
		want         string
	}{
		{"socket IP", "192.0.2.1:1234", nil, false, "192.0.2.1"},
		{"socket IPv6", "[2001:db8::1]:443", nil, false, "2001:db8::1"},
		{"ignores untrusted Cloudflare header", "192.0.2.1:1234", []string{"198.51.100.1"}, false, "192.0.2.1"},
		{"ignores malformed untrusted header", "192.0.2.1:1234", []string{"invalid"}, false, "192.0.2.1"},
		{"trusted Cloudflare IP", "127.0.0.1:1234", []string{"198.51.100.1"}, true, "198.51.100.1"},
		{"trusted Cloudflare IPv6", "127.0.0.1:1234", []string{"2001:db8::1"}, true, "2001:db8::1"},
		{"missing trusted header", "127.0.0.1:1234", nil, true, ""},
		{"bad trusted header", "127.0.0.1:1234", []string{"invalid"}, true, ""},
		{"header contains list", "127.0.0.1:1234", []string{"198.51.100.1, 198.51.100.2"}, true, ""},
		{"header repeated", "127.0.0.1:1234", []string{"198.51.100.1", "198.51.100.2"}, true, ""},
		{"header includes IPv6 zone", "127.0.0.1:1234", []string{"2001:db8::1%zone"}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/scans", nil)
			req.RemoteAddr = tc.remote
			for _, header := range tc.cf {
				req.Header.Add("CF-Connecting-IP", header)
			}
			req.Header.Set("X-Forwarded-For", "203.0.113.1")
			got := clientIP(req, tc.trustCF)
			if tc.want == "" {
				if got.IsValid() {
					t.Fatalf("client IP = %v, want invalid", got)
				}
			} else if got != netip.MustParseAddr(tc.want) {
				t.Fatalf("client IP = %v, want %s", got, tc.want)
			}
		})
	}
}

func TestScanRateLimitBeforeWork(t *testing.T) {
	const origin = "https://viratkohli.tech"
	store := fakeStore{
		create: func(context.Context, string, db.Scan) error {
			t.Fatal("limited request reached the database")
			return nil
		},
	}
	guard := netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("limited request reached DNS")
		return nil, nil
	})})
	router := NewRouter(store, guard, nil, ParseAllowedOrigins(origin), nil, true, nil, false, nil)
	post := func(ip string, blocked bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/scans", nil)
		req.Header.Set("CF-Connecting-IP", ip)
		req.Header.Set("Origin", origin)
		if blocked {
			req.Header.Set("Content-Type", "application/json")
			req.Body = unreadBody{}
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("bad-ip", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad Cloudflare IP status = %d, want 400", rec.Code)
	}
	for range 5 {
		if rec := post("198.51.100.1", false); rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("POST status = %d, want 415", rec.Code)
		}
	}
	rec := post("198.51.100.1", true)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth POST status = %d, want 429", rec.Code)
	}
	var body struct{ Error scanError }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "rate_limited" || body.Error.Message == "" {
		t.Fatalf("invalid 429 body: %s", rec.Body)
	}
	if retry, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || retry < 1 || retry > 60 {
		t.Fatalf("invalid Retry-After: %q", rec.Header().Get("Retry-After"))
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != origin || rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After" {
		t.Fatalf("browser cannot read the rate limit response: %v", rec.Header())
	}
	if rec := post("198.51.100.2", false); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("different Cloudflare IP status = %d, want 415", rec.Code)
	}
}

type unreadBody struct{}

func (unreadBody) Read([]byte) (int, error) { panic("limited request body was read") }
func (unreadBody) Close() error             { return nil }
