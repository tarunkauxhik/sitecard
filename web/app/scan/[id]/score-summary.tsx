import type { CheckResult, ScanScore } from "../../../lib/api";

export const SCORED_CHECK_NAMES = {
  headers: "Security headers",
  dns_tls: "SSL & DNS",
  perf: "Performance",
} as const;

type ScoredCheck = keyof typeof SCORED_CHECK_NAMES;
const SCORED_CHECKS = Object.keys(SCORED_CHECK_NAMES) as ScoredCheck[];

export function ScoreSummary({ score, checks, expectedChecks }: {
  score: ScanScore | null;
  checks: CheckResult[];
  expectedChecks?: string[];
}) {
  const grade = score?.grade;
  const overall = score?.overall;
  const scoredChecks = SCORED_CHECKS.filter((check) => expectedChecks?.includes(check)
    ?? (check !== "perf" || score?.checks.perf != null));
  const scoreCount = scoredChecks.filter((check) => score?.checks[check] != null).length;
  let explanation = "";

  if (score && grade) {
    const reasons: string[] = [];
    for (const key of SCORED_CHECKS) {
      if ((score.version >= 2 || key === "perf") && score.checks[key] == null) continue;
      const check = checks.find((check) => check.check === key);
      if (check?.blocked_by_bot_protection) continue;
      const findings = check?.findings ?? [];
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
  } else if (checks.some((check) => check.blocked_by_bot_protection && (check.check === "headers" || check.check === "perf"))) {
    explanation = "Bot protection blocked scoring.";
  } else if (score) {
    explanation = "No scored checks finished successfully.";
  }

  return (
    <section aria-labelledby="site-grade" className="border-t border-ink py-3">
      <h2 id="site-grade" className="text-sm font-medium">Site grade</h2>
      {grade && overall != null ? (
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
          <p className="font-mono text-6xl leading-none font-semibold sm:text-7xl">{grade}</p>
          {/* Grades compare the unrounded average with >=, so rounding down never shows a score above the grade's band. */}
          <p className="font-mono text-2xl font-medium tabular-nums">{Math.floor(overall)}/100</p>
          {scoreCount < scoredChecks.length && (
            <p className="text-sm text-muted">Based on {scoreCount} of {scoredChecks.length} scored checks</p>
          )}
        </div>
      ) : (
        <p className="mt-1 font-medium">Not available</p>
      )}
      {explanation && <p className="mt-2 text-sm text-pretty text-muted">{explanation}</p>}
      {score?.checks.perf != null && (
        <p className="mt-1 text-sm text-muted">Performance <span className="font-mono tabular-nums">{score.checks.perf}/100</span></p>
      )}
    </section>
  );
}
