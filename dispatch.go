package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cast"
)

// Dispatch Core implementation (确保 sentinelAPIGatewayMiddleware 在正确位置)
func (s *ServiceDispatcher) Dispatch(w http.ResponseWriter, r *http.Request) {
	transportCtx := r.Context()                            // client-cancellable; needed post-hoc to tell client aborts from server timeouts
	r = r.WithContext(context.WithoutCancel(transportCtx)) // remove client cancel/timeout control
	ctx := &Context{
		Request:          r,
		Response:         w,
		Start:            time.Now(),
		transportContext: transportCtx,
	}
	ctx.ensureRequestContext()
	var err error
	var clientClosed bool
	defer func() {
		ctx.End = time.Now()
		entry := map[string]interface{}{
			"path":     ctx.Request.URL.Path,
			"service":  ctx.RouteInfo.Service,
			"method":   ctx.RouteInfo.Method,
			"err":      fmt.Sprint(err),
			"input":    dispatcherLogValue(ctx.Metadata, ctx.Input),
			"output":   dispatcherLogValue(ctx.Metadata, ctx.Output),
			"costTime": ctx.End.Sub(ctx.Start).Milliseconds(),
		}
		if clientClosed {
			entry["clientClosed"] = true
		}
		lg.Infoc(r.Context(), "%s", jsonString(entry))
		caller := callerLabels(ctx)
		mt.APICallTiming(r.Context(), ctx.End.Sub(ctx.Start).Milliseconds(),
			ctx.RouteInfo.Service, ctx.RouteInfo.Method, caller.Tenant, caller.Customer,
			caller.APIKey, cast.ToString(ctx.responseCacheHit))
		mt.APICallCount(r.Context(), ctx.RouteInfo.Service,
			ctx.RouteInfo.Method, caller.Tenant, caller.Customer,
			caller.APIKey, cast.ToString(ctx.responseCacheHit))
	}()
	// 构建中间件链（带计时）
	// IP 限流在最前面，确保在任何处理之前先进行 IP 级别限流
	// 域名解析（白标自定义域名）等宿主阶段在 StageBeforeRouting 插入，紧跟 IP 限流。
	middlewares := []Middleware{
		s.timingMiddleware("ipRateLimit", s.ipRateLimitMiddleware(s.ipRateLimiter)), // IP 限流（入口前沿）
	}
	middlewares = append(middlewares, s.stageMiddlewares(StageBeforeRouting)...)
	middlewares = append(middlewares,
		s.timingMiddleware("sentinelAPIGateway", s.sentinelAPIGatewayMiddleware),
		s.timingMiddleware("routeHandler", s.routeHandler),
		s.timingMiddleware("authenticate", s.authenticateMiddleware),
		s.timingMiddleware("impersonationGuard", s.sessionGuardMiddleware), // 🆕 模拟操作保护（宿主的会话守卫）
		s.timingMiddleware("authorize", s.authorizeMiddleware),
		s.timingMiddleware("sentinelWeb", s.sentinelWebMiddleware),
		s.timingMiddleware("coreHandler", s.coreHandler),
		s.timingMiddleware("response", s.responseMiddleware),
	)
	chain := s.buildMiddlewareChain(ctx, middlewares...)
	err = chain(ctx)
	handledErr := normalizeUnhandledError(transportCtx, err)
	// Rendering can return nil even when the caller leaves during serialization,
	// a buffered write or streaming. Recheck after it finishes, without hiding
	// deadlines or unrelated errors that normalization kept.
	clientClosed = handledErr == nil && (err != nil || transportCtx.Err() == context.Canceled)
	if clientClosed {
		lg.Warnc(r.Context(), "client closed request: path=%s cost=%dms err=%v",
			r.URL.Path, time.Since(ctx.Start).Milliseconds(), err)
	}
	// 在上报日志前，确保 End 已设置，避免负耗时
	if ctx.End.IsZero() {
		ctx.End = time.Now()
	}
	// 确保 Start 已设置，避免零值导致的计算错误
	if ctx.Start.IsZero() {
		lg.Warnc(r.Context(), "ctx.Start is zero, resetting to current time")
		ctx.Start = time.Now()
	}
	if (handledErr != nil || clientClosed) && ctx.Recorder == nil {
		header := ctx.InputHeaders
		if header.IsZero() {
			header = ctx.ensureRequestContext()
		}
		ctx.ensureRecorder(ctx.Request.Context(), header)
	}
	// 审计记录上报（Cache-HIT 请求也必须上报，否则 Trace-Id 已返回给客户端但记录里没有）。
	// 客户端先走了也照样上报：handler 不随连接取消，订单可能已经订成，这条记录是唯一的凭据。
	if rec := ctx.Recorder; rec != nil {
		// 计算耗时，确保非负
		costTime := ctx.End.Sub(ctx.Start)
		if costTime < 0 {
			lg.Warnc(r.Context(), "negative cost time detected: %v (Start: %v, End: %v), setting to 0", costTime, ctx.Start, ctx.End)
			costTime = 0
		}
		rec.Finish(ctx.Request.Context(), RequestOutcome{
			Err: handledErr, Path: ctx.Request.URL.Path, Cost: costTime, ClientClosed: clientClosed,
		})
	}
	if handledErr != nil {
		// 统一错误处理 (确保 renderError 能处理 ErrSentinelBlocked)
		// 出的错已经在里面记下；调用方走了、回应写不出去，不再另算一次错误。
		if re := s.renderError(ctx, handledErr); re != nil && !isClientClosedWrite(transportCtx, re) {
			lg.Errorc(ctx.Request.Context(), "renderError failed:%v", re)
		}
	}
}
