package worker

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTechSignals(t *testing.T) {
	for _, tt := range []struct {
		slug, title   string
		header, value string
		cookie, body  string
	}{
		{slug: "cloudflare", title: "CDN: Cloudflare", header: "cf-ray", value: "request-id"},
		{slug: "vercel", title: "Hosting: Vercel", header: "x-vercel-id", value: "request-id"},
		{slug: "netlify", title: "Hosting: Netlify", header: "x-nf-request-id", value: "request-id"},
		{slug: "cloudfront", title: "CDN: CloudFront", header: "x-amz-cf-id", value: "request-id"},
		{slug: "fastly", title: "CDN: Fastly", header: "x-served-by", value: "cache-test"},
		{slug: "fastly", title: "CDN: Fastly", header: "x-fastly-request-id", value: "request-id"},
		{slug: "nginx", title: "Server: nginx", header: "server", value: "nginx/1.25.2"},
		{slug: "apache", title: "Server: Apache", header: "server", value: "Apache/2.4.59 (Unix)"},
		{slug: "litespeed", title: "Server: LiteSpeed", header: "server", value: "LiteSpeed"},
		{slug: "cloudflare", title: "CDN: Cloudflare", header: "server", value: "cloudflare"},
		{slug: "nextjs", title: "Framework: Next.js", header: "x-powered-by", value: "Next.js"},
		{slug: "express", title: "Framework: Express", header: "x-powered-by", value: "Express"},
		{slug: "php", title: "Framework: PHP", header: "x-powered-by", value: "PHP/8.4"},
		{slug: "aspnet", title: "Framework: ASP.NET", header: "x-powered-by", value: "ASP.NET"},
		{slug: "php", title: "Framework: PHP", cookie: "PHPSESSID"},
		{slug: "laravel", title: "Framework: Laravel", cookie: "laravel_session"},
		{slug: "wordpress", title: "CMS: WordPress", cookie: "wordpress_logged_in_123"},
		{slug: "wordpress", title: "CMS: WordPress", cookie: "wp-settings-1"},
		{slug: "wordpress", title: "CMS: WordPress (version shown)", body: `<meta NAME="Generator" content="WordPress 6.7">`},
		{slug: "ghost", title: "CMS: Ghost (version shown)", body: `<meta content="Ghost 5.99" name=generator>`},
		{slug: "hugo", title: "CMS: Hugo (version shown)", body: `<meta name=generator content="Hugo 0.140.0">`},
		{slug: "wix", title: "CMS: Wix", body: `<meta name=generator content="Wix.com Website Builder">`},
		{slug: "drupal", title: "CMS: Drupal (version shown)", body: `<meta name=generator content="Drupal 10 (https://www.drupal.org)">`},
		{slug: "joomla", title: "CMS: Joomla", body: `<meta name=generator content="Joomla! - Open Source Content Management">`},
		{slug: "nextjs", title: "Framework: Next.js", body: `<link rel="preload" href="/_next/static/app.js">`},
		{slug: "wordpress", title: "CMS: WordPress", body: `<script src="/wp-content/themes/blog/site.js"></script>`},
		{slug: "shopify", title: "Ecommerce: Shopify", body: `<link href="//cdn.shopify.com/site.css">`},
		{slug: "nuxt", title: "Framework: Nuxt", body: `<script src="/_nuxt/app.js"></script>`},
		{slug: "astro", title: "Framework: Astro", body: `<link href="/_astro/site.css">`},
		{slug: "google-tag-manager", title: "Analytics: Google Tag Manager", body: `<script src="https://www.googletagmanager.com/gtm.js"></script>`},
		{slug: "plausible", title: "Analytics: Plausible", body: `<script src="https://plausible.io/js/script.js"></script>`},
		{slug: "angular", title: "Framework: Angular", body: `<app-root ng-version="19.0.0"></app-root>`},
		{slug: "react", title: "Framework: React", body: `<div data-reactroot></div>`},
	} {
		t.Run(tt.slug+"/"+tt.header+tt.cookie+tt.body, func(t *testing.T) {
			headers := http.Header{}
			if tt.header != "" {
				headers.Set(tt.header, tt.value)
			}
			findings := evaluateTech("example.com", headers, []string{tt.cookie}, []byte(tt.body))
			if len(findings) != 1 {
				t.Fatalf("want one finding, got %+v", findings)
			}
			got := findings[0]
			if got.ID != "tech."+tt.slug || got.Title != tt.title || got.Severity != "info" || got.Evidence == "" {
				t.Fatalf("unexpected finding: %+v", got)
			}
		})
	}
}

