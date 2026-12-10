package db

import (
	"context"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var scanDuration, _ = telemetry.Meter().Float64Histogram("sitecard.scan.duration",
	metric.WithDescription("Time from scan request to completion, by terminal status"),
	metric.WithUnit("s"),
	metric.WithExplicitBucketBoundaries(1, 2, 5, 10, 15, 20, 30, 40, 50, 60, 90))

// recordCompletion runs only after the completing transaction commits.
func recordCompletion(ctx context.Context, status string, took time.Duration) {
	scanDuration.Record(ctx, took.Seconds(), metric.WithAttributes(attribute.String("status", status)))
}
