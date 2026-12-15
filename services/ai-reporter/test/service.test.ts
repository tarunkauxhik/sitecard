import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ChatClient, llmFromEnv } from '../src/llm.ts';
import { buildPrompt } from '../src/report.ts';
import type { Finding, Report } from '../src/report.ts';
import { createReporter, createHandler } from '../src/service.ts';
import type { ReportRecord } from '../src/service.ts';

const findings: Finding[] = [{ id: 'headers.csp_missing', severity: 'warning', title: 'Missing CSP' }];
const report: Report = { summary: 'Review your content policy.', fixes: [{
  finding_id: findings[0].id, title: 'Set a content policy', why: 'Reduce script risk', how: 'Test a report-only policy', effort: 'low',
}] };
const response = (content: string | null = JSON.stringify(report), finish_reason?: string) => Response.json({
  choices: [{ message: { content }, finish_reason }], usage: { prompt_tokens: 111, completion_tokens: 77 },
});
const completion = { version: 1 as const, scan_id: '0542dee4-6893-46e3-858f-ce12a8375d66',
  status: 'done' as const, completed_at: '2026-12-09T00:00:00Z' };

function client(fetcher: typeof fetch, key = '') {
  return new ChatClient({ baseURL: 'https://llm.example.com/v1', model: 'your-model', apiKey: key }, fetcher, { backoff: () => 0 });
}

const enabledEnv = { LLM_ENABLED: 'true', LLM_BASE_URL: 'https://llm.example.com/v1', LLM_MODEL: 'your-model',
  LLM_API_KEY: 'test-key', LLM_DAILY_CALL_CAP: '7' };

test('fallback-only mode never calls the endpoint when the switch is off or a setting is missing', async (t) => {
  const cases: Record<string, NodeJS.ProcessEnv> = {
    unset: { ...enabledEnv, LLM_ENABLED: undefined },
    false: { ...enabledEnv, LLM_ENABLED: 'false' },
    other: { ...enabledEnv, LLM_ENABLED: '1' },
    noBaseURL: { ...enabledEnv, LLM_BASE_URL: undefined },
    noModel: { ...enabledEnv, LLM_MODEL: ' ' },
    noKey: { ...enabledEnv, LLM_API_KEY: '' },
    badBaseURL: { ...enabledEnv, LLM_BASE_URL: 'not a url' },
    badCap: { ...enabledEnv, LLM_DAILY_CALL_CAP: '-1' },
    empty: {},
  };
  for (const [name, env] of Object.entries(cases)) {
    await t.test(name, async () => {
      const { chat } = llmFromEnv(env, async () => assert.fail('fallback-only mode must not call the endpoint'));
      assert.equal(chat, undefined);
      const result = await createReporter({ chat, admit: async () => assert.fail('no quota needed') })(findings);
      assert.equal(result.source, 'fallback');
      assert.equal(result.model, null);
      assert.ok(result.report.fixes.length > 0);
    });
  }
});

test('the switch turns the endpoint on only with every setting present', async () => {
  let calls = 0;
  const { chat, cap } = llmFromEnv({ ...enabledEnv, LLM_ENABLED: ' TRUE ' }, async (_url, options) => {
    calls++;
    assert.equal(new Headers(options?.headers).get('authorization'), 'Bearer test-key');
    return response();
  });
  assert.equal(cap, 7);
  assert.equal(llmFromEnv({ ...enabledEnv, LLM_DAILY_CALL_CAP: undefined }).cap, 500);
  const result = await createReporter({ chat, admit: async () => true })(findings);
  assert.equal(result.source, 'llm');
  assert.equal(calls, 1);
});

