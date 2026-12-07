import type { Metadata } from "next";
import { ScanReport } from "./scan-report";

export const metadata: Metadata = { title: "Scan report · Sitecard" };

export default async function ScanPage({ params }: PageProps<"/scan/[id]">) {
  const { id } = await params;
  return <ScanReport id={id} />;
}
