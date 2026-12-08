import { Worker } from 'node:worker_threads';
import { siteFailure } from './findings.ts';
import type { ScanOutcome } from './findings.ts';

export function scan(url: string, deadline: number): Promise<ScanOutcome> {
  return new Promise((resolve, reject) => {
    if (deadline <= Date.now()) { resolve(siteFailure('timeout')); return; }
    // Keep the deadline timer outside Lighthouse's CPU-heavy audit phase.
    const worker = new Worker(new URL('./audit.ts', import.meta.url), { workerData: url });
    const timer = setTimeout(() => {
      void worker.terminate().then(() => resolve(siteFailure('timeout')), reject);
    }, Math.max(0, deadline - Date.now()));
    worker.once('message', (outcome: ScanOutcome) => {
      clearTimeout(timer);
      resolve(Date.now() >= deadline ? siteFailure('timeout') : outcome);
    });
    worker.once('error', (error) => { clearTimeout(timer); reject(error); });
    worker.once('exit', () => {
      if (Date.now() < deadline) {
        clearTimeout(timer);
        reject(new Error('Browser audit exited without a result'));
      }
    });
  });
}
