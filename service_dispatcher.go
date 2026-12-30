package httpdispatcher

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// maxMuxPathSlashes 是 mountRouteGroups 挂载的通配路由
// （/api/:service/:method 与 /api/:domain/:service/:method）能匹配到的
// 最大斜杠数：4 段路径 = 4 个斜杠（/api/a/b/c）。@path 产生更长路径时
// 一律回退方法名路由（见 analyzeService）。
const maxMuxPathSlashes = 4

// ServiceDispatcher 服务调度器结构体
type ServiceDispatcher struct {
	prefix       string
	apis         map[string]*apimeta.MethodMeta
	lowerApis    map[string]*apimeta.MethodMeta // lowercase path → method meta (case-insensitive fallback, see hotel-fe #3335/#3338/#3343)
	internalApis map[string]*apimeta.MethodMeta // /internal/* routes (see internal_dispatch.go)
	cache        RedisClient
	cacheConfig  apimeta.GlobalCacheConfig
	authorizer   Authorizer

	// authn 认证请求的凭证、建立会话（见 session_authenticator.go）。未装时所有请求
	// 按匿名放行；生产认证永远走 Authenticator（hotel：WithJwt 等装入的会话认证器）。
	authn          Authenticator
	async          Async
	ipRateLimiter  *IPRateLimiter        // IP 限流器
	stages         []*Stage              // 宿主在请求管线上追加的阶段（域名解析等，见 hooks.go）
	metadataErrs   []error               // 注解找不到、因而没有注册的方法（见 MetadataProvider、Validate）
	loadTestBypass *LoadTestBypassSource // X-Load-Test 旁路的可信来源校验器（见 hotel-be#21504 问题 1）
	internalGuard  *internalSourceGuard  // /internal/* 来源校验（见 hotel-be#21504 问题 4）
}

func (s *ServiceDispatcher) WithCache(cache RedisClient) *ServiceDispatcher {
	s.cache = clientOrNil(cache)
	return s
}

func (s *ServiceDispatcher) WithCacheConfig(config apimeta.GlobalCacheConfig) *ServiceDispatcher {
	s.cacheConfig = config
	return s
}

func (s *ServiceDispatcher) WithAuthorizer(authorizer Authorizer) *ServiceDispatcher {
	s.authorizer = authorizer
	return s
}

// WithIPRateLimiter 设置 IP 限流器
func (s *ServiceDispatcher) WithIPRateLimiter(limiter *IPRateLimiter) *ServiceDispatcher {
	s.ipRateLimiter = limiter
	return s
}

// WithLoadTestBypassSource 设置 X-Load-Test 旁路的可信来源校验器。
// 传入 nil（或未调用）时 X-Load-Test 旁路完全失效（fail-closed）。
func (s *ServiceDispatcher) WithLoadTestBypassSource(src *LoadTestBypassSource) *ServiceDispatcher {
	s.loadTestBypass = src
	return s
}

// WithInternalSourceGuard 设置 /internal/* 路由组的应用层来源校验（hotel-be#21504 问题 4）。
// 传入 nil（或未调用）时 /internal/* fail-closed（HARDEN-007 Phase D1 / #31042）。
func (s *ServiceDispatcher) WithInternalSourceGuard(guard *internalSourceGuard) *ServiceDispatcher {
	s.internalGuard = guard
	return s
}

// Option configures a dispatcher while it is being built. The builder methods above are
// the options the dispatcher can express with its own types; a host adds the ones that
// speak in the host's types (its session and its host resolution) as functions that
// return an Option, which With applies in the middle of the same chain.
type Option func(*ServiceDispatcher)

