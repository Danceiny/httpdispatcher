package apimeta

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCacheAnnotation(t *testing.T) {
	tests := []struct {
		name        string
		annotation  string
		expected    APICacheConfig
		description string
	}{
		{
			name:       "disabled cache",
			annotation: "@cache:disabled",
			expected: APICacheConfig{
				Disabled:  true,
				TTL:       300,   // 保持默认值
				UserLevel: false, // 保持默认值
			},
			description: "禁用缓存",
		},
		{
			name:       "set TTL",
			annotation: "@cache:ttl=600",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       600,
				UserLevel: false, // 保持默认值
			},
			description: "设置TTL为600秒",
		},
		{
			name:       "user level cache",
			annotation: "@cache:userLevel",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       300,   // 保持默认值
				UserLevel: true,
			},
			description: "启用用户级缓存",
		},
		{
			name:       "combined config",
			annotation: "@cache:ttl=1200,userLevel",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       1200,
				UserLevel: true,
			},
			description: "组合配置：TTL=1200秒，用户级缓存",
		},
		{
			name:       "all options",
			annotation: "@cache:disabled,ttl=60,userLevel",
			expected: APICacheConfig{
				Disabled:  true,
				TTL:       60,
				UserLevel: true,
			},
			description: "所有选项：禁用缓存，TTL=60秒，用户级缓存",
		},
		{
			name:       "empty annotation",
			annotation: "@cache:",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       300,   // 保持默认值
				UserLevel: false, // 保持默认值
			},
			description: "空注解，保持默认值",
		},
		{
			name:       "invalid TTL",
			annotation: "@cache:ttl=invalid",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       300,   // 保持默认值（无效TTL被忽略）
				UserLevel: false, // 保持默认值
			},
			description: "无效TTL值，保持默认值",
		},
		{
			name:       "zero TTL",
			annotation: "@cache:ttl=0",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       300,   // 保持默认值（0被忽略）
				UserLevel: false, // 保持默认值
			},
			description: "TTL为0，保持默认值",
		},
		{
			name:       "spaces in annotation",
			annotation: "@cache: ttl=300 , userLevel ",
			expected: APICacheConfig{
				Disabled:  false, // 保持默认值
				TTL:       300,
				UserLevel: true,
			},
			description: "包含空格的注解",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 初始化默认配置
			config := APICacheConfig{
				Disabled:  false,
				TTL:       300,
				UserLevel: false,
			}

			// 解析注解
			parseCacheAnnotation(tt.annotation, &config)

			// 验证结果
			assert.Equal(t, tt.expected.Disabled, config.Disabled, "Disabled field mismatch")
			assert.Equal(t, tt.expected.TTL, config.TTL, "TTL field mismatch")
			assert.Equal(t, tt.expected.UserLevel, config.UserLevel, "UserLevel field mismatch")
		})
	}
}

func TestParseMethodComment_WithCacheAnnotations(t *testing.T) {
	tests := []struct {
		name     string
		comments []string
		expected APICacheConfig
	}{
		{
			name: "method with cache TTL",
			comments: []string{
				"// HotelRates 查询酒店价格",
				"// @cache:ttl=60",
			},
			expected: APICacheConfig{
				Disabled:  false,
				TTL:       60,
				UserLevel: false,
			},
		},
		{
			name: "method with user level cache",
			comments: []string{
				"// GetProfile 获取用户资料",
				"// @cache:ttl=600,userLevel",
			},
			expected: APICacheConfig{
				Disabled:  false,
				TTL:       600,
				UserLevel: true,
			},
		},
		{
			name: "method with disabled cache",
			comments: []string{
				"// GetRealTimeStatus 获取实时状态",
				"// @cache:disabled",
			},
			expected: APICacheConfig{
				Disabled:  true,
				TTL:       300, // 保持默认值
				UserLevel: false,
			},
		},
		{
			name: "method without cache annotation",
			comments: []string{
				"// SomeMethod 某个方法",
				"// @auth:required",
			},
			expected: APICacheConfig{
				Disabled:  false, // 默认值
				TTL:       300,   // 默认值
				UserLevel: false, // 默认值
			},
		},
		{
			name: "method with multiple annotations",
			comments: []string{
				"// ComplexMethod 复杂方法",
				"// @auth:required",
				"// @cache:ttl=1800",
				"// @permission:read,write",
			},
			expected: APICacheConfig{
				Disabled:  false,
				TTL:       1800,
				UserLevel: false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := ParseMethodComment(tt.comments)

			assert.Equal(t, tt.expected.Disabled, meta.CacheConfig.Disabled, "Disabled field mismatch")
			assert.Equal(t, tt.expected.TTL, meta.CacheConfig.TTL, "TTL field mismatch")
			assert.Equal(t, tt.expected.UserLevel, meta.CacheConfig.UserLevel, "UserLevel field mismatch")
		})
	}
}

func TestCacheAnnotationExamples(t *testing.T) {
	// 测试实际使用场景中的注解示例
	examples := []struct {
		scenario   string
		annotation string
		expected   APICacheConfig
	}{
		{
			scenario:   "搜索API - 短期缓存",
			annotation: "@cache:ttl=60",
			expected:   APICacheConfig{Disabled: false, TTL: 60, UserLevel: false},
		},
		{
			scenario:   "用户资料 - 用户级长期缓存",
			annotation: "@cache:ttl=600,userLevel",
			expected:   APICacheConfig{Disabled: false, TTL: 600, UserLevel: true},
		},
		{
			scenario:   "静态内容 - 长期缓存",
			annotation: "@cache:ttl=1800",
			expected:   APICacheConfig{Disabled: false, TTL: 1800, UserLevel: false},
		},
		{
			scenario:   "实时数据 - 禁用缓存",
			annotation: "@cache:disabled",
			expected:   APICacheConfig{Disabled: true, TTL: 300, UserLevel: false},
		},
	}

	for _, example := range examples {
		t.Run(example.scenario, func(t *testing.T) {
			config := APICacheConfig{
				Disabled:  false,
				TTL:       300,
				UserLevel: false,
			}

			parseCacheAnnotation(example.annotation, &config)

			assert.Equal(t, example.expected, config, "Cache config mismatch for scenario: %s", example.scenario)
		})
	}
}
