package httpdispatcher

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// refreshUserIfNeeded writes the loaded principal back into the claims and clears
// NeedRefresh, so the load that consumes the flag must return the principal's
// current state. When the host wires a dedicated refresh loader it serves the
// refresh alone; the ordinary user loader keeps serving impersonation and the
// per-request checks (hotel-be#35282).
func TestRefreshUserIfNeededUsesTheDedicatedRefreshLoader(t *testing.T) {
	stale := toyUser{Name: "stale", Secret: "stale-secret"}
	fresh := toyUser{Name: "fresh", Secret: "fresh-secret"}

	var staleLoads, freshLoads int
	a := NewSessionAuthenticator(toyOps).
		WithUserLoader(func(context.Context, string) (toyUser, error) {
			staleLoads++
			return stale, nil
		}).
		WithUserRefreshLoader(func(context.Context, string) (toyUser, error) {
			freshLoads++
			return fresh, nil
		})

	ctx := toyRequest("10.1.2.3")
	claims := &SessionClaims[toyUser, string]{LoginUser: stale, NeedRefresh: true}
	a.refreshUserIfNeeded(ctx, claims, "token")

	require.Equal(t, 1, freshLoads, "the refresh consumed the dedicated refresh loader")
	require.Zero(t, staleLoads, "the ordinary user loader never served the refresh")
	require.Equal(t, "fresh", claims.LoginUser.Name)
	require.False(t, claims.NeedRefresh, "the refresh consumed the flag")
}

func TestRefreshUserIfNeededFallsBackToTheUserLoader(t *testing.T) {
	stale := toyUser{Name: "stale"}
	loads := 0
	a := NewSessionAuthenticator(toyOps).
		WithUserLoader(func(context.Context, string) (toyUser, error) {
			loads++
			return stale, nil
		})

	ctx := toyRequest("10.1.2.3")
	claims := &SessionClaims[toyUser, string]{LoginUser: stale, NeedRefresh: true}
	a.refreshUserIfNeeded(ctx, claims, "token")

	require.Equal(t, 1, loads)
	require.Equal(t, "stale", claims.LoginUser.Name)
	require.False(t, claims.NeedRefresh)
}

func TestRefreshUserWithoutAnyLoaderIsANoop(t *testing.T) {
	a := NewSessionAuthenticator(toyOps)
	claims := &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: "u"}, NeedRefresh: true}
	a.refreshUserIfNeeded(toyRequest("10.1.2.3"), claims, "token")
	require.True(t, claims.NeedRefresh, "nothing loaded, the flag stays")
}

func TestRefreshLoaderFailureLeavesTheFlagSet(t *testing.T) {
	a := NewSessionAuthenticator(toyOps).
		WithUserRefreshLoader(func(context.Context, string) (toyUser, error) {
			return toyUser{}, errors.New("db down")
		})
	claims := &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: "u"}, NeedRefresh: true}
	a.refreshUserIfNeeded(toyRequest("10.1.2.3"), claims, "token")
	require.True(t, claims.NeedRefresh, "a failed refresh does not consume the flag")
}
