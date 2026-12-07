package worker

import (
	"strings"
	"testing"
)

func TestEvaluate(t *testing.T) {
	tests := []struct {
		name, scheme string
		headers      map[string][]string
		want         map[string]Finding
	}{
		{
			name: "missing HTTPS headers", scheme: "https",
			want: map[string]Finding{
				"headers.hsts_missing": {Severity: "warning"}, "headers.csp_missing": {Severity: "warning"},
				"headers.nosniff_missing": {Severity: "warning"}, "headers.frame_protection_missing": {Severity: "warning"},
				"headers.referrer_policy_missing": {Severity: "info"}, "headers.permissions_policy_missing": {Severity: "info"},
			},
		},
		{
			name: "good HTTPS headers", scheme: "https",
			headers: map[string][]string{
				"Strict-Transport-Security": {"includeSubDomains; MAX-AGE = 15552000"},
				"Content-Security-Policy":   {"default-src 'self'; frame-ancestors 'none'"},
				"X-Content-Type-Options":    {"NoSniff"},
				"Referrer-Policy":           {"strict-origin-when-cross-origin"},
				"Permissions-Policy":        {"camera=()"},
				"Server":                    {"nginx"},
			},
			want: map[string]Finding{
				"headers.hsts_present":               {Severity: "pass", Evidence: "includeSubDomains; MAX-AGE = 15552000"},
				"headers.csp_present":                {Severity: "pass", Evidence: "default-src 'self'; frame-ancestors 'none'"},
				"headers.nosniff_present":            {Severity: "pass", Evidence: "NoSniff"},
				"headers.frame_protection_present":   {Severity: "pass", Evidence: "default-src 'self'; frame-ancestors 'none'"},
				"headers.referrer_policy_present":    {Severity: "pass", Evidence: "strict-origin-when-cross-origin"},
				"headers.permissions_policy_present": {Severity: "pass", Evidence: "camera=()"},
				"headers.server_present":             {Severity: "pass", Evidence: "nginx"},
			},
		},
		{
			name: "weak headers and versions", scheme: "https",
			headers: map[string][]string{
				"Strict-Transport-Security": {"max-age=15551999"},
				"Content-Security-Policy":   {"default-src 'none'; report-uri /frame-ancestors; frame-ancestors-extra 'none'"},
				"X-Content-Type-Options":    {"sniff"}, "X-Frame-Options": {"ALLOW-FROM https://example.com"},
				"Server": {"Apache/2.4 (Unix)"}, "X-Powered-By": {"PHP/8.2.1"},
			},
			want: map[string]Finding{
				"headers.hsts_weak":                {Severity: "warning", Evidence: "max-age=15551999"},
				"headers.csp_present":              {Severity: "pass", Evidence: "default-src 'none'; report-uri /frame-ancestors; frame-ancestors-extra 'none'"},
				"headers.nosniff_missing":          {Severity: "warning", Evidence: "sniff"},
				"headers.frame_protection_missing": {Severity: "warning", Evidence: "ALLOW-FROM https://example.com"},
				"headers.referrer_policy_missing":  {Severity: "info"}, "headers.permissions_policy_missing": {Severity: "info"},
				"headers.server_version":     {Severity: "info", Evidence: "Apache/2.4 (Unix)"},
				"headers.powered_by_version": {Severity: "info", Evidence: "PHP/8.2.1"},
			},
		},
		{
			name: "HTTP skips HSTS and accepts X-Frame-Options", scheme: "http",
			headers: map[string][]string{
				"Strict-Transport-Security": {"max-age=0"}, "X-Frame-Options": {"sameorigin"},
				"X-Powered-By": {"Express"}, "Referrer-Policy": {strings.Repeat("é", 201)},
			},
			want: map[string]Finding{
				"headers.csp_missing": {Severity: "warning"}, "headers.nosniff_missing": {Severity: "warning"},
				"headers.frame_protection_present":   {Severity: "pass", Evidence: "sameorigin"},
				"headers.referrer_policy_present":    {Severity: "pass", Evidence: strings.Repeat("é", 200)},
				"headers.permissions_policy_missing": {Severity: "info"},
				"headers.powered_by_present":         {Severity: "pass", Evidence: "Express"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := evaluate(tt.headers, tt.scheme)
			if len(findings) != len(tt.want) {
				t.Errorf("got %d findings, want %d", len(findings), len(tt.want))
			}
			seen := make(map[string]bool)
			for _, finding := range findings {
				want, found := tt.want[finding.ID]
				if !found || seen[finding.ID] || finding.Severity != want.Severity || finding.Evidence != want.Evidence || finding.Title == "" {
					t.Errorf("unexpected finding: %+v", finding)
				}
				seen[finding.ID] = true
			}
		})
	}
}
