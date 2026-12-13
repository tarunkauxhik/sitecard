package netguard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestNormalizeURL(t *testing.T) {
	tests := []struct {
		name, raw, want string
		code            Code
	}{
		{name: "trim and default scheme", raw: " \texample.com \n", want: "https://example.com/"},
		{name: "lowercase and trailing dot", raw: "HTTP://EXAMPLE.COM./path", want: "http://example.com/path"},
		{name: "IDNA", raw: "https://BÜCHER.example。/", want: "https://xn--bcher-kva.example/"},
		{name: "port 80 without scheme", raw: "example.com:80", want: "https://example.com:80/"},
		{name: "port 443", raw: "https://example.com:443", want: "https://example.com:443/"},
		{name: "drop query and fragment", raw: "example.com/a%2Fb?url=https://elsewhere.example#section", want: "https://example.com/a%2Fb"},
		{name: "bare query marker", raw: "http://example.com?", want: "http://example.com/"},
		{name: "boundary length", raw: "example.com/" + strings.Repeat("x", 2036), want: "https://example.com/" + strings.Repeat("x", 2036)},
		{name: "over length", raw: "example.com/" + strings.Repeat("x", 2037), code: InvalidURL},
		{name: "characters instead of bytes", raw: "example.com/" + strings.Repeat("é", 2036), want: "https://example.com/" + strings.Repeat("%C3%A9", 2036)},
		{name: "empty", raw: " \t ", code: InvalidURL},
		{name: "missing host", raw: "https:///path", code: InvalidURL},
		{name: "dot only", raw: "https://./", code: InvalidURL},
		{name: "empty label", raw: "https://example..com/", code: InvalidURL},
		{name: "invalid host", raw: "https://bad host.example/", code: InvalidURL},
		{name: "opaque URL", raw: "http:example.com", code: InvalidURL},
		{name: "wrong scheme", raw: "ftp://example.com", code: InvalidURL},
		{name: "credentials", raw: "https://user:secret@example.com", code: InvalidURL},
		{name: "username only", raw: "https://user@example.com", code: InvalidURL},
		{name: "empty userinfo", raw: "https://@example.com", code: InvalidURL},
		{name: "arbitrary port", raw: "example.com:8080", code: InvalidURL},
		{name: "empty explicit port", raw: "https://example.com:", code: InvalidURL},
		{name: "zero padded port", raw: "https://example.com:080", code: InvalidURL},
		{name: "bracketed name", raw: "https://[example.com]/", code: InvalidURL},
		{name: "loopback IPv4", raw: "https://127.0.0.1", code: BlockedHost},
		{name: "public IPv4", raw: "https://8.8.8.8/", code: BlockedHost},
		{name: "metadata IPv4", raw: "http://169.254.169.254", code: BlockedHost},
		{name: "loopback IPv6", raw: "http://[::1]", code: BlockedHost},
		{name: "public IPv6", raw: "https://[2606:4700::1111]", code: BlockedHost},
		{name: "scoped IPv6", raw: "http://[fe80::1%25eth0]", code: BlockedHost},
		{name: "IPv4 mapped IPv6", raw: "http://[::ffff:127.0.0.1]", code: BlockedHost},
		{name: "decimal IPv4", raw: "2130706433", code: BlockedHost},
		{name: "octal IPv4", raw: "0177.0.0.01", code: BlockedHost},
		{name: "single octal IPv4", raw: "017700000001", code: BlockedHost},
		{name: "hex IPv4", raw: "0x7f000001", code: BlockedHost},
		{name: "hex zero IPv4", raw: "0x", code: BlockedHost},
		{name: "short mixed IPv4", raw: "0x7f.1", code: BlockedHost},
		{name: "short decimal IPv4", raw: "127.1", code: BlockedHost},
		{name: "IDNA mapped IP", raw: "１２７。１。", code: BlockedHost},
		{name: "localhost", raw: "LOCALHOST.", code: BlockedHost},
		{name: "subdomain of localhost", raw: "site.localhost", code: BlockedHost},
		{name: "local suffix", raw: "site.LOCAL.", code: BlockedHost},
		{name: "internal suffix", raw: "site.internal", code: BlockedHost},
		{name: "similar public label", raw: "localhost.example", want: "https://localhost.example/"},
		{name: "digits in a label", raw: "123.example", want: "https://123.example/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeURL(tt.raw)
			checkCode(t, err, tt.code)
			if got != tt.want {
				t.Fatalf("NormalizeURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAllowed(t *testing.T) {
	tests := []struct {
		ip   string
		want bool
	}{
		{"0.0.0.0", false}, {"0.12.34.56", false}, {"127.0.0.1", false},
		{"10.0.0.1", false}, {"172.31.255.255", false}, {"192.168.1.1", false},
		{"169.254.1.1", false}, {"169.254.169.254", false},
		{"100.64.0.0", false}, {"100.127.255.255", false},
		{"224.0.0.1", false}, {"240.0.0.1", false}, {"255.255.255.255", false},
		{"198.18.0.1", false}, {"198.19.255.255", false},
		{"192.0.2.1", false}, {"198.51.100.1", false}, {"203.0.113.1", false},
		{"::", false}, {"::1", false}, {"fc00::1", false}, {"fd00::1", false},
		{"fe80::1", false}, {"fec0::1", false}, {"ff02::1", false}, {"2001:db8::1", false},
		{"2001:2::1", false}, {"3fff::1", false}, {"2002::1", false}, {"2001::1", false},
		{"::127.0.0.1", false}, {"64:ff9b:1::1", false},
		{"::ffff:127.0.0.1", false}, {"::ffff:169.254.169.254", false}, {"::ffff:8.8.8.8", true},
		{"64:ff9b::a9fe:a9fe", false}, {"64:ff9b::7f00:1", false}, {"64:ff9b::808:808", true},
		{"8.8.8.8", true}, {"100.63.255.255", true}, {"100.128.0.0", true},
		{"2606:4700::1111", true}, {"2606:4700::1111%eth0", false},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			if got := Allowed(netip.MustParseAddr(tt.ip)); got != tt.want {
				t.Fatalf("Allowed(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
	if Allowed(netip.Addr{}) {
		t.Fatal("an invalid address was allowed")
	}
}

func TestConfiguredBlocklist(t *testing.T) {
	blocked := []netip.Addr{netip.MustParseAddr("::ffff:8.8.8.8"), netip.MustParseAddr("2606:4700::1111")}
	guard := New(Config{Blocklist: blocked})
	blocked[0] = netip.MustParseAddr("8.8.4.4")
	for _, ip := range []string{"8.8.8.8", "::ffff:8.8.8.8", "64:ff9b::808:808", "2606:4700::1111"} {
		if guard.Allowed(netip.MustParseAddr(ip)) {
			t.Errorf("configured blocklist allowed %s", ip)
		}
	}
	if !guard.Allowed(netip.MustParseAddr("8.8.4.4")) {
		t.Error("changing the input slice changed the guard")
	}
}

func TestCheckHost(t *testing.T) {
	public := netip.MustParseAddr("8.8.8.8")
	other := netip.MustParseAddr("2606:4700::1111")
	private := netip.MustParseAddr("127.0.0.1")
	tests := []struct {
		name, host string
		addrs      []netip.Addr
		lookupErr  error
		blocklist  []netip.Addr
		code       Code
		finite     bool
	}{
		{name: "all public", host: "example.com", addrs: []netip.Addr{public, other}},
		{name: "mixed answers", host: "example.com", addrs: []netip.Addr{public, private}, code: BlockedHost},
		{name: "configured IP", host: "example.com", addrs: []netip.Addr{public, other}, blocklist: []netip.Addr{other}, code: BlockedHost},
		{name: "lookup failure", host: "example.com", lookupErr: errors.New("resolver diagnostic"), code: DNSFailed},
		{name: "empty answer", host: "example.com", code: DNSFailed},
		{name: "timeout", host: "example.com", finite: true, code: DNSFailed},
		{name: "blocked hostname", host: "site.internal", code: BlockedHost},
		{name: "IP literal", host: "127.1", code: BlockedHost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var called bool
			guard := New(Config{Blocklist: tt.blocklist, Resolver: resolverFunc(func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				called = true
				if network != "ip" || host != "example.com" {
					t.Fatalf("unexpected lookup: %s %s", network, host)
				}
				deadline, ok := ctx.Deadline()
				if left := time.Until(deadline); !ok || left <= 0 || left > 2*time.Second {
					t.Fatalf("unexpected DNS deadline: %v (present: %t)", deadline, ok)
				}
				if tt.finite {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return tt.addrs, tt.lookupErr
			})})
			checkCode(t, guard.CheckHost(context.Background(), tt.host), tt.code)
			if called != (tt.host == "example.com") {
				t.Errorf("resolver called = %t for %s", called, tt.host)
			}
		})
	}
}

func TestDialerControl(t *testing.T) {
	guard := New(Config{Blocklist: []netip.Addr{netip.MustParseAddr("8.8.8.8")}})
	dialer := guard.newDialer(false)
	if dialer.Timeout != 3*time.Second {
		t.Errorf("dial timeout = %v, want 3s", dialer.Timeout)
	}
	for _, tt := range []struct {
		address string
		code    Code
	}{
		{"8.8.4.4:80", ""}, {"[2606:4700::1111]:443", ""},
		{"127.0.0.1:80", BlockedHost}, {"[::1]:443", BlockedHost},
		{"8.8.8.8:443", BlockedHost}, {"[64:ff9b::808:808]:80", BlockedHost},
		{"8.8.4.4:8080", BlockedHost}, {"8.8.4.4:0", BlockedHost}, {"example.com:80", BlockedHost},
	} {
		t.Run(tt.address, func(t *testing.T) {
			checkCode(t, dialer.Control("tcp", tt.address, nil), tt.code)
		})
	}
}

func TestGuardDialContext(t *testing.T) {
	public := netip.MustParseAddr("8.8.8.8")
	private := netip.MustParseAddr("127.0.0.1")
	for _, tt := range []struct {
		network string
		address string
		answers []netip.Addr
		blocked []netip.Addr
		code    Code
	}{
		{"tcp", "example.com:444", nil, nil, BlockedHost},
		{"unix", "example.com:443", nil, nil, BlockedHost},
		{"tcp", "127.0.0.1:443", nil, nil, BlockedHost},
		{"tcp", "example.com:443", []netip.Addr{public, private}, nil, BlockedHost},
		{"tcp", "example.com:443", []netip.Addr{public}, []netip.Addr{public}, BlockedHost},
		{"tcp", "example.com:443", []netip.Addr{}, nil, DNSFailed},
	} {
		t.Run(tt.address+"/"+string(tt.code), func(t *testing.T) {
			called := false
			guard := New(Config{Blocklist: tt.blocked, Resolver: resolverFunc(func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				called = true
				if network != "ip" || host != "example.com" {
					t.Errorf("unexpected lookup: %s %s", network, host)
				}
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 2*time.Second {
					t.Errorf("unexpected DNS deadline: %v", deadline)
				}
				return tt.answers, nil
			})})
			conn, err := guard.DialContext(t.Context(), tt.network, tt.address)
			if conn != nil {
				_ = conn.Close()
				t.Fatal("unexpected connection")
			}
			checkCode(t, err, tt.code)
			if called != (tt.answers != nil) {
				t.Errorf("resolver called = %t", called)
			}
		})
	}
}

func TestHTTPClientRefusesLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached the loopback server")
	}))
	defer server.Close()

	client := New(Config{Resolver: resolverFunc(unexpectedLookup(t))}).NewHTTPClient()
	t.Cleanup(client.CloseIdleConnections)
	resp, err := client.Get(server.URL)
	closeResponse(resp)
	checkCode(t, err, BlockedHost)
	conn, err := defaultGuard.newDialer(false).DialContext(context.Background(), "tcp", server.Listener.Addr().String())
	if conn != nil {
		_ = conn.Close()
	}
	checkCode(t, err, BlockedHost)
}

func TestHTTPClientRejectsChangedDNSAnswer(t *testing.T) {
	for _, blocked := range []string{"127.0.0.1", "8.8.4.4"} {
		t.Run(blocked, func(t *testing.T) {
			answers := make(chan netip.Addr, 2)
			answers <- netip.MustParseAddr("8.8.8.8")
			answers <- netip.MustParseAddr(blocked)
			guard := New(Config{
				Blocklist: []netip.Addr{netip.MustParseAddr("8.8.4.4")},
				Resolver: resolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
					if network != "ip" || host != "example.com" {
						return nil, fmt.Errorf("unexpected lookup for %s %s", network, host)
					}
					select {
					case addr := <-answers:
						return []netip.Addr{addr}, nil
					default:
						return nil, errors.New("unexpected additional lookup")
					}
				}),
			})
			checkCode(t, guard.CheckHost(context.Background(), "example.com"), "")
			client := guard.NewHTTPClient()
			t.Cleanup(client.CloseIdleConnections)
			resp, err := client.Get("http://example.com/")
			closeResponse(resp)
			checkCode(t, err, BlockedHost)
			if len(answers) != 0 {
				t.Error("client did not check the new DNS answer")
			}
		})
	}
}

