package worker

import (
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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

const scanID = "0542dee4-6893-46e3-858f-ce12a8375d66"

func TestWorkerPublishesFinalResponse(t *testing.T) {
	var requests atomic.Int32
	final := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.UserAgent() != "SitecardBot/0.1 (+https://viratkohli.tech)" {
			t.Errorf("unexpected request: %s %q", r.Method, r.UserAgent())
		}
		w.Header().Set("Strict-Transport-Security", "max-age=15552000")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Vercel-Id", "edge-request")
		http.SetCookie(w, &http.Cookie{Name: "laravel_session", Value: "private-value"})
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<script src="/_next/static/app.js"></script>`)
	}))
	defer final.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cf-Ray", "redirect-request")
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
	validateResult(t, pub.values["headers"])
	validateResult(t, pub.values["dns_tls"])
	validateResult(t, pub.values["tech"])
	tech := pub.checkResult(t, "tech")
	if tech.Status != "ok" || len(tech.Findings) != 3 || requests.Load() != 1 {
		t.Fatalf("tech result = %+v, final GETs = %d", tech, requests.Load())
	}
	for _, id := range []string{"tech.vercel", "tech.laravel", "tech.nextjs"} {
		if !slices.ContainsFunc(tech.Findings, func(f Finding) bool { return f.ID == id }) {
			t.Errorf("missing %s in %+v", id, tech.Findings)
		}
	}
}

func TestWorkerLimitsBodyReadAndCloses(t *testing.T) {
	const marker = `<meta name="generator" content="WordPress 6.7">`
	const outside = `<script src="https://plausible.io/js/script.js"></script>`
	body := &observedBody{Reader: io.MultiReader(strings.NewReader(strings.Repeat(" ", (1<<20)-len(marker))), strings.NewReader(marker+outside))}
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
	if tech := pub.checkResult(t, "tech"); len(tech.Findings) != 1 || tech.Findings[0].ID != "tech.wordpress" {
		t.Fatalf("tech should only match the marker ending at the cutoff: %+v", tech)
	}
}

func TestWorkerPublishesServerErrorWithFindings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Server", "nginx")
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
	if tech := pub.checkResult(t, "tech"); tech.Status != result.Status || tech.Error != result.Error ||
		len(tech.Findings) != 1 || tech.Findings[0].ID != "tech.nginx" {
		t.Fatalf("unexpected tech result: %+v", tech)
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
			for _, check := range []string{"headers", "tech"} {
				result := pub.checkResult(t, check)
				if result.Status != tt.status || result.Error != tt.message || result.Findings == nil || len(result.Findings) != 0 {
					t.Fatalf("unexpected result: %+v", result)
				}
				validateResult(t, pub.values[check])
			}
			if result := pub.checkResult(t, "dns_tls"); tt.remaining > 0 && result.Status != "ok" {
				t.Fatalf("DNS/TLS should report independently: %+v", result)
			}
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
	if pub.calls != 3 {
		t.Fatalf("attempted %d publishes after broker failure, want 3", pub.calls)
	}
}

func TestWorkerWaitsForAllThreePublishAcknowledgments(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	headersStarted := make(chan struct{})
	dnsStarted := make(chan struct{})
	published := make(chan Result, 3)
	ack := make(chan struct{})
	pub := publishFunc(func(ctx context.Context, topic, key string, value []byte) error {
		if topic != "scan.results" || key != scanID {
			return errors.New("wrong result topic or key")
		}
		var result Result
		if err := json.Unmarshal(value, &result); err != nil {
			return err
		}
		published <- result
		if result.Check == "tech" {
			select {
			case <-ack:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	w := testWorker(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(headersStarted)
		select {
		case <-dnsStarted:
			return nil, errors.New("headers fetch failed")
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}, pub)
	w.dnsTLS = func(ctx context.Context, host string) ([]Finding, error) {
		close(dnsStarted)
		select {
		case <-headersStarted:
			return []Finding{{ID: "dns_tls.https", Severity: "pass", Title: "HTTPS is reachable"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	msg := taskMessage(t, "https://example.com/", time.Now().Add(2*time.Second))
	handled := make(chan error, 1)
	commits := make(chan struct{}, 1)
	go func() {
		err := w.Handle(ctx, msg)
		// Kafka commits once when the handler successfully finishes this record.
		if err == nil {
			commits <- struct{}{}
		}
		handled <- err
	}()
	statuses := make(map[string]string)
	for range 3 {
		select {
		case result := <-published:
			statuses[result.Check] = result.Status
		case <-ctx.Done():
			t.Fatal("did not receive all three results")
		}
	}
	if statuses["headers"] != "failed" || statuses["dns_tls"] != "ok" || statuses["tech"] != "failed" {
		t.Fatalf("unexpected check statuses: %v", statuses)
	}
	select {
	case <-commits:
		t.Fatal("task committed before the tech publish was acknowledged")
	default:
	}
	close(ack)
	select {
	case err := <-handled:
		if err != nil || len(commits) != 1 {
			t.Fatalf("handler error = %v, commits = %d; want one commit", err, len(commits))
		}
	case <-ctx.Done():
		t.Fatal("handler did not finish after all three acknowledgments")
	}
}

type publishFunc func(context.Context, string, string, []byte) error

func (f publishFunc) Publish(ctx context.Context, topic, key string, value []byte) error {
	return f(ctx, topic, key, value)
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
	mu     sync.Mutex
	calls  int
	values map[string][]byte
	err    error
}

func (p *testPublisher) Publish(_ context.Context, topic, key string, value []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if topic != "scan.results" || key != scanID {
		return errors.New("wrong result topic or key")
	}
	var result Result
	if err := json.Unmarshal(value, &result); err != nil {
		return err
	}
	if p.values == nil {
		p.values = make(map[string][]byte)
	}
	p.values[result.Check] = value
	return p.err
}

func (p *testPublisher) result(t *testing.T) Result {
	t.Helper()
	return p.checkResult(t, "headers")
}

func (p *testPublisher) checkResult(t *testing.T, check string) Result {
	t.Helper()
	if p.calls != 3 || len(p.values) != 3 {
		t.Fatalf("unexpected publish: %d calls with %v", p.calls, p.values)
	}
	var result Result
	if err := json.Unmarshal(p.values[check], &result); err != nil {
		t.Fatal(err)
	}
	if result.Version != 1 || result.ScanID != scanID || result.Check != check {
		t.Fatalf("unexpected result: %+v", result)
	}
	return result
}

func testWorker(client *http.Client, pub bus.Publisher) *Worker {
	return &Worker{
		client: client, publisher: pub, logger: slog.New(slog.DiscardHandler),
		dnsTLS: func(context.Context, string) ([]Finding, error) {
			return []Finding{}, nil
		},
	}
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
