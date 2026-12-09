import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { assertResult, parseTask } from '../src/contracts.ts';
import type { CheckResult } from '../src/contracts.ts';
import { challengeOutcome } from '../src/bot-protection.ts';
import { mapPerformance, mapScreenshot } from '../src/findings.ts';

const fixture = JSON.parse(readFileSync(new URL('fixtures/lighthouse.json', import.meta.url), 'utf8'));
const scanID = 'aabd8770-775c-4b96-8fd9-b69767631de5';

test('maps a final challenge page to blocked, schema-valid browser results', () => {
  const url = 'https://example.com/';
  const cases = [
    ['Cloudflare', { title: 'Just a moment...', url, html: '<script src="/cdn-cgi/challenge-platform/h/g/orchestrate/chl_page/v1"></script>' }],
    ['Cloudflare', { title: 'Just a moment...', url: url + 'cdn-cgi/challenge-platform/h/g/flow' }],
    ['Akamai', { title: 'Access Denied', url: 'https://errors.edgesuite.net/18.redacted' }],
    ['Imperva/Incapsula', { title: 'Request unsuccessful', url: url + '_Incapsula_Resource' }],
    ['DataDome', { title: 'Please verify', url: 'https://geo.captcha-delivery.com/captcha/' }],
    ['PerimeterX/HUMAN', { title: 'Access denied', url: 'https://captcha.px-cdn.net/demo/captcha.html' }],
    ['AWS WAF', { title: '', url, status: 202, headers: { 'x-amzn-waf-action': 'challenge' } }],
  ] as const;
  for (const [vendor, page] of cases) {
    const outcome = challengeOutcome(page);
    assert.ok(outcome, vendor);
    for (const check of ['perf', 'screenshot'] as const) {
      const result: CheckResult = outcome[check];
      assert.equal(result.status, 'blocked');
      assert.equal(result.blocked_by_bot_protection, true);
      assert.doesNotThrow(() => assertResult({ version: 1, scan_id: scanID, check, duration_ms: 1, ...result }));
    }
    assert.equal(outcome.perf.findings[0].evidence, vendor);
    assert.deepEqual(outcome.screenshot.findings, []);
  }
  assert.equal(challengeOutcome({ title: 'Access Denied', url, status: 403 }), undefined);
  assert.equal(challengeOutcome({ title: 'Just a moment...', url, status: 403 }), undefined);
  assert.equal(challengeOutcome({ title: 'Access Denied', url: url + '?https://errors.edgesuite.net/', status: 403 }), undefined);
  assert.equal(challengeOutcome({ title: 'Access Denied', url: 'https://errors.edgesuite.net.example.com/', status: 403 }), undefined);
  for (const html of [
    '<iframe src="https://geo.captcha-delivery.com.example.com/captcha/"></iframe>',
    '<p>Contact support about px-captcha.</p>',
    '<a href="https://docs.awswaf.com/">Help</a><script src="/challenge.js"></script>',
  ]) {
    assert.equal(challengeOutcome({ title: 'Access Denied', url, status: 403, html }), undefined);
  }
});

test('maps the recorded mobile Lighthouse report to findings', () => {
  const findings = mapPerformance(fixture);
  assert.deepEqual(findings.map(({ id }) => id), [
    'perf.score', 'perf.lcp', 'perf.cls', 'perf.tbt', 'perf.fcp', 'perf.speed_index',
  ]);
  assert.equal(findings[0].evidence, `${Math.round(fixture.categories.performance.score * 100)}/100`);
  const auditIDs = ['largest-contentful-paint', 'cumulative-layout-shift', 'total-blocking-time',
    'first-contentful-paint', 'speed-index'];
  assert.deepEqual(findings.slice(1).map(({ evidence }) => evidence),
    auditIDs.map((id) => fixture.audits[id].displayValue));
  const report = structuredClone(fixture);
  report.categories.performance.score = 0.89;
  report.audits[auditIDs[0]].score = 0.49;
  report.audits[auditIDs[1]].score = 0.9;
  report.audits[auditIDs[2]].score = 0.5;
  report.audits[auditIDs[3]].score = null;
  assert.deepEqual(mapPerformance(report).slice(0, 5).map(({ severity }) => severity),
    ['warning', 'critical', 'pass', 'warning', 'info']);
  report.categories.performance.score = 0.49;
  assert.equal(mapPerformance(report)[0].severity, 'critical');
  report.categories.performance.score = 0.9;
  assert.equal(mapPerformance(report)[0].severity, 'pass');
});

test('caps screenshot width and the full JPEG data URL size', () => {
  function jpeg(width: number, bytes: number) {
    const image = Buffer.alloc(bytes);
    Buffer.from([0xff, 0xd8, 0xff, 0xc0, 0, 17, 8, 0, 40]).copy(image);
    image.writeUInt16BE(width, 9);
    return `data:image/jpeg;base64,${image.toString('base64')}`;
  }
  const allowed = jpeg(800, 149982);
  assert.equal(mapScreenshot(allowed).evidence, allowed);
  for (const screenshot of [jpeg(801, 24), jpeg(800, 149983)]) {
    assert.equal(mapScreenshot(screenshot).severity, 'info');
    assert.equal(mapScreenshot(screenshot).evidence, undefined);
  }
  assert.equal(mapScreenshot('data:image/jpeg;base64,abc').evidence, undefined);
});

test('validates the shared task and result contracts', () => {
  const task = { version: 1, scan_id: scanID, kind: 'browser', url: 'https://example.com/',
    deadline: '2026-12-08T10:30:00Z', attempt: 1 };
  assert.deepEqual(parseTask(Buffer.from(JSON.stringify(task))), { ...task, url: 'https://example.com/' });
  assert.throws(() => parseTask(Buffer.from(JSON.stringify({ ...task, deadline: 'tomorrow' }))));
  assert.throws(() => parseTask(Buffer.from(JSON.stringify({ ...task, url: 'file:///etc/passwd' }))));
  assert.throws(() => parseTask(Buffer.from(JSON.stringify({ ...task, url: 'https://user@example.com' }))));
  assert.throws(() => parseTask(Buffer.from(JSON.stringify({ ...task, kind: 'fast' }))));
  const result = { version: 1, scan_id: scanID, check: 'perf', status: 'ok', duration_ms: 1, findings: [] };
  assert.doesNotThrow(() => assertResult(result));
  assert.throws(() => assertResult({ ...result, scan_id: 'invalid' }));
  assert.throws(() => assertResult({ ...result, duration_ms: -1 }));
  assert.throws(() => assertResult({ ...result, findings: [{ id: 'perf.test', severity: 'unknown', title: 'Test' }] }));
});
