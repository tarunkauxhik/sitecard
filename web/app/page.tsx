import { GradePlacard, SeverityLabel } from "./report-parts";
import { ScanForm } from "./scan-form";

// Captured from the completed local Sitecard scan on 9 December 2026 (UTC).
const sample = {
  scanId: "ce44cc3f-6234-497b-a753-165104c0bf2c",
  host: "example.com",
  issuedAt: "2026-12-09T19:21:29.30827Z",
  grade: "C",
  score: 70,
  performance: 100,
  findings: [
    "Strict-Transport-Security is missing",
    "Content-Security-Policy is missing",
    "X-Content-Type-Options nosniff is missing",
  ],
} as const;

export default function Home() {
  return (
    <>
      <div className="grid items-start gap-10 min-[56rem]:grid-cols-[minmax(0,7fr)_minmax(0,5fr)] min-[56rem]:gap-12">
        <div className="min-w-0 min-[56rem]:pt-6">
          <h1 className="max-w-[30ch] text-hero leading-[1.12] font-extrabold tracking-[-0.02em] text-balance sm:text-hero-wide">
            A grade for any website, with the fixes behind it.
          </h1>
          <p className="mt-4 max-w-[65ch] text-label leading-normal text-pretty text-muted">
            Checks security headers, SSL and DNS, the software a site runs on, and page speed.
          </p>
          <ScanForm />
        </div>

        <section aria-labelledby="sample-report" className="min-w-0">
          <h2 id="sample-report" className="mb-3 text-label font-semibold tracking-tight">Sample report</h2>
          <GradePlacard grade={sample.grade} score={sample.score} host={sample.host}
            issuedAt={sample.issuedAt} scanId={sample.scanId} />
          <ul className="mt-5 space-y-2">
            {sample.findings.map((title) => (
              <li key={title} className="flex flex-wrap items-baseline gap-x-3">
                <SeverityLabel severity="warning" />
                <span>{title}</span>
              </li>
            ))}
          </ul>
        </section>
      </div>

      <section aria-labelledby="what-it-checks" className="mt-16 sm:mt-20">
        <h2 id="what-it-checks" className="text-section font-semibold tracking-tight">What it checks</h2>
        <dl className="mt-5">
          <div className="grid gap-x-6 gap-y-2 bg-surface p-4 sm:grid-cols-[12rem_minmax(0,1fr)] sm:p-6">
            <dt className="text-label font-extrabold tracking-tight">Security headers</dt>
            <dd>
              <p className="font-semibold">{sample.findings[0]}</p>
              <p className="mt-2 max-w-[65ch] text-muted">
                This header tells browsers to use HTTPS for future visits. Without it, a browser has no
                instruction from the site to upgrade an HTTP visit.
              </p>
            </dd>
          </div>
          <div className="grid gap-x-6 gap-y-1 px-4 py-4 sm:grid-cols-[12rem_minmax(0,1fr)] sm:px-6">
            <dt className="font-semibold">SSL &amp; DNS</dt>
            <dd className="text-muted">The server accepts old TLS versions <code className="font-mono text-meta">1.0</code> and <code className="font-mono text-meta">1.1</code>.</dd>
          </div>
          <div className="grid gap-x-6 gap-y-1 px-4 py-4 sm:grid-cols-[12rem_minmax(0,1fr)] sm:px-6">
            <dt className="font-semibold">Tech stack</dt>
            <dd className="text-muted">The <code className="font-mono text-meta">cf-ray</code> header identified Cloudflare as the site’s CDN.</dd>
          </div>
          <div className="grid gap-x-6 gap-y-2 px-4 py-4 sm:grid-cols-[12rem_minmax(0,1fr)] sm:px-6">
            <dt className="font-semibold">Performance</dt>
            <dd>
              <p className="text-muted">Lighthouse scored this page <span className="font-semibold tabular-nums">{sample.performance}/100</span>.</p>
              <figure className="mt-4 w-full max-w-[16.625rem]">
                <div className="bg-surface p-2">
                  {/* The captured asset is already a 19 KB JPEG with a fixed aspect ratio. */}
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src="/example-com-scan.jpg" width={250} height={498} loading="lazy" decoding="async"
                    alt="Example Domain page as captured in the Sitecard browser scan"
                    className="h-auto w-full" />
                </div>
                <figcaption className="mt-2 text-meta text-muted">
                  Screenshot from the browser run for example.com.
                </figcaption>
              </figure>
            </dd>
          </div>
        </dl>
      </section>

      <section aria-labelledby="how-it-works" className="mt-12">
        <h2 id="how-it-works" className="text-section font-semibold tracking-tight">How a scan works</h2>
        <ol className="mt-4 list-decimal space-y-3 pl-6 marker:font-extrabold [&>li]:max-w-[65ch]">
          <li className="pl-2">Submit a public website address.</li>
          <li className="pl-2">Sitecard sends the checks to workers through Kafka.</li>
          <li className="pl-2">Sitecard combines the results and issues a grade when it has enough data.</li>
          <li className="pl-2">AI writes fixes from the findings when available. Otherwise, Sitecard uses standard fixes.</li>
        </ol>
      </section>

      <footer className="mt-14 border-t border-rule pt-4">
        <p className="max-w-[65ch] text-meta text-muted">
          We store the website address without its query string and the scan results, including screenshots when captured. We don’t sell your data.
        </p>
        <a href="https://github.com/tarunkauxhik/sitecard" className="site-link inline-flex min-h-11 min-w-11 items-center text-meta font-semibold">
          GitHub
        </a>
      </footer>
    </>
  );
}
