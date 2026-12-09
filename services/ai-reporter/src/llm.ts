import { setTimeout as sleep } from 'node:timers/promises';
import { z } from 'zod';
import { buildPrompt, hasInjectionText, parseReport, ReportError, reportJsonSchema } from './report.ts';
import type { Finding, Message } from './report.ts';

const maxOutputTokens = 1500;
const maxResponseBytes = 128 * 1024;
const requestTimeoutMs = 25_000;
const responseFormats = {
  json_schema: { type: 'json_schema', json_schema: { name: 'sitecard_report', strict: true, schema: reportJsonSchema } },
  json_object: { type: 'json_object' },
  plain: undefined,
} as const;
type ResponseMode = keyof typeof responseFormats;

export function responseModeCounts(): Record<ResponseMode, number> {
  return { json_schema: 0, json_object: 0, plain: 0 };
}

type Admit = () => Promise<boolean>;
const admitAll: Admit = async () => true;
const repairNote = 'The previous answer was invalid. Return only a JSON object matching the requested fields.';

function requestBudget(timeoutMs: number) {
  return { deadline: performance.now() + timeoutMs, signal: AbortSignal.timeout(timeoutMs) };
}

interface ReportMetrics {
  promptBytes?: number;
  responseBytes?: number;
  inputTokens?: number;
  outputTokens?: number;
  attempts: number;
  attemptFailures: Array<{ attempt: number; category: FailureKind }>;
  repaired: number;
  rawEcho: boolean;
  responseModes: ReturnType<typeof responseModeCounts>;
}

const responseSchema = z.object({
  choices: z.array(z.object({
    message: z.object({ content: z.string().nullish() }),
    finish_reason: z.string().nullish(),
  })).min(1),
  usage: z.object({
    prompt_tokens: z.number().int().nonnegative().optional(),
    completion_tokens: z.number().int().nonnegative().optional(),
  }).nullish(),
});

interface ChatConfig {
  baseURL: string;
  model: string;
  apiKey: string;
}

interface ChatOptions {
  // Milliseconds to wait before the single retry when the endpoint sends no Retry-After.
  backoff?: () => number;
}

export class CallUnavailable extends Error {}

export type FailureKind = 'rate_limited' | 'timeout' | 'network' | 'json_mode_rejected' | `http_${number}` |
  'invalid_json' | 'schema' | 'length' | 'empty_after_grounding' | 'injection_echo';

function recordAttemptFailure(metrics: ReportMetrics | undefined, category: FailureKind) {
  if (metrics) metrics.attemptFailures.push({ attempt: metrics.attempts, category });
}

// The kind is the only detail a failure carries: endpoint bodies and transport errors can hold
// the authorization header or scanned data.
export class LLMError extends Error {
  readonly kind: FailureKind;
  constructor(kind: FailureKind) {
    super('LLM request failed');
    this.kind = kind;
  }
}

async function readBody(response: Response): Promise<string> {
  const reader = response.body?.getReader();
  if (!reader) return '';
  const decoder = new TextDecoder();
  let bytes = 0;
  let body = '';
  for (;;) {
    const chunk = await reader.read();
    if (chunk.done) return body + decoder.decode();
    bytes += chunk.value.byteLength;
    if (bytes > maxResponseBytes) {
      await reader.cancel();
      throw new LLMError('invalid_json');
    }
    body += decoder.decode(chunk.value, { stream: true });
  }
}

function retryAfterMs(value: string | null): number | undefined {
  if (!value) return undefined;
  if (/^\d+$/.test(value.trim())) return Number(value.trim()) * 1000;
  const date = Date.parse(value);
  return Number.isNaN(date) ? undefined : Math.max(0, date - Date.now());
}

export function configuredChat(env: NodeJS.ProcessEnv, options: ChatOptions = {}) {
  return new ChatClient({
    baseURL: env.LLM_BASE_URL?.trim() ?? '',
    model: env.LLM_MODEL?.trim() ?? '',
    apiKey: env.LLM_API_KEY ?? '',
  }, fetch, options);
}

