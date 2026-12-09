import { FINAL_STATUSES, getScan, type Scan } from "../../../lib/api";
import { socialImage, socialImageSize } from "../../social-image";

export const alt = "Sitecard scan report grade and score";
export const size = socialImageSize;
export const contentType = "image/png";

const gradeInk = { A: "#2F6F4E", B: "#2F6F4E", C: "#9A5B00", D: "#B42318", F: "#B42318" };

export default async function ScanImage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  let scan: Scan | null;
  try {
    scan = await getScan(id, AbortSignal.timeout(3_000));
  } catch {
    scan = null;
  }
  const pending = scan !== null && !FINAL_STATUSES.has(scan.status);
  const grade = pending ? null : scan?.score?.grade;
  const score = scan?.score?.overall;
  const issued = grade != null && typeof score === "number" && Number.isFinite(score);
  const ink = issued ? gradeInk[grade] : "#4A5568";
  const hostname = scan && URL.canParse(scan.url) ? new URL(scan.url).hostname : "";
  const host = hostname.length > 54 ? `${hostname.slice(0, 25)}…${hostname.slice(-25)}` : hostname;
  const status = scan ? pending ? "Grading…" : "Grade unavailable" : "Report unavailable";

  return socialImage(
    <div style={{
      display: "flex", alignItems: "center", gap: 48, border: `3px solid ${ink}`, borderRadius: 8,
      minHeight: 322, padding: "36px 44px",
    }}>
      <span style={{
        display: "flex", justifyContent: "center", width: 178, flexShrink: 0, color: ink, fontSize: 162, fontWeight: 800,
      }}>
        {issued ? grade : "–"}
      </span>
      <div style={{ display: "flex", flexDirection: "column", minWidth: 0, gap: 10 }}>
        <span style={{ color: "#4A5568", fontSize: 28 }}>Site grade</span>
        <span style={{ fontSize: 54, fontWeight: 800 }}>{issued ? `${Math.floor(score)}/100` : status}</span>
        {host && <span style={{ color: "#4A5568", fontSize: 34, wordBreak: "break-all" }}>{host}</span>}
      </div>
    </div>,
    // A final scan never changes, so crawlers and CDNs can keep its image.
    { "Cache-Control": scan && !pending ? "public, max-age=86400, s-maxage=86400, immutable" : "no-store" },
  );
}
