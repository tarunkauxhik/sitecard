import { Pool } from 'pg';
import { consume } from './kafka.ts';
import { configuredChat } from './llm.ts';
import { openRedis } from './redis.ts';
import { createHandler, createReporter } from './service.ts';
import { reportStore } from './storage.ts';

async function main(env: NodeJS.ProcessEnv) {
  const brokers = (env.KAFKA_BROKERS ?? '').split(',').map((value) => value.trim()).filter(Boolean);
  if (!brokers.length || !env.DATABASE_URL || !env.REDIS_URL) throw new Error('Missing service configuration');
  const cap = Number(env.LLM_DAILY_CALL_CAP ?? 500);
  if (!Number.isSafeInteger(cap) || cap < 0) throw new Error('Invalid daily call cap');
  let chat;
  try { chat = configuredChat(env); } catch { /* A local setup without a working endpoint still reports findings. */ }
  const pool = new Pool({ connectionString: env.DATABASE_URL, connectionTimeoutMillis: 3000,
    query_timeout: 3500, statement_timeout: 3000 });
  pool.on('error', () => {});
  const redis = openRedis(env.REDIS_URL);
  const stop = new AbortController();
  process.once('SIGINT', () => stop.abort());
  process.once('SIGTERM', () => stop.abort());
  try {
    const generate = createReporter({ chat, admit: () => redis.reserve(cap), cache: redis.cache,
      log: (metrics) => console.log(JSON.stringify(metrics)) });
    await consume(brokers, createHandler(reportStore(pool), generate, redis.notify), stop.signal);
  } finally {
    redis.close();
    await pool.end();
  }
}

try {
  await main(process.env);
} catch {
  console.error(JSON.stringify({ msg: 'AI reporter stopped after a service error' }));
  process.exitCode = 1;
}
