//go:build !loadtest

package ratelimit

// quota returns the fixed production limit. Only the "loadtest" build tag, used by
// loadtest/Dockerfile, reads the named environment variable.
func quota(_ string, limit int) int { return limit }
