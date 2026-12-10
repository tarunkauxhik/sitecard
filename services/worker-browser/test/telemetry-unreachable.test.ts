import assert from 'node:assert/strict';
import { test } from 'node:test';
import { context, trace } from '@opentelemetry/api';
import type { ScanOutcome } from '../src/findings.ts';

// Set before the modules load: telemetry.ts starts at import time. Nothing listens on port 1.
process.env.OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:1';
const { contextFromHeaders, flushTelemetry, traceHeaders, tracer } = await import('../src/telemetry.ts');
const { processRecord } = await import('../src/consumer.ts');

const value = Buffer.from(JSON.stringify({ version: 1, scan_id: 'aabd8770-775c-4b96-8fd9-b69767631de5', kind: 'browser',
  url: 'https://example.com/', deadline: '2099-12-08T10:30:00Z', attempt: 1 }));
const success: ScanOutcome = { perf: { status: 'ok', findings: [] }, screenshot: { status: 'ok', findings: [] } };

test('an unreachable collector neither slows nor fails a browser scan, and results carry the trace', async () => {
  assert.ok(flushTelemetry);
  const producer = tracer.startSpan('outbox publish');
  const scanContext = contextFromHeaders(context.with(trace.setSpan(context.active(), producer), traceHeaders));
  producer.end();

  const calls: string[] = [];
  const resultTraces: string[] = [];
  const started = performance.now();
  await context.with(scanContext, () => processRecord(value, {
    publish: async (result) => {
      calls.push(`${result.check}:${result.status}`);
      resultTraces.push(traceHeaders().traceparent?.split('-')[1] ?? '');
    },
    deadLetter: async () => { calls.push('dlq'); },
    commit: async () => { calls.push('commit'); },
  }, async () => success));
  assert.ok(performance.now() - started < 1000, 'telemetry slowed the scan');
  assert.deepEqual(calls, ['perf:ok', 'screenshot:ok', 'commit']);
  assert.deepEqual(resultTraces, [producer.spanContext().traceId, producer.spanContext().traceId]);

  const flushStarted = performance.now();
  await flushTelemetry();
  assert.ok(performance.now() - flushStarted < 4000, 'flush was not bounded');
});
