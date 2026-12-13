// Pure logic of the load test runner, tested by lib.test.mjs.

// Production CPU limits in deploy/compose.prod.yaml, in percent of one core.
export const CPU_LIMITS = {
  api: 50, 'worker-fast': 50, aggregator: 50, postgres: 100, kafka: 100, redis: 50,
  chrome: 150, 'worker-browser': 50, 'egress-proxy': 50,
};

// A growing queue shows up in the last scans first. An idle scan takes about a second, so a
// tail p95 above this means scans arrive faster than they finish.
export const TAIL_LIMIT_S = 5;

export function keptUp(step) {
  const reasons = [];
  if (step.done < 0.99 * step.planned) reasons.push(`${step.done} of ${step.planned} scans done`);
  if (step.submitErrors > 0.01) reasons.push(`${(step.submitErrors * 100).toFixed(1)}% of submissions failed`);
  if (step.tailP95 === null || step.tailP95 > TAIL_LIMIT_S) reasons.push(`last 30 s: p95 ${step.tailP95?.toFixed(1) ?? 'unknown'} s`);
  return reasons;
}

// Picks the next ramp step from the finished ones: double until a rate fails, narrow the gap to
// 10%, then hold the highest good rate for five minutes. Returns null when that hold passed.
export function nextStep(steps, quick = false) {
  const hold = quick ? 20 : 300;
  const failed = steps.filter((step) => !step.ok).map((step) => step.rate);
  const high = Math.min(...failed, Infinity);
  const passed = steps.filter((step) => step.ok && step.rate < high);
  const low = Math.max(...passed.map((step) => step.rate), 0);
  if (high === Infinity) return { rate: low ? low * 2 : 60, seconds: quick ? 15 : 60 };
  if (low === 0) return high > 2 ? { rate: Math.floor(high / 2), seconds: quick ? 15 : 60 } : null;
  if (!quick && high / low > 1.1 && high - low > 1) return { rate: Math.round((low + high) / 2), seconds: 120 };
  if (passed.some((step) => step.rate === low && step.seconds >= hold)) return null;
  return { rate: low, seconds: hold };
}

export const sustained = (steps) => {
  const high = Math.min(...steps.filter((step) => !step.ok).map((step) => step.rate), Infinity);
  return Math.max(...steps.filter((step) => step.ok && step.rate < high).map((step) => step.rate), 0);
};

// `docker stats --format '{{.Name}} {{.CPUPerc}}'` lines to { service: percent }.
export function parseStats(text, project) {
  const usage = {};
  for (const line of text.split('\n')) {
    const match = line.trim().match(/^(\S+)-\d+ ([\d.]+)%$/);
    if (match?.[1].startsWith(`${project}-`)) usage[match[1].slice(project.length + 1)] = Number(match[2]);
  }
  return usage;
}

// `kafka-consumer-groups.sh --describe --all-groups` to { topic: total lag }.
export function parseLag(text) {
  const lag = {};
  for (const line of text.split('\n')) {
    const [, topic, partition, , , value] = line.trim().split(/\s+/);
    if (/^\d+$/.test(partition ?? '') && /^\d+$/.test(value ?? '')) lag[topic] = (lag[topic] ?? 0) + Number(value);
  }
  return lag;
}

export function maxOf(samples) {
  const result = {};
  for (const sample of samples) {
    for (const [key, value] of Object.entries(sample)) result[key] = Math.max(result[key] ?? 0, value);
  }
  return result;
}

export function averageOf(samples) {
  const sums = {};
  for (const sample of samples) {
    for (const [key, value] of Object.entries(sample)) (sums[key] ??= []).push(value);
  }
  return Object.fromEntries(Object.entries(sums).map(([key, values]) =>
    [key, values.reduce((total, value) => total + value, 0) / values.length]));
}

export function replaceResults(doc, results) {
  const start = '<!-- results:start -->';
  const end = '<!-- results:end -->';
  if (!doc.includes(start) || !doc.includes(end)) throw new Error('docs/LOADTEST.md has no results markers');
  return doc.slice(0, doc.indexOf(start) + start.length) + `\n\n${results.trim()}\n\n` + doc.slice(doc.indexOf(end));
}