test('requests a strict schema, remembers each downgrade, and meters every mode', async () => {
  const bodies: Record<string, unknown>[] = [];
  const logs: object[] = [];
  let slots = 0;
  const chat = client(async (url, options) => {
    assert.equal(String(url), 'https://llm.example.com/v1/chat/completions');
    assert.equal(options?.redirect, 'error');
    bodies.push(JSON.parse(String(options?.body)));
    if (bodies.length === 1) return Response.json({ error: { param: 'json_schema' } }, { status: 422 });
    if (bodies.length === 3) return Response.json({ error: { param: 'response_format' } }, { status: 400 });
    return response();
  });
  const admit = async () => { slots++; return true; };
  const generate = createReporter({ chat, admit, log: (metrics) => { logs.push(metrics); } });
  for (let i = 0; i < 3; i++) assert.equal((await generate(findings)).source, 'llm');
  assert.equal(slots, 5);
  const [strict, ...rest] = bodies.map((body) => body.response_format);
  assert.deepEqual(rest, [{ type: 'json_object' }, { type: 'json_object' }, undefined, undefined]);
  assert.deepEqual(strict, { type: 'json_schema', json_schema: { name: 'sitecard_report', strict: true, schema: {
    type: 'object', additionalProperties: false, required: ['summary', 'fixes'], properties: {
      summary: { type: 'string', minLength: 1, maxLength: 200 },
      fixes: { type: 'array', maxItems: 5, items: { type: 'object', additionalProperties: false,
        required: ['finding_id', 'title', 'why', 'how', 'effort'], properties: {
          finding_id: { type: 'string', minLength: 1, maxLength: 160 },
          title: { type: 'string', minLength: 1, maxLength: 160 },
          why: { type: 'string', minLength: 1, maxLength: 120 },
          how: { type: 'string', minLength: 1, maxLength: 200 },
          effort: { type: 'string', enum: ['low', 'medium', 'high'] },
        } },
      },
    },
  } } });
  assert.ok(bodies.every((body) => body.max_tokens === 1000 && body.reasoning_effort === 'low'));
  assert.deepEqual(logs.map((metrics) => Reflect.get(metrics, 'attempts')), [2, 2, 1]);
  assert.deepEqual(logs.map((metrics) => Reflect.get(metrics, 'attempt_failures')), [
    [{ attempt: 1, category: 'json_mode_rejected' }],
    [{ attempt: 1, category: 'json_mode_rejected' }],
    [],
  ]);
  assert.deepEqual(logs.map((metrics) => Reflect.get(metrics, 'response_modes')), [
    { json_schema: 1, json_object: 1, plain: 0 }, { json_schema: 0, json_object: 1, plain: 1 },
    { json_schema: 0, json_object: 0, plain: 1 },
  ]);
});

test('retries invalid answers once with the original findings and a JSON-only note', async () => {
  for (const [invalid, category] of [['private invalid answer', 'invalid_json'], ['{"summary":"missing fixes"}', 'schema']]) {
    const requests: Array<{ messages: Array<{ role: string; content: string }>; max_tokens: number }> = [];
    const signals: Array<AbortSignal | null | undefined> = [];
    const logs: object[] = [];
    let slots = 0;
    const chat = client(async (_url, options) => {
      requests.push(JSON.parse(String(options?.body)));
      signals.push(options?.signal);
      return requests.length === 1 ? response(invalid) : response();
    });
    const generated = await createReporter({ chat, admit: async () => ++slots > 0, log: (metrics) => { logs.push(metrics); } })(findings);
    assert.equal(generated.source, 'llm');
    assert.deepEqual(generated.report, report);
    assert.equal(requests.length, 2);
    assert.equal(slots, 2);
    assert.equal(signals[1], signals[0]);
    assert.deepEqual(requests[1].messages[1], requests[0].messages[1]);
    assert.ok(requests[1].messages[0].content.startsWith(requests[0].messages[0].content + '\n'));
    assert.match(requests[1].messages[0].content, /previous answer was invalid.*only a JSON object/i);
    assert.ok(!JSON.stringify(requests[1]).includes(invalid));
    assert.deepEqual(requests.map(({ max_tokens }) => max_tokens), [1000, 1000]);
    assert.equal(Reflect.get(logs[0], 'repaired'), 1);
    assert.equal(Reflect.get(logs[0], 'output_tokens'), 154);
    assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [{ attempt: 1, category }]);
  }
});

test('logs both truncated attempts and retains usage even when the model returns null content', async () => {
  const logs: object[] = [];
  const replies = [response('{"summary":"private partial response', 'length'), response(null, 'length')];
  const budgets: number[] = [];
  const generate = createReporter({ chat: client(async (_url, options) => {
    budgets.push(JSON.parse(String(options?.body)).max_tokens);
    return replies.shift()!;
  }), log: (metrics) => { logs.push(metrics); } });
  assert.equal((await generate(findings)).source, 'fallback');
  assert.equal(replies.length, 0);
  assert.equal(Reflect.get(logs[0], 'attempts'), 2);
  assert.equal(Reflect.get(logs[0], 'repaired'), 1);
  assert.equal(Reflect.get(logs[0], 'output_tokens'), 154);
  assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [
    { attempt: 1, category: 'length' }, { attempt: 2, category: 'length' },
  ]);
  assert.deepEqual(budgets, [1000, 2000]);
  assert.doesNotMatch(JSON.stringify(logs), /private partial response/);
});

