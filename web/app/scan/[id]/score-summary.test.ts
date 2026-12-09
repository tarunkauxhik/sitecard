import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { CheckResult, Scan, ScanScore } from "../../../lib/api";
import { reportStatus, ScoreSummary } from "./score-summary";

const warning = { id: "missing", severity: "warning", title: "Missing header" } as const;
const critical = { id: "invalid", severity: "critical", title: "Invalid certificate" } as const;
const headers: CheckResult = {
  check: "headers", status: "ok", duration_ms: 10, error: "",
  findings: [warning, { ...warning, id: "other-missing" }],
};
const score: ScanScore = { grade: "C", overall: 70, version: 1, checks: { headers: 70, dns_tls: null } };

function render(score: ScanScore | null, expectedChecks?: string[]) {
  return renderToStaticMarkup(createElement(ScoreSummary, { score, expectedChecks }));
}

function status(score: ScanScore | null, checks: CheckResult[], status: Scan["status"] = "done") {
  return reportStatus({ scan_id: "scan", url: "https://example.com", requested_at: "", completed_at: null, score, checks, status });
}

describe("ScoreSummary", () => {
  it("renders the grade and overall score without repeating the findings", () => {
    const html = render(score);
    expect(html).toContain("Site grade");
    expect(html).toMatch(/Grade <\/span>C<\/p>/);
    expect(html).toContain("70/100");
    expect(html).not.toContain("warnings");
  });

  it("rounds a three-check average down so the score stays inside the grade's band", () => {
    const html = render({ ...score, grade: "D", overall: 69.66666666666667, version: 2, checks: { headers: 40, dns_tls: 70, perf: 99 } });
    expect(html).toContain("69/100");
    expect(html).not.toContain("69.6");
  });

  it("labels a grade based on two of three scores", () => {
    const partial = { ...score, version: 2, checks: { headers: 70, dns_tls: 70, perf: null } };
    const html = render(partial, ["headers", "dns_tls", "tech", "perf", "screenshot"]);
    expect(html).toContain("Based on 2 of 3 scored checks");
    expect(render(partial, ["headers", "dns_tls", "tech"])).not.toContain("Based on");
  });

  it("shows unavailable when the scan has no report or no scored checks", () => {
    const noScores = { ...score, grade: null, overall: null, checks: { headers: null, dns_tls: null } };
    expect(render(null)).toContain("Grade unavailable");
    expect(render(noScores)).toContain("Grade unavailable");
  });
});

describe("report status", () => {
  it("uses the scored findings in the completion line", () => {
    expect(status(score, [headers, { ...headers, check: "tech", findings: [critical] }]))
      .toBe("All checks finished: 2 warnings in Security headers.");
  });

  it("explains a critical grade cap even when the failed check has no score", () => {
    const text = status({ ...score, overall: 100, checks: { headers: 100, dns_tls: null } }, [
      { ...headers, findings: [] },
      { ...headers, check: "dns_tls", status: "failed", findings: [critical] },
    ], "partial");
    expect(text).toBe("Some checks couldn’t finish: 1 critical finding in SSL & DNS. Grade capped at C.");
  });

  it("explains why there is no grade if no scores are available", () => {
    expect(status(null, [headers], "partial")).toBe("Some checks couldn’t finish: no scored checks finished successfully.");
  });

  it("explains that bot protection prevented a grade", () => {
    const noScores = { ...score, version: 2, grade: null, overall: null, checks: { headers: null, dns_tls: null } };
    const text = status(noScores, [{ ...headers, status: "blocked", blocked_by_bot_protection: true }], "partial");
    expect(text).toBe("Some checks couldn’t finish: bot protection blocked scoring.");
  });
});
