import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import type { CheckResult } from "../../../lib/api";
import { BotProtectionNotice } from "./bot-protection";

const blocked: CheckResult = {
  check: "headers", status: "blocked", duration_ms: 10, error: "", blocked_by_bot_protection: true,
  findings: [{ id: "bot_protection.blocked", severity: "warning", title: "Bot protection blocked the scan (Cloudflare)", evidence: "Cloudflare" }],
};

function render(checks: CheckResult[]) {
  return renderToStaticMarkup(createElement(BotProtectionNotice, { checks }));
}

it("shows one vendor notice for fast or browser-only detection", () => {
  const browser = { ...blocked, check: "perf" };
  for (const checks of [[blocked, browser], [browser]]) {
    const html = render(checks);
    expect(html.match(/This site blocks automated scans/g)).toHaveLength(1);
    expect(html).toContain("This site blocks automated scans (Cloudflare). Results below may describe the protection page, not the site.");
  }
});

it("keeps legacy blocked or failed checks without a bot protection flag quiet", () => {
  expect(render([{ ...blocked, blocked_by_bot_protection: undefined }])).toBe("");
});
