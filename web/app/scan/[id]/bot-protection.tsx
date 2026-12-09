import type { CheckResult } from "../../../lib/api";
import { CHECK_NAMES } from "../../../lib/findings";

const list = new Intl.ListFormat("en", { type: "conjunction" });

export function BotProtectionNotice({ checks }: { checks: CheckResult[] }) {
  const blocked = checks.filter((check) => check.blocked_by_bot_protection);
  if (blocked.length === 0) return null;
  const vendor = blocked.flatMap((check) => check.findings ?? [])
    .find(({ id, evidence }) => id === "bot_protection.blocked" && typeof evidence === "string")?.evidence;
  const names = list.format(blocked.map(({ check }) => CHECK_NAMES[check] ?? check));
  const scores = blocked.some(({ check }) => check === "headers" || check === "dns_tls" || check === "perf");

  return (
    <p className="mt-5 bg-surface p-4 text-meta text-warning wrap-anywhere">
      Bot protection{typeof vendor === "string" ? ` (${vendor})` : ""} blocked {names}.
      Those results may describe the protection page.{scores && " Scores from blocked checks are excluded."}
    </p>
  );
}
