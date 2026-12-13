//go:build !loadtest

package netguard

import (
	"context"
	"net"
	"net/netip"
	"testing"
)

// The production build must ignore LOADTEST_TARGET_HOST and keep rejecting private addresses.
func TestProductionBuildIgnoresLoadtestTarget(t *testing.T) {
	const target = "target.loadtest.test"
	t.Setenv("LOADTEST_TARGET_HOST", target)
	for _, address := range []string{
		"10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.0.1", "192.168.255.255",
		"127.0.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fd00::1", "fe80::1",
		"::ffff:10.0.0.1", "64:ff9b::a00:1",
	} {
		t.Run(address, func(t *testing.T) {
			addr := netip.MustParseAddr(address)
			guard := New(Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{addr}, nil
			})})
			checkCode(t, guard.CheckHost(t.Context(), target), BlockedHost)
			_, err := guard.DialContext(t.Context(), "tcp", net.JoinHostPort(target, "80"))
			checkCode(t, err, BlockedHost)
			if Allowed(addr) {
				t.Errorf("Allowed(%s) = true", addr)
			}
		})
	}
}
