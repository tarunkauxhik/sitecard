package worker

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

func TestCertificateExpiry(t *testing.T) {
	now := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	for _, tt := range []struct {
		name string
		left time.Duration
		want string
	}{
		{"expired", -time.Second, "critical"},
		{"under two weeks", 14*day - time.Second, "critical"},
		{"two weeks", 14 * day, "warning"},
		{"under thirty days", 30*day - time.Second, "warning"},
		{"thirty days", 30 * day, "pass"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expiry := now.Add(tt.left)
			cert := &x509.Certificate{NotAfter: expiry, Issuer: pkix.Name{CommonName: "Test CA"}}
			got := certificateExpiry(cert, now)
			if got.Severity != tt.want || !strings.Contains(got.Evidence, expiry.Format("2006-01-02")) ||
				!strings.Contains(got.Evidence, "Test CA") {
				t.Fatalf("expiry finding = %+v, want %s with date and issuer", got, tt.want)
			}
		})
	}
}

func TestHTTPRedirectFinding(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   int
		location string
		want     string
		evidence string
	}{
		{"same host", 301, "https://example.com/path", "pass", "https://example.com"},
		{"302", 302, "https://example.com", "pass", "https://example.com"},
		{"307 with port", 307, "https://example.com:8443/", "pass", "https://example.com:8443"},
		{"308", 308, "https://example.com/", "pass", "https://example.com"},
		{"apex to www", 301, "https://www.example.com/", "pass", "https://www.example.com"},
		{"www to apex", 301, "https://python.org/", "pass", "https://python.org"},
		{"other host", 301, "https://other.test/", "pass", "https://other.test"},
		{"uppercase scheme", 301, "HTTPS://example.com/", "pass", "https://example.com"},
		{"drops path, query and fragment", 301, "https://example.com/a?token=secret#b", "pass", "https://example.com"},
		{"303", 303, "https://example.com/", "warning", "https://example.com"},
		{"not a redirect", 200, "https://example.com/", "warning", "https://example.com"},
		{"missing response", 0, "", "warning", ""},
		{"missing location", 301, "", "warning", ""},
		{"invalid location", 301, "https://example.com/%zz", "warning", ""},
		{"http to http", 301, "http://www.example.com/a?token=secret", "warning", "http://www.example.com"},
		{"relative", 301, "/secure", "warning", ""},
		{"scheme relative", 301, "//example.com/", "warning", ""},
		{"no host", 301, "https:///secure", "warning", ""},
		{"port without host", 301, "https://:443/", "warning", ""},
		{"userinfo", 301, "https://user:secret@example.com/", "warning", "https://example.com"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := httpRedirectFinding(tt.status, tt.location)
			title := "HTTP redirects to HTTPS"
			if tt.want == "warning" {
				title = "HTTP does not redirect to HTTPS"
			}
			want := Finding{ID: "dns_tls.redirect", Severity: tt.want, Title: title, Evidence: tt.evidence}
			if got != want {
				t.Fatalf("redirect finding = %+v, want %+v", got, want)
			}
		})
	}
}

func TestIPv6Finding(t *testing.T) {
	for _, tt := range []struct {
		name string
		ips  []netip.Addr
		err  error
		want string
	}{
		{"AAAA", []netip.Addr{netip.MustParseAddr("2606:4700::1111")}, nil, "pass"},
		{"A only", []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil, "info"},
		{"mapped IPv4", []netip.Addr{netip.MustParseAddr("::ffff:8.8.8.8")}, nil, "info"},
		{"lookup failed", nil, errors.New("resolver error"), "info"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ipv6Finding(tt.ips, tt.err); got.Severity != tt.want {
				t.Fatalf("IPv6 finding = %+v, want %s", got, tt.want)
			}
		})
	}
}

