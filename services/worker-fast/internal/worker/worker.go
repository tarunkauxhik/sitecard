package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	resultsTopic = "scan.results"
	userAgent    = "SitecardBot/0.1 (+https://viratkohli.tech)"
	checkTimeout = 10 * time.Second
	publishLimit = 10 * time.Second
	maxBodyBytes = 1 << 20
)

var scanIDFormat = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type task struct {
	Version  int             `json:"version"`
	ScanID   string          `json:"scan_id"`
	Kind     string          `json:"kind"`
	URL      string          `json:"url"`
	Deadline *time.Time      `json:"deadline"`
	Attempt  int             `json:"attempt"`
	TraceID  json.RawMessage `json:"trace_id"`
}

type Result struct {
	Version                int       `json:"version"`
	ScanID                 string    `json:"scan_id"`
	Check                  string    `json:"check"`
	Status                 string    `json:"status"`
	DurationMS             int64     `json:"duration_ms"`
	Error                  string    `json:"error,omitempty"`
	Findings               []Finding `json:"findings"`
	BlockedByBotProtection bool      `json:"blocked_by_bot_protection,omitempty"`
}

type fetchedResponse struct {
	headers     http.Header
	cookieNames []string
	body        []byte
	scheme      string
	host        string
	statusCode  int
}

type Worker struct {
	client    *http.Client
	dnsTLS    func(context.Context, string) ([]Finding, error)
	publisher bus.Publisher
	logger    *slog.Logger
}

func New(guard *netguard.Guard, client *http.Client, publisher bus.Publisher, logger *slog.Logger) *Worker {
	check := dnsTLSCheck{dial: guard.DialContext, http: client.Transport, lookup: guard.LookupHost}
	return &Worker{client: client, dnsTLS: check.run, publisher: publisher, logger: logger}
}

func (w *Worker) Handle(ctx context.Context, msg bus.Message) error {
	var scan task
	if err := json.Unmarshal(msg.Value, &scan); err != nil {
		return fmt.Errorf("%w: cannot decode fast task", bus.ErrPoison)
	}
	target, err := url.Parse(scan.URL)
	if scan.Version != 1 || scan.Kind != "fast" || !scanIDFormat.MatchString(scan.ScanID) ||
		scan.Deadline == nil || scan.Attempt < 1 || (len(scan.TraceID) > 0 && scan.TraceID[0] != '"') ||
		err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return fmt.Errorf("%w: invalid fast task", bus.ErrPoison)
	}

	var checks sync.WaitGroup
	var responseErr, dnsErr error
	checks.Go(func() {
		responseErr = w.runChecks(ctx, scan, func(ctx context.Context, results []Result) {
			w.checkResponse(ctx, scan.URL, &results[0], &results[1])
		}, "headers", "tech")
	})
	checks.Go(func() {
		dnsErr = w.runChecks(ctx, scan, func(ctx context.Context, results []Result) {
			result := &results[0]
			findings, err := w.dnsTLS(ctx, target.Hostname())
			if findings != nil {
				result.Findings = findings
			}
			if err != nil {
				result.Status, result.Error = fetchFailure(ctx, err)
			}
		}, "dns_tls")
	})
	checks.Wait()
	return errors.Join(responseErr, dnsErr)
}

func (w *Worker) checkResponse(ctx context.Context, target string, headers, tech *Result) {
	response, err := w.fetch(ctx, target)
	if err != nil {
		headers.Status, headers.Error = fetchFailure(ctx, err)
	} else if vendor := detectBotProtection(response.statusCode, response.headers, response.body); vendor != "" {
		headers.Status = "blocked"
		headers.BlockedByBotProtection, tech.BlockedByBotProtection = true, true
		headers.Findings = []Finding{{ID: "bot_protection.blocked", Severity: "warning",
			Title: fmt.Sprintf("Bot protection blocked the scan (%s)", vendor), Evidence: vendor}}
	} else {
		headers.Findings = evaluate(response.headers, response.scheme)
		tech.Findings = evaluateTech(response.host, response.headers, response.cookieNames, response.body)
		if response.statusCode >= 500 && response.statusCode < 600 {
			headers.Status = "failed"
			headers.Error = fmt.Sprintf("The website returned HTTP %d.", response.statusCode)
		}
	}
	tech.Status, tech.Error = headers.Status, headers.Error
}

func (w *Worker) runChecks(ctx context.Context, scan task, check func(context.Context, []Result), names ...string) error {
	// Headers and tech share one GET, so they share one span. The span records statuses,
	// never the scanned URL, and the guarded HTTP client sends no trace headers to the site.
	ctx, span := telemetry.Tracer().Start(ctx, "check "+strings.Join(names, "+"),
		trace.WithAttributes(attribute.String("sitecard.scan_id", scan.ScanID)))
	defer span.End()
	started := time.Now()
	results := make([]Result, len(names))
	for i, name := range names {
		results[i] = Result{Version: 1, ScanID: scan.ScanID, Check: name, Status: "ok", Findings: []Finding{}}
	}
	if !scan.Deadline.After(started) {
		for i := range results {
			results[i].Status, results[i].Error = "timeout", "The scan deadline has passed."
		}
	} else {
		deadline := started.Add(min(scan.Deadline.Sub(started), checkTimeout))
		checkCtx, cancel := context.WithDeadline(ctx, deadline)
		check(checkCtx, results)
		cancel()
	}
	duration := time.Since(started).Milliseconds()
	var publishErr error
	for _, result := range results {
		span.SetAttributes(attribute.String("sitecard.check."+result.Check+".status", result.Status))
		result.DurationMS = duration
		publishErr = errors.Join(publishErr, w.publishResult(ctx, result))
	}
	return publishErr
}

func (w *Worker) publishResult(ctx context.Context, result Result) error {
	payload, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode %s result: %w", result.Check, err)
	}
	// The check deadline limits the website request. A timeout result still needs time to publish.
	publishCtx, cancel := context.WithTimeout(ctx, publishLimit)
	defer cancel()
	if err := w.publisher.Publish(publishCtx, resultsTopic, result.ScanID, payload); err != nil {
		return fmt.Errorf("publish %s result: %w", result.Check, err)
	}
	w.logger.InfoContext(ctx, "published check result", "scan_id", result.ScanID, "check", result.Check, "status", result.Status, "duration_ms", result.DurationMS)
	return nil
}

func (w *Worker) fetch(ctx context.Context, target string) (fetchedResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fetchedResponse{}, fmt.Errorf("prepare response request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := w.client.Do(req)
	if err != nil {
		return fetchedResponse{}, fmt.Errorf("fetch response: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return fetchedResponse{}, fmt.Errorf("read response body: %w", err)
	}
	finalURL := req.URL
	if resp.Request != nil {
		finalURL = resp.Request.URL
	}
	response := fetchedResponse{headers: resp.Header, body: body, scheme: finalURL.Scheme,
		host: finalURL.Hostname(), statusCode: resp.StatusCode}
	for _, cookie := range resp.Cookies() {
		response.cookieNames = append(response.cookieNames, cookie.Name)
	}
	return response, nil
}

func fetchFailure(ctx context.Context, err error) (status, message string) {
	var guardErr *netguard.Error
	if errors.As(err, &guardErr) && guardErr.Code == netguard.BlockedHost {
		return "blocked", guardErr.Error()
	}
	var netErr net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout()) {
		return "timeout", "The response timed out."
	}
	if guardErr != nil && (guardErr.Code == netguard.DNSFailed || guardErr.Code == netguard.InvalidURL) {
		return "failed", guardErr.Error()
	}
	return "failed", "The website could not be fetched."
}
