package worker

import (
	"regexp"
	"strconv"
	"strings"
)

type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Evidence string `json:"evidence,omitempty"`
}

var versionPattern = regexp.MustCompile(`(?i)(?:^|[/\s(])v?[0-9]+(?:\.[0-9a-z]+)*\b|[a-z][0-9]+\.[0-9]+`)

func evaluate(headers map[string][]string, scheme string) []Finding {
	value := func(name string) string { return strings.Join(headers[name], ", ") }
	var findings []Finding
	if scheme == "https" {
		// Browsers use the first HSTS header field when a response sends more than one.
		var hsts string
		if values := headers["Strict-Transport-Security"]; len(values) != 0 {
			hsts = values[0]
		}
		switch {
		case strings.TrimSpace(hsts) == "":
			findings = append(findings, finding("hsts_missing", "warning", "Strict-Transport-Security is missing", hsts))
		case !strongHSTS(hsts):
			findings = append(findings, finding("hsts_weak", "warning", "Strict-Transport-Security needs a max-age of at least 180 days", hsts))
		default:
			findings = append(findings, finding("hsts_present", "pass", "Strict-Transport-Security is enabled", hsts))
		}
	}
	csp := value("Content-Security-Policy")
	nosniff := value("X-Content-Type-Options")
	frame := value("X-Frame-Options")
	findings = append(findings,
		presence("csp", "Content-Security-Policy", "warning", csp),
		checked("nosniff", "X-Content-Type-Options uses nosniff", "X-Content-Type-Options nosniff is missing", "warning",
			nosniff, strings.EqualFold(strings.TrimSpace(nosniff), "nosniff")),
	)
	frameOK := strings.EqualFold(strings.TrimSpace(frame), "deny") || strings.EqualFold(strings.TrimSpace(frame), "sameorigin")
	if !frameOK && hasFrameAncestors(csp) {
		frame, frameOK = csp, true
	}
	findings = append(findings,
		checked("frame_protection", "Framing restrictions are present", "Framing restrictions are missing", "warning", frame, frameOK),
		presence("referrer_policy", "Referrer-Policy", "info", value("Referrer-Policy")),
		presence("permissions_policy", "Permissions-Policy", "info", value("Permissions-Policy")),
	)
	for _, header := range []struct{ name, id string }{{"Server", "server"}, {"X-Powered-By", "powered_by"}} {
		evidence := value(header.name)
		if strings.TrimSpace(evidence) == "" {
			continue
		}
		if versionPattern.MatchString(evidence) {
			findings = append(findings, finding(header.id+"_version", "info", header.name+" exposes a version", evidence))
		} else {
			findings = append(findings, finding(header.id+"_present", "pass", header.name+" hides the version", evidence))
		}
	}
	return findings
}

func strongHSTS(value string) bool {
	found := false
	for directive := range strings.SplitSeq(value, ";") {
		name, age, _ := strings.Cut(directive, "=")
		if !strings.EqualFold(strings.TrimSpace(name), "max-age") {
			continue
		}
		age = strings.TrimSpace(age)
		if len(age) >= 2 && age[0] == '"' && age[len(age)-1] == '"' {
			age = age[1 : len(age)-1]
		}
		seconds, err := strconv.ParseUint(age, 10, 64)
		if found || err != nil || seconds < 15552000 {
			return false
		}
		found = true
	}
	return found
}

func hasFrameAncestors(csp string) bool {
	for _, directive := range strings.FieldsFunc(csp, func(r rune) bool { return r == ';' || r == ',' }) {
		fields := strings.Fields(directive)
		if len(fields) > 1 && strings.EqualFold(fields[0], "frame-ancestors") {
			return true
		}
	}
	return false
}

func presence(id, name, severity, value string) Finding {
	return checked(id, name+" is present", name+" is missing", severity, value, strings.TrimSpace(value) != "")
}

func checked(id, passTitle, missingTitle, severity, value string, ok bool) Finding {
	if ok {
		return finding(id+"_present", "pass", passTitle, value)
	}
	return finding(id+"_missing", severity, missingTitle, value)
}

func finding(id, severity, title, evidence string) Finding {
	return Finding{ID: "headers." + id, Severity: severity, Title: title, Evidence: limitEvidence(evidence)}
}

func limitEvidence(evidence string) string {
	count := 0
	for i := range evidence {
		if count == 200 {
			return evidence[:i]
		}
		count++
	}
	return evidence
}
