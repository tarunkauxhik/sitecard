"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import {
  aiPendingUntil, AI_WAIT_MS, ApiError, type CheckResult, expectedChecks, FINAL_STATUSES, getScan, NETWORK_MESSAGE,
  reportChecks, type Scan, scanReportPath, type ScanStatus, startScan,
} from "../../../lib/api";
import { CHECK_NAMES, evidenceText, findingAnchor, groupFindings, groupTechFindings } from "../../../lib/findings";
import { watchScan } from "../../../lib/scan-progress";
import { GradePlacard, SeverityLabel } from "../../report-parts";
import { BrowserSkipped, ScreenshotSection } from "./browser-checks";
import { BotProtectionNotice } from "./bot-protection";
import { CachedReportBanner } from "./cached-report";
import { RecommendedFixes } from "./recommended-fixes";
import { ScoreSummary } from "./score-summary";

const STATUS_TEXT: Record<ScanStatus, string> = {
  queued: "Queued. Waiting for a worker.",
  running: "Scanning…",
  done: "All checks finished.",
  partial: "Some checks couldn’t finish. Review the available results or scan again.",
  failed: "No checks finished successfully. Scan again to retry.",
};

const CHECK_STATUS: Record<CheckResult["status"], string> = {
  ok: "Finished",
  failed: "Failed",
  timeout: "Timed out",
  blocked: "Blocked",
};

const AI_POLL_INTERVAL_MS = 3_000;

type ReportError = "missing" | "load" | "stalled";
const ERROR_TEXT: Record<ReportError, string> = {
  missing: "We couldn’t find this report. Check the link or scan the site again.",
  load: "Couldn’t load the report. Check your connection and try again.",
  stalled: "Live updates stopped. Try again to see the latest results.",
};

