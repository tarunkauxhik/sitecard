import assert from 'node:assert/strict';
import test from 'node:test';
import { averageOf, keptUp, maxOf, nextStep, parseLag, parseStats, replaceResults, sustained } from './lib.mjs';

test('a step keeps up only with done scans, few errors and a short tail', () => {
  const good = { planned: 100, done: 100, submitErrors: 0, tailP95: 1.2 };
  assert.deepEqual(keptUp(good), []);
  assert.equal(keptUp({ ...good, done: 98 }).length, 1);
  assert.equal(keptUp({ ...good, submitErrors: 0.02 }).length, 1);
  assert.equal(keptUp({ ...good, tailP95: 6 }).length, 1);
  // No completed scan at all gives no percentile.
  assert.equal(keptUp({ ...good, tailP95: null }).length, 1);
});

test('the ramp finds a limit and confirms it with a five minute hold', () => {
  for (const limit of [7, 115, 1000, 5000]) {
    const steps = [];
    for (let step = nextStep(steps); step; step = nextStep(steps)) {
      assert.ok(steps.length < 40, `no end for limit ${limit}`);
      steps.push({ ...step, ok: step.rate <= limit });
    }
    const found = sustained(steps);
    assert.ok(found <= limit && found >= limit * 0.85 - 1, `${found} for limit ${limit}`);
    assert.ok(steps.some((step) => step.rate === found && step.seconds === 300 && step.ok));
  }
});

test('a failed hold lowers the limit', () => {
  const steps = [];
  for (let step = nextStep(steps); step; step = nextStep(steps)) {
    assert.ok(steps.length < 40);
    steps.push({ ...step, ok: step.rate <= (step.seconds === 300 ? 900 : 1000) });
  }
  assert.ok(sustained(steps) <= 900);
});

test('parses docker stats and consumer lag', () => {
  assert.deepEqual(parseStats('lt-worker-fast-1 12.50%\nlt-api-1 3%\nother-api-1 99%\n', 'lt'), { 'worker-fast': 12.5, api: 3 });
  assert.deepEqual(parseLag(`
GROUP        TOPIC            PARTITION  CURRENT-OFFSET  LOG-END-OFFSET  LAG  CONSUMER-ID  HOST  CLIENT-ID
worker-fast  scan.tasks.fast  0          10              15              5    kgo          /1    kgo
worker-fast  scan.tasks.fast  1          -               3               -    kgo          /1    kgo
worker-fast  scan.tasks.fast  2          10              12              2    kgo          /1    kgo
aggregator   scan.results     0          1               1               0    kgo          /1    kgo`),
  { 'scan.tasks.fast': 7, 'scan.results': 0 });
  assert.deepEqual(maxOf([{ a: 1 }, { a: 3, b: 2 }]), { a: 3, b: 2 });
  assert.deepEqual(averageOf([{ a: 1 }, { a: 3 }]), { a: 2 });
});

test('replaces only the generated part of the report', () => {
  const doc = 'before\n<!-- results:start -->\nold\n<!-- results:end -->\nafter\n';
  assert.equal(replaceResults(doc, 'new'), 'before\n<!-- results:start -->\n\nnew\n\n<!-- results:end -->\nafter\n');
  assert.throws(() => replaceResults('no markers', 'new'));
});
