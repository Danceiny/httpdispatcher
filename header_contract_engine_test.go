package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- the installed header struct -------------------------------------------------

// A host that names no header struct gets StandardHeader, which carries what the
// dispatcher itself reads and writes: the correlation ids, Language, the client IP,
// and an Authorization it clears.
func TestHeaderSpecDefaultsToStandardHeader(t *testing.T) {
	withHooks(t, Hooks{})
	ctx := &Context{Request: newHeaderRequest(map[string]string{
		"Request-Id": "req-1", "Trace-Id": "trace-1", "Language": "zh-CN", "Authorization": gwHdrBearerValue,
	})}

	header := ctx.ensureRequestContext()

	got, ok := header.Value().(StandardHeader)
	require.True(t, ok, "the value is a %T", header.Value())
	assert.Equal(t, "req-1", got.RequestID)
	assert.Equal(t, "trace-1", got.TraceID)
	assert.Equal(t, "zh-CN", got.Language)
	assert.NotEmpty(t, got.SessionID, "a missing Session-Id is generated")
	assert.Equal(t, "10.1.2.3", got.IP)
	assert.Empty(t, got.Authorization, "the credential is not carried in the parsed header")
	assert.Equal(t, got, ctx.InputHeaders.Value())
}

// The dispatcher reads and writes its own fields by api.header name, whatever the
// Go fields are called or wherever they are nested, and fills the host's other
// fields from their headers.
func TestHeaderSpecWorksOnTheHostsOwnStruct(t *testing.T) {
	withHook(t, func(h *Hooks) { h.Header = HeaderSpec{Prototype: &ownHeader{}} })
	ctx := &Context{Request: newHeaderRequest(map[string]string{
		"Request-Id": "req-2", "Language": "en", "X-Tenant": "t-9", "X-Retries": "3",
		"X-Forwarded-For": "203.0.113.7, 10.0.0.1", "Authorization": gwHdrBearerValue,
	})}

	header := ctx.ensureRequestContext()

	got, ok := header.Value().(ownHeader)
	require.True(t, ok, "the value is a %T", header.Value())
	assert.Equal(t, "req-2", got.Request)
	assert.Equal(t, "en", got.Lang)
	assert.Equal(t, "t-9", got.Tenant)
	assert.EqualValues(t, 3, got.Retries)
	assert.Equal(t, "203.0.113.7", got.ClientIP, "the first X-Forwarded-For hop")
	assert.Empty(t, got.Bearer)
	assert.NotEmpty(t, got.Trace)
	assert.NotEmpty(t, got.Session)

	assert.Equal(t, got.Trace, header.TraceID())
	assert.Equal(t, "req-2", header.RequestID())
	assert.Equal(t, got.Session, header.SessionID())
	assert.Equal(t, "en", header.Language())
	assert.Equal(t, "t-9", header.Get("X-Tenant"))
	assert.Equal(t, "3", header.Get("X-Retries"), "a non-string field reads as the string its header carries")
	assert.Empty(t, header.Get("X-No-Such-Header"))
}

// A header the dispatcher bound to a context is read back by the next
// normalisation: the ids survive, and a value of another type is not mistaken for
// the host's.
func TestHeaderBoundToTheContextIsReadBack(t *testing.T) {
	ctx := &Context{Request: newHeaderRequest(nil)}
	first := ctx.ensureRequestContext()
	require.NotEmpty(t, first.TraceID())

	again := (&Context{Request: ctx.Request}).ensureRequestContext()
	assert.Equal(t, first.TraceID(), again.TraceID(), "the bound trace id is reused, not regenerated")
	assert.Equal(t, first.SessionID(), again.SessionID())

	other := newHeaderRequest(nil)
	other = other.WithContext(context.WithValue(other.Context(), ctxHeader{}, "not a header"))
	assert.True(t, headerFromContext(other.Context()).IsZero(), "a value of another type reads as no header")
	assert.True(t, headerFromContext(context.Background()).IsZero())
}

