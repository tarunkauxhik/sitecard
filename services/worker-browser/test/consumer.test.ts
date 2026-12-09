import assert from 'node:assert/strict';
import { test } from 'node:test';
import { processRecord } from '../src/consumer.ts';
import type { Delivery } from '../src/consumer.ts';
import type { ScanOutcome } from '../src/findings.ts';

const scanID = 'aabd8770-775c-4b96-8fd9-b69767631de5';
const value = Buffer.from(JSON.stringify({ version: 1, scan_id: scanID, kind: 'browser',
  url: 'https://example.com/', deadline: '2099-12-08T10:30:00Z', attempt: 1 }));
const success: ScanOutcome = { perf: { status: 'ok', findings: [] }, screenshot: { status: 'ok', findings: [] } };

function fakes() {
  const calls: string[] = [];
  const delivery: Delivery = {
    publish: async (result) => { calls.push(`${result.check}:${result.status}`); },
    deadLetter: async () => { calls.push('dlq'); },
    commit: async () => { calls.push('commit'); },
  };
  const scan = async () => { calls.push('scan'); return success; };
  const wait = async (ms: number) => { calls.push(`retry:${ms}`); };
  return { calls, delivery, scan, wait };
}

test('commits only after both results have been acknowledged', async () => {
  const { calls, delivery, scan, wait } = fakes();
  await processRecord(value, delivery, scan, wait);
  assert.deepEqual(calls, ['scan', 'perf:ok', 'screenshot:ok', 'commit']);
});

test('caps the browser audit at 45 seconds or the earlier task deadline', async (t) => {
  const now = Date.parse('2026-12-09T10:00:00Z');
  t.mock.method(Date, 'now', () => now);
  for (const remaining of [50_000, 18_000]) {
    const { delivery } = fakes();
    const task = Buffer.from(JSON.stringify({ ...JSON.parse(value.toString()),
      deadline: new Date(now + remaining).toISOString() }));
    let scanDeadline: number | undefined;
    await processRecord(task, delivery, async (_url, deadline) => {
      scanDeadline = deadline;
      return success;
    });
    assert.equal(scanDeadline, now + Math.min(remaining, 45_000));
  }
});

test('poison tasks go straight to the DLQ before committing', async () => {
  const { calls, delivery, scan, wait } = fakes();
  await processRecord(Buffer.from('malformed'), delivery, scan, wait);
  assert.deepEqual(calls, ['dlq', 'commit']);
});

test('retries our errors three times, then commits only if the DLQ succeeds', async () => {
  const { calls, delivery, wait } = fakes();
  const crash = async () => { calls.push('crash'); throw new Error('internal failure'); };
  await processRecord(value, delivery, crash, wait);
  assert.deepEqual(calls, ['crash', 'retry:100', 'crash', 'retry:400', 'crash', 'retry:1600', 'crash', 'dlq', 'commit']);
  calls.length = 0;
  delivery.deadLetter = async () => { throw new Error('DLQ unavailable'); };
  await assert.rejects(processRecord(value, delivery, crash, wait), /DLQ unavailable/);
  assert.equal(calls.includes('commit'), false);
});

test('resumes publishing after a partial acknowledgment and logs the scan duration once', async (t) => {
  const { calls, delivery, scan, wait } = fakes();
  const log = t.mock.method(console, 'log', () => {});
  const publish = delivery.publish;
  delivery.publish = async (result) => {
    if (result.check === 'screenshot') {
      delivery.publish = publish;
      throw new Error('publish failed');
    }
    await publish(result);
  };
  await processRecord(value, delivery, scan, wait);
  assert.deepEqual(calls, ['scan', 'perf:ok', 'retry:100', 'screenshot:ok', 'commit']);
  assert.equal(log.mock.callCount(), 1);
  const entry = JSON.parse(log.mock.calls[0].arguments[0]);
  assert.deepEqual(Object.keys(entry).sort(), ['duration_ms', 'msg', 'scan_id']);
  assert.equal(entry.scan_id, scanID);
  assert.ok(Number.isInteger(entry.duration_ms) && entry.duration_ms >= 0);
});

test('site failures are results and an expired deadline skips Chrome', async () => {
  const { calls, delivery, scan, wait } = fakes();
  await processRecord(value, delivery, async () => ({
    perf: { status: 'failed', findings: [] }, screenshot: { status: 'failed', findings: [] },
  }), wait);
  assert.deepEqual(calls, ['perf:failed', 'screenshot:failed', 'commit']);
  calls.length = 0;
  const expired = Buffer.from(JSON.stringify({ ...JSON.parse(value.toString()), deadline: '2000-01-01T00:00:00Z' }));
  await processRecord(expired, delivery, scan, wait);
  assert.deepEqual(calls, ['perf:timeout', 'screenshot:timeout', 'commit']);
});

test('a commit error leaves the delivery to Kafka and does not send the task to the DLQ', async () => {
  const { calls, delivery, scan, wait } = fakes();
  delivery.commit = async () => { throw new Error('commit failed'); };
  await assert.rejects(processRecord(value, delivery, scan, wait), /commit failed/);
  assert.deepEqual(calls, ['scan', 'perf:ok', 'screenshot:ok']);
});
