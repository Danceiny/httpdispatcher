package httpdispatcher

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cast"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// readScope 是这次读请求的 userContext。它的响应存进缓存时，照它登记索引和接口名，写操作才清得到。
// 返回空串：没有写操作会来清这条响应（不是读操作，或是匿名、按 IP 隔离等没有 tenant 维度的读），不用登记。
func (s *ServiceDispatcher) readScope(ctx *Context) string {
	userContext := s.getUserContextForCache(ctx)
	if apimeta.GetOperationType(ctx.Metadata) != "read" || extractTenantBaseContextFromUserContext(userContext) == "" {
		return ""
	}
	return userContext
}

// readRegisterKey 是 userContext“读过哪些接口”的登记（SET，成员是“服务.方法”）的键。
func readRegisterKey(userContext string) string { return "user_api:" + userContext }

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
	userApiSetKeys := make([]string, 0, len(userContextVariants))
	for _, variant := range userContextVariants {
		userApiSetKeys = append(userApiSetKeys, readRegisterKey(variant))
	}
	for i, variant := range userContextVariants {
		apiKeys, err := s.cache.SmembersCtx(ctxWithTimeout, userApiSetKeys[i])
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
	// 读路径会把每个精确响应键登记进 `http_keys_expiry:<tenantBase>:<svc>.<method>`
	// 有序索引（见 storeHTTPResponseScript），这里读出来分块删掉，O(待删键数)。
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
		keys, err := s.cache.ZrangeCtx(ctxWithTimeout, indexKey, 0, -1)
		if err != nil {
			lg.Debugc(ctx, "Failed to read cache key index %s: %v", indexKey, err)
			continue
		}
		deleted, err := clearReadAPI(ctxWithTimeout, s.cache, apiKey, indexKey, userApiSetKeys, keys)
		deletedCount += deleted
		if err != nil {
			// 没删到的响应还留着索引和名字，下一次写操作接着清
			lg.Warnc(ctx, "Failed to delete %d cached response keys for %s: %v", len(keys), apiKey, err)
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

// httpKeysIndexDeleteBatch 是一次删除的键数上限。索引集合会涨到十几万键
// （响应键带会话粒度时每个会话一个键，UAT 实测 lookout.Estimator 达 14.2 万，
// hotel-be#35207），全量塞进一条命令会超过服务端的 multibulk 参数预算——
// Dragonfly 直接回 "invalid multibulk length"，失效永远失败、缓存键只增不减。
// 分块后每条命令都远低于预算，代价只是多几次往返。
const httpKeysIndexDeleteBatch = 500

// clearReadAPIScript 清一个读接口的一批响应。KEYS[1] 是它的索引，接着 ARGV[2] 份是记着接口名
// （ARGV[1]）的登记，其余是要删的响应键。三件事在一步里做完（hotel-be#36849）：
//   - 响应和它的索引条目一起删，只删读到的这一批，不整个删索引。读完索引之后登记的响应还在用，
//     它的条目要留给下一次写操作。先删响应再去条目：脚本中途出错不会撤回前面做过的，
//     多留一条没有响应的条目没有害处，反过来就会留下没人清得到的响应；
//   - 索引空了才去掉接口名。清理期间又有响应写进来，名字就得留着，否则下一次写操作找不到它。
const clearReadAPIScript = `
local first = 2 + tonumber(ARGV[2])
local deleted = 0
if #KEYS >= first then
  deleted = redis.call('DEL', unpack(KEYS, first))
  redis.call('ZREM', KEYS[1], unpack(KEYS, first))
end
if redis.call('EXISTS', KEYS[1]) == 0 then
  for i = 2, first - 1 do redis.call('SREM', KEYS[i], ARGV[1]) end
end
return deleted
`

// clearReadAPI 分块删除 apiKey 的响应 keys，返回删除的响应数；出错时返回已删掉的部分。
// keys 为空也要走一次：响应都到期了，名字该去掉。
func clearReadAPI(ctx context.Context, cache RedisClient, apiKey, indexKey string, userApiSetKeys, keys []string) (int, error) {
	registers := append([]string{indexKey}, userApiSetKeys...)
	deleted := 0
	for {
		batch := keys[:min(httpKeysIndexDeleteBatch, len(keys))]
		n, err := cache.EvalCtx(ctx, clearReadAPIScript, slices.Concat(registers, batch), apiKey, len(userApiSetKeys))
		if err != nil {
			return deleted, err
		}
		deleted += cast.ToInt(n)
		if keys = keys[len(batch):]; len(keys) == 0 {
			return deleted, nil
		}
	}
}

// httpKeysIndexTTL is the legacy plain-set retention, kept for facade bridge
// compatibility. The expiry index now lives only until its longest answer.
const httpKeysIndexTTL = 86400

// httpKeysIndexName uses a new namespace because the old http_keys keys hold
// plain sets. We do not read old sets: during a rollout, responses cached by an
// old process can remain stale for at most five more minutes (their own TTL).
func httpKeysIndexName(tenantBaseContext, apiKey string) string {
	return fmt.Sprintf("http_keys_expiry:%s:%s", tenantBaseContext, apiKey)
}
