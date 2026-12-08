import { ApiError, FINAL_STATUSES, NETWORK_MESSAGE, getScan, scanEventsURL, type Scan } from "./api";

const RETRY_MS = 1000;
const MAX_WAIT_MS = 60_000;

export function watchScan(
  id: string,
  onScan: (scan: Scan) => void,
  onError: (message: string) => void,
  onTimeout: () => void,
): () => void {
  const pollController = new AbortController();
  let active = true;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let source: EventSource | undefined;
  let failures = 0;
  const deadline = setTimeout(() => {
    stop();
    onTimeout();
  }, MAX_WAIT_MS);

  function stop() {
    if (!active) return;
    active = false;
    clearTimeout(deadline);
    clearTimeout(retry);
    source?.close();
    pollController.abort();
  }

  function accept(scan: Scan) {
    onScan(scan);
    if (FINAL_STATUSES.has(scan.status)) stop();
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
      received = true;
      failures = 0;
      accept(scan);
    }
    events.addEventListener("snapshot", receive);
    events.addEventListener("update", receive);
    events.addEventListener("error", () => {
      if (!active || source !== events) return;
      // Reconnect explicitly so an HTTP error that closes EventSource can also retry.
      events.close();
      source = undefined;
      if (!received && ++failures >= 2) {
        void poll();
      } else {
        retry = setTimeout(connect, RETRY_MS);
      }
    });
  }

  if (typeof EventSource === "undefined") void poll();
  else connect();
  return stop;
}
