package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

const scanID = "0542dee4-6893-46e3-858f-ce12a8375d66"

func TestWorkerPublishesFinalResponse(t *testing.T) {
	final := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.UserAgent() != "SitecardBot/0.1 (+https://viratkohli.tech)" {
			t.Errorf("unexpected request: %s %q", r.Method, r.UserAgent())
		}
		w.Header().Set("Strict-Transport-Security", "max-age=15552000")
		w.Header().Set("X-Frame-Options", "DENY")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer final.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Powered-By", "Proxy/0.1")
		http.Redirect(w, r, final.URL, http.StatusMovedPermanently)
	}))
	defer start.Close()

	pub := &testPublisher{}
	w := testWorker(final.Client(), pub)
	if err := w.Handle(t.Context(), taskMessage(t, start.URL, time.Now().Add(5*time.Second))); err != nil {
		t.Fatal(err)
	}
	result := pub.result(t)
	if result.Status != "ok" || result.Error != "" || result.DurationMS < 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	want := []string{"headers.hsts_present", "headers.csp_missing", "headers.nosniff_missing", "headers.frame_protection_present", "headers.referrer_policy_missing", "headers.permissions_policy_missing"}
	var ids []string
	for _, finding := range result.Findings {
		ids = append(ids, finding.ID)
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("findings came from the wrong response: %v", ids)
	}
	validateResult(t, pub.value)
}

func TestWorkerLimitsBodyReadAndCloses(t *testing.T) {
	body := &observedBody{Reader: bytes.NewReader(make([]byte, 2<<20))}
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: body}, nil
	})}
	pub := &testPublisher{}
	w := testWorker(client, pub)
	if err := w.Handle(t.Context(), taskMessage(t, "https://example.com/", time.Now().Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	if !body.closed || body.read != 1<<20 || pub.result(t).Status != "ok" {
		t.Fatalf("read %d bytes, body closed: %t", body.read, body.closed)
	}
}

func TestWorkerPublishesServerErrorWithFindings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	pub := &testPublisher{}
	w := testWorker(server.Client(), pub)
	if err := w.Handle(t.Context(), taskMessage(t, server.URL, time.Now().Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	result := pub.result(t)
	if result.Status != "failed" || result.Error != "The website returned HTTP 503." {
		t.Fatalf("unexpected result: %+v", result)
	}
	for _, finding := range result.Findings {
		if finding.ID == "headers.nosniff_present" {
			return
		}
	}
	t.Fatal("server error response headers were not evaluated")
}

func TestWorkerPublishesFetchFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	blocked := netip.MustParseAddr("93.184.215.14")
	guard := netguard.New(netguard.Config{Blocklist: []netip.Addr{blocked}, Resolver: testResolver{blocked}})
	refused := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused: private details")}
	})}
	tests := []struct {
		name, url, status, message string
		client                     *http.Client
		remaining                  time.Duration
	}{
		{"expired", server.URL, "timeout", "The scan deadline has passed.", nil, -time.Second},
		{"slow", server.URL, "timeout", "The response timed out.", server.Client(), 250 * time.Millisecond},
		{"connection refused", "https://example.com/private", "failed", "The website could not be fetched.", refused, time.Second},
		{"DNS failure", "https://example.com/", "failed", "The hostname could not be resolved.", netguard.New(netguard.Config{Resolver: testResolver{}}).NewHTTPClient(), time.Second},
		{"blocked by configured IP", "https://example.com/", "blocked", "Connections to this destination are blocked.", guard.NewHTTPClient(), time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pub := &testPublisher{}
			w := testWorker(tt.client, pub)
			if err := w.Handle(t.Context(), taskMessage(t, tt.url, time.Now().Add(tt.remaining))); err != nil {
				t.Fatal(err)
			}
			result := pub.result(t)
			if result.Status != tt.status || result.Error != tt.message || result.Findings == nil || len(result.Findings) != 0 {
				t.Fatalf("unexpected result: %+v", result)
			}
			validateResult(t, pub.value)
		})
	}
}

func TestWorkerDistinguishesPoisonFromPublishFailure(t *testing.T) {
	publishErr := errors.New("broker unavailable")
	pub := &testPublisher{err: publishErr}
	w := testWorker(nil, pub)
	valid := taskMessage(t, "https://example.com/", time.Now().Add(-time.Second))
	for _, invalid := range []string{
		`{`, `null`,
		strings.ReplaceAll(string(valid.Value), `"version":1`, `"version":2`),
		strings.ReplaceAll(string(valid.Value), `"fast"`, `"browser"`),
		strings.ReplaceAll(string(valid.Value), scanID, "invalid"),
		strings.ReplaceAll(string(valid.Value), `"attempt":1`, `"attempt":0`),
		strings.ReplaceAll(string(valid.Value), "https://example.com/", "example.com"),
		strings.ReplaceAll(string(valid.Value), `"deadline":`, `"other":`),
		strings.ReplaceAll(string(valid.Value), `"version":1`, `"version":1,"trace_id":null`),
	} {
		if err := w.Handle(t.Context(), bus.Message{Value: []byte(invalid)}); !errors.Is(err, bus.ErrPoison) {
			t.Errorf("expected poison for %q, got %v", invalid, err)
		}
	}
	if pub.calls != 0 {
		t.Fatal("poison tasks published a result")
	}
	if err := w.Handle(t.Context(), valid); !errors.Is(err, publishErr) || errors.Is(err, bus.ErrPoison) {
		t.Fatalf("expected retryable publish failure, got %v", err)
	}
}

func taskMessage(t *testing.T, url string, deadline time.Time) bus.Message {
	t.Helper()
	value, err := json.Marshal(map[string]any{
		"version": 1, "scan_id": scanID, "kind": "fast", "url": url, "attempt": 1, "deadline": deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	return bus.Message{Key: scanID, Value: value}
}

func validateResult(t *testing.T, value []byte) {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	schema, err := compiler.Compile("../../../../contracts/result.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var payload any
	if err := json.Unmarshal(value, &payload); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(payload); err != nil {
		t.Fatal(err)
	}
}

type testPublisher struct {
	calls      int
	topic, key string
	value      []byte
	err        error
}

func (p *testPublisher) Publish(_ context.Context, topic, key string, value []byte) error {
	p.calls++
	p.topic, p.key, p.value = topic, key, value
	return p.err
}

func (p *testPublisher) result(t *testing.T) Result {
	t.Helper()
	if p.calls != 1 || p.topic != "scan.results" || p.key != scanID {
		t.Fatalf("unexpected publish: %d times to %q with key %q", p.calls, p.topic, p.key)
	}
	var result Result
	if err := json.Unmarshal(p.value, &result); err != nil {
		t.Fatal(err)
	}
	if result.Version != 1 || result.ScanID != scanID || result.Check != "headers" {
		t.Fatalf("unexpected result: %+v", result)
	}
	return result
}

func testWorker(client *http.Client, pub bus.Publisher) *Worker {
	return New(client, pub, slog.New(slog.DiscardHandler))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type observedBody struct {
	io.Reader
	read   int
	closed bool
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}

func (b *observedBody) Close() error {
	b.closed = true
	return nil
}

type testResolver struct{ ip netip.Addr }

func (r testResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	if !r.ip.IsValid() {
		return nil, errors.New("DNS details must stay private")
	}
	return []netip.Addr{r.ip}, nil
}
