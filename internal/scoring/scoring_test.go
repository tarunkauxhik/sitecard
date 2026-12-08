package scoring

import (
	"encoding/json"
	"testing"
)

func TestCalculate(t *testing.T) {
	if ScoreVersion != 1 {
		t.Fatalf("ScoreVersion = %d, want 1", ScoreVersion)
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

func result(check, status string, severities ...string) CheckResult {
	result := CheckResult{Check: check, Status: status}
	for _, severity := range severities {
		result.Findings = append(result.Findings, Finding{Severity: severity})
	}
	return result
}
