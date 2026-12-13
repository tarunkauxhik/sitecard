// `task loadtest`: starts the isolated local stack, runs every k6 scenario, finds the highest
// rate the pipeline sustains and writes the numbers to docs/LOADTEST.md. With --smoke it runs
// short steps and only prints the report.
import { spawn } from 'node:child_process';
import { mkdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { averageOf, CPU_LIMITS, keptUp, maxOf, nextStep, parseLag, parseStats, replaceResults, sustained } from './lib.mjs';

// The canonical path: VS Code terminals can start in "c:\\", and Docker's build then refuses to read
// Dockerfiles because the drive letter's case differs.
const ROOT = realpathSync.native(path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..'));
const PROJECT = 'sitecard-loadtest';
const SMOKE = process.argv.includes('--smoke');
const REPORT = path.join(ROOT, 'docs', 'LOADTEST.md');
const COMPOSE = ['compose', '-p', PROJECT, '--project-directory', ROOT, '-f', 'compose.yaml', '-f', 'loadtest/compose.yaml'];

function run(command, args, { input, env, okCodes = [0], quiet = true } = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, { cwd: ROOT, env: { ...process.env, ...env }, stdio: ['pipe', 'pipe', quiet ? 'pipe' : 'inherit'] });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (chunk) => { stdout += chunk; });
    child.stderr?.on('data', (chunk) => { stderr += chunk; });
    child.on('error', reject);
    child.on('close', (code) => {
      if (okCodes.includes(code)) resolve({ stdout, code });
      else reject(new Error(`${command} ${args.slice(0, 12).join(' ')} exited with ${code}\n${stderr.slice(-3000)}`));
    });
    child.stdin.end(input);
  });
}
const compose = (args, options) => run('docker', [...COMPOSE, ...args], options);
const log = (message) => console.log(`${new Date().toISOString().slice(11, 19)} ${message}`);
const sum = (values) => values.reduce((total, value) => total + value, 0);

async function sql(query) {
  const { stdout } = await compose(['exec', '-T', 'postgres', 'psql', '-X', '-At', '-v', 'ON_ERROR_STOP=1', '-U', 'sitecard', '-d', 'sitecard'], { input: query });
  return stdout.trim();
}

async function lag() {
  const { stdout } = await compose(['exec', '-T', 'kafka-tools', '/opt/kafka/bin/kafka-consumer-groups.sh',
    '--bootstrap-server', 'kafka:9092', '--describe', '--all-groups']);
  return parseLag(stdout);
}

async function cpu() {
  const { stdout } = await run('docker', ['stats', '--no-stream', '--format', '{{.Name}} {{.CPUPerc}}']);
  return parseStats(stdout, PROJECT);
}

// Waits until nothing is queued anywhere, so one step's backlog cannot slow the next one.
async function drain() {
  for (const deadline = Date.now() + 180_000; Date.now() < deadline; await delay(1000)) {
    const open = Number(await sql(`SELECT (SELECT count(*) FROM scans WHERE completed_at IS NULL)
      + (SELECT count(*) FROM outbox WHERE published_at IS NULL)`));
    if (open === 0 && sum(Object.values(await lag())) === 0) return;
  }
  throw new Error('the pipeline did not drain within 3 minutes');
}

let runs = 0;

