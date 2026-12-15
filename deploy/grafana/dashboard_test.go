// Package grafana holds the Sitecard dashboard. This test keeps its queries in step with the
// metrics the services emit, because a renamed metric only shows up in Grafana as an empty panel.
package grafana

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const root = "../.."

type instrument struct{ name, kind, unit string }

// backendNames converts an OTel metric the way Prometheus backends do on OTLP ingest: dots become
// underscores, the unit becomes a suffix, monotonic counters end in _total, and gauges with unit 1
// end in _ratio. Checked against Prometheus 3.17.
func backendNames(m instrument) ([]string, error) {
	name := strings.ReplaceAll(m.name, ".", "_")
	switch {
	case m.unit == "s":
		name += "_seconds"
	case m.unit == "ms":
		name += "_milliseconds"
	case m.unit == "1" && m.kind == "Gauge":
		name += "_ratio"
	case m.unit != "" && m.unit != "1" && !strings.HasPrefix(m.unit, "{"):
		return nil, fmt.Errorf("%s: add the Prometheus suffix for unit %q here", m.name, m.unit)
	}
	switch m.kind {
	case "Counter":
		return []string{name + "_total"}, nil
	case "Histogram":
		return []string{name + "_bucket", name + "_count", name + "_sum"}, nil
	}
	return []string{name}, nil
}

var (
	goConstructor = regexp.MustCompile(`^(?:Int64|Float64)(?:Observable)?(Counter|UpDownCounter|Histogram|Gauge)$`)
	tsConstructor = regexp.MustCompile(`\.create(?:Observable)?(Counter|UpDownCounter|Histogram|Gauge)\(`)
	tsName        = regexp.MustCompile(`^'([^']+)'`)
	tsUnit        = regexp.MustCompile(`\bunit: '([^']*)'`)
)

// goInstruments reads every instrument constructor in one Go file.
func goInstruments(path string, source []byte) (found []instrument, err error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
	if err != nil {
		return nil, err
	}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		kind := goConstructor.FindStringSubmatch(selector.Sel.Name)
		if kind == nil || len(call.Args) == 0 {
			return true
		}
		name, ok := stringLiteral(call.Args[0])
		if !ok {
			err = fmt.Errorf("%s: metric names must be string literals", path)
			return false
		}
		m := instrument{name: name, kind: kind[1]}
		for _, option := range call.Args[1:] {
			if unit, ok := option.(*ast.CallExpr); ok {
				if s, ok := unit.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "WithUnit" {
					if m.unit, ok = stringLiteral(unit.Args[0]); !ok {
						err = fmt.Errorf("%s: the unit of %s must be a string literal", path, name)
					}
				}
			}
		}
		found = append(found, m)
		return true
	})
	return found, err
}

func stringLiteral(expr ast.Expr) (string, bool) {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(literal.Value)
	return value, err == nil
}

// tsInstruments reads every createX('name', { ... }) call in one TypeScript file.
func tsInstruments(path, source string) (found []instrument, err error) {
	for _, at := range tsConstructor.FindAllStringSubmatchIndex(source, -1) {
		call, _, closed := strings.Cut(source[at[1]:], "})")
		name := tsName.FindStringSubmatch(call)
		if !closed || name == nil {
			return nil, fmt.Errorf("%s: write metrics as createX('name', { ... })", path)
		}
		m := instrument{name: name[1], kind: source[at[2]:at[3]]}
		if unit := tsUnit.FindStringSubmatch(call); unit != nil {
			m.unit = unit[1]
		}
		found = append(found, m)
	}
	return found, nil
}

