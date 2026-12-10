import assert from 'node:assert/strict';
import { test } from 'node:test';
import { context, propagation, trace } from '@opentelemetry/api';

// telemetry.ts starts at import time, so the endpoint must be unset before it loads.
delete process.env.OTEL_EXPORTER_OTLP_ENDPOINT;
const { flushTelemetry, sampleRatio, startTelemetry } = await import('../src/telemetry.ts');

test('telemetry stays off without an endpoint', () => {
  assert.equal(flushTelemetry, undefined);
  assert.equal(startTelemetry({}), undefined);
  assert.equal(startTelemetry({ OTEL_EXPORTER_OTLP_ENDPOINT: ' ' }), undefined);
  const span = trace.getTracer('test').startSpan('scan');
  assert.equal(span.isRecording(), false);
  const headers: Record<string, string> = {};
  propagation.inject(trace.setSpan(context.active(), span), headers);
  assert.deepEqual(headers, {});
});

test('sample ratio defaults to every trace for missing or invalid values', () => {
  for (const [value, want] of [[undefined, 1], ['', 1], ['0.25', 0.25], ['0', 0], ['2', 1], ['half', 1]] as const) {
    assert.equal(sampleRatio(value), want, String(value));
  }
});
