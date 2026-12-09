import type { Metadata } from "next";

export const metadata: Metadata = {
  title: "How it works | Sitecard",
  description: "Follow a Sitecard scan from the API through Kafka, the checks, and live report updates.",
};

const flow = [
  ["API", "Validates the request"],
  ["Outbox", "Saves work to send"],
  ["Kafka", "Carries tasks and results"],
  ["Workers", "Run the checks"],
  ["Aggregator", "Combines and grades results"],
  ["Postgres / Redis", "Store results and signal changes"],
  ["SSE", "Streams updates to the browser"],
];

export default function HowItWorks() {
  return (
    <article className="max-w-[68ch]">
      <h1 className="page-heading">How it works</h1>
      <p className="mt-3 text-muted">
        A scan starts with a public website address. Checks run separately, and the report updates as results arrive.
      </p>

      <svg role="img" aria-labelledby="scan-flow-title scan-flow-description" viewBox="0 0 360 385"
        className="mt-7 block h-auto w-full max-w-[32rem]">
        <title id="scan-flow-title">How a Sitecard scan runs</title>
        <desc id="scan-flow-description">
          The API queues work in the outbox. Kafka delivers tasks to the workers and brings their results to the
          aggregator. The aggregator saves the report in Postgres and signals changes through Redis. The API sends
          live updates to the browser as server-sent events.
        </desc>
        {flow.map(([name, detail], index) => (
          <g key={name} transform={`translate(0 ${index * 57})`}>
            <rect width="360" height="42" className="fill-surface" />
            <text x="14" y="26" fontSize="15" fontWeight="800" className="fill-ink">{name}</text>
            <text x="151" y="26" fontSize="13" className="fill-muted">{detail}</text>
            {index < flow.length - 1 && (
              <path d="M23 43v12m-4-4 4 4 4-4" fill="none" strokeWidth="1.5" className="stroke-muted" />
            )}
          </g>
        ))}
      </svg>

      <div className="mt-10 space-y-7">
        <section aria-labelledby="ssrf-guard">
          <h2 id="ssrf-guard" className="text-section font-semibold tracking-tight">SSRF guard</h2>
          <p className="mt-2">
            Sitecard accepts public web addresses and blocks connections to private or reserved addresses. The fast
            worker checks the destination again when it connects or follows a redirect. The browser worker uses a
            proxy that applies the same public-address boundary.
          </p>
        </section>
        <section aria-labelledby="rate-limits">
          <h2 id="rate-limits" className="text-section font-semibold tracking-tight">Rate limits</h2>
          <p className="mt-2">
            The API limits scan submissions per IP and across the whole service before starting work. It counts
            requests in Redis and uses local counters if Redis is unavailable.
          </p>
        </section>
        <section aria-labelledby="caching">
          <h2 id="caching" className="text-section font-semibold tracking-tight">Caching</h2>
          <p className="mt-2">
            A repeat request can reuse a recent report or join a scan already running for the same address.
            “Scan again” requests a fresh scan and follows the rescan cooldown.
          </p>
        </section>
        <section aria-labelledby="ai-reporter">
          <h2 id="ai-reporter" className="text-section font-semibold tracking-tight">AI reporter</h2>
          <p className="mt-2">
            When enabled, the reporter sends findings to a generic OpenAI-compatible chat completions endpoint.
            It checks that each fix matches a finding and provides standard recommendations when the endpoint
            is unavailable.
          </p>
        </section>
        <section aria-labelledby="reliability">
          <h2 id="reliability" className="text-section font-semibold tracking-tight">Reliability</h2>
          <p className="mt-2">
            An outbox relay publishes saved tasks to Kafka. Delivery is at least once, so every consumer is idempotent and a repeated message changes
            nothing. Messages that keep failing go to a dead-letter topic. A deadline sweeper finishes scans that
            stall, and the completion event is written once, in the same transaction as the final result.
          </p>
        </section>
        <section aria-labelledby="browser-isolation">
          <h2 id="browser-isolation" className="text-section font-semibold tracking-tight">Browser isolation</h2>
          <p className="mt-2">
            Chrome runs on its own network. All of its traffic goes through an egress
            proxy that allows only public addresses.
          </p>
        </section>
      </div>
      <p className="mt-10">
        <a href="https://github.com/tarunkauxhik/sitecard" className="site-link font-semibold">
          Read the source on GitHub
        </a>
      </p>
    </article>
  );
}
