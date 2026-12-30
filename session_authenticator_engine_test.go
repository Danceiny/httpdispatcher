package httpdispatcher

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// Without a plugin there is nothing to parse a credential with, which is a test
// dispatcher's situation and lets every request through as anonymous; the production
// wiring installs one.
func TestSessionAuthenticatorWithoutAPluginAuthenticatesNobody(t *testing.T) {
	ev := spyOnSessions(t, nil)
	for name, s := range map[string]*ServiceDispatcher{
		"an authenticator without a plugin": (&ServiceDispatcher{}).WithAuthenticator(NewSessionAuthenticator(toyOps)),
		"no authenticator":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := toyRequest("10.1.2.3")
			require.NoError(t, s.authenticateUser(ctx, "any-token-at-all"))
			require.Nil(t, ctx.Session)
			require.False(t, ctx.authenticated())
			require.Empty(t, ctx.AuthenticatedToken)
		})
	}
	require.Empty(t, ev.list())
}

func TestDispatcherHandsTheCredentialToItsAuthenticator(t *testing.T) {
	fake := &fakeAuthenticator{session: "whatever the host keeps"}
	s := (&ServiceDispatcher{}).WithAuthenticator(fake)
	ctx := toyRequest("10.1.2.3")

	require.NoError(t, s.authenticateUser(ctx, "credential"))
	require.Same(t, s, fake.s, "the authenticator is handed the dispatcher it serves")
	require.Same(t, ctx, fake.c)
	require.Equal(t, "credential", fake.token)
	require.True(t, ctx.authenticated(), "the engine asks only whether there is a session")
	require.Equal(t, "whatever the host keeps", ctx.Session)

	refusing := (&ServiceDispatcher{}).WithAuthenticator(&fakeAuthenticator{err: errors.New("refused")})
	require.EqualError(t, refusing.authenticateUser(toyRequest("10.1.2.3"), "credential"), "refused")
}

func TestSessionGuardRunsOnlyForAnAuthenticatedRequest(t *testing.T) {
	s := &ServiceDispatcher{}
	var asked int
	veto := errors.New("guard says no")
	run := func(ctx *Context) (called bool, err error) {
		err = s.sessionGuardMiddleware(func(*Context) error { called = true; return nil })(ctx)
		return
	}

	withHook(t, func(h *Hooks) { h.SessionGuard = nil })
	called, err := run(&Context{Session: "a session"})
	require.NoError(t, err, "a host without a guard has none")
	require.True(t, called)

	withHook(t, func(h *Hooks) {
		h.SessionGuard = func(got *ServiceDispatcher, c *Context) error {
			require.Same(t, s, got)
			asked++
			return veto
		}
	})
	called, err = run(&Context{})
	require.NoError(t, err)
	require.True(t, called)
	require.Zero(t, asked, "an anonymous request has nothing to guard")

	called, err = run(&Context{Session: "a session"})
	require.ErrorIs(t, err, veto)
	require.False(t, called, "the guard's refusal stops the request")
	require.Equal(t, 1, asked)
}
