// Package httpapi holds the api's HTTP routes and handlers.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/ratelimit"
	"github.com/tarunkauxhik/sitecard/internal/scancache"
)

// NewRouter returns the api's HTTP handler with all routes registered.
// allowedOrigins gets CORS on the scan routes only; nil or empty sends no CORS headers.
func NewRouter(store ScanStore, guard *netguard.Guard, logger *slog.Logger, allowedOrigins map[string]bool, limits *ratelimit.Limiter, trustCF bool, streams *ScanStreams, browserScansEnabled bool, cache *scancache.Redis) http.Handler {
	if limits == nil {
		limits = &ratelimit.Limiter{}
	}
	if streams == nil {
		streams = NewScanStreams(nil, nil)
	}
	if logger == nil {
		logger = slog.Default()
	}
	scans := scanHandler{store: store, guard: guard, logger: logger, cache: cache}
	if browserScansEnabled {
		scans.reserveBrowser = limits.ReserveBrowser
	}
	cors := func(h http.HandlerFunc) http.HandlerFunc { return withCORS(allowedOrigins, h) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("POST /v1/scans", cors(withRateLimit(trustCF, limits.AllowPost, scans.post)))
	mux.HandleFunc("GET /v1/scans/{id}", cors(withRateLimit(trustCF, limits.AllowGet, scans.get)))
	mux.HandleFunc("GET /v1/scans/{id}/events", cors(withRateLimit(trustCF, limits.AllowGet, func(w http.ResponseWriter, r *http.Request) {
		streams.serve(w, r, scans, clientIP(r, trustCF))
	})))
	mux.HandleFunc("HEAD /v1/scans/{id}/events", cors(scanMethodNotAllowed("GET")))
	mux.HandleFunc("OPTIONS /v1/scans", cors(preflight))
	mux.HandleFunc("OPTIONS /v1/scans/{id}", cors(preflight))
	mux.HandleFunc("OPTIONS /v1/scans/{id}/events", cors(preflight))
	mux.HandleFunc("/v1/scans", cors(scanMethodNotAllowed("POST")))
	mux.HandleFunc("/v1/scans/{id}", cors(scanMethodNotAllowed("GET, HEAD")))
	mux.HandleFunc("/v1/scans/{id}/events", cors(scanMethodNotAllowed("GET")))
	startCounters()
	return withTracing(mux)
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}
