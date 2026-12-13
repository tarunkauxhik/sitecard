package httpapi

import (
	"context"
	"net/http"

	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

var (
	meter          = telemetry.Meter()
	scanSubmits, _ = meter.Int64Counter("sitecard.scan.submissions",
		metric.WithDescription("Accepted scan submissions by result: created, cached or coalesced"))
	cacheHits, _ = meter.Int64Counter("sitecard.cache.hits",
		metric.WithDescription("Cached report hits by layer: redis or postgres"))
	rateLimited, _ = meter.Int64Counter("sitecard.ratelimit.rejections",
		metric.WithDescription("Requests rejected by rate limits, by route"))
)

func countSubmission(ctx context.Context, result string) {
	scanSubmits.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

// withTracing starts one server span per request, named by the route pattern so no path,
// query or client address reaches telemetry. Incoming trace headers are ignored: a public
// caller must not choose the trace a scan joins.
func withTracing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The container healthcheck calls this every few seconds and would flood the traces.
		// Add any new health or readiness route here.
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		ctx, span := telemetry.Tracer().Start(r.Context(), "HTTP "+r.Method, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		r = r.WithContext(ctx)
		next.ServeHTTP(recorder, r)
		// ServeMux sets Pattern on the request it routed, which is r.
		if r.Pattern != "" {
			span.SetName(r.Pattern)
		}
		span.SetAttributes(attribute.String("http.request.method", r.Method), attribute.String("http.route", r.Pattern),
			attribute.Int("http.response.status_code", recorder.status))
		if id := r.PathValue("id"); scanIDPattern.MatchString(id) {
			span.SetAttributes(attribute.String("sitecard.scan_id", id))
		}
		if recorder.status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(recorder.status))
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and deadlines for SSE.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