// With applies the options in order.
func (s *ServiceDispatcher) With(opts ...Option) *ServiceDispatcher {
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// GetApiPaths 获取所有API路径信息
func (s *ServiceDispatcher) GetApiPaths() map[string]*apimeta.MethodMeta {
	return s.apis
}

func NewServiceDispatcherBuilder() *ServiceDispatcher {
	return &ServiceDispatcher{
		async: hostFns.NewAsync("httpdispatcher-async", 1, 512),
	}
}

func (s *ServiceDispatcher) Build() (*ServiceDispatcher, error) {
	if s.prefix == "" {
		s.prefix = "/api"
	}
	s.apis = make(map[string]*apimeta.MethodMeta)
	s.lowerApis = make(map[string]*apimeta.MethodMeta)
	// HARDEN-007 Phase B (#30942): allowAllAuthorizer is an explicit fail-open
	// stub and must never ship as the production authorizer. Nil authorizer is
	// still allowed for unit tests; authorizeMiddleware fails closed at request
	// time when permissions are declared.
	if isAllowAllAuthorizer(s.authorizer) {
		return nil, fmt.Errorf("httpdispatcher: allowAllAuthorizer is forbidden; install DomainRBACAuthorizer (HARDEN-007 #30942)")
	}
	if err := validateHeaderSpec(); err != nil {
		return nil, err
	}
	return s, nil
}

// SecurityInstallReceipt reports whether the security-critical dispatcher
// hooks are installed. Source-layer evidence for HARDEN-007 Phase B (#30942);
// does not prove nginx/UAT /internal/* reject.
type SecurityInstallReceipt struct {
	AuthorizerInstalled    bool   `json:"authorizerInstalled"`
	AuthorizerType         string `json:"authorizerType"`
	AllowAllAuthorizer     bool   `json:"allowAllAuthorizer"`
	UserLoaderInstalled    bool   `json:"userLoaderInstalled"`
	InternalGuardInstalled bool   `json:"internalGuardInstalled"`
	JWTInstalled           bool   `json:"jwtInstalled"`
}

// SecurityInstallReceipt returns the current install state of authz hooks.
func (s *ServiceDispatcher) SecurityInstallReceipt() SecurityInstallReceipt {
	if s == nil {
		return SecurityInstallReceipt{}
	}
	r := SecurityInstallReceipt{
		AuthorizerInstalled:    s.authorizer != nil,
		InternalGuardInstalled: s.internalGuard != nil,
	}
	if installed, ok := s.authn.(authenticatorInstalled); ok {
		r.UserLoaderInstalled = installed.HasUserLoader()
		r.JWTInstalled = installed.HasPlugin()
	}
	if s.authorizer != nil {
		r.AuthorizerType = fmt.Sprintf("%T", s.authorizer)
		r.AllowAllAuthorizer = isAllowAllAuthorizer(s.authorizer)
	}
	return r
}

type Service interface {
	Name() string
}

type ParentService interface {
	GetChildren() []Service
}

// RegisterService 注册服务到调度器
func (s *ServiceDispatcher) RegisterService(service Service) {
	serviceName := service.Name()
	vs := s.analyzeService(serviceName, service)
	for k, v := range vs {
		v.Path = k // update with full path
		s.apis[k] = v
		// Build a lowercase-keyed fallback map so that requests whose path has
		// been lower-cased by a browser/proxy still resolve. Full registered
		// paths differ by service prefix, so lowercase collisions indicate a
		// real route conflict and are logged. See hotel-fe #3335/#3338/#3343.
		lk := strings.ToLower(k)
		if existing, dup := s.lowerApis[lk]; dup && existing.Path != k {
			lg.Warnc(context.Background(), "httpdispatcher: case-insensitive route collision: %q and %q both map to %q", existing.Path, k, lk)
		} else {
			s.lowerApis[lk] = v
		}
	}
	if v, ok := service.(ParentService); ok {
		for _, c := range v.GetChildren() {
			s.RegisterService(c)
		}
	}
}

// 深度分析服务结构
func (s *ServiceDispatcher) analyzeService(srvName string, service interface{}) map[string]*apimeta.MethodMeta {
	t := reflect.TypeOf(service)
	serviceValue := reflect.ValueOf(service)
	cache := make(map[string]*apimeta.MethodMeta)

	for i := 0; i < serviceValue.NumMethod(); i++ {
		method := t.Method(i)
		if method.Name == "Name" {
			continue
		}

		comments, err := metadataProvider().Comments(t, method)
		if err != nil {
			// Serving the method with the defaults would drop the permission it was
			// written with, so it is not served; Validate reports it.
			s.metadataErrs = append(s.metadataErrs, fmt.Errorf("%s.%s is not registered: its annotations cannot be found: %w", srvName, method.Name, err))
			lg.Errorc(context.Background(), "httpdispatcher: %s.%s is not registered: its annotations cannot be found: %v", srvName, method.Name, err)
			continue
		}
		meta := apimeta.ParseMethodComment(comments)

		// 如果方法标记为 @apidoc: -，跳过HTTP注册（内部方法，不暴露为API）
		if apimeta.ShouldSkipHTTPRegistration(meta) {
			continue
		}
		k := apimeta.SmartResolveApiPath(srvName, method.Name, meta.Path, s.prefix)
		// mux 挂载的通配上限是 /api/:domain/:service/:method（4 段）。
		// 多段 @path（如 /byoc/import/preview）会注册出 mux 匹配不到的
		// 5 段路径，请求在框架层直接 404 且无任何日志（#31156 BYOC 导入）。
		// 回退到方法名路由并显式告警，让错配在启动日志里可见。
		if seg := strings.Count(k, "/"); seg > maxMuxPathSlashes {
			fallback := apimeta.SmartResolveApiPath(srvName, method.Name, "", s.prefix)
			lg.Warnc(context.Background(),
				"httpdispatcher: @path %q on %s.%s exceeds %d-segment mux wildcard; falling back to %q",
				k, srvName, method.Name, maxMuxPathSlashes+1, fallback)
			k = fallback
		}
		outputType, err := getOutputType(method)
		if err != nil {
			// Silently skip methods whose signature doesn't match the HTTP
			// (value, error) contract (e.g. 3+ returns for trace propagation).
			// These are internal runtime helpers, not misconfigured APIs.
			continue
		}

		meta.ServiceName = srvName
		meta.MethodName = method.Name
		meta.Method = method
		meta.MethodValue = serviceValue.Method(i) // ✅ 已绑定接收器
		meta.InputType = getInputType(method)
		meta.OutputType = outputType

		// Wiring methods take live dependencies (managers, caches, callbacks)
		// that no JSON request body can construct. Serving them advertises a
		// route the dispatcher cannot honour; refuse like the annotation-not-
		// found case above, with `// @apidoc: -` as the explicit exemption
		// (already skipped by ShouldSkipHTTPRegistration before this point).
		if bad := apimeta.FirstUnbindableParam(method); bad != nil {
			s.metadataErrs = append(s.metadataErrs, fmt.Errorf("%s.%s is not registered: its parameter %s cannot be constructed from an HTTP request; internal wiring must be marked `// @apidoc: -`", srvName, method.Name, bad))
			lg.Errorc(context.Background(), "httpdispatcher: %s.%s is not registered: its parameter %s cannot be constructed from an HTTP request; mark internal wiring `// @apidoc: -`", srvName, method.Name, bad)
			continue
		}

		// 在设置方法名后，配置完整的缓存策略（包括写操作检测）
		apimeta.ConfigureCacheForMethod(meta, comments)

		cache[k] = meta
	}
	return cache
}

// LogAllRegisteredAPIs 打印所有已注册的 API 接口（仅调用一次）
func (s *ServiceDispatcher) LogAllRegisteredAPIs() {
	if len(s.apis) == 0 {
		return
	}

	paths := make([]string, 0, len(s.apis))
	for path := range s.apis {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	lg.Debug("registered %d APIs:\n%s", len(s.apis), strings.Join(paths, "\n"))
}

// 获取输入参数类型
func getInputType(method reflect.Method) reflect.Type {
	if method.Type.NumIn() < 2 {
		return nil
	}
	return method.Type.In(1)
}

// 判断类型是否为error接口
func isErrorType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	return t.Implements(errorType)
}

// 预定义error接口反射类型
var errorType = reflect.TypeOf((*error)(nil)).Elem()

// 增强版输出类型判断
func getOutputType(method reflect.Method) (outputType reflect.Type, err error) {
	numOut := method.Type.NumOut()

	switch numOut {
	case 1:
		if isErrorType(method.Type.Out(0)) {
			return nil, nil
		}
		return method.Type.Out(0), nil

	case 2:
		if !isErrorType(method.Type.Out(1)) {
			return nil, fmt.Errorf("方法 %s 的第二个返回值必须为error类型", method.Name)
		}
		return method.Type.Out(0), nil
	default:
		if numOut > 2 {
			return nil, fmt.Errorf("方法 %s 的返回值数量超过2个", method.Name)
		}
		return nil, nil
	}
}
