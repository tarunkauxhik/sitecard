//go:build loadtest

package ratelimit

import (
	"os"
	"strconv"
)

// quota lets the local load test raise a limit. Unset or invalid values keep the production one.
// Never build a production image with this tag.
func quota(name string, limit int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil && value > 0 {
		return value
	}
	return limit
}
