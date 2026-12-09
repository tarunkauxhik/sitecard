"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { aiPendingUntil, AI_WAIT_MS, ApiError, type CheckResult, FINAL_STATUSES, getScan, NETWORK_MESSAGE, reportChecks, type Scan, scanReportPath, type ScanStatus, startScan } from "../../../lib/api";
import { evidenceText, findingAnchor, groupFindings, groupTechFindings } from "../../../lib/findings";
import { watchScan } from "../../../lib/scan-progress";
import { BrowserSkipped, ScreenshotSection } from "./browser-checks";
import { BotProtectionNotice } from "./bot-protection";
import { CachedReportBanner } from "./cached-report";
import { RecommendedFixes } from "./recommended-fixes";
import { SCORED_CHECK_NAMES, ScoreSummary } from "./score-summary";

const STATUS_TEXT: Record<ScanStatus, string> = {
  queued: "Queued. Waiting for a worker.",
  running: "Running.",
  done: "Done. All checks finished.",
  partial: "Partial. Some checks could not finish.",
  failed: "Failed. No check finished.",
};

const CHECK_NAMES: Record<string, string> = {
  ...SCORED_CHECK_NAMES,
  tech: "Tech stack",
  screenshot: "Screenshot",
};

const CHECK_STATUS: Record<CheckResult["status"], string> = {
  ok: "Finished",
  failed: "Failed",
  timeout: "Timed out",
  blocked: "Blocked",
};

const SEVERITY_STYLE = {
  critical: { label: "Critical", className: "text-critical" },
  warning: { label: "Warning", className: "text-warning" },
  info: { label: "Info", className: "text-muted" },
  pass: { label: "Pass", className: "text-pass" },
} as const;

const AI_POLL_INTERVAL_MS = 3_000;

export function ScanReport({ id, cached, freshDenied }: { id: string; cached: boolean; freshDenied: boolean }) {
  const router = useRouter();
  const [scan, setScan] = useState<Scan | null>(null);
  const [error, setError] = useState("");
  const [gaveUp, setGaveUp] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState("");

  useEffect(() => {
    function accept(next: Scan) {
      setScan(next);
      setError("");
    }
    if (!cached) return watchScan(id, accept, setError, () => setGaveUp(true));
    const controller = new AbortController();
    getScan(id, controller.signal).then((next) => {
      if (!controller.signal.aborted) accept(next);
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(err instanceof ApiError ? err.message : NETWORK_MESSAGE);
    });
    return () => controller.abort();
  }, [id, cached]);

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
      if (result.scan_id === id) router.replace(path);
      else router.push(path);
    } catch (err) {
      setRefreshError(err instanceof ApiError ? err.message : NETWORK_MESSAGE);
    } finally {
      setRefreshing(false);
    }
  }

  const isFinal = scan !== null && FINAL_STATUSES.has(scan.status);
  const checks = reportChecks(scan);

  return (
    <>
      <p>
        <Link href="/" className="inline-flex min-h-11 items-center underline underline-offset-4">
          Scan another site
        </Link>
      </p>
      <h1 className="mt-2 text-2xl font-semibold tracking-tight break-all sm:text-3xl">
        {scan ? scan.url : "Scan report"}
      </h1>

      {cached && scan?.completed_at && (scan.status === "done" || scan.status === "partial") && (
        <CachedReportBanner completedAt={scan.completed_at} busy={refreshing} freshDenied={freshDenied} onScanAgain={() => void scanAgain(scan.url)} />
      )}
      {refreshError && <p role="alert" className="text-critical">{refreshError}</p>}
      {scan && <RecommendedFixes scan={scan} />}

      <div aria-live="polite" className="mt-4 space-y-2">
        {scan && <BotProtectionNotice checks={scan.checks} />}
        {scan && (scan.score || isFinal) && <ScoreSummary score={scan.score} checks={scan.checks} expectedChecks={scan.expected_checks} />}
        {scan && (
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 border-y border-rule py-3 text-sm">
            <dt className="text-muted">Status</dt>
            <dd className="font-medium">{STATUS_TEXT[scan.status] ?? scan.status}</dd>
            <dt className="text-muted">Requested</dt>
            <dd>
              <time dateTime={scan.requested_at}>{new Date(scan.requested_at).toLocaleString()}</time>
            </dd>
            {scan.completed_at && (
              <>
                <dt className="text-muted">Completed</dt>
                <dd>
                  <time dateTime={scan.completed_at}>{new Date(scan.completed_at).toLocaleString()}</time>
                </dd>
              </>
            )}
          </dl>
        )}
        {!scan && !error && <p className="text-muted">Loading scan…</p>}
        <BrowserSkipped skipped={scan?.browser_skipped} />
        {error && <p className="text-critical">{error}</p>}
        {gaveUp && (
          <p>This scan is taking longer than expected. Reload to check again.</p>
        )}
      </div>

      {scan && checks.size === 0 && !isFinal && !gaveUp && (
        <p className="mt-6 text-muted">Waiting for the first check to report…</p>
      )}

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
    </>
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
  const groups = name === "tech"
    ? groupTechFindings(check?.findings).map(({ category, findings }) => ({ label: category, className: "text-muted", findings }))
    // The score and the image have their own UI, so they are not listed as findings.
    : groupFindings(check?.findings?.filter(({ id }) => id !== "perf.score" && id !== "screenshot.jpeg"))
      .map(({ severity, findings }) => ({ ...SEVERITY_STYLE[severity], findings }));
  return (
    <section aria-labelledby={headingId} className="mt-8 border-t border-ink pt-4">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <div className="flex flex-wrap items-baseline gap-x-3">
          <h2 id={headingId} className="text-xl font-semibold">{CHECK_NAMES[name] ?? name}</h2>
          {check && score !== undefined && (score !== null || isFinal) && (
            <p id={name === "perf" ? findingAnchor(name, "perf.score") : undefined}
              className="font-mono text-sm font-medium tabular-nums">{score === null ? "Not available" : `${score}/100`}</p>
          )}
        </div>
        <p className="font-mono text-sm text-muted tabular-nums">
          {check ? `${CHECK_STATUS[check.status] ?? check.status} · ${check.duration_ms} ms` : "Not available"}
        </p>
      </div>
      {check?.error && <p className="mt-2 text-critical">{check.error}</p>}
      {check && groups.length === 0 && !check.error && <p className="mt-2 text-muted">No findings.</p>}
      {groups.map(({ label, className, findings }) => (
        <div key={label} className="mt-4">
          {label && (
            <h3 className={`font-mono text-sm font-semibold uppercase tracking-wide ${className}`}>
              {label} ({findings.length})
            </h3>
          )}
          <ul className="mt-2 divide-y divide-rule border-y border-rule">
            {findings.map((finding) => {
              const evidence = evidenceText(finding.evidence);
              return (
                <li key={finding.id} id={findingAnchor(name, finding.id)} className="py-3">
                  <p className="font-medium">{finding.title}</p>
                  {evidence && (
                    <pre className="mt-1 font-mono text-sm whitespace-pre-wrap break-words text-muted">{evidence}</pre>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </section>
  );
}
