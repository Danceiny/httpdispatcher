package httpdispatcher

import (
	"fmt"
	"net/http"
	"time"

	"github.com/bytedance/sonic"
)

// The two response header literals go-zero's rest/httpx exports as ContentType
// and JsonContentType; spelled out here so the engine does not import go-zero
// for two strings.
const (
	headerContentType = "Content-Type"
	jsonContentType   = "application/json; charset=utf-8"
)

// responseHeader is the headers the dispatcher itself puts on a response, read
// off the struct by extractHttpHeaders: a zero field is left out.
type responseHeader struct {
	RequestID              string `api.header:"Request-Id"`
	TraceID                string `api.header:"Trace-Id"`
	SessionID              string `api.header:"Session-Id"`
	ServerCostMilliseconds int64  `api.header:"Server-Cost-Milliseconds"` // server processed time
	InstanceName           string `api.header:"Instance-Name"`            // 服务器主机名
}

func (c *Context) renderHeaders(headers ...http.Header) {
	rw := c.Response
	for _, header := range headers {
		for k, v := range header {
			// 对于某些关键头，使用Set而不是Add，避免重复
			if k == "Content-Type" || k == "content-type" {
				if len(v) > 0 && v[0] != "" {
					rw.Header().Set(k, v[0])
				}
			} else {
				for _, vv := range v {
					if vv == "" {
						continue
					}
					rw.Header().Add(k, vv)
				}
			}
		}
	}
	if c.Recorder != nil {
		c.Recorder.SetOutputHeader(rw.Header())
	}
}

func resolveResponseTraceID(c *Context) string {
	if c == nil {
		return ""
	}
	if c.Recorder != nil {
		if traceID := c.Recorder.TraceID(); traceID != "" {
			return traceID
		}
	}
	if id := c.InputHeaders.TraceID(); id != "" {
		return id
	}
	if c.Request != nil {
		if id := headerFromContext(c.Request.Context()).TraceID(); id != "" {
			return id
		}
		if incoming := c.Request.Header.Get("Trace-Id"); incoming != "" {
			return incoming
		}
		if traceID := hostFns.TraceIDFrom(c.Request.Context()); traceID != "" {
			return traceID
		}
	}
	// 兜底生成，避免 Trace-Id 为空导致前端无法按 trace 检索
	return hostFns.NewTraceID()
}

// ErrJson answers the client with err, which the host's ErrorKit must understand
// (renderError passes only errors it has described).
func (c *Context) ErrJson(err error) error {
	if c.errorData != nil {
		c.Output = c.errorData
		c.responseErr = err
		return c.OkJson()
	}
	c.Output = err
	return c.OkJson()
}

func marshalHTTPJSON(v interface{}) ([]byte, error) {
	return sonic.ConfigStd.Marshal(v)
}

// filterResponseBody passes a JSON response body through the host's
// ResponseBody hook, when one is installed.
func filterResponseBody(body []byte) []byte {
	if hk.ResponseBody == nil || len(body) == 0 {
		return body
	}
	return hk.ResponseBody(body)
}

func (c *Context) OkJson() error {
	// Check for StreamingOutput first
	if streamer, ok := c.Output.(StreamingOutput); ok {
		return c.writeStreamingOutput(streamer)
	}

	if ok, err := c.writeCachedJSONResponse(); ok || err != nil {
		return err
	}

	var (
		bs                []byte
		err               error
		disableWriteCache bool
	)
	defer func() { c.writeHTTPResponseCache(bs, disableWriteCache) }()
	c.renderJSONResponseHeaders()

	// 序列化响应体
	// 敏感字段过滤
	c.outputFieldControl()

	var httpStatusCode int64

	bs, httpStatusCode, disableWriteCache, err = c.marshalJSONOutput()
	if err != nil {
		if !isClientClosedWrite(c.clientContext(), err) {
			lg.Errorc(c.Request.Context(), "failed to marshal response: %v", err)
		}
		return err
	}
	// The deferred cache write reads bs, so it stores the filtered body too.
	bs = filterResponseBody(bs)
	if c.Recorder != nil {
		// Explicitly set HTTP status code to ensure valid metrics (200, 4xx, 5xx)
		// Do NOT use BaseResp.Code here as it represents business code (e.g. 0), not HTTP status.
		c.Recorder.SetOutput(httpStatusCode, string(bs), int64(len(bs)))
	}
	c.Response.Header().Set(headerContentType, jsonContentType)
	c.Response.WriteHeader(int(httpStatusCode))
	_, err = c.Response.Write(bs)
	return err
}

func (c *Context) writeStreamingOutput(streamer StreamingOutput) error {
	if c.End.IsZero() {
		c.End = time.Now()
	}
	endTime := c.End
	if endTime.IsZero() {
		endTime = time.Now()
	}
	commonHeaders := responseHeader{
		ServerCostMilliseconds: endTime.Sub(c.Start).Milliseconds(),
		TraceID:                resolveResponseTraceID(c),
		SessionID:              c.InputHeaders.SessionID(),
		InstanceName:           hostFns.Hostname(),
	}
	headers := extractHttpHeaders(c.Output)
	c.renderHeaders(headers, extractHttpHeaders(commonHeaders))
	// Output-specific headers are extensibility data; they cannot replace the
	// ingress-bound session identity.
	c.Response.Header().Set("Session-Id", c.InputHeaders.SessionID())

	err := streamer.Stream(c.Response)
	if c.Recorder != nil {
		c.Recorder.SetOutput(http.StatusOK, jsonString(streamer.GetLogData()), -1)
	}
	return err
}

