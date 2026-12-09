import { aiPendingUntil, ApiError, FINAL_STATUSES, NETWORK_MESSAGE, getScan, scanEventsURL, type Scan } from "./api";

const RETRY_MS = 1000;
const MAX_WAIT_MS = 60_000;
const DEADLINE_GRACE_MS = 10_000;
const STREAM_LIMIT_MS = 55_000;
const AI_POLL_DELAY_MS = 10_000;

export function watchScan(
  id: string,
  onScan: (scan: Scan) => void,
  onError: (message: string) => void,
  onTimeout: () => void,
  initial?: Scan,
): () => void {
  const pollController = new AbortController();
  let active = true;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let pollTimer: ReturnType<typeof setTimeout> | undefined;
  let streamTimer: ReturnType<typeof setTimeout> | undefined;
  let aiTimer: ReturnType<typeof setTimeout> | undefined;
  let source: EventSource | undefined;
  let failures = 0;
  let aiReconnected = false;
  let polling = false;
  let finishingRecommendations = false;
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
    clearTimeout(pollTimer);
    clearTimeout(aiTimer);
    closeStream();
    pollController.abort();
  }

  async function finishRecommendations() {
    finishingRecommendations = true;
    clearTimeout(retry);
    clearTimeout(pollTimer);
    closeStream();
    try {
      const scan = await getScan(id, pollController.signal);
      if (active && FINAL_STATUSES.has(scan.status)) onScan(scan);
    } catch {
      // The findings are already visible, so a failed refresh can end quietly.
    } finally {
      stop();
    }
  }

  function accept(scan: Scan) {
    if (aiTimer !== undefined && !FINAL_STATUSES.has(scan.status)) return;
    onScan(scan);
    if (!FINAL_STATUSES.has(scan.status)) {
      const reportedDeadline = Date.parse(scan.deadline_at ?? "");
      if (Number.isFinite(reportedDeadline) && reportedDeadline !== scanDeadline) {
        scanDeadline = reportedDeadline;
        clearTimeout(deadline);
        const remaining = reportedDeadline + DEADLINE_GRACE_MS - Date.now();
        deadline = setTimeout(scanTimedOut, Math.min(MAX_WAIT_MS, Math.max(0, remaining)));
      }
      return;
    }
    if (aiTimer !== undefined && scan.ai === null) return;
    const pendingUntil = aiPendingUntil(scan);
    if (pendingUntil === undefined) {
      stop();
      return;
    }
    clearTimeout(deadline);
    aiTimer = setTimeout(() => void finishRecommendations(), pendingUntil - Date.now());
    // A stream can stay connected while an intermediary buffers updates.
    if (!polling) pollTimer = setTimeout(startPolling, AI_POLL_DELAY_MS);
  }

  function startPolling() {
    if (polling) return;
    clearTimeout(pollTimer);
    polling = true;
    void poll();
  }

  async function poll() {
    try {
      const scan = await getScan(id, pollController.signal);
      if (active && !finishingRecommendations) accept(scan);
    } catch (error) {
      if (!active || finishingRecommendations) return;
      if (aiTimer === undefined) onError(error instanceof ApiError ? error.message : NETWORK_MESSAGE);
      if (error instanceof ApiError && (error.code === "not_found" || error.code === "invalid_scan_id")) {
        stop();
      }
    }
    if (active && !finishingRecommendations) pollTimer = setTimeout(poll, RETRY_MS);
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
      received = true;
      failures = 0;
      accept(scan);
    }
    function disconnect() {
      if (!active || source !== events) return;
      // Reconnect explicitly so an HTTP error that closes EventSource can also retry.
      closeStream();
      if (aiTimer !== undefined) {
        if (!aiReconnected) {
          aiReconnected = true;
          retry = setTimeout(connect, RETRY_MS);
        } else {
          startPolling();
        }
        return;
      }
      if (!received && ++failures >= 2) {
        startPolling();
      } else {
        retry = setTimeout(connect, RETRY_MS);
      }
    }
    events.addEventListener("snapshot", receive);
    events.addEventListener("update", receive);
    events.addEventListener("error", disconnect);
    streamTimer = setTimeout(disconnect, STREAM_LIMIT_MS);
  }

  if (initial) accept(initial);
  if (active) {
    if (typeof EventSource !== "undefined") connect();
    else startPolling();
  }
  return stop;
}
