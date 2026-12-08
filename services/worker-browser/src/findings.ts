import type { CheckResult, Finding } from './contracts.ts';

const metrics = [
  ['largest-contentful-paint', 'perf.lcp', 'Largest Contentful Paint'],
  ['cumulative-layout-shift', 'perf.cls', 'Cumulative Layout Shift'],
  ['total-blocking-time', 'perf.tbt', 'Total Blocking Time'],
  ['first-contentful-paint', 'perf.fcp', 'First Contentful Paint'],
  ['speed-index', 'perf.speed_index', 'Speed Index'],
] as const;

interface PerformanceReport {
  categories: { performance?: { score: number | null } };
  audits: Record<string, { score: number | null; displayValue?: string }>;
}

export interface ScanOutcome {
  perf: CheckResult;
  screenshot: CheckResult;
}

function severity(score: number): Finding['severity'] {
  if (score >= 0.9) return 'pass';
  return score >= 0.5 ? 'warning' : 'critical';
}

export function mapPerformance(report: PerformanceReport): Finding[] {
  const score = report.categories.performance?.score;
  if (score === undefined || score === null) throw new Error('Missing Lighthouse performance score');
  const overall = Math.round(score * 100);
  return [
    { id: 'perf.score', title: 'Performance score', severity: severity(overall / 100), evidence: `${overall}/100` },
    ...metrics.map(([auditID, id, title]): Finding => {
      const audit = report.audits[auditID];
      return { id, title, severity: typeof audit?.score === 'number' ? severity(audit.score) : 'info',
        ...(audit?.displayValue === undefined ? {} : { evidence: audit.displayValue }) };
    }),
  ];
}

const jpegPrefix = 'data:image/jpeg;base64,';
const maxScreenshotBytes = 200_000;

function jpegWidth(jpeg: Buffer): number | undefined {
  if (jpeg.length < 4 || jpeg.readUInt16BE(0) !== 0xffd8) return;
  for (let offset = 2; offset + 4 <= jpeg.length;) {
    if (jpeg[offset] !== 0xff) return;
    const marker = jpeg[offset + 1];
    if (marker === 0xff) { offset++; continue; }
    if (marker === 0xda || marker === 0xd9) return;
    const length = jpeg.readUInt16BE(offset + 2);
    if (length < 2 || offset + 2 + length > jpeg.length) return;
    // SOF markers carry the encoded dimensions, regardless of CSS size or device scale.
    if (marker >= 0xc0 && marker <= 0xcf && ![0xc4, 0xc8, 0xcc].includes(marker)) {
      return length >= 8 ? jpeg.readUInt16BE(offset + 7) : undefined;
    }
    offset += 2 + length;
  }
}

export function mapScreenshot(data?: string): Finding {
  if (data?.startsWith(jpegPrefix)) {
    if (Buffer.byteLength(data) > maxScreenshotBytes) {
      return { id: 'screenshot.omitted', severity: 'info', title: 'Screenshot exceeded 200 KB' };
    }
    const width = jpegWidth(Buffer.from(data.slice(jpegPrefix.length), 'base64'));
    if (width && width <= 800) return { id: 'screenshot.jpeg', severity: 'info', title: 'Screenshot', evidence: data };
    if (width) return { id: 'screenshot.omitted', severity: 'info', title: 'Screenshot exceeded 800 px' };
  }
  return { id: 'screenshot.unavailable', severity: 'info', title: 'Screenshot unavailable' };
}

export function siteFailure(status: 'failed' | 'timeout'): ScanOutcome {
  const error = status === 'timeout' ? 'Browser scan timed out.' : 'The browser could not load the website.';
  return { perf: { status, error, findings: [] }, screenshot: { status, error, findings: [] } };
}
