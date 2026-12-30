package httpdispatcher

import (
	"context"
	"crypto/md5"
	"fmt"
	"reflect"

	"github.com/bytedance/sonic"
)

// getCacheKey 生成精准的缓存键，用于HTTP接口缓存
func (s *ServiceDispatcher) getCacheKey(ctx *Context, headers Header, args []reflect.Value) string {
	if len(args) < 2 {
		lg.Infoc(ctx.Context(), "getCacheKey: args len=%d < 2, service=%s", len(args), ctx.RouteInfo.Service)
		return ""
	}

	// 1. 基础路由信息
	service := ctx.RouteInfo.Service
	method := ctx.RouteInfo.Method

	// 2. 请求参数哈希
	req := args[1]
	reqHash, err := s.generateRequestHash(ctx.Context(), req)
	if err != nil {
		lg.Infoc(ctx.Context(), "getCacheKey: generateRequestHash failed, service=%s, method=%s, err=%v", service, method, err)
		return ""
	}

	// 3. 关键头信息哈希（排除不影响缓存的字段），这一段由 CacheScoper 给出
	headerHash := ""
	if hk.CacheScoper != nil {
		headerHash = hk.CacheScoper.HeaderContext(headers)
	}

	// 4. 用户/租户隔离信息
	userContext := s.getUserContextForCache(ctx)
	if userContext == "" {
		// 没有安装 CacheScoper：无法保证两个调用方不共享同一条缓存，不缓存。
		return ""
	}

	// 5. 私有字段可见性隔离信息
	visibilityContext := ctx.privateFieldVisibilityCacheContext()

	// 6. 特殊处理：对于认证相关接口（如 ticket），按 IP 隔离缓存
	// 这样可以避免共享测试账号的不同 IP 用户共享同一个 token 缓存
	ipContext := ""
	if s.shouldCacheByIP(service, method) {
		clientIP := s.getClientIP(ctx.Request)
		ipContext = ":" + clientIP
	}

	// 7. 组合缓存键
	cacheKey := fmt.Sprintf("http:%s:%s:%s:%s:%s:%s%s",
		service, method, reqHash, headerHash, userContext, visibilityContext, ipContext)

	return cacheKey
}

// getUserContextForCache 返回缓存键里隔离调用方的那一段。作用域的文法属于
// CacheScoper；没有安装时返回 ""，调用方据此不缓存、不登记、不失效，因为没有
// scoper 就无法保证两个调用方不共享同一条缓存。
func (s *ServiceDispatcher) getUserContextForCache(ctx *Context) string {
	if hk.CacheScoper == nil {
		return ""
	}
	return hk.CacheScoper.UserContext(ctx, s.needsUserLevelCache(ctx))
}

// needsUserLevelCache 判断是否需要用户级缓存
func (s *ServiceDispatcher) needsUserLevelCache(ctx *Context) bool {
	// 优先使用方法级别的用户级缓存配置
	// 如果注解中有 @cache: userLevel，则 ctx.Metadata.CacheConfig.UserLevel 应该为 true
	if ctx.Metadata != nil {
		userLevel := ctx.Metadata.CacheConfig.UserLevel
		// 如果 UserLevel 为 false，检查全局配置（向后兼容）
		if !userLevel {
			apiKey := ctx.RouteInfo.Service + "." + ctx.RouteInfo.Method
			if s.cacheConfig.APIStrategies != nil {
				if strategy, exists := s.cacheConfig.APIStrategies[apiKey]; exists {
					return strategy.UserLevel
				}
			}
			// 默认的用户级缓存API列表
			userLevelAPIs := map[string]bool{
				"user.GetUser": true,
			}
			return userLevelAPIs[apiKey]
		}
		return userLevel
	}

	// ctx.Metadata == nil 的情况（不应该发生，但为了安全处理）
	apiKey := ctx.RouteInfo.Service + "." + ctx.RouteInfo.Method

	// 检查全局配置（向后兼容）
	if s.cacheConfig.APIStrategies != nil {
		if strategy, exists := s.cacheConfig.APIStrategies[apiKey]; exists {
			return strategy.UserLevel
		}
	}

	// 默认的用户级缓存API列表
	userLevelAPIs := map[string]bool{
		"user.GetUser": true,
	}

	return userLevelAPIs[apiKey]
}

// shouldCacheByIP 判断是否需要按 IP 隔离缓存
func (s *ServiceDispatcher) shouldCacheByIP(service, method string) bool {
	if hostFns.Production() {
		return false
	}
	// 对于认证相关接口，需要按 IP 隔离
	// 这样可以避免共享测试账号被不同 IP 的用户使用时，缓存相互干扰
	if service == "auth" && (method == "Ticket" || method == "Login") {
		return true
	}
	return false
}

// generateRequestHash 生成请求参数的哈希值
func (s *ServiceDispatcher) generateRequestHash(ctx context.Context, req reflect.Value) (string, error) {
	// 哈希的是 CacheScoper 给出的请求副本：宿主拿掉每次请求都会变的动态字段
	// （如 ClientRequestTimestamp），避免它们击穿缓存。没有 CacheScoper 时不缓存，
	// 这里的哈希不会被用到。
	var reqCopy interface{} = req.Interface()
	if hk.CacheScoper != nil {
		reqCopy = hk.CacheScoper.KeyedRequest(req)
	}

	data, err := sonic.Marshal(reqCopy)
	if err != nil {
		lg.Infoc(ctx, "generateRequestHash ERROR: sonic.Marshal failed, req type=%T, err=%v", req.Interface(), err)
		return "", err
	}

	// 使用MD5生成真正的哈希值，确保分页参数等不同请求产生不同的哈希
	hash := md5.Sum(data)
	out := fmt.Sprintf("%x", hash[:])

	// 调试日志：只打印请求体的长度与哈希，不回显请求体本身
	//
	// 请求体是业务原文：里面有邮件正文的一次性验证码与重置令牌、有操作者身份。
	// 它落进日志等于凭据进了长期留存的磁盘，而这行日志对排障的价值只在「多长」
	// 与「哈希是多少」——service、序列化长度与哈希值都留着，足以把这条日志和
	// 同一个请求对上。
	lg.Infoc(ctx, ">>> generateRequestHash: service=%s, serialized_len=%d, hash=%s",
		ctx.Value("service"), len(data), out)

	return out, nil
}
