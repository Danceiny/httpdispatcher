package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

type HandlerFunc func(*Context) error
type Middleware func(HandlerFunc) HandlerFunc

type RouteInfo struct {
	Service string
	Method  string
}

type Context struct {
	RouteInfo    RouteInfo
	Request      *http.Request
	Response     http.ResponseWriter
	Metadata     *apimeta.MethodMeta
	Recorder     Recorder // 本次请求的审计记录（Hooks.NewRecorder 提供；宿主不记录时为 nil）
	Input        interface{}
	InputHeaders Header // 请求头，读入宿主的头结构（Hooks.Header，默认 StandardHeader）
	Output       interface{}
	errorData    interface{}
	responseErr  error

	// Session is what authentication established for the request, nil before it
	// and when it failed: the Authenticator's own value (hotel: *JWTClaims, read with
	// the facade's accessors; the generic layer: *SessionClaims[P, ID]). The engine
	// only asks whether there is one.
	Session any
	// AuthenticatedToken 认证中间件本次成功认证实际选中的原始凭证
	// （mock cookie / 认证 cookie / Authorization Bearer 之一），由
	// authenticateUser 成功时写入、失败时清空。仅供 logout 等会话
	// 生命周期操作吊销对应短 token；不得写入日志或响应。
	AuthenticatedToken string
	// Ext is the host's own state for the request, which the engine never reads or
	// writes (the hotel keeps the tenant group, brand and customer the session acts
	// for, and what the Host resolved to, there; see hotel_request.go). It is written
	// by the stages that note something about the request, before the handler runs,
	// and only read after.
	Ext any
	// internal marks a call on the /internal/* route group (DispatchInternal);
	// read it with Internal.
	internal bool

	RequestedPrivateFieldScopes map[string]bool
	AllowedPrivateFieldScopes   map[string]bool

	Start time.Time
	End   time.Time

	cacheWriter      RedisClient
	cacheKey         string
	cacheTTL         int
	responseCacheHit bool
	// readScope 见 ServiceDispatcher.readScope
	readScope string
	// Dispatch detaches handler work from cancellation; retain the transport's
	// context to recognize a caller that has left before rendering or recording.
	transportContext context.Context
}

// authenticated reports that authentication established a session for the request.
func (c *Context) authenticated() bool { return c != nil && c.Session != nil }

// Internal reports that the request came in on the /internal/* route group
// (DispatchInternal): a node-to-node call the source guard admitted, which runs
// with no session, RBAC or cache. False for a nil Context.
func (c *Context) Internal() bool { return c != nil && c.internal }

// sessionEstablished lets the host note what the request's session means for it
// (Hooks.SessionEstablished).
func (c *Context) sessionEstablished() {
	if hk.SessionEstablished != nil {
		hk.SessionEstablished(c)
	}
}

func (c *Context) Context() context.Context {
	if c == nil || c.Request == nil {
		return context.Background()
	}
	return c.Request.Context()
}

func (c *Context) clientContext() context.Context {
	if c.transportContext != nil {
		return c.transportContext
	}
	return c.Context()
}

// timingMiddleware 为中间件添加计时功能
func (s *ServiceDispatcher) timingMiddleware(middlewareName string, mw Middleware) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			// 记录中间件开始时间
			start := time.Now()

			// 创建包装后的 next 处理器，用于计时下游链
			var downstreamStart time.Time
			var downstreamDuration time.Duration
			wrappedNext := func(ctx *Context) error {
				downstreamStart = time.Now()
				err := next(ctx)
				downstreamDuration = time.Since(downstreamStart)
				return err
			}

			// 执行中间件逻辑
			err := mw(wrappedNext)(c)

			// 记录中间件结束时间
			end := time.Now()
			totalDuration := end.Sub(start)

			// 计算中间件本身的耗时（总耗时 - 下游耗时）
			actualMiddlewareDuration := totalDuration - downstreamDuration

			// 只记录超过阈值的中间件耗时
			if actualMiddlewareDuration > 10*time.Millisecond {
				lg.Warnc(c.Request.Context(), "apiPath(%s) timingMiddleware(%s) %s %s self_cost=%dms downstream_cost=%dms total_cost=%dms",
					c.Request.URL.Path, middlewareName, c.RouteInfo.Service, c.RouteInfo.Method,
					actualMiddlewareDuration.Milliseconds(),
					downstreamDuration.Milliseconds(),
					totalDuration.Milliseconds())
			}

			return err
		}
	}
}

