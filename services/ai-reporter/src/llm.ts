import { z } from 'zod';
import { parseReport } from './report.ts';
import type { Finding, Message } from './report.ts';

const timeoutMs = 15_000;
const maxOutputTokens = 1600;
const maxResponseBytes = 128 * 1024;
const responseSchema = z.object({
  choices: z.array(z.object({
    message: z.object({ content: z.string() }),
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

export class CallUnavailable extends Error {}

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
      throw new Error('Endpoint response is too large');
    }
    body += decoder.decode(chunk.value, { stream: true });
  }
}

export function configuredChat(env: NodeJS.ProcessEnv) {
  return new ChatClient({
    baseURL: env.LLM_BASE_URL?.trim() ?? '',
    model: env.LLM_MODEL?.trim() ?? '',
    apiKey: env.LLM_API_KEY ?? '',
  });
}

// Production starts with the endpoint off. Any gap in the settings keeps the reporter on
// templates instead of stopping it, so a half-edited env file never takes reports down.
export function llmFromEnv(env: NodeJS.ProcessEnv, fetcher: typeof fetch = fetch): { chat?: ChatClient; cap: number } {
  const off = { cap: 0 };
  const baseURL = env.LLM_BASE_URL?.trim();
  const model = env.LLM_MODEL?.trim();
  const apiKey = env.LLM_API_KEY?.trim();
  if (env.LLM_ENABLED?.trim().toLowerCase() !== 'true' || !baseURL || !model || !apiKey) return off;
  const cap = Number(env.LLM_DAILY_CALL_CAP?.trim() || 500);
  if (!Number.isSafeInteger(cap) || cap < 0) return off;
  try {
    return { chat: new ChatClient({ baseURL, model, apiKey }, fetcher), cap };
  } catch {
    return off;
  }
}

export class ChatClient {
  readonly model: string;
  readonly #endpoint: URL;
  readonly #apiKey: string;
  readonly #fetch: typeof fetch;
  #jsonMode = true;

  constructor(config: ChatConfig, fetcher: typeof fetch = fetch) {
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
  }

  parse(content: string, findings: Finding[]) {
    return parseReport(content, findings, this.#apiKey);
  }

  async complete(messages: Message[], admit: () => Promise<boolean> = async () => true,
    signal = AbortSignal.timeout(timeoutMs)) {
    for (;;) {
      if (signal.aborted) throw new Error('LLM request failed');
      try {
        if (!await admit()) throw new Error('No slot');
      } catch {
        throw new CallUnavailable('LLM request quota unavailable');
      }
      try {
        const jsonMode = this.#jsonMode;
        const body = JSON.stringify({
          model: this.model, messages, max_tokens: maxOutputTokens,
          ...(jsonMode ? { response_format: { type: 'json_object' } } : {}),
        });
        const response = await this.#fetch(this.#endpoint, {
          method: 'POST', signal, redirect: 'error',
          headers: { 'content-type': 'application/json',
            ...(this.#apiKey ? { authorization: 'Bearer ' + this.#apiKey } : {}) },
          body,
        });
        if (!response.ok) {
          if (jsonMode && [400, 422].includes(response.status) && /response[_ ]format/i.test(await readBody(response))) {
            this.#jsonMode = false;
            continue;
          }
          await response.body?.cancel();
          throw new Error('Endpoint request failed');
        }
        const envelope = await readBody(response);
        const data = responseSchema.parse(JSON.parse(envelope));
        const { message, finish_reason: finish } = data.choices[0];
        if (['length', 'content_filter'].includes(finish ?? '') ||
            (this.#apiKey && message.content.includes(this.#apiKey))) throw new Error('Unusable endpoint response');
        return {
          content: message.content, responseBytes: Buffer.byteLength(envelope),
          inputTokens: data.usage?.prompt_tokens, outputTokens: data.usage?.completion_tokens,
        };
      } catch {
        // Endpoint and transport errors can contain the authorization header or scanned data.
        throw new Error('LLM request failed');
      }
    }
  }
}
