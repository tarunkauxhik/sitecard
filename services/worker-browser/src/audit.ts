import { parentPort, workerData } from 'node:worker_threads';
import lighthouse from 'lighthouse';
import type { Flags } from 'lighthouse';
import type { HTTPResponse, Page } from 'puppeteer-core';
import { challengeOutcome, isChallengeStatus, isCloudflareTitle } from './bot-protection.ts';
import { connectBrowser } from './cdp.ts';
import { mapPerformance, mapScreenshot, siteFailure } from './findings.ts';
import type { ScanOutcome } from './findings.ts';

export const lighthouseFlags = {
  logLevel: 'silent', formFactor: 'mobile',
  onlyAudits: ['largest-contentful-paint', 'cumulative-layout-shift', 'total-blocking-time',
    'first-contentful-paint', 'speed-index', 'final-screenshot'],
  throttlingMethod: 'simulate', disableFullPageScreenshot: true, maxWaitForFcp: 10_000, maxWaitForLoad: 15_000,
} satisfies Flags;

export async function auditPage(url: string, page: Page): Promise<ScanOutcome> {
  let navigationResponse: HTTPResponse | undefined;
  page.on('response', (response) => {
    if (response.request().isNavigationRequest() && response.frame() === page.mainFrame()) navigationResponse = response;
  });
  const { lhr } = (await lighthouse(url, lighthouseFlags, undefined, page)) ?? {};
  const finalURL = page.url();
  const response = navigationResponse?.url() === finalURL.split('#')[0] ? navigationResponse : undefined;
  const status = response?.status();
  const headers = response?.headers();
  const title = await page.title().catch(() => '');
  const html = isChallengeStatus(status) || isCloudflareTitle(title)
    ? await page.evaluate(() => document.documentElement?.outerHTML.slice(0, 1024 * 1024)).catch(() => undefined)
    : undefined;
  const blocked = challengeOutcome({ title, url: finalURL, status, headers, html });
  if (blocked) return blocked;
  if (!lhr) throw new Error('Lighthouse did not return a report');
  if (lhr.runtimeError) {
    return siteFailure(['NO_FCP', 'PAGE_HUNG'].includes(lhr.runtimeError.code) ? 'timeout' : 'failed');
  }
  const details = lhr.audits['final-screenshot']?.details;
  const screenshot = mapScreenshot(details?.type === 'screenshot' ? details.data : undefined);
  return {
    perf: { status: 'ok', findings: mapPerformance(lhr) },
    screenshot: { status: screenshot.id === 'screenshot.unavailable' ? 'failed' : 'ok', findings: [screenshot] },
  };
}

async function scan(url: string): Promise<ScanOutcome> {
  const browser = await connectBrowser();
  try {
    const context = await browser.createBrowserContext();
    return await auditPage(url, await context.newPage());
  } finally {
    // Disconnecting ends the session and the launcher removes its entire profile.
    await browser.disconnect();
  }
}

if (parentPort) parentPort.postMessage(await scan(workerData));
