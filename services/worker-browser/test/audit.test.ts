import assert from 'node:assert/strict';
import { test } from 'node:test';
import { lighthouseFlags } from '../src/audit.ts';

test('runs the five scoring audits and final screenshot', () => {
  assert.equal('onlyCategories' in lighthouseFlags, false);
  assert.deepEqual(lighthouseFlags.onlyAudits, [
    'largest-contentful-paint', 'cumulative-layout-shift', 'total-blocking-time',
    'first-contentful-paint', 'speed-index', 'final-screenshot',
  ]);
});