// Runs one k6 scenario. Scan counts and latency come from Postgres timestamps, and submit latency
// and errors from k6.
async function measure(scenario, { rate, seconds, slow = false } = {}) {
  const prefix = `${slow ? 'slow/' : ''}${scenario}-${++runs}${rate ? `-${rate}` : ''}`;
  const samples = [];
  let finished = false;
  const sampler = (async () => {
    while (!finished) {
      const [usage, queues] = await Promise.all([cpu(), lag()]);
      samples.push({ at: Date.now() / 1000, usage, queues });
    }
  })();
  let k6;
  try {
    k6 = await compose(['--profile', 'loadtest-k6', 'run', '--rm', '-T', '--no-deps', 'k6', 'run', '--quiet',
      '-e', `SCENARIO=${scenario}`, '-e', `PREFIX=${prefix}`, ...(rate ? ['-e', `RATE=${rate}`, '-e', `SECONDS=${seconds}`] : []),
      // 99: a threshold failed. The caller decides what that means.
      '/scan.js'], { okCodes: [0, 99] });
  } finally {
    finished = true;
    await sampler;
  }
  await drain();
  const { metrics } = JSON.parse(k6.stdout);
  const like = `'http://target.loadtest.test/${prefix}%'`;
  const row = JSON.parse(await sql(`
    WITH s AS (
      SELECT scans.*, extract(epoch FROM completed_at - requested_at) AS took,
        requested_at > max(requested_at) OVER () - interval '30 seconds' AS tail,
        extract(epoch FROM o.published_at - o.created_at) AS relay,
        extract(epoch FROM f.first_at - o.published_at) AS worker,
        extract(epoch FROM completed_at - f.first_at) AS finish, f.check_ms
      FROM scans
      LEFT JOIN LATERAL (SELECT min(published_at) AS published_at, min(created_at) AS created_at FROM outbox
        WHERE key = scans.id::text AND topic = 'scan.tasks.fast') o ON true
      LEFT JOIN LATERAL (SELECT min(received_at) AS first_at, max(duration_ms) FILTER (WHERE "check" IN ('headers', 'tech', 'dns_tls')) AS check_ms
        FROM findings WHERE scan_id = scans.id) f ON true
      WHERE url LIKE ${like}
    )
    SELECT json_build_object(
      'scans', count(*), 'done', count(*) FILTER (WHERE status = 'done'),
      'partial', count(*) FILTER (WHERE status = 'partial'), 'failed', count(*) FILTER (WHERE status = 'failed'),
      'p50', percentile_cont(0.5) WITHIN GROUP (ORDER BY took), 'p95', percentile_cont(0.95) WITHIN GROUP (ORDER BY took),
      'max', max(took), 'tailP95', percentile_cont(0.95) WITHIN GROUP (ORDER BY took) FILTER (WHERE tail),
      'relay', percentile_cont(0.5) WITHIN GROUP (ORDER BY relay) FILTER (WHERE tail),
      'worker', percentile_cont(0.5) WITHIN GROUP (ORDER BY worker) FILTER (WHERE tail),
      'finish', percentile_cont(0.5) WITHIN GROUP (ORDER BY finish) FILTER (WHERE tail),
      'checkMs', avg(check_ms),
      'first', extract(epoch FROM min(requested_at)), 'last', extract(epoch FROM max(requested_at)))
    FROM s`));
  // CPU counts only while scans arrive. Skip the first seconds and the drain after the last scan.
  const busy = samples.filter((sample) => sample.at >= row.first + 3 && sample.at <= row.last + 1);
  const step = {
    ...row, scenario, rate, seconds,
    planned: rate ? Math.round((rate / 60) * seconds) : row.scans,
    submitErrors: 1 - (metrics.submit_ok?.values.rate ?? 1),
    submitP95: metrics.submit_ms?.values['p(95)'],
    dropped: metrics.dropped_iterations?.values.count ?? 0,
    cpu: averageOf(busy.map((sample) => sample.usage)),
    lag: maxOf(samples.map((sample) => sample.queues)),
    thresholdsOK: k6.code === 0,
    metrics,
  };
  step.reasons = rate ? keptUp(step) : [];
  step.ok = step.reasons.length === 0;
  return step;
}

async function ramp(slow) {
  const steps = [];
  for (let next = nextStep(steps, SMOKE); next && !(SMOKE && steps.length === 3); next = nextStep(steps, SMOKE)) {
    const step = await measure('ramp', { ...next, slow });
    steps.push(step);
    log(`${slow ? 'slow' : 'instant'} target, ${step.rate}/min for ${step.seconds} s: ${step.ok ? 'kept up' : step.reasons.join(', ')}`);
  }
  return steps;
}

const s = (value) => (value === null || value === undefined ? 'n/a' : `${value.toFixed(value < 10 ? 2 : 1)} s`);
const ms = (value) => (value === undefined ? 'n/a' : `${Math.round(value)} ms`);
const table = (head, rows) => [head, head.map(() => '---'), ...rows].map((cells) => `| ${cells.join(' | ')} |`).join('\n');
const status = (ok) => (ok ? 'pass' : '**fail**');

