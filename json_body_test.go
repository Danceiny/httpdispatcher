package httpdispatcher

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// TestJSONBodyParsing 测试JSON body的解析功能
func TestJSONBodyParsing(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	tests := []struct {
		name        string
		body        string
		paramType   reflect.Type
		expectedVal interface{}
		shouldFail  bool
		description string
	}{
		{
			name:        "direct_string_value",
			body:        `"test123"`,
			paramType:   reflect.TypeOf(""),
			expectedVal: "test123",
			shouldFail:  false,
			description: "直接字符串值格式",
		},
		{
			name:        "json_object_logID",
			body:        `{"logID":"test123"}`,
			paramType:   reflect.TypeOf(""),
			expectedVal: "test123",
			shouldFail:  false,
			description: "JSON对象格式 - logID字段",
		},
		{
			name:        "json_object_log_id",
			body:        `{"log_id":"test456"}`,
			paramType:   reflect.TypeOf(""),
			expectedVal: "test456",
			shouldFail:  false,
			description: "JSON对象格式 - log_id字段（下划线）",
		},
		{
			name:        "json_object_single_field",
			body:        `{"anyField":"test789"}`,
			paramType:   reflect.TypeOf(""),
			expectedVal: "test789",
			shouldFail:  false,
			description: "JSON对象格式 - 单个字段（任意名称）",
		},
		{
			name:        "json_object_userID_int",
			body:        `{"userID":12345}`,
			paramType:   reflect.TypeOf(int64(0)),
			expectedVal: int64(12345),
			shouldFail:  false,
			description: "JSON对象格式 - 整数类型",
		},
		{
			name:        "json_object_enabled_bool",
			body:        `{"enabled":true}`,
			paramType:   reflect.TypeOf(false),
			expectedVal: true,
			shouldFail:  false,
			description: "JSON对象格式 - 布尔类型",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 创建HTTP请求
			req, err := http.NewRequest("POST", "/test", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("创建请求失败: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")

			// 创建参数值
			paramValue := reflect.New(tt.paramType).Elem()

			// 调用解析方法
			err = dispatcher.parseSingleValueFromBody(req, paramValue)

			if tt.shouldFail {
				if err == nil {
					t.Errorf("期望解析失败，但成功了")
				}
				t.Logf("测试 %s: 正确失败 - %s", tt.name, tt.description)
				return
			}

			if err != nil {
				t.Errorf("解析失败: %v", err)
				return
			}

			// 检查解析结果
			actualVal := paramValue.Interface()
			if actualVal != tt.expectedVal {
				t.Errorf("期望值 %v（类型：%T），实际值 %v（类型：%T）",
					tt.expectedVal, tt.expectedVal, actualVal, actualVal)
				return
			}

			t.Logf("测试 %s: 期望值 %v，实际值 %v", tt.name, tt.expectedVal, actualVal)
			t.Logf("测试 %s: %s - 通过", tt.name, tt.description)
		})
	}
}
