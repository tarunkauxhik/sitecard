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
	"sync"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/bus"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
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
	Version    int       `json:"version"`
	ScanID     string    `json:"scan_id"`
	Check      string    `json:"check"`
	Status     string    `json:"status"`
	DurationMS int64     `json:"duration_ms"`
	Error      string    `json:"error,omitempty"`
	Findings   []Finding `json:"findings"`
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
	var headersErr, dnsErr error
	checks.Go(func() {
		headersErr = w.runCheck(ctx, scan, "headers", func(ctx context.Context, result *Result) {
			findings, statusCode, err := w.fetch(ctx, scan.URL)
			switch {
			case err != nil:
				result.Status, result.Error = fetchFailure(ctx, err)
			case statusCode >= 500 && statusCode < 600:
				result.Status, result.Findings = "failed", findings
				result.Error = fmt.Sprintf("The website returned HTTP %d.", statusCode)
			default:
				result.Findings = findings
			}
		})
	})
	checks.Go(func() {
		dnsErr = w.runCheck(ctx, scan, "dns_tls", func(ctx context.Context, result *Result) {
			findings, err := w.dnsTLS(ctx, target.Hostname())
			if findings != nil {
				result.Findings = findings
			}
			if err != nil {
				result.Status, result.Error = fetchFailure(ctx, err)
			}
		})
	})
	checks.Wait()
	return errors.Join(headersErr, dnsErr)
}

func (w *Worker) runCheck(ctx context.Context, scan task, name string, check func(context.Context, *Result)) error {
	started := time.Now()
	result := Result{Version: 1, ScanID: scan.ScanID, Check: name, Status: "ok", Findings: []Finding{}}
	if !scan.Deadline.After(started) {
		result.Status, result.Error = "timeout", "The scan deadline has passed."
	} else {
		deadline := started.Add(min(scan.Deadline.Sub(started), checkTimeout))
		checkCtx, cancel := context.WithDeadline(ctx, deadline)
		check(checkCtx, &result)
		cancel()
	}
	result.DurationMS = time.Since(started).Milliseconds()
	payload, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode %s result: %w", name, err)
	}
	// The check deadline limits the website request. A timeout result still needs time to publish.
	publishCtx, cancel := context.WithTimeout(ctx, publishLimit)
	defer cancel()
	if err := w.publisher.Publish(publishCtx, resultsTopic, scan.ScanID, payload); err != nil {
		return fmt.Errorf("publish %s result: %w", name, err)
	}
	w.logger.InfoContext(ctx, "published check result", "scan_id", scan.ScanID, "check", name, "status", result.Status, "duration_ms", result.DurationMS)
	return nil
}

func (w *Worker) fetch(ctx context.Context, target string) ([]Finding, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("prepare headers request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch headers: %w", err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes)); err != nil {
		return nil, 0, fmt.Errorf("read response body: %w", err)
	}
	scheme := req.URL.Scheme
	if resp.Request != nil {
		scheme = resp.Request.URL.Scheme
	}
	return evaluate(resp.Header, scheme), resp.StatusCode, nil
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
