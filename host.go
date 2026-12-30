package httpdispatcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"sync"
)

// Host gathers what the dispatcher asks its host for besides logging and
// metrics: where to report unexpected errors, how to mint and bind trace and
// session ids, and a few facts about the environment. As with Logger and
// Metrics the fields are plain functions, so a host installs its own functions
// directly and a host that attributes a line by counting stack frames keeps
// pointing at the dispatcher line. A field left nil keeps the safe default.
type Host struct {
	// ReportException sends an unexpected error, with tags and extra data, to the
	// host's error tracker. The default drops it.
	ReportException func(ctx context.Context, err error, tags map[string]string, extra map[string]any)
	// ReportPanic does the same for a recovered panic value. The default drops it.
	ReportPanic func(ctx context.Context, recovered any, tags map[string]string, extra map[string]any)
	// NewTraceID mints a trace id for a request that arrived without one. The
	// default is 32 random hex digits.
	NewTraceID func() string
	// NewSessionID mints a session id for a request that arrived without one. The
	// default is "S-" and 16 random hex digits.
	NewSessionID func() string
	// BindTrace returns ctx carrying traceID in whatever form the host's logger
	// and tracer read it back. The default returns ctx unchanged.
	BindTrace func(ctx context.Context, traceID string) context.Context
	// TraceIDFrom returns the trace id the host has bound to ctx, or "". The
	// default finds none.
	TraceIDFrom func(ctx context.Context) string
	// Hostname names this instance in response headers. The default is the
	// operating system's host name, read once.
	Hostname func() string
	// DevMode reports whether development conveniences are allowed, such as
	// logging in with a user key in place of a token. The default is false.
	DevMode func() bool
	// Production reports whether this is a production environment; some
	// test-only isolation is switched off there. The default is true, the
	// stricter answer for a host that never says.
	Production func() bool
	// NewAsync builds the background queue a dispatcher uses to invalidate cached
	// responses after a write. The default is a single in-process worker; a host
	// installs its own to get queue metrics or its own recovery.
	NewAsync func(name string, workers, buffer int) Async
}

// hostFns is the installed Host. SetHost writes it once at start-up, before a
// request is served, and every later access only reads it.
var hostFns = defaultHost()

// SetHost installs the functions h provides and keeps the default for the nil
// ones. Call it once during process start-up, before the first request.
func SetHost(h Host) {
	next := defaultHost()
	if h.ReportException != nil {
		next.ReportException = h.ReportException
	}
	if h.ReportPanic != nil {
		next.ReportPanic = h.ReportPanic
	}
	if h.NewTraceID != nil {
		next.NewTraceID = h.NewTraceID
	}
	if h.NewSessionID != nil {
		next.NewSessionID = h.NewSessionID
	}
	if h.BindTrace != nil {
		next.BindTrace = h.BindTrace
	}
	if h.TraceIDFrom != nil {
		next.TraceIDFrom = h.TraceIDFrom
	}
	if h.Hostname != nil {
		next.Hostname = h.Hostname
	}
	if h.DevMode != nil {
		next.DevMode = h.DevMode
	}
	if h.Production != nil {
		next.Production = h.Production
	}
	if h.NewAsync != nil {
		next.NewAsync = h.NewAsync
	}
	hostFns = next
}

var (
	defaultHostnameOnce sync.Once
	defaultHostname     string
)

func defaultHost() Host {
	return Host{
		ReportException: func(context.Context, error, map[string]string, map[string]any) {},
		ReportPanic:     func(context.Context, any, map[string]string, map[string]any) {},
		NewTraceID:      func() string { return randomHex(16) },
		NewSessionID:    func() string { return "S-" + randomHex(8) },
		BindTrace:       func(ctx context.Context, _ string) context.Context { return ctx },
		TraceIDFrom:     func(context.Context) string { return "" },
		Hostname: func() string {
			defaultHostnameOnce.Do(func() {
				name, err := os.Hostname()
				if err != nil || name == "" {
					name = "unknown"
				}
				defaultHostname = name
			})
			return defaultHostname
		},
		DevMode:    func() bool { return false },
		Production: func() bool { return true },
		NewAsync:   newWorkerQueue,
	}
}

// randomHex returns 2*n lowercase hex digits from crypto/rand.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("httpdispatcher: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}
