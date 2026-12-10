package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxScanBody = 4 * 1024
	postTimeout = 5 * time.Second
)

var scanIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type ScanStore interface {
	CreateScan(context.Context, string, db.Scan) (db.Scan, error)
	GetScan(context.Context, string) (db.Scan, error)
	GetScanSummary(context.Context, string) (db.Scan, error)
	FindCachedScan(context.Context, string) (db.Scan, error)
}

type aiReportReader interface {
	GetAI(context.Context, string) (json.RawMessage, error)
}

type scanWithAI struct {
	db.Scan
	AI json.RawMessage
}

func (scan scanWithAI) aiPending() bool {
	const aiWait = 45 * time.Second
	return scan.AI == nil && scan.CompletedAt != nil && time.Since(*scan.CompletedAt) < aiWait
}

type scanHandler struct {
	store          ScanStore
	guard          *netguard.Guard
	logger         *slog.Logger
	reserveBrowser func(context.Context) func(context.Context) error
	cache          *scancache.Redis
}

func (h scanHandler) post(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeScanError(w, http.StatusServiceUnavailable, "not_configured", "Scan storage is not configured.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postTimeout)
	defer cancel()
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeScanError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send an application/json request.")
		return
	}
	if r.ContentLength > maxScanBody {
		writeScanError(w, http.StatusRequestEntityTooLarge, "body_too_large", "The request body must be at most 4 KB.")
		return
	}
	deadline, _ := ctx.Deadline()
	// The request context alone cannot interrupt a read from the client socket.
	_ = http.NewResponseController(w).SetReadDeadline(deadline)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxScanBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			writeScanError(w, http.StatusRequestEntityTooLarge, "body_too_large", "The request body must be at most 4 KB.")
		case errors.Is(err, os.ErrDeadlineExceeded) || ctx.Err() != nil:
			h.unavailable(w, "read scan request", "", err)
		default:
			writeScanError(w, http.StatusBadRequest, "invalid_json", "Send a JSON object with a url field.")
		}
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		writeScanError(w, http.StatusBadRequest, "invalid_json", "Send a JSON object with a url field.")
		return
	}
	var rawURL string
	var fresh *bool
	for name, value := range fields {
		switch {
		case name == "url" && json.Unmarshal(value, &rawURL) == nil:
		case name == "fresh" && json.Unmarshal(value, &fresh) == nil && fresh != nil:
		default:
			writeScanError(w, http.StatusBadRequest, "invalid_json", "Send a JSON object with a url field and optional boolean fresh field.")
			return
		}
	}
	canonical, err := netguard.NormalizeURL(rawURL)
	if err != nil {
		h.guardError(w, err)
		return
	}
	parsed, err := url.Parse(canonical)
	if err != nil {
		h.unavailable(w, "parse normalized scan URL", "", errors.New("invalid normalized URL"))
		return
	}
	host := parsed.Hostname()
	if err := h.guard.CheckHost(ctx, host); err != nil {
		h.guardError(w, err)
		return
	}

	keys := scancache.KeyForURL(canonical)
	useRedis := h.cache.Enabled()
	var freshAllowed, freshDenied bool
	if fresh != nil && *fresh {
		if useRedis {
			allowed, err := h.cache.AllowFresh(ctx, keys)
			useRedis = err == nil
			freshAllowed = useRedis && allowed
		}
		freshDenied = !freshAllowed
	}
	if !freshAllowed {
		cached, redisOK, err := h.findCachedScan(ctx, canonical, keys, useRedis)
		if err != nil {
			h.unavailable(w, "find cached scan", "", err)
			return
		}
		if cached.ID != "" {
			countSubmission(ctx, "cached")
			writeSubmission(w, http.StatusOK, cached, scanSubmission{Cached: true, FreshDenied: freshDenied})
			return
		}
		useRedis = redisOK
	}

	id := newScanID()
	var ownsKey bool
	if useRedis {
		won, other, err := h.cache.Claim(ctx, keys, id)
		ownsKey = err == nil && won
		if err == nil && scanIDPattern.MatchString(other) {
			if active := h.waitForInflight(ctx, canonical, other); active.ID != "" {
				countSubmission(ctx, "coalesced")
				writeSubmission(w, http.StatusAccepted, active, scanSubmission{Coalesced: true, FreshDenied: freshDenied})
				return
			}
		}
	}

	var refundBrowser func(context.Context) error
	if h.reserveBrowser != nil {
		refundBrowser = h.reserveBrowser(ctx)
	}
	browser := refundBrowser != nil
	requested := time.Now().UTC().Truncate(time.Microsecond)
	budget := 30 * time.Second
	if browser {
		budget = 50 * time.Second
	}
	scan := db.Scan{
		ID:             id,
		URL:            canonical,
		Status:         "queued",
		RequestedAt:    requested,
		DeadlineAt:     requested.Add(budget),
		ExpectedChecks: db.ScanChecks(browser),
		BrowserSkipped: h.reserveBrowser != nil && !browser,
	}
	accepted, err := h.store.CreateScan(ctx, host, scan)
	if err != nil || accepted.ID != id {
		// A cancelled request still needs to release its reservations.
		cleanup := context.WithoutCancel(ctx)
		if refundBrowser != nil {
			if err := refundBrowser(cleanup); err != nil {
				h.logger.WarnContext(ctx, "refund browser quota failed", "scan_id", id)
			}
		}
		if ownsKey {
			if err := h.cache.Release(cleanup, keys, id); err != nil {
				h.logger.WarnContext(ctx, "release in-flight scan failed", "scan_id", id)
			}
		}
	}
	if err != nil {
		h.unavailable(w, "create scan", id, err)
		return
	}
	if accepted.ID == id {
		countSubmission(ctx, "created")
	} else {
		countSubmission(ctx, "coalesced")
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("sitecard.scan_id", accepted.ID))
	writeSubmission(w, http.StatusAccepted, accepted, scanSubmission{Coalesced: accepted.ID != id, FreshDenied: freshDenied})
}

