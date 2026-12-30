package httpdispatcher

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSetMetricsReplacesOnlyWhatItIsGiven: the default records nothing and never
// panics, and a Metrics with one function keeps the no-op for the rest.
func TestSetMetricsReplacesOnlyWhatItIsGiven(t *testing.T) {
	prev := mt
	t.Cleanup(func() { mt = prev })

	SetMetrics(Metrics{})
	ctx := context.Background()
	require.NotPanics(t, func() {
		mt.APICallTiming(ctx, 1, "a")
		mt.APICallCount(ctx, "a")
		mt.APICallBizErrCount(ctx, "a")
		mt.BusinessInfoCount(ctx, "a")
		mt.BusinessErrCount(ctx, "a")
		mt.BusinessErrWarnCount(ctx, nil, "a", "x %d", 1)
	})

	var got []string
	SetMetrics(Metrics{BusinessErrCount: func(_ context.Context, labels ...string) { got = append(got, labels...) }})
	mt.BusinessErrCount(ctx, "seen")
	mt.APICallCount(ctx, "ignored")
	require.Equal(t, []string{"seen"}, got)
}
