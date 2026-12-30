package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Danceiny/httpdispatcher/apimeta"
	"github.com/alicebob/miniredis/v2"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type immediateAsync struct{ Async }

type responseIndexScoper struct{ tenantScoper }

func (responseIndexScoper) TenantBase(scope string) string {
	if strings.HasPrefix(scope, "http:"+batchTestTenant+":") {
		return batchTestTenant
	}
	return scope
}

func (immediateAsync) Do(ctx context.Context, f func(context.Context)) error {
	f(context.WithoutCancel(ctx))
	return nil
}

func TestSuccessfulBodylessWriteInvalidatesReads(t *testing.T) {
	for _, method := range []any{
		func(context.Context) error { return nil },
		func(context.Context) (any, error) { return nil, nil },
		func(context.Context) (*recSvcResp, error) { return nil, nil },
	} {
		t.Run(reflect.TypeOf(method).String(), func(t *testing.T) {
			d, cache := setupBatchInvalidation(t, 3)
			d.async = immediateAsync{}
			ctx := &Context{
				Request:  httptest.NewRequest(http.MethodPost, "/api/test/write", nil),
				Response: httptest.NewRecorder(), Session: struct{}{},
				Metadata: &apimeta.MethodMeta{MethodValue: reflect.ValueOf(method), OperationType: "write",
					CacheConfig: apimeta.APICacheConfig{Disabled: true}},
			}
			require.NoError(t, d.coreHandler(nilHandler)(ctx))
			require.Empty(t, cache.mr.Keys())
		})
	}
}

func newDispatchDefect(t *testing.T, method any, cache RedisClient) *ServiceDispatcher {
	t.Helper()
	d, err := (&ServiceDispatcher{}).Build()
	require.NoError(t, err)
	d.WithCache(cache)
	d.apis["/api/test/read"] = &apimeta.MethodMeta{
		ServiceName: "test", MethodName: "Read", AuthMethod: "none", OperationType: "read",
		MethodValue: reflect.ValueOf(method), CacheConfig: apimeta.APICacheConfig{TTL: 300},
	}
	return d
}

// The caller left while the handler was at work. That is no failure of ours, but
// the handler may have booked an order: its record stays and says who left.
func TestAbandonedRequestKeepsItsRecordAndIsNoError(t *testing.T) {
	for _, handlerErr := range []error{context.Canceled, fmt.Errorf("query: %w", context.Canceled), errors.New("driver: context canceled"), nil} {
		for _, abandoned := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/abandoned=%t", handlerErr, abandoned), func(t *testing.T) {
				oldHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}, NewRecorder: func(context.Context) Recorder { return &recordingRecorder{} }})
				t.Cleanup(func() { SetHooks(oldHooks) })
				logs := &logRecorder{}
				logs.install(t)
				oldHost, oldMetrics := hostFns, mt
				t.Cleanup(func() { hostFns, mt = oldHost, oldMetrics })
				errorsRecorded, errorsCounted := 0, 0
				SetHost(Host{ReportException: func(context.Context, error, map[string]string, map[string]any) { errorsRecorded++ }})
				SetMetrics(Metrics{APICallBizErrCount: func(context.Context, ...string) { errorsCounted++ }})
				reqCtx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var rec *recordingRecorder
				cache := &cacheRedis{}
				d := newDispatchDefect(t, func(ctx context.Context, _ *struct{}) (any, error) {
					rec = GetContextFromContext(ctx).Recorder.(*recordingRecorder)
					if abandoned {
						cancel()
					}
					return map[string]bool{"ok": true}, handlerErr
				}, cache)
				w := httptest.NewRecorder()
				d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(reqCtx))
				if abandoned {
					require.Zero(t, errorsRecorded)
					require.Zero(t, errorsCounted)
					require.Len(t, rec.find("finish"), 1, "the audit record is the only trace of what the handler did")
					outcome := rec.find("finish")[0].arg.(RequestOutcome)
					require.True(t, outcome.ClientClosed)
					require.NoError(t, outcome.Err)
					if handlerErr == nil {
						require.Len(t, rec.find("set-output"), 1, "what the handler answered is kept")
					} else {
						require.Empty(t, rec.find("set-output"))
						require.Empty(t, w.Body.String())
					}
					require.Empty(t, cache.stored)
					require.Contains(t, logs.joined(), "client closed request")
					require.Contains(t, logs.joined(), `"clientClosed":true`)
				} else if handlerErr != nil {
					require.Equal(t, 1, errorsRecorded)
					require.Equal(t, 1, errorsCounted)
					require.Error(t, rec.find("finish")[0].arg.(RequestOutcome).Err)
				} else {
					require.Zero(t, errorsRecorded)
					outcome := rec.find("finish")[0].arg.(RequestOutcome)
					require.NoError(t, outcome.Err)
					require.False(t, outcome.ClientClosed)
					require.NotContains(t, logs.joined(), "clientClosed")
					require.NotEmpty(t, cache.stored)
				}
			})
		}
	}
}

type cancelingResponseWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	err    error
}

func (w cancelingResponseWriter) Write(bs []byte) (int, error) {
	w.cancel()
	if w.err != nil {
		return 0, w.err
	}
	return w.ResponseRecorder.Write(bs)
}

type cancelingStream struct {
	cancel context.CancelFunc
	err    error
}

func (s cancelingStream) Stream(http.ResponseWriter) error {
	s.cancel()
	return s.err
}

func (cancelingStream) GetLogData() interface{} { return nil }

func TestAbandonedDuringRenderingIsMarked(t *testing.T) {
	for _, output := range []string{"json", "cache hit", "stream"} {
		for _, renderErr := range []error{nil, context.Canceled, fmt.Errorf("write: %w", http.ErrHandlerTimeout), context.DeadlineExceeded, errors.New("unrelated render failure")} {
			t.Run(fmt.Sprintf("%s/%v", output, renderErr), func(t *testing.T) {
				rec := &recordingRecorder{}
				oldHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}, NewRecorder: func(context.Context) Recorder { return rec }})
				t.Cleanup(func() { SetHooks(oldHooks) })
				logs := &logRecorder{}
				logs.install(t)
				oldHost, oldMetrics := hostFns, mt
				t.Cleanup(func() { hostFns, mt = oldHost, oldMetrics })
				errorsRecorded, errorsCounted := 0, 0
				SetHost(Host{ReportException: func(context.Context, error, map[string]string, map[string]any) { errorsRecorded++ }})
				SetMetrics(Metrics{APICallBizErrCount: func(context.Context, ...string) { errorsCounted++ }})
				reqCtx, cancel := context.WithCancel(context.Background())
				defer cancel()
				cache := &cacheRedis{}
				if output == "cache hit" {
					cache.value = jsonString(httpRespCacheItem{Key: "cached", Body: `{"ok":true}`})
				}
				d := newDispatchDefect(t, func(context.Context, *struct{}) (any, error) {
					if output == "stream" {
						return cancelingStream{cancel: cancel, err: renderErr}, nil
					}
					return map[string]bool{"ok": true}, nil
				}, cache)
				w := cancelingResponseWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel, err: renderErr}
				d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(reqCtx))
				require.ErrorIs(t, reqCtx.Err(), context.Canceled, "cancellation happens during rendering")
				require.Empty(t, cache.stored, "an abandoned response must not be cached")
				require.Len(t, rec.find("finish"), 1)
				outcome := rec.find("finish")[0].arg.(RequestOutcome)
				if renderErr == nil || errors.Is(renderErr, context.Canceled) || errors.Is(renderErr, http.ErrHandlerTimeout) {
					require.True(t, outcome.ClientClosed)
					require.NoError(t, outcome.Err)
					require.Contains(t, logs.joined(), "client closed request")
					require.Contains(t, logs.joined(), `"clientClosed":true`)
					require.Zero(t, errorsRecorded)
					require.Zero(t, errorsCounted)
					require.Empty(t, logs.errorLines, "a disconnect must not reach the host's error logger")
				} else {
					require.False(t, outcome.ClientClosed, "deadlines and unrelated failures stay errors")
					require.ErrorIs(t, outcome.Err, renderErr)
					require.Equal(t, 1, errorsRecorded)
					require.Equal(t, 1, errorsCounted)
				}
			})
		}
	}
}