func (h scanHandler) findCachedScan(ctx context.Context, canonical string, keys scancache.Keys, useRedis bool) (db.Scan, bool, error) {
	if useRedis {
		id, err := h.cache.Cached(ctx, keys)
		useRedis = err == nil
		if useRedis && scanIDPattern.MatchString(id) {
			scan, err := h.store.GetScanSummary(ctx, id)
			if err != nil && !errors.Is(err, db.ErrScanNotFound) {
				return db.Scan{}, useRedis, err
			}
			if scan.URL == canonical && scan.CacheEligible &&
				scan.CompletedAt != nil && time.Since(*scan.CompletedAt) < scancache.ReportTTL {
				cacheHits.Add(ctx, 1, metric.WithAttributes(attribute.String("layer", "redis")))
				return scan, useRedis, nil
			}
		}
	}
	scan, err := h.store.FindCachedScan(ctx, canonical)
	if errors.Is(err, db.ErrScanNotFound) {
		err = nil
	}
	if err == nil && scan.ID != "" {
		cacheHits.Add(ctx, 1, metric.WithAttributes(attribute.String("layer", "postgres")))
	}
	return scan, useRedis, err
}

func (h scanHandler) waitForInflight(ctx context.Context, canonical, id string) db.Scan {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		scan, err := h.store.GetScanSummary(ctx, id)
		if err == nil && scan.URL == canonical && (scan.Status == "queued" || scan.Status == "running") {
			return scan
		}
		if !errors.Is(err, db.ErrScanNotFound) {
			return db.Scan{}
		}
		select {
		case <-ctx.Done():
			return db.Scan{}
		case <-ticker.C:
		}
	}
}

type scanSubmission struct {
	ID             string `json:"scan_id"`
	Status         string `json:"status"`
	BrowserSkipped bool   `json:"browser_skipped,omitempty"`
	Cached         bool   `json:"cached,omitempty"`
	Coalesced      bool   `json:"coalesced,omitempty"`
	FreshDenied    bool   `json:"fresh_denied,omitempty"`
}

func writeSubmission(w http.ResponseWriter, code int, scan db.Scan, result scanSubmission) {
	result.ID, result.Status, result.BrowserSkipped = scan.ID, scan.Status, scan.BrowserSkipped
	if code == http.StatusAccepted {
		w.Header().Set("Location", "/v1/scans/"+scan.ID)
	}
	writeJSON(w, code, result)
}

