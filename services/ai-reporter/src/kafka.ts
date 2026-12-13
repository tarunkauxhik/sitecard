import { KafkaJS } from '@confluentinc/kafka-javascript';
import { SpanKind, SpanStatusCode } from '@opentelemetry/api';
import { processRecord } from './consumer.ts';
import type { Completion } from './consumer.ts';
import { aiReports, contextFromHeaders, dlqMessages, tracer } from './telemetry.ts';

const topic = 'scan.completed';

export async function consume(brokers: string[], work: (completion: Completion) => Promise<void>, signal: AbortSignal) {
  const kafka = new KafkaJS.Kafka({
    'socket.timeout.ms': 10_000,
    kafkaJS: { brokers, logLevel: KafkaJS.logLevel.NOTHING, connectionTimeout: 10_000 },
  });
  const consumer = kafka.consumer({
    kafkaJS: { groupId: 'ai-reporter', autoCommit: false, fromBeginning: true, rebalanceTimeout: 120_000 },
  });
  const producer = kafka.producer({
    'message.timeout.ms': 10_000,
    kafkaJS: { acks: -1, idempotent: true },
  });

  // Export zero first: increase() misses a counter that starts at 1.
  for (const source of ['llm', 'fallback', 'cache']) aiReports.add(0, { source });
  dlqMessages.add(0, { 'messaging.destination.name': topic + '.dlq' });
  let failed = false;
  const stopped = Promise.withResolvers<void>();
  const stop = () => stopped.resolve();
  signal.addEventListener('abort', stop, { once: true });
  try {
    if (signal.aborted) return;
    await producer.connect();
    await consumer.connect();
    await consumer.subscribe({ topics: [topic] });
    await consumer.run({
      partitionsConsumedConcurrently: 1,
      async eachMessage({ partition, message }) {
        if (failed || signal.aborted) return;
        // The aggregator's outbox row carries the scan's traceparent into these headers.
        await tracer.startActiveSpan(`consume ${topic}`, { kind: SpanKind.CONSUMER, attributes: {
          'messaging.system': 'kafka', 'messaging.destination.name': topic, 'sitecard.scan_id': message.key?.toString() ?? '',
        } }, contextFromHeaders(message.headers), async (span) => {
          try {
            await processRecord(message.value, {
              async deadLetter(error) {
                const previous = message.headers?.error;
                const errors = Array.isArray(previous) ? [...previous, error] : previous ? [previous, error] : [error];
                await producer.send({ topic: topic + '.dlq', messages: [{
                  key: message.key, value: message.value, headers: { ...message.headers, error: errors },
                }] });
                dlqMessages.add(1, { 'messaging.destination.name': topic + '.dlq' });
                span.setStatus({ code: SpanStatusCode.ERROR, message: 'dead-lettered' });
              },
              async commit() {
                await consumer.commitOffsets([{ topic, partition, offset: String(BigInt(message.offset) + 1n) }]);
              },
            }, work);
          } catch {
            // Later offsets must never commit past a failed DLQ send or commit.
            failed = true;
            stop();
          } finally {
            span.end();
          }
        });
      },
    });
    await stopped.promise;
    if (failed) throw new Error('AI reporter delivery failed');
  } finally {
    signal.removeEventListener('abort', stop);
    try { await consumer.disconnect(); } finally { await producer.disconnect(); }
  }
}
