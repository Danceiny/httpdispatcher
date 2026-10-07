package httpdispatcher

import (
	"reflect"
	"testing"
)

// TestParamValidator 测试参数验证器
func TestParamValidator(t *testing.T) {
	validator := NewParamValidator()

	tests := []struct {
		name        string
		paramName   string
		paramValue  string
		paramType   reflect.Type
		expectError bool
		description string
	}{
		{
			name:        "valid_string",
			paramName:   "logID",
			paramValue:  "test123",
			paramType:   reflect.TypeOf(""),
			expectError: false,
			description: "有效的字符串参数",
		},
		{
			name:        "empty_string",
			paramName:   "logID",
			paramValue:  "",
			paramType:   reflect.TypeOf(""),
			expectError: false,
			description: "空字符串（字符串类型允许为空）",
		},
		{
			name:        "string_with_special_chars_in_id",
			paramName:   "logID",
			paramValue:  "test<script>",
			paramType:   reflect.TypeOf(""),
			expectError: true,
			description: "ID参数包含特殊字符",
		},
		{
			name:        "valid_int",
			paramName:   "userID",
			paramValue:  "12345",
			paramType:   reflect.TypeOf(int64(0)),
			expectError: false,
			description: "有效的整数参数",
		},
		{
			name:        "invalid_int",
			paramName:   "userID",
			paramValue:  "abc",
			paramType:   reflect.TypeOf(int64(0)),
			expectError: true,
			description: "无效的整数参数",
		},
		{
			name:        "negative_id",
			paramName:   "userID",
			paramValue:  "-1",
			paramType:   reflect.TypeOf(int64(0)),
			expectError: true,
			description: "负数ID（ID必须大于0）",
		},
		{
			name:        "zero_id",
			paramName:   "userID",
			paramValue:  "0",
			paramType:   reflect.TypeOf(int64(0)),
			expectError: true,
			description: "零值ID（ID必须大于0）",
		},
		{
			name:        "valid_bool_true",
			paramName:   "enabled",
			paramValue:  "true",
			paramType:   reflect.TypeOf(false),
			expectError: false,
			description: "有效的布尔值true",
		},
		{
			name:        "valid_bool_1",
			paramName:   "enabled",
			paramValue:  "1",
			paramType:   reflect.TypeOf(false),
			expectError: false,
			description: "有效的布尔值1",
		},
		{
			name:        "valid_bool_yes",
			paramName:   "enabled",
			paramValue:  "yes",
			paramType:   reflect.TypeOf(false),
			expectError: false,
			description: "有效的布尔值yes",
		},
		{
			name:        "invalid_bool",
			paramName:   "enabled",
			paramValue:  "maybe",
			paramType:   reflect.TypeOf(false),
			expectError: true,
			description: "无效的布尔值",
		},
		{
			name:        "int8_overflow",
			paramName:   "count",
			paramValue:  "300",
			paramType:   reflect.TypeOf(int8(0)),
			expectError: true,
			description: "int8溢出",
		},
		{
			name:        "valid_float",
			paramName:   "price",
			paramValue:  "123.45",
			paramType:   reflect.TypeOf(float64(0)),
			expectError: false,
			description: "有效的浮点数",
		},
		{
			name:        "invalid_float",
			paramName:   "price",
			paramValue:  "abc.def",
			paramType:   reflect.TypeOf(float64(0)),
			expectError: true,
			description: "无效的浮点数",
		},
		{
			name:        "long_string",
			paramName:   "content",
			paramValue:  string(make([]byte, 15000)), // 超过10000字符限制
			paramType:   reflect.TypeOf(""),
			expectError: true,
			description: "超长字符串",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validator.ValidateParam(tt.paramName, tt.paramValue, tt.paramType)

			if tt.expectError && err == nil {
				t.Errorf("期望出现错误，但没有错误")
			}
			if !tt.expectError && err != nil {
				t.Errorf("不期望出现错误，但出现了错误: %v", err)
			}

			if err != nil {
				t.Logf("验证错误: %v", err)

				// 测试错误响应格式
				response := validator.GetValidationErrorResponse(err)
				if response["code"] != 400 {
					t.Errorf("期望错误码400，实际为: %v", response["code"])
				}
			}

			t.Logf("测试 %s: %s - 完成", tt.name, tt.description)
		})
	}
}

// TestParamValidatorRequiredTypes 测试必需类型判断
func TestParamValidatorRequiredTypes(t *testing.T) {
	validator := NewParamValidator()

	tests := []struct {
		name        string
		paramType   reflect.Type
		isRequired  bool
		description string
	}{
		{
			name:        "string_type",
			paramType:   reflect.TypeOf(""),
			isRequired:  false,
			description: "字符串类型通常是可选的",
		},
		{
			name:        "pointer_type",
			paramType:   reflect.TypeOf((*string)(nil)),
			isRequired:  false,
			description: "指针类型通常是可选的",
		},
		{
			name:        "int_type",
			paramType:   reflect.TypeOf(int(0)),
			isRequired:  false,
			description: "整数类型的零值是有意义的",
		},
		{
			name:        "bool_type",
			paramType:   reflect.TypeOf(false),
			isRequired:  false,
			description: "布尔类型的零值是有意义的",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isRequired := validator.isRequiredType(tt.paramType)

			if isRequired != tt.isRequired {
				t.Errorf("期望isRequired为%v，实际为%v", tt.isRequired, isRequired)
			}

			t.Logf("测试 %s: %s - 完成", tt.name, tt.description)
		})
	}
}