// The lowest failing rate is where it breaks; the highest passing hold is what it sustains.
const broke = (steps) => steps.filter((step) => !step.ok).sort((a, b) => a.rate - b.rate)[0];
const best = (steps) => steps.filter((step) => step.ok && step.rate === sustained(steps)).sort((a, b) => b.seconds - a.seconds)[0];

function report({ machine, steady, burst, instant, slow, browser }) {
  const sides = [['Instant target', instant], ['500 ms target', slow]];
  const side = (label, pick) => [label, ...sides.map(([, steps]) => pick(steps))];
  const of = (pick, choose) => (steps) => (choose(steps) ? pick(choose(steps)) : 'n/a');
  const services = ['worker-fast', 'aggregator', 'api', 'postgres', 'kafka', 'redis'];
  const burstValue = (metric, scenario, value) => burst.metrics[`${metric}{scenario:${scenario}}`]?.values[value];
  const cachedCount = burstValue('iterations', 'cached', 'count') ?? 0;
  return `
Run on ${machine.date} at commit \`${machine.commit}\`.

### Sustained rate

${table(['', 'Instant target', '500 ms target'], [
    side('**Max sustained scans/min**', of((step) => `**${step.rate}**`, best)),
    side('Held for', of((step) => `${step.seconds} s`, best)),
    side('Scans done', of((step) => `${step.done} of ${step.planned}`, best)),
    side('Completion p50', of((step) => s(step.p50), best)),
    side('Completion p95', of((step) => s(step.p95), best)),
    side('Submit p95', of((step) => ms(step.submitP95), best)),
    side('Lowest failing rate', of((step) => `${step.rate}/min`, broke)),
    side('What failed there', of((step) => step.reasons.join('; '), broke)),
  ])}

### Where it breaks

Measured at the lowest failing rate. CPU is the average while scans arrived, as a share of the
container's production limit. Delays are medians over the last 30 s of scans.

${table(['', 'Instant target', '500 ms target'], [
    side('Peak lag on `scan.tasks.fast`', of((step) => step.lag['scan.tasks.fast'] ?? 0, broke)),
    side('Peak lag on `scan.results`', of((step) => step.lag['scan.results'] ?? 0, broke)),
    side('Submit to Kafka (outbox relay)', of((step) => s(step.relay), broke)),
    side('Kafka to first stored result', of((step) => s(step.worker), broke)),
    side('First result to completed', of((step) => s(step.finish), broke)),
    side('Average time per fast check', of((step) => ms(step.checkMs ?? undefined), broke)),
    ...services.map((name) => side(`CPU ${name}`, of((step) => (step.cpu[name] === undefined ? 'n/a'
      : `${Math.round((step.cpu[name] / CPU_LIMITS[name]) * 100)}%`), broke))),
  ])}

### Steady load, 30 scans/min for ${steady.seconds} s

${table(['Done', 'Completion p50', 'p95', 'max', 'Submit p95', 'Submit errors', 'Thresholds'], [[
    `${steady.done} of ${steady.planned}`, s(steady.p50), s(steady.p95), s(steady.max), ms(steady.submitP95),
    `${(steady.submitErrors * 100).toFixed(1)}%`, status(steady.thresholdsOK)]])}

### Burst on one URL (500 ms target)

${table(['Part', 'Requests', 'New scans', 'Submit p50', 'Submit p95', 'Errors'], [
    ['Coalesced: 200 clients at once', burstValue('iterations', 'coalesced', 'count'), burst.scans,
      ms(burstValue('submit_ms', 'coalesced', 'med')), ms(burstValue('submit_ms', 'coalesced', 'p(95)')),
      `${((1 - burstValue('submit_ok', 'coalesced', 'rate')) * 100).toFixed(1)}%`],
    ['Cached: 500 requests/s planned for 30 s', `${cachedCount} (${Math.round(cachedCount / 30)}/s)`, 0,
      ms(burstValue('submit_ms', 'cached', 'med')), ms(burstValue('submit_ms', 'cached', 'p(95)')),
      `${((1 - burstValue('submit_ok', 'cached', 'rate')) * 100).toFixed(1)}%`],
  ])}

Thresholds: ${status(burst.ok)}.

### Browser scans, one at a time

${table(['Done', 'Completion p50', 'p95', 'max', 'Thresholds'], [[
    `${browser.done} of ${browser.scans}`, s(browser.p50), s(browser.p95), s(browser.max), status(browser.thresholdsOK)]])}

### Every ramp step

${sides.map(([name, steps]) => `${name}:\n\n${table(['Scans/min', 'Held', 'Done', 'p50', 'p95', 'Last 30 s p95', 'Submit p95', 'Not sent', 'Result'],
    steps.map((step) => [step.rate, `${step.seconds} s`, `${step.done} of ${step.planned}`, s(step.p50), s(step.p95), s(step.tailP95),
      ms(step.submitP95), step.dropped, step.ok ? 'kept up' : step.reasons.join('; ')]))}`).join('\n\n')}

### Machine

${table(['', ''], Object.entries(machine).filter(([key]) => key !== 'date' && key !== 'commit'))}
`;
}

