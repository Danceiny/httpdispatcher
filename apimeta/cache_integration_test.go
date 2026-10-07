package apimeta

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConfigureCacheForMethod(t *testing.T) {
	tests := []struct {
		name              string
		methodName        string
		comments          []string
		expectedDisabled  bool
		expectedTTL       int
		expectedUserLevel bool
		description       string
	}{
		{
			name:              "Read operation without cache annotation",
			methodName:        "GetUser",
			comments:          []string{"// GetUser 获取用户信息"},
			expectedDisabled:  false,
			expectedTTL:       300,
			expectedUserLevel: false,
			description:       "读操作默认启用缓存",
		},
		{
			name:              "Write operation without cache annotation",
			methodName:        "CreateUser",
			comments:          []string{"// CreateUser 创建用户"},
			expectedDisabled:  true, // 自动禁用
			expectedTTL:       300,
			expectedUserLevel: false,
			description:       "写操作自动禁用缓存",
		},
		{
			name:       "Write operation with explicit cache annotation",
			methodName: "UpdateUser",
			comments: []string{
				"// UpdateUser 更新用户信息",
				"// @cache:ttl=60",
			},
			expectedDisabled:  false, // 显式注解覆盖自动检测
			expectedTTL:       60,
			expectedUserLevel: false,
			description:       "写操作的显式缓存注解优先于自动检测",
		},
		{
			name:       "Write operation with disabled cache annotation",
			methodName: "DeleteUser",
			comments: []string{
				"// DeleteUser 删除用户",
				"// @cache:disabled",
			},
			expectedDisabled:  true,
			expectedTTL:       300,
			expectedUserLevel: false,
			description:       "写操作显式禁用缓存",
		},
		{
			name:       "Read operation with cache annotation",
			methodName: "GetProfile",
			comments: []string{
				"// GetProfile 获取用户资料",
				"// @cache:ttl=600,userLevel",
			},
			expectedDisabled:  false,
			expectedTTL:       600,
			expectedUserLevel: true,
			description:       "读操作的缓存注解正常生效",
		},
		{
			name:              "Book operation without cache annotation",
			methodName:        "BookHotel",
			comments:          []string{"// BookHotel 预订酒店"},
			expectedDisabled:  true, // 自动禁用
			expectedTTL:       300,
			expectedUserLevel: false,
			description:       "预订操作自动禁用缓存",
		},
		{
			name:       "Process operation with explicit cache",
			methodName: "ProcessPayment",
			comments: []string{
				"// ProcessPayment 处理支付",
				"// @cache:ttl=30",
			},
			expectedDisabled:  false, // 显式注解覆盖
			expectedTTL:       30,
			expectedUserLevel: false,
			description:       "处理操作的显式缓存注解生效",
		},
		{
			name:       "Mixed annotations with write operation",
			methodName: "SubmitOrder",
			comments: []string{
				"// SubmitOrder 提交订单",
				"// @auth:required",
				"// @cache:ttl=120,userLevel",
				"// @permission:order.create",
			},
			expectedDisabled:  false, // 有显式缓存注解
			expectedTTL:       120,
			expectedUserLevel: true,
			description:       "写操作中的混合注解，缓存注解优先",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 创建方法元数据
			meta := &MethodMeta{
				MethodName: tt.methodName,
				CacheConfig: APICacheConfig{
					Disabled:  false, // 默认启用
					TTL:       300,   // 默认TTL
					UserLevel: false, // 默认租户级
				},
			}

			// 先解析注解
			parsedMeta := ParseMethodComment(tt.comments)
			meta.CacheConfig = parsedMeta.CacheConfig

			// 然后应用完整的缓存配置
			ConfigureCacheForMethod(meta, tt.comments)

			// 验证结果
			assert.Equal(t, tt.expectedDisabled, meta.CacheConfig.Disabled, "Disabled field mismatch: %s", tt.description)
			assert.Equal(t, tt.expectedTTL, meta.CacheConfig.TTL, "TTL field mismatch: %s", tt.description)
			assert.Equal(t, tt.expectedUserLevel, meta.CacheConfig.UserLevel, "UserLevel field mismatch: %s", tt.description)
		})
	}
}

