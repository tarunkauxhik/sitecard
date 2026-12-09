package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tarunkauxhik/sitecard/internal/db"
	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/ssrftest"
)

func TestSSRF(t *testing.T) {
	ssrftest.Run(t, "api", func(t *testing.T, input string, guard *netguard.Guard) netguard.Code {
		var stored int
		store := fakeStore{create: func(context.Context, string, db.Scan) error {
			stored++
			return nil
		}}
		request := httptest.NewRequest(http.MethodPost, "/v1/scans", strings.NewReader(`{"url":`+strconv.Quote(input)+`}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		NewRouter(store, guard, nil, nil, nil, false, nil, false, nil).ServeHTTP(response, request)
		if response.Code == http.StatusAccepted {
			if stored != 1 {
				t.Fatalf("accepted request wrote %d scans, want 1", stored)
			}
			return ssrftest.OK
		}
		if stored != 0 {
			t.Fatalf("rejected request wrote %d scans", stored)
		}
		var body struct {
			Error scanError `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response (HTTP %d): %v", response.Code, err)
		}
		return netguard.Code(body.Error.Code)
	})
}