async function describeMachine() {
  const docker = JSON.parse((await run('docker', ['info', '--format', '{{json .}}'])).stdout);
  const gib = (bytes) => `${(bytes / 2 ** 30).toFixed(1)} GiB`;
  const git = async (...args) => (await run('git', args)).stdout.trim();
  return {
    date: new Date().toLocaleDateString('sv'), // YYYY-MM-DD in local time
    commit: `${await git('rev-parse', '--short', 'HEAD')}${await git('status', '--porcelain') ? '-dirty' : ''}`,
    CPU: `${os.cpus()[0].model.trim()}, ${os.cpus().length} threads`,
    Memory: gib(os.totalmem()),
    OS: `${os.version()} ${os.release()} (${os.arch()})`,
    Docker: `${docker.ServerVersion}, ${docker.NCPU} CPUs and ${gib(docker.MemTotal)} available, ${docker.OSType}/${docker.Architecture}`,
    'App containers': 'production limits: 0.5 CPU and 128 MB each, one instance per service',
    'Postgres / Kafka / Redis': '1 CPU, 512 MB / 1 CPU, 1 GB / 0.5 CPU, 256 MB',
  };
}

const down = () => compose(['--profile', 'loadtest', '--profile', 'browser', '--profile', 'loadtest-k6', 'down', '-v', '--remove-orphans']);

async function main() {
  const results = { machine: await describeMachine() };
  // A fresh database and empty topics for every run. This only touches the load test project.
  await down();
  log('building images');
  await compose(['--profile', 'loadtest', '--profile', 'browser', 'build'], { env: { LOADTEST_BROWSER: 'false' } });
  log('starting the stack');
  await compose(['--profile', 'loadtest', 'up', '-d', '--wait'], { env: { LOADTEST_BROWSER: 'false' } });
  const { stdout: kafka } = await compose(['ps', '-q', 'kafka']);
  await run('docker', ['update', '--cpus', '1', kafka.trim()]);

  await measure('steady', { rate: 60, seconds: 10 }); // warm-up, not reported
  log('steady: 30 scans/min');
  results.steady = await measure('steady', { rate: 30, seconds: SMOKE ? 20 : 300 });
  log('burst: one URL');
  // The delayed target: an instant scan can finish before a slow duplicate request is handled, and
  // that request then starts a second scan (docs/LOADTEST.md, "Known race").
  results.burst = await measure('burst', { slow: true });
  results.burst.ok = results.burst.thresholdsOK && results.burst.scans === 1;
  results.instant = await ramp(false);
  results.slow = await ramp(true);

  log('browser scans');
  await compose(['--profile', 'loadtest', '--profile', 'browser', 'up', '-d', '--wait'], { env: { LOADTEST_BROWSER: 'true' } });
  results.browser = await measure('browser');

  const text = report(results);
  mkdirSync(path.join(ROOT, 'loadtest', 'output'), { recursive: true });
  writeFileSync(path.join(ROOT, 'loadtest', 'output', 'results.json'), JSON.stringify(results, null, 2));
  if (SMOKE) console.log(text);
  else {
    writeFileSync(REPORT, replaceResults(readFileSync(REPORT, 'utf8'), text));
    log('wrote docs/LOADTEST.md');
  }
  const failed = ['steady', 'burst', 'browser'].filter((name) => !results[name].thresholdsOK || !results[name].ok);
  if (failed.length) throw new Error(`thresholds failed: ${failed.join(', ')}`);
}

process.once('SIGINT', () => { down().finally(() => process.exit(130)); });
try {
  await main();
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  await down();
}
