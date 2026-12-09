package scoring

import (
	"encoding/json"
	"testing"
)

func TestCalculate(t *testing.T) {
	if ScoreVersion != 2 {
		t.Fatalf("ScoreVersion = %d, want 2", ScoreVersion)
	}
	headers := func(severities ...string) CheckResult {
		return result("headers", "ok", severities...)
	}
	dns := func(severities ...string) CheckResult {
		return result("dns_tls", "ok", severities...)
	}
	for _, tt := range []struct {
		name   string
		checks []CheckResult
		want   string
	}{
		{"clean A and no penalty for info or pass", []CheckResult{headers("info", "pass"), dns()}, `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":100}}`},
		{"one warning and exact average", []CheckResult{headers("warning"), dns()}, `{"overall":92.5,"grade":"A","checks":{"headers":85,"dns_tls":100}}`},
		{"one available check gets B", []CheckResult{dns("warning")}, `{"overall":85,"grade":"B","checks":{"headers":null,"dns_tls":85}}`},
		{"two warnings get C", []CheckResult{headers("warning", "warning")}, `{"overall":70,"grade":"C","checks":{"headers":70,"dns_tls":null}}`},
		{"critical caps B at C", []CheckResult{headers("critical"), dns()}, `{"overall":80,"grade":"C","checks":{"headers":60,"dns_tls":100}}`},
		{"critical leaves D at D", []CheckResult{headers("critical")}, `{"overall":60,"grade":"D","checks":{"headers":60,"dns_tls":null}}`},
		{"critical and warning add up", []CheckResult{headers("critical", "warning")}, `{"overall":45,"grade":"F","checks":{"headers":45,"dns_tls":null}}`},
		{"score floors at zero before averaging", []CheckResult{headers("critical", "critical", "critical"), dns()}, `{"overall":50,"grade":"F","checks":{"headers":0,"dns_tls":100}}`},
		{"failed critical does not cap the grade", []CheckResult{result("headers", "failed", "critical"), dns()}, `{"overall":100,"grade":"A","checks":{"headers":null,"dns_tls":100}}`},
		{"timed out critical does not cap the grade", []CheckResult{headers("warning"), result("dns_tls", "timeout", "critical")}, `{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}`},
		{"blocked critical does not cap the grade", []CheckResult{result("headers", "blocked", "critical"), dns()}, `{"overall":100,"grade":"A","checks":{"headers":null,"dns_tls":100}}`},
		{"tech cannot cap the grade", []CheckResult{headers(), result("tech", "ok", "critical", "warning")}, `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":null}}`},
		{"no available checks", []CheckResult{result("headers", "timeout", "critical"), result("tech", "ok")}, `{"overall":null,"grade":null,"checks":{"headers":null,"dns_tls":null}}`},
		{"no results", nil, `{"overall":null,"grade":null,"checks":{"headers":null,"dns_tls":null}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(Calculate(tt.checks))
			if err != nil || string(got) != tt.want {
				t.Fatalf("Calculate = %s, err = %v, want %s", got, err, tt.want)
			}
		})
	}
}

func TestCalculatePerformance(t *testing.T) {
	for _, tc := range []struct {
		name, status, evidence, severity, want string
	}{
		{"average three checks", "ok", `"70/100"`, "warning", `{"overall":90,"grade":"A","checks":{"headers":100,"dns_tls":100,"perf":70}}`},
		{"zero is a score", "ok", `"0/100"`, "critical", `{"overall":66.66666666666667,"grade":"D","checks":{"headers":100,"dns_tls":100,"perf":0}}`},
		{"critical cap", "ok", `"85/100"`, "critical", `{"overall":95,"grade":"C","checks":{"headers":100,"dns_tls":100,"perf":85}}`},
		{"failed check", "timeout", `"20/100"`, "critical", `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":100}}`},
		{"out of range", "ok", `"101/100"`, "critical", `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":100}}`},
		{"non-string evidence", "ok", `{"score":100}`, "critical", `{"overall":100,"grade":"A","checks":{"headers":100,"dns_tls":100}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var perf []Finding
			if err := json.Unmarshal([]byte(`[{"id":"perf.score","severity":"info","evidence":`+tc.evidence+`},{"id":"perf.lcp","severity":"`+tc.severity+`","evidence":"2 s"}]`), &perf); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(Calculate([]CheckResult{
				result("headers", "ok"), result("dns_tls", "ok"), result("screenshot", "ok", "critical"),
				{Check: "perf", Status: tc.status, Findings: perf},
			}))
			if err != nil || string(got) != tc.want {
				t.Fatalf("score = %s, err = %v, want %s", got, err, tc.want)
			}
		})
	}
}

func TestBotProtectionLeavesOnlyIndependentScores(t *testing.T) {
	headers := result("headers", "ok", "critical")
	headers.BlockedByBotProtection = true
	perf := CheckResult{Check: "perf", Status: "ok", BlockedByBotProtection: true, Findings: []Finding{
		{ID: "perf.score", Severity: "critical", Evidence: json.RawMessage(`"20/100"`)},
	}}
	dns := result("dns_tls", "ok")
	checks := []CheckResult{headers, perf, dns}
	if scores := Calculate(checks); scores.Grade == nil || *scores.Grade != "A" || scores.Checks.Headers != nil ||
		scores.Checks.Perf != nil || scores.Checks.DNSTLS == nil || *scores.Checks.DNSTLS != 100 {
		t.Fatalf("DNS/TLS should be the only score: %+v", scores)
	}
	checks[2].Status = "failed"
	if scores := Calculate(checks); scores.Grade != nil || scores.Overall != nil {
		t.Fatalf("expected no grade: %+v", scores)
	}
}

func result(check, status string, severities ...string) CheckResult {
	result := CheckResult{Check: check, Status: status}
	for _, severity := range severities {
		result.Findings = append(result.Findings, Finding{Severity: severity})
	}
	return result
}
