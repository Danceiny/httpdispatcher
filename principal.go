package httpdispatcher

import "context"

// CallerLabels name the caller on the dispatcher's metrics (the last three labels
// before the cache or error label, see Metrics). How a host models its callers is
// its own business; an anonymous caller is the zero CallerLabels.
type CallerLabels struct {
	Tenant   string
	Customer string
	// APIKey is set only for a caller that authenticates with an API key.
	APIKey string
}

// ReportKind says which of the dispatcher's reports a host is describing the
// caller for.
type ReportKind int

const (
	// ReportError is the report of a request that ended in a server-side failure.
	ReportError ReportKind = iota + 1
	// ReportPanic is the report of a recovered panic.
	ReportPanic
)

// PrincipalOps is how the dispatcher's core learns about the caller of a request,
// which is the host's own concept (hotel: a login user, and the tenant, brand and
// customer entities it acts for). The caller is established by authentication; for
// an unauthenticated request every method answers for an anonymous caller. Without
// a PrincipalOps every caller is anonymous: nothing about the caller reaches the
// metrics or the reports, no request field is filled with the caller, nothing is
// added to the request context and no per-caller rate limit applies.
type PrincipalOps interface {
	// Labels names the caller on the request's metrics.
	Labels(c *Context) CallerLabels
	// ReportFields are what the host says about the caller in an error report or a
	// panic report: the fields it wants added to the report's extra data.
	ReportFields(c *Context, kind ReportKind) map[string]any
	// Operator is what a request field named "operator" is filled with, nil when
	// there is nothing to fill it with. A field of a type it is not assignable to
	// is left as it was.
	Operator(c *Context) any
	// Bind returns ctx carrying the caller, for the code the request calls. It runs
	// each time the request context is rebuilt, so it may be asked before the caller
	// is known and must then return ctx unchanged.
	Bind(ctx context.Context, c *Context) context.Context
	// RateLimitResources are the names of the rate-limit rules this caller is held
	// to on this request, in the order they are tried. A name with no rule is
	// skipped; a rule that refuses the request ends it.
	RateLimitResources(c *Context) []string
}

func callerLabels(c *Context) CallerLabels {
	if hk.Principal == nil {
		return CallerLabels{}
	}
	return hk.Principal.Labels(c)
}

// addCallerFields adds what the host says about the caller to a report's extra
// data.
func addCallerFields(c *Context, kind ReportKind, extra map[string]interface{}) {
	if hk.Principal == nil {
		return
	}
	for k, v := range hk.Principal.ReportFields(c, kind) {
		extra[k] = v
	}
}

func callerOperator(c *Context) any {
	if hk.Principal == nil {
		return nil
	}
	return hk.Principal.Operator(c)
}

func bindCaller(ctx context.Context, c *Context) context.Context {
	if hk.Principal == nil {
		return ctx
	}
	return hk.Principal.Bind(ctx, c)
}

func callerRateLimitResources(c *Context) []string {
	if hk.Principal == nil {
		return nil
	}
	return hk.Principal.RateLimitResources(c)
}
