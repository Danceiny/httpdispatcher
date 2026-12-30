package httpdispatcher

// tryBearerAuth 从 Authorization 解析 Bearer 并完成认证；无 Bearer 时返回 (false, nil)。
func (s *ServiceDispatcher) tryBearerAuth(ctx *Context) (ok bool, err error) {
	tokenStr, err := extractBearerToken(ctx.Request)
	if err != nil {
		return false, nil
	}
	if err := s.authenticateUser(ctx, tokenStr); err != nil {
		return false, err
	}
	return true, nil
}

// Session-bootstrap failure metric names. The middleware returns before any
// handler runs, so the hb_api_* counters that carry error_name never see these
// requests; without a counter here the degradation path (token store
// unreachable → DependencyErr) had no metric at all, unlike the cache L2
// degradation counter go_two_level_cache_l2_degraded_total (#30899
// HB-HARDEN-005).
const (
	sessionBootstrapAuthFailureMetricName       = "AuthenticateMiddleware_AuthenticateUser"
	sessionBootstrapDependencyFailureMetricName = "AuthenticateMiddleware_TokenStoreUnavailable"
)

// recordSessionBootstrapFailure counts a rejected session bootstrap under the
// ownership class it belongs to, so a dependency degradation can be alerted on
// separately from a caller with a bad credential.
//
// The counter is incremented *without* the metric-log wrapper on purpose: that
// wrapper moves the structured `caller` of the emitted line to
// common/metrics/business.go, and common/ghalert classifies these lines by caller
// (rule: caller contains httpdispatcher/unified_auth.go AND message
// contains "authenticateuser failed"). The pre-existing log.Errorc at the call
// site stays where it was so that alert surface does not move.
func recordSessionBootstrapFailure(ctx *Context, err error) {
	if ctx == nil || err == nil || isClientClosedWrite(ctx.clientContext(), err) {
		return
	}
	mt.BusinessErrCount(ctx.Context(), sessionBootstrapFailureMetricName(err))
}

// sessionBootstrapFailureMetricName maps a session-bootstrap error to the
// ownership class operators alert on.
func sessionBootstrapFailureMetricName(err error) string {
	if f, ok := describe(err); ok && f.Kind == KindDependency {
		return sessionBootstrapDependencyFailureMetricName
	}
	return sessionBootstrapAuthFailureMetricName
}

// authenticateMiddleware 统一的认证中间件，支持cookie和JWT认证
// 支持可选认证：如果 @auth: false，即使没有token也不会报错，但如果提供了token仍会尝试认证
func (s *ServiceDispatcher) authenticateMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		// 如果已经认证，跳过
		if ctx.authenticated() {
			return next(ctx)
		}

		// 判断是否为可选认证（@auth: false）
		isOptionalAuth := ctx.Metadata.AuthMethod == ""

		// 尝试从模拟用户cookie获取token（优先级更高）
		if mockToken, err := ctx.Request.Cookie(MockAuthCookieName); err == nil && mockToken.Value != "" {
			if err := s.authenticateUser(ctx, mockToken.Value); err != nil {
				// A stale/expired mock cookie must not mask a fresh normal login.
				if tokenStr, cookieErr := extractCookieToken(ctx.Request); cookieErr == nil {
					if authErr := s.authenticateUser(ctx, tokenStr); authErr == nil {
						s.clearInvalidMockCookie(ctx)
						return next(ctx)
					}
				}
				if ok, _ := s.tryBearerAuth(ctx); ok {
					s.clearInvalidMockCookie(ctx)
					return next(ctx)
				}
				if isOptionalAuth {
					// 可选认证：认证失败不阻断，继续执行
					return next(ctx)
				}
				recordSessionBootstrapFailure(ctx, err)
				return err
			}
			return next(ctx)
		}

		// 尝试从常规cookie获取token
		if tokenStr, err := extractCookieToken(ctx.Request); err == nil {
			if err := s.authenticateUser(ctx, tokenStr); err != nil {
				if isOptionalAuth {
					// 可选认证：认证失败不阻断，继续执行
					return next(ctx)
				}
				// 强制 JWT：Cookie 无效（如跨环境父域残留）时尝试用 Authorization Bearer 兜底
				ok, bearerErr := s.tryBearerAuth(ctx)
				if ok {
					return next(ctx)
				}
				if bearerErr != nil {
					recordSessionBootstrapFailure(ctx, bearerErr)
					return bearerErr
				}
				recordSessionBootstrapFailure(ctx, err)
				return err
			}
			return next(ctx)
		}

		// 如果cookie中没有token，尝试从Authorization header获取
		if ctx.Metadata.AuthMethod == "jwt" || (isOptionalAuth && ctx.Request.Header.Get("Authorization") != "") {
			if tokenStr, err := extractBearerToken(ctx.Request); err == nil {
				if err := s.authenticateUser(ctx, tokenStr); err != nil {
					if isOptionalAuth {
						// #32604：显式携带了 Bearer 但凭据失效（过期/顶号/伪造）必须
						// 返回认证错误——可选认证只对「未携带凭据」的请求匿名放行，
						// 否则失效登录会被伪装成匿名请求，storefront 按 Host 解析
						// 租户失败时报 404 tenant unresolved，客户端认不出该重新登录。
						// 例外：token store 故障（KindDependency）维持匿名降级，
						// 调用方不因 Redis 故障被拒（session 降级契约）。
						if f, ok := describe(err); ok && f.Kind == KindDependency {
							return next(ctx)
						}
						if !isClientClosedWrite(ctx.clientContext(), err) {
							lg.Errorc(ctx.Context(), "authenticateUser failed: %v, tokenType:%s", err, tokenLogType(tokenStr))
						}
						recordSessionBootstrapFailure(ctx, err)
						return err
					}
					if !isClientClosedWrite(ctx.clientContext(), err) {
						lg.Errorc(ctx.Context(), "authenticateUser failed: %v, tokenType:%s", err, tokenLogType(tokenStr))
					}
					recordSessionBootstrapFailure(ctx, err)
					return err
				}
				return next(ctx)
			} else {
				// 这一行经宿主格式化后进应用日志与 BI 采集器，所以只打头名和 Authorization
				// 的 scheme 与长度：整份请求头里有裸令牌（没写 scheme、两个空格、多一个空格
				// 都取不出来）、Cookie、X-Api-Key，能读日志的人拼得出有效会话（hotel-be#34978）。
				authorization := ctx.Request.Header.Get("Authorization")
				mt.BusinessErrWarnCount(ctx.Context(), err, "AuthenticateMiddleware_ExtractBearerToken",
					"extractBearerToken failed: %v, headerKeys:%s, authScheme:%s, authLen:%d",
					err, headerKeysForLog(ctx.Request.Header), authSchemeForLog(authorization), len(authorization))
			}
			// 如果两种方式都失败
			if ctx.Metadata.AuthMethod == "jwt" {
				// 强制认证：返回认证错误
				return raise(KindAuthentication, "invalid token")
			}
			// 可选认证：继续执行
		}

		// 对于可选认证或cookie认证，如果没有token就继续（可能是公开接口）
		return next(ctx)
	}
}

func (s *ServiceDispatcher) clearInvalidMockCookie(ctx *Context) {
	if ctx == nil || ctx.Response == nil {
		return
	}
	cookies, ok := s.authn.(sessionCookies)
	if !ok {
		return
	}
	domain, secure, ok := cookies.CookieSettings()
	if !ok {
		return
	}
	ClearMockAuthCookies(ctx.Response, domain, secure)
}
