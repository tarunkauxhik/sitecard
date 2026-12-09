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
    expect(renderToStaticMarkup(createElement(CheckSection, { ...props, isFinal: false }))).not.toContain("Not available");
    expect(renderToStaticMarkup(createElement(CheckSection, { ...props, isFinal: true }))).toContain("Not available");
  });

  it("shows a known score while the scan is running", () => {
    const html = renderToStaticMarkup(createElement(CheckSection, { name: check.check, check, score: 80, isFinal: false }));
    expect(html).toContain("80/100");
  });
});
