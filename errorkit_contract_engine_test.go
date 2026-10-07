package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// ---- the built-in kit ---------------------------------------------------------------

func TestBuiltinErrorKitRaisesAndDescribesEachKind(t *testing.T) {
	kit := builtinErrors{}
	want := map[ErrorKind]struct {
		name   string
		status int
		msg    string
	}{
		KindAuthentication:   {"AuthenticationErr", 401, "authentication denied"},
		KindPermissionDenied: {"PermissionDeniedErr", 403, "permission denied"},
		KindNotFound:         {"NotFoundErr", 404, "not found"},
		KindParam:            {"ParamErr", 400, "param error"},
		KindRateLimit:        {"RateLimitErr", 429, "quota limit exceeded"},
		KindDependency:       {"DependencyErr", 503, "dependency error"},
	}
	for _, kind := range allKinds {
		w := want[kind]
		t.Run(w.name, func(t *testing.T) {
			f, ok := kit.Describe(kit.Raise(kind, ""))
			require.True(t, ok)
			require.Equal(t, kind, f.Kind)
			require.Equal(t, w.name, f.Name)
			require.EqualValues(t, w.status, f.Code, "the business code of a built-in failure is its HTTP status")
			require.Equal(t, w.status, f.HTTPStatus)
			require.Equal(t, w.msg, f.Message("zh-CN"), "built-in messages are English and fixed, whatever the language")

			f, _ = kit.Describe(kit.Raise(kind, "custom text"))
			require.Equal(t, "custom text", f.Message(""))
			require.Equal(t, w.status, f.HTTPStatus, "a message does not change the status")
		})
	}
}

func TestBuiltinErrorKitWrapStatusAndUnclassified(t *testing.T) {
	kit := builtinErrors{}
	cause := errors.New("redis: connection refused")

	wrapped := kit.Wrap(KindDependency, cause)
	require.ErrorIs(t, wrapped, cause, "the cause stays reachable")
	require.Contains(t, wrapped.Error(), "connection refused", "and visible to logs")
	f, ok := kit.Describe(fmt.Errorf("outer: %w", wrapped))
	require.True(t, ok, "a failure is found inside what wraps it")
	require.Equal(t, KindDependency, f.Kind)
	require.Same(t, wrapped, f.Err, "Err is the failure itself, not the wrapper")

	tooBig := kit.RaiseStatus(KindParam, "request body exceeds 10 bytes", http.StatusRequestEntityTooLarge)
	f, _ = kit.Describe(tooBig)
	require.Equal(t, KindParam, f.Kind)
	require.EqualValues(t, 400, f.Code, "the kind's own code")
	require.Equal(t, http.StatusRequestEntityTooLarge, f.HTTPStatus, "with the more specific status")

	plain := kit.RaiseUnclassified("path parameter parsing is disabled", http.StatusBadRequest)
	f, _ = kit.Describe(plain)
	require.Zero(t, f.Kind)
	require.Zero(t, f.Code, "no business code, only a status")
	require.Equal(t, http.StatusBadRequest, f.HTTPStatus)
}

func TestBuiltinErrorKitDoesNotUnderstandForeignErrorsButEnsureMakesThemInternal(t *testing.T) {
	kit := builtinErrors{}
	foreign := errors.New("boom")

	_, ok := kit.Describe(foreign)
	require.False(t, ok)
	_, ok = kit.Describe(nil)
	require.False(t, ok)

	if got := kit.Ensure(nil); got != nil {
		t.Fatalf("Ensure(nil) = %#v, want a nil error interface", got)
	}
	own := kit.Raise(KindNotFound, "")
	require.Same(t, own, kit.Ensure(own), "an error the kit made is returned as it is")
	ensured := kit.Ensure(foreign)
	f, ok := kit.Describe(ensured)
	require.True(t, ok)
	require.Equal(t, http.StatusInternalServerError, f.HTTPStatus)
	require.ErrorIs(t, ensured, foreign)
}

// ---- where the dispatcher reads a Failure --------------------------------------------

func TestNormalizeUnhandledErrorKeepsAFailureAndClassifiesDependencyText(t *testing.T) {
	for name, install := range map[string]func(*testing.T){
		"hotel":   func(*testing.T) {},
		"builtin": func(t *testing.T) { withHooks(t, Hooks{}) },
	} {
		t.Run(name, func(t *testing.T) {
			install(t)
			ctx := context.Background()

			own := raise(KindPermissionDenied, "no")
			require.Same(t, own, normalizeUnhandledError(ctx, own))
			f, _ := describe(own)
			require.Same(t, f.Err, normalizeUnhandledError(ctx, fmt.Errorf("wrapped: %w", own)), "a failure inside a wrapper is returned unwrapped")

			dep := normalizeUnhandledError(ctx, errors.New("dial tcp 10.0.0.9:6379: connection refused"))
			fd, ok := describe(dep)
			require.True(t, ok)
			require.Equal(t, KindDependency, fd.Kind, "text that names a dependency outage becomes a dependency failure")

			plain := errors.New("something else entirely")
			require.Same(t, plain, normalizeUnhandledError(ctx, plain))
			require.NoError(t, normalizeUnhandledError(ctx, nil))
		})
	}
}
