//go:build !loadtest

package ratelimit

import (
	"net/netip"
	"testing"
)

// The production build must keep its limits whatever the environment says.
func TestProductionBuildIgnoresQuotaEnvironment(t *testing.T) {
	for _, name := range []string{"RATE_LIMIT_POST_PER_MINUTE", "RATE_LIMIT_POST_PER_HOUR",
		"RATE_LIMIT_POST_GLOBAL_PER_HOUR", "RATE_LIMIT_GET_PER_MINUTE"} {
		t.Setenv(name, "1000000")
	}
	limiter := &Limiter{}
	checkGlobalCap(t, limiter)
	ip := netip.MustParseAddr("192.0.2.1")
	for range 120 {
		requireAllowed(t, limiter.AllowGet(t.Context(), ip))
	}
	if limiter.AllowGet(t.Context(), ip) == 0 {
		t.Fatal("the environment raised the GET limit")
	}
}
