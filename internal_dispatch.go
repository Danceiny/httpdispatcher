package httpdispatcher

import (
	"net/http"
	"reflect"
	"time"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// InternalRegistration parameterizes RegisterInternalService. It is a separate
// struct (rather than positional args) because the allow-list + prefix are both
// optional and callers (common/mssvc.Expose) read clearer with named fields.
type InternalRegistration struct {
	// Service implements the Service interface (Name() string). Its exported
	// methods become /internal/<Name()>/<method> routes. Unlike RegisterService,
	// the internal path accepts ARBITRARY method signatures (not just
	// (ctx, *Req) (*Resp, error)) — see analyzeInternalService +
	// parseArgsInternal + parseRespInternal. This is what lets a domain service
	// (e.g. geographyService with its (string,bool) and () slice methods) be
	// registered directly, with zero hand-written adapter.
	Service Service

	// Methods is the explicit allow-list. Only method names in this slice are
	// exposed on /internal/*. nil/empty exposes nothing — internal exposure is
	// strictly opt-in because there is no auth/RBAC gate on this group.
	Methods []string

	// PathPrefix overrides "/internal". Almost always empty.
	PathPrefix string
}

// defaultInternalPrefix is the route group prefix for internal service routes.
// nginx must deny public access to this prefix (see release plan §10); only
// sibling goweb nodes running mssvc.Client should reach it.
const defaultInternalPrefix = "/internal"

// RegisterInternalService exposes the allow-listed methods of svc under the
// /internal/* route group. Unlike the public RegisterService, it uses
// analyzeInternalService which does NOT enforce the (ctx, *Req) (*Resp, error)
// signature contract — arbitrary Go method shapes are accepted and handled at
// dispatch time by parseArgsInternal + parseRespInternal. This is the design
// decision that eliminates per-context adapter structs: a domain service with
// "messy" signatures (slices, (string,bool), no-ctx methods) registers as-is.
func (s *ServiceDispatcher) RegisterInternalService(reg InternalRegistration) {
	if reg.Service == nil {
		panic("httpdispatcher.RegisterInternalService: nil Service")
	}
	prefix := reg.PathPrefix
	if prefix == "" {
		prefix = defaultInternalPrefix
	}
	allowed := make(map[string]struct{}, len(reg.Methods))
	for _, m := range reg.Methods {
		allowed[m] = struct{}{}
	}

	all := analyzeInternalService(reg.Service.Name(), reg.Service)
	if s.internalApis == nil {
		s.internalApis = make(map[string]*apimeta.MethodMeta, len(allowed))
	}
	for methodName, meta := range all {
		if _, ok := allowed[meta.MethodName]; !ok {
			continue
		}
		path := apimeta.SmartResolveApiPath(reg.Service.Name(), methodName, "", prefix)
		meta.Path = path
		s.internalApis[path] = meta
	}
}

// analyzeInternalService is the signature-agnostic counterpart of analyzeService.
// It reflects over every exported method on service (except Name) and builds a
// MethodMeta WITHOUT the getOutputType gate that analyzeService applies — so
// methods returning (string, bool) or () slice or other non-(value, error)
// shapes are registered instead of silently dropped. Dispatch-time handling of
// arbitrary shapes lives in parseArgsInternal + parseRespInternal.
func analyzeInternalService(srvName string, service interface{}) map[string]*apimeta.MethodMeta {
	t := reflect.TypeOf(service)
	serviceValue := reflect.ValueOf(service)
	out := make(map[string]*apimeta.MethodMeta)

	for i := 0; i < serviceValue.NumMethod(); i++ {
		method := t.Method(i)
		if method.Name == "Name" {
			continue
		}
		// Skip methods that are clearly not call-worthy service methods (e.g.
		// reflect-inherited builtins). Exported-only is already guaranteed by
		// reflect.Method iteration.
		meta := &apimeta.MethodMeta{
			ServiceName: srvName,
			MethodName:  method.Name,
			Method:      method,
			MethodValue: serviceValue.Method(i),
		}
		out[method.Name] = meta
	}
	return out
}

// DispatchInternal is the http.HandlerFunc for the /internal/* route group.
// Mount it once on the go-zero rest.Server, e.g.:
//
//	server.AddRoutes([]rest.Route{{
//	    Method:  http.MethodPost,
//	    Path:    "/internal/:service/:method",
//	    Handler: srvDispatcher.DispatchInternal(),
//	}})
//
// It runs a trimmed middleware chain (recovery → route lookup → coreHandler →
// response). Compared to Dispatch it omits: IP rate limit, domain resolver,
// sentinel (API gateway + web), JWT authenticate, mock guard, RBAC authorize,
// and cache. None of those are meaningful for trusted node-to-node calls.
func (s *ServiceDispatcher) DispatchInternal() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := &Context{
			Request:  r,
			Response: w,
			Start:    time.Now(),
			internal: true,
		}
		ctx.ensureRequestContext()
		var err error
		defer func() {
			ctx.End = time.Now()
		}()

		chain := s.buildInternalChain(ctx)
		err = chain(ctx)
		if err != nil {
			writeInternalError(w, err)
		}
	}
}

// buildInternalChain assembles the lean middleware chain for /internal/*.
// 链首始终挂载来源校验（hotel-be#21504 问题 4 / HARDEN-007 Phase D1 #31042）：
// internalGuard 为 nil 时 middleware fail-closed，不再跳过。
func (s *ServiceDispatcher) buildInternalChain(ctx *Context) HandlerFunc {
	h := s.responseMiddleware(nilHandler)
	h = s.internalCoreHandler(h)
	h = s.internalRouteHandler(h)
	h = s.internalSourceGuardMiddleware(h)
	return s.recoveryMiddleware(h)
}

// nilHandler is the terminal no-op so responseMiddleware's "next" is a sink.
func nilHandler(_ *Context) error { return nil }

// internalRouteHandler is the /internal/* counterpart of routeHandler: it
// looks up the method meta in internalApis and stamps it onto the context.
func (s *ServiceDispatcher) internalRouteHandler(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		k := ctx.Request.URL.Path
		meta := s.internalApis[k]
		if meta == nil {
			// #32313 #12：未注册内部路由返回非 0 业务码；HTTP 404 语义不变。
			return raise(KindNotFound, "internal path("+k+") not found")
		}
		ctx.RouteInfo = RouteInfo{Service: meta.ServiceName, Method: meta.MethodName}
		ctx.Metadata = meta
		return next(ctx)
	}
}

// internalCoreHandler is the /internal/* counterpart of coreHandler. It calls
// parseArgsInternal + parseRespInternal (signature-agnostic) instead of the
// public parseArgs + parseResp, so arbitrary method shapes work without an
// adapter. Cache is skipped — internal callers always want the live result.
func (s *ServiceDispatcher) internalCoreHandler(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		meta := ctx.Metadata
		args, err := parseArgsInternal(ctx, meta.Method)
		if err != nil {
			return err
		}
		ctx.Input = args

		results := meta.MethodValue.Call(args)
		output, err := parseRespInternal(results)
		if err != nil {
			return err
		}
		ctx.Output = output
		return next(ctx)
	}
}
