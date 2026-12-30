package httpdispatcher

import (
	"net/http"
	"strings"
	"time"
)

// 注意：工厂函数已被unifiedAuthMiddleware替代，代码更简洁

// authenticateUser 公共的用户认证逻辑：交给宿主装入的 Authenticator，未装则不认证
// （如测试环境）。
func (s *ServiceDispatcher) authenticateUser(ctx *Context, tokenStr string) error {
	if s.authn == nil {
		lg.Infoc(ctx.Request.Context(), "jwtParser not configured, skipping authentication")
		return nil
	}
	return s.authn.Authenticate(s, ctx, tokenStr)
}

// Authenticate 是 SessionAuthenticator 对 Authenticator 的实现：认证成功时把会话
// （claims）和实际选中的凭证写入 ctx；失败不留任何登录态。
func (a *SessionAuthenticator[P, ID]) Authenticate(s *ServiceDispatcher, ctx *Context, tokenStr string) (authErr error) {
	// 如果没有配置 jwtParser（如测试环境），跳过认证
	if a.plugin == nil {
		lg.Infoc(ctx.Request.Context(), "jwtParser not configured, skipping authentication")
		return nil
	}

	if hostFns.DevMode() && a.loadUserByKey != nil { // 开发环境下支持「key 即 token」便捷登录，解析走数据库
		u, lerr := a.loadUserByKey(ctx.Request.Context(), tokenStr)
		if lerr == nil && a.ops.Present(u) {
			ctx.Session = &SessionClaims[P, ID]{
				LoginUser: u,
			}
			ctx.AuthenticatedToken = tokenStr
			ctx.sessionEstablished()
			header := ctx.ensureRequestContext()
			if ctx.Recorder != nil {
				ctx.recordCaller(ctx.ensureRecorder(ctx.Request.Context(), header))
			}
			return nil
		}
	}

	// 使用带context的解析方法，支持短token从Redis获取
	claims, err := a.plugin.ParseWithContext(ctx.Request.Context(), tokenStr)
	if err != nil {
		if IsTokenStoreUnavailable(err) {
			lg.Warnc(ctx.Request.Context(), "token store unavailable, tokenType=%s, err=%v", tokenLogType(tokenStr), err)
			return raisef(KindDependency, "token store unavailable err=%v", err)
		}
		return raisef(KindAuthentication, "broken token err=%+v", err)
	}

	// 检查是否在模拟状态
	if claims.Mock != nil {
		if claims.Mock.ExpiresTime.IsZero() || !time.Now().Before(claims.Mock.ExpiresTime) {
			lg.Warnc(ctx.Request.Context(), "模拟会话已过期: session=%s, expiresAt=%s",
				claims.Mock.SessionID, claims.Mock.ExpiresTime.Format(time.RFC3339))
			return raise(KindAuthentication, "impersonation session expired")
		}

		// 处于模拟状态，需要加载目标用户信息
		targetUser, err := a.loadTargetUser(ctx.Request.Context(), claims.Mock.TargetUserID)
		if err != nil {
			lg.Errorc(ctx.Request.Context(), "加载模拟目标用户失败: %v", err)
			return raise(KindAuthentication, "invalid impersonation target user")
		}
		if !a.ops.Present(targetUser) {
			lg.Errorc(ctx.Request.Context(), "模拟目标用户不存在: userId=%s", a.ops.FormatID(claims.Mock.TargetUserID))
			return raise(KindAuthentication, "impersonation target user not found")
		}

		// The token is issued with the target user as LoginUser. Preserve the
		// original operator from MockContext instead of replacing it with that
		// target on every request. Older tokens may not contain the snapshot, so
		// resolve it by the authenticated OriginalUserID when necessary.
		originalUser := claims.Mock.OriginalUser
		var noID ID
		if claims.Mock.OriginalUserID == noID {
			lg.Errorc(ctx.Request.Context(), "模拟原始用户ID为空")
			return raise(KindAuthentication, "invalid impersonation original user")
		}
		if !a.ops.Present(originalUser) || a.ops.ID(originalUser) != claims.Mock.OriginalUserID {
			if a.loadUser == nil {
				lg.Errorc(ctx.Request.Context(), "模拟原始用户加载器未配置: userId=%s", a.ops.FormatID(claims.Mock.OriginalUserID))
				return raise(KindAuthentication, "invalid impersonation original user")
			}
			originalUser, err = a.loadUser(ctx.Request.Context(), claims.Mock.OriginalUserID)
			if err != nil {
				lg.Errorc(ctx.Request.Context(), "加载模拟原始用户失败: userId=%s, err=%v", a.ops.FormatID(claims.Mock.OriginalUserID), err)
				return raise(KindAuthentication, "invalid impersonation original user")
			}
			if !a.ops.Present(originalUser) {
				lg.Errorc(ctx.Request.Context(), "模拟原始用户不存在: userId=%s", a.ops.FormatID(claims.Mock.OriginalUserID))
				return raise(KindAuthentication, "impersonation original user not found")
			}
		}
		claims.Mock.OriginalUser = a.ops.ForClaims(originalUser)

		// 记录模拟登录日志
		lg.Infoc(ctx.Request.Context(), "模拟登录成功: operator=%s(%s), target=%s(%s), session=%s",
			a.ops.FormatID(claims.Mock.OriginalUserID),
			claims.Mock.OriginalUserKey,
			a.ops.FormatID(a.ops.ID(targetUser)),
			a.ops.Key(targetUser),
			claims.Mock.SessionID,
		)

		// 替换为模拟用户的登录信息，但保留模拟上下文
		claims.LoginUser = a.ops.ForClaims(targetUser)
	}

	// 认证失败不得残留登录态：@auth 可选认证路径会带着失败的中间态继续
	// 执行 handler，残留的 Session 会被误当已登录（RBAC 直接放行）。
	ctx.Session = claims
	ctx.AuthenticatedToken = tokenStr
	defer func() {
		if authErr != nil {
			ctx.Session = nil
			ctx.AuthenticatedToken = ""
		}
	}()
	if !a.ops.Present(claims.LoginUser) {
		lg.Errorc(ctx.Request.Context(), "fatal: login user is nil, tokenType=%s", tokenLogType(tokenStr))
		return raise(KindAuthentication, "invalid login user")
	}

	// 刷新用户信息：优先处理标记刷新，否则按 5 分钟定期刷新
	a.refreshUserIfNeeded(ctx, claims, tokenStr)

	accessRecord := a.loadAPIAccessRecord(s, ctx, claims)

	// 检查滑动过期
	if a.isSlidingExpiredWithAccessRecord(ctx, claims, accessRecord) {
		return raise(KindAuthentication, "token expired due to inactivity")
	}

	// 宿主的认证后复核（hotel：entity 登录 IP 白名单逐请求复核，与 Login 的签发前
	// 校验分层，见 auth_ip_allowlist.go）。位置固定在滑动过期与访问记录更新之间，
	// 顺序由 auth_step_order_contract_test.go 钉住。
	if hk.PostAuthenticate != nil {
		if err := hk.PostAuthenticate(s, ctx); err != nil {
			return err
		}
	}

	// 更新最后访问时间
	a.updateAPITokenAccessTimeWithAccessRecord(s, ctx, claims, tokenStr, claims.TTL, accessRecord, false)

	// 宿主记下本次请求的租户和客户信息
	ctx.sessionEstablished()
	header := ctx.ensureRequestContext()
	if ctx.Recorder != nil {
		ctx.recordCaller(ctx.ensureRecorder(ctx.Request.Context(), header))
	}

	return nil
}

func tokenLogType(tokenStr string) string {
	if tokenStr == "" {
		return "empty"
	}
	if IsShortToken(tokenStr) {
		return "short"
	}
	return "jwt"
}

// getClientIP is ClientIP for the call sites that have a dispatcher at hand.
func (s *ServiceDispatcher) getClientIP(r *http.Request) string { return ClientIP(r) }

// ClientIP 获取客户端真实 IP: the first X-Forwarded-For hop, else X-Real-IP, else the
// peer address without its port. It trusts what the request says; the IP rate
// limiter reads the address by its own, configurable rules (see IPRateLimiter).
func ClientIP(r *http.Request) string {
	// 检查 X-Forwarded-For 头
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// X-Forwarded-For 可能包含多个 IP，取第一个
		ips := strings.Split(xff, ",")
		if len(ips) > 0 {
			return strings.TrimSpace(ips[0])
		}
	}

	// 检查 X-Real-IP 头
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}

	// 使用 RemoteAddr
	ip := r.RemoteAddr
	if colonIndex := strings.LastIndex(ip, ":"); colonIndex != -1 {
		ip = ip[:colonIndex]
	}

	return ip
}
