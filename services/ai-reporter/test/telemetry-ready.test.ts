import assert from 'node:assert/strict';
import { test } from 'node:test';
import { metrics } from '@opentelemetry/api';
import { AggregationTemporality, InMemoryMetricExporter, MeterProvider, PeriodicExportingMetricReader } from '@opentelemetry/sdk-metrics';
import type { Histogram } from '@opentelemetry/sdk-metrics';

// Installed before the modules load, because instruments are created at import time.
delete process.env.OTEL_EXPORTER_OTLP_ENDPOINT;
const exporter = new InMemoryMetricExporter(AggregationTemporality.CUMULATIVE);
const provider = new MeterProvider({ readers: [new PeriodicExportingMetricReader({ exporter, exportIntervalMillis: 60_000 })] });
metrics.setGlobalMeterProvider(provider);
const { createHandler } = await import('../src/service.ts');

test('ready time is recorded once per stored report and has a bucket at the 45 s target', async () => {
  const stored = [12.5, undefined];
  let ready = false;
  const handle = createHandler({
    load: async () => ({ ready, findings: [] }),
    save: async () => stored.shift(),
  }, async () => ({ report: { summary: 'One', fixes: [] }, source: 'fallback', model: null }), async () => {});
  const completion = { version: 1, scan_id: '0542dee4-6893-46e3-858f-ce12a8375d66', status: 'done', completed_at: '2026-12-14T00:00:00Z' } as const;
  await handle(completion); // stored by this delivery
  await handle(completion); // another delivery stored it first
  ready = true;
  await handle(completion); // redelivery after the report exists

  await provider.forceFlush();
  const metric = exporter.getMetrics().flatMap(({ scopeMetrics }) => scopeMetrics).flatMap(({ metrics }) => metrics)
    .find(({ descriptor }) => descriptor.name === 'sitecard.ai.ready_time');
  assert.equal(metric?.descriptor.unit, 's');
  assert.equal(metric.dataPoints.length, 1);
  assert.deepEqual(metric.dataPoints[0].attributes, {});
  const histogram = metric.dataPoints[0].value as Histogram;
  assert.equal(histogram.count, 1);
  assert.equal(histogram.sum, 12.5);
  assert.ok(histogram.buckets.boundaries.includes(45));
  await provider.shutdown();
});