// emitted returns every metric in the services' source plus the collector's own.
func emitted(t *testing.T) []instrument {
	t.Helper()
	var all []instrument
	for _, dir := range []string{"internal", "services"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if slices.Contains([]string{"node_modules", "test", "tmp", "dist"}, entry.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			isGo := strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go")
			if !isGo && !strings.HasSuffix(path, ".ts") {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var found []instrument
			if isGo {
				found, err = goInstruments(path, source)
			} else {
				found, err = tsInstruments(path, string(source))
			}
			all = append(all, found...)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// The collector's kafka_metrics receiver adds these; names, kinds and units are from its metadata.yaml.
	config, err := os.ReadFile(filepath.Join(root, "deploy/otel/collector.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []instrument{{"kafka.consumer_group.lag_sum", "Gauge", "1"}, {"kafka.consumer_group.members", "UpDownCounter", "{members}"}} {
		disabled := regexp.MustCompile(regexp.QuoteMeta(m.name) + `:\s+enabled: false`)
		if strings.Contains(string(config), "kafka_metrics:") && !disabled.Match(config) {
			all = append(all, m)
		}
	}
	return all
}

var (
	quoted   = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	matchers = regexp.MustCompile(`\{[^{}]*\}`)
	ranges   = regexp.MustCompile(`\[[^\]]*\]`)
	labels   = regexp.MustCompile(`\b(?:by|without|on|ignoring|group_left|group_right)\s*\([^)]*\)`)
	names    = regexp.MustCompile(`[a-zA-Z_:][a-zA-Z0-9_:]*(\s*\()?`)
	numbers  = regexp.MustCompile(`\b[0-9][0-9.]*(?:[eE][+-]?[0-9]+)?[smhdwy]?\b`)
	keywords = []string{"and", "or", "unless", "offset", "bool", "by", "without"}
)

// metricNames returns the metrics a PromQL query reads: every name left once strings, label lists,
// ranges and function calls are gone.
func metricNames(expr string) []string {
	for _, part := range []*regexp.Regexp{quoted, matchers, ranges, labels, numbers} {
		expr = part.ReplaceAllString(expr, " ")
	}
	var found []string
	for _, name := range names.FindAllString(expr, -1) {
		if !strings.HasSuffix(name, "(") && !slices.Contains(keywords, name) {
			found = append(found, name)
		}
	}
	return found
}

type dashboard struct {
	Title      string  `json:"title"`
	Panels     []panel `json:"panels"`
	Templating struct {
		List []struct{ Name, Type, Query string } `json:"list"`
	} `json:"templating"`
}

type panel struct {
	ID      int                     `json:"id"`
	Type    string                  `json:"type"`
	Title   string                  `json:"title"`
	Panels  []panel                 `json:"panels"`
	Targets []struct{ Expr string } `json:"targets"`
}

// check returns every problem in a dashboard, given the metric names the backend will hold.
func check(source []byte, known []string) (problems []string) {
	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	var board dashboard
	var raw any
	if err := json.Unmarshal(source, &board); err != nil {
		return []string{"invalid JSON: " + err.Error()}
	}
	if err := json.Unmarshal(source, &raw); err != nil {
		return []string{"invalid JSON: " + err.Error()}
	}
	if board.Title == "" {
		report("the dashboard has no title")
	}
	variable := false
	for _, v := range board.Templating.List {
		variable = variable || v.Name == "datasource" && v.Type == "datasource" && v.Query == "prometheus"
	}
	if !variable {
		report("the Prometheus data source variable is missing")
	}

	// A hardcoded UID works only in the Grafana it was exported from.
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				walk(item)
			}
		case map[string]any:
			for key, item := range value {
				if source, ok := item.(map[string]any); key == "datasource" && (!ok || source["uid"] != "${datasource}") {
					report("hardcoded data source: %v", item)
				}
				walk(item)
			}
		}
	}
	walk(raw)

	ids := map[int]bool{}
	var visit func([]panel)
	visit = func(panels []panel) {
		for _, p := range panels {
			if ids[p.ID] {
				report("%s: duplicate panel id %d", p.Title, p.ID)
			}
			ids[p.ID] = true
			visit(p.Panels)
			if p.Type != "row" && p.Type != "text" && len(p.Targets) == 0 {
				report("%s: no queries", p.Title)
			}
			for _, target := range p.Targets {
				metrics := metricNames(target.Expr)
				if len(metrics) == 0 {
					report("%s: query reads no metric: %q", p.Title, target.Expr)
				}
				for _, name := range metrics {
					if !slices.Contains(known, name) {
						report("%s: no service emits %s", p.Title, name)
					}
				}
			}
		}
	}
	visit(board.Panels)
	return problems
}

func knownNames(t *testing.T) []string {
	t.Helper()
	kinds := map[string]instrument{}
	var known []string
	for _, m := range emitted(t) {
		// Several services share a name, and the backend merges them into one metric.
		if first, ok := kinds[m.name]; ok && first != m {
			t.Errorf("%s is declared as both %v and %v", m.name, first, m)
		}
		kinds[m.name] = m
		converted, err := backendNames(m)
		if err != nil {
			t.Error(err)
		}
		known = append(known, converted...)
	}
	return known
}

func TestDashboardQueriesUseEmittedMetrics(t *testing.T) {
	source, err := os.ReadFile("sitecard-dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range check(source, knownNames(t)) {
		t.Error(problem)
	}
}

// These names came from Prometheus 3.17 after it ingested each metric over OTLP. Finding all of
// them also proves the scan of the Go, TypeScript and collector sources works.
func TestBackendNamesMatchPrometheus(t *testing.T) {
	known := knownNames(t)
	for _, name := range []string{
		"sitecard_scan_submissions_total", "sitecard_scan_duration_seconds_bucket", "sitecard_cache_hits_total",
		"sitecard_ratelimit_rejections_total", "sitecard_http_requests_total", "sitecard_browser_quota_used",
		"sitecard_browser_quota_limit", "sitecard_outbox_pending", "sitecard_outbox_oldest_age_seconds",
		"sitecard_dlq_messages_total", "sitecard_check_duration_milliseconds_bucket", "sitecard_ai_reports_total",
		"sitecard_ai_latency_milliseconds_bucket", "sitecard_ai_ready_time_seconds_bucket", "sitecard_ai_tokens_bucket",
		"sitecard_worker_last_success_seconds", "kafka_consumer_group_lag_sum_ratio",
	} {
		if !slices.Contains(known, name) {
			t.Errorf("%s was not derived from the source", name)
		}
	}
}

func TestCheckFindsBrokenDashboards(t *testing.T) {
	known := []string{"a_total", "b_bucket"}
	board := func(uid, expr string) []byte {
		encoded, _ := json.Marshal(expr)
		return fmt.Appendf(nil, `{"title":"T","templating":{"list":[{"name":"datasource","type":"datasource","query":"prometheus"}]},
			"panels":[{"id":1,"type":"stat","title":"P","datasource":{"uid":%q},"targets":[{"expr":%s}]}]}`, uid, encoded)
	}
	const variable = "${datasource}"
	for _, test := range []struct {
		name, want string
		source     []byte
	}{
		{"valid", "", board(variable, `histogram_quantile(0.95, sum by (le, x) (rate(b_bucket{x=~"a{2} or c"}[$window]))) / on () group_left () sum(a_total) or vector(0)`)},
		{"unknown metric", "no service emits c_total", board(variable, `sum(rate(a_total[5m])) / sum(rate(c_total[5m]))`)},
		{"missing suffix", "no service emits a", board(variable, `rate(a[5m])`)},
		{"no metric", "reads no metric", board(variable, `vector(1)`)},
		{"hardcoded data source", "hardcoded data source", board("abc123", `a_total`)},
		{"invalid JSON", "invalid JSON", []byte(`{"title":`)},
		{"no variable", "variable is missing", []byte(`{"title":"T"}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := strings.Join(check(test.source, known), "; ")
			if test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Fatalf("problems = %q, want %q", got, test.want)
			}
		})
	}
}
