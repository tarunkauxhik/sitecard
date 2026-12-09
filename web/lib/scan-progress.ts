import { aiPendingUntil, ApiError, FINAL_STATUSES, NETWORK_MESSAGE, getScan, scanEventsURL, type Scan } from "./api";

const RETRY_MS = 1000;
const MAX_WAIT_MS = 60_000;
const STREAM_LIMIT_MS = 55_000;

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
  let streamTimer: ReturnType<typeof setTimeout> | undefined;
  let aiTimer: ReturnType<typeof setTimeout> | undefined;
  let source: EventSource | undefined;
  let failures = 0;
  let aiReconnected = false;
  const deadline = setTimeout(() => {
    stop();
    onTimeout();
  }, MAX_WAIT_MS);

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
    clearTimeout(aiTimer);
    closeStream();
    pollController.abort();
  }

  async function finishRecommendations() {
    clearTimeout(retry);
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
    onScan(scan);
    if (!FINAL_STATUSES.has(scan.status) || aiTimer !== undefined && scan.ai === null) return;
    const pendingUntil = aiPendingUntil(scan);
    if (pendingUntil === undefined) {
      stop();
      return;
    }
    clearTimeout(deadline);
    aiTimer = setTimeout(() => void finishRecommendations(), pendingUntil - Date.now());
  }

  async function poll() {
    try {
      const scan = await getScan(id, pollController.signal);
      if (active) accept(scan);
    } catch (error) {
      if (!active) return;
      onError(error instanceof ApiError ? error.message : NETWORK_MESSAGE);
      if (error instanceof ApiError && (error.code === "not_found" || error.code === "invalid_scan_id")) {
        stop();
      }
    }
    if (active && aiTimer === undefined) retry = setTimeout(poll, RETRY_MS);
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
        }
        return;
      }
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

  if (initial) accept(initial);
  if (active) {
    if (typeof EventSource !== "undefined") connect();
    else if (aiTimer === undefined) void poll();
  }
  return stop;
}
