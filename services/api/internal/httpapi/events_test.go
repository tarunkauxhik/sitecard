package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/tarunkauxhik/sitecard/internal/db"
)

const eventScanID = "0542dee4-6893-46e3-858f-ce12a8375d66"
const eventPath = "/v1/scans/" + eventScanID + "/events"

func TestScanEventsSnapshotAndUpdates(t *testing.T) {
	var state atomic.Int32
	messages := make(chan *redis.Message, 1)
	streams := NewScanStreams(func(_ context.Context, id string) (<-chan *redis.Message, func(), error) {
		if id != eventScanID {
			t.Errorf("subscribed to %s", id)
		}
		state.Store(1)
		return messages, func() {}, nil
	}, nil)
	streams.pollEvery = time.Hour
	server := eventServer(t, streams, eventStore(&state))
	response := openEventStream(t, server, "192.0.2.1", t.Context())
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" ||
		response.Header.Get("X-Accel-Buffering") != "no" || response.Header.Get("Cache-Control") != "no-store" ||
		response.Header.Get("Access-Control-Allow-Origin") != "https://example.com" {
		t.Fatalf("stream status = %d, headers = %v", response.StatusCode, response.Header)
	}
	reader := bufio.NewReader(response.Body)
	snapshot := readEvent(t, reader, "snapshot", "running")

	req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+strings.TrimSuffix(eventPath, "/events"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "192.0.2.1")
	rest, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rest.Body.Close()
	body, err := io.ReadAll(rest.Body)
	if err != nil || strings.TrimSpace(string(body)) != snapshot {
		t.Fatalf("GET = %s, want snapshot = %s, err = %v", body, snapshot, err)
	}

	state.Store(2)
	messages <- &redis.Message{Payload: `{"type":"check","check":"headers","status":"ok"}`}
	updated := readEvent(t, reader, "update", "running")
	if !strings.Contains(updated, `"check":"headers"`) {
		t.Fatalf("update did not reload the checks: %s", updated)
	}
	state.Store(3)
	messages <- &redis.Message{Payload: `{"type":"completed","status":"done"}`}
	readEvent(t, reader, "update", "done")
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("completed stream did not close: %v", err)
	}
}

func TestScanEventsMissing(t *testing.T) {
	streams := NewScanStreams(func(context.Context, string) (<-chan *redis.Message, func(), error) {
		t.Error("subscribed to a missing scan")
		return nil, nil, nil
	}, nil)
	server := eventServer(t, streams, fakeStore{get: func(context.Context, string) (db.Scan, error) {
		return db.Scan{}, db.ErrScanNotFound
	}})
	response := openEventStream(t, server, "192.0.2.1", t.Context())
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.StatusCode)
	}
}

func TestScanEventsAlreadyCompleted(t *testing.T) {
	var state atomic.Int32
	state.Store(3)
	server := eventServer(t, NewScanStreams(nil, nil), eventStore(&state))
	response := openEventStream(t, server, "192.0.2.1", t.Context())
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	readEvent(t, reader, "snapshot", "done")
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("terminal snapshot did not close the stream: %v", err)
	}
}

type eventAIStore struct {
	fakeStore
	ready *atomic.Bool
}

func (s eventAIStore) GetAI(context.Context, string) (json.RawMessage, error) {
	if !s.ready.Load() {
		return nil, nil
	}
	return json.RawMessage(`{"summary":"Review the findings.","fixes":[],"source":"fallback"}`), nil
}