func TestDNSTLSHandshakes(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name, certHost   string
		expiry           time.Time
		min, max         uint16
		trust            bool
		https, expirySev string
		version          string
		old              bool
	}{
		{"valid TLS 1.3", "example.com", now.AddDate(0, 0, 60), tls.VersionTLS12, tls.VersionTLS13, true, "pass", "pass", "TLS 1.3", false},
		{"valid TLS 1.2 and legacy", "example.com", now.AddDate(0, 0, 45), tls.VersionTLS10, tls.VersionTLS12, true, "pass", "pass", "TLS 1.2", true},
		{"expired with legacy", "example.com", now.Add(-time.Hour), tls.VersionTLS10, tls.VersionTLS13, true, "critical", "critical", "", true},
		{"wrong hostname", "other.example.com", now.AddDate(0, 0, 20), tls.VersionTLS12, tls.VersionTLS13, true, "critical", "warning", "", false},
		{"untrusted", "example.com", now.AddDate(0, 0, 60), tls.VersionTLS12, tls.VersionTLS13, false, "critical", "pass", "", false},
		{"legacy only", "example.com", now.AddDate(0, 0, 60), tls.VersionTLS11, tls.VersionTLS11, true, "critical", "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cert, roots := testCertificate(t, tt.certHost, now, tt.expiry)
			if !tt.trust {
				roots = x509.NewCertPool()
			}
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("raw TLS handshake sent an HTTP request")
			}))
			server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tt.min, MaxVersion: tt.max}
			server.StartTLS()
			defer server.Close()

			check := dnsTLSCheck{
				dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					if network != "tcp" || addr != "example.com:443" {
						t.Errorf("unexpected dial: %s %s", network, addr)
					}
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second {
						t.Errorf("unexpected TLS deadline: %v", deadline)
					}
					return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
				},
				roots: roots,
				http: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.Method != http.MethodGet || r.URL.String() != "http://example.com/" {
						t.Errorf("unexpected redirect probe: %s %s", r.Method, r.URL)
					}
					return &http.Response{
						StatusCode: http.StatusPermanentRedirect,
						Header:     http.Header{"Location": {"https://example.com/"}},
						Body:       http.NoBody,
					}, nil
				}),
				lookup: func(context.Context, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("2606:4700::1111")}, nil
				},
			}
			findings, err := check.run(t.Context(), "example.com")
			if err != nil {
				t.Fatal(err)
			}
			byID := make(map[string]Finding)
			for _, finding := range findings {
				byID[finding.ID] = finding
			}
			if byID["dns_tls.https"].Severity != tt.https || byID["dns_tls.certificate_expiry"].Severity != tt.expirySev ||
				byID["dns_tls.version"].Evidence != tt.version ||
				(tt.version != "" && byID["dns_tls.version"].Severity != "pass") ||
				byID["dns_tls.redirect"].Severity != "pass" || byID["dns_tls.ipv6"].Severity != "pass" {
				t.Fatalf("unexpected findings: %+v", findings)
			}
			old, found := byID["dns_tls.legacy"]
			if found != tt.old || found && (old.Severity != "warning" || old.Title != "Old TLS versions (1.0/1.1) are enabled") {
				t.Fatalf("unexpected legacy finding: %+v", old)
			}
		})
	}
}

func TestDNSTLSBlockedHost(t *testing.T) {
	guard := netguard.New(netguard.Config{Resolver: testResolver{netip.MustParseAddr("127.0.0.1")}})
	check := dnsTLSCheck{dial: guard.DialContext}
	_, err := check.run(t.Context(), "example.com")
	var blocked *netguard.Error
	if !errors.As(err, &blocked) || blocked.Code != netguard.BlockedHost {
		t.Fatalf("got %v, want blocked host", err)
	}
}

func testCertificate(t *testing.T, host string, now, expiry time.Time) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: now.AddDate(0, 0, -7), NotAfter: now.AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	parsedCA, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsedCA)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), DNSNames: []string{host},
		NotBefore: now.AddDate(0, 0, -2), NotAfter: expiry,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots
}
