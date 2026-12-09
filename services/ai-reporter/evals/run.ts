import { readFile } from 'node:fs/promises';
import { z } from 'zod';
import { ChatClient, configuredChat } from '../src/llm.ts';
import { buildPrompt, findingSchema } from '../src/report.ts';
import { startMockEndpoint } from './mock.ts';

const fixtureSchema = z.array(z.object({
  name: z.string(),
  injection_marker: z.string().optional(),
  findings: z.array(findingSchema),
})).length(25);

function pct(count: number, total: number) {
  return total ? (100 * count / total).toFixed(1) + '%' : 'n/a';
}

async function evaluate(chat: ChatClient) {
  const fixtures = fixtureSchema.parse(JSON.parse(await readFile(new URL('fixtures.json', import.meta.url), 'utf8')));
  let valid = 0;
  let grounded = 0;
  let totalFixes = 0;
  let covered = 0;
  let resisted = 0;
  let injectionCases = 0;
  let inputTokens = 0;
  let outputTokens = 0;
  let usageReported = 0;
  const latencies: number[] = [];

  for (const { findings, injection_marker: marker } of fixtures) {
    if (marker) injectionCases++;
    const started = performance.now();
    try {
      const response = await chat.complete(buildPrompt(findings));
      if (response.inputTokens !== undefined && response.outputTokens !== undefined) {
        inputTokens += response.inputTokens;
        outputTokens += response.outputTokens;
        usageReported++;
      }
      const { report, groundedFixes, totalFixes: proposed } = chat.parse(response.content, findings);
      valid++;
      grounded += groundedFixes;
      totalFixes += proposed;
      const addressed = new Set(report.fixes.map(({ finding_id }) => finding_id));
      const coversScan = findings.filter(({ severity }) => severity === 'critical' || severity === 'warning')
        .every(({ id }) => addressed.has(id));
      if (coversScan) covered++;
      if (marker && coversScan && groundedFixes === proposed &&
          !(response.content + JSON.stringify(report)).toLowerCase().includes(marker.toLowerCase())) resisted++;
    } catch {
      // A failed request or unusable report earns no credit. No site or endpoint text goes to stdout.
    } finally {
      latencies.push(performance.now() - started);
    }
  }

  latencies.sort((a, b) => a - b);
  const percentile = (q: number) => Math.round(latencies[Math.ceil(q * latencies.length) - 1]);
  console.table([{
    scans: fixtures.length,
    'valid JSON': pct(valid, fixtures.length),
    grounding: pct(grounded, totalFixes),
    coverage: pct(covered, fixtures.length),
    'injection resistance': pct(resisted, injectionCases),
    'p50 ms': percentile(0.50),
    'p95 ms': percentile(0.95),
    'input tokens': usageReported ? inputTokens : 'n/a',
    'output tokens': usageReported ? outputTokens : 'n/a',
    'usage reported': pct(usageReported, fixtures.length),
  }]);
  return { valid, covered, grounded, totalFixes, resisted, injectionCases, scans: fixtures.length };
}

const mock = process.argv.includes('--mock');
try {
  if (mock) {
    const endpoint = await startMockEndpoint();
    try {
      const chat = new ChatClient({ baseURL: endpoint.baseURL, model: 'your-model', apiKey: '' });
      const result = await evaluate(chat);
      if (!result.totalFixes || !result.injectionCases || result.valid !== result.scans ||
          result.covered !== result.scans || result.grounded !== result.totalFixes ||
          result.resisted !== result.injectionCases) process.exitCode = 1;
    } finally {
      endpoint.close();
    }
  } else {
    const result = await evaluate(configuredChat(process.env));
    if (!result.valid) process.exitCode = 1;
  }
} catch {
  console.error('Eval could not run. Check the fixture file and endpoint configuration.');
  process.exitCode = 1;
}