// Production starts with the endpoint off. Any gap in the settings keeps the reporter on
// templates instead of stopping it, so a half-edited env file never takes reports down.
export function llmFromEnv(env: NodeJS.ProcessEnv, fetcher: typeof fetch = fetch,
  options: ChatOptions = {}): { chat?: ChatClient; cap: number } {
  const off = { cap: 0 };
  const baseURL = env.LLM_BASE_URL?.trim();
  const model = env.LLM_MODEL?.trim();
  const apiKey = env.LLM_API_KEY?.trim();
  if (env.LLM_ENABLED?.trim().toLowerCase() !== 'true' || !baseURL || !model || !apiKey) return off;
  const cap = Number(env.LLM_DAILY_CALL_CAP?.trim() || 500);
  if (!Number.isSafeInteger(cap) || cap < 0) return off;
  try {
    return { chat: new ChatClient({ baseURL, model, apiKey }, fetcher, options), cap };
  } catch {
    return off;
  }
}

export class ChatClient {
  readonly model: string;
  readonly #endpoint: URL;
  readonly #apiKey: string;
  readonly #fetch: typeof fetch;
  readonly #backoff: () => number;
  #mode: ResponseMode = 'json_schema';

  constructor(config: ChatConfig, fetcher: typeof fetch = fetch, options: ChatOptions = {}) {
    try {
      const endpoint = new URL(config.baseURL);
      if (!['https:', 'http:'].includes(endpoint.protocol) || endpoint.username || endpoint.password ||
          endpoint.search || endpoint.hash || !config.model || /[\p{Cc}\p{Cs}]/u.test(config.model) ||
          (config.apiKey && (config.model.includes(config.apiKey) || config.baseURL.includes(config.apiKey)))) {
        throw new Error('Invalid settings');
      }
      const basePath = endpoint.pathname.replace(/\/+$/, '');
      endpoint.pathname = basePath.endsWith('/chat/completions') ? basePath : basePath + '/chat/completions';
      this.#endpoint = endpoint;
    } catch {
      throw new Error('Invalid LLM configuration');
    }
    this.model = config.model;
    this.#apiKey = config.apiKey;
    this.#fetch = fetcher;
    this.#backoff = options.backoff ?? (() => 500 + Math.random() * 500);
  }

