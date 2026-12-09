package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthz(t *testing.T) {
	tests := []struct {
		name   string
		method string
		want   int
	}{
		{"get returns ok", http.MethodGet, http.StatusOK},
		{"post is not allowed", http.MethodPost, http.StatusMethodNotAllowed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NewRouter(nil, nil, nil, nil, nil, false, nil, false, nil).ServeHTTP(rec, httptest.NewRequest(tc.method, "/healthz", nil))

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == http.StatusOK && rec.Body.String() != "ok" {
				t.Fatalf("body = %q, want %q", rec.Body.String(), "ok")
			}
		})
	}
}