// The handler failed and the caller left before the error answer was written: the
// failure is recorded and counted once, and the lost write is not a second error.
func TestAbandonedErrorAnswerKeepsOnlyTheHandlersError(t *testing.T) {
	for _, writeErr := range []error{context.Canceled, fmt.Errorf("write: %w", http.ErrHandlerTimeout), context.DeadlineExceeded, errors.New("unrelated write failure")} {
		t.Run(writeErr.Error(), func(t *testing.T) {
			rec := &recordingRecorder{}
			oldHooks := SetHooks(Hooks{NewRecorder: func(context.Context) Recorder { return rec }})
			t.Cleanup(func() { SetHooks(oldHooks) })
			logs := &logRecorder{}
			logs.install(t)
			oldMetrics := mt
			t.Cleanup(func() { mt = oldMetrics })
			errorsCounted := 0
			SetMetrics(Metrics{APICallBizErrCount: func(context.Context, ...string) { errorsCounted++ }})
			reqCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			refused := raise(KindNotFound, "no such order")
			d := newDispatchDefect(t, func(context.Context, *struct{}) (any, error) { return nil, refused }, nil)
			w := cancelingResponseWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel, err: writeErr}
			d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(reqCtx))
			require.ErrorIs(t, reqCtx.Err(), context.Canceled, "the caller leaves while the answer is written")
			require.Len(t, rec.find("finish"), 1)
			outcome := rec.find("finish")[0].arg.(RequestOutcome)
			require.ErrorIs(t, outcome.Err, refused)
			require.False(t, outcome.ClientClosed)
			require.Equal(t, 1, errorsCounted)
			if errors.Is(writeErr, context.Canceled) || errors.Is(writeErr, http.ErrHandlerTimeout) {
				require.Empty(t, logs.errorLines, "a disconnect must not reach the host's error logger")
			} else {
				require.Len(t, logs.errorLines, 1, "deadlines and unrelated write failures stay errors")
			}
		})
	}
}

type cancelingJSONMarshaler struct {
	cancel context.CancelFunc
	err    error
}

func (m cancelingJSONMarshaler) MarshalJSON() ([]byte, error) {
	if m.cancel != nil {
		m.cancel()
	}
	return nil, m.err
}