func TestHTTPClientConfiguration(t *testing.T) {
	for _, scheme := range []string{"HTTP_PROXY", "HTTPS_PROXY"} {
		t.Setenv(scheme, "http://proxy.example:8080")
	}
	client := NewHTTPClient()
	transport := client.Transport.(*guardedTransport).Transport
	if transport.Proxy != nil {
		t.Error("client has proxy discovery enabled")
	}
	if client.Timeout != 15*time.Second || transport.TLSHandshakeTimeout != 5*time.Second || transport.ResponseHeaderTimeout != 10*time.Second {
		t.Errorf("timeouts: total=%v TLS=%v headers=%v", client.Timeout, transport.TLSHandshakeTimeout, transport.ResponseHeaderTimeout)
	}
}

func TestHTTPClientRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect reached the loopback server")
	}))
	defer server.Close()

	tests := []struct {
		name, start, location, want string
		code                        Code
		keepCredentials             bool
	}{
		{name: "loopback", start: "http://example.com/", location: server.URL, code: BlockedHost},
		{name: "downgrade", start: "https://example.com/", location: "http://example.com/other", code: InvalidURL},
		{name: "invalid port", start: "http://example.com/", location: "http://example.net:8080/", code: InvalidURL},
		{name: "credentials in target", start: "https://example.com/", location: "https://user:secret@example.net/", code: InvalidURL},
		{name: "cross host", start: "https://example.com/", location: "https://elsewhere.example/", want: "https://elsewhere.example/"},
		{name: "subdomain", start: "https://example.com/", location: "https://sub.example.com/", want: "https://sub.example.com/"},
		{name: "scheme change", start: "http://example.com:443/", location: "https://example.com:443/", want: "https://example.com:443/"},
		{name: "port change", start: "https://example.com/", location: "https://example.com:80/", want: "https://example.com:80/"},
		{name: "explicit default port", start: "https://example.com/", location: "https://example.com:443/", want: "https://example.com:443/", keepCredentials: true},
		{name: "relative same host", start: "https://example.com/", location: "/target?secret=123#section", want: "https://example.com/target", keepCredentials: true},
		{name: "normalize redirect", start: "https://example.com/", location: "https://BÜCHER.example./?secret=123#section", want: "https://xn--bcher-kva.example/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := New(Config{Resolver: resolverFunc(unexpectedLookup(t))}).NewHTTPClient()
			var sent int
			client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				sent++
				recorder := httptest.NewRecorder()
				if sent == 1 {
					http.Redirect(recorder, req, tt.location, http.StatusFound)
					return recorder.Result(), nil
				}
				if got := req.URL.String(); got != tt.want {
					t.Errorf("redirect sent to %q, want %q", got, tt.want)
				}
				for _, name := range credentialHeaders {
					if present := req.Header.Get(name) != ""; present != tt.keepCredentials {
						t.Errorf("header %s present = %t, want %t", name, present, tt.keepCredentials)
					}
				}
				if present := len(req.Header["authorization"]) != 0; present != tt.keepCredentials {
					t.Errorf("lowercase authorization present = %t, want %t", present, tt.keepCredentials)
				}
				return recorder.Result(), nil
			})
			req, err := http.NewRequest(http.MethodGet, tt.start, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range credentialHeaders {
				req.Header.Set(name, "secret")
			}
			req.Header["authorization"] = []string{"secret"}
			resp, err := client.Do(req)
			closeResponse(resp)
			checkCode(t, err, tt.code)
			wantSent := 1
			if tt.code == "" {
				wantSent++
			}
			if sent != wantSent {
				t.Errorf("sent %d requests, want %d", sent, wantSent)
			}
		})
	}
}

