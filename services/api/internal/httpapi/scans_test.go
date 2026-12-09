package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

type fakeStore struct {
	create func(context.Context, string, db.Scan) error
	get    func(context.Context, string) (db.Scan, error)
}

func (f fakeStore) CreateScan(ctx context.Context, domain string, scan db.Scan) (db.Scan, error) {
	return scan, f.create(ctx, domain, scan)
}

func (f fakeStore) GetScan(ctx context.Context, id string) (db.Scan, error) {
	return f.get(ctx, id)
}

func (f fakeStore) GetScanSummary(ctx context.Context, id string) (db.Scan, error) {
	return f.GetScan(ctx, id)
}

func (f fakeStore) FindCachedScan(context.Context, string) (db.Scan, error) {
	return db.Scan{}, db.ErrScanNotFound
}

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

func TestBrowserScanAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		reserve     func(context.Context) func(context.Context) error
		wantChecks  []string
		wantSkipped bool
		wantBudget  time.Duration
	}{
		{"off", nil, []string{"headers", "dns_tls", "tech"}, false, 30 * time.Second},
		{"on", func(context.Context) func(context.Context) error { return func(context.Context) error { return nil } }, []string{"headers", "dns_tls", "tech", "perf", "screenshot"}, false, 50 * time.Second},
		{"at cap", func(context.Context) func(context.Context) error { return nil }, []string{"headers", "dns_tls", "tech"}, true, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved db.Scan
			h := scanHandler{
				store: fakeStore{
					create: func(_ context.Context, _ string, scan db.Scan) error { saved = scan; return nil },
					get:    func(context.Context, string) (db.Scan, error) { return saved, nil },
				},
				guard: netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
				})}),
				reserveBrowser: tc.reserve,
			}
			post := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(`{"url":"https://example.com"}`))
			post.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.post(rec, post)
			if rec.Code != http.StatusAccepted || !slices.Equal(saved.ExpectedChecks, tc.wantChecks) || saved.BrowserSkipped != tc.wantSkipped {
				t.Fatalf("POST = %d %s, scan = %+v", rec.Code, rec.Body, saved)
			}
			if got := saved.DeadlineAt.Sub(saved.RequestedAt); got != tc.wantBudget {
				t.Fatalf("scan budget = %s, want %s", got, tc.wantBudget)
			}
			for _, response := range []string{rec.Body.String(), string(mustScanJSON(t, saved))} {
				var body struct {
					BrowserSkipped bool `json:"browser_skipped"`
				}
				if err := json.Unmarshal([]byte(response), &body); err != nil || body.BrowserSkipped != tc.wantSkipped {
					t.Fatalf("response = %s, want browser_skipped = %t, err = %v", response, tc.wantSkipped, err)
				}
			}
			// GET and the SSE stream share scanJSON, so this covers both.
			var got struct {
				ExpectedChecks []string  `json:"expected_checks"`
				DeadlineAt     time.Time `json:"deadline_at"`
			}
			if err := json.Unmarshal(mustScanJSON(t, saved), &got); err != nil || !slices.Equal(got.ExpectedChecks, tc.wantChecks) {
				t.Fatalf("GET expected_checks = %v, want %v, err = %v", got.ExpectedChecks, tc.wantChecks, err)
			}
			if !got.DeadlineAt.Equal(saved.DeadlineAt) {
				t.Fatalf("GET deadline_at = %s, want %s", got.DeadlineAt, saved.DeadlineAt)
			}
		})
	}
}

