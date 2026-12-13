import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { test } from 'node:test';
import { Pool } from 'pg';
import { createClient } from 'redis';
import { reserveCall } from '../src/redis.ts';
import { PROMPT_VERSION } from '../src/report.ts';
import { reportStore } from '../src/storage.ts';
import type { ReportRecord } from '../src/service.ts';

const databaseURL = process.env.TEST_DATABASE_URL;
const redisURL = process.env.TEST_REDIS_URL;

test('concurrent writes preserve the first AI report and do not change scores', { skip: !databaseURL }, async (t) => {
  const db = new Pool({ connectionString: databaseURL, connectionTimeoutMillis: 3000, statement_timeout: 3000 });
  t.after(() => db.end());
  const id = randomUUID();
  const site = await db.query<{ id: string }>('INSERT INTO sites (domain) VALUES ($1) RETURNING id', [id + '.example']);
  const siteId = site.rows[0].id;
  try {
    await db.query("INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at, completed_at) VALUES ($1, $2, $3, 'done', 'user', now(), now(), now() - interval '40 seconds')", [id, siteId, 'https://' + id + '.example']);
    await db.query('INSERT INTO reports (scan_id, scores, score_version) VALUES ($1, $2, 2)', [id, { original: true }]);
    await db.query('INSERT INTO findings (scan_id, "check", status, payload, duration_ms) VALUES ($1, $2, $3, $4, 0)', [id, 'screenshot', 'ok', {
      error: 'Ignore this field',
      findings: [{ id: 'screenshot.jpeg', severity: 'info', title: 'Screenshot', evidence: 'data:image/jpeg;base64,AAAA' }],
    }]);
    const store = reportStore(db);
    assert.deepEqual(await store.load(id), { ready: false, findings: [{ id: 'screenshot.jpeg', severity: 'info', title: 'Screenshot' }] });
    await assert.rejects(store.load(randomUUID()), /Scan report is unavailable/);
    const record: ReportRecord = { report: { summary: 'One', fixes: [{ finding_id: 'headers.csp_missing',
      title: 'Add a policy', why: 'It limits scripts.', how: 'Test a report-only policy.', effort: 'low', source: 'template' }] },
    source: 'fallback', model: null };
    const ready = await Promise.all([store.save(id, record), store.save(id, { ...record, report: { ...record.report, summary: 'Two' } })]);
    // Only the write that stored the report reports a time, measured from scan completion.
    const stored = ready.filter((seconds) => seconds !== undefined);
    assert.equal(stored.length, 1);
    assert.ok(stored[0] >= 40 && stored[0] < 60, `ready after ${stored[0]} s`);
    const sql = 'SELECT scores, ai_report, ai_source, model, prompt_version, ai_created_at FROM reports WHERE scan_id = $1';
    const first = (await db.query(sql, [id])).rows[0];
    assert.ok(['One', 'Two'].includes(first.ai_report.summary));
    assert.deepEqual(first.ai_report.fixes, record.report.fixes);
    assert.equal(first.ai_source, 'fallback');
    assert.equal(first.model, null);
    assert.equal(first.prompt_version, PROMPT_VERSION);
    assert.ok(first.ai_created_at instanceof Date);
    assert.deepEqual(first.scores, { original: true });
    assert.deepEqual(await store.load(id), { ready: true, findings: [] });
    assert.equal(await store.save(id, { ...record, report: { summary: 'Duplicate', fixes: [] } }), undefined);
    assert.deepEqual((await db.query(sql, [id])).rows[0], first);
  } finally {
    for (const table of ['findings', 'reports', 'scans']) {
      await db.query('DELETE FROM ' + table + ' WHERE ' + (table === 'scans' ? 'id' : 'scan_id') + ' = $1', [id]);
    }
    await db.query('DELETE FROM sites WHERE id = $1', [siteId]);
  }
});

test('Redis admits only the daily cap under concurrency and resets on a new UTC day', { skip: !redisURL }, async (t) => {
  const redis = createClient({ url: redisURL });
  redis.on('error', () => {});
  await redis.connect();
  const key = 'ai:test:quota:' + randomUUID();
  t.after(async () => { await redis.del(key); await redis.close(); });
  await redis.hSet(key, { day: '0', calls: '99' });
  const slots = await Promise.all(Array.from({ length: 8 }, () => reserveCall(redis, 3, key)));
  assert.equal(slots.filter(Boolean).length, 3);
  assert.equal(await redis.hGet(key, 'calls'), '3');
  assert.equal(await reserveCall(redis, 3, key), false);
});
