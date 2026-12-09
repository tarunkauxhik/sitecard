import { Fragment, useEffect, useState } from "react";
import { aiPendingUntil, AI_WAIT_MS, type Scan } from "../../../lib/api";
import { findingAnchor } from "../../../lib/findings";

const DOCS_HOSTS = new Set(["developer.mozilla.org", "web.dev", "owasp.org", "letsencrypt.org"]);
const EFFORT_LABELS = { low: "Low effort", medium: "Medium effort", high: "High effort" };

function PlainText({ text }: { text: string }) {
  const parts = text.split(/(https:\/\/[^\s<>"'()[\]]+)/g);
  return parts.map((part, index) => {
    if (index % 2 === 0) return part;
    const candidate = part.replace(/[.,;:!?]+$/, "");
    const url = URL.canParse(candidate) ? new URL(candidate) : undefined;
    if (url?.protocol !== "https:" || !DOCS_HOSTS.has(url.hostname) || url.port ||
        url.username || url.password || candidate.includes("\\") || candidate.split("/")[2]?.includes("@")) return part;
    return (
      <Fragment key={index}>
        <a href={url.href} className="site-link wrap-anywhere">{candidate}</a>
        {part.slice(candidate.length)}
      </Fragment>
    );
  });
}

export function RecommendedFixes({ scan }: { scan: Scan }) {
  const deadline = aiPendingUntil(scan);
  const [expired, setExpired] = useState<number>();
  useEffect(() => {
    if (deadline === undefined) return;
    const timer = setTimeout(() => setExpired(deadline), Math.min(AI_WAIT_MS, Math.max(0, deadline - Date.now())));
    return () => clearTimeout(timer);
  }, [deadline]);

  if (!scan.ai) {
    return (
      <section aria-labelledby="recommended-fixes" className="mt-10">
        <h2 id="recommended-fixes" className="text-section font-semibold tracking-tight">Fix these first</h2>
        <p role="status" className="mt-2 text-muted">
          {deadline !== undefined && deadline !== expired
            ? "Writing recommendations…"
            : "Recommendations aren’t available. Review the findings below."}
        </p>
      </section>
    );
  }

  const { summary, fixes, source } = scan.ai;
  const firstFix = fixes[0]?.title;
  // Older stored reports can still have the previous recommendation opening.
  const lead = /^(?:there (?:are|were) )?no critical\b/i.test(summary.trimStart())
    ? firstFix?.replace(/([^.!?…])$/, "$1.") ?? "The findings show no priority fix."
    : summary;
  const anchors = new Map<string, string>();
  for (const { check, findings } of scan.checks) {
    for (const { id, severity } of findings ?? []) {
      if (severity !== "pass" && !anchors.has(id)) anchors.set(id, findingAnchor(check, id));
    }
  }
  return (
    <section aria-labelledby="recommended-fixes" className="mt-10">
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 id="recommended-fixes" className="text-section font-semibold tracking-tight">Fix these first</h2>
        <p className="text-meta text-muted">
          {source === "fallback" ? "Standard recommendations" : "AI-generated, check before applying"}
        </p>
      </div>
      <p className="mt-2 max-w-[65ch] text-pretty wrap-anywhere"><PlainText text={lead} /></p>
      {fixes.length > 0 && (
        <ol className="mt-5 list-decimal space-y-5 pl-7 marker:font-extrabold marker:text-ink">
          {fixes.map((fix) => {
            const anchor = anchors.get(fix.finding_id);
            return (
              <li key={fix.finding_id} className="pl-2">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                  <h3 className="text-label font-semibold tracking-tight wrap-anywhere"><PlainText text={fix.title} /></h3>
                  <span className="text-meta text-muted">
                    {EFFORT_LABELS[fix.effort]}
                  </span>
                </div>
                <p className="mt-1 max-w-[65ch] text-pretty text-muted wrap-anywhere"><PlainText text={fix.why} /></p>
                <p className="mt-1 max-w-[65ch] text-pretty wrap-anywhere"><PlainText text={fix.how} /></p>
                {anchor && (
                  <a href={"#" + encodeURIComponent(anchor)} aria-label={"View finding for " + fix.title}
                    className="site-link inline-flex min-h-11 items-center text-meta">
                    View finding
                  </a>
                )}
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}
