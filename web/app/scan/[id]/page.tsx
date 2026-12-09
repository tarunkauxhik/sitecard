import type { Metadata } from "next";
import { ScanReport } from "./scan-report";

export const metadata: Metadata = { title: "Scan report | Sitecard" };

export default async function ScanPage({ params, searchParams }: PageProps<"/scan/[id]">) {
  const [{ id }, query] = await Promise.all([params, searchParams]);
  return <ScanReport key={id} id={id} cached={query.cached === "1"} freshDenied={query.fresh_denied === "1"} />;
}
