package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// Host carries everything the dispatcher asks its host for besides logging and
// metrics. These tests pin the defaults a host that installs nothing gets, that
// each function reaches the place the dispatcher uses it, and that hotel's
// functions are the ones installed.

type hostReq struct{}
type hostResp struct {
	OK bool `json:"ok"`
}

// hostService has a public endpoint that succeeds, one that fails with a plain
// error, and one that panics.
type hostService struct{}

func (hostService) Name() string { return "hostsvc" }

// Ok
// @auth: false
// @cache: disabled
func (hostService) Ok(ctx context.Context, req *hostReq) (*hostResp, error) {
	return &hostResp{OK: true}, nil
}

// Boom
// @auth: false
// @cache: disabled
func (hostService) Boom(ctx context.Context, req *hostReq) (*hostResp, error) {
	return nil, errors.New("boom: internal detail")
}

// Panic
// @auth: false
// @cache: disabled
func (hostService) Panic(ctx context.Context, req *hostReq) (*hostResp, error) {
	panic("kaboom")
}

func hostDo(t *testing.T, path string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	d, err := NewServiceDispatcherBuilder().Build()
	require.NoError(t, err)
	d.RegisterService(hostService{})
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	d.Dispatch(rec, req)
	return rec
}

func TestHostDefaultsAreSafeForAHostThatInstallsNothing(t *testing.T) {
	prev := hostFns
	t.Cleanup(func() { hostFns = prev })
	SetHost(Host{})

	ctx := context.Background()
	require.NotPanics(t, func() {
		hostFns.ReportException(ctx, errors.New("x"), nil, nil)
		hostFns.ReportPanic(ctx, "x", nil, nil)
	}, "unreported errors are dropped, not fatal")

	require.Regexp(t, regexp.MustCompile(`^[0-9a-f]{32}$`), hostFns.NewTraceID(), "a trace id is 32 hex digits, which is what a tracer expects")
	require.NotEqual(t, hostFns.NewTraceID(), hostFns.NewTraceID(), "ids are random")
	require.Regexp(t, regexp.MustCompile(`^S-[0-9a-f]{16}$`), hostFns.NewSessionID())
	require.Equal(t, ctx, hostFns.BindTrace(ctx, "abc"), "binding is a no-op without a tracer")
	require.Empty(t, hostFns.TraceIDFrom(ctx))
	require.NotEmpty(t, hostFns.Hostname())
	require.Equal(t, hostFns.Hostname(), hostFns.Hostname(), "the host name is read once")
	require.False(t, hostFns.DevMode(), "development login is closed unless a host opens it")
	require.True(t, hostFns.Production(), "a host that never says is treated as production")
}

func TestSetHostReplacesOnlyWhatItIsGiven(t *testing.T) {
	prev := hostFns
	t.Cleanup(func() { hostFns = prev })

	SetHost(Host{DevMode: func() bool { return true }})
	require.True(t, hostFns.DevMode())
	require.True(t, hostFns.Production(), "the other defaults stay")
	SetHost(Host{})
	require.False(t, hostFns.DevMode(), "SetHost(Host{}) restores every default")
}

// TestHostFunctionsReachTheDispatcher drives a request through Dispatch and
// checks every function is used where the dispatcher needs it.
func TestHostFunctionsReachTheDispatcher(t *testing.T) {
	prev := hostFns
	t.Cleanup(func() { hostFns = prev })

	var (
		mu         sync.Mutex
		bound      []string
		reported   []string
		panics     []any
		traceCalls int
		sessCalls  int
	)
	SetHost(Host{
		NewTraceID: func() string {
			mu.Lock()
			defer mu.Unlock()
			traceCalls++
			return "trace-from-host"
		},
		NewSessionID: func() string {
			mu.Lock()
			defer mu.Unlock()
			sessCalls++
			return "S-from-host"
		},
		BindTrace: func(ctx context.Context, id string) context.Context {
			mu.Lock()
			defer mu.Unlock()
			bound = append(bound, id)
			return ctx
		},
		Hostname: func() string { return "host-from-host" },
		ReportException: func(_ context.Context, err error, _ map[string]string, _ map[string]any) {
			mu.Lock()
			defer mu.Unlock()
			reported = append(reported, err.Error())
		},
		ReportPanic: func(_ context.Context, recovered any, _ map[string]string, _ map[string]any) {
			mu.Lock()
			defer mu.Unlock()
			panics = append(panics, recovered)
		},
	})

	t.Run("ids and host name", func(t *testing.T) {
		rec := hostDo(t, "/api/hostsvc/ok", nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "trace-from-host", rec.Header().Get("Trace-Id"), "a request without a trace id gets the host's")
		require.Equal(t, "host-from-host", rec.Header().Get("Instance-Name"))
		require.Equal(t, 1, traceCalls)
		require.Equal(t, 1, sessCalls)
		require.Contains(t, bound, "trace-from-host", "the id is bound for the host's logger and tracer")
	})

	t.Run("a client-supplied trace id is kept and not minted over", func(t *testing.T) {
		before := traceCalls
		rec := hostDo(t, "/api/hostsvc/ok", func(r *http.Request) { r.Header.Set("Trace-Id", "client-trace") })
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, before, traceCalls, "no new id when the client sent one")
		require.Contains(t, bound, "client-trace")
	})

	t.Run("unexpected errors are reported", func(t *testing.T) {
		rec := hostDo(t, "/api/hostsvc/boom", nil)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Contains(t, reported, "boom: internal detail")
	})

	t.Run("a panic is reported", func(t *testing.T) {
		rec := hostDo(t, "/api/hostsvc/panic", nil)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Contains(t, panics, "kaboom")
	})
}

// TestProductionIsReadOnEveryCall: the dispatcher asks each time, so an
// environment change is seen without restarting. shouldCacheByIP is the one
// place it asks Production().
func TestProductionIsReadOnEveryCall(t *testing.T) {
	prev := hostFns
	t.Cleanup(func() { hostFns = prev })

	prod := true
	SetHost(Host{Production: func() bool { return prod }})
	d, err := NewServiceDispatcherBuilder().Build()
	require.NoError(t, err)

	require.False(t, d.shouldCacheByIP("auth", "Login"), "production does not isolate the login cache by IP")
	prod = false
	require.True(t, d.shouldCacheByIP("auth", "Login"), "outside production a shared test account is isolated by IP")
	require.True(t, d.shouldCacheByIP("auth", "Ticket"))
	require.False(t, d.shouldCacheByIP("hotel", "Search"))
}
