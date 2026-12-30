package httpdispatcher

import (
	"testing"

	"github.com/Danceiny/sentinel-golang/core/flow"
	"github.com/stretchr/testify/require"
)

// clearSentinelFlowRulesForTest removes flow rules in a way that actually clears
// sentinel's process-global tcMap.
//
// flow.ClearRules() → LoadRules(nil) is ineffective in Danceiny/sentinel-golang
// v0.0.2: onRuleUpdate only partial-overwrites tcMap, so an empty load leaves
// prior resource controllers in place. HasRule reads tcMap, so HasRule(DEFAULT)
// stays true and later Dispatch calls that fall back to DEFAULT keep being
// rate-limited (see TestResponseWithUnexportedField flakiness / hotel-be#22396).
//
// ClearRulesOfResource / LoadRulesOfResource(res, nil) delete the resource from
// tcMap and are the correct cleanup path for tests.
//
// It also clears again when the test ends, so that a test which loads rules and
// forgets to remove them cannot make the tests that run after it answer 429: the
// rules are process-global and the tests of this package run in an order that
// changes whenever a file does.
//
// Accepts testing.TB so the same helper works from tests and benchmarks.
func clearSentinelFlowRulesForTest(t testing.TB) {
	t.Helper()
	clearSentinelFlowRules(t)
	t.Cleanup(func() { clearSentinelFlowRules(t) })
}

func clearSentinelFlowRules(t testing.TB) {
	t.Helper()
	seen := map[string]struct{}{ResourceNameDefault: {}}
	for _, r := range flow.GetRules() {
		seen[r.Resource] = struct{}{}
	}
	for res := range seen {
		require.NoError(t, flow.ClearRulesOfResource(res), "clear flow rules for %s", res)
	}
	require.False(t, flow.HasRule(ResourceNameDefault), "DEFAULT should have no flow rule after clear")
	require.Empty(t, flow.GetRules(), "no flow rules should remain after clear")
}
