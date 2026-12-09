import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { CheckResult } from "../../../lib/api";
import { BrowserSkipped, ScreenshotSection } from "./browser-checks";

function screenshot(evidence: unknown) {
  const check: CheckResult = {
    check: "screenshot", status: "ok", error: "", duration_ms: 200,
    findings: [{ id: "screenshot.jpeg", severity: "info", title: "Screenshot", evidence }],
  };
  return renderToStaticMarkup(createElement(ScreenshotSection, { check, url: "https://example.com/path" }));
}

describe("browser checks", () => {
  it("shows a JPEG screenshot with the scanned hostname as alt text", () => {
    const html = screenshot("data:image/jpeg;base64,/9j/4AAQAA==");
    expect(html).toContain("Screenshot</h2>");
    expect(html).toContain('alt="Screenshot of example.com"');
    expect(html).toContain('src="data:image/jpeg;base64,/9j/4AAQAA=="');
  });

  it.each([null, {}, "https://example.com/image.jpeg", "data:image/svg+xml;base64,AAAA",
    "data:image/jpeg;base64,", "data:image/jpeg;base64,AAAA\n", "data:image/jpeg;base64,A=AA",
    'data:image/jpeg;base64,AA"A', "data:image/jpeg;base64,AAAA "])("hides invalid screenshot evidence %s", (evidence) => {
    expect(screenshot(evidence)).toBe("");
  });

  it("shows the busy message only for a skipped scan", () => {
    expect(renderToStaticMarkup(createElement(BrowserSkipped, { skipped: true })))
      .toContain("The browser scanner was busy. Scan again later to check performance.");
    expect(renderToStaticMarkup(createElement(BrowserSkipped, { skipped: false }))).toBe("");
  });
});