export function ScanReport({ id, cached, freshDenied }: { id: string; cached: boolean; freshDenied: boolean }) {
  const router = useRouter();
  const [scan, setScan] = useState<Scan | null>(null);
  const [error, setError] = useState<ReportError | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState("");
  const [stamp, setStamp] = useState(false);
  const wasPending = useRef(false);

  useEffect(() => {
    function accept(next: Scan) {
      const pending = !FINAL_STATUSES.has(next.status);
      if (!cached && wasPending.current && !pending && next.score?.grade && next.score.overall != null) setStamp(true);
      wasPending.current = pending;
      setScan(next);
      setError(null);
    }
    function reportError(err: unknown) {
      const missing = err instanceof ApiError && ["not_found", "invalid_scan_id", "http_404"].includes(err.code);
      setError(missing ? "missing" : "load");
    }
    if (!cached) return watchScan(id, accept, reportError, () => setError("stalled"));
    const controller = new AbortController();
    getScan(id, controller.signal).then((next) => {
      if (!controller.signal.aborted) accept(next);
    }, (err: unknown) => {
      if (!controller.signal.aborted) reportError(err);
    });
    return () => controller.abort();
  }, [id, cached, attempt]);

  const reportId = id.toLowerCase();
  const recommendationsUntil = scan?.scan_id === reportId ? aiPendingUntil(scan) : undefined;
  useEffect(() => {
    if (recommendationsUntil === undefined) return;
    const now = Date.now();
    const expiresAt = Math.min(recommendationsUntil, now + AI_WAIT_MS);
    const controller = new AbortController();
    let inFlight = false;

    const interval = setInterval(async () => {
      if (inFlight || Date.now() >= expiresAt) return;
      inFlight = true;
      try {
        const next = await getScan(reportId, controller.signal);
        if (controller.signal.aborted || !next.ai || next.scan_id !== reportId) return;
        stopPolling();
        setScan((current) => current?.scan_id === reportId ? { ...current, ai: next.ai } : current);
      } catch {
        // The scan is already visible. A failed refresh can wait for the next poll.
      } finally {
        inFlight = false;
      }
    }, AI_POLL_INTERVAL_MS);
    const timeout = setTimeout(stopPolling, Math.max(0, expiresAt - now));

    function stopPolling() {
      clearInterval(interval);
      clearTimeout(timeout);
      controller.abort();
    }
    return stopPolling;
  }, [reportId, recommendationsUntil]);

  async function scanAgain(url: string) {
    setRefreshing(true);
    setRefreshError("");
    try {
      const result = await startScan(url, true);
      const path = scanReportPath(result);
      if (result.scan_id === reportId) router.replace(path);
      else router.push(path);
    } catch (err) {
      setRefreshError(err instanceof ApiError ? err.message : NETWORK_MESSAGE);
    } finally {
      setRefreshing(false);
    }
  }

  const isFinal = scan !== null && FINAL_STATUSES.has(scan.status);
  const checks = reportChecks(scan);
  const host = scan && URL.canParse(scan.url) ? new URL(scan.url).hostname : undefined;
  const expected = scan ? expectedChecks(scan) : [];
  const returned = expected.filter((name) => checks.get(name)).length;
  const cachedCompletedAt = cached && (scan?.status === "done" || scan?.status === "partial") ? scan.completed_at : null;

  return (
    <article className="mx-auto max-w-[56rem]">
      <h1 className="sr-only">{host ? `Scan report for ${host}` : "Scan report"}</h1>
      <nav aria-label="Scan navigation" className="mb-2">
        <Link href="/" className="site-link inline-flex min-h-11 items-center font-semibold">Scan another site</Link>
      </nav>
      {scan && isFinal ? (
        <ScoreSummary score={scan.score} checks={scan.checks} expectedChecks={scan.expected_checks} host={host}
          issuedAt={scan.completed_at} scanId={scan.scan_id} stamp={stamp}>
          <CopyReportLink id={reportId} />
        </ScoreSummary>
      ) : (
        <GradePlacard host={host} status={scan ? "Grading…" : error ? "Grade unavailable" : "Loading report…"}>
          <div className="min-h-11" aria-hidden="true" />
        </GradePlacard>
      )}

      <div className="mt-3" role="status">
        {scan && STATUS_TEXT[scan.status]}
        {scan && !isFinal && (
          <span className="sr-only"> {returned} of {expected.length} expected checks returned.</span>
        )}
        {isFinal && stamp && scan.score?.grade && <span className="sr-only"> Grade {scan.score.grade} issued.</span>}
      </div>
      {error && (
        <div className="my-4 bg-surface p-4">
          <p role="alert">{ERROR_TEXT[error]}</p>
          {error === "missing" ? (
            <Link href="/" className="site-link inline-flex min-h-11 items-center">Go to the scan form</Link>
          ) : (
            <button type="button" className="secondary-button mt-2" onClick={() => { setError(null); setAttempt(attempt + 1); }}>
              Try again
            </button>
          )}
        </div>
      )}
      {scan && cachedCompletedAt && (
        <CachedReportBanner completedAt={cachedCompletedAt} freshDenied={freshDenied}
          busy={refreshing} onScanAgain={() => void scanAgain(scan.url)} />
      )}
      {scan && !cachedCompletedAt && (scan.status === "partial" || scan.status === "failed") && (
        <button type="button" className="secondary-button mt-3" disabled={refreshing} onClick={() => void scanAgain(scan.url)}>
          {refreshing ? "Scanning…" : "Scan again"}
        </button>
      )}
      {refreshError && <p role="alert" className="mt-2 text-critical">{refreshError}</p>}
      {scan && <BotProtectionNotice checks={scan.checks} />}
      <BrowserSkipped skipped={scan?.browser_skipped} />
      {scan && !isFinal && (
        <InspectionChecklist names={expected} checks={checks} />
      )}
      {scan && isFinal && scan.status !== "failed" && <RecommendedFixes scan={scan} />}

      {Array.from(checks, ([name, check]) => name === "screenshot" && check?.status === "ok" && scan ? (
        <ScreenshotSection key={name} check={check} url={scan.url} />
      ) : (
        <CheckSection
          key={name}
          name={name}
          check={check}
          isFinal={isFinal}
          score={name === "perf" ? scan?.score?.checks.perf ?? observedPerformance(check)
            : name === "headers" || name === "dns_tls" ? scan?.score?.checks[name] ?? null : undefined}
        />
      ))}
    </article>
  );
}

