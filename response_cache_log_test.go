package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// 响应正文与缓存值不得落盘（hotel-be#34987）
//
// 响应缓存原本在三处把业务原文写进日志：命中回放时把整段响应体打出来，写入时打
// 512 字节预览，读缓存时打前 100 字符的缓存值。响应体是业务原文（客户姓名、
// 联系方式、订单明细、白标配置），缓存值是它的压缩副本，两者落进长期留存的日志
// 文件就是一次持续泄漏：UAT 实测单日约 5600 行。
//
// 这几条测试走真实的缓存路径（不是"没人读到"的推断），断言两件事同时成立：
//   - 正文、预览、缓存值的内容都不在日志里；
//   - 排障要用的东西还在：长度、sha256 摘要、缓存键、响应头名。

// logRecorder 收集测试期间引擎写出的每一行日志。
type logRecorder struct {
	lines      []string
	errorLines []string
}

func (r *logRecorder) install(t *testing.T) {
	t.Helper()
	previous := lg
	t.Cleanup(func() { lg = previous })
	SetLogger(Logger{
		Debug:  func(format string, args ...any) { r.record(format, args...) },
		Debugc: func(ctx context.Context, format string, args ...any) { r.record(format, args...) },
		Infoc:  func(ctx context.Context, format string, args ...any) { r.record(format, args...) },
		Warnc:  func(ctx context.Context, format string, args ...any) { r.record(format, args...) },
		Errorc: func(ctx context.Context, format string, args ...any) {
			r.errorLines = append(r.errorLines, fmt.Sprintf(format, args...))
			r.record(format, args...)
		},
	})
}

func (r *logRecorder) record(format string, args ...any) {
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func (r *logRecorder) joined() string {
	return strings.Join(r.lines, "\n")
}

// cacheRedis 是响应缓存路径用到的 RedisClient：答得出读和存两件事，把
// 存进去的值留下来好断言缓存本身没坏。没实现的方法落在内嵌的 nil 接口上，
// 调用即 panic（redis_client_engine_test.go 用的是同一手法）。
type cacheRedis struct {
	RedisClient
	value  string
	stored string
}

func (r *cacheRedis) GetCtx(ctx context.Context, key string) (string, error) { return r.value, nil }

func (r *cacheRedis) SetexCtx(_ context.Context, _, value string, _ int) error {
	r.stored = value
	return nil
}

func (r *cacheRedis) EvalCtx(_ context.Context, _ string, _ []string, args ...any) (any, error) {
	r.stored = args[0].(string)
	return nil, nil
}

// fixedCacheScoper 给每个调用方一个固定作用域。没有它引擎按设计不缓存
// （无法保证两个调用方不共享同一条缓存），读缓存那条日志根本走不到。
type fixedCacheScoper struct{}

func (fixedCacheScoper) UserContext(c *Context, userLevel bool) string { return "tenant-canary" }

func (fixedCacheScoper) TenantBase(scope string) string { return "tenant-canary" }

func (fixedCacheScoper) UserContextVariants(c *Context, userContext string) []string {
	return []string{userContext}
}

func (fixedCacheScoper) HeaderContext(h Header) string { return "hdr-canary" }

func (fixedCacheScoper) KeyedRequest(req reflect.Value) any { return req.Interface() }

func (fixedCacheScoper) SkipRead(h Header) bool { return false }

func (fixedCacheScoper) SkipWrite(h Header) bool { return false }

// 命中回放：整段响应体曾经被原样写进 INFO 日志。
func TestCachedResponseReplayDoesNotLogBody(t *testing.T) {
	const canary = "CANARY-REPLAY-34987"
	body := `{"guestName":"` + canary + `"}`

	rec := &logRecorder{}
	rec.install(t)

	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response: httptest.NewRecorder(),
		Output:   httpRespCacheItem{Body: body, Key: "cache-key-canary"},
	}
	ctx.responseCacheHit = true

	written, err := ctx.writeCachedJSONResponse()
	if err != nil {
		t.Fatalf("writeCachedJSONResponse failed: %v", err)
	}
	if !written {
		t.Fatal("a cache hit must be written out")
	}

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("响应正文不得出现在日志里：%s", joined)
	}
	for _, want := range []string{"bodyBytes=", "bodySha256="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %s 以便定位同一个响应：%s", want, joined)
		}
	}
}

