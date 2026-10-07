package httpdispatcher

import (
	"reflect"

	"github.com/Danceiny/httpdispatcher/apimeta"
	"github.com/bytedance/sonic"
)

type httpRespCacheItem struct {
	Key    string `json:"key"`
	Body   string `json:"body"`
	Header string `json:"header"`
}

// CacheConfig HTTP接口缓存配置（别名，保持向后兼容）
type CacheConfig = apimeta.GlobalCacheConfig

// APICacheStrategy 单个API的缓存策略（别名，保持向后兼容）
type APICacheStrategy = apimeta.APICacheConfig

func (s *ServiceDispatcher) checkCache(ctx *Context, headers Header, args []reflect.Value) (ck string, out interface{}) {
	if s.cache == nil {
		lg.Infoc(ctx.Request.Context(), "cache DISABLED: s.cache is nil")
		return "", nil
	}

	// 检查缓存配置
	if !s.isCacheEnabled(ctx) {
		apiKey := ctx.RouteInfo.Service + "." + ctx.RouteInfo.Method
		lg.Infoc(ctx.Request.Context(), "cache DISABLED: isCacheEnabled=false, apiKey=%s, cacheConfig.Disabled=%v", apiKey, s.cacheConfig.Disabled)
		return "", nil
	}
	if hk.CacheScoper != nil && hk.CacheScoper.SkipRead(headers) {
		lg.Infoc(ctx.Request.Context(), "cache DISABLED: the CacheScoper skips the cache read for this request")
		return "", nil
	}

	cacheKey := s.getCacheKey(ctx, headers, args)
	if cacheKey == "" {
		lg.Infoc(ctx.Request.Context(), "cache DISABLED: cacheKey is empty, argsLen=%d", len(args))
		return "", nil
	}
	cacheValue, err := s.cache.GetCtx(ctx.Request.Context(), cacheKey)
	if err != nil {
		return cacheKey, nil
	}
	briefCacheValue := func() string {
		if len(cacheValue) > 100 {
			return cacheValue[:100] + "..."
		}
		return cacheValue
	}()
	lg.Infoc(ctx.Request.Context(), "%s/%s cacheKey: %s, cacheValue: %s", ctx.RouteInfo.Service, ctx.RouteInfo.Method, cacheKey, briefCacheValue)
	if cacheValue == "" {
		return cacheKey, nil
	}

	// 解压缩缓存数据（如果是压缩格式）
	// 向后兼容：如果数据未压缩，Decompress 会直接返回原始数据
	decompressed, err := decompressString([]byte(cacheValue))
	if err != nil {
		lg.Errorc(ctx.Request.Context(), "Failed to decompress cache value for key %s: %v, trying as uncompressed", cacheKey, err)
		// 如果解压缩失败，尝试作为未压缩数据处理（向后兼容）
		decompressed = cacheValue
	}

	var cacheItem httpRespCacheItem
	err = sonic.Unmarshal([]byte(decompressed), &cacheItem)
	if err != nil {
		lg.Errorc(ctx.Request.Context(), "Failed to unmarshal cache value: %v", err)
		return cacheKey, nil
	}

	return cacheKey, cacheItem
}