func mustScanJSON(t *testing.T, scan db.Scan) []byte {
	t.Helper()
	get := httptest.NewRequest(http.MethodGet, "/v1/scans/"+scan.ID, nil)
	get.SetPathValue("id", scan.ID)
	rec := httptest.NewRecorder()
	h := scanHandler{store: fakeStore{get: func(context.Context, string) (db.Scan, error) { return scan, nil }}}
	h.get(rec, get)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

func TestBrowserQuotaFollowsScanCreation(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		code                  int
		reservations, refunds int
	}{
		{"new", http.StatusAccepted, 1, 0},
		{"cached", http.StatusOK, 0, 0},
		{"insert lost", http.StatusAccepted, 1, 1},
		{"create failed", http.StatusServiceUnavailable, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reserved, refunded int
			store := &quotaTestStore{outcome: tc.name}
			request := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(`{"url":"https://example.com"}`))
			request.Header.Set("Content-Type", "application/json")
			ctx, cancel := context.WithCancel(request.Context())
			defer cancel()
			store.cancel = cancel
			rec := httptest.NewRecorder()
			h := scanHandler{
				store: store,
				guard: netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
				})}),
				logger: slog.New(slog.DiscardHandler),
				reserveBrowser: func(context.Context) func(context.Context) error {
					reserved++
					return func(ctx context.Context) error {
						refunded++
						if err := ctx.Err(); err != nil {
							t.Errorf("refund context was cancelled: %v", err)
						}
						return nil
					}
				},
			}
			h.post(rec, request.WithContext(ctx))
			if rec.Code != tc.code || reserved != tc.reservations || refunded != tc.refunds {
				t.Fatalf("response = %d %s, reservations = %d, refunds = %d", rec.Code, rec.Body, reserved, refunded)
			}
		})
	}
}

type quotaTestStore struct {
	fakeStore
	outcome string
	cancel  context.CancelFunc
}

func (s *quotaTestStore) FindCachedScan(context.Context, string) (db.Scan, error) {
	if s.outcome == "cached" {
		return db.Scan{ID: "aabd8770-775c-4b96-8fd9-b69767631de5", Status: "done"}, nil
	}
	return db.Scan{}, db.ErrScanNotFound
}

func (s *quotaTestStore) CreateScan(_ context.Context, _ string, scan db.Scan) (db.Scan, error) {
	switch s.outcome {
	case "insert lost":
		return db.Scan{ID: "aabd8770-775c-4b96-8fd9-b69767631de5", Status: "queued"}, nil
	case "create failed":
		s.cancel()
		return db.Scan{}, context.Canceled
	default:
		return scan, nil
	}
}

