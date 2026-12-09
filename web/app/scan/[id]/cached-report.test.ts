import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CachedReportBanner } from "./cached-report";

describe("CachedReportBanner", () => {
  afterEach(() => vi.useRealTimers());

  it("shows when the report completed and offers to scan again", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-09T10:00:00Z"));
    const html = renderToStaticMarkup(createElement(CachedReportBanner, {
      completedAt: "2026-12-09T09:45:00Z", onScanAgain: () => {},
    }));
    expect(html).toContain("Cached report from");
    expect(html).toContain(">15 minutes ago</time>.");
    expect(html).toContain(">Scan again</button>");
    expect(html).not.toMatch(/bg-surface|primary-button/);
  });

  it("explains the cooldown after a fresh request is denied", () => {
    const html = renderToStaticMarkup(createElement(CachedReportBanner, {
      completedAt: new Date().toISOString(), freshDenied: true, onScanAgain: () => {},
    }));
    expect(html).toContain("You can scan this URL again once every 10 minutes.");
  });
});
