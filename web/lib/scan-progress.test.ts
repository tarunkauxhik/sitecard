import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Scan } from "./api";
import { watchScan } from "./scan-progress";

const scan: Scan = {
  scan_id: "test", url: "https://example.com", status: "running", checks: [], score: null,
  requested_at: "2026-12-09T12:00:00Z", completed_at: null,
};

class FakeEventSource extends EventTarget {
  static instances: FakeEventSource[] = [];
  close = vi.fn();

  constructor(readonly url: string) {
    super();
    FakeEventSource.instances.push(this);
  }

  emit(type: string, data: object = scan) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }));
  }
}

const latest = () => FakeEventSource.instances.at(-1)!;
const fetchScan = vi.fn();
const ai = { source: "llm", summary: "Review the findings.", fixes: [] };
const pending = (completedAt = Date.now()): Scan =>
  ({ ...scan, status: "done", completed_at: new Date(completedAt).toISOString(), ai: null });

describe("watchScan", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    FakeEventSource.instances = [];
    fetchScan.mockReset();
    fetchScan.mockImplementation(async () => Response.json(scan));
    vi.stubGlobal("EventSource", FakeEventSource);
    vi.stubGlobal("fetch", fetchScan);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("starts polling after two connections fail before delivering an event", async () => {
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    expect(latest().url).toMatch(/\/v1\/scans\/test\/events$/);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    expect(fetchScan).not.toHaveBeenCalled();
    expect(FakeEventSource.instances).toHaveLength(2);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchScan).toHaveBeenCalledTimes(1);
    expect(update).toHaveBeenCalledWith(scan);
    await vi.advanceTimersByTimeAsync(1000);
    expect(fetchScan).toHaveBeenCalledTimes(2);
    stop();
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetchScan).toHaveBeenCalledTimes(2);
  });

  it("reconnects after a normal close and resets the failure count when events arrive", async () => {
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    latest().emit("snapshot");
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    latest().emit("snapshot");
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    expect(FakeEventSource.instances).toHaveLength(5);
    expect(fetchScan).not.toHaveBeenCalled();
    const source = latest();
    const completed = { ...scan, status: "done" };
    source.emit("update", completed);
    expect(source.close).toHaveBeenCalledOnce();
    expect(update).toHaveBeenLastCalledWith(completed);
    await vi.advanceTimersByTimeAsync(1000);
    expect(FakeEventSource.instances).toHaveLength(5);
    stop();
  });

  it("stops an open stream after 60 seconds", async () => {
    const expired = vi.fn();
    const stop = watchScan("test", vi.fn(), vi.fn(), expired);
    latest().emit("snapshot");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(expired).toHaveBeenCalledOnce();
    expect(latest().close).toHaveBeenCalledOnce();
    expect(fetchScan).not.toHaveBeenCalled();
    stop();
  });

  it("receives AI over the live stream 12 seconds after completion", async () => {
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    const source = latest();
    const complete = pending();
    fetchScan.mockImplementation(async () => Response.json(complete));
    source.emit("update", complete);
    expect(source.close).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(12_000);
    source.emit("update", { ...complete, ai });
    expect(source.close).toHaveBeenCalledOnce();
    expect(update).toHaveBeenLastCalledWith({ ...complete, ai });
    stop();
  });

  it("refreshes recommendations when the stream stays open without delivering an AI update", async () => {
    const update = vi.fn();
    const complete = pending();
    const ready = { ...complete, ai };
    const readyAt = Date.now() + 12_000;
    fetchScan.mockImplementation(async () => Response.json(Date.now() >= readyAt ? ready : complete));
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    latest().emit("update", complete);
    await vi.advanceTimersByTimeAsync(12_000);
    expect(update).toHaveBeenLastCalledWith(ready);
    expect(latest().close).toHaveBeenCalledOnce();
    stop();
  });

  it("caps each stream at 55 seconds and reconnects once within the AI wait window", async () => {
    const expired = vi.fn();
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), expired);
    const first = latest();
    await vi.advanceTimersByTimeAsync(54_000);
    const complete = pending();
    first.emit("update", complete);
    await vi.advanceTimersByTimeAsync(1000);
    expect(first.close).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1000);
    expect(FakeEventSource.instances).toHaveLength(2);
    latest().emit("snapshot", complete);
    await vi.advanceTimersByTimeAsync(5000);
    expect(expired).not.toHaveBeenCalled();
    latest().emit("update", { ...complete, ai });
    expect(update).toHaveBeenLastCalledWith({ ...complete, ai });
    expect(fetchScan).not.toHaveBeenCalled();
    stop();
  });

  it.each([false, true])("polls for AI 12 seconds after completion when SSE closes (cached=%s)", async (cached) => {
    const update = vi.fn();
    const complete = pending();
    const ready = { ...complete, ai: { ...ai, source: cached ? "fallback" : "llm" } };
    const readyAt = Date.now() + 12_000;
    fetchScan.mockImplementation(async () => Response.json(Date.now() >= readyAt ? ready : complete));
    const stop = watchScan("test", update, vi.fn(), vi.fn(), cached ? complete : undefined);
    if (!cached) latest().emit("update", complete);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    latest().emit("snapshot", complete);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(10_999);
    expect(update).toHaveBeenLastCalledWith(complete);
    await vi.advanceTimersByTimeAsync(1);
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(update).toHaveBeenLastCalledWith(ready);
    expect(fetchScan).toHaveBeenCalledWith(expect.any(String), expect.objectContaining({ cache: "no-store" }));
    const calls = fetchScan.mock.calls.length;
    await vi.advanceTimersByTimeAsync(30_000);
    expect(fetchScan).toHaveBeenCalledTimes(calls);
    stop();
  });

  it("continues polling a cached report when EventSource is unavailable", async () => {
    vi.stubGlobal("EventSource", undefined);
    const update = vi.fn();
    const complete = pending();
    const ready = { ...complete, ai };
    const readyAt = Date.now() + 12_000;
    fetchScan.mockImplementation(async () => Response.json(Date.now() >= readyAt ? ready : complete));
    const stop = watchScan("test", update, vi.fn(), vi.fn(), complete);
    await vi.advanceTimersByTimeAsync(12_000);
    expect(update).toHaveBeenLastCalledWith(ready);
    stop();
  });

  it.each([30, 50])("allows time for the sweeper after a %s-second scan deadline", async (seconds) => {
    const expired = vi.fn();
    const stop = watchScan("test", vi.fn(), vi.fn(), expired);
    latest().emit("snapshot", { ...scan, deadline_at: new Date(Date.now() + seconds * 1000).toISOString() });
    await vi.advanceTimersByTimeAsync(seconds * 1000 + 9999);
    expect(expired).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(expired).toHaveBeenCalledOnce();
    stop();
  });

  it("waits for AI on a recent cached report", async () => {
    const update = vi.fn();
    const complete = pending(Date.now() - 29_000);
    const stop = watchScan("test", update, vi.fn(), vi.fn(), complete);
    expect(update).toHaveBeenCalledWith(complete);
    expect(FakeEventSource.instances).toHaveLength(1);
    fetchScan.mockResolvedValueOnce(Response.json(complete));
    await vi.advanceTimersByTimeAsync(1000);
    expect(latest().close).toHaveBeenCalledOnce();
    expect(fetchScan).toHaveBeenCalledOnce();
    stop();
  });
});
