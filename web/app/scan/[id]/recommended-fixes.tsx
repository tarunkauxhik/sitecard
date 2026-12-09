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
        <a href={url.href} className="underline underline-offset-4">{candidate}</a>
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
    return deadline !== undefined && deadline !== expired
      ? <p role="status" className="mt-4 text-sm text-muted">Writing recommendations…</p>
      : null;
  }

  const { summary, fixes, source } = scan.ai;
  const anchors = new Map<string, string>();
  for (const { check, findings } of scan.checks) {
    for (const { id, severity } of findings ?? []) {
      if (severity !== "pass" && !anchors.has(id)) anchors.set(id, findingAnchor(check, id));
    }
  }
  return (
    <section aria-labelledby="recommended-fixes" className="mt-6 border-t border-ink pt-4">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h2 id="recommended-fixes" className="text-xl font-semibold text-balance">Recommended fixes</h2>
        <p className="text-sm text-muted">
          {source === "fallback" ? "Standard recommendations" : "AI-generated, check before applying"}
        </p>
      </div>
      <p className="mt-2 break-words text-pretty"><PlainText text={summary} /></p>
      {fixes.length > 0 && (
        <ol className="mt-3 divide-y divide-rule border-y border-rule">
          {fixes.map((fix) => {
            const anchor = anchors.get(fix.finding_id);
            return (
              <li key={fix.finding_id} className="py-3">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                  <h3 className="font-semibold break-words"><PlainText text={fix.title} /></h3>
                  <span className="border border-rule px-2 py-0.5 font-mono text-xs text-muted">
                    {EFFORT_LABELS[fix.effort]}
                  </span>
                </div>
                <p className="mt-1 break-words text-pretty text-muted"><PlainText text={fix.why} /></p>
                <p className="mt-1 break-words text-pretty"><PlainText text={fix.how} /></p>
                {anchor && (
                  <a href={"#" + encodeURIComponent(anchor)} aria-label={"View finding for " + fix.title}
                    className="inline-flex min-h-11 items-center text-sm underline underline-offset-4">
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
