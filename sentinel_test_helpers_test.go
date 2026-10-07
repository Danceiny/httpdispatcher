package httpdispatcher

import (
	"testing"

	"github.com/Danceiny/sentinel-golang/api"
	"github.com/Danceiny/sentinel-golang/core/flow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClearSentinelFlowRulesForTest_RemovesDefaultRule(t *testing.T) {
	require.NoError(t, api.InitDefault())

	_, err := flow.LoadRules([]*flow.Rule{{
		Resource:               ResourceNameDefault,
		TokenCalculateStrategy: flow.Direct,
		ControlBehavior:        flow.Reject,
		Threshold:              5,
		StatIntervalInMs:       1000,
	}})
	require.NoError(t, err)
	require.True(t, flow.HasRule(ResourceNameDefault))

	// Broken baseline: flow.ClearRules leaves tcMap entries (partial overwrite).
	require.NoError(t, flow.ClearRules())
	assert.True(t, flow.HasRule(ResourceNameDefault),
		"document upstream ClearRules bug: HasRule(DEFAULT) stays true")

	clearSentinelFlowRulesForTest(t)
	assert.False(t, flow.HasRule(ResourceNameDefault))
	assert.Empty(t, flow.GetRules())
}