func TestConfigureCacheForMethod_EdgeCases(t *testing.T) {
	tests := []struct {
		name             string
		methodName       string
		comments         []string
		expectedDisabled bool
		description      string
	}{
		{
			name:             "Empty method name",
			methodName:       "",
			comments:         []string{"// Some method"},
			expectedDisabled: false,
			description:      "空方法名不应触发写操作检测",
		},
		{
			name:             "Method name with Create but not prefix",
			methodName:       "GetCreateTime",
			comments:         []string{"// GetCreateTime 获取创建时间"},
			expectedDisabled: false,
			description:      "包含Create但不是前缀的方法名不应被识别为写操作",
		},
		{
			name:       "Write operation with empty cache annotation",
			methodName: "CreateData",
			comments: []string{
				"// CreateData 创建数据",
				"// @cache:",
			},
			expectedDisabled: false, // 有显式注解（即使是空的）
			description:      "空的缓存注解也算显式注解",
		},
		{
			name:       "Write operation with multiple cache annotations",
			methodName: "UpdateRecord",
			comments: []string{
				"// UpdateRecord 更新记录",
				"// @cache:ttl=60",
				"// @cache:userLevel",
			},
			expectedDisabled: false,
			description:      "多个缓存注解，有显式注解就不自动禁用",
		},
		{
			name:             "Case sensitive write operation",
			methodName:       "createUser", // 小写开头
			comments:         []string{"// createUser 创建用户"},
			expectedDisabled: false,
			description:      "小写开头的方法名不应被识别为写操作",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &MethodMeta{
				MethodName: tt.methodName,
				CacheConfig: APICacheConfig{
					Disabled:  false,
					TTL:       300,
					UserLevel: false,
				},
			}

			// 先解析注解
			parsedMeta := ParseMethodComment(tt.comments)
			meta.CacheConfig = parsedMeta.CacheConfig

			// 应用完整的缓存配置
			ConfigureCacheForMethod(meta, tt.comments)

			assert.Equal(t, tt.expectedDisabled, meta.CacheConfig.Disabled, tt.description)
		})
	}
}

func TestConfigureCacheForMethod_BusinessScenarios(t *testing.T) {
	// 测试实际业务场景
	scenarios := []struct {
		service     string
		method      string
		comments    []string
		shouldCache bool
		description string
	}{
		{
			service:     "user",
			method:      "CreateUser",
			comments:    []string{"// CreateUser 创建用户"},
			shouldCache: false,
			description: "用户创建操作应禁用缓存",
		},
		{
			service:     "user",
			method:      "GetUser",
			comments:    []string{"// GetUser 获取用户信息"},
			shouldCache: true,
			description: "用户查询操作应启用缓存",
		},
		{
			service:     "booking",
			method:      "BookHotel",
			comments:    []string{"// BookHotel 预订酒店"},
			shouldCache: false,
			description: "酒店预订操作应禁用缓存",
		},
		{
			service: "search",
			method:  "SearchHotels",
			comments: []string{
				"// SearchHotels 搜索酒店",
				"// @cache:ttl=60",
			},
			shouldCache: true,
			description: "酒店搜索操作应启用缓存",
		},
		{
			service:     "payment",
			method:      "ProcessPayment",
			comments:    []string{"// ProcessPayment 处理支付"},
			shouldCache: false,
			description: "支付处理操作应禁用缓存",
		},
		{
			service: "content",
			method:  "GetHotelDetail",
			comments: []string{
				"// GetHotelDetail 获取酒店详情",
				"// @cache:ttl=1800",
			},
			shouldCache: true,
			description: "酒店详情查询应启用长期缓存",
		},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.service+"."+scenario.method, func(t *testing.T) {
			meta := &MethodMeta{
				ServiceName: scenario.service,
				MethodName:  scenario.method,
				CacheConfig: APICacheConfig{
					Disabled:  false,
					TTL:       300,
					UserLevel: false,
				},
			}

			// 先解析注解
			parsedMeta := ParseMethodComment(scenario.comments)
			meta.CacheConfig = parsedMeta.CacheConfig

			// 应用完整的缓存配置
			ConfigureCacheForMethod(meta, scenario.comments)

			cacheEnabled := !meta.CacheConfig.Disabled
			assert.Equal(t, scenario.shouldCache, cacheEnabled, scenario.description)
		})
	}
}
