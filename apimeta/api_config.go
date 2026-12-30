package apimeta

import (
	"strings"
)

// APICacheConfig API级别的缓存配置（用于注解驱动）
type APICacheConfig struct {
	// 是否禁用缓存
	Disabled bool `json:"disabled"`
	// TTL（秒）
	TTL int `json:"ttl"`
	// 是否需要用户级隔离
	UserLevel bool `json:"userLevel"`
}

// GlobalCacheConfig 全局缓存配置
type GlobalCacheConfig struct {
	// 全局缓存开关
	Disabled bool `json:"disabled"`
	// 默认TTL（秒）
	DefaultTTL int `json:"defaultTTL"`
	// API级别的缓存策略
	APIStrategies map[string]APICacheConfig `json:"apiStrategies"`
}

// CacheConfig 兼容性别名（保持向后兼容）
type CacheConfig = APICacheConfig

// readOperationPrefixes 是一眼能认出是读操作的方法名前缀。
var readOperationPrefixes = []string{"Get", "List", "Query", "Search", "Find", "Count"}

// IsWriteOperation 判断方法名是否要当作写操作：认不出是读操作的都算。
// 把写操作认成读操作，重复的请求会拿到上一次的响应而没有执行，调用方读过的缓存也不会清
// （hotel-be#36849，有 87 个接口这样）。反过来只是少用、多清一次缓存，
// 名字不常见的读操作写一行 @operation: read 就能免掉。
func IsWriteOperation(methodName string) bool {
	for _, prefix := range readOperationPrefixes {
		if strings.HasPrefix(methodName, prefix) {
			return false
		}
	}
	return methodName != ""
}

// GetOperationType 获取操作类型：优先使用注解（见 ConfigureCacheForMethod），没有才看方法名。
func GetOperationType(meta *MethodMeta) string {
	if meta.OperationType != "" {
		return meta.OperationType
	}
	if IsWriteOperation(meta.MethodName) {
		return "write"
	}
	return "read"
}
