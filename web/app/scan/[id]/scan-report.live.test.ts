// @vitest-environment jsdom
import { act, createElement, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Scan } from "../../../lib/api";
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
    expect(container.textContent).toContain("Running.");
    await advance(11_000);

    const complete = completedAt(Date.now() + skew);
    const readyAt = Date.now() + 12_000;
    fetchScan.mockImplementation(async () => Response.json(Date.now() < readyAt ? complete : { ...complete, ai }));
    act(() => {
      events.emit("update", complete);
      events.serverClose();
    });
    expect(container.textContent).toContain("Done");
    await advance(2_999);
    expect(fetchScan).not.toHaveBeenCalled();
    await advance(1);
    expect(fetchScan).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/v1\/scans\/test$/),
      expect.objectContaining({ cache: "no-store" }));

    await advance(9_000);
    expect(container.querySelector("#recommended-fixes")?.textContent).toBe("Recommended fixes");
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
});
