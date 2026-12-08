import type { CheckResult, ScanScore } from "../../../lib/api";

export const SCORED_CHECK_NAMES = {
  headers: "Security headers",
  dns_tls: "SSL & DNS",
} as const;

export function ScoreSummary({ score, checks }: { score: ScanScore | null; checks: CheckResult[] }) {
  const grade = score?.grade;
  const overall = score?.overall;
  let explanation = "";

  if (score && grade) {
    const reasons: string[] = [];
    for (const key of ["headers", "dns_tls"] as const) {
      const findings = checks.find((check) => check.check === key)?.findings ?? [];
      const critical = findings.filter((finding) => finding.severity === "critical").length;
      const warnings = findings.filter((finding) => finding.severity === "warning").length;
      if (critical > 0) {
        reasons.push(`${critical} critical ${critical === 1 ? "finding" : "findings"} in ${SCORED_CHECK_NAMES[key]}`);
      } else if (warnings > 0 && score.checks[key] !== null) {
        reasons.push(`${warnings} ${warnings === 1 ? "warning" : "warnings"} in ${SCORED_CHECK_NAMES[key]}`);
      }
    }
    explanation = reasons.length ? `${reasons.join(" · ")}.` : "No critical findings or warnings in scored checks.";
    if (grade === "C" && overall != null && overall >= 80) explanation += " Grade capped at C.";
  } else if (score) {
    explanation = "No scored checks finished successfully.";
  }

  return (
    <section aria-labelledby="site-grade" className="border-t border-ink py-3">
      <h2 id="site-grade" className="text-sm font-medium">Site grade</h2>
      {grade && overall != null ? (
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
          <p className="font-mono text-6xl leading-none font-semibold sm:text-7xl">{grade}</p>
          <p className="font-mono text-2xl font-medium tabular-nums">{overall}/100</p>
        </div>
      ) : (
        <p className="mt-1 font-medium">Not available</p>
      )}
      {explanation && <p className="mt-2 text-sm text-pretty text-muted">{explanation}</p>}
    </section>
  );
}
