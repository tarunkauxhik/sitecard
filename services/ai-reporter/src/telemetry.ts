import { context, metrics, propagation, ROOT_CONTEXT, trace } from '@opentelemetry/api';
import type { Context, TextMapGetter } from '@opentelemetry/api';
import { AsyncLocalStorageContextManager } from '@opentelemetry/context-async-hooks';
import { W3CTraceContextPropagator } from '@opentelemetry/core';
import { OTLPMetricExporter } from '@opentelemetry/exporter-metrics-otlp-http';
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http';
import { defaultResource, detectResources, envDetector, resourceFromAttributes } from '@opentelemetry/resources';
import { MeterProvider, PeriodicExportingMetricReader } from '@opentelemetry/sdk-metrics';
import { BatchSpanProcessor, ParentBasedSampler, TraceIdRatioBasedSampler, TracerProvider } from '@opentelemetry/sdk-trace';

// Export runs off the request path, so these bound only how long telemetry holds its own data.
const exportTimeoutMillis = 5_000;
// Docker's stop grace period is 30 s for the reporter; flushing must leave room for the consumer.
const flushTimeoutMillis = 3_000;

/** Reads OTEL_TRACES_SAMPLER_ARG. Missing or invalid values sample every trace. */
export function sampleRatio(value: string | undefined): number {
  if (!value?.trim()) return 1;
  const ratio = Number(value);
  return Number.isFinite(ratio) && ratio >= 0 && ratio <= 1 ? ratio : 1;
}

/**
 * Installs OTLP/HTTP export when OTEL_EXPORTER_OTLP_ENDPOINT is set and returns a flush for
 * shutdown. Without the endpoint nothing is installed and the OTel API stays no-op.
 * The SDK's diagnostic logger stays silent, so export failures never print the endpoint.
 */
export function startTelemetry(env: NodeJS.ProcessEnv): (() => Promise<void>) | undefined {
  const endpoint = env.OTEL_EXPORTER_OTLP_ENDPOINT?.trim().replace(/\/+$/, '');
  if (!endpoint) return undefined;
  // OTEL_RESOURCE_ATTRIBUTES carries the version and environment; env values win over the default name.
  const resource = defaultResource().merge(resourceFromAttributes({ 'service.name': 'ai-reporter' }))
    .merge(detectResources({ detectors: [envDetector] }));
  const tracerProvider = new TracerProvider({
    resource,
    sampler: new ParentBasedSampler({ root: new TraceIdRatioBasedSampler(sampleRatio(env.OTEL_TRACES_SAMPLER_ARG)) }),
    // Spans are queued and exported in the background; a full queue drops spans.
    spanProcessors: [new BatchSpanProcessor({
      exporter: new OTLPTraceExporter({ url: `${endpoint}/v1/traces`, timeoutMillis: exportTimeoutMillis }), maxQueueSize: 2048, exportTimeoutMillis,
    })],
  });
  const meterProvider = new MeterProvider({
    resource,
    readers: [new PeriodicExportingMetricReader({
      exporter: new OTLPMetricExporter({ url: `${endpoint}/v1/metrics`, timeoutMillis: exportTimeoutMillis }),
      exportIntervalMillis: 60_000, exportTimeoutMillis,
    })],
  });
  context.setGlobalContextManager(new AsyncLocalStorageContextManager().enable());
  propagation.setGlobalPropagator(new W3CTraceContextPropagator());
  trace.setGlobalTracerProvider(tracerProvider);
  metrics.setGlobalMeterProvider(meterProvider);
  return async () => {
    const timeout = new Promise<void>((resolve) => setTimeout(resolve, flushTimeoutMillis).unref());
    await Promise.race([Promise.allSettled([tracerProvider.shutdown(), meterProvider.shutdown()]), timeout]);
  };
}

// Setup runs when this module loads, before the instruments below are created: the OTel
// JS meter API has no proxy, so instruments made before setup would stay no-op.
export const flushTelemetry = startTelemetry(process.env);

export const tracer = trace.getTracer('sitecard-ai-reporter');
const meter = metrics.getMeter('sitecard-ai-reporter');

export const aiReports = meter.createCounter('sitecard.ai.reports', {
  description: 'Stored AI reports by source: llm, fallback or cache',
});
export const aiLatency = meter.createHistogram('sitecard.ai.latency', {
  description: 'Time to produce an AI report, by source', unit: 'ms',
  advice: { explicitBucketBoundaries: [50, 250, 500, 1000, 2500, 5000, 10000, 15000, 20000, 25000, 30000] },
});
// Output counts include reasoning. The output limits in llm.ts are bucket boundaries, so calls that
// reach one stand out.
export const aiTokens = meter.createHistogram('sitecard.ai.tokens', {
  description: 'Tokens per answered LLM call by type: input, output or reasoning', unit: '{token}',
  advice: { explicitBucketBoundaries: [100, 250, 500, 750, 1000, 1500, 2000, 3000, 6000] },
});
// Measured by Postgres from scan completion to the stored report, so it includes queueing.
export const aiReadyTime = meter.createHistogram('sitecard.ai.ready_time', {
  description: 'Time from scan completion to a stored AI report', unit: 's',
  advice: { explicitBucketBoundaries: [1, 2, 5, 10, 20, 30, 45, 60, 120, 300] },
});
export const dlqMessages = meter.createCounter('sitecard.dlq.messages', {
  description: 'Messages written to a dead-letter topic',
});

const group = 'ai-reporter';
let lastSuccess = 0;
meter.createObservableGauge('sitecard.worker.last_success', {
  description: 'Unix time of the last message a consumer group handled successfully', unit: 's',
}).addCallback((result) => {
  if (lastSuccess) result.observe(lastSuccess, { group });
});

/** Records that a message finished; a heartbeat alone cannot show that work progresses. */
export function markSuccess() {
  lastSuccess = Math.floor(Date.now() / 1000);
}

type Headers = Record<string, Buffer | string | (Buffer | string)[] | undefined> | undefined;

const headerGetter: TextMapGetter<Headers> = {
  get(headers, key) {
    const value = headers?.[key];
    return (Array.isArray(value) ? value[0] : value)?.toString();
  },
  keys: (headers) => Object.keys(headers ?? {}),
};

/** Returns the scan's trace context from Kafka headers written by the producer. */
export function contextFromHeaders(headers: Headers): Context {
  return propagation.extract(ROOT_CONTEXT, headers, headerGetter);
}