func TestSerializationCancellationReportsOnlyServerErrors(t *testing.T) {
	for _, marshalErr := range []error{context.Canceled, fmt.Errorf("marshal: %w", context.Canceled), errors.New("driver: context canceled"), context.DeadlineExceeded, errors.New("unrelated serialization failure")} {
		for _, abandoned := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/abandoned=%t", marshalErr, abandoned), func(t *testing.T) {
				rec := &recordingRecorder{}
				oldHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}, NewRecorder: func(context.Context) Recorder { return rec }})
				t.Cleanup(func() { SetHooks(oldHooks) })
				logs := &logRecorder{}
				logs.install(t)
				oldHost, oldMetrics := hostFns, mt
				t.Cleanup(func() { hostFns, mt = oldHost, oldMetrics })
				errorsRecorded, errorsCounted := 0, 0
				SetHost(Host{ReportException: func(context.Context, error, map[string]string, map[string]any) { errorsRecorded++ }})
				countError := func(context.Context, ...string) { errorsCounted++ }
				SetMetrics(Metrics{APICallBizErrCount: countError, BusinessErrCount: countError})
				reqCtx, cancel := context.WithCancel(context.Background())
				defer cancel()
				cache := &cacheRedis{}
				d := newDispatchDefect(t, func(context.Context, *struct{}) (any, error) {
					output := cancelingJSONMarshaler{err: marshalErr}
					if abandoned {
						output.cancel = cancel
					}
					return output, nil
				}, cache)
				w := httptest.NewRecorder()
				d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(reqCtx))
				require.Equal(t, abandoned, reqCtx.Err() == context.Canceled)
				require.Empty(t, cache.stored)
				require.Len(t, rec.find("finish"), 1)
				outcome := rec.find("finish")[0].arg.(RequestOutcome)
				clientClosed := abandoned && strings.Contains(marshalErr.Error(), context.Canceled.Error())
				require.Equal(t, clientClosed, outcome.ClientClosed)
				accessLines := 0
				for _, line := range logs.lines {
					if strings.Contains(line, `"path":"/api/test/read"`) {
						accessLines++
						require.Equal(t, clientClosed, strings.Contains(line, `"clientClosed":true`))
					}
				}
				require.Equal(t, 1, accessLines)
				if clientClosed {
					require.NoError(t, outcome.Err)
					require.Empty(t, rec.find("set-output"), "serialization produced no answer to record")
					require.Empty(t, w.Body.String())
					require.Empty(t, logs.errorLines, "a disconnect must not reach the host's error logger")
					require.Zero(t, errorsRecorded)
					require.Zero(t, errorsCounted)
				} else {
					require.ErrorContains(t, outcome.Err, marshalErr.Error())
					require.NotEmpty(t, logs.errorLines, "inner cancellation and deadline failures stay reportable")
					require.Equal(t, 1, errorsRecorded)
					require.Equal(t, 1, errorsCounted)
				}
			})
		}
	}
}

func TestAuthenticationDisconnectDoesNotReportErrors(t *testing.T) {
	for _, credential := range []string{"bearer", "optional bearer", "cookie", "mock cookie"} {
		for _, authErr := range []error{context.Canceled, fmt.Errorf("auth: %w", context.Canceled), errors.New("driver: context canceled"), http.ErrHandlerTimeout, context.DeadlineExceeded} {
			for _, abandoned := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%v/abandoned=%t", credential, authErr, abandoned), func(t *testing.T) {
					logs := &logRecorder{}
					logs.install(t)
					oldMetrics := mt
					t.Cleanup(func() { mt = oldMetrics })
					errorsCounted := 0
					SetMetrics(Metrics{BusinessErrCount: func(context.Context, ...string) { errorsCounted++ }})
					reqCtx, cancel := context.WithCancel(context.Background())
					defer cancel()
					if abandoned {
						cancel()
					}
					req := httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(context.WithoutCancel(reqCtx))
					authMethod := "jwt"
					switch credential {
					case "cookie":
						req.AddCookie(&http.Cookie{Name: AuthCookieName, Value: "credential"})
					case "mock cookie":
						req.AddCookie(&http.Cookie{Name: MockAuthCookieName, Value: "credential"})
					default:
						req.Header.Set("Authorization", "Bearer credential")
						if credential == "optional bearer" {
							authMethod = ""
						}
					}
					ctx := &Context{Request: req, Response: httptest.NewRecorder(), transportContext: reqCtx,
						Metadata: &apimeta.MethodMeta{AuthMethod: authMethod}}
					d := (&ServiceDispatcher{}).WithAuthenticator(&fakeAuthenticator{err: authErr})
					err := d.authenticateMiddleware(func(*Context) error {
						t.Fatal("failed authentication must not run the handler")
						return nil
					})(ctx)
					require.ErrorIs(t, err, authErr, "Dispatch still needs the original failure to mark the outcome")
					if abandoned && !errors.Is(authErr, context.DeadlineExceeded) {
						require.Empty(t, logs.errorLines)
						require.Zero(t, errorsCounted)
					} else {
						require.Equal(t, 1, errorsCounted, "inner cancellations and deadlines stay failures")
						if strings.Contains(credential, "bearer") {
							require.Len(t, logs.errorLines, 1)
						}
					}
				})
			}
		}
	}
}

