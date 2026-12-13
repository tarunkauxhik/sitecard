//go:build loadtest

package netguard

import (
	"context"
	"net/netip"
	"testing"
)

func TestLoadtestTarget(t *testing.T) {
	const target = "target.loadtest.test"
	for _, tc := range []struct {
		name, env, host string
		answers         []string
		want            Code
	}{
		{"exact target", target, target, []string{"10.0.0.1"}, ""},
		{"target with a trailing dot", target, target + ".", []string{"10.0.0.1"}, ""},
		{"unset", "", target, []string{"10.0.0.1"}, BlockedHost},
		{"other host", target, "other.loadtest.test", []string{"10.0.0.1"}, BlockedHost},
		{"subdomain", target, "a." + target, []string{"10.0.0.1"}, BlockedHost},
		{"target on loopback", target, target, []string{"127.0.0.1"}, BlockedHost},
		{"target on metadata", target, target, []string{"169.254.169.254"}, BlockedHost},
		{"target with one blocked answer", target, target, []string{"10.0.0.1", "127.0.0.1"}, BlockedHost},
		{"IP literal", "10.0.0.1", "10.0.0.1", []string{"10.0.0.1"}, BlockedHost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOADTEST_TARGET_HOST", tc.env)
			var addrs []netip.Addr
			for _, answer := range tc.answers {
				addrs = append(addrs, netip.MustParseAddr(answer))
			}
			guard := New(Config{Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				return addrs, nil
			})})
			err := guard.CheckHost(t.Context(), tc.host)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			checkCode(t, err, tc.want)
		})
	}
}

func TestLoadtestBlocklistStillApplies(t *testing.T) {
	t.Setenv("LOADTEST_TARGET_HOST", "target.loadtest.test")
	addr := netip.MustParseAddr("10.0.0.1")
	guard := New(Config{Blocklist: []netip.Addr{addr}, Resolver: resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{addr}, nil
	})})
	checkCode(t, guard.CheckHost(t.Context(), "target.loadtest.test"), BlockedHost)
}
