import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, NETWORK_MESSAGE, errorMessage, startScan } from "./api";

const body = (code: string, message: string) => ({ error: { code, message } });

describe("errorMessage", () => {
  it("adds a hint to the api message for invalid_url", () => {
    expect(errorMessage(400, body("invalid_url", "The URL is invalid or unsupported."))).toBe(
      "The URL is invalid or unsupported. Enter a public website address, like example.com.",
    );
  });

  it("adds a hint for blocked_host", () => {
    expect(errorMessage(422, body("blocked_host", "Connections to this destination are blocked."))).toContain(
      "only scans public websites",
    );
  });

  it("adds a hint for dns_failed", () => {
    expect(errorMessage(422, body("dns_failed", "The hostname could not be resolved."))).toContain("Check the spelling");
  });

  it("shows the api message as is for other codes", () => {
    expect(errorMessage(503, body("unavailable", "Scans are temporarily unavailable."))).toBe(
      "Scans are temporarily unavailable.",
    );
  });

  it("uses the network message for 429", () => {
    expect(errorMessage(429, null)).toBe(NETWORK_MESSAGE);
  });

  it("falls back when the body is not an api error", () => {
    expect(errorMessage(502, "<html>Bad gateway</html>")).toBe("Something went wrong on our side. Try again in a minute.");
    expect(errorMessage(500, null)).toBe("Something went wrong on our side. Try again in a minute.");
  });
});

describe("startScan", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("maps a failed fetch (blocked CORS or Cloudflare 429) to the network message", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    await expect(startScan("github.com")).rejects.toEqual(new ApiError("network", NETWORK_MESSAGE));
  });

  it("returns the scan id", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json({ scan_id: "abc", status: "queued" }, { status: 202 })));
    await expect(startScan("github.com")).resolves.toBe("abc");
  });

  it("throws the api error code and message", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(body("blocked_host", "Blocked."), { status: 422 })));
    await expect(startScan("127.0.0.1")).rejects.toMatchObject({ code: "blocked_host" });
  });

  it("shows the API's Retry-After on a rate-limited scan", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(body("rate_limited", "Too many scans."), {
      status: 429,
      headers: { "Retry-After": "27" },
    })));
    await expect(startScan("example.com")).rejects.toEqual(
      new ApiError("rate_limited", "Too many scans. Try again in 27 seconds."),
    );
  });
});
