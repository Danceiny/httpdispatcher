package httpdispatcher

import (
	"os"
	"testing"
)

// sentinelStressEnabled gates multi-minute stability/stress smoke tests that
// cannot fit within normal PR CI budgets. Run explicitly with:
//
//	SENTINEL_STRESS=1 go test ./common/httpdispatcher -run 'TestSentinel_LongRunning'
//
// The gate also honors `go test -short` so the stress suite is excluded from
// short runs even when the env var is set.
func sentinelStressEnabled(t *testing.T) bool {
	if testing.Short() {
		return false
	}
	return os.Getenv("SENTINEL_STRESS") == "1"
}