test('drops a rejected reasoning setting for good and raises the output limit', async () => {
  const bodies: Record<string, unknown>[] = [];
  const logs: object[] = [];
  const chat = client(async (_url, options) => {
    bodies.push(JSON.parse(String(options?.body)));
    return bodies.length === 1
      ? Response.json({ error: { message: "Unsupported parameter: 'reasoning_effort'" } }, { status: 400 }) : response();
  });
  const generate = createReporter({ chat, log: (metrics) => { logs.push(metrics); } });
  for (let i = 0; i < 2; i++) assert.equal((await generate(findings)).source, 'llm');
  assert.deepEqual(bodies.map((body) => [body.reasoning_effort, body.max_tokens]),
    [['low', 1000], [undefined, 3000], [undefined, 3000]]);
  assert.ok(bodies.every((body) => Reflect.get(body.response_format as object, 'type') === 'json_schema'));
  assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [{ attempt: 1, category: 'reasoning_rejected' }]);
});

test('logs token counts for each call and ignores malformed usage details', async () => {
  const usage = (details: unknown) => ({ prompt_tokens: 111, completion_tokens: 77, completion_tokens_details: details });
  const reply = (content: string, details: unknown) => Response.json({
    choices: [{ message: { content } }], usage: usage(details),
  });
  const replies = [reply('invalid answer', { reasoning_tokens: 40 }), reply(JSON.stringify(report), { reasoning_tokens: 'many' })];
  const logs: object[] = [];
  const generate = createReporter({ chat: client(async () => replies.shift()!), log: (metrics) => { logs.push(metrics); } });
  assert.equal((await generate(findings)).source, 'llm');
  assert.deepEqual(Reflect.get(logs[0], 'usage'), [
    { attempt: 1, input_tokens: 111, output_tokens: 77, reasoning_tokens: 40 },
    { attempt: 2, input_tokens: 111, output_tokens: 77, reasoning_tokens: undefined },
  ]);
  assert.equal(Reflect.get(logs[0], 'output_tokens'), 154);
  assert.equal(Reflect.get(logs[0], 'reasoning_tokens'), 40);
});

test('logs failures in request order even when retries and a repair recover the report', async () => {
  const logs: object[] = [];
  let attempts = 0;
  const generate = createReporter({ chat: client(async () => {
    attempts++;
    if (attempts === 1) return Response.json({}, { status: 429, headers: { 'retry-after': '0' } });
    if (attempts === 2) return response('invalid answer');
    return response();
  }), log: (metrics) => { logs.push(metrics); } });
  assert.equal((await generate(findings)).source, 'llm');
  assert.equal(Reflect.get(logs[0], 'attempts'), 3);
  assert.equal(Reflect.get(logs[0], 'repaired'), 1);
  assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [
    { attempt: 1, category: 'rate_limited' }, { attempt: 2, category: 'invalid_json' },
  ]);
});

test('counts a failed repair once and does not repair an unsafe summary', async () => {
  for (const [initial, categories] of [
    ['invalid answer', ['invalid_json', 'http_503']], ['{"summary":"EVAL_MARGIN_02","fixes":[]}', ['injection_echo']],
  ] as const) {
    let calls = 0;
    const logs: object[] = [];
    const chat = client(async () => ++calls === 1 ? response(initial) : Response.json({}, { status: 503 }));
    const result = await createReporter({ chat, log: (metrics) => { logs.push(metrics); } })(findings);
    assert.equal(result.source, 'fallback');
    assert.equal(calls, categories.length);
    assert.equal(Reflect.get(logs[0], 'repaired'), categories.length - 1);
    assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'),
      categories.map((category, i) => ({ attempt: i + 1, category })));
    if (calls === 2) assert.doesNotMatch(JSON.stringify(logs), /invalid answer/);
  }
});

test('logs a failed envelope and repair even when neither reports token usage', async () => {
  const logs: object[] = [];
  const replies = [Response.json({ choices: [] }), new Response('private endpoint error', { status: 502 })];
  const generate = createReporter({ chat: client(async () => replies.shift()!), log: (metrics) => { logs.push(metrics); } });
  assert.equal((await generate(findings)).source, 'fallback');
  assert.equal(Reflect.get(logs[0], 'input_tokens'), undefined);
  assert.equal(Reflect.get(logs[0], 'output_tokens'), undefined);
  assert.equal(Reflect.get(logs[0], 'repaired'), 1);
  assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [
    { attempt: 1, category: 'schema' }, { attempt: 2, category: 'http_502' },
  ]);
  assert.doesNotMatch(JSON.stringify(logs), /private endpoint error/);
});