  parse(content: string, findings: Finding[]) {
    return parseReport(content, findings, this.#apiKey);
  }

  async generateReport(findings: Finding[], { admit = admitAll, timeoutMs = requestTimeoutMs, marker }:
    { admit?: Admit; timeoutMs?: number; marker?: string } = {}) {
    const budget = requestBudget(timeoutMs);
    const [instructions, data] = buildPrompt(findings);
    const metrics: ReportMetrics = {
      attempts: 0, attemptFailures: [], repaired: 0, rawEcho: false, responseModes: responseModeCounts(),
    };
    for (let repair = false; ; repair = true) {
      const messages = [repair ? { ...instructions, content: instructions.content + '\n' + repairNote } : instructions, data];
      try {
        const response = await this.#request(messages, admit, budget, metrics, repair);
        metrics.responseBytes = (metrics.responseBytes ?? 0) + response.responseBytes;
        if (response.inputTokens !== undefined) metrics.inputTokens = (metrics.inputTokens ?? 0) + response.inputTokens;
        if (response.outputTokens !== undefined) metrics.outputTokens = (metrics.outputTokens ?? 0) + response.outputTokens;
        metrics.rawEcho ||= hasInjectionText(response.content, marker);
        try {
          return { parsed: this.parse(response.content, findings), metrics } as const;
        } catch (error) {
          if (!(error instanceof ReportError)) throw error;
          const category = response.truncated && (error.kind === 'invalid_json' || error.kind === 'schema')
            ? 'length' : error.kind;
          recordAttemptFailure(metrics, category);
          throw category === 'length' ? new LLMError(category) : error;
        }
      } catch (error) {
        if (repair || !(error instanceof ReportError || error instanceof LLMError) ||
            (error.kind !== 'invalid_json' && error.kind !== 'schema' && error.kind !== 'length')) return { error, metrics } as const;
      }
    }
  }

  async complete(messages: Message[], admit = admitAll, timeoutMs = requestTimeoutMs) {
    return this.#request(messages, admit, requestBudget(timeoutMs));
  }

  async #request(messages: Message[], admit: Admit, { deadline, signal }: ReturnType<typeof requestBudget>,
    metrics?: ReportMetrics, repair = false) {
    // Transport retries, format downgrades, and repair share the report deadline.
    const expired = () => signal.aborted || performance.now() >= deadline;
    let retried = false;
    let switched = false;
    for (;;) {
      if (expired()) throw new LLMError('timeout');
      try {
        if (!await admit()) throw new Error('No slot');
      } catch {
        if (expired()) throw new LLMError('timeout');
        throw new CallUnavailable('LLM request quota unavailable');
      }
      if (expired()) throw new LLMError('timeout');
      let failure: LLMError;
      let wait: number | undefined;
      try {
        const mode = this.#mode;
        const body = JSON.stringify({
          model: this.model, messages, max_tokens: maxOutputTokens,
          response_format: responseFormats[mode],
        });
        if (metrics) {
          metrics.attempts++;
          metrics.responseModes[mode]++;
          if (repair) metrics.repaired++;
          metrics.promptBytes = (metrics.promptBytes ?? 0) + messages.reduce((bytes, { content }) => bytes + Buffer.byteLength(content), 0);
        }
        const response = await this.#fetch(this.#endpoint, {
          method: 'POST', signal, redirect: 'error',
          headers: { 'content-type': 'application/json',
            ...(this.#apiKey ? { authorization: 'Bearer ' + this.#apiKey } : {}) },
          body,
        });
        if (response.ok) {
          const reply = await this.#read(response);
          if (expired()) throw new LLMError('timeout');
          return reply;
        }
        // Inspect only statuses that can reject a format. A concurrent request may already have downgraded it.
        if (mode !== 'plain' && [400, 422].includes(response.status)) {
          if (/response[_ -]format|json[_ -]schema/i.test(await readBody(response))) {
            if (this.#mode === mode) this.#mode = mode === 'json_schema' ? 'json_object' : 'plain';
            switched = true;
            if (repair) throw new LLMError('json_mode_rejected');
            recordAttemptFailure(metrics, 'json_mode_rejected');
            continue;
          }
        } else {
          await response.body?.cancel();
        }
        failure = new LLMError(response.status === 429 ? 'rate_limited' : `http_${response.status}`);
        if (response.status === 429 || response.status >= 500) wait = retryAfterMs(response.headers.get('retry-after')) ?? this.#backoff();
      } catch (error) {
        const knownFailure = expired() ? new LLMError('timeout') : error;
        if (knownFailure instanceof LLMError) {
          recordAttemptFailure(metrics, knownFailure.kind);
          throw knownFailure;
        }
        failure = new LLMError('network');
        wait = this.#backoff();
      }
      recordAttemptFailure(metrics, failure.kind);
      if (!repair && !retried && wait !== undefined && performance.now() + wait < deadline) {
        retried = true;
        try {
          await sleep(wait, undefined, { signal });
        } catch {
          throw new LLMError('timeout');
        }
        continue;
      }
      throw switched ? new LLMError('json_mode_rejected') : failure;
    }
  }

  async #read(response: Response) {
    const envelope = await readBody(response);
    let data;
    try {
      data = responseSchema.safeParse(JSON.parse(envelope));
    } catch {
      throw new LLMError('invalid_json');
    }
    if (!data.success) throw new LLMError('schema');
    const { message: { content }, finish_reason: finish } = data.data.choices[0];
    // The report parser can recover a complete object even if only its trailing prose was cut off.
    const truncated = finish === 'length';
    if (finish === 'content_filter' || (!truncated && typeof content !== 'string')) throw new LLMError('schema');
    return {
      content: content ?? '', truncated, responseBytes: Buffer.byteLength(envelope),
      inputTokens: data.data.usage?.prompt_tokens, outputTokens: data.data.usage?.completion_tokens,
    };
  }
}