// 写入缓存：合法 JSON 的正文曾以 512 字节预览的形式落盘。
func TestResponseCacheWriteDoesNotLogBody(t *testing.T) {
	const canary = "CANARY-WRITE-34987"
	body := `{"guestName":"` + canary + `","amount":42}`

	rec := &logRecorder{}
	rec.install(t)

	redis := &cacheRedis{}
	ctx := &Context{
		Request:     httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response:    httptest.NewRecorder(),
		cacheWriter: redis,
		cacheKey:    "http:whitelabel:GetWhiteLabelPublicConfig:hash:hdr-canary:tenant-canary:private:none",
		cacheTTL:    60,
	}
	ctx.Response.Header().Set("Content-Type", "application/json")

	ctx.writeHTTPResponseCache([]byte(body), false)

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("响应正文不得出现在日志里：%s", joined)
	}
	for _, want := range []string{"writing cache data", "bodyBytes=", "bodySha256=", "headerKeys="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %s 以便定位这次写入：%s", want, joined)
		}
	}
	if redis.stored == "" {
		t.Fatal("缓存本身必须照常写入：这次改动只动日志，不动缓存行为")
	}
}

// 写入缓存：非 JSON 正文曾以预览形式落在 ERROR 行上，而 ERROR 会被送进
// Sentry 与 GitHub（common/log/helper_sentry.go 只上报 Error/Fatal），正文因此
// 离开宿主。
func TestResponseCacheWriteErrorDoesNotLogBody(t *testing.T) {
	const canary = "CANARY-ERROR-34987"
	body := "not-json-" + canary

	rec := &logRecorder{}
	rec.install(t)

	redis := &cacheRedis{}
	ctx := &Context{
		Request:     httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response:    httptest.NewRecorder(),
		cacheWriter: redis,
		cacheKey:    "http:whitelabel:GetWhiteLabelPublicConfig:hash:hdr-canary:tenant-canary:private:none",
		cacheTTL:    60,
	}

	ctx.writeHTTPResponseCache([]byte(body), false)

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("响应正文不得出现在日志里：%s", joined)
	}
	for _, want := range []string{"response body is not valid JSON", "bodyBytes=", "bodySha256="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %s 以便定位这次写入：%s", want, joined)
		}
	}
}

// 读缓存：缓存值的前 100 字符曾被写进 INFO 日志，而缓存值就是响应体的副本。
func TestCacheReadDoesNotLogCachedValue(t *testing.T) {
	const canary = "CANARY-CACHE-34987"

	rec := &logRecorder{}
	rec.install(t)

	previousHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}})
	t.Cleanup(func() { SetHooks(previousHooks) })

	redis := &cacheRedis{value: `{"key":"k","body":"` + canary + `","header":"{}"}`}
	dispatcher := &ServiceDispatcher{}
	dispatcher.WithCache(redis)

	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response: httptest.NewRecorder(),
		RouteInfo: RouteInfo{
			Service: "whitelabel",
			Method:  "GetWhiteLabelPublicConfig",
		},
	}

	args := []reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(&MockHotelListReq{})}
	key, out := dispatcher.checkCache(ctx, Header{}, args)
	if key == "" {
		t.Fatal("缓存键应当算出来：没有 CacheScoper 时引擎按设计不缓存")
	}
	if _, ok := out.(httpRespCacheItem); !ok {
		t.Fatalf("缓存命中必须照常返回内容，实际拿到 %T", out)
	}

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("缓存值不得出现在日志里：%s", joined)
	}
	for _, want := range []string{"cacheKey:", "cacheValueBytes="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %s 以便定位这次读取：%s", want, joined)
		}
	}
}

