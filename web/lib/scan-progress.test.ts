import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { watchScan } from "./scan-progress";

const scan = { scan_id: "test", status: "running", checks: [] };

class FakeEventSource extends EventTarget {
  static instances: FakeEventSource[] = [];
  close = vi.fn();

  constructor(readonly url: string) {
    super();
    FakeEventSource.instances.push(this);
  }

  emit(type: string, data = scan) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }));
  }
}

const latest = () => FakeEventSource.instances.at(-1)!;
const fetchScan = vi.fn();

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
});
