import React from "react";

const relativeTime = new Intl.RelativeTimeFormat("en", { numeric: "always" });

function reportAge(completedAt: string): string {
  const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(completedAt)) / 60_000));
  if (minutes < 1) return "less than a minute ago";
  if (minutes < 60) return relativeTime.format(-minutes, "minute");
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return relativeTime.format(-hours, "hour");
  return relativeTime.format(-Math.floor(hours / 24), "day");
}

export function CachedReportBanner({
  completedAt, freshDenied, busy, onScanAgain,
}: {
  completedAt: string;
  freshDenied?: boolean;
  busy?: boolean;
  onScanAgain: () => void;
}) {
  return (
    <div className="mt-2 text-meta text-muted">
      <div className="flex flex-wrap items-center gap-x-3">
        <p>Cached report from <time dateTime={completedAt}>{reportAge(completedAt)}</time>.</p>
        <button type="button" disabled={busy} onClick={onScanAgain}
          className="inline-flex min-h-11 min-w-11 items-center font-semibold text-ink underline underline-offset-4 disabled:cursor-wait">
          {busy ? "Scanning…" : "Scan again"}
        </button>
      </div>
      {freshDenied && <p role="status">You can scan this URL again once every 10 minutes.</p>}
    </div>
  );
}
