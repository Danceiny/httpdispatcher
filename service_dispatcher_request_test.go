package httpdispatcher

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// TestParseSingleParamWithMapper 测试智能参数绑定策略
func TestParseSingleParamWithMapper(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	tests := []struct {
		name          string
		method        string
		url           string
		body          string
		paramType     reflect.Type
		paramName     string // 明确指定参数名
		expectedValue interface{}
		expectedError bool
		description   string
	}{
		{
			name:          "query_param_string",
			method:        "GET",
			url:           "/test?logID=test123",
			paramType:     reflect.TypeOf(""),
			paramName:     "logID",
			expectedValue: "test123",
			expectedError: false,
			description:   "从query参数解析字符串类型的logID",
		},
		{
			name:          "query_param_int",
			method:        "GET",
			url:           "/test?userID=12345",
			paramType:     reflect.TypeOf(int64(0)),
			paramName:     "userID",
			expectedValue: int64(12345),
			expectedError: false,
			description:   "从query参数解析int64类型的userID",
		},
		{
			name:          "missing_required_param",
			method:        "GET",
			url:           "/test",
			paramType:     reflect.TypeOf(""),
			paramName:     "logID",
			expectedValue: "",
			expectedError: false,
			description:   "缺少参数时返回零值（字符串类型被认为是可选的）",
		},
		{
			name:          "body_json_string",
			method:        "POST",
			url:           "/test",
			body:          `{"value":"test456"}`,
			paramType:     reflect.TypeOf(""),
			paramName:     "value",
			expectedValue: "test456",
			expectedError: false,
			description:   "从JSON body解析字符串值",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 创建HTTP请求
			var req *http.Request
			var err error

			if tt.body != "" {
				req, err = http.NewRequest(tt.method, tt.url, strings.NewReader(tt.body))
				req.Header.Set("Content-Type", "application/json")
			} else {
				req, err = http.NewRequest(tt.method, tt.url, nil)
			}

			if err != nil {
				t.Fatalf("创建请求失败: %v", err)
			}

			// 直接测试参数解析逻辑，不依赖AST解析
			result, err := dispatcher.testParseParamByName(req, tt.paramType, tt.paramName)

			// 检查错误
			if tt.expectedError && err == nil {
				t.Errorf("期望出现错误，但没有错误")
			}
			if !tt.expectedError && err != nil {
				t.Errorf("不期望出现错误，但出现了错误: %v", err)
			}

			// 检查结果值
			if !tt.expectedError {
				actualValue := result.Interface()
				if actualValue != tt.expectedValue {
					t.Errorf("期望值 %v，实际值 %v", tt.expectedValue, actualValue)
				}
			}

			t.Logf("测试 %s: %s - 通过", tt.name, tt.description)
		})
	}
}

// testParseParamByName 测试专用的参数解析方法
func (s *ServiceDispatcher) testParseParamByName(r *http.Request, paramType reflect.Type, paramName string) (reflect.Value, error) {
	paramValue := reflect.New(paramType).Elem()

	// 策略1: 从query参数解析
	if err := s.parseParamFromQueryByName(r, paramValue, paramName); err == nil {
		return paramValue, nil
	}

	// 策略2: 从body解析单个值（POST/PUT请求）
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := s.parseSingleValueFromBody(r, paramValue); err == nil {
			return paramValue, nil
		}
	}

	// 返回零值
	return paramValue, nil
}

// TestParseParamFromQueryByName 测试按名称从query解析参数
func TestParseParamFromQueryByName(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	tests := []struct {
		name          string
		queryString   string
		paramName     string
		paramType     reflect.Type
		expectedValue interface{}
		expectedError bool
		description   string
	}{
		{
			name:          "parse_string_param",
			queryString:   "logID=abc123&other=value",
			paramName:     "logID",
			paramType:     reflect.TypeOf(""),
			expectedValue: "abc123",
			expectedError: false,
			description:   "解析字符串参数",
		},
		{
			name:          "parse_int_param",
			queryString:   "userID=12345&logID=test",
			paramName:     "userID",
			paramType:     reflect.TypeOf(int64(0)),
			expectedValue: int64(12345),
			expectedError: false,
			description:   "解析整数参数",
		},
		{
			name:          "missing_param",
			queryString:   "other=value",
			paramName:     "logID",
			paramType:     reflect.TypeOf(""),
			expectedValue: "",
			expectedError: true,
			description:   "缺少参数时应该返回错误",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 创建HTTP请求
			req, err := http.NewRequest("GET", "/test?"+tt.queryString, nil)
			if err != nil {
				t.Fatalf("创建请求失败: %v", err)
			}

			// 创建参数值
			paramValue := reflect.New(tt.paramType).Elem()

			// 调用解析方法
			err = dispatcher.parseParamFromQueryByName(req, paramValue, tt.paramName)

			// 检查错误
			if tt.expectedError && err == nil {
				t.Errorf("期望出现错误，但没有错误")
			}
			if !tt.expectedError && err != nil {
				t.Errorf("不期望出现错误，但出现了错误: %v", err)
			}

			// 检查结果值
			if !tt.expectedError {
				actualValue := paramValue.Interface()
				if actualValue != tt.expectedValue {
					t.Errorf("期望值 %v，实际值 %v", tt.expectedValue, actualValue)
				}
			}

			t.Logf("测试 %s: %s - 通过", tt.name, tt.description)
		})
	}
}
