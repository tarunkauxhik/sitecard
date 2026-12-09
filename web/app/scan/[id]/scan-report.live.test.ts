// @vitest-environment jsdom
import { act, createElement, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CheckResult, Scan } from "../../../lib/api";
import { ScanReport } from "./scan-report";

vi.mock("next/navigation", () => ({ useRouter: () => ({}) }));

const running: Scan = {
  scan_id: "test", url: "https://python.org", status: "running", ai: null, checks: [], score: null,
  requested_at: "2026-12-09T12:00:00Z", completed_at: null,
};
const ai: Scan["ai"] = {
  source: "llm", summary: "Start with the security headers.",
  fixes: [{ finding_id: "headers.hsts_missing", title: "Enable HSTS", why: "Protect the first visit.", how: "Set the HSTS header.", effort: "low" }],
};

class FakeEventSource extends EventTarget {
  static latest: FakeEventSource;
  close = vi.fn();

  constructor() {
    super();
    FakeEventSource.latest = this;
  }

  emit(type: string, scan: Scan) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(scan) }));
  }

  serverClose() {
    this.dispatchEvent(new Event("error"));
  }
}

const completedAt = (at: number): Scan => ({ ...running, status: "done", completed_at: new Date(at).toISOString() });
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

describe("recommendations on the scan report", () => {
  let container: HTMLDivElement;
  let root: ReturnType<typeof createRoot>;
  const fetchScan = vi.fn();

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-09T12:00:20Z"));
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("EventSource", FakeEventSource);
    vi.stubGlobal("fetch", fetchScan);
    fetchScan.mockReset();
    container = document.createElement("div");
    document.body.append(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  async function renderReport(cached = false, id = running.scan_id) {
    await act(async () => root.render(createElement(StrictMode, null, createElement(ScanReport, {
      id, cached, freshDenied: false,
    }))));
  }

  it.each([0, 500])("renders fixes after a completed stream closes (clock skew %i ms)", async (skew) => {
    await renderReport();
    const events = FakeEventSource.latest;
    act(() => events.emit("snapshot", running));
    expect(container.textContent).toContain("Scanning…");
    await advance(11_000);

    const complete = completedAt(Date.now() + skew);
    const readyAt = Date.now() + 12_000;
    fetchScan.mockImplementation(async () => Response.json(Date.now() < readyAt ? complete : { ...complete, ai }));
    act(() => {
      events.emit("update", complete);
      events.serverClose();
    });
    expect(container.textContent).toContain("All checks finished");
    await advance(2_999);
    expect(fetchScan).not.toHaveBeenCalled();
    await advance(1);
    expect(fetchScan).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/v1\/scans\/test$/),
      expect.objectContaining({ cache: "no-store" }));

    await advance(9_000);
    expect(container.querySelector("#recommended-fixes")?.textContent).toBe("Fix these first");
    expect(container.textContent).toContain("Enable HSTS");
    expect(fetchScan).toHaveBeenCalledTimes(4);
    await advance(60_000);
    expect(fetchScan).toHaveBeenCalledTimes(4);
  });

  it("stops polling a finished cached report 45 seconds after scan completion", async () => {
    const complete = completedAt(Date.now() - 15_000);
    const requestTimes: number[] = [];
    fetchScan.mockImplementation(async () => {
      requestTimes.push(Date.now());
      return Response.json(complete);
    });
    await renderReport(true, running.scan_id.toUpperCase());
    expect(container.textContent).toContain("Writing recommendations…");
    const initialRequests = requestTimes.length;
    const openedAt = Date.now();
    await advance(29_999);
    expect(container.textContent).toContain("Writing recommendations…");
    expect(requestTimes.slice(initialRequests)).toEqual(Array.from({ length: 9 }, (_, i) => openedAt + (i + 1) * 3000));
    await advance(1);
    expect(container.textContent).not.toContain("Writing recommendations…");
    await advance(60_000);
    expect(fetchScan).toHaveBeenCalledTimes(initialRequests + 9);
  });

  const check = (name: string, status: CheckResult["status"] = "ok"): CheckResult => ({
    check: name, status, duration_ms: 8, error: "", findings: [],
  });
  const id = "12345678-1234-1234-1234-123456789abc";
  const scan = { ...running, scan_id: id, expected_checks: ["headers", "dns_tls", "tech", "perf"] };
  const scored: Scan = {
    ...scan, status: "partial", completed_at: "2026-12-09T12:00:10Z", ai,
    checks: [check("headers"), check("dns_tls"), check("tech", "failed")],
    score: { grade: "C", overall: 76.5, version: 2, checks: { headers: 78, dns_tls: 75, perf: null } },
  };

  it("shows the expected checklist, marks arrivals, and stamps a live partial grade once", async () => {
    await renderReport(false, id);
    const events = FakeEventSource.latest;
    const item = (name: string) => container.querySelector(`[data-check="${name}"]`)?.textContent;
    act(() => events.emit("snapshot", { ...scan, status: "queued" }));
    expect(container.textContent).toContain("Queued. Waiting for a worker.");
    expect(container.textContent).toContain("Grading…");
    expect(item("headers")).toContain("Waiting for result");
    expect(item("perf")).toContain("Waiting for result");

    act(() => events.emit("update", { ...scan, checks: [check("headers"), check("tech", "failed")] }));
    expect(item("headers")).toContain("Finished");
    expect(item("tech")).toContain("Failed");
    expect(item("dns_tls")).toContain("Waiting for result");
    expect(container.querySelector("article > [role='status']")?.textContent).toBe("Scanning… 2 of 4 checks returned.");
    expect(container.querySelector(".placard-stamp")).toBeNull();

    act(() => events.emit("update", scored));
    expect(container.querySelector(".placard-stamp")).toBeTruthy();
    expect(container.textContent).toContain("Based on 2 of 3 scored checks");
    expect(container.textContent).toContain("Report 12345678");
    expect(container.querySelector("[aria-labelledby='check-perf']")?.textContent).toContain("Not available");
    expect(container.textContent).not.toContain("Grading…");
    expect(item("headers")).toBeUndefined();
  });

  it("leaves a failed report unissued and never restamps a report opened after completion", async () => {
    await renderReport();
    act(() => FakeEventSource.latest.emit("snapshot", { ...completedAt(Date.now()), status: "failed" }));
    expect(container.textContent).toContain("Grade unavailable");
    expect(container.querySelector(".placard-stamp")).toBeNull();

    await renderReport(false, id);
    act(() => FakeEventSource.latest.emit("snapshot", scored));
    expect(container.textContent).toContain("Report 12345678");
    expect(container.querySelector(".placard-stamp")).toBeNull();
  });

  it("copies the stable report URL and exposes a selectable field if copying fails", async () => {
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error("Denied"));
    const clipboard = vi.spyOn(window, "navigator", "get").mockReturnValue(Object.assign(Object.create(navigator), {
      clipboard: { writeText },
    }));
    try {
      fetchScan.mockImplementation(async () => Response.json(scored));
      await renderReport(true, id);
      const button = [...container.querySelectorAll("button")].find((node) => node.textContent === "Copy link")!;
      const placard = container.querySelector('section[aria-label="Site grade"]');
      expect(placard).toBeTruthy();
      expect(placard?.querySelector("button, a, input")).toBeNull();
      expect(placard?.nextElementSibling).toBe(button.parentElement);
      const feedback = button.parentElement?.querySelector('[aria-live="polite"]');
      expect(feedback?.textContent).toBe("");
      expect(writeText).not.toHaveBeenCalled();
      await act(async () => button.click());
      const url = new URL(`/scan/${id}`, window.location.origin).href;
      expect(writeText).toHaveBeenCalledWith(url);
      expect(feedback?.textContent).toBe("Link copied.");
      await advance(1_999);
      expect(feedback?.textContent).toBe("Link copied.");
      await act(async () => button.click());
      await advance(1_999);
      expect(feedback?.textContent).toBe("Link copied.");
      await advance(1);
      expect(feedback?.textContent).toBe("");
      await act(async () => button.click());
      expect(container.textContent).toContain("Couldn’t copy the link.");
      expect(container.querySelector<HTMLInputElement>("#report-link")?.value).toBe(url);
    } finally {
      clipboard.mockRestore();
    }
  });

  it("combines completion and the counts that drove the grade into a single status line", async () => {
    const warnings = (name: string, count: number): CheckResult => ({
      ...check(name), findings: Array.from({ length: count }, (_, id) => ({ id: `${name}-${id}`, title: "Warning", severity: "warning" })),
    });
    fetchScan.mockImplementation(async () => Response.json({
      ...scored, status: "done", checks: [warnings("headers", 4), warnings("dns_tls", 2)],
    }));
    await renderReport(true, id);
    expect(container.querySelector("article > [role='status']")?.textContent)
      .toBe("All checks finished: 4 warnings in Security headers, 2 in SSL & DNS.");
  });

  it.each([[404, "not_found", "We couldn’t find this report."], [503, "unavailable", "Couldn’t load the report."]])(
    "distinguishes HTTP %s from other report errors", async (status, code, message) => {
      fetchScan.mockImplementation(async () => Response.json({ error: { code } }, { status }));
      await renderReport(true);
      expect(container.textContent).toContain(message);
      if (status === 503) {
        expect([...container.querySelectorAll("button")].some((button) => button.textContent === "Try again")).toBe(true);
      }
    },
  );
});
