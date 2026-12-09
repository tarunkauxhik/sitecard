import type { CheckResult } from "../../../lib/api";
import { findingAnchor } from "../../../lib/findings";

const JPEG_PREFIX = "data:image/jpeg;base64,";
const BASE64 = /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?(?![\s\S])/;

export function ScreenshotSection({ check, url }: { check?: CheckResult; url: string }) {
  const src = check?.findings?.find(({ id }) => id === "screenshot.jpeg")?.evidence;
  if (check?.status !== "ok" || typeof src !== "string" || !src.startsWith(JPEG_PREFIX)) return null;
  const payload = src.slice(JPEG_PREFIX.length);
  if (!payload || !BASE64.test(payload) || !URL.canParse(url)) return null;

  return (
    <section aria-labelledby="check-screenshot" className="mt-8 border-t border-ink pt-4">
      <h2 id="check-screenshot" className="text-xl font-semibold">Screenshot</h2>
      {/* The scan already supplies an encoded JPEG and the browser can render it directly. */}
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img id={findingAnchor("screenshot", "screenshot.jpeg")} src={src}
        alt={`Screenshot of ${new URL(url).hostname}`} className="mt-4 h-auto max-w-full border border-rule" />
    </section>
  );
}

export function BrowserSkipped({ skipped }: { skipped?: boolean }) {
  return skipped ? <p className="text-sm text-muted">Performance check skipped: the scanner is busy. Try again later.</p> : null;
}
