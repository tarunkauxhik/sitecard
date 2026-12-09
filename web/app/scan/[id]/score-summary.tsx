import type { ReactNode } from "react";
import type { CheckResult, ScanScore } from "../../../lib/api";
import { CHECK_NAMES } from "../../../lib/findings";
import { GradePlacard } from "../../report-parts";

const SCORED_CHECKS = ["headers", "dns_tls", "perf"] as const;

export function ScoreSummary({ score, checks, expectedChecks, host, issuedAt, scanId, stamp, children }: {
  score: ScanScore | null;
  checks: CheckResult[];
  expectedChecks?: string[];
  host?: string;
  issuedAt?: string | null;
  scanId?: string;
  stamp?: boolean;
  children?: ReactNode;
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
        reasons.push(`${critical} critical ${critical === 1 ? "finding" : "findings"} in ${CHECK_NAMES[key]}`);
      } else if (warnings > 0 && score.checks[key] !== null) {
        reasons.push(`${warnings} ${warnings === 1 ? "warning" : "warnings"} in ${CHECK_NAMES[key]}`);
      }
    }
    explanation = reasons.length ? `${reasons.join(". ")}.` : "No critical findings or warnings in scored checks.";
    if (grade === "C" && overall != null && overall >= 80) explanation += " Grade capped at C.";
  } else if (checks.some((check) => check.blocked_by_bot_protection && (check.check === "headers" || check.check === "perf"))) {
    explanation = "Bot protection blocked scoring.";
  } else {
    explanation = "No scored checks finished successfully.";
  }

  return (
    <>
      <GradePlacard grade={grade} score={overall} host={host} issuedAt={grade ? issuedAt : null} scanId={scanId}
        stamp={stamp} context={grade && scoreCount < scoredChecks.length ? `Based on ${scoreCount} of ${scoredChecks.length} scored checks` : undefined}>
        {children}
      </GradePlacard>
      {explanation && <p className="mt-3 text-meta text-pretty text-muted">{explanation}</p>}
    </>
  );
}
