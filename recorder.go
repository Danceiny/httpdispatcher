package httpdispatcher

import (
	"context"
	"net/http"
	"time"
)

// Recorder is the audit record of one request: what came in, who the caller
// turned out to be, what went out, and how it ended. The dispatcher fills it in
// as the request moves through the pipeline and finishes it once, at the end; what
// a record is, where it goes and what it hides is the host's business. A host
// supplies one per request through Hooks.NewRecorder; without one nothing is
// recorded.
//
// Every method is called on the request's own goroutine, but not necessarily
// once or in a fixed order: Begin in particular runs again whenever the request
// context is rebuilt (after authentication, for one), so it refreshes fields
// rather than creating the record.
type Recorder interface {
	// Begin writes the request side of the record and returns ctx carrying the
	// record, so that code the request calls can add to it. The engine uses the
	// returned context for the rest of the request.
	Begin(ctx context.Context, r RequestFacts) context.Context
	// Authenticated tells the recorder that the request's caller is now known (or
	// known again); it reads the caller from c.
	Authenticated(c *Context)
	// Suppress keeps this request out of whatever persists records. The dispatcher
	// calls it for endpoints that accept transient secrets, before the body is
	// captured.
	Suppress()
	// InputBody returns the request body recorded so far, "" if none.
	InputBody() string
	// SetInputBody records the request body; "" erases it.
	SetInputBody(body string)
	// SetBizRef records the business object the request is about, when the request
	// type names one (BizRefGetter).
	SetBizRef(bizType, bizID string)
	// SetOutput records the response: its HTTP status, its body as sent (or a
	// description of it, for a stream) and the body size, -1 when unknown.
	SetOutput(status int64, body string, size int64)
	// SetOutputHeader records the response headers.
	SetOutputHeader(h http.Header)
	// TraceID is the trace id the record carries, "" before Begin.
	TraceID() string
	// Finish completes the record and hands it on. A request that ends in an error
	// answers the client after Finish (the record has always been emitted first),
	// so SetOutput and SetOutputHeader may still follow it; a recorder that takes a
	// snapshot on Finish does not see that output.
	Finish(ctx context.Context, o RequestOutcome)
}

// BizRefGetter is implemented by a request type that names the business object it
// is about. The dispatcher passes the reference to the Recorder.
type BizRefGetter interface {
	GetBizType() string
	GetBizId() string
}

// RequestFacts is the request side of a Recorder's record.
type RequestFacts struct {
	TraceID       string
	SessionID     string
	Path          string
	Headers       http.Header // the request headers the dispatcher understands, as sent
	ContentLength int64
}

// RequestOutcome is how a request ended.
type RequestOutcome struct {
	// Err is the error the request ended with, after normalisation; nil on success.
	Err  error
	Path string
	// Cost is the time from the start of the request to the end of its response,
	// never negative.
	Cost time.Duration
	// ClientClosed: the caller left before it had the whole answer. Err is nil
	// then; the work itself may be done, an order booked for example.
	ClientClosed bool
}

// ensureRequestContextAndRecorder is what parameter parsing starts with: the
// request context carries its header, and the request has a record.
func (c *Context) ensureRequestContextAndRecorder() Header {
	header := c.ensureRequestContext()
	c.recordCaller(c.ensureRecorder(c.Request.Context(), header))
	return header
}

// ensureRecorder returns the request's recorder, creating it through
// Hooks.NewRecorder the first time, after refreshing its request side. It is nil
// when the host records nothing.
func (c *Context) ensureRecorder(reqCtx context.Context, header Header) Recorder {
	if c == nil || c.Request == nil {
		return nil
	}
	if reqCtx == nil {
		reqCtx = c.Request.Context()
	}
	rec := c.Recorder
	if rec == nil {
		if hk.NewRecorder == nil {
			return nil
		}
		rec = hk.NewRecorder(reqCtx)
		c.Recorder = rec
	}
	reqCtx = rec.Begin(reqCtx, RequestFacts{
		TraceID:       header.TraceID(),
		SessionID:     header.SessionID(),
		Path:          c.Request.URL.Path,
		Headers:       extractHttpHeaders(header.Value()),
		ContentLength: c.Request.ContentLength,
	})
	c.Request = c.Request.WithContext(reqCtx)
	return rec
}

// recordCaller tells rec who the caller is. A nil rec is no recorder.
func (c *Context) recordCaller(rec Recorder) {
	if c == nil || rec == nil {
		return
	}
	rec.Authenticated(c)
}
