package httpdispatcher

import (
	"math"
	"strconv"
	"time"
)

// API Token 相关常量
const (
	// MaxAPITokenTTL API Token 最大生命周期（365天）
	MaxAPITokenTTL = 365 * 24 * time.Hour
	// DefaultIdleTimeout 默认空闲超时时间（24小时）
	DefaultIdleTimeout = 24 * time.Hour
)

// APIAccessRecord API 访问记录
type APIAccessRecord struct {
	LastAccessTime int64  `json:"lastAccessTime"` // 最后访问时间戳
	LastIP         string `json:"lastIP"`         // 最后访问 IP
	UserAgent      string `json:"userAgent"`      // 用户代理
	AccessCount    int64  `json:"accessCount"`    // 访问次数
	IdleTimeout    int64  `json:"idleTimeout"`    // 空闲超时时间（秒），由用户在 Ticket 接口中指定
}

type apiAccessRecordLoadResult struct {
	clientIP string
	cacheKey string
	record   *APIAccessRecord
	// lastUse 是这个 API 账号最近一次调用的时间，不分 IP。只在当前 IP 没有记录时读取；
	// 零值表示没有依据：不是 API 账号、从没记录过、Redis 读不到。
	lastUse  time.Time
	err      error
	parseErr bool
}

func (a *SessionAuthenticator[P, ID]) loadAPIAccessRecord(s *ServiceDispatcher, ctx *Context, claims *SessionClaims[P, ID]) apiAccessRecordLoadResult {
	if !a.ops.Present(claims.LoginUser) {
		return apiAccessRecordLoadResult{}
	}

	clientIP := s.getClientIP(ctx.Request)
	// Keep the per-IP detail record for sliding expiration isolation.
	cacheKey := accessRecordDetailKey(a.ops.Key(claims.LoginUser), clientIP)

	// cache 未配置（测试构造/降级部署）与 Redis 故障同语义：无访问记录，
	// 滑动过期退化为 JWT 自身过期判断（见 isSlidingExpiredWithAccessRecord
	// 的降级分支）。生产路径的 dispatcher 恒配置 cache（routes.go WithCache）。
	if s.cache == nil {
		return apiAccessRecordLoadResult{
			clientIP: clientIP,
			cacheKey: cacheKey,
		}
	}

	accessData, err := s.cache.GetCtx(ctx.Request.Context(), cacheKey)
	if err != nil {
		return apiAccessRecordLoadResult{
			clientIP: clientIP,
			cacheKey: cacheKey,
			err:      err,
		}
	}

	if accessData == "" {
		return apiAccessRecordLoadResult{
			clientIP: clientIP,
			cacheKey: cacheKey,
			lastUse:  a.loadLastUse(s, ctx, claims),
		}
	}

	accessRecord, err := fromJSONString[APIAccessRecord](accessData)
	if err != nil {
		return apiAccessRecordLoadResult{
			clientIP: clientIP,
			cacheKey: cacheKey,
			err:      err,
			parseErr: true,
		}
	}

	return apiAccessRecordLoadResult{
		clientIP: clientIP,
		cacheKey: cacheKey,
		record:   &accessRecord,
	}
}

// loadLastUse 读账号最近一次调用的时间。每个 IP 的记录闲置到期就没了，单看它分不清
// 「第一次从这个 IP 来」和「闲置太久」；账号这份记录留得和票据一样久，能分清。
// 只看 API 账号：门户登录从新的 IP 来，照旧放行。
func (a *SessionAuthenticator[P, ID]) loadLastUse(s *ServiceDispatcher, ctx *Context, claims *SessionClaims[P, ID]) time.Time {
	if !a.ops.IsAPI(claims.LoginUser) {
		return time.Time{}
	}
	value, err := s.cache.GetCtx(ctx.Request.Context(), accessRecordLastAccessKey(a.ops.Key(claims.LoginUser)))
	if err != nil {
		lg.Warnc(ctx.Request.Context(), "failed to get the last use of an API user (not judged idle): %v", err)
		return time.Time{}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{} // 空值：从没记录过
	}
	return time.Unix(seconds, 0)
}