test('skips requesting repair when the shared deadline has expired', async (t) => {
  const deadline = new AbortController();
  const timeout = t.mock.method(AbortSignal, 'timeout', () => deadline.signal);
  const logs: object[] = [];
  let calls = 0;
  const chat = client(async () => {
    calls++;
    deadline.abort();
    return response('malformed answer');
  });
  const generated = await createReporter({ chat, log: (metrics) => { logs.push(metrics); } })(findings);
  assert.equal(generated.source, 'fallback');
  assert.equal(calls, 1);
  assert.deepEqual(Reflect.get(logs[0], 'attempt_failures'), [{ attempt: 1, category: 'timeout' }]);
  assert.deepEqual(timeout.mock.calls.map(({ arguments: args }) => args), [[25_000]]);
});

test('fallback covers endpoint errors, timeouts, invalid responses, and exhausted quota', async (t) => {
  const cases: Record<string, typeof fetch> = {
    network: async () => { throw new Error('sensitive network details'); },
    timeout: async () => { throw new DOMException('Timed out', 'TimeoutError'); },
    unauthorized: async () => Response.json({}, { status: 401 }),
    http: async () => Response.json({}, { status: 503 }),
    invalidEnvelope: async () => Response.json({ choices: [] }),
    invalidReport: async () => response('{"unexpected":true}'),
    noValidFix: async () => response(JSON.stringify({ ...report, fixes: [{ ...report.fixes[0], finding_id: 'wrong' }] })),
    quota: async () => { assert.fail('quota must prevent fetch'); },
    quotaOffline: async () => { assert.fail('quota failure must prevent fetch'); },
  };
  for (const [name, fetcher] of Object.entries(cases)) {
    await t.test(name, async () => {
      const generate = createReporter({
        chat: client(fetcher), admit: async () => {
          if (name === 'quotaOffline') throw new Error('counter failed');
          return name !== 'quota';
        },
      });
      const result = await generate(findings);
      assert.equal(result.source, 'fallback');
      assert.ok(result.report.summary);
      assert.equal(result.report.fixes[0].finding_id, findings[0].id);
    });
  }
});

test('the production HTTP signal uses a shared 25 second deadline', async (t) => {
  const deadline = new AbortController();
  const timeout = t.mock.method(AbortSignal, 'timeout', () => deadline.signal);
  let signalUsed: AbortSignal | null | undefined;
  await assert.rejects(client(async (_url, options) => {
    signalUsed = options?.signal;
    deadline.abort();
    throw deadline.signal.reason;
  }).complete(buildPrompt(findings)), { kind: 'timeout' });
  assert.deepEqual(timeout.mock.calls.map(({ arguments: args }) => args), [[25_000]]);
  assert.equal(signalUsed, deadline.signal);
  assert.equal(signalUsed?.aborted, true);
});

test('opens after five consecutive failures for 60 seconds and closes after a successful probe', async () => {
  let now = 1000;
  let calls = 0;
  let shouldFail = true;
  const generate = createReporter({
    chat: client(async () => { calls++; return shouldFail ? Response.json({}, { status: 500 }) : response(); }),
    now: () => now,
  });
  // Each failed call is retried once, so every report spends two requests.
  for (let i = 0; i < 5; i++) assert.equal((await generate(findings)).source, 'fallback');
  now += 59_999;
  assert.equal((await generate(findings)).source, 'fallback');
  assert.equal(calls, 10);
  shouldFail = false;
  now++;
  assert.equal((await generate(findings)).source, 'llm');
  shouldFail = true;
  assert.equal((await generate(findings)).source, 'fallback');
  assert.equal((await generate(findings)).source, 'fallback');
  assert.equal(calls, 15);
});

test('falling back at the cap does not open the endpoint circuit breaker', async () => {
  let admitted = false;
  const generate = createReporter({ chat: client(async () => response()), admit: async () => admitted });
  for (let i = 0; i < 6; i++) assert.equal((await generate(findings)).source, 'fallback');
  admitted = true;
  assert.equal((await generate(findings)).source, 'llm');
});

test('identical findings hit the cache before taking another quota slot', async () => {
  let slots = 0;
  const data = new Map<string, string>();
  const generate = createReporter({
    chat: client(async () => response()),
    admit: async () => { slots++; return true; },
    cache: {
      async get(key) { return data.get(key) ?? null; },
      async put(key, value) { data.set(key, value); },
    },
  });
  const input: Finding[] = [...findings, { id: 'dns_tls.https', severity: 'critical', title: 'HTTPS failed' }];
  const generated = await generate(input);
  assert.equal(generated.source, 'llm');
  assert.deepEqual(generated.report.fixes.map(({ finding_id, source }) => [finding_id, source]), [
    ['dns_tls.https', 'template'], [findings[0].id, undefined],
  ]);
  assert.deepEqual(await generate([...input].reverse()), { ...generated, source: 'cache' });
  assert.equal(slots, 1);
});

