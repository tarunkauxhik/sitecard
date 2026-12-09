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

  it("keeps the first stream open for AI after receiving a terminal scan", () => {
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    const source = latest();
    const complete = pending();
    source.emit("update", complete);
    expect(source.close).not.toHaveBeenCalled();
    source.emit("update", { ...complete, ai });
    expect(source.close).toHaveBeenCalledOnce();
    expect(update).toHaveBeenLastCalledWith({ ...complete, ai });
    expect(fetchScan).not.toHaveBeenCalled();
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

  it("uses one final GET if the AI reconnect closes, even after it delivered a snapshot", async () => {
    const update = vi.fn();
    const stop = watchScan("test", update, vi.fn(), vi.fn());
    const complete = pending();
    latest().emit("update", complete);
    latest().emit("error");
    await vi.advanceTimersByTimeAsync(1000);
    latest().emit("snapshot", complete);
    latest().emit("error");
    fetchScan.mockResolvedValueOnce(Response.json({ ...complete, ai }));
    await vi.advanceTimersByTimeAsync(24_000);
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(fetchScan).toHaveBeenCalledOnce();
    expect(update).toHaveBeenLastCalledWith({ ...complete, ai });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(fetchScan).toHaveBeenCalledOnce();
    stop();
  });

  it("waits for AI on a recent cached report", async () => {
    const update = vi.fn();
    const complete = pending(Date.now() - 24_000);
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
