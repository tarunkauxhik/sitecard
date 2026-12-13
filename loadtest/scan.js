// k6 scenarios for the local load test stack. run.mjs picks one with SCENARIO and reads the JSON
// summary from stdout. The target is fixed to the local container: never point this elsewhere.
import http from 'k6/http';
import { sleep } from 'k6';
import exec from 'k6/execution';
import { Rate, Trend } from 'k6/metrics';

const API = 'http://api:8090/v1/scans';
const TARGET = 'http://target.loadtest.test';
const SCENARIO = __ENV.SCENARIO || 'steady';
const PREFIX = __ENV.PREFIX || SCENARIO; // first path segments, so Postgres can group scans by run
const RATE = Number(__ENV.RATE || 30); // scans per minute
const SECONDS = Number(__ENV.SECONDS || 300);
const CACHED_RPS = Number(__ENV.CACHED_RPS || 500);

const submit = new Trend('submit_ms', true);
const submitOK = new Rate('submit_ok');
const completion = new Trend('completion_ms', true);
const done = new Rate('scan_done');

// Open model: new scans keep arriving when the system slows down, like real visitors.
const arrivals = {
  executor: 'constant-arrival-rate',
  rate: RATE,
  timeUnit: '1m',
  duration: `${SECONDS}s`,
  preAllocatedVUs: Math.ceil(RATE / 6) + 10, // enough for 10 s per scan; k6 drops arrivals while it adds more
  maxVUs: Math.min(Math.ceil((RATE / 60) * 40) + 20, 2500),
  gracefulStop: '70s',
  exec: 'scan',
};

const scenarios = {
  steady: { steady: arrivals },
  // run.mjs repeats this scenario at rising rates to find the breaking point.
  ramp: { ramp: arrivals },
  browser: { browser: { executor: 'shared-iterations', vus: 1, iterations: 5, maxDuration: '6m', exec: 'scan' } },
  burst: {
    coalesced: { executor: 'shared-iterations', vus: 200, iterations: 200, maxDuration: '30s', exec: 'sameURL' },
    // The first scan is done and cached by now.
    cached: {
      executor: 'constant-arrival-rate', rate: CACHED_RPS, timeUnit: '1s', duration: '30s', startTime: '20s',
      preAllocatedVUs: 200, maxVUs: 1000, exec: 'sameURL',
    },
  },
};

const thresholds = {};
if (SCENARIO === 'burst') {
  // The two halves of the burst get their own numbers.
  for (const name of ['coalesced', 'cached']) {
    thresholds[`submit_ms{scenario:${name}}`] = ['p(95)<500'];
    thresholds[`submit_ok{scenario:${name}}`] = ['rate>0.99'];
    thresholds[`iterations{scenario:${name}}`] = ['count>0'];
  }
} else {
  thresholds.submit_ms = ['p(95)<500'];
  thresholds.submit_ok = ['rate>0.99'];
  thresholds.completion_ms = ['p(95)<60000'];
  // A deadline closes every scan after 30 s (50 s with browser checks) as partial or failed, so
  // "within 60 s" alone always passes. Only status done counts.
  thresholds.scan_done = ['rate>0.99'];
}

export const options = {
  scenarios: scenarios[SCENARIO],
  thresholds,
  summaryTrendStats: ['med', 'p(95)', 'max'],
};

function post(path) {
  const response = http.post(API, JSON.stringify({ url: `${TARGET}/${path}` }), {
    headers: { 'Content-Type': 'application/json' }, timeout: '10s',
  });
  submit.add(response.timings.duration);
  const ok = response.status === 200 || response.status === 202;
  submitOK.add(ok);
  return ok ? response.json() : null;
}

export function scan() {
  const submitted = post(`${PREFIX}/${exec.scenario.iterationInTest}`);
  if (!submitted) {
    done.add(false);
    return;
  }
  const giveUp = Date.now() + 60000;
  while (Date.now() < giveUp) {
    sleep(1);
    const response = http.get(`${API}/${submitted.scan_id}`, { timeout: '10s', tags: { name: 'poll' } });
    const result = response.status === 200 ? response.json() : {};
    if (['done', 'partial', 'failed'].includes(result.status)) {
      // Server timestamps, so the polling interval does not round the result.
      completion.add(Date.parse(result.completed_at) - Date.parse(result.requested_at));
      done.add(result.status === 'done');
      return;
    }
  }
  completion.add(60000);
  done.add(false);
}

export function sameURL() {
  post(PREFIX);
}

export function handleSummary(data) {
  return { stdout: JSON.stringify(data) };
}
