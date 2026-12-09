package worker

import (
	"net/http"
	"regexp"
	"strings"
)

var (
	cloudflareTitle = regexp.MustCompile(`<title\b[^>]*>\s*just a moment(?:\.{3}|…)\s*</title\s*>`)
	dataDomePage    = regexp.MustCompile(`\.captcha-delivery\.com(?:[/"'\s]|$)|\bdata-dd-response-page\s*=\s*["'](?:captcha|hard-block|device-check)["']`)
	humanPage       = regexp.MustCompile(`\b(?:id|content)\s*=\s*["']px-captcha["']|//captcha\.px-(?:cdn|cloud)\.net/`)
	awsWAFPage      = regexp.MustCompile(`//[a-z0-9.-]+\.awswaf\.com/(?:[^"'<>?/\s]+/)*(?:challenge|captcha)\.js(?:[?"'\s]|$)`)
)

func detectBotProtection(status int, headers http.Header, body []byte) string {
	if strings.EqualFold(strings.TrimSpace(headers.Get("Cf-Mitigated")), "challenge") {
		return "Cloudflare"
	}

	html := strings.ToLower(string(body))
	if strings.Contains(html, "/cdn-cgi/challenge-platform/") && cloudflareTitle.MatchString(html) {
		return "Cloudflare"
	}
	// Vendor assets and cookies also appear on pages that loaded successfully.
	if status != http.StatusAccepted && status != http.StatusForbidden && status != http.StatusMethodNotAllowed {
		return ""
	}

	switch strings.ToLower(strings.TrimSpace(headers.Get("X-Amzn-Waf-Action"))) {
	case "challenge", "captcha", "block":
		return "AWS WAF"
	}
	switch {
	case strings.Contains(html, "errors.edgesuite.net/") && strings.Contains(html, "reference #"):
		return "Akamai"
	case strings.Contains(html, "incapsula incident id") ||
		strings.Contains(html, "/_incapsula_resource?") && strings.Contains(html, "incident_id="):
		return "Imperva/Incapsula"
	case dataDomePage.MatchString(html):
		return "DataDome"
	case humanPage.MatchString(html):
		return "PerimeterX/HUMAN"
	case awsWAFPage.MatchString(html):
		return "AWS WAF"
	}
	return ""
}
