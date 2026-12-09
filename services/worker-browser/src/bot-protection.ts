import type { ScanOutcome } from './findings.ts';

interface ChallengePage {
  title: string;
  url: string;
  status?: number;
  headers?: Record<string, string>;
  html?: string;
}

export function isChallengeStatus(status?: number): boolean {
  return status === 202 || status === 403 || status === 405;
}

export function isCloudflareTitle(title: string): boolean {
  return /^just a moment(?:\.{3}|…)$/i.test(title.trim());
}

function challengeVendor({ title, url, status, headers, html = '' }: ChallengePage): string | undefined {
  const finalURL = URL.parse(url);
  const host = finalURL?.hostname ?? '';
  const path = finalURL?.pathname.toLowerCase() ?? '';
  html = html.toLowerCase();

  if (headers?.['cf-mitigated']?.trim().toLowerCase() === 'challenge' ||
      (isCloudflareTitle(title) && (path.startsWith('/cdn-cgi/challenge-platform/') || html.includes('/cdn-cgi/challenge-platform/')))) {
    return 'Cloudflare';
  }
  if (host === 'errors.edgesuite.net') return 'Akamai';
  if (path === '/_incapsula_resource' && (finalURL?.searchParams.has('incident_id') || /^request unsuccessful/i.test(title))) {
    return 'Imperva/Incapsula';
  }
  if (host.endsWith('.captcha-delivery.com')) return 'DataDome';
  if (host === 'captcha.px-cdn.net' || host === 'captcha.px-cloud.net') return 'PerimeterX/HUMAN';
  if (host.endsWith('.awswaf.com') && (path.endsWith('/challenge.js') || path.endsWith('/captcha.js'))) return 'AWS WAF';

  if (!isChallengeStatus(status)) return;
  if (['challenge', 'captcha', 'block'].includes(headers?.['x-amzn-waf-action']?.trim().toLowerCase() ?? '')) return 'AWS WAF';
  if (html.includes('errors.edgesuite.net/') && html.includes('reference #')) return 'Akamai';
  if (html.includes('incapsula incident id') || (html.includes('/_incapsula_resource?') && html.includes('incident_id='))) {
    return 'Imperva/Incapsula';
  }
  if (/\.captcha-delivery\.com(?:[/"'\s]|$)|\bdata-dd-response-page\s*=\s*["'](?:captcha|hard-block|device-check)["']/.test(html)) {
    return 'DataDome';
  }
  if (/\b(?:id|content)\s*=\s*["']px-captcha["']|\/\/captcha\.px-(?:cdn|cloud)\.net\//.test(html)) {
    return 'PerimeterX/HUMAN';
  }
  if (/\/\/[a-z0-9.-]+\.awswaf\.com\/(?:[^"'<>?/\s]+\/)*(?:challenge|captcha)\.js(?:[?"'\s]|$)/.test(html)) return 'AWS WAF';
}

export function challengeOutcome(page: ChallengePage): ScanOutcome | undefined {
  const vendor = challengeVendor(page);
  if (!vendor) return;
  return {
    perf: {
      status: 'blocked', blocked_by_bot_protection: true,
      findings: [{ id: 'bot_protection.blocked', severity: 'warning',
        title: `Bot protection blocked the scan (${vendor})`, evidence: vendor }],
    },
    screenshot: { status: 'blocked', blocked_by_bot_protection: true, findings: [] },
  };
}
