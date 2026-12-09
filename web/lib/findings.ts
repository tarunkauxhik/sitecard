import type { Finding, Severity } from "./api";

export const SEVERITIES: readonly Severity[] = ["critical", "warning", "info", "pass"];

export const CHECK_NAMES: Readonly<Record<string, string>> = {
  headers: "Security headers", dns_tls: "SSL & DNS", tech: "Tech stack", perf: "Performance", screenshot: "Screenshot",
};

export function findingAnchor(check: string, id: string): string {
  return "finding-" + check + "-" + id;
}

export type FindingGroup = { severity: Severity; findings: Finding[] };

// groupFindings returns non-empty groups in severity order, keeping the api's order
// inside each group. Findings with an unknown severity are dropped rather than
// shown under a wrong label.
export function groupFindings(findings: readonly Finding[] | null | undefined): FindingGroup[] {
  return SEVERITIES.map((severity) => ({
    severity,
    findings: (findings ?? []).filter((f) => f.severity === severity),
  })).filter((g) => g.findings.length > 0);
}

export function groupTechFindings(findings: readonly Finding[] | null | undefined) {
  const groups = new Map<string, Finding[]>();
  for (const finding of findings ?? []) {
    const separator = finding.title.indexOf(": ");
    const category = separator === -1 ? "" : finding.title.slice(0, separator);
    const group = groups.get(category);
    if (group) group.push(finding);
    else groups.set(category, [finding]);
  }
  return Array.from(groups, ([category, findings]) => ({ category, findings }));
}

// evidenceText renders evidence as plain text; React escapes it, so it can never become HTML.
export function evidenceText(evidence: unknown): string {
  if (evidence === undefined || evidence === null) return "";
  if (typeof evidence === "string") return evidence;
  return JSON.stringify(evidence, null, 2);
}
