package netguard

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const dialTimeout = 3 * time.Second

// NewHTTPClient builds an HTTP client with the built-in address policy.
func NewHTTPClient() *http.Client { return defaultGuard.NewHTTPClient() }

// NewHTTPClient builds an HTTP client with the guard's address and redirect policy.
func (g *Guard) NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: &guardedTransport{&http.Transport{
			DialContext:           g.DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		}},
		CheckRedirect: checkRedirect,
		Timeout:       15 * time.Second,
	}
}

func (g *Guard) newDialer(privateOK bool) *net.Dialer {
	return &net.Dialer{
		Timeout: dialTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			peer, err := netip.ParseAddrPort(address)
			if err != nil || (peer.Port() != 80 && peer.Port() != 443) || !g.allowed(peer.Addr(), privateOK) {
				return &Error{Code: BlockedHost}
			}
			return nil
		},
	}
}

// DialContext opens a TCP connection to a checked hostname on port 80 or 443.
func (g *Guard) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !webPort(port) || (network != "tcp" && network != "tcp4" && network != "tcp6") {
		return nil, &Error{Code: BlockedHost}
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	addrs, err := g.LookupHost(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := g.newDialer(privateTarget(host))
	for _, addr := range addrs {
		// Dial the verified DNS answer itself to avoid a second lookup.
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

type guardedTransport struct{ *http.Transport }

func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Validate the parsed URL too so callers cannot skip the host and scheme policy.
	u := *req.URL
	if err := normalizeURL(&u); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	clean := req.WithContext(req.Context())
	clean.URL = &u
	if req.Host == req.URL.Host {
		clean.Host = u.Host
	}
	return t.Transport.RoundTrip(clean)
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 5 {
		return &Error{Code: InvalidURL}
	}
	normalized, err := NormalizeURL(req.URL.String())
	if err != nil {
		return err
	}
	target, err := url.Parse(normalized)
	if err != nil {
		return &Error{Code: InvalidURL}
	}
	previous := via[len(via)-1].URL
	if strings.EqualFold(previous.Scheme, "https") && target.Scheme == "http" {
		return &Error{Code: InvalidURL}
	}
	// net/http copies headers from the original request on each redirect.
	if targetOrigin := requestOrigin(target); targetOrigin != requestOrigin(via[0].URL) || targetOrigin != requestOrigin(previous) {
		for name := range req.Header {
			switch http.CanonicalHeaderKey(name) {
			case "Authorization", "Proxy-Authorization", "Www-Authenticate", "Proxy-Authenticate", "Cookie", "Cookie2":
				delete(req.Header, name)
			}
		}
	}
	// net/http builds the Referer from the original request before the transport
	// can strip its query and fragment.
	if previous.RawQuery != "" || previous.ForceQuery || previous.Fragment != "" {
		req.Header.Del("Referer")
	}
	req.URL = target
	return nil
}

func requestOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host, _ := normalizeHost(u.Hostname())
	port := u.Port()
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
