package telemetry

import (
	"context"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func reset() {
	otel.SetTracerProvider(tracenoop.NewTracerProvider())
	otel.SetMeterProvider(metricnoop.NewMeterProvider())
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
}

func TestSetupOffWithoutEndpoint(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	flush := Setup(context.Background(), "test", slog.New(slog.DiscardHandler))
	flush()
	if _, installed := otel.GetTracerProvider().(*sdktrace.TracerProvider); installed {
		t.Fatal("an SDK tracer provider was installed without an endpoint")
	}
	ctx, span := Tracer().Start(context.Background(), "scan")
	defer span.End()
	if span.IsRecording() {
		t.Fatal("span records with telemetry off")
	}
	if tp := Traceparent(ctx); tp != "" {
		t.Fatalf("traceparent = %q with telemetry off, want none", tp)
	}
}

func TestSetupOnRoundTripsTraceparent(t *testing.T) {
	// The collector is unreachable: setup and propagation must still work without it.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	flush := Setup(context.Background(), "test", slog.New(slog.DiscardHandler))
	t.Cleanup(reset)
	defer flush()
	ctx, span := Tracer().Start(context.Background(), "scan")
	defer span.End()
	tp := Traceparent(ctx)
	if !span.IsRecording() || len(tp) != 55 {
		t.Fatalf("recording=%t traceparent=%q", span.IsRecording(), tp)
	}
	_, child := Tracer().Start(WithTraceparent(context.Background(), tp), "consume")
	defer child.End()
	if child.SpanContext().TraceID() != span.SpanContext().TraceID() {
		t.Fatal("stored traceparent did not continue the trace")
	}
}

func TestSampleRatio(t *testing.T) {
	for value, want := range map[string]float64{"": 1, "0.25": 0.25, " 0 ": 0, "1": 1, "1.5": 1, "-1": 1, "half": 1} {
		if got := SampleRatio(value); got != want {
			t.Errorf("SampleRatio(%q) = %v, want %v", value, got, want)
		}
	}
}