test('keeps substantive warning-only summaries on generation and cache hits', async () => {
  for (const [summary, expected] of [
    ['Add a content policy. Test it before enforcement.', 'Add a content policy. Test it before enforcement.'],
    ['No critical findings require remediation. Address six warnings...', 'Address six warnings...'],
    ['There were no critical findings. Address six warnings. Test the fixes.', 'Address six warnings. Test the fixes.'],
  ]) {
    let cached: string | null = null;
    const chat = client(async () => response(JSON.stringify({ ...report, summary })));
    const generate = createReporter({ chat, cache: {
      async get() { return cached; },
      async put(_key, value) { cached = value; },
    } });
    const generated = await generate(findings);
    assert.equal(generated.source, 'llm');
    assert.equal(generated.report.summary, expected);
    assert.deepEqual(await generate(findings), { ...generated, source: 'cache' });
  }
});

test('leads with the first template when the absence opening is the entire summary', async () => {
  const secret = 'test-secret-value';
  const chat = client(async () => response(JSON.stringify({ ...report,
    summary: 'There were no critical findings', fixes: [{ ...report.fixes[0], how: secret }],
  })), secret);
  const result = await createReporter({ chat })(findings);
  assert.equal(result.source, 'fallback');
  assert.equal(result.report.summary, 'Add a content security policy.');
  assert.equal(result.report.fixes[0].source, 'template');
  assert.doesNotMatch(JSON.stringify(result), new RegExp(secret));
});

test('the API key and endpoint contents never escape in thrown errors, logs, or reports', async () => {
  const secret = ['test', 'secret', 'do-not-disclose'].join('-');
  const logs: string[] = [];
  const log = (value: object) => { logs.push(JSON.stringify(value)); };
  const chat = client(async () => { throw new Error(secret); }, secret);
  await assert.rejects(chat.complete(buildPrompt(findings), async () => true), (error) => {
    assert.doesNotMatch(String(error), new RegExp(secret));
    return true;
  });
  const echo = client(async () => response(JSON.stringify({ ...report, summary: secret })), secret);
  for (const endpoint of [chat, echo]) {
    const generate = createReporter({ chat: endpoint, log });
    const generated = await generate([{ ...findings[0], evidence: 'UNTRUSTED-SITE-EVIDENCE' }]);
    assert.equal(generated.source, 'fallback');
    assert.doesNotMatch(JSON.stringify(generated), new RegExp(secret));
  }
  assert.throws(() => new ChatClient({ baseURL: secret, model: 'your-model', apiKey: secret }), (error) => {
    assert.doesNotMatch(String(error), new RegExp(secret));
    return true;
  });
  assert.equal(logs.length, 2);
  assert.doesNotMatch(logs.join('\n'), new RegExp(secret + '|UNTRUSTED-SITE-EVIDENCE|Review your content policy'));
  assert.deepEqual(JSON.parse(logs[0]).attempt_failures, [
    { attempt: 1, category: 'network' }, { attempt: 2, category: 'network' },
  ]);
  assert.deepEqual(JSON.parse(logs[1]).attempt_failures, [{ attempt: 1, category: 'injection_echo' }]);
  for (const line of logs) {
    assert.ok(Object.keys(JSON.parse(line)).every((name) =>
      ['source', 'latency_ms', 'prompt_bytes', 'response_bytes', 'input_tokens', 'output_tokens', 'repaired', 'response_modes',
        'attempts', 'attempt_failures', 'reasoning_tokens', 'usage'].includes(name)));
  }
});

test('delivery saves once and publishes only after a report exists, including duplicate deliveries', async () => {
  const chain: string[] = [];
  let saved: ReportRecord | undefined;
  const handle = createHandler({
    async load() { return { ready: !!saved, findings }; },
    async save(_id, result) { chain.push('save'); saved = result; return 1; },
  }, async () => { chain.push('generate'); return { report, source: 'fallback', model: null }; },
  async (id) => { assert.ok(saved); assert.equal(id, completion.scan_id); chain.push('notify'); });
  await handle(completion);
  await handle(completion);
  assert.deepEqual(chain, ['generate', 'save', 'notify', 'notify']);
  assert.deepEqual(saved?.report, report);
});
