package httpdispatcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseArgs_AllowsTypedRequestWithinBodyLimit(t *testing.T) {
	dispatcher := &ServiceDispatcher{}
	method := reflect.ValueOf(&parseArgsBodyLimitedService{}).MethodByName("Handle")
	req := httptest.NewRequest(http.MethodPost, "/api/test/limited", strings.NewReader(`{"name":"ok"}`))
	ctx := &Context{Request: req, Response: httptest.NewRecorder(), Start: time.Now()}

	_, args, err := dispatcher.parseArgs(ctx, method)
	require.NoError(t, err)
	require.Len(t, args, 2)
	parsed, ok := args[1].Interface().(*parseArgsBodyLimitedReq)
	require.True(t, ok)
	assert.Equal(t, "ok", parsed.Name)
}

func TestParseArgs_EmptyBodyStillFallsBackToQueryParsing(t *testing.T) {
	dispatcher := &ServiceDispatcher{}
	method := reflect.ValueOf(&parseArgsTraceService{}).MethodByName("Handle")

	req := httptest.NewRequest(http.MethodPost, "/api/test/handle", strings.NewReader(""))
	ctx := &Context{Request: req, Response: httptest.NewRecorder(), Start: time.Now()}

	_, args, err := dispatcher.parseArgs(ctx, method)
	// A genuinely empty body keeps the historical contract: the query
	// fallback runs and the handler receives a zero-value struct, not a
	// truncated-body rejection.
	require.NoError(t, err)
	require.Len(t, args, 2)
	parsed, ok := args[1].Interface().(*parseArgsTraceReq)
	require.True(t, ok)
	assert.Empty(t, parsed.Name)
}

// cappedBodyReq opts into the pre-decode body cap, the way a service request
// type whose endpoint must not accept an unbounded payload does.
type cappedBodyReq struct {
	Name string `json:"name"`
}

const cappedBodyReqLimit = int64(64)

func (cappedBodyReq) MaxRequestBodyBytes() int64 { return cappedBodyReqLimit }

type cappedBodyService struct{}

func (cappedBodyService) Handle(context.Context, *cappedBodyReq) (string, error) { return "", nil }

func TestRequestBodyLimit_ReadsTheOptInContract(t *testing.T) {
	method := reflect.ValueOf(cappedBodyService{}).MethodByName("Handle")

	assert.Equal(t, cappedBodyReqLimit, requestBodyLimit(method))

	// A method whose request does not opt in keeps the dispatcher default.
	uncappedService := reflect.ValueOf(&parseArgsTraceService{}).MethodByName("Handle")
	assert.Zero(t, requestBodyLimit(uncappedService))
}

func TestSnapshotRequestBody_RejectsDeclaredOversizeBeforeBuffering(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/test/handle", strings.NewReader(strings.Repeat("x", 128)))
	req.ContentLength = cappedBodyReqLimit + 1

	_, err := snapshotRequestBody(req, cappedBodyReqLimit)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds")
}
