package httpapi

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const testScanPath = "/v1/scans/0b8e5f0c-3f1a-4c7e-9a52-1d2e3f405162"

func TestCORS(t *testing.T) {
	allowed := ParseAllowedOrigins("https://viratkohli.tech, https://www.viratkohli.tech")
	tests := []struct {
		name        string
		origins     map[string]bool
		method      string
		path        string
		origin      string
		preflight   bool
		wantStatus  int
		wantOrigin  string
		wantMethods string
		wantVary    bool
	}{
		{"allowed get", allowed, http.MethodGet, testScanPath, "https://viratkohli.tech", false, http.StatusServiceUnavailable, "https://viratkohli.tech", "", true},
		{"allowed post error body is readable", allowed, http.MethodPost, "/v1/scans", "https://www.viratkohli.tech", false, http.StatusServiceUnavailable, "https://www.viratkohli.tech", "", true},
		{"disallowed origin", allowed, http.MethodGet, testScanPath, "https://evil.example", false, http.StatusServiceUnavailable, "", "", true},
		{"subdomain is not a match", allowed, http.MethodGet, testScanPath, "https://api.viratkohli.tech", false, http.StatusServiceUnavailable, "", "", true},
		{"allowed preflight", allowed, http.MethodOptions, "/v1/scans", "https://viratkohli.tech", true, http.StatusNoContent, "https://viratkohli.tech", "GET, POST", true},
		{"allowed preflight on scan id", allowed, http.MethodOptions, testScanPath, "https://viratkohli.tech", true, http.StatusNoContent, "https://viratkohli.tech", "GET, POST", true},
		{"disallowed preflight", allowed, http.MethodOptions, "/v1/scans", "https://evil.example", true, http.StatusNoContent, "", "", true},
		{"unset sends no cors headers", nil, http.MethodGet, testScanPath, "https://viratkohli.tech", false, http.StatusServiceUnavailable, "", "", false},
		{"unset preflight", nil, http.MethodOptions, "/v1/scans", "https://viratkohli.tech", true, http.StatusNoContent, "", "", false},
		{"healthz has no cors", allowed, http.MethodGet, "/healthz", "https://viratkohli.tech", false, http.StatusOK, "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Origin", tc.origin)
			if tc.preflight {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				req.Header.Set("Access-Control-Request-Headers", "content-type")
			}
			rec := httptest.NewRecorder()
			NewRouter(nil, nil, nil, tc.origins, nil, false, nil, false, nil).ServeHTTP(rec, req)

			h := rec.Header()
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := h.Get("Access-Control-Allow-Origin"); got != tc.wantOrigin {
				t.Fatalf("Allow-Origin = %q, want %q", got, tc.wantOrigin)
			}
			if got := h.Get("Access-Control-Allow-Methods"); got != tc.wantMethods {
				t.Fatalf("Allow-Methods = %q, want %q", got, tc.wantMethods)
			}
			if tc.wantMethods != "" && h.Get("Access-Control-Allow-Headers") != "Content-Type" {
				t.Fatalf("Allow-Headers = %q, want Content-Type", h.Get("Access-Control-Allow-Headers"))
			}
			if got := h.Get("Vary") == "Origin"; got != tc.wantVary {
				t.Fatalf("Vary = %q, want Origin: %v", h.Get("Vary"), tc.wantVary)
			}
		})
	}
}

func TestParseAllowedOrigins(t *testing.T) {
	got := ParseAllowedOrigins(" https://a.example ,, https://b.example ")
	want := map[string]bool{"https://a.example": true, "https://b.example": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if len(ParseAllowedOrigins("")) != 0 {
		t.Fatal("empty value must allow no origins")
	}
}
