import { Analytics } from "@vercel/analytics/next";
import { SpeedInsights } from "@vercel/speed-insights/next";
import type { Metadata } from "next";
import Link from "next/link";
import "./globals.css";

export const metadata: Metadata = {
  title: "Sitecard",
  description: "Check a website's security headers and see what to fix first.",
};

export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html lang="en">
      <body className="font-sans text-base leading-normal antialiased">
        <header className="border-b border-rule">
          <div className="mx-auto max-w-3xl px-4">
            <Link href="/" className="inline-flex min-h-11 items-center font-mono font-semibold underline-offset-4 hover:underline">
              Sitecard
            </Link>
          </div>
        </header>
        <main className="mx-auto max-w-3xl px-4 py-8 sm:py-12">{children}</main>
        {process.env.NODE_ENV === "production" && (
          <>
            <Analytics />
            <SpeedInsights />
          </>
        )}
      </body>
    </html>
  );
}