// 读缓存：缓存值不是合法的缓存条目时，解析错误曾把缓存值原文带进日志。缓存值
// 就是响应正文的副本，所以这条错误同样是一条正文出口。
func TestCacheReadUnmarshalErrorDoesNotLogCachedValue(t *testing.T) {
	const canary = "CANARY-UNMARSHAL-34987"

	rec := &logRecorder{}
	rec.install(t)

	previousHooks := SetHooks(Hooks{CacheScoper: fixedCacheScoper{}})
	t.Cleanup(func() { SetHooks(previousHooks) })

	redis := &cacheRedis{value: "not-json-" + canary}
	dispatcher := &ServiceDispatcher{}
	dispatcher.WithCache(redis)

	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response: httptest.NewRecorder(),
		RouteInfo: RouteInfo{
			Service: "whitelabel",
			Method:  "GetWhiteLabelPublicConfig",
		},
	}

	args := []reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(&MockHotelListReq{})}
	dispatcher.checkCache(ctx, Header{}, args)

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("缓存值不得出现在日志里：%s", joined)
	}
	if !strings.Contains(joined, "Failed to unmarshal cache value") {
		t.Fatalf("日志必须说明这次读取失败了：%s", joined)
	}
}

// 响应头不得落盘（hotel-be#34978）
//
// 缓存条目里存着当时的整份响应头，而响应头里可能有 Set-Cookie 这类凭据（response_cache.go
// 里 "cache log payload bounds" 那段注释对写入侧早就这么说）。写入侧只打头名，命中回放这一
// 侧却把整份头原样写进日志。

// 命中回放：存的响应头曾被整份写进 INFO 日志。
func TestCachedResponseReplayDoesNotLogHeaderValues(t *testing.T) {
	const canary = "CANARY-HEADER-34978"
	header := `{"Content-Type":["application/json"],"Set-Cookie":["session=` + canary + `"],"Trace-Id":["trace-1"]}`

	rec := &logRecorder{}
	rec.install(t)

	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response: httptest.NewRecorder(),
		Output:   httpRespCacheItem{Body: `{"ok":true}`, Header: header, Key: "cache-key-canary"},
	}
	ctx.responseCacheHit = true

	written, err := ctx.writeCachedJSONResponse()
	if err != nil {
		t.Fatalf("writeCachedJSONResponse failed: %v", err)
	}
	if !written {
		t.Fatal("a cache hit must be written out")
	}

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("响应头的值不得出现在日志里：%s", joined)
	}
	if want := "write response cache header: headerKeys=Content-Type,Set-Cookie,Trace-Id"; !strings.Contains(joined, want) {
		t.Fatalf("日志应保留头名以便定位这次回放（%s）：%s", want, joined)
	}
}

// 命中回放：存的响应头解析失败时，ERROR 行曾带着头的原文，还带着 sonic 的错误——sonic 的
// 语法错误把出错位置附近的源码带在消息里。ERROR 会被送进 Sentry 与 GitHub。
func TestCachedResponseHeaderUnmarshalErrorDoesNotLogHeader(t *testing.T) {
	const canary = "CANARY-HDRERR-34978"
	header := `{"Set-Cookie":["session=` + canary + `"]` + ` oops`

	rec := &logRecorder{}
	rec.install(t)

	ctx := &Context{
		Request:  httptest.NewRequest(http.MethodGet, "/whitelabel/GetWhiteLabelPublicConfig", nil),
		Response: httptest.NewRecorder(),
		Output:   httpRespCacheItem{Body: `{"ok":true}`, Header: header, Key: "cache-key-canary"},
	}
	ctx.responseCacheHit = true

	written, err := ctx.writeCachedJSONResponse()
	if err != nil {
		t.Fatalf("writeCachedJSONResponse failed: %v", err)
	}
	if !written {
		t.Fatal("a cache hit with a broken header entry must still be written out")
	}

	joined := rec.joined()
	if strings.Contains(joined, canary) {
		t.Fatalf("响应头的原文不得出现在日志里：%s", joined)
	}
	// 原因来自标准库的再解析（jsonParseReasonForLog），不是 sonic 的原生错误：前者带偏移，
	// 后者可能带出错位置附近的源码。长度是原文的长度。
	for _, want := range []string{
		"failed to unmarshal response cache header: reason=invalid character 'o' after object key:value pair (at offset ",
		fmt.Sprintf("), headerBytes=%d", len(header)),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("日志应保留 %q 以便定位这条坏条目：%s", want, joined)
		}
	}
}
