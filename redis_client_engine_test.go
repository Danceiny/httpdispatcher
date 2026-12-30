package httpdispatcher

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// evalOnly is a RedisClient that implements one call. Any other call panics on the
// nil embedded interface, which proves what the limiter depends on.
type evalOnly struct {
	RedisClient
	hits int64
	keys []string
}

func (e *evalOnly) EvalCtx(_ context.Context, _ string, _ []string, args ...any) (any, error) {
	e.hits++
	e.keys = append(e.keys, args[0].(string))
	return e.hits, nil
}

func TestWindowLimiterNeedsNothingButEval(t *testing.T) {
	fake := &evalOnly{}
	l := newWindowLimiter(fake, "p", 0+60_000_000_000, 2)
	ctx := context.Background()
	require.NoError(t, l.Check(ctx, "a"))
	require.NoError(t, l.Check(ctx, "a"))
	require.ErrorIs(t, l.Check(ctx, "a"), errWindowExceeded)
	require.Len(t, fake.keys, 3)
	require.Regexp(t, `^p:a:\d{12}$`, fake.keys[0])
}
