package httpapi

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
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

func TestRequestCountsByRouteAndStatusClass(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	// Package instruments bind to the first global provider, so no other test may install one.
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	counts := func() map[string]int64 {
		t.Helper()
		var data metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &data); err != nil {
			t.Fatal(err)
		}
		got := map[string]int64{}
		for _, scope := range data.ScopeMetrics {
			for _, m := range scope.Metrics {
				if m.Name != "sitecard.http.requests" {
					continue
				}
				for _, point := range m.Data.(metricdata.Sum[int64]).DataPoints {
					route, _ := point.Attributes.Value(attribute.Key("http.route"))
					class, _ := point.Attributes.Value("status_class")
					if point.Attributes.Len() != 2 {
						t.Fatalf("unexpected attributes: %v", point.Attributes.ToSlice())
					}
					got[route.AsString()+" "+class.AsString()] = point.Value
				}
			}
		}
		return got
	}

	router := NewRouter(nil, nil, nil, nil, nil, false, nil, false, nil)
	// Both SLO routes exist at zero before any request, so the first 5xx counts as an increase.
	want := map[string]int64{
		"POST /v1/scans 2xx": 0, "POST /v1/scans 5xx": 0,
		"GET /v1/scans/{id} 2xx": 0, "GET /v1/scans/{id} 5xx": 0,
	}
	if got := counts(); !maps.Equal(got, want) {
		t.Fatalf("initial counts = %v, want %v", got, want)
	}

	for _, target := range []string{"/v1/scans/4bf92f35-77b3-4da6-a3ce-929d0e0e4736?token=secret", "/healthz", "/wp-login.php"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
	}
	func() {
		defer func() { _ = recover() }()
		panics := http.NewServeMux()
		panics.HandleFunc("POST /v1/scans", func(http.ResponseWriter, *http.Request) { panic("boom") })
		withTracing(panics).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/scans", nil))
	}()
	want["GET /v1/scans/{id} 5xx"] = 1 // no store configured
	want["unmatched 4xx"] = 1
	want["POST /v1/scans 5xx"] = 1
	if got := counts(); !maps.Equal(got, want) {
		t.Fatalf("counts = %v, want %v", got, want)
	}
}
