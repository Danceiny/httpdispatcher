package httpdispatcher

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// trackUserApiAccess 记录用户访问的API（用于缓存失效）
func (s *ServiceDispatcher) trackUserApiAccess(ctx *Context) {
	if s.cache == nil {
		return
	}

	// 只记录读操作
	if apimeta.GetOperationType(ctx.Metadata) != "read" {
		return
	}

	userContext := s.getUserContextForCache(ctx)
	if userContext == "-" || userContext == "" {
		return
	}

	// 记录格式：user_api:用户上下文 -> SET(服务.方法)
	apiKey := fmt.Sprintf("%s.%s", ctx.RouteInfo.Service, ctx.RouteInfo.Method)
	userApiSetKey := fmt.Sprintf("user_api:%s", userContext)

	// 使用单独的 Redis 操作
	if _, err := s.cache.SaddCtx(ctx.Request.Context(), userApiSetKey, apiKey); err != nil {
		lg.Errorc(ctx.Request.Context(), "Failed to track user API access: %v", err)
		return
	}
	lg.Debugc(ctx.Request.Context(), "Tracked user API access: %s for user context: %s", apiKey, userContext)

	// 设置过期时间
	if err := s.cache.ExpireCtx(ctx.Request.Context(), userApiSetKey, 86400); err != nil { // 24小时
		lg.Warnc(ctx.Request.Context(), "Failed to set user API access TTL for key %s: %v", userApiSetKey, err)
	}
}

// invalidateUserApiCaches 失效用户访问过的API缓存（异步执行，不阻塞请求）
func (s *ServiceDispatcher) invalidateUserApiCaches(ctx *Context) {
	if s.cache == nil {
		return
	}

	// 只在写操作后执行失效
	if apimeta.GetOperationType(ctx.Metadata) != "write" {
		return
	}

	userContext := s.getUserContextForCache(ctx)
	if userContext == "" {
		return // 没有安装 CacheScoper：没有任何响应被缓存过，也就没有可失效的
	}

	// 修正：只有真正的匿名用户（没有用户信息）才不处理
	// "-" 可能代表登录用户但缺少上下文，仍然需要处理
	if !ctx.authenticated() {
		return // 真正的匿名用户，不需要处理
	}

	// 变体必须在请求上下文里算好：登录用户 ID 只在这里可见，
	// 而 userLevel 读记录正是记在 `user:<id>` 后缀下（#31372）。
	userContextVariants := s.generateUserContextVariants(ctx, userContext)

	// 异步执行缓存失效，避免阻塞请求响应；队列已满或已关闭时丢弃本次失效，请求不为此失败
	_ = s.async.Do(ctx.Request.Context(), func(ctx context.Context) {
		s.invalidateUserApiCachesAsync(ctx, userContext, userContextVariants)
	})
}

// extractTenantBaseContextFromUserContext 从 userContext（或完整缓存键）中提取失效用的
// 粗粒度作用域。作用域的文法属于 CacheScoper，没有安装时返回 ""，
// 登记与失效都因此静默跳过（没有 scoper 时也不会有任何响应被缓存）。
func extractTenantBaseContextFromUserContext(scope string) string {
	if hk.CacheScoper == nil {
		return ""
	}
	return hk.CacheScoper.TenantBase(scope)
}

