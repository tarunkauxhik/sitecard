// Shapes follow GET /v1/scans/{id} and contracts/result.schema.json.
export type Severity = "critical" | "warning" | "info" | "pass";

export type Finding = {
  id: string;
  severity: Severity;
  title: string;
  evidence?: unknown;
};

export type CheckResult = {
  check: string;
  status: "ok" | "failed" | "timeout" | "blocked";
  duration_ms: number;
  error: string;
  findings: Finding[] | null;
  blocked_by_bot_protection?: boolean;
};

export type ScanStatus = "queued" | "running" | "done" | "partial" | "failed";

export type ScanScore = {
  overall: number | null;
  grade: "A" | "B" | "C" | "D" | "F" | null;
  version: number;
  checks: { headers: number | null; dns_tls: number | null; perf?: number | null };
};

export type AIFix = {
  finding_id: string;
  title: string;
  why: string;
  how: string;
  effort: "low" | "medium" | "high";
};

export type AIReport = {
  summary: string;
  fixes: AIFix[];
  source: "llm" | "cache" | "fallback";
};

export type Scan = {
  scan_id: string;
  url: string;
  status: ScanStatus;
  requested_at: string;
  deadline_at?: string;
  completed_at: string | null;
  checks: CheckResult[];
  score: ScanScore | null;
  ai?: AIReport | null;
  expected_checks?: string[];
  browser_skipped?: boolean;
};

export const FINAL_STATUSES: ReadonlySet<ScanStatus> = new Set(["done", "partial", "failed"]);
export const AI_WAIT_MS = 45_000;

export function aiPendingUntil(scan: Scan): number | undefined {
  if (scan.ai !== null || !scan.completed_at || !FINAL_STATUSES.has(scan.status)) return;
  const deadline = Date.parse(scan.completed_at) + AI_WAIT_MS;
  // The API clock can be ahead of the browser clock when the first completion event arrives.
  return Date.now() < deadline ? deadline : undefined;
}

// The web app can deploy before the api, so a response may lack expected_checks.
// Those scans always reported the two scored fast checks.
const LEGACY_EXPECTED = ["headers", "dns_tls"];

export function expectedChecks(scan: Scan): readonly string[] {
  return scan.expected_checks ?? LEGACY_EXPECTED;
}

// reportChecks orders report sections by the scan's expected checks. Once the scan is final,
// an expected check without a result maps to undefined so the report can mark it not available.
export function reportChecks(scan: Scan | null): Map<string, CheckResult | undefined> {
  const checks = new Map<string, CheckResult | undefined>();
  if (!scan) return checks;
  const results = new Map(scan.checks.map((check) => [check.check, check]));
  const final = FINAL_STATUSES.has(scan.status);
  for (const name of expectedChecks(scan)) {
    if (final || results.has(name)) checks.set(name, results.get(name));
  }
  for (const [name, check] of results) checks.set(name, check);
  return checks;
}

// Cloudflare's 429 page has no CORS headers, so the browser reports it as a
// failed fetch. Both cases get one message because the page cannot tell them apart.
export const NETWORK_MESSAGE = "Couldn’t start the scan. Wait a few seconds and try again.";

const HINTS: Record<string, string> = {
  invalid_url: "Enter a public website address, like example.com.",
  blocked_host: "Sitecard only scans public websites. Enter a public website address.",
  dns_failed: "Couldn’t find this hostname. Check the spelling and try again.",
};

export class ApiError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

// errorMessage turns an api error body into the text shown under the form.
export function errorMessage(status: number, body: unknown, retryAfter: string | null = null): string {
  if (status === 429) {
    if (retryAfter && /^[1-9]\d*$/.test(retryAfter)) {
      return `Too many scans. Try again in ${retryAfter} seconds.`;
    }
    return NETWORK_MESSAGE;
  }
  const err = (body as { error?: { code?: unknown; message?: unknown } } | null)?.error;
  const code = typeof err?.code === "string" ? err.code : "";
  const message = typeof err?.message === "string" ? err.message : "";
  return HINTS[code] ?? (message || "Something went wrong on our side. Try again in a minute.");
}

function apiURL(path: string): string {
  const base = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8090";
  return base.replace(/\/+$/, "") + path;
}

async function request(path: string, init?: RequestInit): Promise<unknown> {
  let res: Response;
  try {
    const timeout = AbortSignal.timeout(10_000);
    const signal = init?.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
    res = await fetch(apiURL(path), { ...init, signal });
  } catch {
    throw new ApiError("network", NETWORK_MESSAGE);
  }
  const body: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    const code = (body as { error?: { code?: string } } | null)?.error?.code ?? `http_${res.status}`;
    throw new ApiError(code, errorMessage(res.status, body, res.headers.get("Retry-After")));
  }
  return body;
}

type ScanSubmission = {
  scan_id: string;
  status: ScanStatus;
  cached?: boolean;
  fresh_denied?: boolean;
};

export async function startScan(url: string, fresh = false): Promise<ScanSubmission> {
  return (await request("/v1/scans", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(fresh ? { url, fresh } : { url }),
  })) as ScanSubmission;
}

export function scanReportPath(scan: ScanSubmission): string {
  const path = `/scan/${encodeURIComponent(scan.scan_id)}`;
  if (!scan.cached) return path;
  return path + (scan.fresh_denied ? "?cached=1&fresh_denied=1" : "?cached=1");
}

export async function getScan(id: string, signal?: AbortSignal): Promise<Scan> {
  const scan = await request(`/v1/scans/${encodeURIComponent(id)}`, { signal, cache: "no-store" }) as Scan | null;
  if (!scan || !Array.isArray(scan.checks)) throw new ApiError("unavailable", "Couldn’t load the report.");
  return scan;
}

export function scanEventsURL(id: string): string {
  return apiURL(`/v1/scans/${encodeURIComponent(id)}/events`);
}
