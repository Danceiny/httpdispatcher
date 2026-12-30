package httpdispatcher

import (
	"context"
	"net/http"
)

const (
	// AuthCookieName JWT认证cookie名称
	AuthCookieName = "hotel_auth_token"
	// MockAuthCookieName 模拟用户认证cookie名称
	MockAuthCookieName = "hotel_mock_token"
)

// extractCookieToken 从cookie中提取JWT token
func extractCookieToken(r *http.Request) (string, error) {
	cookie, err := r.Cookie(AuthCookieName)
	if err != nil {
		return "", err
	}
	if cookie.Value == "" {
		return "", raise(KindAuthentication, "empty auth cookie")
	}
	return cookie.Value, nil
}

// setCookie 通用设置cookie函数
func setCookie(w http.ResponseWriter, name, value string, maxAge int, domain string, secure bool) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
	if domain != "" {
		cookie.Domain = domain
	}
	http.SetCookie(w, cookie)
}

// clearCookie 通用清除cookie函数
func clearCookie(w http.ResponseWriter, name, domain string, secure bool) {
	setCookie(w, name, "", -1, domain, secure)
}

// SetAuthCookie 设置认证cookie
// domain 参数用于指定 Cookie 的域，跨子域场景需要设置为 ".hotelbyte.com" 这样的格式
func SetAuthCookie(w http.ResponseWriter, token string, maxAge int, domain string, secure bool) {
	setCookie(w, AuthCookieName, token, maxAge, domain, secure)
}

// ClearAuthCookie 清除认证cookie
func ClearAuthCookie(w http.ResponseWriter, domain string, secure bool) {
	clearCookie(w, AuthCookieName, domain, secure)
}

// SetMockAuthCookie 设置模拟用户认证cookie
func SetMockAuthCookie(w http.ResponseWriter, token string, maxAge int, domain string, secure bool) {
	setCookie(w, MockAuthCookieName, token, maxAge, domain, secure)
}

// ClearMockAuthCookie 清除模拟用户认证cookie
func ClearMockAuthCookie(w http.ResponseWriter, domain string, secure bool) {
	clearCookie(w, MockAuthCookieName, domain, secure)
}

// ClearMockAuthCookies clears both host-only and configured-domain mock
// cookies. This prevents a stale cookie created under a previous domain
// configuration from surviving a new login or logout.
func ClearMockAuthCookies(w http.ResponseWriter, domain string, secure bool) {
	ClearMockAuthCookie(w, "", secure)
	if domain != "" {
		ClearMockAuthCookie(w, domain, secure)
	}
}

// GetContextFromContext 从context中获取Context
func GetContextFromContext(ctx context.Context) *Context {
	if httpCtx, ok := ctx.Value(ctxContextKey{}).(*Context); ok {
		return httpCtx
	}
	return nil
}

// CtxBindContext 绑定Context到context中
func CtxBindContext(ctx context.Context, httpCtx *Context) context.Context {
	return context.WithValue(ctx, ctxContextKey{}, httpCtx)
}

type ctxContextKey struct{}

// 注意：cookieMiddleware已被unifiedAuthMiddleware替代
// 保留extractCookieToken函数供unifiedAuthMiddleware使用
