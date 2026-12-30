package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"sync"
)

// ---- a recording double --------------------------------------------------------

type recEvent struct {
	name string
	arg  any
}

type recordingRecorder struct {
	mu     sync.Mutex
	events []recEvent
	facts  RequestFacts
	body   string
}

func (r *recordingRecorder) add(name string, arg any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recEvent{name, arg})
}

// names returns the call names in order, with consecutive repeats collapsed.
func (r *recordingRecorder) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if len(out) == 0 || out[len(out)-1] != e.name {
			out = append(out, e.name)
		}
	}
	return out
}

func (r *recordingRecorder) find(name string) []recEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []recEvent
	for _, e := range r.events {
		if e.name == name {
			out = append(out, e)
		}
	}
	return out
}

type recMarkerKey struct{}

func (r *recordingRecorder) Begin(ctx context.Context, f RequestFacts) context.Context {
	r.mu.Lock()
	r.facts = f
	r.mu.Unlock()
	r.add("begin", f)
	return context.WithValue(ctx, recMarkerKey{}, "marker-from-recorder")
}
func (r *recordingRecorder) Authenticated(c *Context) { r.add("authenticated", c) }
func (r *recordingRecorder) Suppress()                { r.add("suppress", nil) }
func (r *recordingRecorder) InputBody() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body
}
func (r *recordingRecorder) SetInputBody(body string) {
	r.mu.Lock()
	r.body = body
	r.mu.Unlock()
	r.add("set-input-body", body)
}
func (r *recordingRecorder) SetBizRef(bizType, bizID string) { r.add("set-biz-ref", bizType+"/"+bizID) }

type recOutput struct {
	status int64
	body   string
	size   int64
}

func (r *recordingRecorder) SetOutput(status int64, body string, size int64) {
	r.add("set-output", recOutput{status, body, size})
}
func (r *recordingRecorder) SetOutputHeader(h http.Header) { r.add("set-output-header", h.Clone()) }
func (r *recordingRecorder) TraceID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.facts.TraceID
}
func (r *recordingRecorder) Finish(_ context.Context, o RequestOutcome) { r.add("finish", o) }

// ---- the service the dispatcher serves -----------------------------------------

type recSvcReq struct {
	Name string `json:"name"`
}
type recSvcResp struct {
	Marker string `json:"marker"`
	Name   string `json:"name"`
}
type recSvcBizReq struct {
	OrderID string `json:"orderId"`
}

func (r recSvcBizReq) GetBizType() string { return "order" }
func (r recSvcBizReq) GetBizId() string   { return r.OrderID }

type recSvc struct{}

func (recSvc) Name() string { return "recsvc" }

// Ping
// @auth: false
// @cache: disabled
func (recSvc) Ping(ctx context.Context, req *recSvcReq) (*recSvcResp, error) {
	marker, _ := ctx.Value(recMarkerKey{}).(string)
	return &recSvcResp{Marker: marker, Name: req.Name}, nil
}

// Boom
// @auth: false
// @cache: disabled
func (recSvc) Boom(ctx context.Context, req *recSvcReq) (*recSvcResp, error) {
	return nil, errors.New("boom: internal detail")
}

// Secret takes a transient draft that must never be persisted.
// @auth: false
// @cache: disabled
// @hblog: disabled
func (recSvc) Secret(ctx context.Context, req *recSvcReq) (*recSvcResp, error) {
	return &recSvcResp{Name: req.Name}, nil
}

// Biz
// @auth: false
// @cache: disabled
func (recSvc) Biz(ctx context.Context, req *recSvcBizReq) (*recSvcResp, error) {
	return &recSvcResp{Name: req.OrderID}, nil
}

// Guarded needs a login, so an anonymous request is refused before any parsing.
// @cache: disabled
// @permission: recsvc.read
func (recSvc) Guarded(ctx context.Context, req *recSvcReq) (*recSvcResp, error) {
	return &recSvcResp{}, nil
}
