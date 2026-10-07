package httpdispatcher

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sessionHeaderStreamingOutput struct{ observed *string }

func (s sessionHeaderStreamingOutput) Stream(w http.ResponseWriter) error {
	if s.observed != nil {
		*s.observed = w.Header().Get("Session-Id")
	}
	_, err := w.Write([]byte("event: ready\ndata: {}\n\n"))
	return err
}

func (sessionHeaderStreamingOutput) GetLogData() interface{} { return nil }

func TestServiceDispatcherRenderErrorWritesInternalErrorOnce(t *testing.T) {
	const serviceName, methodName = "dispatcher-test", "renderInternalErrorOnce"
	recorder := httptest.NewRecorder()
	strict := &strictResponseWriter{ResponseWriter: recorder}
	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodPost, "/api/test", nil),
		Response: strict,
		RouteInfo: RouteInfo{
			Service: serviceName,
			Method:  methodName,
		},
	}

	dispatcher := &ServiceDispatcher{}
	require.NoError(t, dispatcher.renderError(ctx, errors.New("internal failure")))
	require.Equal(t, 1, strict.writeHeaderCalls)
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.Contains(t, recorder.Body.String(), fmt.Sprintf(`"code":%d`, http.StatusInternalServerError))
}

func TestContext_writeStreamingOutputEmitsAuthoritativeSessionID(t *testing.T) {
	t.Run("generates first-stream session header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/test?sessionId=body-session", strings.NewReader(`{"sessionId":"body-session"}`))
		recorder := httptest.NewRecorder()
		ctx := &Context{Request: req, Response: recorder, Output: sessionHeaderStreamingOutput{}}
		ctx.ensureRequestContext()

		observed := ""
		require.NoError(t, ctx.writeStreamingOutput(sessionHeaderStreamingOutput{observed: &observed}))
		require.NotEmpty(t, ctx.InputHeaders.SessionID())
		assert.NotEqual(t, "body-session", ctx.InputHeaders.SessionID())
		assert.Equal(t, ctx.InputHeaders.SessionID(), observed)
		assert.Equal(t, ctx.InputHeaders.SessionID(), recorder.Header().Get("Session-Id"))
	})

	t.Run("echoes incoming session header unchanged", func(t *testing.T) {
		const sessionID = "client-session-123"
		req := httptest.NewRequest(http.MethodPost, "/api/test", nil)
		req.Header.Set("Session-Id", sessionID)
		recorder := httptest.NewRecorder()
		ctx := &Context{Request: req, Response: recorder, Output: sessionHeaderStreamingOutput{}}
		ctx.ensureRequestContext()

		observed := ""
		ctx.Output = sessionHeaderStreamingOutput{observed: &observed}
		require.NoError(t, ctx.writeStreamingOutput(sessionHeaderStreamingOutput{observed: &observed}))
		assert.Equal(t, sessionID, ctx.InputHeaders.SessionID())
		assert.Equal(t, sessionID, observed)
		assert.Equal(t, sessionID, recorder.Header().Get("Session-Id"))
	})
}
