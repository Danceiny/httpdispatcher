package httpdispatcher

import (
	"errors"
	"fmt"

	"github.com/Danceiny/sentinel-golang/api"
	"github.com/Danceiny/sentinel-golang/core/base"
	"github.com/Danceiny/sentinel-golang/core/flow"
)

// errSentinelBlocked is the failure for a request the sentinel gateway refuses:
// the host's rate-limit error. With no message of its own, a kit returns its one
// shared value for the kind, so callers can compare it by identity as they could
// ErrSentinelBlocked.
func errSentinelBlocked() error { return raise(KindRateLimit, "") }

const (
	ResourceNameDefault = "DEFAULT"
)

// sentinelAPIGatewayMiddleware 实现 Sentinel 限流逻辑 (无需修改)
func (s *ServiceDispatcher) sentinelAPIGatewayMiddleware(next HandlerFunc) HandlerFunc {
	return func(c *Context) error {
		// 压测请求 bypass Sentinel 限流（必须来源可信，见 hotel-be#21504 问题 1）
		if s.loadTestBypass.allowLoadTestBypass(c.Request.Header.Get("X-Load-Test"), c.Request.RemoteAddr) {
			return next(c)
		}

		resourceName := c.Request.URL.Path
		if !flow.HasRule(resourceName) {
			resourceName = ResourceNameDefault
		}
		entry, err := api.Entry(resourceName, api.WithResourceType(base.ResTypeAPIGateway), api.WithTrafficType(base.Inbound))
		if err != nil {
			var blockError *base.BlockError
			if errors.As(err, &blockError) {
				lg.Warnc(c.Request.Context(), "Sentinel blocked request for resource: %s, type: %s", resourceName, blockError.BlockType().String())
				return errSentinelBlocked()
			} else {
				lg.Errorc(c.Request.Context(), "Sentinel entry error: %v", err)
				return fmt.Errorf("sentinel internal error: %w", err)
			}
		}
		defer entry.Exit()

		return next(c)
	}
}

// sentinelWebMiddleware 原有的 Sentinel Web 中间件，保持流控功能
func (s *ServiceDispatcher) sentinelWebMiddleware(next HandlerFunc) HandlerFunc {
	return func(c *Context) error {
		// 压测请求 bypass Sentinel 限流（必须来源可信，见 hotel-be#21504 问题 1）
		if s.loadTestBypass.allowLoadTestBypass(c.Request.Header.Get("X-Load-Test"), c.Request.RemoteAddr) {
			return next(c)
		}

		// 本次请求这位调用方要过哪些流控规则，由宿主的 PrincipalOps 决定
		// （匿名调用方没有）；没有规则的名字会被下面跳过。
		flowResourceNames := callerRateLimitResources(c)

		// 检查流控限制
		var flowEntries []*base.SentinelEntry
		for _, resourceName := range flowResourceNames {
			if !flow.HasRule(resourceName) {
				continue
			}
			entry, err := api.Entry(resourceName, api.WithResourceType(base.ResTypeWeb), api.WithTrafficType(base.Inbound))
			if err != nil {
				// 释放已获取的流控资源
				for _, e := range flowEntries {
					e.Exit()
				}

				var blockError *base.BlockError
				if errors.As(err, &blockError) {
					lg.Warnc(c.Request.Context(), "Sentinel blocked request for resource: %s, type: %s", resourceName, blockError.BlockType().String())
					s.addQuotaHeaders(c, resourceName, true)
					return errSentinelBlocked()
				} else {
					lg.Errorc(c.Request.Context(), "Sentinel entry error: %v", err)
					return fmt.Errorf("sentinel internal error: %w", err)
				}
			}
			flowEntries = append(flowEntries, entry)
		}

		// 确保在函数退出时释放所有资源
		defer func() {
			for _, entry := range flowEntries {
				entry.Exit()
			}
		}()

		return next(c)
	}
}

// addQuotaHeaders 添加配额相关的响应头信息
func (s *ServiceDispatcher) addQuotaHeaders(c *Context, resourceName string, isBlocked bool) {
	rules := flow.GetRulesOfResource(resourceName)
	for _, rule := range rules {
		if rule.Resource == resourceName {
			// 添加配额限制信息
			c.Response.Header().Set("X-Quota-Limit", fmt.Sprintf("%.0f", rule.Threshold))
			c.Response.Header().Set("X-Quota-Window", fmt.Sprintf("%d", rule.StatIntervalInMs/1000))
			c.Response.Header().Set("X-Quota-Resource", resourceName)

			if isBlocked {
				c.Response.Header().Set("X-Quota-Blocked", "true")
				c.Response.Header().Set("X-Quota-Retry-After", fmt.Sprintf("%d", rule.StatIntervalInMs/1000))
			} else {
				c.Response.Header().Set("X-Quota-Blocked", "false")
			}
			break
		}
	}
}