func TestScanAIUpdatesAfterCompletion(t *testing.T) {
	var ready atomic.Bool
	completed := time.Now().Add(-42 * time.Second)
	messages := make(chan *redis.Message, 1)
	store := eventAIStore{fakeStore: fakeStore{get: func(context.Context, string) (db.Scan, error) {
		return db.Scan{ID: eventScanID, Status: "done", CompletedAt: &completed}, nil
	}}, ready: &ready}
	streams := NewScanStreams(func(context.Context, string) (<-chan *redis.Message, func(), error) {
		return messages, func() {}, nil
	}, nil)
	streams.pollEvery = time.Hour
	server := eventServer(t, streams, store)
	restURL := server.URL + strings.TrimSuffix(eventPath, "/events")
	pendingReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, restURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	pendingReq.Header.Set("CF-Connecting-IP", "192.0.2.1")
	pending, err := server.Client().Do(pendingReq)
	if err != nil {
		t.Fatal(err)
	}
	pending.Body.Close()
	if pending.StatusCode != http.StatusOK {
		t.Fatalf("pending recommendations status = %d", pending.StatusCode)
	}
	if got := pending.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("pending recommendations Cache-Control = %q", got)
	}
	response := openEventStream(t, server, "192.0.2.1", t.Context())
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if got := readEvent(t, reader, "snapshot", "done"); !strings.Contains(got, `"ai":null`) {
		t.Fatalf("pending snapshot = %s", got)
	}
	ready.Store(true)
	messages <- &redis.Message{Payload: `{"type":"report.ready","status":"done"}`}
	update := readEvent(t, reader, "update", "done")
	if !strings.Contains(update, `"ai":{"summary":"Review the findings.","fixes":[],"source":"fallback"}`) {
		t.Fatalf("AI update = %s", update)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("stream stayed open after AI report: %v", err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", restURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "192.0.2.1")
	rest, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rest.Body.Close()
	if got := rest.Header.Get("Cache-Control"); got != "public, max-age=60" {
		t.Fatalf("ready recommendations Cache-Control = %q", got)
	}
	body, err := io.ReadAll(rest.Body)
	if err != nil || strings.TrimSpace(string(body)) != update {
		t.Fatalf("GET = %s, want update = %s, err = %v", body, update, err)
	}
}

func TestScanEventsHeartbeatAndTimeout(t *testing.T) {
	var state atomic.Int32
	streams := NewScanStreams(nil, nil)
	if streams.maxDuration != 55*time.Second || streams.heartbeatEvery != 15*time.Second || streams.pollEvery != 5*time.Second {
		t.Fatal("unexpected production stream timings")
	}
	streams.maxDuration = 250 * time.Millisecond
	streams.heartbeatEvery = 20 * time.Millisecond
	streams.pollEvery = time.Hour
	server := eventServer(t, streams, eventStore(&state))
	started := time.Now()
	response := openEventStream(t, server, "192.0.2.1", t.Context())
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	readEvent(t, reader, "snapshot", "queued")
	line, err := reader.ReadString('\n')
	if err != nil || line != ": heartbeat\n" {
		t.Fatalf("heartbeat = %q, err = %v", line, err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatalf("stream cap did not close cleanly: %v", err)
	}
	if elapsed := time.Since(started); elapsed < streams.maxDuration-20*time.Millisecond {
		t.Fatalf("stream closed after %v, before its %v cap", elapsed, streams.maxDuration)
	}
}

func TestScanEventsPollsWithoutRedisMessage(t *testing.T) {
	for _, name := range []string{"idle subscription", "Redis unavailable"} {
		t.Run(name, func(t *testing.T) {
			var state atomic.Int32
			streams := NewScanStreams(func(context.Context, string) (<-chan *redis.Message, func(), error) {
				if name == "Redis unavailable" {
					return nil, nil, errors.New("redis is down")
				}
				return make(chan *redis.Message), func() {}, nil
			}, nil)
			streams.pollEvery = 25 * time.Millisecond
			server := eventServer(t, streams, eventStore(&state))
			response := openEventStream(t, server, "192.0.2.1", t.Context())
			defer response.Body.Close()
			reader := bufio.NewReader(response.Body)
			readEvent(t, reader, "snapshot", "queued")
			state.Store(3)
			readEvent(t, reader, "update", "done")
			if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
				t.Fatalf("completion through polling did not close the stream: %v", err)
			}
		})
	}
}

func TestScanEventsLimitsAndReleasesStreamsOnDisconnect(t *testing.T) {
	var state, active atomic.Int32
	streams := NewScanStreams(func(context.Context, string) (<-chan *redis.Message, func(), error) {
		active.Add(1)
		return make(chan *redis.Message), func() { active.Add(-1) }, nil
	}, nil)
	server := eventServer(t, streams, eventStore(&state))
	open := func(ip string) func() {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		response := openEventStream(t, server, ip, ctx)
		if response.StatusCode != 200 {
			response.Body.Close()
			t.Fatalf("opening %s stream: %s", ip, response.Status)
		}
		return func() { cancel(); response.Body.Close() }
	}
	for range 10 {
		var disconnect []func()
		for range 5 {
			disconnect = append(disconnect, open("192.0.2.1"))
		}
		rejected := openEventStream(t, server, "192.0.2.1", t.Context())
		rejected.Body.Close()
		if rejected.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("sixth stream returned %s, want 429", rejected.Status)
		}
		other := open("192.0.2.2")
		for _, closeStream := range disconnect {
			closeStream()
		}
		other()
		deadline := time.Now().Add(time.Second)
		for {
			streams.mu.Lock()
			openIPs := len(streams.open)
			streams.mu.Unlock()
			if openIPs == 0 && active.Load() == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("disconnect left %d IPs in the counter and %d active subscriptions", openIPs, active.Load())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func eventStore(state *atomic.Int32) fakeStore {
	return fakeStore{get: func(context.Context, string) (db.Scan, error) {
		s := db.Scan{ID: eventScanID, URL: "https://example.com/", Status: "queued"}
		switch state.Load() {
		case 1:
			s.Status = "running"
		case 2:
			s.Status = "running"
			s.Checks = []db.CheckResult{{Check: "headers", Status: "ok", Findings: json.RawMessage("[\n{}\n]")}}
		case 3:
			s.Status = "done"
		}
		return s, nil
	}}
}

func eventServer(t *testing.T, streams *ScanStreams, store ScanStore) *httptest.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewUnstartedServer(NewRouter(store, nil, logger, ParseAllowedOrigins("https://example.com"), nil, true, streams, false, nil))
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	server.Client().Timeout = 3 * time.Second
	t.Cleanup(server.Close)
	return server
}

func openEventStream(t *testing.T, server *httptest.Server, ip string, ctx context.Context) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+eventPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", ip)
	req.Header.Set("Origin", "https://example.com")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func readEvent(t *testing.T, reader *bufio.Reader, kind, status string) string {
	t.Helper()
	event, err := reader.ReadString('\n')
	if err != nil || event != "event: "+kind+"\n" {
		t.Fatalf("event name = %q, err = %v, want %s", event, err, kind)
	}
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "data: ") {
		t.Fatalf("event data = %q, err = %v", line, err)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(line, "data: "), "\n")
	var value struct{ Status string }
	if err := json.Unmarshal([]byte(body), &value); err != nil || value.Status != status {
		t.Fatalf("event data = %q, want status %s, err = %v", body, status, err)
	}
	if line, err := reader.ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("expected a blank event separator, got %q, err = %v", line, err)
	}
	return body
}
