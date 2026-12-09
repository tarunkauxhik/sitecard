import { ApiError, FINAL_STATUSES, NETWORK_MESSAGE, getScan, scanEventsURL, type Scan } from "./api";

const RETRY_MS = 1000;
const MAX_WAIT_MS = 60_000;
const DEADLINE_GRACE_MS = 10_000;
const STREAM_LIMIT_MS = 55_000;

export function watchScan(
  id: string,
  onScan: (scan: Scan) => void,
  onError: (error: ApiError) => void,
  onTimeout: () => void,
): () => void {
  const pollController = new AbortController();
  let active = true;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let streamTimer: ReturnType<typeof setTimeout> | undefined;
  let source: EventSource | undefined;
  let failures = 0;
  let scanDeadline: number | undefined;
  let deadline = setTimeout(scanTimedOut, MAX_WAIT_MS);

  function scanTimedOut() {
    stop();
    onTimeout();
  }

  function closeStream() {
    clearTimeout(streamTimer);
    const events = source;
    source = undefined;
    events?.close();
  }

  function stop() {
    if (!active) return;
    active = false;
    clearTimeout(deadline);
    clearTimeout(retry);
    closeStream();
    pollController.abort();
  }

  function accept(scan: Scan) {
    onScan(scan);
    if (FINAL_STATUSES.has(scan.status)) {
      stop();
      return;
    }
    const reportedDeadline = Date.parse(scan.deadline_at ?? "");
    if (Number.isFinite(reportedDeadline) && reportedDeadline !== scanDeadline) {
      scanDeadline = reportedDeadline;
      clearTimeout(deadline);
      const remaining = reportedDeadline + DEADLINE_GRACE_MS - Date.now();
      deadline = setTimeout(scanTimedOut, Math.min(MAX_WAIT_MS, Math.max(0, remaining)));
    }
  }

  async function poll() {
    try {
      const scan = await getScan(id, pollController.signal);
      if (active) accept(scan);
    } catch (error) {
      if (!active) return;
      onError(error instanceof ApiError ? error : new ApiError("network", NETWORK_MESSAGE));
      if (error instanceof ApiError && ["not_found", "invalid_scan_id", "http_404"].includes(error.code)) {
        stop();
      }
    }
    if (active) retry = setTimeout(poll, RETRY_MS);
  }

  function connect() {
    const events = new EventSource(scanEventsURL(id));
    source = events;
    let received = false;
    function receive(event: MessageEvent<string>) {
      if (!active || source !== events) return;
      let scan: Scan;
      try {
        scan = JSON.parse(event.data) as Scan;
      } catch {
        return;
      }
      if (!scan || !Array.isArray(scan.checks)) return;
      received = true;
      failures = 0;
      accept(scan);
    }
    function disconnect() {
      if (!active || source !== events) return;
      // Reconnect explicitly so an HTTP error that closes EventSource can also retry.
      closeStream();
      if (!received && ++failures >= 2) {
        void poll();
      } else {
        retry = setTimeout(connect, RETRY_MS);
      }
    }
    events.addEventListener("snapshot", receive);
    events.addEventListener("update", receive);
    events.addEventListener("error", disconnect);
    streamTimer = setTimeout(disconnect, STREAM_LIMIT_MS);
  }

  if (typeof EventSource !== "undefined") connect();
  else void poll();
  return stop;
}
