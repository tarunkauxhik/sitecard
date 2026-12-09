import assert from 'node:assert/strict';
import { test } from 'node:test';
import { startMockEndpoint } from '../evals/mock.ts';
import type { MockReply } from '../evals/mock.ts';
import { ChatClient, LLMError } from '../src/llm.ts';
import { buildPrompt } from '../src/report.ts';
import type { Finding } from '../src/report.ts';

const findings: Finding[] = [{ id: 'headers.csp_missing', severity: 'warning', title: 'Missing CSP' }];

async function call(replies: MockReply[], options: { timeoutMs?: number; backoff?: () => number } = {}) {
  let requests = 0;
  let slots = 0;
  let switches = 0;
  const endpoint = await startMockEndpoint(() => replies[Math.min(requests++, replies.length - 1)] ??
    { content: JSON.stringify({ summary: 'ok', fixes: [] }) });
  const chat = new ChatClient({ baseURL: endpoint.baseURL, model: 'your-model', apiKey: '' }, fetch,
    { backoff: 'backoff' in options ? options.backoff : () => 0, onJsonModeOff: () => { switches++; } });
  const started = performance.now();
  try {
    const result = await chat.complete(buildPrompt(findings), async () => { slots++; return true; },
      AbortSignal.timeout(options.timeoutMs ?? 15_000)).then((value) => value, (error: unknown) => error);
    return { result, requests, slots, switches, elapsed: performance.now() - started, chat };
  } finally {
    endpoint.close();
  }
}

const kind = (value: unknown) => value instanceof LLMError ? value.kind : 'ok';
const okReply = { content: JSON.stringify({ summary: 'ok', fixes: [] }) };

test('retries once after 429 or 5xx and each attempt takes a quota slot', async () => {
  for (const failure of [{ status: 429, headers: { 'retry-after': '0' } }, { status: 500 }, { status: 503 }]) {
    const { result, requests, slots } = await call([failure, okReply]);
    assert.equal(kind(result), 'ok', String(failure.status));
    assert.equal(requests, 2);
    assert.equal(slots, 2);
  }
});

test('retries once after a dropped connection', async () => {
  const { result, requests } = await call([{ drop: true }, okReply]);
  assert.equal(kind(result), 'ok');
  assert.equal(requests, 2);
});

test('gives up after the single retry with a content-free category', async () => {
  const cases: [MockReply, string][] = [
    [{ status: 429, headers: { 'retry-after': '0' } }, 'rate_limited'],
    [{ status: 502, body: 'upstream said something private' }, 'http_502'],
    [{ drop: true }, 'network'],
  ];
  for (const [reply, expected] of cases) {
    const { result, requests } = await call([reply]);
    assert.equal(kind(result), expected);
    assert.equal(requests, 2);
    assert.doesNotMatch(String(result), /private|retry/i);
  }
});

test('does not retry client errors other than 429', async () => {
  for (const status of [400, 401, 404, 422]) {
    const { result, requests } = await call([{ status }]);
    assert.equal(kind(result), 'http_' + status);
    assert.equal(requests, 1);
  }
});

test('honors Retry-After in seconds and as an HTTP date', async () => {
  const waited = await call([{ status: 429, headers: { 'retry-after': '1' } }, okReply]);
  assert.equal(kind(waited.result), 'ok');
  assert.ok(waited.elapsed >= 950, 'waited ' + waited.elapsed);
  const past = await call([{ status: 503, headers: { 'retry-after': new Date(Date.now() - 5000).toUTCString() } }, okReply]);
  assert.equal(kind(past.result), 'ok');
  assert.equal(past.requests, 2);
});

test('skips the retry when the wait would pass the 15 second deadline', async () => {
  const header = await call([{ status: 429, headers: { 'retry-after': '30' } }, okReply]);
  assert.equal(kind(header.result), 'rate_limited');
  assert.equal(header.requests, 1);
  assert.ok(header.elapsed < 1000);
  const backoff = await call([{ status: 503 }, okReply], { backoff: () => 20_000 });
  assert.equal(kind(backoff.result), 'http_503');
  assert.equal(backoff.requests, 1);
});

test('the default backoff waits between half a second and a second', async () => {
  const { result, elapsed } = await call([{ status: 500 }, okReply], { backoff: undefined });
  assert.equal(kind(result), 'ok');
  assert.ok(elapsed >= 450 && elapsed < 2000, 'waited ' + elapsed);
});

test('a slow endpoint is a timeout and is not retried', async () => {
  const { result, requests, elapsed } = await call([{ delayMs: 1000 }], { timeoutMs: 100 });
  assert.equal(kind(result), 'timeout');
  assert.equal(requests, 1);
  assert.ok(elapsed < 900);
});

test('counts the JSON-mode switch and reports a plain-mode failure after it as json_mode_rejected', async () => {
  const reject = { status: 400, body: JSON.stringify({ error: { param: 'response_format' } }) };
  const recovered = await call([reject, okReply]);
  assert.equal(kind(recovered.result), 'ok');
  assert.equal(recovered.switches, 1);
  assert.equal(recovered.chat.jsonModeSwitches, 1);
  const failed = await call([reject, { status: 400 }]);
  assert.equal(kind(failed.result), 'json_mode_rejected');
  assert.equal(failed.switches, 1);
  assert.equal(failed.requests, 2);
});

test('unusable envelopes map to content categories', async () => {
  const cases: [MockReply, string][] = [
    [{ status: 200, body: 'not json' }, 'invalid_json'],
    [{ status: 200, body: JSON.stringify({ choices: [] }) }, 'schema'],
    [{ ...okReply, finishReason: 'length' }, 'invalid_json'],
  ];
  for (const [reply, expected] of cases) assert.equal(kind((await call([reply])).result), expected);
});
