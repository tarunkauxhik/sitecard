package scoring

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ScoreVersion changes when scoring or a scored check changes. Reports from
// another version are not reused from the cache.
const ScoreVersion = 3

type Finding struct {
	ID       string          `json:"id"`
	Severity string          `json:"severity"`
	Evidence json.RawMessage `json:"evidence"`
}

type CheckResult struct {
	Check                  string
	Status                 string
	Findings               []Finding
	BlockedByBotProtection bool
}

type CheckScores struct {
	Headers *int `json:"headers"`
	DNSTLS  *int `json:"dns_tls"`
	Perf    *int `json:"perf,omitempty"`
}

type Scores struct {
	Overall *float64    `json:"overall"`
	Grade   *string     `json:"grade"`
	Checks  CheckScores `json:"checks"`
}

func Calculate(results []CheckResult) Scores {
	var scores Scores
	var hasCritical bool
	var total, count int
	for _, result := range results {
		if result.Status != "ok" || result.BlockedByBotProtection {
			continue
		}
		var checkScore **int
		score := 100
		switch result.Check {
		case "headers":
			checkScore = &scores.Checks.Headers
		case "dns_tls":
			checkScore = &scores.Checks.DNSTLS
		case "perf":
			var ok bool
			score, ok = performanceScore(result.Findings)
			if !ok {
				continue
			}
			checkScore = &scores.Checks.Perf
		default:
			continue
		}

		penalty := 0
		for _, finding := range result.Findings {
			switch finding.Severity {
			case "critical":
				hasCritical = true
				penalty += 40
			case "warning":
				penalty += 15
			}
		}
		if result.Check != "perf" {
			score = max(0, score-penalty)
		}
		*checkScore = &score
		total += score
		count++
	}
	if count == 0 {
		return scores
	}

	overall := float64(total) / float64(count)
	grade := "F"
	switch {
	case overall >= 90 && !hasCritical:
		grade = "A"
	case overall >= 80 && !hasCritical:
		grade = "B"
	case overall >= 70:
		grade = "C"
	case overall >= 60:
		grade = "D"
	}
	scores.Overall = &overall
	scores.Grade = &grade
	return scores
}

func performanceScore(findings []Finding) (int, bool) {
	for _, finding := range findings {
		if finding.ID != "perf.score" {
			continue
		}
		var evidence string
		if json.Unmarshal(finding.Evidence, &evidence) != nil {
			continue
		}
		value, ok := strings.CutSuffix(evidence, "/100")
		score, err := strconv.Atoi(value)
		if ok && err == nil && score >= 0 && score <= 100 && strconv.Itoa(score) == value {
			return score, true
		}
	}
	return 0, false
}
