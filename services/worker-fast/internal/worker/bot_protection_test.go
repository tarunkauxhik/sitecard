package worker

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDetectBotProtection(t *testing.T) {
	// Reduced response excerpts omit request IDs, cookies, and challenge tokens.
	for _, tc := range []struct {
		name, vendor string
		status       int
		headers      http.Header
		html         string
	}{
		{"Cloudflare header", "Cloudflare", 503, http.Header{"Cf-Mitigated": {"challenge"}}, ""},
		{"Cloudflare HTML", "Cloudflare", 403, nil, `<title>Just a moment...</title><script src="/cdn-cgi/challenge-platform/h/g/orchestrate/chl_page/v1"></script>`},
		{"Akamai", "Akamai", 403, nil, `<title>Access Denied</title><p>Reference #18.redacted</p><p>https://errors.edgesuite.net/18.redacted</p>`},
		{"Imperva", "Imperva/Incapsula", 403, nil, `<iframe src="/_Incapsula_Resource?incident_id=redacted"></iframe><p>Incapsula incident ID: redacted</p>`},
		{"DataDome", "DataDome", 403, nil, `<script>var dd={host:'geo.captcha-delivery.com'};</script>`},
		{"HUMAN", "PerimeterX/HUMAN", 403, nil, `<div id="px-captcha"></div><script src="https://captcha.px-cdn.net/demo/captcha.js"></script>`},
		{"AWS challenge", "AWS WAF", 202, http.Header{"X-Amzn-Waf-Action": {"challenge"}}, ""},
		{"AWS captcha", "AWS WAF", 405, http.Header{"X-Amzn-Waf-Action": {"captcha"}}, ""},
		{"AWS HTML", "AWS WAF", 403, nil, `<script src="https://example.token.awswaf.com/example/challenge.js"></script>`},
		{"ordinary 403", "", 403, nil, `<title>Access Denied</title><p>Sign in to access this page.</p>`},
		{"ordinary 202", "", 202, nil, `<title>Job queued</title>`},
		{"ordinary 405", "", 405, nil, `<title>Method Not Allowed</title>`},
		{"Cloudflare title alone", "", 403, http.Header{"Cf-Ray": {"edge-id"}}, `<title>Just a moment...</title>`},
		{"successful page behind a CDN", "", 200, http.Header{"X-Cdn": {"Incapsula"}}, `<script src="/_Incapsula_Resource"></script>`},
		{"ordinary block with vendor cookie", "", 403, http.Header{"Set-Cookie": {"_abck=redacted", "datadome=redacted"}}, `<title>Forbidden</title>`},
		{"lookalike DataDome host", "", 403, nil, `<iframe src="https://geo.captcha-delivery.com.example.com/captcha/"></iframe>`},
		{"HUMAN marker mentioned as text", "", 403, nil, `<p>Contact support about px-captcha.</p>`},
		{"AWS script path on another host", "", 403, nil, `<a href="https://docs.awswaf.com/">Help</a><script src="/challenge.js"></script>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectBotProtection(tc.status, tc.headers, []byte(tc.html)); got != tc.vendor {
				t.Fatalf("vendor = %q, want %q", got, tc.vendor)
			}
		})
	}
}

func TestWorkerPublishesBotProtection(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		pub := &testPublisher{}
		w := testWorker(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			headers := make(http.Header)
			if blocked {
				headers.Set("Cf-Mitigated", "challenge")
			}
			return &http.Response{StatusCode: 403, Header: headers, Request: r,
				Body: io.NopCloser(strings.NewReader(`<title>Access Denied</title>`))}, nil
		})}, pub)
		if err := w.Handle(t.Context(), taskMessage(t, "https://example.com/", time.Now().Add(time.Second))); err != nil {
			t.Fatal(err)
		}
		for _, check := range []string{"headers", "tech", "dns_tls"} {
			result := pub.checkResult(t, check)
			wantBlocked := blocked && check != "dns_tls"
			if result.BlockedByBotProtection != wantBlocked || (result.Status == "blocked") != wantBlocked {
				t.Fatalf("check %s, challenge %t: %+v", check, blocked, result)
			}
			validateResult(t, pub.values[check])
		}
		if blocked {
			findings := pub.result(t).Findings
			if len(findings) != 1 || findings[0].Severity != "warning" || findings[0].Title != "Bot protection blocked the scan (Cloudflare)" || findings[0].Evidence != "Cloudflare" {
				t.Fatalf("unexpected findings: %+v", findings)
			}
		}
	}
}
