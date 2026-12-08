package scoring

const ScoreVersion = 1

type Finding struct {
	Severity string `json:"severity"`
}

type CheckResult struct {
	Check    string
	Status   string
	Findings []Finding
}

type CheckScores struct {
	Headers *int `json:"headers"`
	DNSTLS  *int `json:"dns_tls"`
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
		if result.Status != "ok" {
			continue
		}
		var checkScore **int
		switch result.Check {
		case "headers":
			checkScore = &scores.Checks.Headers
		case "dns_tls":
			checkScore = &scores.Checks.DNSTLS
		default:
			continue
		}

		score := 100
		for _, finding := range result.Findings {
			switch finding.Severity {
			case "critical":
				hasCritical = true
				score -= 40
			case "warning":
				score -= 15
			}
		}
		score = max(0, score)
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
