import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Scan } from "../lib/api";
import landingImage from "./opengraph-image";
import scanImage from "./scan/[id]/opengraph-image";

vi.mock("next/og", async () => {
  const { renderToStaticMarkup } = await import("react-dom/server");
  return {
    ImageResponse: class extends Response {
      constructor(element: Parameters<typeof renderToStaticMarkup>[0], options?: ResponseInit) {
        super(renderToStaticMarkup(element), options);
      }
    },
  };
});
const id = "ce44cc3f-6234-497b-a753-165104c0bf2c";
const scan: Scan = {
  scan_id: id, url: "https://example.com/path?query=secret", status: "done",
  requested_at: "2026-12-09T19:21:00Z", completed_at: "2026-12-09T19:21:29Z", checks: [],
  score: { version: 2, grade: "C", overall: 70.9, checks: { headers: 70, dns_tls: null } },
};
const renderScanImage = () => scanImage({ params: Promise.resolve({ id }) });
const fetchScan = vi.fn();

beforeEach(() => {
  fetchScan.mockReset();
  vi.stubGlobal("fetch", fetchScan);
});
afterEach(() => vi.unstubAllGlobals());

describe("Open Graph images", () => {
  it("renders a static cover for the landing page", async () => {
    const html = await (await landingImage()).text();
    expect(html).toContain("A grade for any website, with the fixes behind it.");
    expect(fetchScan).not.toHaveBeenCalled();
  });

  it("renders the stored grade, rounded score, and hostname only", async () => {
    fetchScan.mockImplementation(async () => Response.json(scan));
    const image = await renderScanImage();
    const html = await image.text();
    expect(fetchScan).toHaveBeenCalledWith(expect.stringContaining(`/v1/scans/${id}`),
      expect.objectContaining({ cache: "no-store", signal: expect.any(AbortSignal) }));
    expect(image.headers.get("Cache-Control")).toBe("public, max-age=86400, s-maxage=86400, immutable");
    expect(html).toContain(">C</");
    expect(html).toContain(">70/100</");
    expect(html).toContain(">example.com</");
    expect(html).not.toContain("query=secret");
  });

  it("shows an unissued placard while the scan runs", async () => {
    fetchScan.mockImplementation(async () => Response.json({ ...scan, status: "running", score: null }));
    const image = await renderScanImage();
    const html = await image.text();
    expect(image.headers.get("Cache-Control")).toBe("no-store");
    expect(html).toContain("Grading…");
    expect(html).toContain(">example.com</");
    expect(html).not.toContain("/100");
  });

  it("returns a neutral preview when the report cannot be loaded", async () => {
    fetchScan.mockImplementation(async () => Response.json({ error: { message: "private diagnostic" } }, { status: 503 }));
    const image = await renderScanImage();
    const html = await image.text();
    expect(image.headers.get("Cache-Control")).toBe("no-store");
    expect(html).toContain("Report unavailable");
    expect(html).not.toContain("private diagnostic");
  });
});
