"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { ApiError, type CheckResult, FINAL_STATUSES, NETWORK_MESSAGE, type Scan, type ScanStatus, getScan } from "@/lib/api";
import { evidenceText, groupFindings, groupTechFindings } from "@/lib/findings";

const POLL_MS = 1000;
const MAX_POLL_MS = 60_000;

const STATUS_TEXT: Record<ScanStatus, string> = {
  queued: "Queued. Waiting for a worker.",
  running: "Running.",
  done: "Done. All checks finished.",
  partial: "Partial. Some checks did not finish in time.",
  failed: "Failed. No check finished.",
};

const CHECK_NAMES: Record<string, string> = {
  headers: "Security headers",
  dns_tls: "SSL & DNS",
  tech: "Tech stack",
  perf: "Performance",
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

export function ScanReport({ id }: { id: string }) {
  const [scan, setScan] = useState<Scan | null>(null);
  const [error, setError] = useState("");
  const [gaveUp, setGaveUp] = useState(false);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const started = Date.now();

    async function poll() {
      try {
        const next = await getScan(id);
        if (stopped) return;
        setScan(next);
        setError("");
        if (FINAL_STATUSES.has(next.status)) return;
      } catch (err) {
        if (stopped) return;
        setError(err instanceof ApiError ? err.message : NETWORK_MESSAGE);
        // A missing or malformed scan ID never starts working, so stop asking.
        if (err instanceof ApiError && (err.code === "not_found" || err.code === "invalid_scan_id")) return;
      }
      if (Date.now() - started >= MAX_POLL_MS) {
        setGaveUp(true);
        return;
      }
      timer = setTimeout(poll, POLL_MS);
    }

    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [id]);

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

      <div aria-live="polite" className="mt-4 space-y-2">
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
        {error && <p className="text-critical">{error}</p>}
        {gaveUp && (
          <p>Still not finished after 60 seconds, so this page stopped checking. Reload to check again.</p>
        )}
      </div>

      {scan && scan.checks.length === 0 && !FINAL_STATUSES.has(scan.status) && !gaveUp && (
        <p className="mt-6 text-muted">Waiting for the first check to report…</p>
      )}

      {scan?.checks.map((check) => <CheckSection key={check.check} check={check} />)}
    </>
  );
}

function CheckSection({ check }: { check: CheckResult }) {
  const headingId = `check-${check.check}`;
  const groups = check.check === "tech"
    ? groupTechFindings(check.findings).map(({ category, findings }) => ({ label: category, className: "text-muted", findings }))
    : groupFindings(check.findings).map(({ severity, findings }) => ({ ...SEVERITY_STYLE[severity], findings }));
  return (
    <section aria-labelledby={headingId} className="mt-8 border-t border-ink pt-4">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <h2 id={headingId} className="text-xl font-semibold">
          {CHECK_NAMES[check.check] ?? check.check}
        </h2>
        <p className="font-mono text-sm text-muted tabular-nums">
          {CHECK_STATUS[check.status] ?? check.status} · {check.duration_ms} ms
        </p>
      </div>
      {check.error && <p className="mt-2 text-critical">{check.error}</p>}
      {groups.length === 0 && !check.error && <p className="mt-2 text-muted">No findings.</p>}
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
                <li key={finding.id} className="py-3">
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
