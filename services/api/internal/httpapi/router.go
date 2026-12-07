// Package httpapi holds the api's HTTP routes and handlers.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/ratelimit"
)

// NewRouter returns the api's HTTP handler with all routes registered.
// allowedOrigins gets CORS on the scan routes only; nil or empty sends no CORS headers.
func NewRouter(store ScanStore, guard *netguard.Guard, logger *slog.Logger, allowedOrigins map[string]bool, limits *ratelimit.Limiter, trustCF bool) http.Handler {
	if limits == nil {
		limits = &ratelimit.Limiter{}
	}
	scans := scanHandler{store: store, guard: guard, logger: logger}
	cors := func(h http.HandlerFunc) http.HandlerFunc { return withCORS(allowedOrigins, h) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("POST /v1/scans", cors(withRateLimit(trustCF, limits.AllowPost, scans.post)))
	mux.HandleFunc("GET /v1/scans/{id}", cors(withRateLimit(trustCF, limits.AllowGet, scans.get)))
	mux.HandleFunc("OPTIONS /v1/scans", cors(preflight))
	mux.HandleFunc("OPTIONS /v1/scans/{id}", cors(preflight))
	mux.HandleFunc("/v1/scans", cors(scanMethodNotAllowed("POST")))
	mux.HandleFunc("/v1/scans/{id}", cors(scanMethodNotAllowed("GET, HEAD")))
	return mux
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}
