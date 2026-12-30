package httpdispatcher

import (
	"github.com/Danceiny/httpdispatcher/apimeta"
)

// Authorizer 抽象：由上层（如 userService）实现具体权限校验方案，并注入到 httpdispatcher
// Check 应根据 ctx.Metadata.Permissions、用户上下文、请求参数等进行校验，返回错误表示不授权
type Authorizer interface {
	Check(ctx *Context, required []string) error
}

// allowAllAuthorizer 默认实现：放行（用于未配置时的占位，不建议用于生产）。
// HARDEN-007 Phase B (#30942): Build() rejects this type; keep the type only so
// the forbid-path is testable and cannot silently return.
type allowAllAuthorizer struct{}

func (allowAllAuthorizer) Check(ctx *Context, required []string) error { return nil }

func isAllowAllAuthorizer(a Authorizer) bool {
	if a == nil {
		return false
	}
	switch a.(type) {
	case allowAllAuthorizer, *allowAllAuthorizer:
		return true
	default:
		return false
	}
}

// NewAllowAllAuthorizerForTest exposes the fail-open stub for negative Build tests only.
func NewAllowAllAuthorizerForTest() Authorizer { return allowAllAuthorizer{} }

// helper：判断当前方法是否声明了认证或权限
func requiresAuthOrPermission(meta *apimeta.MethodMeta) bool {
	if meta == nil {
		return false
	}
	// @auth: false sets AuthMethod to "", marking the endpoint as fully public.
	// This must override any @permission annotation so that anonymous storefront
	// visitors (e.g. gina.stai.one/explore) can access @auth:false endpoints that
	// also carry @permission:openapi for the OpenAPI demo-user whitelist.
	if meta.AuthMethod == "" {
		return false
	}
	return len(meta.Permissions) > 0
}
