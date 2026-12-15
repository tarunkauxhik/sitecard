import { SpanStatusCode } from '@opentelemetry/api';
import { CallUnavailable } from './llm.ts';
import type { ChatClient } from './llm.ts';
import { cacheKey, fallbackReport, prioritySummary } from './report.ts';
import type { Finding, Report } from './report.ts';
import type { Completion } from './consumer.ts';
import { aiLatency, aiReadyTime, aiReports, aiTokens, tracer } from './telemetry.ts';

export interface ReportRecord {
  report: Report;
  source: 'llm' | 'fallback' | 'cache';
  model: string | null;
}

interface Store {
  load(id: string): Promise<{ ready: boolean; findings: Finding[] }>;
  save(id: string, result: ReportRecord): Promise<number | undefined>;
}

interface ReporterOptions {
  chat?: ChatClient;
  admit?: () => Promise<boolean>;
  cache?: {
    get(key: string): Promise<string | null>;
    put(key: string, value: string): Promise<unknown>;
  };
  log?: (metrics: object) => void;
  now?: () => number;
}

const sentences = new Intl.Segmenter('en', { granularity: 'sentence' });

export function createReporter(options: ReporterOptions) {
  const generate = reporter(options);
  return (findings: Finding[]) => tracer.startActiveSpan('ai report', async (span) => {
    try {
      const record = await generate(findings);
      span.setAttribute('sitecard.ai.source', record.source);
      return record;
    } finally {
      span.end();
    }
  });
}

function reporter({ chat, admit, cache, log, now = Date.now }: ReporterOptions) {
  let failures = 0;
  let openUntil = 0;
  let probing = false;
  return async function generate(findings: Finding[]): Promise<ReportRecord> {
    const started = performance.now();
    let metrics: Awaited<ReturnType<ChatClient['generateReport']>>['metrics'] | undefined;
    let filledReport: Report | undefined;
    const finish = (report: Report, source: ReportRecord['source']): ReportRecord => {
      const summary = report.summary.trimStart();
      if (/^(?:there (?:are|were) )?no critical\b/i.test(summary)) {
        const [opening] = sentences.segment(summary);
        const remaining = summary.slice(opening.segment.length).trimStart();
        report = { ...report, summary: remaining || prioritySummary(findings, report.fixes) };
      }
      const latencyMs = Math.round(performance.now() - started);
      aiReports.add(1, { source });
      aiLatency.record(latencyMs, { source });
      log?.({ source, latency_ms: latencyMs, prompt_bytes: metrics?.promptBytes,
        response_bytes: metrics?.responseBytes, input_tokens: metrics?.inputTokens, output_tokens: metrics?.outputTokens,
        reasoning_tokens: metrics?.reasoningTokens, usage: metrics?.usage ?? [],
        attempts: metrics?.attempts ?? 0, attempt_failures: metrics?.attemptFailures ?? [],
        repaired: metrics?.repaired ?? 0, response_modes: metrics?.responseModes });
      return { source, model: source === 'fallback' ? null : chat!.model, report };
    };
    const fallback = () => finish(filledReport ?? fallbackReport(findings), 'fallback');
    if (!chat) return fallback();

    const key = cacheKey(chat.model, findings);
    try {
      const hit = await cache?.get(key);
      if (hit) return finish(chat.parse(hit, findings).report, 'cache');
    } catch {
      // Treat a stale or missing cache as a miss. Admission still requires Redis.
    }
    if (now() < openUntil || probing) return fallback();
    probing = failures >= 5;
    try {
      const result = await callModel(chat, findings, admit);
      metrics = result.metrics;
      if ('error' in result) throw result.error;
      const { report, totalFixes, injectionDrops } = result.parsed;
      const modelFixes = report.fixes.filter(({ source }) => source !== 'template');
      if (!modelFixes.length && (totalFixes || report.fixes.length)) {
        metrics.attemptFailures.push({
          attempt: metrics.attempts, category: injectionDrops ? 'injection_echo' : 'empty_after_grounding',
        });
        filledReport = report;
        throw new Error('No actionable fixes');
      }
      failures = 0;
      openUntil = 0;
      // Rebuild template fills on cache hits so their source can only come from the reporter.
      try { await cache?.put(key, JSON.stringify({ summary: report.summary, fixes: modelFixes })); }
      catch { /* The report is already usable. */ }
      return finish(report, 'llm');
    } catch (error) {
      if (!(error instanceof CallUnavailable) && ++failures >= 5) openUntil = now() + 60_000;
      return fallback();
    } finally {
      probing = false;
    }
  };
}

// The span records counts and failure categories only: never prompts, responses, the model
// name or the endpoint URL. The fetch is not auto-instrumented, so no URL reaches telemetry.
function callModel(chat: ChatClient, findings: Finding[], admit: ReporterOptions['admit']) {
  return tracer.startActiveSpan('llm call', async (span) => {
    try {
      const result = await chat.generateReport(findings, { admit });
      const { metrics } = result;
      for (const call of metrics.usage) {
        for (const type of ['input', 'output', 'reasoning'] as const) {
          const count = call[`${type}_tokens`];
          if (count !== undefined) aiTokens.record(count, { type });
        }
      }
      span.setAttributes({
        'sitecard.llm.attempts': metrics.attempts, 'sitecard.llm.repairs': metrics.repaired,
        'sitecard.llm.failures': metrics.attemptFailures.map(({ category }) => category),
        ...(metrics.inputTokens === undefined ? {} : { 'gen_ai.usage.input_tokens': metrics.inputTokens }),
        ...(metrics.outputTokens === undefined ? {} : { 'gen_ai.usage.output_tokens': metrics.outputTokens }),
      });
      if ('error' in result) span.setStatus({ code: SpanStatusCode.ERROR, message: 'no usable report' });
      return result;
    } catch (error) {
      span.setStatus({ code: SpanStatusCode.ERROR, message: 'call failed' });
      throw error;
    } finally {
      span.end();
    }
  });
}

export function createHandler(store: Store, generate: (findings: Finding[]) => Promise<ReportRecord>,
  notify: (id: string, status: Completion['status']) => Promise<void>) {
  return async function handle(completion: Completion): Promise<void> {
    const { scan_id: id, status } = completion;
    const { ready, findings } = await store.load(id);
    if (!ready) {
      const readySeconds = await store.save(id, await generate(findings));
      if (readySeconds !== undefined) aiReadyTime.record(readySeconds);
    }
    // A redelivery can recover a notification lost between the write and offset commit.
    await notify(id, status);
  };
}