func TestGitHubPagesSignals(t *testing.T) {
	pagesHeaders := http.Header{"Server": {"GitHub.com"}, "X-Github-Request-Id": {"request-id"}, "X-Proxy-Cache": {"MISS"}}
	for _, tt := range []struct {
		name, finalURL string
		headers        http.Header
		wantPages      bool
	}{
		{"GitHub application", "https://github.com/", http.Header{"Server": {"github.com"}, "X-Github-Request-Id": {"request-id"}}, false},
		{"request ID alone", "https://example.com/", http.Header{"X-Github-Request-Id": {"request-id"}}, false},
		{"Pages headers without the GitHub server", "https://example.com/", http.Header{"X-Github-Request-Id": {"request-id"}, "X-Proxy-Cache": {"MISS"}}, false},
		{"Pages hostname", "https://Example.github.io./", nil, true},
		{"Pages hostname lookalike", "https://example.github.io.example.com/", nil, false},
		{"Pages custom domain", "https://example.com/", pagesHeaders, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			finalRequest, err := http.NewRequest(http.MethodGet, tt.finalURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			w := Worker{client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: tt.headers,
					Body: io.NopCloser(strings.NewReader("")), Request: finalRequest}, nil
			})}}
			headers, tech := Result{Status: "ok"}, Result{Status: "ok"}
			w.checkResponse(t.Context(), "https://redirect.example.com/", &headers, &tech)
			gotPages := slices.ContainsFunc(tech.Findings, func(f Finding) bool { return f.ID == "tech.github-pages" })
			if tech.Status != "ok" || gotPages != tt.wantPages {
				t.Fatalf("Pages detection = %t, want %t, result = %+v", gotPages, tt.wantPages, tech)
			}
		})
	}
}

func TestTechDeduplicatesAndKeepsGeneratorVersion(t *testing.T) {
	body := `<meta name=generator content="WordPress"><link href="/wp-content/theme.css">
<meta name=generator content="WordPress 6.7 ` + strings.Repeat("é", 210) + `">`
	findings := evaluateTech("example.com", nil, []string{"wp-settings-1", "wordpress_logged_in_123"}, []byte(body))
	if len(findings) != 1 || findings[0].Title != "CMS: WordPress (version shown)" {
		t.Fatalf("expected one versioned WordPress finding, got %+v", findings)
	}
	evidence := findings[0].Evidence
	if !strings.Contains(evidence, "WordPress 6.7") || !utf8.ValidString(evidence) || utf8.RuneCountInString(evidence) != 200 {
		t.Fatalf("expected 200 characters of generator evidence, got %q", evidence)
	}
}

func TestTechIgnoresScriptTextAndUnrelatedURLs(t *testing.T) {
	body := `<script>const template = '<meta name="generator" content="Ghost 5"><div data-reactroot></div>';</script>
<script src="https://plausible.io.example.org/example.js?url=/_next/&amp;brand=cdn.shopify.com"></script>
<a href="/wp-content/documentation">Docs</a><!-- <div ng-version="19"></div> -->`
	findings := evaluateTech("example.com", http.Header{"Server": {"not-nginx"}}, []string{"not_php_session"}, []byte(body))
	if len(findings) != 1 || findings[0] != (Finding{ID: "tech.none", Severity: "info", Title: "No technologies detected"}) {
		t.Fatalf("expected a single no-technologies finding, got %+v", findings)
	}
}

func TestTechEvidenceOmitsCookieValuesAndURLQuery(t *testing.T) {
	findings := evaluateTech("example.com", nil, []string{"PHPSESSID"}, []byte(`<script src="https://plausible.io/js/script.js?token=private#private"></script>`))
	if len(findings) != 2 {
		t.Fatalf("want two findings, got %+v", findings)
	}
	for _, finding := range findings {
		if strings.Contains(finding.Evidence, "private") {
			t.Errorf("unexpected sensitive details in evidence %q", finding.Evidence)
		}
	}
}
