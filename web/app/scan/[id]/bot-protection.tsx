import type { CheckResult } from "../../../lib/api";

export function BotProtectionNotice({ checks }: { checks: CheckResult[] }) {
  const finding = checks
    .filter((check) => check.blocked_by_bot_protection)
    .flatMap((check) => check.findings ?? [])
    .find(({ id, evidence }) => id === "bot_protection.blocked" && typeof evidence === "string");
  const vendor = finding?.evidence;
  if (typeof vendor !== "string") return null;

  return (
    <p className="border-l-2 border-warning pl-3 text-sm text-pretty">
      This site blocks automated scans ({vendor}). Results below may describe the protection page, not the site.
    </p>
  );
}
