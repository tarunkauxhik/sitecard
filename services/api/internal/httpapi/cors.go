package httpapi

import (
	"net/http"
	"strings"
)

// ParseAllowedOrigins reads a comma-separated origin list. Matching is exact, so
// "https://example.com" does not allow "https://www.example.com" or "*".
func ParseAllowedOrigins(value string) map[string]bool {
	origins := map[string]bool{}
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			origins[entry] = true
		}
	}
	return origins
}

// withCORS lets an allowed browser origin read the response, including error bodies,
// so the web app can show the api's message.
func withCORS(allowed map[string]bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(allowed) > 0 {
			// Caches must not serve one origin's response to another.
			w.Header().Add("Vary", "Origin")
			if origin := r.Header.Get("Origin"); allowed[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Expose-Headers", "Retry-After")
			}
		}
		next(w, r)
	}
}

// preflight answers the browser's OPTIONS check. Without the allow headers set by
// withCORS, the browser blocks the real request.
func preflight(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	if h.Get("Access-Control-Allow-Origin") != "" {
		h.Set("Access-Control-Allow-Methods", "GET, POST")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		// One preflight per 10 minutes instead of one per scan.
		h.Set("Access-Control-Max-Age", "600")
	}
	w.WriteHeader(http.StatusNoContent)
}
