import { setTimeout as sleep } from 'node:timers/promises';
import { z } from 'zod';
import { markSuccess } from './telemetry.ts';

// Keep the fields and terminal statuses aligned with contracts/completed.schema.json.
const completedSchema = z.object({
  version: z.literal(1),
  scan_id: z.guid(),
  status: z.enum(['done', 'partial', 'failed']),
  completed_at: z.iso.datetime({ offset: true }),
});
export type Completion = z.infer<typeof completedSchema>;

export interface Delivery {
  deadLetter(error: string): Promise<void>;
  commit(): Promise<void>;
}

export async function processRecord(value: Buffer | null, delivery: Delivery,
  work: (event: Completion) => Promise<void>, wait: (ms: number) => Promise<void> = sleep): Promise<void> {
  let completion: Completion;
  try {
    completion = completedSchema.parse(JSON.parse(value?.toString() ?? ''));
  } catch {
    await delivery.deadLetter('Invalid scan completion');
    await delivery.commit();
    return;
  }
  const retryDelays = [100, 400, 1600];
  let succeeded = false;
  for (let attempt = 0; ; attempt++) {
    try {
      await work(completion);
      succeeded = true;
      break;
    } catch {
      const delay = retryDelays[attempt];
      if (delay === undefined) {
        await delivery.deadLetter('AI reporter failed after retries');
        break;
      }
      await wait(delay);
    }
  }
  await delivery.commit();
  if (succeeded) markSuccess();
}
