import assert from 'node:assert/strict';
import { test } from 'node:test';
import { processRecord } from '../src/consumer.ts';

const event = Buffer.from(JSON.stringify({
  version: 1, scan_id: '0542dee4-6893-46e3-858f-ce12a8375d66',
  status: 'done', completed_at: '2026-12-09T00:00:00Z',
}));

function delivery(chain: string[], failDLQ = false) {
  return {
    async deadLetter(error: string) {
      chain.push(error);
      if (failDLQ) throw new Error('DLQ not acknowledged');
    },
    async commit() { chain.push('commit'); },
  };
}

test('only commits after work and retries with the browser worker delays', async () => {
  const chain: string[] = [];
  let attempts = 0;
  await processRecord(event, delivery(chain), async (message) => {
    assert.equal(message.scan_id, JSON.parse(event.toString()).scan_id);
    chain.push('work');
    if (++attempts < 4) throw new Error('transient error');
  }, async (delay) => { chain.push(String(delay)); });
  assert.deepEqual(chain, ['work', '100', 'work', '400', 'work', '1600', 'work', 'commit']);
});

test('poison records bypass retries and DLQ acknowledgement precedes commit', async () => {
  const chain: string[] = [];
  const work = async () => { assert.fail('worked on poison record'); };
  for (const invalid of [null, Buffer.from('oops'), Buffer.from('{"version":1}')]) {
    await processRecord(invalid, delivery(chain), work);
  }
  assert.deepEqual(chain, Array.from({ length: 3 }, () => ['Invalid scan completion', 'commit']).flat());
});

test('exhausted retries DLQ; a failed DLQ leaves the offset uncommitted', async () => {
  const chain: string[] = [];
  const work = async () => { throw new Error('transient'); };
  await processRecord(event, delivery(chain), work, async () => {});
  assert.deepEqual(chain, ['AI reporter failed after retries', 'commit']);
  await assert.rejects(processRecord(event, delivery(chain, true), work, async () => {}), /DLQ not acknowledged/);
  assert.deepEqual(chain, ['AI reporter failed after retries', 'commit', 'AI reporter failed after retries']);
});

test('a failed commit propagates without rerunning work or routing it to the DLQ', async () => {
  const chain: string[] = [];
  await assert.rejects(processRecord(event, {
    ...delivery(chain),
    async commit() { throw new Error('Commit failed'); },
  }, async () => { chain.push('work'); }), /Commit failed/);
  assert.deepEqual(chain, ['work']);
});
