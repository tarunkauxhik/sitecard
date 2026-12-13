//go:build loadtest

package ratelimit

import (
	"net/netip"
	"testing"
)

func TestLoadtestQuota(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.1")
	t.Setenv("RATE_LIMIT_POST_PER_MINUTE", "7")
	limiter := &Limiter{}
	for range 7 {
		requireAllowed(t, limiter.AllowPost(t.Context(), ip))
	}
	if limiter.AllowPost(t.Context(), ip) == 0 {
		t.Fatal("the configured limit was not applied")
	}
	for _, value := range []string{"", "0", "-1", "many"} {
		t.Setenv("RATE_LIMIT_POST_PER_MINUTE", value)
		if got := quota("RATE_LIMIT_POST_PER_MINUTE", 5); got != 5 {
			t.Errorf("quota with %q = %d, want the production limit", value, got)
		}
	}
}
