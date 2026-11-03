package httpdispatcher

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cast"

	"github.com/bytedance/sonic"
)

// This file is the response cache's read and write side of the response writer:
// replaying a cached JSON body with its headers, writing a fresh response back
// under the cache key chosen by getCacheKey, registering that key in the
// invalidation index, and the size-bounded log fields used around both.
// Rendering a response (envelopes, headers, errors, streaming) stays in
// service_dispatcher_response.go.

func (c *Context) writeCachedJSONResponse() (bool, error) {
	if !c.responseCacheHit {
		return false, nil
	}
	v := c.Output.(httpRespCacheItem)
	if v.Body == "" {
		return false, nil
	}
	// An entry cached before this ResponseBody hook ran (an older release, or
	// another pod mid-rollout) is filtered on the way out as well.
	bs := filterResponseBody([]byte(v.Body))
	body := string(bs)
	lg.Infoc(c.Request.Context(), "write response cache body: bodyBytes=%d, bodySha256=%s", len(body), bodyDigestForLog(body))
	c.applyCachedJSONHeaders(v)
	c.applyCacheHitHeaders(v.Key)

	if c.Recorder != nil {
		c.Recorder.SetOutput(http.StatusOK, body, int64(len(body)))
		c.Recorder.SetOutputHeader(c.Response.Header())
	}

	c.Response.WriteHeader(http.StatusOK)
	_, err := c.Response.Write(bs)
	if err != nil {
		lg.Errorc(c.Request.Context(), "failed to write response cache body: %v", err)
		return true, err
	}

	lg.Infoc(c.Request.Context(), "cache response completed successfully, body length: %d", len(body))
	return true, nil
}

func (c *Context) applyCachedJSONHeaders(v httpRespCacheItem) {
	if v.Header == "" {
		c.Response.Header().Set(headerContentType, jsonContentType)
		return
	}
	var headers map[string][]string
	if err := sonic.UnmarshalString(v.Header, &headers); err != nil {
		// 原文和 sonic 的错误都不打：头里可能有 Set-Cookie，sonic 的语法错误又把出错位置
		// 附近的源码带在消息里（见 jsonParseReasonForLog），这一行是 ERROR，会送进 Sentry。
		lg.Errorc(c.Request.Context(), "failed to unmarshal response cache header: reason=%s, headerBytes=%d",
			jsonParseReasonForLog(v.Header), len(v.Header))
		c.Response.Header().Set(headerContentType, jsonContentType)
		return
	}
	lg.Infoc(c.Request.Context(), "write response cache header: headerKeys=%s", headerKeysForLog(headers))
	for k, values := range headers {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") || strings.ToLower(k) == "content-type" {
			continue
		}
		for _, vv := range values {
			if vv != "" {
				c.Response.Header().Add(k, vv)
			}
		}
	}
	c.Response.Header().Set(headerContentType, jsonContentType)
}

func (c *Context) applyCacheHitHeaders(key string) {
	c.Response.Header().Set("X-Cache-Key", key)
	c.Response.Header().Set("X-Cache-Status", "HIT")
	c.Response.Header().Set("Instance-Name", hostFns.Hostname())
	c.Response.Header().Set("Trace-Id", resolveResponseTraceID(c))
	endTime := c.End
	if endTime.IsZero() {
		endTime = time.Now()
	}
	if c.Start.IsZero() {
		c.Start = endTime
	}
	c.Response.Header().Set("Server-Cost-Milliseconds", cast.ToString(endTime.Sub(c.Start).Milliseconds()))
	lg.Infoc(c.Request.Context(), "cache HIT: X-Cache-Key=%s", key)
}

