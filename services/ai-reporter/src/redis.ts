import { createClient } from 'redis';

// Use Redis time so every replica shares the same UTC day. Keeping one non-expiring key
// prevents Redis's volatile-lru policy from resetting the cap when it evicts cache entries.
const reserveScript = `
local day = tostring(math.floor(tonumber(redis.call('TIME')[1]) / 86400))
local cap = tonumber(ARGV[1])
local state = redis.call('HMGET', KEYS[1], 'day', 'calls')
local calls = 0
if state[1] == day then calls = tonumber(state[2]) or 0 end
if calls >= cap then return 0 end
redis.call('HSET', KEYS[1], 'day', day, 'calls', calls + 1)
return 1
`;

type Client = ReturnType<typeof createClient>;

async function bounded<T>(client: Client, command: (redis: Client) => Promise<T>): Promise<T> {
  const signal = AbortSignal.timeout(400);
  const deadline = Promise.withResolvers<never>();
  const onTimeout = () => deadline.reject(new Error('Redis command timed out'));
  signal.addEventListener('abort', onTimeout, { once: true });
  try {
    // The client aborts queued commands. The race also bounds replies after a command is sent.
    return await Promise.race([command(client.withAbortSignal(signal)), deadline.promise]);
  } finally {
    signal.removeEventListener('abort', onTimeout);
  }
}

export async function reserveCall(client: Client, cap: number, key = 'ai:daily-calls'): Promise<boolean> {
  const result = await bounded(client, (redis) => redis.eval(reserveScript, { keys: [key], arguments: [String(cap)] }));
  return result === 1;
}

export function openRedis(url: string) {
  const client = createClient({
    url, disableOfflineQueue: true, commandsQueueMaxLength: 64,
    socket: { connectTimeout: 1000, reconnectStrategy: (attempt) => Math.min((attempt + 1) * 200, 2000) },
  });
  client.on('error', () => { /* Commands report their own failures. */ });
  void client.connect().catch(() => {});
  return {
    reserve: (cap: number) => reserveCall(client, cap),
    cache: {
      get: (key: string) => bounded(client, (redis) => redis.get('ai:report:' + key)),
      put: (key: string, value: string) => bounded(client, (redis) =>
        redis.set('ai:report:' + key, value, { expiration: { type: 'EX', value: 7 * 24 * 60 * 60 } })),
    },
    async notify(id: string, status: string) {
      try {
        await bounded(client, (redis) => redis.publish('scan:' + id.toLowerCase(),
          JSON.stringify({ type: 'report.ready', status })));
      } catch {
        // The API polls Postgres when Redis is unavailable.
      }
    },
    close() { if (client.isOpen) client.destroy(); },
  };
}
