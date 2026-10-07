package httpdispatcher

// isCacheEnabled 检查是否启用缓存
func (s *ServiceDispatcher) isCacheEnabled(ctx *Context) bool {
	// 全局缓存开关
	if s.cacheConfig.Disabled {
		return false
	}

	// 优先使用方法级别的缓存配置（包含写操作自动检测的结果）
	if ctx.Metadata != nil {
		return !ctx.Metadata.CacheConfig.Disabled
	}

	// 检查API级别的缓存策略（向后兼容）
	apiKey := ctx.RouteInfo.Service + "." + ctx.RouteInfo.Method
	if strategy, exists := s.cacheConfig.APIStrategies[apiKey]; exists {
		return !strategy.Disabled
	}

	// 默认启用缓存
	return true
}

// getCacheTTL 获取缓存TTL
func (s *ServiceDispatcher) getCacheTTL(ctx *Context) int {
	// 优先使用方法级别的TTL配置
	if ctx.Metadata != nil && ctx.Metadata.CacheConfig.TTL > 0 {
		return ctx.Metadata.CacheConfig.TTL
	}

	// 检查API级别的TTL配置（向后兼容）
	apiKey := ctx.RouteInfo.Service + "." + ctx.RouteInfo.Method
	if strategy, exists := s.cacheConfig.APIStrategies[apiKey]; exists && strategy.TTL > 0 {
		return strategy.TTL
	}

	// 使用默认TTL
	if s.cacheConfig.DefaultTTL > 0 {
		return s.cacheConfig.DefaultTTL
	}

	return 10 // 默认10秒
}
