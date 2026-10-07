package httpdispatcher

import "context"

// Metrics are the counters and the timer the dispatcher reports through. Like
// Logger, the fields are plain functions: a host installs its own counters'
// Incr and Timing methods as method values, so the call costs no extra stack
// frame and a counter that logs with its caller still names the dispatcher line.
// A field left nil keeps the default, which records nothing.
//
// Label order is part of the contract, because the host's metrics are declared
// with positional label names:
//
//	APICallTiming, APICallCount: service, method, tenant, customer, apiKey, cacheHit
//	APICallBizErrCount:          service, method, tenant, customer, apiKey, code
//	BusinessInfoCount, BusinessErrCount: name
type Metrics struct {
	// APICallTiming records a request's latency in milliseconds.
	APICallTiming func(ctx context.Context, ms int64, labels ...string)
	// APICallCount counts requests.
	APICallCount func(ctx context.Context, labels ...string)
	// APICallBizErrCount counts requests that ended in an error.
	APICallBizErrCount func(ctx context.Context, labels ...string)
	// BusinessInfoCount counts informational business events.
	BusinessInfoCount func(ctx context.Context, labels ...string)
	// BusinessErrCount counts business failures.
	BusinessErrCount func(ctx context.Context, labels ...string)
	// BusinessErrWarnCount counts like BusinessErrCount and also writes a
	// warning for err; format and args describe it.
	BusinessErrWarnCount func(ctx context.Context, err error, name, format string, args ...any)
}

// mt is the installed Metrics. SetMetrics writes it once at start-up, before a
// request is served, and every later access only reads it.
var mt = defaultMetrics()

// SetMetrics installs the functions m provides and keeps the no-op default for
// the nil ones. Call it once during process start-up, before the first request.
func SetMetrics(m Metrics) {
	next := defaultMetrics()
	if m.APICallTiming != nil {
		next.APICallTiming = m.APICallTiming
	}
	if m.APICallCount != nil {
		next.APICallCount = m.APICallCount
	}
	if m.APICallBizErrCount != nil {
		next.APICallBizErrCount = m.APICallBizErrCount
	}
	if m.BusinessInfoCount != nil {
		next.BusinessInfoCount = m.BusinessInfoCount
	}
	if m.BusinessErrCount != nil {
		next.BusinessErrCount = m.BusinessErrCount
	}
	if m.BusinessErrWarnCount != nil {
		next.BusinessErrWarnCount = m.BusinessErrWarnCount
	}
	mt = next
}

func defaultMetrics() Metrics {
	return Metrics{
		APICallTiming:        func(context.Context, int64, ...string) {},
		APICallCount:         func(context.Context, ...string) {},
		APICallBizErrCount:   func(context.Context, ...string) {},
		BusinessInfoCount:    func(context.Context, ...string) {},
		BusinessErrCount:     func(context.Context, ...string) {},
		BusinessErrWarnCount: func(context.Context, error, string, string, ...any) {},
	}
}
