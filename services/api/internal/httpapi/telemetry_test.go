package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestTracingUsesRoutePattern(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(tracenoop.NewTracerProvider()) })

	id := "4bf92f35-77b3-4da6-a3ce-929d0e0e4736"
	req := httptest.NewRequest(http.MethodGet, "/v1/scans/"+id+"?token=secret-value", nil)
	req.RemoteAddr = "203.0.113.9:4321"
	req.Header.Set("Traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
	rec := httptest.NewRecorder()
	NewRouter(nil, nil, nil, nil, nil, false, nil, false, nil).ServeHTTP(rec, req)

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	span := spans[0]
	if span.Name() != "GET /v1/scans/{id}" {
		t.Fatalf("span name = %q", span.Name())
	}
	if span.SpanContext().TraceID().String() == "11111111111111111111111111111111" {
		t.Fatal("a client-supplied traceparent chose the trace")
	}
	text := fmt.Sprint(span.Attributes())
	for _, leak := range []string{"secret-value", "token", "203.0.113.9"} {
		if strings.Contains(text, leak) {
			t.Fatalf("span attributes contain %q: %s", leak, text)
		}
	}
	if !strings.Contains(text, id) || !strings.Contains(text, "503") {
		t.Fatalf("span attributes miss the scan ID or status: %s", text)
	}
}

func TestHealthzHasNoSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(tracenoop.NewTracerProvider()) })

	rec := httptest.NewRecorder()
	NewRouter(nil, nil, nil, nil, nil, false, nil, false, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q, want 200 ok", rec.Code, rec.Body.String())
	}
	if spans := recorder.Started(); len(spans) != 0 {
		t.Fatalf("got %d spans for /healthz, want 0", len(spans))
	}
}
