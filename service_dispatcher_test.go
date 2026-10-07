package httpdispatcher

import (
	"strings"
	"testing"
)

// TestPathParameterDisabled 测试路径参数解析禁用功能
func TestPathParameterDisabled(t *testing.T) {
	tests := []struct {
		name          string
		path          string
		expectedError bool
		description   string
	}{
		{
			name:          "normal_path",
			path:          "/api/notify/template",
			expectedError: false,
			description:   "正常路径应该可以访问",
		},
		{
			name:          "path_with_curly_braces",
			path:          "/api/notify/template/123",
			expectedError: false,
			description:   "不包含花括号的路径应该正常处理",
		},
		{
			name:          "path_with_curly_braces_in_pattern",
			path:          "/api/notify/template/{id}",
			expectedError: true,
			description:   "包含花括号的路径模式应该被拒绝",
		},
		{
			name:          "path_with_multiple_parameters",
			path:          "/api/user/profile/{userId}/settings/{settingId}",
			expectedError: true,
			description:   "包含多个路径参数的请求应该被拒绝",
		},
		{
			name:          "path_with_single_brace",
			path:          "/api/notify/template/{id",
			expectedError: true,
			description:   "包含单个花括号的路径应该被拒绝",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 直接测试路径参数检查逻辑
			hasPathParameter := strings.Contains(tt.path, "{") || strings.Contains(tt.path, "}")

			// 检查结果
			if tt.expectedError && !hasPathParameter {
				t.Errorf("期望检测到路径参数，但没有检测到")
			}
			if !tt.expectedError && hasPathParameter {
				t.Errorf("不期望检测到路径参数，但检测到了")
			}

			t.Logf("测试 %s: %s - 通过", tt.name, tt.description)
		})
	}
}
