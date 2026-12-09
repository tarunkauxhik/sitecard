import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { CheckResult } from "../../../lib/api";
import { CheckSection } from "./scan-report";

describe("a finished check on a running report", () => {
  const check: CheckResult = {
    check: "headers", status: "ok", duration_ms: 75, error: "", findings: [],
  };

  it("omits the score placeholder until the scan finishes", () => {
    const props = { name: check.check, check, score: null };
    expect(renderToStaticMarkup(createElement(CheckSection, { ...props, isFinal: false }))).not.toContain("Score not available");
    expect(renderToStaticMarkup(createElement(CheckSection, { ...props, isFinal: true }))).toContain("Score not available");
  });

  it("shows a known score while the scan is running", () => {
    const html = renderToStaticMarkup(createElement(CheckSection, { name: check.check, check, score: 80, isFinal: false }));
    expect(html).toContain("80/100");
  });

  it("shows severity text and evidence, with passing findings closed by default", () => {
    const findings: CheckResult["findings"] = [
      { id: "warning", severity: "warning", title: "Missing header", evidence: "<script>sample</script>" },
      { id: "pass", severity: "pass", title: "Header present" },
    ];
    const html = renderToStaticMarkup(createElement(CheckSection, {
      name: check.check, check: { ...check, findings }, isFinal: true,
    }));
    expect(html).toContain('aria-label="Severity counts"');
    expect(html).toContain("Warning");
    expect(html).toContain("&lt;script&gt;sample&lt;/script&gt;");
    expect(html).toContain("<details class=");
    expect(html).not.toMatch(/<details[^>]+\bopen(?:=|\s|>)/);
    expect(html).toContain("Show 1 passing finding");
  });
});