// 确保 recovery 是第一个中间件
func (s *ServiceDispatcher) buildMiddlewareChain(ctx *Context, mw ...Middleware) HandlerFunc {
	chain := func(c *Context) error { return nil }
	for i := len(mw) - 1; i >= 0; i-- {
		chain = mw[i](chain)
	}
	// 在最外层包裹 recovery
	return s.recoveryMiddleware(chain)
}

// Dispatch 处理请求并调度到相应的服务方法
func (s *ServiceDispatcher) routeHandler(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		k := ctx.Request.URL.Path

		// 禁用路径参数解析 - 检查路径中是否包含 { 和 }
		if strings.Contains(k, "{") || strings.Contains(k, "}") {
			return raiseUnclassified(fmt.Sprintf("path parameter parsing is disabled. Please use query parameters instead. path(%s)", k), 400)
		}

		// 从缓存获取方法元数据
		methodMeta := s.apis[k]
		if methodMeta == nil {
			// Case-insensitive fallback: some browsers/proxies lower-case the
			// request path (e.g. /api/user/customer/activateCustomer →
			// /api/user/customer/activatecustomer), which would 404 against the
			// exact-match apis map. Fall back to a lower-cased lookup before
			// rejecting. See hotel-fe #3335/#3338/#3343.
			methodMeta = s.lowerApis[strings.ToLower(k)]
			if methodMeta == nil {
				// #32313 #12：未注册路由返回非 0 业务码（原 code:0 会被客户端
				// 当成功信封解析）；HTTP 404 语义不变。
				return raise(KindNotFound, fmt.Sprintf("path(%s) not found", k))
			}
		}
		ctx.RouteInfo = RouteInfo{
			Service: methodMeta.ServiceName,
			Method:  methodMeta.MethodName,
		}
		ctx.Metadata = methodMeta
		return next(ctx)
	}
}

func (s *ServiceDispatcher) coreHandler(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		methodMeta := ctx.Metadata

		// 构建调用参数
		headers, args, err := s.parseArgs(ctx, methodMeta.MethodValue)
		if err != nil {
			return err
		}
		ctx.Input = args
		ctx.InputHeaders = headers
		if err := ctx.resolvePrivateFieldVisibility(); err != nil {
			return err
		}

		ctx.cacheKey, ctx.Output = s.checkCache(ctx, headers, args)
		if ctx.Output != nil {
			ctx.responseCacheHit = true
			return next(ctx)
		}

		// 设置缓存配置
		ctx.cacheWriter = s.cache
		ctx.cacheTTL = s.getCacheTTL(ctx)
		ctx.readScope = s.readScope(ctx)
		// 反射调用方法
		results := methodMeta.MethodValue.Call(args)

		// 处理返回值
		output, err := s.parseResp(results)
		// 处理错误
		if err != nil {
			ctx.errorData = httpErrorResponseData(output)
			return err
		}
		// 存储输出到上下文
		ctx.Output = output

		// 如果是写操作且执行成功，异步失效用户缓存
		s.invalidateUserApiCaches(ctx) // 内部判断操作类型；无响应体的成功写也必须失效

		return next(ctx)
	}
}

// httpErrorResponseDataProvider is an explicit opt-in for endpoint responses
// that are safe and useful to return alongside the existing HTTP error
// envelope. Ordinary (output, error) methods keep the legacy error-only body.
type httpErrorResponseDataProvider interface {
	HTTPErrorResponseData() interface{}
}

func httpErrorResponseData(output interface{}) interface{} {
	provider, ok := output.(httpErrorResponseDataProvider)
	if !ok {
		return nil
	}
	return provider.HTTPErrorResponseData()
}