func (h scanHandler) get(w http.ResponseWriter, r *http.Request) {
	if scan, ok := h.lookupScan(w, r); ok {
		if !terminalStatus(scan.Status) || scan.aiPending() {
			w.Header().Set("Cache-Control", "no-store")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=60")
		}
		writeJSON(w, http.StatusOK, scanJSON(scan))
	}
}

func (h scanHandler) readScan(ctx context.Context, id string) (scanWithAI, error) {
	scan, err := h.store.GetScan(ctx, id)
	result := scanWithAI{Scan: scan}
	if reader, ok := h.store.(aiReportReader); ok && err == nil && terminalStatus(scan.Status) {
		report, aiErr := reader.GetAI(ctx, id)
		if aiErr == nil {
			result.AI = report
		} else {
			h.logger.WarnContext(ctx, "read AI report failed", "scan_id", id)
		}
	}
	return result, err
}

func (h scanHandler) lookupScan(w http.ResponseWriter, r *http.Request) (scanWithAI, bool) {
	if h.store == nil {
		writeScanError(w, http.StatusServiceUnavailable, "not_configured", "Scan storage is not configured.")
		return scanWithAI{}, false
	}
	id := r.PathValue("id")
	if !scanIDPattern.MatchString(id) {
		writeScanError(w, http.StatusBadRequest, "invalid_scan_id", "The scan ID must be a UUID.")
		return scanWithAI{}, false
	}
	scan, err := h.readScan(r.Context(), id)
	if errors.Is(err, db.ErrScanNotFound) {
		writeScanError(w, http.StatusNotFound, "not_found", "The scan was not found.")
		return scanWithAI{}, false
	}
	if err != nil {
		h.unavailable(w, "get scan", id, err)
		return scanWithAI{}, false
	}
	return scan, true
}

type scanResponse struct {
	ID             string           `json:"scan_id"`
	URL            string           `json:"url"`
	Status         string           `json:"status"`
	RequestedAt    time.Time        `json:"requested_at"`
	DeadlineAt     time.Time        `json:"deadline_at,omitzero"`
	CompletedAt    *time.Time       `json:"completed_at"`
	ExpectedChecks []string         `json:"expected_checks"`
	Checks         []db.CheckResult `json:"checks"`
	Score          *db.Score        `json:"score"`
	AI             json.RawMessage  `json:"ai"`
	BrowserSkipped bool             `json:"browser_skipped,omitempty"`
}

func scanJSON(scan scanWithAI) scanResponse {
	if scan.CompletedAt != nil {
		completed := scan.CompletedAt.UTC()
		scan.CompletedAt = &completed
	}
	if scan.Checks == nil {
		scan.Checks = []db.CheckResult{}
	}
	if len(scan.ExpectedChecks) == 0 {
		scan.ExpectedChecks = db.ScanChecks(false)
	}
	return scanResponse{scan.ID, scan.URL, scan.Status, scan.RequestedAt.UTC(), scan.DeadlineAt.UTC(), scan.CompletedAt,
		scan.ExpectedChecks, scan.Checks, scan.Score, scan.AI, scan.BrowserSkipped}
}

func newScanID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func (h scanHandler) guardError(w http.ResponseWriter, err error) {
	var guardErr *netguard.Error
	if errors.As(err, &guardErr) {
		switch guardErr.Code {
		case netguard.InvalidURL:
			writeScanError(w, http.StatusBadRequest, string(guardErr.Code), guardErr.Error())
			return
		case netguard.BlockedHost, netguard.DNSFailed:
			writeScanError(w, http.StatusUnprocessableEntity, string(guardErr.Code), guardErr.Error())
			return
		}
	}
	h.unavailable(w, "validate scan URL", "", err)
}

func (h scanHandler) unavailable(w http.ResponseWriter, operation, scanID string, err error) {
	h.logger.Error("scan request failed", "operation", operation, "scan_id", scanID, "err", err)
	writeScanError(w, http.StatusServiceUnavailable, "unavailable", "Scans are temporarily unavailable.")
}

func scanMethodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		writeScanError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed.")
	}
}

type scanError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeScanError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Error scanError `json:"error"`
	}{scanError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
