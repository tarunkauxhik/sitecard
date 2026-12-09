import { Analytics } from "@vercel/analytics/next";
import { SpeedInsights } from "@vercel/speed-insights/next";
import type { Metadata } from "next";
import { IBM_Plex_Mono, Public_Sans } from "next/font/google";
import "./globals.css";

const publicSans = Public_Sans({ subsets: ["latin"], weight: ["400", "600", "800"], variable: "--font-public-sans" });
const plexMono = IBM_Plex_Mono({ subsets: ["latin"], weight: "400", variable: "--font-plex-mono", preload: false });
const description = "Get a website grade and see what to fix first. Sitecard checks security headers, SSL and DNS, site software, and performance when available.";

export const metadata: Metadata = {
  metadataBase: new URL("https://viratkohli.tech"),
  title: "Sitecard",
  description,
  openGraph: { title: "Sitecard", description, siteName: "Sitecard", type: "website" },
};

export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html lang="en" className={`${publicSans.variable} ${plexMono.variable}`}>
      <body className="font-sans text-base leading-normal antialiased">
        <header className="border-b border-rule">
          <div className="mx-auto flex max-w-6xl items-center justify-between gap-4 px-4 sm:px-8">
            {/* Native links keep the shared navigation out of the landing JavaScript bundle. */}
            {/* eslint-disable-next-line @next/next/no-html-link-for-pages */}
            <a href="/" className="inline-flex min-h-14 items-center text-label font-extrabold tracking-tight underline-offset-4 hover:underline">
              Sitecard
            </a>
            <nav aria-label="Site navigation" className="flex items-center gap-5">
              <a href="/how-it-works" className="site-link inline-flex min-h-11 items-center font-semibold">
                How it works
              </a>
              <a href="https://github.com/tarunkauxhik/sitecard" className="site-link inline-flex min-h-11 min-w-11 items-center font-semibold">
                GitHub
              </a>
            </nav>
          </div>
        </header>
        <main className="mx-auto max-w-6xl px-4 py-8 sm:px-8 sm:py-14">{children}</main>
        {/* Vercel serves these endpoints on deployments. A standalone Next server has neither. */}
        {process.env.VERCEL === "1" && (
          <>
            <Analytics />
            <SpeedInsights />
          </>
        )}
      </body>
    </html>
  );
}