function CopyReportLink({ id }: { id: string }) {
  const [copied, setCopied] = useState(false);
  const [fallback, setFallback] = useState("");

  async function copy() {
    const url = new URL(`/scan/${encodeURIComponent(id)}`, window.location.origin).href;
    try {
      await navigator.clipboard.writeText(url);
      setFallback("");
      setCopied(true);
    } catch {
      setCopied(false);
      setFallback(url);
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-x-3 text-ink sm:justify-end">
      <button type="button" onClick={() => void copy()} className="secondary-button">Copy link</button>
      <p role="status" className="text-meta text-muted">
        {copied ? "Link copied." : fallback ? "Couldn’t copy the link. Copy it from this field." : ""}
      </p>
      {fallback && (
        <div className="w-full">
          <label htmlFor="report-link" className="block text-meta font-semibold">Report link</label>
          <input id="report-link" className="min-h-11 w-full rounded-[6px] border border-muted px-3"
            readOnly value={fallback} onFocus={(event) => event.currentTarget.select()} />
        </div>
      )}
    </div>
  );
}

function InspectionChecklist({ names, checks }: {
  names: readonly string[];
  checks: Map<string, CheckResult | undefined>;
}) {
  return (
    <section aria-labelledby="inspection-checklist" className="mt-8 bg-surface p-4 sm:p-6">
      <h2 id="inspection-checklist" className="text-section font-semibold tracking-tight">Inspection checklist</h2>
      <ul className="mt-3 grid gap-3 sm:grid-cols-2">
        {names.map((name) => {
          const result = checks.get(name);
          const mark = !result ? "○" : result.status === "ok" ? "✓" : "×";
          const color = !result ? "text-muted" : result.status === "ok" ? "text-pass" : "text-warning";
          return (
            <li key={name} data-check={name} className="flex items-start gap-3">
              <span aria-hidden="true" className={`w-4 shrink-0 font-semibold ${color}`}>{mark}</span>
              <div>
                <p className="font-semibold wrap-anywhere">{CHECK_NAMES[name] ?? name}</p>
                <p className="text-meta text-muted">{result ? CHECK_STATUS[result.status] : "Waiting for result"}</p>
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function observedPerformance(check?: CheckResult): number | null {
  if (check?.status !== "ok" || check.blocked_by_bot_protection) return null;
  const evidence = check.findings?.find(({ id }) => id === "perf.score")?.evidence;
  const match = typeof evidence === "string" ? /^(100|[1-9]?[0-9])\/100(?![\s\S])/.exec(evidence) : null;
  return match ? Number(match[1]) : null;
}

export function CheckSection({ name, check, score, isFinal }: {
  name: string;
  check?: CheckResult;
  score?: number | null;
  isFinal: boolean;
}) {
  const headingId = `check-${name}`;
  // The performance score and image already have dedicated places in the report.
  const findings = check?.findings?.filter(({ id }) => id !== "perf.score" && id !== "screenshot.jpeg") ?? [];
  const counts = groupFindings(findings);
  const passing = counts.find(({ severity }) => severity === "pass")?.findings ?? [];
  const active = counts.filter(({ severity }) => severity !== "pass").flatMap((group) => group.findings);
  const categories = name === "tech" ? groupTechFindings(active) : [{ category: "", findings: active }];
  return (
    <section aria-labelledby={headingId} className="mt-10">
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 id={headingId} className="text-section font-semibold tracking-tight wrap-anywhere">{CHECK_NAMES[name] ?? name}</h2>
        {check && score !== undefined && (score !== null || isFinal) && (
          <p id={name === "perf" ? findingAnchor(name, "perf.score") : undefined} className="text-meta font-semibold tabular-nums">
            {score === null ? "Score not available" : `${score}/100`}
          </p>
        )}
      </div>
      <p className="text-meta text-muted tabular-nums">
        {check ? `${CHECK_STATUS[check.status]} in ${check.duration_ms} ms` : "Not available"}
      </p>
      {check?.error && <p className="mt-2 max-w-[65ch] text-critical wrap-anywhere">{check.error}</p>}
      {check && counts.length === 0 && !check.error && <p className="mt-2 text-muted">No findings.</p>}
      {counts.length > 0 && (
        <div className="mt-4 grid gap-4 sm:grid-cols-[9rem_minmax(0,1fr)] sm:gap-7">
          <ul aria-label="Severity counts" className="flex flex-wrap self-start gap-x-4 gap-y-1 sm:flex-col">
            {counts.map(({ severity, findings }) => (
              <li key={severity} className="flex items-center gap-2 text-meta tabular-nums">
                <SeverityLabel severity={severity} /> {findings.length}
              </li>
            ))}
          </ul>
          <div className="min-w-0 space-y-5">
            {categories.filter(({ findings }) => findings.length > 0).map(({ category, findings }) => (
              <div key={category}>
                {category && <h3 className="mb-2 text-label font-semibold tracking-tight">{category}</h3>}
                <FindingRows name={name} findings={findings} />
              </div>
            ))}
            {passing.length > 0 && (
              <details className="group">
                <summary className="flex min-h-11 cursor-pointer list-none items-center gap-2 font-semibold">
                  <span aria-hidden="true" className="group-open:hidden">+</span>
                  <span aria-hidden="true" className="hidden group-open:inline">−</span>
                  <span className="group-open:hidden">Show {passing.length} passing {passing.length === 1 ? "finding" : "findings"}</span>
                  <span className="hidden group-open:inline">Hide {passing.length} passing {passing.length === 1 ? "finding" : "findings"}</span>
                </summary>
                <FindingRows name={name} findings={passing} />
              </details>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

function FindingRows({ name, findings }: { name: string; findings: NonNullable<CheckResult["findings"]> }) {
  return (
    <ul className="space-y-4">
      {findings.map((finding) => {
        const evidence = evidenceText(finding.evidence);
        return (
          <li key={finding.id} id={findingAnchor(name, finding.id)} className="scroll-mt-4">
            <div className="flex flex-wrap items-baseline gap-x-3">
              <SeverityLabel severity={finding.severity} />
              <p className="font-semibold wrap-anywhere">{finding.title}</p>
            </div>
            {evidence && (
              <pre className="mt-2 max-w-full bg-surface p-3 font-mono text-meta whitespace-pre-wrap text-ink wrap-anywhere">{evidence}</pre>
            )}
          </li>
        );
      })}
    </ul>
  );
}
