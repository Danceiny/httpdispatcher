package httpdispatcher

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// TestJSONObjectSupport 测试JSON对象格式的支持
func TestJSONObjectSupport(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	tests := []struct {
		name        string
		body        string
		paramType   reflect.Type
		expectValue interface{}
		expectError bool
	}{
		{
			name:        "JSON对象格式 - logID字段",
			body:        `{"logID":"test123"}`,
			paramType:   reflect.TypeOf(""),
			expectValue: "test123",
			expectError: false,
		},
		{
			name:        "JSON对象格式 - log_id字段",
			body:        `{"log_id":"test456"}`,
			paramType:   reflect.TypeOf(""),
			expectValue: "test456",
			expectError: false,
		},
		{
			name:        "JSON对象格式 - id字段",
			body:        `{"id":"test789"}`,
			paramType:   reflect.TypeOf(""),
			expectValue: "test789",
			expectError: false,
		},
		{
			name:        "直接字符串格式（向后兼容）",
			body:        `"direct_value"`,
			paramType:   reflect.TypeOf(""),
			expectValue: "direct_value",
			expectError: false,
		},
		{
			name:        "JSON对象格式 - userID字段（整数）",
			body:        `{"userID":12345}`,
			paramType:   reflect.TypeOf(int64(0)),
			expectValue: int64(12345),
			expectError: false,
		},
		{
			name:        "JSON对象格式 - enabled字段（布尔）",
			body:        `{"enabled":true}`,
			paramType:   reflect.TypeOf(false),
			expectValue: true,
			expectError: false,
		},
		{
			name:        "单个字段JSON对象（自动使用）",
			body:        `{"someField":"auto_value"}`,
			paramType:   reflect.TypeOf(""),
			expectValue: "auto_value",
			expectError: false,
		},
		{
			name:        "空JSON对象",
			body:        `{}`,
			paramType:   reflect.TypeOf(""),
			expectValue: "",
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 创建HTTP请求
			req, err := http.NewRequest("POST", "/test", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")

			// 创建参数值
			paramValue := reflect.New(tt.paramType).Elem()

			// 调用解析方法
			err = dispatcher.parseSingleValueFromBody(req, paramValue)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error but got none")
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			// 验证结果
			actualValue := paramValue.Interface()
			if actualValue != tt.expectValue {
				t.Errorf("Expected %v (type %T), got %v (type %T)",
					tt.expectValue, tt.expectValue, actualValue, actualValue)
				return
			}

			t.Logf("测试 %s: 成功解析值 %v", tt.name, actualValue)
		})
	}
}

// TestJSONObjectVsDirectValue 测试JSON对象格式与直接值格式的兼容性
func TestJSONObjectVsDirectValue(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	// 测试用例：相同的值，不同的格式
	testCases := []struct {
		name   string
		body   string
		expect string
	}{
		{
			name:   "直接字符串值",
			body:   `"test_value"`,
			expect: "test_value",
		},
		{
			name:   "JSON对象 - logID字段",
			body:   `{"logID":"test_value"}`,
			expect: "test_value",
		},
		{
			name:   "JSON对象 - log_id字段",
			body:   `{"log_id":"test_value"}`,
			expect: "test_value",
		},
		{
			name:   "JSON对象 - id字段",
			body:   `{"id":"test_value"}`,
			expect: "test_value",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// 创建HTTP请求
			req, err := http.NewRequest("POST", "/test", strings.NewReader(tc.body))
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")

			// 创建字符串参数值
			paramValue := reflect.New(reflect.TypeOf("")).Elem()

			// 调用解析方法
			err = dispatcher.parseSingleValueFromBody(req, paramValue)
			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			// 验证结果
			actualValue := paramValue.String()
			if actualValue != tc.expect {
				t.Errorf("Expected %s, got %s", tc.expect, actualValue)
				return
			}

			t.Logf("格式 %s: 成功解析为 %s", tc.name, actualValue)
		})
	}
}

// TestRealWorldExample 测试真实世界的例子
func TestRealWorldExample(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	// 模拟getLog接口的调用
	examples := []struct {
		name        string
		curlCommand string
		body        string
		expectValue string
	}{
		{
			name:        "新的JSON对象格式",
			curlCommand: `curl -X POST "http://localhost:8080/api/LogService/getLog" -H "Content-Type: application/json" -d '{"logID":"test123"}'`,
			body:        `{"logID":"test123"}`,
			expectValue: "test123",
		},
		{
			name:        "下划线格式",
			curlCommand: `curl -X POST "http://localhost:8080/api/LogService/getLog" -H "Content-Type: application/json" -d '{"log_id":"test456"}'`,
			body:        `{"log_id":"test456"}`,
			expectValue: "test456",
		},
		{
			name:        "原有的直接值格式（向后兼容）",
			curlCommand: `curl -X POST "http://localhost:8080/api/LogService/getLog" -H "Content-Type: application/json" -d '"test789"'`,
			body:        `"test789"`,
			expectValue: "test789",
		},
	}

	for _, example := range examples {
		t.Run(example.name, func(t *testing.T) {
			t.Logf("模拟命令: %s", example.curlCommand)

			// 创建HTTP请求
			req, err := http.NewRequest("POST", "/api/LogService/getLog", strings.NewReader(example.body))
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")

			// 创建字符串参数值（模拟logID参数）
			paramValue := reflect.New(reflect.TypeOf("")).Elem()

			// 调用解析方法
			err = dispatcher.parseSingleValueFromBody(req, paramValue)
			if err != nil {
				t.Errorf("解析失败: %v", err)
				return
			}

			// 验证结果
			actualValue := paramValue.String()
			if actualValue != example.expectValue {
				t.Errorf("期望值 %s，实际值 %s", example.expectValue, actualValue)
				return
			}

			t.Logf("✅ %s: 成功解析logID = %s", example.name, actualValue)
		})
	}
}