func TestPostScan(t *testing.T) {
	const acceptedURL = `{"url":"EXAMPLE.COM/path?query=secret#fragment"}`
	const internalError = "database internal details"
	tests := []struct {
		name, mediaType, body string
		want                  int
		code                  string
		chunked               bool
	}{
		{"accepted", "application/json; charset=utf-8", acceptedURL, 202, "", false},
		{"exactly 4 KB", "application/json", acceptedURL + strings.Repeat(" ", 4096-len(acceptedURL)), 202, "", true},
		{"missing content type", "", acceptedURL, 415, "unsupported_media_type", false},
		{"wrong content type", "text/plain", acceptedURL, 415, "unsupported_media_type", false},
		{"oversized", "application/json", acceptedURL + strings.Repeat(" ", 4096), 413, "body_too_large", false},
		{"oversized chunked", "application/json", acceptedURL + strings.Repeat(" ", 4096), 413, "body_too_large", true},
		{"malformed", "application/json", `{`, 400, "invalid_json", false},
		{"unknown field", "application/json", `{"url":"example.com","typo":1}`, 400, "invalid_json", false},
		{"invalid fresh type", "application/json", `{"url":"example.com","fresh":"true"}`, 400, "invalid_json", false},
		{"null fresh", "application/json", `{"url":"example.com","fresh":null}`, 400, "invalid_json", false},
		{"wrong case field", "application/json", `{"URL":"example.com"}`, 400, "invalid_json", false},
		{"trailing value", "application/json", acceptedURL + ` {}`, 400, "invalid_json", false},
		{"missing URL", "application/json", `{}`, 400, "invalid_url", false},
		{"invalid URL", "application/json", `{"url":"file:///etc/passwd"}`, 400, "invalid_url", false},
		{"blocked by policy", "application/json", `{"url":"blocked.example"}`, 422, "blocked_host", false},
		{"blocked by config", "application/json", `{"url":"configured.example"}`, 422, "blocked_host", false},
		{"DNS failure", "application/json", `{"url":"unresolved.example"}`, 422, "dns_failed", false},
		{"store failure", "application/json", acceptedURL, 503, "unavailable", false},
		{"missing database", "application/json", acceptedURL, 503, "not_configured", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stored db.Scan
			var store ScanStore = fakeStore{create: func(ctx context.Context, domain string, scan db.Scan) error {
				stored = scan
				if domain != "example.com" || scan.URL != "https://example.com/path" || scan.Status != "queued" {
					t.Fatalf("domain = %q, scan = %+v", domain, scan)
				}
				if scan.DeadlineAt.Sub(scan.RequestedAt) != 30*time.Second || scan.DeadlineAt.Location() != time.UTC {
					t.Fatalf("incorrect scan deadline: %+v", scan)
				}
				deadline, ok := ctx.Deadline()
				if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > 5*time.Second {
					t.Fatalf("store deadline remaining = %s", remaining)
				}
				if tc.code == "unavailable" {
					return errors.New(internalError)
				}
				return nil
			}}
			if tc.code == "not_configured" {
				store = nil
			}
			guard := netguard.New(netguard.Config{
				Blocklist: []netip.Addr{netip.MustParseAddr("8.8.4.4")},
				Resolver: resolverFunc(func(_ context.Context, _, host string) ([]netip.Addr, error) {
					switch host {
					case "blocked.example":
						return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
					case "configured.example":
						return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
					case "unresolved.example":
						return nil, errors.New("resolver internal details")
					case "example.com":
						return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
					default:
						t.Fatalf("unexpected DNS lookup for %q", host)
						return nil, nil
					}
				}),
			})
			var logs strings.Builder
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			req := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(tc.body))
			if tc.chunked {
				req.ContentLength = -1
			}
			req.Header.Set("Content-Type", tc.mediaType)
			rec := httptest.NewRecorder()
			NewRouter(store, guard, logger, nil, nil, false, nil, false, nil).ServeHTTP(rec, req)

			checkJSONResponse(t, rec, tc.want, tc.code)
			switch tc.want {
			case http.StatusAccepted:
				var body struct {
					ID     string `json:"scan_id"`
					Status string `json:"status"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.ID == "" || body.ID != stored.ID || body.Status != "queued" || rec.Header().Get("Location") != "/v1/scans/"+stored.ID {
					t.Fatalf("body = %s, Location = %q, stored ID = %q", rec.Body, rec.Header().Get("Location"), stored.ID)
				}
			default:
				if tc.code == "unavailable" {
					if stored.ID == "" || !strings.Contains(logs.String(), `"scan_id":"`+stored.ID+`"`) || strings.Contains(rec.Body.String(), internalError) {
						t.Fatalf("body = %s, logs = %s", rec.Body, &logs)
					}
				} else if stored.ID != "" {
					t.Fatalf("rejected request reached the store: %+v", stored)
				}
			}
		})
	}
}

func TestPostScanCancelsSlowStore(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := fakeStore{create: func(ctx context.Context, _ string, _ db.Scan) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}}
	guard := netguard.New(netguard.Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	})})
	req := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(`{"url":"example.com"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	NewRouter(store, guard, slog.New(slog.NewJSONHandler(io.Discard, nil)), nil, nil, false, nil, false, nil).ServeHTTP(rec, req)
	checkJSONResponse(t, rec, 503, "unavailable")
}

func TestGetScan(t *testing.T) {
	const id = "0542dee4-6893-46e3-858f-ce12a8375d66"
	const internalError = "database internal details"
	requested := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	completed := requested.Add(time.Second)
	for _, tc := range []struct {
		name, id, code string
		want           int
		storeErr       error
		completed      *time.Time
		score          string
	}{
		{"queued", id, "", 200, nil, nil, "null"},
		{"running", id, "", 200, nil, nil, "null"},
		{"partial", id, "", 200, nil, &completed, "null"},
		{"done", id, "", 200, nil, &completed, `{"checks":{"dns_tls":null,"headers":85},"grade":"B","overall":85,"version":1}`},
		{"failed", id, "", 200, nil, &completed, `{"checks":{"dns_tls":null,"headers":null},"grade":null,"overall":null,"version":1}`},
		{"bad UUID", "not-a-uuid", "invalid_scan_id", 400, nil, nil, ""},
		{"bad UUID separators", "0542dee4_6893_46e3_858f_ce12a8375d66", "invalid_scan_id", 400, nil, nil, ""},
		{"unknown", id, "not_found", 404, db.ErrScanNotFound, nil, ""},
		{"store failure", id, "unavailable", 503, errors.New(internalError), nil, ""},
		{"missing database", id, "not_configured", 503, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var store ScanStore
			if tc.code != "not_configured" {
				store = fakeStore{get: func(_ context.Context, gotID string) (db.Scan, error) {
					if gotID != id {
						t.Fatalf("unexpected lookup for %q", gotID)
					}
					scan := db.Scan{ID: id, URL: "https://example.com", Status: tc.name, RequestedAt: requested, CompletedAt: tc.completed}
					if tc.name == "done" {
						scan.Checks = []db.CheckResult{{
							Check: "headers", Status: "ok", DurationMS: 15,
							Findings: json.RawMessage(`[{"id":"headers.hsts_missing","severity":"warning","title":"HSTS is missing"}]`),
						}}
					}
					if tc.want == http.StatusOK {
						if err := json.Unmarshal([]byte(tc.score), &scan.Score); err != nil {
							t.Fatal(err)
						}
					}
					return scan, tc.storeErr
				}}
			}
			var logs strings.Builder
			rec := httptest.NewRecorder()
			NewRouter(store, nil, slog.New(slog.NewJSONHandler(&logs, nil)), nil, nil, false, nil, false, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/scans/"+tc.id, nil))
			checkJSONResponse(t, rec, tc.want, tc.code)
			if tc.code == "unavailable" && (!strings.Contains(logs.String(), `"scan_id":"`+id+`"`) || strings.Contains(rec.Body.String(), internalError)) {
				t.Fatalf("body = %s, logs = %s", rec.Body, &logs)
			}
			if tc.want == http.StatusOK {
				wantCache := "no-store"
				if tc.completed != nil {
					wantCache = "public, max-age=60"
				}
				if got := rec.Header().Get("Cache-Control"); got != wantCache {
					t.Fatalf("Cache-Control = %q, want %q", got, wantCache)
				}
				want := map[string]any{"scan_id": id, "url": "https://example.com", "status": tc.name, "requested_at": requested.Format(time.RFC3339), "completed_at": nil, "ai": nil}
				if tc.completed != nil {
					want["completed_at"] = tc.completed.Format(time.RFC3339)
				}
				var got map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if len(got) != len(want)+3 {
					t.Fatalf("body = %s, want fields %v", rec.Body, want)
				}
				if expected, err := json.Marshal(got["expected_checks"]); err != nil || string(expected) != `["headers","dns_tls","tech"]` {
					t.Fatalf("expected_checks = %s, want the fast-scan default", expected)
				}
				for key, value := range want {
					if gotValue, ok := got[key]; !ok || gotValue != value {
						t.Fatalf("body[%q] = %v, want %v", key, gotValue, value)
					}
				}
				score, err := json.Marshal(got["score"])
				if _, ok := got["score"]; !ok || err != nil || string(score) != tc.score {
					t.Fatalf("score = %s, err = %v, want %s", score, err, tc.score)
				}
				checks, err := json.Marshal(got["checks"])
				if err != nil {
					t.Fatal(err)
				}
				wantChecks := `[]`
				if tc.name == "done" {
					wantChecks = `[{"check":"headers","duration_ms":15,"error":"","findings":[{"id":"headers.hsts_missing","severity":"warning","title":"HSTS is missing"}],"status":"ok"}]`
				}
				if string(checks) != wantChecks {
					t.Fatalf("checks = %s, want %s", checks, wantChecks)
				}
			}
		})
	}
}

func checkJSONResponse(t testing.TB, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response = %d %s %s, want %d JSON", rec.Code, rec.Header().Get("Content-Type"), rec.Body, status)
	}
	if code == "" {
		return
	}
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != code || body.Error.Message == "" {
		t.Fatalf("error response = %s, want code %q and message", rec.Body, code)
	}
}