func (c *Context) renderJSONResponseHeaders() {
	headers := extractHttpHeaders(c.Output)
	if c.End.IsZero() {
		c.End = time.Now()
	}
	endTime := c.End
	if endTime.IsZero() {
		endTime = time.Now()
	}
	commonHeaders := responseHeader{
		ServerCostMilliseconds: endTime.Sub(c.Start).Milliseconds(),
		TraceID:                resolveResponseTraceID(c),
		InstanceName:           hostFns.Hostname(),
	}
	c.renderHeaders(headers, extractHttpHeaders(commonHeaders))
	c.renderJSONCacheStatusHeaders()
}

func (c *Context) renderJSONCacheStatusHeaders() {
	if c.cacheKey != "" {
		c.Response.Header().Set("X-Cache-Key", c.cacheKey)
		if c.responseCacheHit {
			c.Response.Header().Set("X-Cache-Status", "HIT")
		} else {
			c.Response.Header().Set("X-Cache-Status", "MISS")
		}
		lg.Infoc(c.Request.Context(), "cache MISS: X-Cache-Key=%s, cacheTTL=%d", c.cacheKey, c.cacheTTL)
		return
	}
	c.Response.Header().Set("X-Cache-Status", "DISABLED")
	lg.Infoc(c.Request.Context(), "cache DISABLED: no cache key generated")
}

// bizResponseMsg 按请求 Language 选择业务错误消息 (#31524):
// 选择与脱敏规则属于宿主的错误模型（Failure.Message）；hotel 的实现里显式注册的
// 本地化文案优先，其余保持英文默认与脱敏规则，未传/不支持的 Language 拿到稳定英文默认值。
func (c *Context) bizResponseMsg(f Failure) string {
	return f.Message(c.InputHeaders.Language())
}

func (c *Context) marshalJSONOutput() ([]byte, int64, bool, error) {
	var httpStatusCode int64 = http.StatusOK
	if c.responseErr != nil {
		f, ok := describe(c.responseErr)
		if !ok {
			// ErrJson is handed only errors the kit has described; if one slips
			// through, answer as an internal error rather than panic.
			f = Failure{Code: http.StatusInternalServerError, HTTPStatus: http.StatusInternalServerError,
				Message: func(string) string { return c.responseErr.Error() }}
		}
		bs, err := marshalHTTPJSON(ResponseEnvelope{
			ResponseStatus: ResponseStatus{
				Code: f.Code,
				Msg:  c.bizResponseMsg(f),
			},
			Data: c.Output,
		})
		if f.HTTPStatus != 0 {
			httpStatusCode = int64(f.HTTPStatus)
		}
		return bs, httpStatusCode, true, err
	}
	switch v := c.Output.(type) {
	case error:
		if f, ok := describe(v); ok {
			bs, err := marshalHTTPJSON(ResponseStatus{
				Code: f.Code,
				Msg:  c.bizResponseMsg(f),
			})
			if f.HTTPStatus != 0 {
				httpStatusCode = int64(f.HTTPStatus)
			}
			return bs, httpStatusCode, true, err
		}
		return nil, httpStatusCode, true, nil
	default:
		bs, err := c.marshalSuccessJSONOutput()
		return bs, httpStatusCode, false, err
	}
}

func (c *Context) marshalSuccessJSONOutput() (bs []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("JSON serialization failed: %v. "+
				"Hint: response type %T may contain unexported fields without json:\"-\" tag. "+
				"Solution: add json:\"-\" tag to unexported fields (e.g., `mu sync.RWMutex json:\"-\"`)", r, c.Output)
			lg.Errorc(c.Request.Context(), "response serialization panic: type=%T, error=%v", c.Output, r)
		}
	}()
	return marshalHTTPJSON(ResponseEnvelope{Data: c.Output})
}

func (c *Context) InternalUnknownError(err error) error {
	resp := ResponseEnvelope{
		ResponseStatus: ResponseStatus{
			Code: http.StatusInternalServerError,
			Msg:  err.Error(),
		},
	}
	bs, err := marshalHTTPJSON(resp)
	if err != nil {
		return err
	}

	endTime := c.End
	if endTime.IsZero() {
		endTime = time.Now()
	}
	commonHeaders := responseHeader{
		ServerCostMilliseconds: endTime.Sub(c.Start).Milliseconds(),
		TraceID:                resolveResponseTraceID(c),
		RequestID:              c.InputHeaders.RequestID(),
		SessionID:              c.InputHeaders.SessionID(),
		InstanceName:           hostFns.Hostname(),
	}

	if c.Recorder != nil {
		c.Recorder.SetOutput(http.StatusInternalServerError, string(bs), int64(len(bs)))
	}

	c.renderHeaders(extractHttpHeaders(commonHeaders))

	c.Response.Header().Set(headerContentType, jsonContentType)
	c.Response.WriteHeader(http.StatusInternalServerError)
	_, err = c.Response.Write(bs)
	return err
}
