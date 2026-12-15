package worker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

const (
	httpsTimeout = 3 * time.Second
	probeTimeout = 2 * time.Second
)

type dnsTLSCheck struct {
	dial   func(context.Context, string, string) (net.Conn, error)
	lookup func(context.Context, string) ([]netip.Addr, error)
	http   http.RoundTripper
	roots  *x509.CertPool
}

func (c dnsTLSCheck) run(ctx context.Context, host string) ([]Finding, error) {
	state, err := c.handshake(ctx, httpsTimeout, host, &tls.Config{
		ServerName: host,
		RootCAs:    c.roots,
		MinVersion: tls.VersionTLS12,
	})
	var guardErr *netguard.Error
	if errors.As(err, &guardErr) && guardErr.Code == netguard.BlockedHost {
		return nil, err
	}
	findings := []Finding{httpsFinding(err)}
	certs := state.PeerCertificates
	var verifyErr *tls.CertificateVerificationError
	if errors.As(err, &verifyErr) {
		certs = verifyErr.UnverifiedCertificates
	}
	if len(certs) != 0 {
		findings = append(findings, certificateExpiry(certs[0], time.Now()))
	}
	if err == nil {
		findings = append(findings, Finding{
			ID: "dns_tls.version", Severity: "pass", Title: "Modern TLS is available",
			Evidence: tls.VersionName(state.Version),
		})
	}

	// This probe only tests whether the server accepts an old TLS version. It
	// sends no application data, and the primary HTTPS handshake verifies identity.
	_, err = c.handshake(ctx, probeTimeout, host, &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS10,
		MaxVersion:         tls.VersionTLS11,
		InsecureSkipVerify: true,
	})
	if err == nil {
		findings = append(findings, Finding{
			ID: "dns_tls.legacy", Severity: "warning", Title: "Old TLS versions (1.0/1.1) are enabled",
		})
	}
	status, location := c.redirect(ctx, host)
	findings = append(findings, httpRedirectFinding(status, location))

	dnsCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	addresses, err := c.lookup(dnsCtx, host)
	return append(findings, ipv6Finding(addresses, err)), ctx.Err()
}

func (c dnsTLSCheck) handshake(ctx context.Context, timeout time.Duration, host string, config *tls.Config) (tls.ConnectionState, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := c.dial(ctx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return tls.ConnectionState{}, fmt.Errorf("dial HTTPS: %w", err)
	}
	defer conn.Close()
	client := tls.Client(conn, config)
	if err := client.HandshakeContext(ctx); err != nil {
		return tls.ConnectionState{}, fmt.Errorf("handshake HTTPS: %w", err)
	}
	return client.ConnectionState(), nil
}

func (c dnsTLSCheck) redirect(ctx context.Context, host string) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	target := url.URL{Scheme: "http", Host: host, Path: "/"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, ""
	}
	req.Header.Set("User-Agent", userAgent)
	// The guarded transport makes one request and leaves Location unparsed.
	resp, err := c.http.RoundTrip(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

func httpsFinding(err error) Finding {
	const id = "dns_tls.https"
	if err == nil {
		return Finding{ID: id, Severity: "pass", Title: "HTTPS is reachable with a trusted certificate"}
	}
	var verifyErr *tls.CertificateVerificationError
	if errors.As(err, &verifyErr) {
		return Finding{ID: id, Severity: "critical", Title: "The HTTPS certificate could not be verified"}
	}
	return Finding{ID: id, Severity: "critical", Title: "The HTTPS connection could not be established"}
}

func certificateExpiry(cert *x509.Certificate, now time.Time) Finding {
	const day = 24 * time.Hour
	result := Finding{
		ID: "dns_tls.certificate_expiry", Severity: "pass", Title: "The TLS certificate has at least 30 days remaining",
		Evidence: "Expires " + cert.NotAfter.UTC().Format(time.RFC3339) + "\nIssued by " + cert.Issuer.String(),
	}
	switch remaining := cert.NotAfter.Sub(now); {
	case remaining <= 0:
		result.Severity, result.Title = "critical", "The TLS certificate has expired"
	case remaining < 14*day:
		result.Severity, result.Title = "critical", "The TLS certificate expires in under 14 days"
	case remaining < 30*day:
		result.Severity, result.Title = "warning", "The TLS certificate expires in under 30 days"
	}
	return result
}

func httpRedirectFinding(status int, location string) Finding {
	result := Finding{ID: "dns_tls.redirect", Severity: "warning", Title: "HTTP does not redirect to HTTPS"}
	target, err := url.Parse(location)
	if err != nil || target.Scheme == "" || target.Hostname() == "" {
		return result
	}
	// Paths, queries and userinfo can carry tokens, so evidence leaves them out.
	result.Evidence = limitEvidence(target.Scheme + "://" + target.Host)
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		// Any host counts: sites often redirect between the apex and www, or to another domain.
		if target.Scheme == "https" && target.User == nil {
			result.Severity, result.Title = "pass", "HTTP redirects to HTTPS"
		}
	}
	return result
}

func ipv6Finding(addresses []netip.Addr, err error) Finding {
	const id = "dns_tls.ipv6"
	if err != nil {
		return Finding{ID: id, Severity: "info", Title: "IPv6 records could not be checked"}
	}
	for _, addr := range addresses {
		if addr.Is6() && !addr.Is4In6() {
			return Finding{ID: id, Severity: "pass", Title: "The hostname has an IPv6 address", Evidence: addr.String()}
		}
	}
	return Finding{ID: id, Severity: "info", Title: "The hostname has no IPv6 address"}
}