// idleTimeoutOf 把票据或记录里的秒数换成时长，没有写明就用默认的 24 小时。
func idleTimeoutOf(seconds int64) time.Duration {
	if seconds <= 0 {
		return DefaultIdleTimeout
	}
	if seconds > int64(math.MaxInt64/time.Second) { // 防止溢出
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(seconds) * time.Second
}

// IsSlidingExpired 检查 token 是否因滑动过期而失效
func (a *SessionAuthenticator[P, ID]) IsSlidingExpired(s *ServiceDispatcher, ctx *Context, claims *SessionClaims[P, ID], tokenStr string) bool {
	return a.isSlidingExpiredWithAccessRecord(ctx, claims, a.loadAPIAccessRecord(s, ctx, claims))
}

func (a *SessionAuthenticator[P, ID]) isSlidingExpiredWithAccessRecord(
	ctx *Context,
	claims *SessionClaims[P, ID],
	accessRecord apiAccessRecordLoadResult,
) bool {
	if !a.ops.Present(claims.LoginUser) {
		return false
	}

	if accessRecord.err != nil {
		// Redis 获取失败时，使用降级策略：基于 JWT token 本身的过期时间判断
		// 这样可以防止 Redis 故障导致所有请求被拒绝
		if accessRecord.parseErr {
			lg.Warnc(ctx.Request.Context(), "failed to parse access record (degrading to JWT expiry check): %v, accessCacheKey=%s", accessRecord.err, accessRecord.cacheKey)
		} else {
			lg.Warnc(ctx.Request.Context(), "failed to get API access record (degrading to JWT expiry check): %v, cacheKey=%s", accessRecord.err, accessRecord.cacheKey)
		}

		// 检查 JWT token 的过期时间
		if claims.ExpiresAt != nil && time.Now().After(claims.ExpiresAt.Time) {
			lg.Infoc(ctx.Request.Context(), "JWT token expired for user %s, expiry: %s",
				a.ops.Key(claims.LoginUser), claims.ExpiresAt.Time.Format(time.RFC3339))
			return true
		}

		// JWT 未过期，允许访问（降级模式）
		return false
	}

	if accessRecord.record == nil {
		// 重新取的票据从签发时起算，所以闲置后再取一张就能继续用。
		lastUse := accessRecord.lastUse
		if !lastUse.IsZero() && claims.IssuedAt != nil && claims.IssuedAt.After(lastUse) {
			lastUse = claims.IssuedAt.Time
		}
		if idleTimeout := idleTimeoutOf(claims.TTL); !lastUse.IsZero() && time.Since(lastUse) > idleTimeout {
			lg.Infoc(ctx.Request.Context(), "API token expired due to inactivity for user %s, last use: %s, idle timeout: %v",
				a.ops.Key(claims.LoginUser), lastUse.Format(time.RFC3339), idleTimeout)
			return true
		}
		lg.Infoc(ctx.Request.Context(), "no access record found for user accessCacheKey=%s, allowing first access (will create record)", accessRecord.cacheKey)
		return false // 没有访问记录，允许首次访问（updateAPITokenAccessTimeWithAccessRecord 会创建记录）
	}

	// 检查最后访问时间
	lastAccessTime := time.Unix(accessRecord.record.LastAccessTime, 0)

	// 使用记录中保存的空闲超时时间，如果没有则使用默认值
	idleTimeout := idleTimeoutOf(accessRecord.record.IdleTimeout)
	isExpired := time.Since(lastAccessTime) > idleTimeout

	if isExpired {
		lg.Infoc(ctx.Request.Context(), "API token expired due to inactivity for user %s, last access: %s, idle timeout: %v, IP: %s",
			a.ops.Key(claims.LoginUser), lastAccessTime.Format(time.RFC3339), idleTimeout, accessRecord.record.LastIP)
	}

	return isExpired
}

// updateAPITokenAccessTimeWithAccessRecord 更新 API token 的访问时间（服务端透明处理）
func (a *SessionAuthenticator[P, ID]) updateAPITokenAccessTimeWithAccessRecord(
	s *ServiceDispatcher,
	ctx *Context,
	claims *SessionClaims[P, ID],
	tokenStr string,
	idleTimeoutSeconds int64,
	accessRecord apiAccessRecordLoadResult,
	logLoadErr bool,
) {
	// 对于短token，刷新其在Redis中的TTL
	if IsShortToken(tokenStr) && a.plugin != nil && a.plugin.HasTokenStore() {
		ttl := time.Duration(idleTimeoutSeconds) * time.Second
		if ttl <= 0 {
			ttl = DefaultIdleTimeout
		}
		if err := a.plugin.GetTokenStore().Refresh(ctx.Request.Context(), tokenStr, ttl); err != nil {
			lg.Warnc(ctx.Request.Context(), "failed to refresh short token TTL: %v", err)
		}
	}

	userAgent := ctx.Request.Header.Get("User-Agent")

	record := APIAccessRecord{}
	if accessRecord.record != nil {
		record = *accessRecord.record
	} else if accessRecord.err != nil && logLoadErr {
		lg.Warnc(ctx.Request.Context(), "failed to load existing access record (will create new): %v", accessRecord.err)
	}

	// 更新访问记录
	record.LastAccessTime = time.Now().Unix()
	record.LastIP = accessRecord.clientIP
	record.UserAgent = userAgent
	record.AccessCount++

	// 如果是首次创建记录，保存用户指定的空闲超时时间
	if record.IdleTimeout == 0 && idleTimeoutSeconds > 0 {
		record.IdleTimeout = idleTimeoutSeconds
	}

	// 使用记录中保存的空闲超时时间，如果没有则使用默认值
	ttlSeconds := record.IdleTimeout
	if ttlSeconds <= 0 {
		ttlSeconds = int64(DefaultIdleTimeout.Seconds())
	}

	lastUseTTL := time.Duration(ttlSeconds) * time.Second
	if a.ops.IsAPI(claims.LoginUser) {
		lastUseTTL = MaxAPITokenTTL // 见 loadLastUse：要活得比闲置时限长，才看得出闲置
	}
	err := s.storeAPIAccessRecord(ctx.Request.Context(), a.ops.Key(claims.LoginUser), accessRecord.cacheKey, record, ttlSeconds, lastUseTTL)
	if err != nil {
		// Redis 写入失败不应该影响业务逻辑，只记录警告
		// 这样即使 Redis 故障，用户仍然可以正常使用 API
		lg.Warnc(ctx.Request.Context(), "failed to update API token access time in Redis (non-blocking): %v", err)
		return
	}

	// 记录访问日志（仅在成功时）
	lg.Debugc(ctx.Request.Context(), "API token access updated for userId=%s, IP=%s, count=%d, ttl=%ds",
		a.ops.userIDForLog(claims.LoginUser), accessRecord.clientIP, record.AccessCount, ttlSeconds)
}
