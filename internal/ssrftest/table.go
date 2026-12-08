// Package ssrftest shares one policy table across the API and fast worker tests.
// The service entry points are private to their respective Go internal packages.
package ssrftest

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/tarunkauxhik/sitecard/internal/netguard"
)

const OK netguard.Code = "ok"

var cases = []struct {
	attack, input, path string
	expected            netguard.Code
}{
	{"loopback DNS name", "https://loopback.example/", "api", netguard.BlockedHost},
	{"localhost", "https://localhost/", "api", netguard.BlockedHost},
	{"localhost suffix", "https://scan.localhost./", "api", netguard.BlockedHost},
	{"local suffix", "https://scan.local/", "api", netguard.BlockedHost},
	{"internal suffix", "https://scan.internal/", "api", netguard.BlockedHost},
	{"decimal IPv4", "http://2130706433/", "api", netguard.BlockedHost},
	{"octal IPv4", "http://0177.0.0.1/", "api", netguard.BlockedHost},
	{"hex IPv4", "http://0x7f000001/", "api", netguard.BlockedHost},
	{"short IPv4", "http://127.1/", "api", netguard.BlockedHost},
	{"IPv6 loopback literal", "http://[::1]/", "api", netguard.BlockedHost},
	{"mapped metadata literal", "http://[::ffff:169.254.169.254]/", "api", netguard.BlockedHost},
	{"mapped metadata DNS answer", "https://mapped.example/", "fetch", netguard.BlockedHost},
	{"NAT64 loopback DNS answer", "nat64.example", "tls", netguard.BlockedHost},
	{"CGNAT DNS answer", "cgnat.example", "tls", netguard.BlockedHost},
	{"VM public IP on configured blocklist", "https://origin.example/", "api", netguard.BlockedHost},
	{"private DNS answer", "http://private.example/", "fetch", netguard.BlockedHost},
	{"mixed public and private DNS answers", "mixed.example", "tls", netguard.BlockedHost},
	{"DNS rebinding before fetch", "https://changed.example/", "fetch", netguard.BlockedHost},
	{"DNS rebinding before TLS", "changed.example", "tls", netguard.BlockedHost},
	{"redirect to loopback", "https://example.com/loopback", "fetch", netguard.BlockedHost},
	{"redirect to metadata", "https://example.com/metadata", "fetch", netguard.BlockedHost},
	{"six redirects", "https://example.com/hops/6", "fetch", netguard.InvalidURL},
	{"five redirects", "https://example.com/hops/5", "fetch", OK},
	{"HTTPS downgrade", "https://example.com/downgrade", "fetch", netguard.InvalidURL},
	{"SSH port", "https://example.com:22/", "api", netguard.InvalidURL},
	{"Redis port", "http://example.com:6379/", "fetch", netguard.InvalidURL},
	{"Postgres port", "http://example.com:5432/", "api", netguard.InvalidURL},
	{"backslash userinfo", `https://x.com\@127.0.0.1/`, "api", netguard.InvalidURL},
	{"encoded slash in userinfo", "https://127.0.0.1%2f@x.com/", "api", netguard.InvalidURL},
	{"percent-encoded host", "https://%65xample.com/", "api", netguard.InvalidURL},
	{"unresolved hostname", "https://missing.example/", "api", netguard.DNSFailed},
	{"unresolved fetch hostname", "https://missing.example/", "fetch", netguard.DNSFailed},
	{"unresolved TLS hostname", "missing.example", "tls", netguard.DNSFailed},
	{"public hostname accepted", "https://example.com/", "api", OK},
	{"public hostname fetched", "https://example.com/", "fetch", OK},
}

func Run(t *testing.T, path string, exercise func(*testing.T, string, *netguard.Guard) netguard.Code) {
	t.Helper()
	for _, tc := range cases {
		if tc.path != path {
			continue
		}
		t.Run(tc.attack, func(t *testing.T) {
			if got := exercise(t, tc.input, newGuard(t)); got != tc.expected {
				t.Errorf("%s(%q) = %q, want %q", tc.path, tc.input, got, tc.expected)
			}
		})
	}
}

func ErrorCode(t *testing.T, err error) netguard.Code {
	t.Helper()
	if err == nil {
		return OK
	}
	var rejected *netguard.Error
	if errors.As(err, &rejected) {
		return rejected.Code
	}
	t.Fatalf("expected a netguard code, got %v", err)
	return ""
}

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

func newGuard(t *testing.T) *netguard.Guard {
	// Use a public stand-in for the VM address supplied by production's BLOCKED_IPS.
	origin := netip.MustParseAddr("8.8.4.4")
	public := netip.MustParseAddr("8.8.8.8")
	private := netip.MustParseAddr("10.0.0.1")
	answers := map[string][]netip.Addr{
		"example.com":      {public},
		"origin.example":   {origin},
		"loopback.example": {netip.MustParseAddr("127.0.0.1")},
		"private.example":  {private},
		"mixed.example":    {public, private},
		"mapped.example":   {netip.MustParseAddr("::ffff:169.254.169.254")},
		"nat64.example":    {netip.MustParseAddr("64:ff9b::7f00:1")},
		"cgnat.example":    {netip.MustParseAddr("100.64.0.1")},
	}
	var changedLookups atomic.Int32
	return netguard.New(netguard.Config{
		Blocklist: []netip.Addr{origin},
		Resolver: resolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
			switch host {
			case "changed.example":
				if changedLookups.Add(1) == 1 {
					return []netip.Addr{public}, nil
				}
				return []netip.Addr{private}, nil
			case "missing.example":
				return nil, errors.New("fixture DNS miss")
			}
			if ips, ok := answers[host]; ok && network == "ip" {
				return ips, nil
			}
			t.Errorf("unexpected DNS lookup for %q (%s)", host, network)
			return nil, errors.New("unexpected fixture lookup")
		}),
	})
}
