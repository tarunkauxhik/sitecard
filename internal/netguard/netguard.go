// Package netguard validates outbound URLs and addresses. It checks the socket's
// destination at connect time because DNS rebinding can change the address
// between hostname validation and a later connection attempt.
package netguard

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// Code identifies a guard rejection for callers.
type Code string

const (
	InvalidURL  Code = "invalid_url"
	BlockedHost Code = "blocked_host"
	DNSFailed   Code = "dns_failed"
)

// Error carries a safe message. Use errors.As to extract it from HTTP errors
// before displaying it, since net/http adds the request URL to its own errors.
type Error struct {
	Code Code
}

func (e *Error) Error() string {
	switch e.Code {
	case InvalidURL:
		return "The URL is invalid or unsupported."
	case BlockedHost:
		return "Connections to this destination are blocked."
	case DNSFailed:
		return "The hostname could not be resolved."
	default:
		return "The address could not be checked."
	}
}

// Resolver matches net.Resolver's context-aware IP lookup.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Config supplies an optional resolver and additional IP addresses to block.
type Config struct {
	Resolver  Resolver
	Blocklist []netip.Addr
}

// Guard applies the same address policy to hostname checks and connections.
// Its zero value uses the system resolver and the built-in blocklist.
type Guard struct {
	resolver  Resolver
	blocklist map[netip.Addr]struct{}
}

var defaultGuard Guard

// New constructs a guard from config. It copies and canonicalizes the blocklist.
func New(config Config) *Guard {
	blocklist := make(map[netip.Addr]struct{}, len(config.Blocklist))
	for _, addr := range config.Blocklist {
		blocklist[embeddedIPv4(addr.WithZone(""))] = struct{}{}
	}
	return &Guard{resolver: config.Resolver, blocklist: blocklist}
}

var domainProfile = idna.New(idna.MapForLookup(), idna.BidiRule())

// NormalizeURL returns a canonical HTTP(S) URL for a submitted hostname.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 2048 {
		return "", &Error{Code: InvalidURL}
	}
	if scheme, _, found := strings.Cut(raw, "://"); !found || strings.ContainsAny(scheme, "/?#") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", &Error{Code: InvalidURL}
	}
	if err := normalizeURL(u); err != nil {
		return "", err
	}
	return u.String(), nil
}

func normalizeURL(u *url.URL) error {
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.User != nil {
		return &Error{Code: InvalidURL}
	}
	host, err := normalizeHost(u.Hostname())
	if err != nil {
		return err
	}
	port := u.Port()
	if strings.HasPrefix(u.Host, "[") || (port == "" && strings.HasSuffix(u.Host, ":")) || (port != "" && !webPort(port)) {
		return &Error{Code: InvalidURL}
	}
	u.Host = host
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	}
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	u.ForceQuery = false
	if u.Path == "" {
		u.Path = "/"
	}
	return nil
}

func normalizeHost(host string) (string, error) {
	if _, err := netip.ParseAddr(host); err == nil {
		return "", &Error{Code: BlockedHost}
	}
	ascii, err := domainProfile.ToASCII(host)
	if err != nil {
		return "", &Error{Code: InvalidURL}
	}
	ascii = strings.TrimSuffix(ascii, ".")
	if len(ascii) > 253 {
		return "", &Error{Code: InvalidURL}
	}
	for label := range strings.SplitSeq(ascii, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", &Error{Code: InvalidURL}
		}
	}
	if ascii == "localhost" || strings.HasSuffix(ascii, ".localhost") || strings.HasSuffix(ascii, ".local") ||
		strings.HasSuffix(ascii, ".internal") || numericIPv4(ascii) {
		return "", &Error{Code: BlockedHost}
	}
	return ascii, nil
}

// Reject digit-only address components, including the hex and octal forms that
// some URL consumers resolve as IPv4 even though netip rejects them.
func numericIPv4(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		digits, hex := strings.CutPrefix(part, "0x")
		if digits == "" && !hex {
			return false
		}
		for _, ch := range digits {
			if (ch < '0' || ch > '9') && !(hex && ch >= 'a' && ch <= 'f') {
				return false
			}
		}
	}
	return true
}

func webPort(port string) bool { return port == "80" || port == "443" }

var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// IsGlobalUnicast and IsPrivate cover the common local ranges. These prefixes
// cover additional special-use and transition ranges that those methods allow.
var blockedPrefixes = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("fec0::/10"),
}

func embeddedIPv4(addr netip.Addr) netip.Addr {
	if nat64.Contains(addr) {
		bytes := addr.As16()
		return netip.AddrFrom4([4]byte(bytes[12:]))
	}
	return addr.Unmap()
}

// Allowed applies the built-in address policy.
func Allowed(addr netip.Addr) bool { return defaultGuard.Allowed(addr) }

// Allowed applies the built-in policy and the guard's configured blocklist.
func (g *Guard) Allowed(addr netip.Addr) bool { return g.allowed(addr, false) }

// allowed is the address policy. privateOK comes from privateTarget, which is always false in
// production builds. It only admits private ranges: loopback and link-local stay blocked.
func (g *Guard) allowed(addr netip.Addr, privateOK bool) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = embeddedIPv4(addr)
	if !addr.IsGlobalUnicast() || (addr.IsPrivate() && !privateOK) {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	_, blocked := g.blocklist[addr]
	return !blocked
}

// CheckHost checks all addresses returned by the system resolver.
func CheckHost(ctx context.Context, host string) error { return defaultGuard.CheckHost(ctx, host) }

// CheckHost checks all addresses returned by the configured resolver.
func (g *Guard) CheckHost(ctx context.Context, host string) error {
	_, err := g.LookupHost(ctx, host)
	return err
}

// LookupHost resolves a hostname and returns its IP addresses if all are allowed.
func (g *Guard) LookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	host, err := normalizeHost(host)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resolver := g.resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil || ctx.Err() != nil || len(addrs) == 0 {
		return nil, &Error{Code: DNSFailed}
	}
	privateOK := privateTarget(host)
	for _, addr := range addrs {
		if !g.allowed(addr, privateOK) {
			return nil, &Error{Code: BlockedHost}
		}
	}
	return addrs, nil
}