func TestHTTPClientRedirectLimit(t *testing.T) {
	for _, redirects := range []int{5, 6} {
		t.Run(fmt.Sprint(redirects), func(t *testing.T) {
			client := NewHTTPClient()
			var sent int
			client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				sent++
				recorder := httptest.NewRecorder()
				if sent <= redirects {
					http.Redirect(recorder, req, fmt.Sprintf("/hop/%d", sent), http.StatusFound)
				}
				return recorder.Result(), nil
			})
			resp, err := client.Get("https://example.com/")
			closeResponse(resp)
			if redirects == 5 {
				checkCode(t, err, "")
			} else {
				checkCode(t, err, InvalidURL)
			}
			if sent != 6 {
				t.Errorf("sent %d requests, want 6", sent)
			}
		})
	}
}

var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Www-Authenticate", "Proxy-Authenticate", "Cookie", "Cookie2"}

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

func unexpectedLookup(t *testing.T) resolverFunc {
	t.Helper()
	return func(_ context.Context, network, host string) ([]netip.Addr, error) {
		t.Errorf("unexpected lookup: %s %s", network, host)
		return nil, errors.New("unexpected lookup")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func closeResponse(resp *http.Response) {
	if resp != nil {
		_ = resp.Body.Close()
	}
}

func checkCode(t *testing.T, err error, want Code) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	var guardErr *Error
	if !errors.As(err, &guardErr) || guardErr.Code != want {
		t.Fatalf("error = %v, want netguard code %q", err, want)
	}
	if message := guardErr.Error(); message == "" || strings.Contains(message, "secret") || strings.Contains(message, "resolver diagnostic") {
		t.Fatalf("unsafe error message: %q", message)
	}
}
