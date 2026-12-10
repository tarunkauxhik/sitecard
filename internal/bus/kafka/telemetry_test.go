package kafka

import (
	"context"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestHeaderCarrierRoundTrip(t *testing.T) {
	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled, Remote: true}))

	// With telemetry off the global propagator writes nothing.
	var headers []kgo.RecordHeader
	otel.GetTextMapPropagator().Inject(ctx, (*headerCarrier)(&headers))
	if len(headers) != 0 {
		t.Fatalf("telemetry off wrote headers: %+v", headers)
	}

	propagator := propagation.TraceContext{}
	headers = []kgo.RecordHeader{{Key: "traceparent", Value: []byte("stale")}, {Key: "error", Value: []byte("kept")}}
	propagator.Inject(ctx, (*headerCarrier)(&headers))
	if len(headers) != 2 || string(headers[0].Value) != "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" {
		t.Fatalf("inject did not replace the traceparent header: %+v", headers)
	}
	got := trace.SpanContextFromContext(propagator.Extract(context.Background(), (*headerCarrier)(&headers)))
	if got.TraceID() != traceID || got.SpanID() != spanID || !got.IsSampled() {
		t.Fatalf("extracted %v", got)
	}
}
