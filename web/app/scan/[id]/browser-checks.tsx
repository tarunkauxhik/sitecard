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
    <section aria-labelledby="check-screenshot" className="mt-10">
      <h2 id="check-screenshot" className="text-section font-semibold tracking-tight">Screenshot</h2>
      {/* The scan already supplies an encoded JPEG and the browser can render it directly. */}
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img id={findingAnchor("screenshot", "screenshot.jpeg")} src={src} loading="lazy" decoding="async"
        alt={`Screenshot of ${new URL(url).hostname}`} className="mt-4 aspect-[4/5] w-full max-w-80 bg-surface object-contain" />
    </section>
  );
}

export function BrowserSkipped({ skipped }: { skipped?: boolean }) {
  return skipped ? <p className="mt-3 text-meta text-muted">The browser scanner was busy. Scan again later to check performance.</p> : null;
}
