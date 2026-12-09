package worker

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

type techSource uint8

const (
	techHeader techSource = iota
	techCookie
	techCookiePrefix
	techGenerator
	techAssetPath
	techAssetHost
	techAttribute
	techGitHubPages
)

type techSignal struct {
	source  techSource
	key     string
	pattern string
}

type techRule struct {
	slug, name, category string
	signals              []techSignal
}

var techRules = []techRule{
	{"cloudflare", "Cloudflare", "CDN", []techSignal{
		{source: techHeader, key: "Cf-Ray"},
		{source: techHeader, key: "Server", pattern: "cloudflare"},
	}},
	{"cloudfront", "CloudFront", "CDN", []techSignal{{source: techHeader, key: "X-Amz-Cf-Id"}}},
	{"fastly", "Fastly", "CDN", []techSignal{
		{source: techHeader, key: "X-Fastly-Request-Id"},
		{source: techHeader, key: "X-Served-By"},
	}},
	{"vercel", "Vercel", "Hosting", []techSignal{{source: techHeader, key: "X-Vercel-Id"}}},
	{"netlify", "Netlify", "Hosting", []techSignal{{source: techHeader, key: "X-Nf-Request-Id"}}},
	{"github-pages", "GitHub Pages", "Hosting", []techSignal{{source: techGitHubPages}}},
	{"nginx", "nginx", "Server", []techSignal{{source: techHeader, key: "Server", pattern: "nginx"}}},
	{"apache", "Apache", "Server", []techSignal{{source: techHeader, key: "Server", pattern: "apache"}}},
	{"litespeed", "LiteSpeed", "Server", []techSignal{{source: techHeader, key: "Server", pattern: "litespeed"}}},
	{"nextjs", "Next.js", "Framework", []techSignal{
		{source: techHeader, key: "X-Powered-By", pattern: "next.js"},
		{source: techAssetPath, pattern: "/_next/"},
	}},
	{"express", "Express", "Framework", []techSignal{{source: techHeader, key: "X-Powered-By", pattern: "express"}}},
	{"php", "PHP", "Framework", []techSignal{
		{source: techHeader, key: "X-Powered-By", pattern: "php"},
		{source: techCookie, pattern: "phpsessid"},
	}},
	{"aspnet", "ASP.NET", "Framework", []techSignal{{source: techHeader, key: "X-Powered-By", pattern: "asp.net"}}},
	{"laravel", "Laravel", "Framework", []techSignal{{source: techCookie, pattern: "laravel_session"}}},
	{"nuxt", "Nuxt", "Framework", []techSignal{{source: techAssetPath, pattern: "/_nuxt/"}}},
	{"astro", "Astro", "Framework", []techSignal{{source: techAssetPath, pattern: "/_astro/"}}},
	{"angular", "Angular", "Framework", []techSignal{{source: techAttribute, key: "ng-version"}}},
	{"react", "React", "Framework", []techSignal{{source: techAttribute, key: "data-reactroot"}}},
	{"wordpress", "WordPress", "CMS", []techSignal{
		{source: techGenerator, pattern: "wordpress"},
		{source: techAssetPath, pattern: "/wp-content/"},
		{source: techCookiePrefix, pattern: "wordpress_"},
		{source: techCookiePrefix, pattern: "wp-"},
	}},
	{"ghost", "Ghost", "CMS", []techSignal{{source: techGenerator, pattern: "ghost"}}},
	{"hugo", "Hugo", "CMS", []techSignal{{source: techGenerator, pattern: "hugo"}}},
	{"wix", "Wix", "CMS", []techSignal{{source: techGenerator, pattern: "wix"}}},
	{"drupal", "Drupal", "CMS", []techSignal{{source: techGenerator, pattern: "drupal"}}},
	{"joomla", "Joomla", "CMS", []techSignal{{source: techGenerator, pattern: "joomla"}}},
	{"shopify", "Shopify", "Ecommerce", []techSignal{{source: techAssetHost, pattern: "cdn.shopify.com"}}},
	{"google-tag-manager", "Google Tag Manager", "Analytics", []techSignal{{source: techAssetHost, pattern: "googletagmanager.com"}}},
	{"plausible", "Plausible", "Analytics", []techSignal{{source: techAssetHost, pattern: "plausible.io"}}},
}

type techAsset struct {
	attribute string
	url       *url.URL
}

type techInputs struct {
	host       string
	headers    map[string][]string
	cookies    []string
	generators []string
	assets     []techAsset
	attributes map[string]bool
}

