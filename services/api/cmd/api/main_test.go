package main

import (
	"net/netip"
	"testing"
)

func TestParseBlockedIPs(t *testing.T) {
	ipv4 := netip.MustParseAddr("8.8.8.8")
	ipv6 := netip.MustParseAddr("2001:4860:4860::8888")
	for _, tc := range []struct {
		input string
		want  []netip.Addr
	}{
		{"", nil},
		{" 8.8.8.8 , 2001:4860:4860::8888, ", []netip.Addr{ipv4, ipv6}},
	} {
		got, err := parseBlockedIPs(tc.input)
		if err != nil || len(got) != len(tc.want) {
			t.Fatalf("blocklist = %v, error = %v, want %v", got, err, tc.want)
		}
		for i, addr := range tc.want {
			if got[i] != addr {
				t.Fatalf("blocklist = %v, want %v", got, tc.want)
			}
		}
	}
	if _, err := parseBlockedIPs("8.8.8.8,typo"); err == nil {
		t.Fatal("invalid blocklist entry was accepted")
	}
}
