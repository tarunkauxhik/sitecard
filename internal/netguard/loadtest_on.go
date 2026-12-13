//go:build loadtest

package netguard

import "os"

// privateTarget allows one exact hostname to resolve to a private address, so the local load test
// can scan its own container. Never build a production image with this tag.
func privateTarget(host string) bool {
	target := os.Getenv("LOADTEST_TARGET_HOST")
	return target != "" && host == target
}
