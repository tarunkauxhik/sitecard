import { expectedChecks, type Scan, type ScanScore } from "../../../lib/api";
import { CHECK_NAMES } from "../../../lib/findings";
import { GradePlacard } from "../../report-parts";

const SCORED_CHECKS = ["headers", "dns_tls", "perf"] as const;

export function ScoreSummary({ score, expectedChecks: expected, host, issuedAt, scanId, stamp }: {
  score: ScanScore | null;
  expectedChecks?: string[];
  host?: string;
  issuedAt?: string | null;
  scanId?: string;
  stamp?: boolean;
}) {
  const grade = score?.grade;
  const overall = score?.overall;
  const scoredChecks = SCORED_CHECKS.filter((check) => expected?.includes(check)
    ?? (check !== "perf" || score?.checks.perf != null));
  const scoreCount = scoredChecks.filter((check) => score?.checks[check] != null).length;
  return (
    <GradePlacard grade={grade} score={overall} host={host} issuedAt={grade ? issuedAt : null} scanId={scanId}
      stamp={stamp} context={grade && scoreCount < scoredChecks.length ? `Based on ${scoreCount} of ${scoredChecks.length} scored checks` : undefined} />
  );
}

export function reportStatus(scan: Scan): string {
  const { status, checks, score } = scan;
  if (status === "queued") return "Queued. Waiting for a worker.";
  if (status === "running") {
    const expected = expectedChecks(scan);
    const returned = expected.filter((name) => checks.some((check) => check.check === name)).length;
    return `Scanning… ${returned} of ${expected.length} checks returned.`;
  }
  if (status === "failed") return "No checks finished successfully. Scan again to retry.";

  const lead = status === "done" ? "All checks finished" : "Some checks couldn’t finish";
  if (!score?.grade) {
    const blocked = SCORED_CHECKS.some((key) => checks.some((check) => check.check === key && check.blocked_by_bot_protection));
    return `${lead}: ${blocked ? "bot protection blocked scoring" : "no scored checks finished successfully"}.`;
  }

  const reasons: string[] = [];
  let previous: "critical" | "warning" | undefined;
  for (const key of SCORED_CHECKS) {
    // Older scores could be capped by a failed TLS check, even with no TLS score.
    if ((score.version >= 2 || key === "perf") && score.checks[key] == null) continue;
    const check = checks.find((result) => result.check === key);
    if (!check || check.blocked_by_bot_protection) continue;
    const critical = check.findings?.filter(({ severity }) => severity === "critical").length ?? 0;
    const warnings = score.checks[key] === null ? 0 : (check.findings?.filter(({ severity }) => severity === "warning").length ?? 0);
    if (critical === 0 && warnings === 0) continue;
    const kind = critical > 0 ? "critical" : "warning";
    const count = critical || warnings;
    const label = kind === "critical" ? "critical finding" : "warning";
    reasons.push(`${count}${kind === previous ? "" : ` ${label}${count === 1 ? "" : "s"}`} in ${CHECK_NAMES[key]}`);
    previous = kind;
  }

  const detail = reasons.length ? `: ${reasons.join(", ")}` : "";
  const cap = score.grade === "C" && score.overall != null && score.overall >= 80 ? " Grade capped at C." : "";
  return `${lead}${detail}.${cap}`;
}