func evaluateTech(host string, headers map[string][]string, cookies []string, body []byte) []Finding {
	inputs := techInputs{host: host, headers: headers, cookies: cookies, attributes: make(map[string]bool)}
	inputs.readHTML(body)
	var findings []Finding
	for _, rule := range techRules {
		for _, signal := range rule.signals {
			evidence, versionShown := inputs.match(signal)
			if evidence == "" {
				continue
			}
			title := rule.category + ": " + rule.name
			if versionShown {
				title += " (version shown)"
			}
			findings = append(findings, Finding{ID: "tech." + rule.slug, Severity: "info", Title: title, Evidence: limitEvidence(evidence)})
			break
		}
	}
	if len(findings) == 0 {
		return []Finding{{ID: "tech.none", Severity: "info", Title: "No technologies detected"}}
	}
	return findings
}

func (in *techInputs) readHTML(body []byte) {
	tokens := html.NewTokenizer(bytes.NewReader(body))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			in.readTag(tokens.Token())
		}
	}
}

func (in *techInputs) readTag(tag html.Token) {
	var generator, content string
	for _, attr := range tag.Attr {
		switch {
		case tag.Data == "script" && attr.Key == "src", tag.Data == "link" && attr.Key == "href":
			assetURL, err := url.Parse(strings.TrimSpace(attr.Val))
			if err == nil && (assetURL.Scheme == "" || assetURL.Scheme == "http" || assetURL.Scheme == "https") {
				assetURL.User, assetURL.RawQuery, assetURL.Fragment, assetURL.ForceQuery = nil, "", "", false
				in.assets = append(in.assets, techAsset{attribute: attr.Key, url: assetURL})
			}
		case tag.Data == "script":
			// The tokenizer treats script bodies as text. Only src supplies a signal on script tags.
		case tag.Data == "meta" && attr.Key == "name":
			generator = attr.Val
		case tag.Data == "meta" && attr.Key == "content":
			content = strings.TrimSpace(attr.Val)
		default:
			in.attributes[attr.Key] = true
		}
	}
	if content != "" && strings.EqualFold(strings.TrimSpace(generator), "generator") {
		in.generators = append(in.generators, content)
	}
}

var generatorVersion = regexp.MustCompile(`(?i)^[\s/!:(-]*(?:version\s+)?v?[0-9]+(?:\.[0-9]+)*\b`)

func (in techInputs) match(signal techSignal) (evidence string, versionShown bool) {
	switch signal.source {
	case techHeader:
		for _, value := range in.headers[signal.key] {
			if signal.pattern == "" {
				return strings.ToLower(signal.key), false
			}
			for part := range strings.SplitSeq(value, ",") {
				part = strings.TrimSpace(part)
				if _, ok := productSuffix(part, signal.pattern); ok {
					return strings.ToLower(signal.key) + ": " + part, false
				}
			}
		}
	case techCookie, techCookiePrefix:
		for _, cookie := range in.cookies {
			if strings.EqualFold(cookie, signal.pattern) ||
				(signal.source == techCookiePrefix && strings.HasPrefix(strings.ToLower(cookie), signal.pattern)) {
				return "cookie: " + cookie, false
			}
		}
	case techGenerator:
		for _, generator := range in.generators {
			if suffix, ok := productSuffix(generator, signal.pattern); ok {
				if evidence == "" {
					evidence = "meta generator: " + generator
				}
				if generatorVersion.MatchString(suffix) {
					return "meta generator: " + generator, true
				}
			}
		}
	case techAssetPath:
		for _, asset := range in.assets {
			if strings.Contains(asset.url.Path, signal.pattern) {
				return asset.attribute + ": " + asset.url.String(), false
			}
		}
	case techAssetHost:
		for _, asset := range in.assets {
			host := strings.TrimSuffix(strings.ToLower(asset.url.Hostname()), ".")
			if host == signal.pattern || strings.HasSuffix(host, "."+signal.pattern) {
				return asset.attribute + ": " + asset.url.String(), false
			}
		}
	case techAttribute:
		if in.attributes[signal.key] {
			return "attribute: " + signal.key, false
		}
	case techGitHubPages:
		host := strings.TrimSuffix(strings.ToLower(in.host), ".")
		if strings.HasSuffix(host, ".github.io") {
			return "host: " + host, false
		}
		server := strings.TrimSpace(strings.Join(in.headers["Server"], ","))
		requestID := strings.TrimSpace(strings.Join(in.headers["X-Github-Request-Id"], ""))
		proxyCache := strings.TrimSpace(strings.Join(in.headers["X-Proxy-Cache"], ""))
		if strings.EqualFold(server, "GitHub.com") && requestID != "" && proxyCache != "" {
			return "server: GitHub.com; x-github-request-id; x-proxy-cache", false
		}
	}
	return evidence, false
}

func productSuffix(value, product string) (string, bool) {
	if len(value) < len(product) || !strings.EqualFold(value[:len(product)], product) {
		return "", false
	}
	suffix := value[len(product):]
	return suffix, suffix == "" || strings.ContainsRune(" \t/.(;!-", rune(suffix[0]))
}