func (c *Context) writeHTTPResponseCache(bs []byte, disableWriteCache bool) {
	if hk.CacheScoper != nil && hk.CacheScoper.SkipWrite(c.InputHeaders) {
		lg.Infoc(c.Request.Context(), "skipping cache write: the CacheScoper skips the cache write for this request")
		return
	}
	if disableWriteCache || c.cacheWriter == nil || c.cacheKey == "" || c.responseCacheHit {
		return
	}
	responseBody := string(bs)
	responseHeaders := jsonString(c.Response.Header())

	var jsonCheck interface{}
	if err := sonic.UnmarshalString(responseBody, &jsonCheck); err != nil {
		lg.Errorc(c.Request.Context(),
			"response body is not valid JSON, skipping cache write: reason=%s, bodyBytes=%d, bodySha256=%s",
			jsonParseReasonForLog(responseBody), len(responseBody), bodyDigestForLog(responseBody))
		return
	}

	cacheData := jsonString(httpRespCacheItem{
		Body:   responseBody,
		Header: responseHeaders,
		Key:    c.cacheKey,
	})
	compressed := compressString(cacheData)
	if isCompressed(compressed) {
		originalSize := len(cacheData)
		compressedSize := len(compressed)
		ratio := float64(compressedSize) / float64(originalSize) * 100
		lg.Infoc(c.Request.Context(), "HTTP cache compressed: key=%s, original=%d bytes, compressed=%d bytes, ratio=%.1f%%",
			c.cacheKey, originalSize, compressedSize, ratio)
	}

	compressedStr := string(compressed)
	lg.Infoc(c.Request.Context(), "writing cache data: key=%s, bodyBytes=%d, bodySha256=%s, headerKeys=%s",
		c.cacheKey, len(responseBody), bodyDigestForLog(responseBody), headerKeysForLog(c.Response.Header()))
	if err := c.cacheWriter.SetexCtx(c.Request.Context(), c.cacheKey, compressedStr, c.cacheTTL); err != nil {
		lg.Warnc(c.Request.Context(), "write HTTP response cache failed: key=%s, ttl=%d, err=%v", c.cacheKey, c.cacheTTL, err)
		return
	}
	c.registerHTTPResponseCacheKey()
}

// registerHTTPResponseCacheKey 把刚写入的精确响应键登记进 (tenant, API) 索引集合，
// 供写后失效 O(精确键数) 删除，替代全库 SCAN（#31372 残留缺陷）。
// 顺序必须是 SETEX 之后登记：失效若在 SMEMBERS 后未见到本键，该键最多陈旧到自身
// TTL（毫秒级窗口）；反之先登记后写入会让失效删不到尚未落盘的键并留下索引残留。
func (c *Context) registerHTTPResponseCacheKey() {
	tenantBaseContext := extractTenantBaseContextFromUserContext(c.cacheKey)
	if tenantBaseContext == "" {
		return // 无 tenant 维度（如匿名/IP 隔离键）：与失效引擎的作用域一致，不登记
	}
	apiKey := c.RouteInfo.Service + "." + c.RouteInfo.Method
	indexKey := httpKeysIndexName(tenantBaseContext, apiKey)
	redisCtx := c.Request.Context()
	if _, err := c.cacheWriter.SaddCtx(redisCtx, indexKey, c.cacheKey); err != nil {
		lg.Warnc(redisCtx, "failed to register cache key %s in index %s: %v", c.cacheKey, indexKey, err)
		return
	}
	if err := c.cacheWriter.ExpireCtx(redisCtx, indexKey, httpKeysIndexTTL); err != nil {
		lg.Warnc(redisCtx, "failed to set TTL on cache key index %s: %v", indexKey, err)
	}
}

// cache log payload bounds. Response bodies and header values reach the log
// stream for every @cache endpoint, so only their shape is logged, never their
// content:
//   - a body in an INFO line leaks whatever that endpoint returns (search
//     results today, credentials/PII the moment another endpoint becomes
//     cacheable);
//   - the response header map JSON can carry Set-Cookie;
//   - the non-JSON branch logs at ERROR, which is shipped to Sentry/GitHub
//     (common/log/helper_sentry.go: only Error/Fatal are reported), so a
//     payload there can leave the host entirely.
//
// The key stays in the line, so the stored value can still be fetched from the
// cache when a body is genuinely needed; length + digest make bodies
// comparable without disclosing them. A bounded preview was the middle ground
// until hotel-be#34987: a preview is still body content on disk, and UAT
// counted ~5600 such lines a day.
func bodyDigestForLog(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])[:12]
}

// headerKeysForLog lists header names only: values may hold cookies or tokens.
func headerKeysForLog(header http.Header) string {
	if len(header) == 0 {
		return ""
	}
	keys := make([]string, 0, len(header))
	for key := range header {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
