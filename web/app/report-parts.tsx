import type { ReactNode } from "react";
import type { ScanScore, Severity } from "../lib/api";

const severityStyle = {
  critical: { label: "Critical", color: "text-critical" },
  warning: { label: "Warning", color: "text-warning" },
  info: { label: "Info", color: "text-info" },
  pass: { label: "Pass", color: "text-pass" },
};

export function SeverityLabel({ severity }: { severity: Severity }) {
  const { label, color } = severityStyle[severity];
  return (
    <span className={`inline-flex items-center gap-2 text-meta font-semibold ${color}`}>
      <svg aria-hidden="true" viewBox="0 0 16 16" className="size-4 shrink-0" fill="none"
        stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">
        {severity === "critical" && <path d="M5 1.5h6l3.5 3.5v6L11 14.5H5L1.5 11V5z" />}
        {severity === "warning" && <path d="M8 1.8 14.4 13H1.6z" />}
        {severity === "info" && <circle cx="8" cy="8" r="5.8" />}
        {severity === "pass" && <path d="m2.6 8.3 3.4 3.4 7.4-7.4" />}
      </svg>
      {label}
    </span>
  );
}

const gradeColors = { A: "text-pass", B: "text-pass", C: "text-warning", D: "text-critical", F: "text-critical" };
const issueDate = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });

export function GradePlacard({ grade, score, host, issuedAt, scanId, context, status, stamp, children }: {
  grade?: ScanScore["grade"];
  score?: number | null;
  host?: string;
  issuedAt?: string | null;
  scanId?: string;
  context?: string;
  status?: string;
  stamp?: boolean;
  children?: ReactNode;
}) {
  const issued = grade != null && score != null;
  const gradeColor = issued ? gradeColors[grade] : "text-muted";
  return (
    <div className={`rounded-[8px] border-2 px-4 py-5 sm:px-6 ${gradeColor}${stamp && issued ? " placard-stamp" : ""}`}>
      <div className="grid min-h-36 grid-cols-[3.5rem_minmax(0,1fr)] items-center gap-4 sm:grid-cols-[5.25rem_minmax(0,1fr)] sm:gap-6">
        {issued ? (
          <p className="text-grade leading-none font-extrabold tracking-tight sm:text-grade-wide">
            <span className="sr-only">Grade </span>{grade}
          </p>
        ) : (
          <span aria-hidden="true" className="h-0.5 w-7 bg-current" />
        )}
        <div className="min-w-0 text-ink">
          <p className="text-meta font-semibold text-muted">Site grade</p>
          <p className="text-section leading-tight font-extrabold tabular-nums">
            {issued ? `${Math.floor(score)}/100` : status ?? "Grade unavailable"}
          </p>
          {context && <p className="text-meta text-muted">{context}</p>}
          {host && <p className="mt-2 font-semibold wrap-anywhere">{host}</p>}
          {issuedAt && (
            <>
              <p className="text-meta text-muted">Issued <time dateTime={issuedAt}>{issueDate.format(new Date(issuedAt))}</time></p>
              {scanId && <p className="text-meta text-muted tabular-nums">Report {scanId.slice(0, 8)}</p>}
            </>
          )}
        </div>
      </div>
      {children}
    </div>
  );
}