// A request still gets answered under a header struct that Build would refuse: the
// fields the struct lacks read as empty and writes to them are dropped, and the
// zero Header answers "" to everything.
func TestHeaderWithoutCorrelationFieldsIsTolerated(t *testing.T) {
	withHook(t, func(h *Hooks) { h.Header = HeaderSpec{Prototype: noSessionHeader{}} })
	ctx := &Context{Request: newHeaderRequest(map[string]string{"Request-Id": "r-1"})}

	header := ctx.ensureRequestContext()

	assert.Equal(t, "r-1", header.RequestID())
	assert.NotEmpty(t, header.TraceID())
	assert.Empty(t, header.SessionID())

	var zero Header
	assert.True(t, zero.IsZero())
	assert.Nil(t, zero.Value())
	assert.Empty(t, zero.TraceID()+zero.RequestID()+zero.SessionID()+zero.Language()+zero.Get("Trace-Id"))
}

// ---- what the dispatcher puts on a response -------------------------------------

func responseHeaderCtx(t *testing.T, requestHeaders map[string]string) (*Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	ctx := &Context{Request: newHeaderRequest(requestHeaders), Response: rec}
	ctx.ensureRequestContext()
	ctx.End = goldenFixedTime
	ctx.Start = goldenFixedTime.Add(-5 * time.Millisecond)
	return ctx, rec
}

// Each way of answering sets its own subset of the dispatcher's headers: a JSON
// answer says which trace and host served it, a stream also echoes the session, an
// unknown failure also echoes the request id. A zero value is left out.
func TestResponseHeadersTheDispatcherSetsItself(t *testing.T) {
	in := map[string]string{"Request-Id": "req-9", "Trace-Id": "trace-9", "Session-Id": "sess-9"}
	host := hostFns.Hostname()

	t.Run("json", func(t *testing.T) {
		ctx, rec := responseHeaderCtx(t, in)
		ctx.renderJSONResponseHeaders()
		h := rec.Header()
		assert.Equal(t, "trace-9", h.Get("Trace-Id"))
		assert.Equal(t, host, h.Get("Instance-Name"))
		assert.Equal(t, "5", h.Get("Server-Cost-Milliseconds"))
		assert.Empty(t, h.Get("Session-Id"), "a JSON answer does not echo the session")
		assert.Empty(t, h.Get("Request-Id"))
	})

	t.Run("json answered within a millisecond omits the cost", func(t *testing.T) {
		ctx, rec := responseHeaderCtx(t, in)
		ctx.Start = ctx.End
		ctx.renderJSONResponseHeaders()
		assert.NotContains(t, rec.Header(), "Server-Cost-Milliseconds")
	})

	t.Run("stream", func(t *testing.T) {
		ctx, rec := responseHeaderCtx(t, in)
		observed := ""
		require.NoError(t, ctx.writeStreamingOutput(sessionHeaderStreamingOutput{observed: &observed}))
		h := rec.Header()
		assert.Equal(t, "trace-9", h.Get("Trace-Id"))
		assert.Equal(t, "sess-9", h.Get("Session-Id"))
		assert.Equal(t, host, h.Get("Instance-Name"))
		assert.Equal(t, "5", h.Get("Server-Cost-Milliseconds"))
		assert.Empty(t, h.Get("Request-Id"))
	})

	t.Run("unknown failure", func(t *testing.T) {
		ctx, rec := responseHeaderCtx(t, in)
		require.NoError(t, ctx.InternalUnknownError(errors.New("boom")))
		h := rec.Header()
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "trace-9", h.Get("Trace-Id"))
		assert.Equal(t, "req-9", h.Get("Request-Id"))
		assert.Equal(t, "sess-9", h.Get("Session-Id"))
		assert.Equal(t, host, h.Get("Instance-Name"))
		assert.Equal(t, "5", h.Get("Server-Cost-Milliseconds"))
		assert.Empty(t, h.Get("X-Cache-Key"))
	})
}
