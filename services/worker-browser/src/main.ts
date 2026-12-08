import { KafkaJS } from '@confluentinc/kafka-javascript';
import { processRecord } from './consumer.ts';
import { scan } from './scan.ts';

const topic = 'scan.tasks.browser';
const brokers = (process.env.KAFKA_BROKERS ?? '').split(',').map((value) => value.trim()).filter(Boolean);
if (!brokers.length) throw new Error('KAFKA_BROKERS is required');

const kafka = new KafkaJS.Kafka({
  'socket.timeout.ms': 10_000,
  kafkaJS: { brokers, logLevel: KafkaJS.logLevel.NOTHING, connectionTimeout: 10_000 },
});
const consumer = kafka.consumer({
  kafkaJS: { groupId: 'worker-browser', autoCommit: false, fromBeginning: true, rebalanceTimeout: 120_000 },
});
const producer = kafka.producer({
  'message.timeout.ms': 10_000,
  kafkaJS: { acks: -1, idempotent: true },
});

let stopping = false;
const stopped = Promise.withResolvers<void>();
function stop() {
  stopping = true;
  stopped.resolve();
}
process.once('SIGINT', stop);
process.once('SIGTERM', stop);

try {
  await producer.connect();
  await consumer.connect();
  await consumer.subscribe({ topics: [topic] });
  await consumer.run({
    partitionsConsumedConcurrently: 1,
    async eachMessage({ topic, partition, message }) {
      // A commit or DLQ failure must never be skipped by committing a later offset.
      if (stopping) return;
      try {
        await processRecord(message.value, {
          async publish(result) {
            await producer.send({ topic: 'scan.results', messages: [{ key: result.scan_id, value: JSON.stringify(result) }] });
            console.log(JSON.stringify({ msg: 'published browser result', scan_id: result.scan_id,
              check: result.check, status: result.status }));
          },
          async deadLetter(error) {
            const previous = message.headers?.error;
            const errors = Array.isArray(previous) ? [...previous, error] : previous ? [previous, error] : [error];
            await producer.send({ topic: `${topic}.dlq`, messages: [{ key: message.key, value: message.value,
              headers: { ...message.headers, error: errors } }] });
          },
          async commit() {
            await consumer.commitOffsets([{ topic, partition, offset: String(BigInt(message.offset) + 1n) }]);
          },
        }, scan);
      } catch {
        console.error(JSON.stringify({ msg: 'browser delivery failed', topic, partition, offset: message.offset }));
        process.exitCode = 1;
        stop();
      }
    },
  });
  await stopped.promise;
} finally {
  try { await consumer.disconnect(); } finally { await producer.disconnect(); }
}
