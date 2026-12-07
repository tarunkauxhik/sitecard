// Package httpapi holds the api's HTTP routes and handlers.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

// NewRouter returns the api's HTTP handler with all routes registered.
func NewRouter(store ScanStore, guard *netguard.Guard, logger *slog.Logger) http.Handler {
	scans := scanHandler{store: store, guard: guard, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("POST /v1/scans", scans.post)
	mux.HandleFunc("GET /v1/scans/{id}", scans.get)
	mux.HandleFunc("/v1/scans", scanMethodNotAllowed("POST"))
	mux.HandleFunc("/v1/scans/{id}", scanMethodNotAllowed("GET, HEAD"))
	return mux
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}
