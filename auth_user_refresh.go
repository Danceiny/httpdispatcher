package httpdispatcher

import (
	"context"
	"fmt"
	"time"
)

// refreshUserIfNeeded 刷新用户信息（标记刷新 或 5分钟定期刷新）
func (a *SessionAuthenticator[P, ID]) refreshUserIfNeeded(ctx *Context, claims *SessionClaims[P, ID], tokenStr string) {
	// 刷新会把读到的用户写回会话并清掉 NeedRefresh 标记，所以必须读当前真值：
	// 跨节点失效还在途时，普通 loader 的本地快照可能是旧的（WithUserRefreshLoader）。
	loader := a.refreshLoader
	if loader == nil {
		loader = a.loadUser
	}
	if loader == nil {
		return
	}

	// 判断是否需要刷新：标记刷新 或 5分钟定期刷新
	needRefresh := claims.NeedRefresh || time.Since(claims.UpdateTime) > 5*time.Minute
	if !needRefresh {
		return
	}

	reason := "periodic"
	if claims.NeedRefresh {
		reason = "marked"
	}
	lg.Infoc(ctx.Request.Context(), "refreshing user info (%s), user=%s", reason, a.ops.Key(claims.LoginUser))

	// 避免并发刷新导致缓存击穿或雪崩，同一用户同时只有一次刷新操作
	id := a.ops.ID(claims.LoginUser)
	key := fmt.Sprintf("refresh_user:%s", a.ops.FormatID(id))
	_, _, _ = a.sf.Do(key, func() (interface{}, error) {
		latestUser, err := loader(ctx.Request.Context(), id)
		if err != nil {
			lg.Warnc(ctx.Request.Context(), "failed to refresh user info: %v", err)
			return nil, err
		}

		if !a.ops.Present(latestUser) {
			return nil, fmt.Errorf("user not found")
		}

		// 更新用户信息
		claims.LoginUser = a.ops.ForClaims(latestUser)
		claims.NeedRefresh = false
		claims.UpdateTime = time.Now()

		// 同步到 Redis
		a.syncClaimsToRedis(ctx, tokenStr, claims)
		return nil, nil
	})
}

// syncClaimsToRedis 同步 claims 到 Redis（仅限短token）
func (a *SessionAuthenticator[P, ID]) syncClaimsToRedis(ctx *Context, tokenStr string, claims *SessionClaims[P, ID]) {
	if !IsShortToken(tokenStr) || a.plugin == nil || !a.plugin.HasTokenStore() {
		return
	}
	if err := a.plugin.GetTokenStore().Update(ctx.Request.Context(), tokenStr, claims); err != nil {
		lg.Warnc(ctx.Request.Context(), "failed to sync claims to Redis: %v", err)
	}
}

// loadTargetUser 加载模拟目标用户信息
func (a *SessionAuthenticator[P, ID]) loadTargetUser(ctx context.Context, targetUserID ID) (P, error) {
	targetUser, err := a.loadUser(ctx, targetUserID)
	if err != nil {
		lg.Errorc(ctx, "加载目标用户失败: userId=%s, err=%v", a.ops.FormatID(targetUserID), err)
		var none P
		return none, ensureFailure(err)
	}
	if !a.ops.Present(targetUser) {
		var none P
		return none, raisef(KindNotFound, "userId=%s", a.ops.FormatID(targetUserID))
	}

	return targetUser, nil
}
