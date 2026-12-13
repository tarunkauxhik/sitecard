//go:build !loadtest

package netguard

// privateTarget is always false in production builds. Only the "loadtest" build tag, used by
// loadtest/Dockerfile, can let a hostname resolve to a private address.
func privateTarget(string) bool { return false }