// invalidateUserApiCachesAsync 异步失效用户访问过的API缓存（内部实现）
// 基于 tenant 级别失效缓存，确保同一租户下的所有用户都能看到最新数据
// userContextVariants 由调用方在请求上下文里生成（需要登录用户 ID 才能覆盖
// userLevel 读记录），这里只负责查集合、删缓存。
func (s *ServiceDispatcher) invalidateUserApiCachesAsync(ctx context.Context, userContext string, userContextVariants []string) {
	st := time.Now()
	defer func() {
		lg.Infoc(ctx, "Invalidated caches for user: %s in %v", userContext, time.Since(st))
	}()

	// 设置超时控制，避免长时间阻塞（最多5秒）
	ctxWithTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// 提取 tenant 基础上下文（tenant:xxx:brand:xxx），用于跨用户类型的缓存失效
	tenantBaseContext := extractTenantBaseContextFromUserContext(userContext)
	if tenantBaseContext == "" {
		lg.Debugc(ctx, "Cannot extract tenant base context from userContext: %s", userContext)
		return
	}

	// 收集所有需要失效的API（去重）
	// 从所有 userContext 变体中收集，确保能找到读操作时记录的API
	allApiKeys := make(map[string]bool)
	for _, variant := range userContextVariants {
		userApiSetKey := fmt.Sprintf("user_api:%s", variant)
		apiKeys, err := s.cache.SmembersCtx(ctxWithTimeout, userApiSetKey)
		if err != nil {
			if ctxWithTimeout.Err() == context.DeadlineExceeded {
				lg.Warnc(ctx, "Cache invalidation timeout for user context variant: %s", variant)
				break
			} else {
				lg.Debugc(ctx, "Failed to get user API keys for variant %s: %v (may not exist)", variant, err)
				continue
			}
		}
		for _, apiKey := range apiKeys {
			allApiKeys[apiKey] = true
		}
	}

	if len(allApiKeys) == 0 {
		lg.Debugc(ctx, "No API keys found for user context variants: %v", userContextVariants)
		return
	}

	lg.Debugc(ctx, "Invalidating caches for user: %s (variants: %v), APIs: %v, tenant: %s", userContext, userContextVariants, allApiKeys, tenantBaseContext)

	deletedCount := 0

	// 批量删除用户访问过的所有API缓存
	// 基于 tenant 级别失效，确保同一租户下的所有用户都能看到最新数据。
	// 读路径会把每个精确响应键登记进 `http_keys:<tenantBase>:<svc>.<method>`
	// 索引集合（见 Context.registerHTTPResponseCacheKey），这里 SMEMBERS+DEL
	// 即可 O(待删键数) 完成失效。
	// 旧实现对每个 API 做全库 SCAN 匹配 `http:svc:method:*:*:<tenantBase>*`：
	// UAT keyspace ~69 万键时单模式一轮 ~2.8s，十几个模式共用 5s 超时必然被
	// 截断，GetSuppliers 等 userLevel 响应键实际从未被删除（#31372 残留缺陷）。
	for apiKey := range allApiKeys {
		if ctxWithTimeout.Err() != nil {
			lg.Warnc(ctx, "Cache invalidation timeout during key deletion for user: %s", userContext)
			break
		}

		parts := strings.Split(apiKey, ".")
		if len(parts) != 2 {
			continue
		}

		indexKey := httpKeysIndexName(tenantBaseContext, apiKey)
		keys, err := s.cache.SmembersCtx(ctxWithTimeout, indexKey)
		if err != nil {
			lg.Debugc(ctx, "Failed to read cache key index %s: %v", indexKey, err)
			continue
		}
		if len(keys) > 0 {
			deleted, err := deleteInChunks(ctxWithTimeout, s.cache, keys)
			if err != nil {
				lg.Warnc(ctx, "Failed to delete %d cached response keys for %s: %v", len(keys), apiKey, err)
				continue
			}
			deletedCount += deleted
		}
		// 索引整体作废；失效开始后新登记的键属于失效后写入的新鲜数据
		if _, err := s.cache.DelCtx(ctxWithTimeout, indexKey); err != nil {
			lg.Debugc(ctx, "Failed to clear cache key index %s: %v", indexKey, err)
		}
	}

	// 清空所有userContext变体的用户API记录
	for _, variant := range userContextVariants {
		userApiSetKey := fmt.Sprintf("user_api:%s", variant)
		if _, err := s.cache.DelCtx(ctxWithTimeout, userApiSetKey); err != nil {
			if ctxWithTimeout.Err() == context.DeadlineExceeded {
				lg.Warnc(ctx, "Cache invalidation timeout when clearing user API records for variant: %s", variant)
				break
			} else {
				lg.Debugc(ctx, "Failed to clear user API records for variant %s: %v", variant, err)
			}
		}
	}

	lg.Infoc(ctx, "Invalidated caches for user: %s, APIs: %v, tenant: %s, deletedKeys: %d", userContext, allApiKeys, tenantBaseContext, deletedCount)
}

// generateUserContextVariants 列出同一调用方的读记录可能登记在哪些 userContext 下
// （读写两侧算出的后缀不一致，写后失效必须全部覆盖）。文法属于 CacheScoper；
// 没有安装时只有原值。
func (s *ServiceDispatcher) generateUserContextVariants(ctx *Context, userContext string) []string {
	if hk.CacheScoper == nil {
		return []string{userContext}
	}
	return hk.CacheScoper.UserContextVariants(ctx, userContext)
}

// httpKeysIndexDeleteBatch 是单条 DEL 的键数上限。索引集合会涨到十几万键
// （响应键带会话粒度时每个会话一个键，UAT 实测 lookout.Estimator 达 14.2 万，
// hotel-be#35207），全量塞进一条 DEL 会超过服务端的 multibulk 参数预算——
// Dragonfly 直接回 "invalid multibulk length"，失效永远失败、缓存键只增不减。
// 分块后每条命令都远低于预算，代价只是多几次往返。
const httpKeysIndexDeleteBatch = 500

// deleteInChunks 把 keys 分块删除，返回删除的键数；出错时返回已删掉的部分。
// 单条命令携带的参数个数受服务端 multibulk 预算约束，键数大的删除必须分块
// （hotel-be#35207：14.2 万键的 DEL 被 Dragonfly 整条拒绝）。
func deleteInChunks(ctx context.Context, cache RedisClient, keys []string) (int, error) {
	deleted := 0
	for start := 0; start < len(keys); start += httpKeysIndexDeleteBatch {
		end := start + httpKeysIndexDeleteBatch
		if end > len(keys) {
			end = len(keys)
		}
		n, err := cache.DelCtx(ctx, keys[start:end]...)
		deleted += n
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

// httpKeysIndexTTL 覆盖任何响应键的最大 TTL；每次登记都会刷新，
// 集合内成员（精确响应键）总是先于集合本身过期。
const httpKeysIndexTTL = 86400

// httpKeysIndexName 是 (tenant, API) 粒度的精确响应键索引集合名。
// 读路径写入 HTTP 响应缓存后把键登记进来，写后失效按索引 SMEMBERS+DEL，
// 不再对全库 SCAN（#31372 残留缺陷：keyspace 增长后失效在 5s 超时内永远跑不完）。
func httpKeysIndexName(tenantBaseContext, apiKey string) string {
	return fmt.Sprintf("http_keys:%s:%s", tenantBaseContext, apiKey)
}