type cancelingAuthenticator struct{ cancel context.CancelFunc }

func (a cancelingAuthenticator) Authenticate(*ServiceDispatcher, *Context, string) error {
	a.cancel()
	return context.Canceled
}

func TestAbandonedBeforeCoreHandlerKeepsItsRecord(t *testing.T) {
	rec := &recordingRecorder{}
	recordersCreated := 0
	oldHooks := SetHooks(Hooks{NewRecorder: func(context.Context) Recorder {
		recordersCreated++
		return rec
	}})
	t.Cleanup(func() { SetHooks(oldHooks) })
	logs := &logRecorder{}
	logs.install(t)
	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := newDispatchDefect(t, func(context.Context, *struct{}) (any, error) {
		t.Fatal("authentication stopped the request before coreHandler")
		return nil, nil
	}, nil)
	d.apis["/api/test/read"].AuthMethod = "jwt"
	d.WithAuthenticator(cancelingAuthenticator{cancel: cancel})
	req := httptest.NewRequest(http.MethodGet, "/api/test/read", nil).WithContext(reqCtx)
	req.Header.Set("Authorization", "Bearer credential")
	d.Dispatch(httptest.NewRecorder(), req)
	require.Equal(t, 1, recordersCreated)
	require.Len(t, rec.find("finish"), 1)
	outcome := rec.find("finish")[0].arg.(RequestOutcome)
	require.True(t, outcome.ClientClosed)
	require.NoError(t, outcome.Err)
	accessLines := 0
	for _, line := range logs.lines {
		if strings.Contains(line, `"path":"/api/test/read"`) && strings.Contains(line, `"clientClosed":true`) {
			accessLines++
		}
	}
	require.Equal(t, 1, accessLines)
}

func TestCacheHitAccessLogOmitsStoredHeaderValues(t *testing.T) {
	oldHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}})
	t.Cleanup(func() { SetHooks(oldHooks) })
	logs := &logRecorder{}
	logs.install(t)
	const cookie = "COOKIE-CREDENTIAL-36849"
	body := `{"header":{"sessionId":"support-session"}}`
	cache := &cacheRedis{value: jsonString(httpRespCacheItem{
		Key: "cache-key", Body: body, Header: `{"Set-Cookie":["session=` + cookie + `"],"X-Example":["private-value"]}`,
	})}
	d := newDispatchDefect(t, func(context.Context, *struct{}) (any, error) { t.Fatal("cache hit must skip handler"); return nil, nil }, cache)
	w := httptest.NewRecorder()
	d.Dispatch(w, httptest.NewRequest(http.MethodGet, "/api/test/read", nil))
	require.Contains(t, w.Header().Get("Set-Cookie"), cookie, "client still receives its cookie")
	require.NotContains(t, logs.joined(), cookie)
	require.NotContains(t, logs.joined(), "private-value")
	for _, want := range []string{`"key":"cache-key"`, `"bodyBytes":`, `"bodySha256":`, `"headerKeys":"Set-Cookie,X-Example"`} {
		require.Contains(t, logs.joined(), want)
	}
	require.Contains(t, jsonString(dispatcherLogValue(nil, map[string]any{"header": map[string]string{"sessionId": "support-session"}})), "support-session")
}

