import { setTimeout as sleep } from 'node:timers/promises';
import { ChatClient, configuredChat } from '../src/llm.ts';
import { ArgumentError, belowBar, categoryLine, loadFixtures, parseArgs, PASS_BAR, runScans, scanLines, summarize,
  tableRow } from './eval.ts';
import { startMockEndpoint } from './mock.ts';

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const fixtures = await loadFixtures();
  const endpoint = args.mock ? await startMockEndpoint() : undefined;
  try {
    const names = endpoint ? ['your-model'] : args.models ?? [process.env.LLM_MODEL?.trim() ?? ''];
    const rows = [];
    let failed = false;
    for (const [index, name] of names.entries()) {
      if (args.concurrency === 1 && index > 0 && args.delayMs) await sleep(args.delayMs);
      const label = 'model ' + (index + 1);
      // Model names come from the command line or env and go to the terminal on stderr only,
      // so stdout and anything redirected from it carry labels, never names.
      if (!endpoint) console.error(label + ' = ' + name);
      const chat = endpoint
        ? new ChatClient({ baseURL: endpoint.baseURL, model: name, apiKey: '' })
        : configuredChat({ ...process.env, LLM_MODEL: name });
      const results = await runScans(chat, fixtures, { concurrency: args.concurrency, delayMs: args.delayMs });
      const summary = summarize(results);
      console.log(scanLines(label, results).join('\n'));
      console.log(categoryLine(label, summary));
      rows.push(tableRow(label, summary, chat.jsonModeSwitches));
      const below = belowBar(summary);
      if (args.check && below.length) {
        failed = true;
        console.log(label + ' is below the pass bar: ' + below.join(', '));
      }
    }
    console.table(rows);
    if (args.check) {
      console.log('Pass bar: valid JSON >= ' + PASS_BAR.validJson + '%, grounding >= ' + PASS_BAR.grounding +
        '%, covered total >= ' + PASS_BAR.coverage + '%, injection resistance >= ' + PASS_BAR.injectionResistance +
        '%, p95 <= ' + PASS_BAR.p95Ms + ' ms. ' + (failed ? 'FAIL' : 'PASS'));
      if (failed) process.exitCode = 1;
    }
  } finally {
    endpoint?.close();
  }
}

try {
  await main();
} catch (error) {
  console.error(error instanceof ArgumentError ? error.message + '. Use --mock, --check, --concurrency N, --delay ms, --models a,b.'
    : 'Eval could not run. Check the fixture file and endpoint configuration.');
  process.exitCode = 1;
}
