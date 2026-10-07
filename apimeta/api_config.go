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

// 写操作接口前缀列表
var WriteOperationPrefixes = []string{
	"Create", "Add", "Insert", "New",
	"Update", "Upsert", "Modify", "Edit", "Change", "Set", "Reset",
	"Delete", "Remove", "Drop", "Clear", "Del",
	"Book", "Reserve", "Confirm", "Cancel",
	"Save", "Store", "Write", "Put", "Post",
	"Send", "Submit", "Process", "Execute",
	"Import", "Export", "Upload", "Download",
	"Login", "Logout", "Register", "Activate", "Invite",
	"Lock", "Unlock", "Enable", "Disable",
	"Start", "Stop", "Pause", "Resume",
	"Approve", "Reject", "Accept", "Decline",
}

// IsWriteOperation 判断方法名是否为写操作
func IsWriteOperation(methodName string) bool {
	for _, prefix := range WriteOperationPrefixes {
		if strings.HasPrefix(methodName, prefix) {
			return true
		}
	}
	return false
}

// GetOperationType 获取操作类型（高性能版本）
// 优先使用显式注解，回退到命名约定检测
func GetOperationType(meta *MethodMeta) string {
	// 1. 优先使用显式注解
	if meta.OperationType != "" {
		return meta.OperationType
	}

	// 2. 回退到命名约定检测（保持向后兼容）
	return guessOperationType(meta.MethodName)
}

// guessOperationType 优化的操作类型猜测函数
func guessOperationType(methodName string) string {
	// 检查方法名是否以写操作前缀开头
	for _, prefix := range WriteOperationPrefixes {
		if strings.HasPrefix(methodName, prefix) {
			return "write"
		}
	}

	// 默认认为是读操作
	return "read"
}
