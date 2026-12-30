package httpdispatcher

import (
	"crypto/subtle"
)

// internalSourceGuard 校验 /internal/* 请求的来源是否可信（hotel-be#21504 问题 4）。
//
// /internal/* 历史只依赖 nginx 拒绝公网访问，应用层无任何鉴权——任何未来 PR 在主进程
// 注册一个敏感内部方法即立即可被未授权调用。本 guard 在 DispatchInternal 链首加一道
// 应用层兜底：CIDR 或共享密钥二选一（或同时），把「可信来源」判断从 nginx 下沉到应用层。
type internalSourceGuard struct {
	trustedSource *LoadTestBypassSource // 复用 CIDR 判定逻辑（与 X-Load-Test 同源，语义独立）
	sharedSecret  []byte
}

// newInternalSourceGuard 构造 /internal/* 来源校验器；CIDR + 密钥均为空时返回 nil。
// nil guard 在 DispatchInternal 链上 fail-closed（HARDEN-007 Phase D1 / #31042）：
// 未显式配置可信来源时拒绝所有 /internal/*，不再兼容旧版放行。
func newInternalSourceGuard(trustedCIDRs []string, sharedSecret string) *internalSourceGuard {
	src := NewLoadTestBypassSource(trustedCIDRs)
	secret := []byte(sharedSecret)
	if src == nil && len(secret) == 0 {
		return nil
	}
	return &internalSourceGuard{trustedSource: src, sharedSecret: secret}
}

// allow 报告 /internal/* 请求是否来自可信来源。规则（任一满足即放行）：
//   - RemoteAddr 命中配置的可信 CIDR；或
//   - 请求带 X-Internal-Secret 头且与配置密钥常量时间相等。
//
// guard 为 nil（未配置）时拒绝（fail-closed；HARDEN-007 Phase D1 / #31042）。
func (g *internalSourceGuard) allow(remoteAddr, internalSecretHeader string) bool {
	if g == nil {
		return false
	}
	if g.trustedSource != nil && g.trustedSource.isLoadTestTrustedSource(remoteAddr) {
		return true
	}
	if len(g.sharedSecret) > 0 && len(internalSecretHeader) > 0 {
		return subtle.ConstantTimeCompare([]byte(internalSecretHeader), g.sharedSecret) == 1
	}
	return false
}

// internalSourceGuardMiddleware 把 guard 接到 /internal/* 链首：不可信来源或未安装
// guard 时直接 PermissionDenied（fail-closed；HARDEN-007 Phase D1 / #31042）。
func (s *ServiceDispatcher) internalSourceGuardMiddleware(next HandlerFunc) HandlerFunc {
	return func(ctx *Context) error {
		if s.internalGuard == nil ||
			!s.internalGuard.allow(ctx.Request.RemoteAddr, ctx.Request.Header.Get("X-Internal-Secret")) {
			return raise(KindPermissionDenied, "internal route: untrusted source")
		}
		return next(ctx)
	}
}
