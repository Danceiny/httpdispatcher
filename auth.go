package httpdispatcher

import (
	"errors"
	"net/http"
	"strings"
)

// 权限校验中间件
func (s *ServiceDispatcher) authorizeMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		// 获取方法元数据
		meta := ctx.Metadata
		// 若既未声明认证也未声明权限，直接放行
		if !requiresAuthOrPermission(meta) {
			return next(ctx)
		}
		// 宿主的授权前检查（hotel：OpenAPI 测试用户白名单限制，见 openapi_gate.go）
		if hk.PreAuthorize != nil && ctx.authenticated() {
			if err := hk.PreAuthorize(s, ctx, meta); err != nil {
				return err
			}
		}
		// RBAC/业务权限校验（由上层注入的 Authorizer 决定具体策略）
		if len(meta.Permissions) > 0 {
			// 缺少认证用户，返回 401
			if !ctx.authenticated() {
				// 使用标准认证错误，确保响应 envelope 中的 code 非 0
				return raise(KindAuthentication, CodeAuthFailed)
			}
			// 使用注入的 Authorizer 执行权限校验
			if s.authorizer == nil {
				return raise(KindPermissionDenied, "permission authorizer not configured")
			}
			if err := s.authorizer.Check(ctx, meta.Permissions); err != nil {
				return err
			}
		}
		return next(ctx)
	}
}

// 辅助函数：从Header提取Token
func extractBearerToken(r *http.Request) (string, error) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return "", errors.New("authorization header missing")
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
		return "", errors.New("invalid authorization format")
	}

	return parts[1], nil
}

// knownAuthSchemes are the schemes a caller can plausibly send: the one the engine
// expects and the ones a client gets wrong. The value is what a log line prints, never
// the caller's own spelling.
var knownAuthSchemes = map[string]string{
	"bearer": "Bearer",
	"basic":  "Basic",
	"digest": "Digest",
	"token":  "Token",
	"jwt":    "JWT",
}

// authSchemeForLog names the scheme of an Authorization value for a log line without
// echoing any of it (hotel-be#34978). A value that fails extractBearerToken is often the
// session token itself, bare or with a stray space, and "ST:<id> " has a first space too:
// the text before it is only a scheme when it is one of knownAuthSchemes. A value without
// a space has no scheme ("none"); any other first word is "other".
func authSchemeForLog(value string) string {
	word, _, hasSpace := strings.Cut(value, " ")
	if scheme, ok := knownAuthSchemes[strings.ToLower(word)]; ok {
		return scheme
	}
	if !hasSpace {
		return "none"
	}
	return "other"
}

// sessionGuardMiddleware 会话保护中间件：对带会话的请求运行宿主的守卫
// （hotel：模拟登录状态下的禁止操作，见 mock_guard.go）。
func (s *ServiceDispatcher) sessionGuardMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		if hk.SessionGuard != nil && ctx.authenticated() {
			if err := hk.SessionGuard(s, ctx); err != nil {
				return err
			}
		}
		return next(ctx)
	}
}

// CodeAuthFailed is the auth failure message when permissions are required but the caller is unauthenticated.
const CodeAuthFailed = "AUTH_FAILED"
