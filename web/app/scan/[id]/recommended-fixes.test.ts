import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import type { AIReport, Scan } from "../../../lib/api";
import { RecommendedFixes } from "./recommended-fixes";

const now = new Date("2026-12-09T12:00:00Z").getTime();
const scan: Scan = {
  scan_id: "scan", url: "https://example.com", status: "done",
  requested_at: new Date(now - 30_000).toISOString(), completed_at: new Date(now).toISOString(), score: null,
  checks: [{
    check: "headers", status: "ok", duration_ms: 100, error: "",
    findings: [{ id: "headers.hsts_missing", severity: "warning", title: "HSTS is missing" }],
  }],
};
const report: AIReport = {
  summary: "<strong>Review the findings</strong>",
  source: "llm",
  fixes: [{
    finding_id: "headers.hsts_missing", effort: "low", title: "<b>Set HSTS</b>",
    why: "<i>It helps browsers use HTTPS.</i>",
    how: '<img src="bad"> **Set the header.**',
  }],
};

function render(ai: Scan["ai"], completedAt = now, at = now) {
  const clock = vi.spyOn(Date, "now").mockReturnValue(at);
  try {
    return renderToStaticMarkup(createElement(RecommendedFixes, {
      scan: { ...scan, ai, completed_at: new Date(completedAt).toISOString() },
    }));
  } finally {
    clock.mockRestore();
  }
}

describe("recommended fixes", () => {
  it("renders report fields as text and links the fix to its finding", () => {
    const html = render(report);
    expect(html).toContain("Fix these first");
    expect(html).toContain("&lt;strong&gt;Review the findings&lt;/strong&gt;");
    expect(html).toContain("&lt;b&gt;Set HSTS&lt;/b&gt;");
    expect(html).toContain("&lt;i&gt;It helps browsers use HTTPS.&lt;/i&gt;");
    expect(html).toContain("&lt;img src=&quot;bad&quot;&gt; **Set the header.**");
    expect(html).not.toMatch(/<img\b|<strong>Review/);
    expect(html).toContain('href="#finding-headers-headers.hsts_missing"');
    expect(html).toContain("Low effort");
  });

  it("only links HTTPS URLs on the four documentation hosts", () => {
    const allowed = ["https://developer.mozilla.org/docs", "https://web.dev/learn", "https://owasp.org/docs", "https://letsencrypt.org/docs"];
    const blocked = ["http://web.dev/learn", "//web.dev/learn", "https://web.dev.example.com/docs",
      "https://web.dev@example.com/docs", "https://user@web.dev/docs", "https://web.dev:8443/docs",
      "https://example.com/docs", "javascript:example"];
    const html = render({ ...report, summary: [...allowed, ...blocked].join(" ") });
    for (const url of allowed) expect(html).toContain('href="' + url + '"');
    for (const url of blocked) {
      expect(html).toContain(url);
      expect(html).not.toContain('href="' + url + '"');
    }
  });

  it("leads with the first fix when a stored report opens with an absence of critical findings", () => {
    const html = render({ ...report, summary: "No critical findings require remediation." });
    expect(html).toContain("&lt;b&gt;Set HSTS&lt;/b&gt;.</p>");
    expect(html).not.toContain("No critical findings");
  });

  it.each([
    ["llm", "AI-generated, check before applying"],
    ["cache", "AI-generated, check before applying"],
    ["fallback", "Standard recommendations"],
  ] as const)("labels %s recommendations", (source, text) => {
    expect(render({ ...report, source })).toContain(text);
  });

  it("shows pending only for recent, explicitly pending reports", () => {
    expect(render(null, now, now + 44_999)).toContain("Writing recommendations…");
    expect(render(null, now, now + 45_000)).toContain("Recommendations aren’t available.");
    expect(render(null, now + 1000)).toContain("Writing recommendations…");
    expect(render(undefined)).not.toContain("Writing recommendations…");
    expect(render(report, now, now + 45_000)).toContain("Fix these first");
  });
});
