import assert from 'node:assert/strict';
import { test } from 'node:test';
import { context, propagation, trace } from '@opentelemetry/api';

// Set before the modules load: telemetry.ts starts at import time. Nothing listens on port 1.
process.env.OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:1';
const { contextFromHeaders, flushTelemetry, tracer } = await import('../src/telemetry.ts');
const { processRecord } = await import('../src/consumer.ts');
const { createHandler, createReporter } = await import('../src/service.ts');

const event = Buffer.from(JSON.stringify({
  version: 1, scan_id: '0542dee4-6893-46e3-858f-ce12a8375d66', status: 'done', completed_at: '2026-12-09T00:00:00Z',
}));

test('an unreachable collector neither slows nor fails report delivery', async () => {
  assert.ok(flushTelemetry);
  const producer = tracer.startSpan('outbox publish');
  const headers: Record<string, string> = {};
  propagation.inject(trace.setSpan(context.active(), producer), headers);
  producer.end();
  const scanContext = contextFromHeaders(headers);
  assert.equal(trace.getSpanContext(scanContext)?.traceId, producer.spanContext().traceId);

  const chain: string[] = [];
  let savedTrace: string | undefined;
  const handle = createHandler({
    load: async () => ({ ready: false, findings: [] }),
    save: async (_id, record) => { chain.push(record.source); savedTrace = trace.getActiveSpan()?.spanContext().traceId; return 1; },
  }, createReporter({}), async () => { chain.push('notify'); });
  const started = performance.now();
  await context.with(scanContext, () => processRecord(event, {
    deadLetter: async () => { chain.push('dlq'); }, commit: async () => { chain.push('commit'); },
  }, handle));
  assert.ok(performance.now() - started < 1000, 'telemetry slowed the handler');
  assert.deepEqual(chain, ['fallback', 'notify', 'commit']);
  assert.equal(savedTrace, producer.spanContext().traceId, 'the scan trace was lost across awaits');

  const flushStarted = performance.now();
  await flushTelemetry();
  assert.ok(performance.now() - flushStarted < 4000, 'flush was not bounded');
});
