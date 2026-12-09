const assert = require('node:assert/strict');
const test = require('node:test');
const { validator } = require('@exodus/schemasafe');

const scanId = '123e4567-e89b-42d3-a456-426614174000';
const url = 'https://example.com';

function checkExamples(name, valid, invalid) {
  const schema = require(`./${name}.schema.json`);
  const validate = validator(schema, { includeErrors: true });

  for (const [label, example] of Object.entries(valid)) {
    assert.equal(validate(example), true, `${label}: ${JSON.stringify(validate.errors)}`);
  }

  for (const [label, example] of Object.entries(invalid)) {
    assert.equal(validate(example), false, label);
  }
}

test('scan request examples', () => {
  const prefix = `${url}/`;
  const maxLengthUrl = prefix + 'a'.repeat(2048 - prefix.length);

  checkExamples('scan-request', {
    'submitted URL': { url: `${url}/?preview=true#summary` },
    '2048 characters': { url: maxLengthUrl },
  }, {
    'missing URL': {},
    'non-string URL': { url: 1 },
    '2049 characters': { url: `${maxLengthUrl}a` },
  });
});

test('task examples', () => {
  const task = {
    version: 1,
    scan_id: scanId,
    kind: 'fast',
    url,
    deadline: '2026-12-06T09:00:30Z',
    attempt: 1,
  };

  checkExamples('task', {
    'fast task without a trace ID': task,
    'browser task replay with a trace ID': {
      ...task,
      kind: 'browser',
      attempt: 2,
      trace_id: '0af7651916cd43dd8448eb211c80319c',
    },
  }, {
    'unsupported version': { ...task, version: 2 },
    'invalid scan ID': { ...task, scan_id: 'scan-1' },
    'unknown worker kind': { ...task, kind: 'unknown' },
    'deadline without a timezone': { ...task, deadline: '2026-12-06T09:00:30' },
    'zero attempts': { ...task, attempt: 0 },
    'fractional attempt': { ...task, attempt: 1.5 },
  });
});

test('result examples', () => {
  const result = {
    version: 1,
    scan_id: scanId,
    check: 'headers',
    status: 'ok',
    duration_ms: 18,
  };

  const finding = {
    id: 'headers.hsts_missing',
    severity: 'warning',
    title: 'Strict-Transport-Security header is missing',
  };

  checkExamples('result', {
    'successful check with findings': {
      ...result,
      findings: [finding, {
        ...finding,
        id: 'headers.csp_present',
        severity: 'pass',
        title: 'Content-Security-Policy header is present',
        evidence: { header: 'content-security-policy' },
      }],
    },
    'timeout with no findings': {
      ...result,
      status: 'timeout',
      duration_ms: 0,
      error: 'deadline exceeded',
      findings: [],
    },
    'bot protection blocked the check': {
      ...result,
      status: 'blocked',
      blocked_by_bot_protection: true,
      findings: [{ id: 'bot_protection.blocked', severity: 'warning',
        title: 'Bot protection blocked the scan (Cloudflare)', evidence: 'Cloudflare' }],
    },
    'explicit false remains valid': { ...result, blocked_by_bot_protection: false, findings: [] },
  }, {
    'non-boolean bot protection flag': { ...result, blocked_by_bot_protection: 'true', findings: [] },
    'missing findings': result,
    'unknown check': { ...result, check: 'ssl', findings: [] },
    'unknown status': { ...result, status: 'unknown', findings: [] },
    'negative duration': { ...result, duration_ms: -1, findings: [] },
    'unknown severity': { ...result, findings: [{ ...finding, severity: 'low' }] },
    'missing finding title': { ...result, findings: [{ id: finding.id, severity: 'warning' }] },
  });
});

test('completion examples', () => {
  const completed = {
    version: 1,
    scan_id: scanId,
    status: 'done',
    completed_at: '2026-12-07T09:00:30.125Z',
  };

  checkExamples('completed', {
    'all checks succeeded': completed,
    'some checks succeeded': { ...completed, status: 'partial' },
    'no checks succeeded': { ...completed, status: 'failed' },
  }, {
    'unsupported version': { ...completed, version: 2 },
    'invalid scan ID': { ...completed, scan_id: 'scan-1' },
    'nonterminal status': { ...completed, status: 'running' },
    'timestamp without a timezone': { ...completed, completed_at: '2026-12-07T09:00:30' },
    'missing completion time': { version: 1, scan_id: scanId, status: 'done' },
  });
});
