import { setTimeout as sleep } from 'node:timers/promises';
import { assertResult, parseTask } from './contracts.ts';
import type { Result } from './contracts.ts';
import { siteFailure } from './findings.ts';
import type { ScanOutcome } from './findings.ts';

export interface Delivery {
  publish(result: Result): Promise<void>;
  deadLetter(error: string): Promise<void>;
  commit(): Promise<void>;
}

type Scan = (url: string, deadline: number) => Promise<ScanOutcome>;

export async function processRecord(value: Buffer | null, delivery: Delivery, scan: Scan,
  wait: (ms: number) => Promise<void> = sleep): Promise<void> {
  let task;
  try {
    task = parseTask(value);
  } catch {
    await delivery.deadLetter('Invalid browser task');
    await delivery.commit();
    return;
  }

  const started = performance.now();
  const deadline = Math.min(Date.parse(task.deadline), Date.now() + 25_000);
  let results: Result[] | undefined;
  let published = 0;
  const retryDelays = [100, 400, 1600];

  for (let attempt = 0; ; attempt++) {
    try {
      if (!results) {
        const outcome = deadline <= Date.now() ? siteFailure('timeout') : await scan(task.url, deadline);
        results = (['perf', 'screenshot'] as const).map((check) => ({
          ...outcome[check], version: 1, scan_id: task.scan_id, check, duration_ms: Math.round(performance.now() - started),
        }));
      }
      results.forEach(assertResult);
      while (published < results.length) {
        await delivery.publish(results[published]);
        published++;
      }
      break;
    } catch {
      const delay = retryDelays[attempt];
      if (delay === undefined) {
        await delivery.deadLetter('Browser worker failed after retries');
        break;
      }
      await wait(delay);
    }
  }
  await delivery.commit();
}