func TestResponseIndexRetainsOnlyLivingAnswers(t *testing.T) {
	mr := miniredis.RunT(t)
	client := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := &sessionRedis{c: client}
	oldHooks := SetHooks(Hooks{CacheScoper: responseIndexScoper{}})
	t.Cleanup(func() { SetHooks(oldHooks) })
	now := time.Now().Truncate(time.Second)
	mr.SetTime(now)
	ctx := &Context{Request: httptest.NewRequest(http.MethodGet, "/", nil), Response: httptest.NewRecorder(),
		RouteInfo: RouteInfo{Service: "test", Method: "Read"}, cacheWriter: cache, readScope: batchTestTenant}
	index := httpKeysIndexName(batchTestTenant, "test.Read")
	write := func(key string, ttl int) {
		ctx.cacheKey, ctx.cacheTTL = key, ttl
		ctx.writeHTTPResponseCache([]byte(`{"ok":true}`), false)
	}
	// Keep one long-lived answer so the index itself cannot expire during the
	// time travel. Continuous reads must prune old members, not merely refresh TTL.
	write("http:"+batchTestTenant+":long", 86400)
	for i := 0; i < 120; i++ {
		write(fmt.Sprintf("http:%s:answer:%d", batchTestTenant, i), 300)
		mr.FastForward(time.Minute)
		now = now.Add(time.Minute)
		mr.SetTime(now)
	}
	write("http:"+batchTestTenant+":latest", 300)
	members, err := client.ZRange(context.Background(), index, 0, -1).Result()
	require.NoError(t, err, "index must be a sorted set on a new key name")
	require.Len(t, members, 6, "long-lived answer and only the last five minutes remain")
	require.InDelta(t, (22 * time.Hour).Seconds(), mr.TTL(index).Seconds(), 1, "a short answer must not shorten the longest answer's index TTL")
	require.False(t, mr.Exists("http_keys:"+batchTestTenant+":test.Read"), "old plain sets are not reused")

	otherKey := "http:tenant:other:answer"
	otherIndex := httpKeysIndexName("tenant:other", "test.Read")
	require.NoError(t, client.Set(context.Background(), otherKey, "other", time.Minute).Err())
	require.NoError(t, client.ZAdd(context.Background(), otherIndex, red.Z{Score: float64(now.Add(time.Minute).UnixMilli()), Member: otherKey}).Err())
	legacyKey, legacyIndex := "legacy-response", "http_keys:"+batchTestTenant+":test.Read"
	require.NoError(t, client.Set(context.Background(), legacyKey, "legacy", 5*time.Minute).Err())
	require.NoError(t, client.SAdd(context.Background(), legacyIndex, legacyKey).Err())
	d := &ServiceDispatcher{cache: cache, async: immediateAsync{}}
	writeCtx := &Context{Request: httptest.NewRequest(http.MethodPost, "/api/test/write", nil), Response: httptest.NewRecorder(), Session: struct{}{},
		Metadata: &apimeta.MethodMeta{MethodValue: reflect.ValueOf(func(context.Context) error { return nil }),
			OperationType: "write", CacheConfig: apimeta.APICacheConfig{Disabled: true}}}
	require.NoError(t, d.coreHandler(nilHandler)(writeCtx))
	for _, key := range members {
		require.False(t, mr.Exists(key), key)
	}
	require.False(t, mr.Exists(index))
	require.True(t, mr.Exists(otherKey))
	require.True(t, mr.Exists(otherIndex))
	require.True(t, mr.Exists(legacyIndex), "old plain sets are not read or deleted")
	require.True(t, mr.Exists(legacyKey), "old-process responses drain by their own TTL")

	for _, ttl := range []int{600, 30, 600} {
		write("http:"+batchTestTenant+":replace", ttl)
		require.Equal(t, time.Duration(ttl)*time.Second, mr.TTL("http:"+batchTestTenant+":replace"))
		require.Equal(t, 10*time.Minute, mr.TTL(index), "a replaced answer never shortens its index entry")
	}
	mr.FastForward(10 * time.Minute)
	require.False(t, mr.Exists(index), "an idle index expires with its last answer")
	require.False(t, mr.Exists(legacyKey))
}
