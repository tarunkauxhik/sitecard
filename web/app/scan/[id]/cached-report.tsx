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
    <div className="my-4 flex flex-wrap items-center justify-between gap-3 border-y border-rule py-3">
      <div>
        <p>Cached report from <time dateTime={completedAt}>{reportAge(completedAt)}</time></p>
        {freshDenied && <p role="status" className="text-sm text-muted">You can scan this URL again once every 10 minutes.</p>}
      </div>
      <button
        type="button"
        disabled={busy}
        onClick={onScanAgain}
        className="min-h-11 cursor-pointer bg-accent px-4 font-semibold text-on-accent disabled:cursor-not-allowed disabled:opacity-60"
      >
        {busy ? "Starting…" : "Scan again"}
      </button>
    </div>
  );
}
