package httpdispatcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// The Recorder is the dispatcher's audit record of one request. These tests pin
// when the engine calls it and with what, using a recording double, and then pin
// hotel's own Recorder (the HBLog adapter) separately, so that either side can
// change without the other noticing.

// recordWith installs a recording Recorder next to hotel's other hooks and
// returns the recorders the dispatcher creates, one per request.
func recordWith(t *testing.T) *[]*recordingRecorder {
	t.Helper()
	var (
		mu      sync.Mutex
		created []*recordingRecorder
	)
	h := hk
	h.NewRecorder = func(context.Context) Recorder {
		r := &recordingRecorder{}
		mu.Lock()
		created = append(created, r)
		mu.Unlock()
		return r
	}
	withHooks(t, h)
	return &created
}

func recDo(t *testing.T, path, body string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	d, err := NewServiceDispatcherBuilder().Build()
	require.NoError(t, err)
	d.RegisterService(recSvc{})
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	d.Dispatch(rec, req)
	return rec
}

// ---- when the engine calls the Recorder -----------------------------------------

func TestRecorderFollowsARequestFromBeginToFinish(t *testing.T) {
	created := recordWith(t)
	body := `{"name":"x"}`

	rec := recDo(t, "/api/recsvc/ping", body, func(r *http.Request) {
		r.Header.Set("Trace-Id", "trace-rec-1")
		r.Header.Set("Session-Id", "S-rec")
	})

	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, *created, 1, "one record per request")
	r := (*created)[0]

	require.Equal(t, []string{"begin", "authenticated", "set-input-body", "set-output-header", "set-output", "finish"}, r.names(),
		"the request side is written first, the response next, and Finish is the last call the pipeline makes for a successful request")

	facts := r.find("begin")[0].arg.(RequestFacts)
	require.Equal(t, "trace-rec-1", facts.TraceID)
	require.Equal(t, "S-rec", facts.SessionID)
	require.Equal(t, "/api/recsvc/ping", facts.Path)
	require.EqualValues(t, len(body), facts.ContentLength)
	require.Equal(t, []string{"trace-rec-1"}, facts.Headers["Trace-Id"], "the request headers the dispatcher understands, as sent")

	require.Equal(t, body, r.find("set-input-body")[0].arg, "the raw body is captured before it is decoded")
	out := r.find("set-output")[0].arg.(recOutput)
	require.EqualValues(t, http.StatusOK, out.status)
	require.Equal(t, rec.Body.String(), out.body, "the recorded body is the body that was sent")
	require.EqualValues(t, rec.Body.Len(), out.size)
	require.Contains(t, rec.Body.String(), "marker-from-recorder", "the handler ran under the context Begin returned")
	require.Equal(t, "trace-rec-1", rec.Header().Get("Trace-Id"), "the response carries the trace id the record carries")

	finish := r.find("finish")[0].arg.(RequestOutcome)
	require.NoError(t, finish.Err)
	require.Equal(t, "/api/recsvc/ping", finish.Path)
	require.GreaterOrEqual(t, int64(finish.Cost), int64(0))
}

func TestRecorderReceivesTheErrorARequestEndsWith(t *testing.T) {
	created := recordWith(t)

	rec := recDo(t, "/api/recsvc/boom", `{"name":"x"}`, nil)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Len(t, *created, 1)
	r := (*created)[0]
	finish := r.find("finish")
	require.Len(t, finish, 1, "a request is finished exactly once")
	require.Error(t, finish[0].arg.(RequestOutcome).Err)
	require.Contains(t, finish[0].arg.(RequestOutcome).Err.Error(), "boom")
	out := r.find("set-output")
	require.NotEmpty(t, out)
	require.EqualValues(t, http.StatusInternalServerError, out[len(out)-1].arg.(recOutput).status)
}

// A request that fails before its parameters are parsed (here an anonymous call
// to an endpoint that needs a login) has no record yet. The dispatcher creates it
// while it handles the error, so the failure is still recorded, and what it
// records then is only the request side.
func TestRecorderIsCreatedLazilyForARequestRefusedBeforeParsing(t *testing.T) {
	created := recordWith(t)

	rec := recDo(t, "/api/recsvc/guarded", `{"name":"x"}`, nil)

	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Len(t, *created, 1)
	r := (*created)[0]
	names := r.names()
	require.Equal(t, "begin", names[0])
	require.NotContains(t, names, "authenticated", "nobody authenticated")
	require.NotContains(t, names, "set-input-body", "the body was never parsed")
	finish := r.find("finish")
	require.Len(t, finish, 1)
	require.Error(t, finish[0].arg.(RequestOutcome).Err)
}

// An endpoint that takes a transient secret asks for suppression before its body
// is captured; the recorder must hear about it first, or a persistence pipeline
// could see the body.
func TestRecorderIsToldToSuppressBeforeTheBodyIsCaptured(t *testing.T) {
	created := recordWith(t)

	recDo(t, "/api/recsvc/secret", `{"name":"draft-secret"}`, nil)

	require.Len(t, *created, 1)
	names := (*created)[0].names()
	suppress, capture := -1, -1
	for i, n := range names {
		switch n {
		case "suppress":
			suppress = i
		case "set-input-body":
			capture = i
		}
	}
	require.GreaterOrEqual(t, suppress, 0, "suppress was never called: %v", names)
	require.Greater(t, capture, suppress, "the body was captured before suppress: %v", names)

	// And an ordinary endpoint never asks.
	recDo(t, "/api/recsvc/ping", `{"name":"x"}`, nil)
	require.NotContains(t, (*created)[1].names(), "suppress")
}

func TestRecorderIsGivenTheBusinessObjectARequestNames(t *testing.T) {
	created := recordWith(t)

	recDo(t, "/api/recsvc/biz", `{"orderId":"ORD-42"}`, nil)

	require.Len(t, *created, 1)
	require.Equal(t, "order/ORD-42", (*created)[0].find("set-biz-ref")[0].arg)
}

// A host that supplies no Recorder gets no recording and no failure.
func TestNoRecorderMeansNothingIsRecordedAndNothingFails(t *testing.T) {
	h := hk
	h.NewRecorder = nil
	withHooks(t, h)

	for _, path := range []string{"/api/recsvc/ping", "/api/recsvc/secret", "/api/recsvc/biz", "/api/recsvc/boom", "/api/recsvc/guarded"} {
		rec := recDo(t, path, `{"name":"x","orderId":"1"}`, nil)
		require.NotEqual(t, 0, rec.Code, path)
		require.NotContains(t, rec.Body.String(), "panic", path)
	}

	ctx := &Context{Request: httptest.NewRequest(http.MethodPost, "/api/x", nil)}
	require.Nil(t, ctx.ensureRecorder(context.Background(), ctx.ensureRequestContext()))
	require.Nil(t, ctx.Recorder)
}
