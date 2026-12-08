package worker

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
	"github.com/tarunkauxhik/sitecard/internal/ssrftest"
)

func TestSSRF(t *testing.T) {
	t.Run("fetch", func(t *testing.T) {
		ssrftest.Run(t, "fetch", func(t *testing.T, input string, guard *netguard.Guard) netguard.Code {
			client := guard.NewHTTPClient()
			t.Cleanup(client.CloseIdleConnections)
			target, err := url.Parse(input)
			if err != nil {
				t.Fatal(err)
			}
			checkBeforeRebinding(t, guard, target.Hostname())
			if target.Host == "example.com" {
				useHTTPFixture(t, client)
			}
			w := New(guard, client, nil, nil)
			response, err := w.fetch(t.Context(), input)
			if err == nil && (response.statusCode != http.StatusOK || string(response.body) != "fixture") {
				t.Fatalf("unexpected fixture response: %+v", response)
			}
			return ssrftest.ErrorCode(t, err)
		})
	})
	t.Run("tls", func(t *testing.T) {
		ssrftest.Run(t, "tls", func(t *testing.T, host string, guard *netguard.Guard) netguard.Code {
			checkBeforeRebinding(t, guard, host)
			check := dnsTLSCheck{dial: guard.DialContext}
			_, err := check.handshake(t.Context(), httpsTimeout, host, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
			return ssrftest.ErrorCode(t, err)
		})
	})
}

func checkBeforeRebinding(t *testing.T, guard *netguard.Guard, host string) {
	t.Helper()
	if host == "changed.example" {
		if err := guard.CheckHost(t.Context(), host); err != nil {
			t.Fatalf("initial host check: %v", err)
		}
	}
}

func useHTTPFixture(t *testing.T, client *http.Client) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var location string
		switch req.URL.Path {
		case "/loopback":
			location = "http://127.0.0.1/"
		case "/metadata":
			location = "http://169.254.169.254/"
		case "/downgrade":
			location = "http://example.com/"
		default:
			if n, err := strconv.Atoi(strings.TrimPrefix(req.URL.Path, "/hops/")); err == nil && n > 0 {
				location = fmt.Sprintf("/hops/%d", n-1)
			}
		}
		if location != "" {
			http.Redirect(w, req, location, http.StatusFound)
			return
		}
		_, _ = fmt.Fprint(w, "fixture")
	}))
	t.Cleanup(server.Close)
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	// Route fixture traffic to loopback below the guarded RoundTripper so URL
	// validation and CheckRedirect both run on the original URLs.
	transport := client.Transport.(interface {
		RegisterProtocol(string, http.RoundTripper)
	})
	route := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "example.com" || req.URL.Scheme != "https" {
			return nil, fmt.Errorf("unexpected fixture destination: %s", req.URL)
		}
		request := req.Clone(req.Context())
		request.URL.Scheme, request.URL.Host = local.Scheme, local.Host
		return server.Client().Transport.RoundTrip(request)
	})
	transport.RegisterProtocol("https", route)
	transport.RegisterProtocol("http", route)
}
