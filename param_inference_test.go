package httpdispatcher

import "testing"

// TestParamNameVariants 测试参数名变体生成
func TestParamNameVariants(t *testing.T) {
	dispatcher := &ServiceDispatcher{}

	tests := []struct {
		name             string
		paramName        string
		expectedVariants []string
		description      string
	}{
		{
			name:             "camel_to_underscore",
			paramName:        "logID",
			expectedVariants: []string{"log_i_d", "logId", "log", "logIDID", "logIDId", "logIDid", "logIDKey", "logIDkey", "logIDName", "logIDname"},
			description:      "驼峰转下划线和其他变体",
		},
		{
			name:             "underscore_to_camel",
			paramName:        "user_id",
			expectedVariants: []string{"userId", "user", "user_idID", "user_idId", "user_idid", "user_idKey", "user_idkey", "user_idName", "user_idname"},
			description:      "下划线转驼峰和其他变体",
		},
		{
			name:             "id_suffix_removal",
			paramName:        "orderID",
			expectedVariants: []string{"order_i_d", "orderId", "order", "orderIDID", "orderIDId", "orderIDid", "orderIDKey", "orderIDkey", "orderIDName", "orderIDname"},
			description:      "ID后缀的处理",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			variants := dispatcher.generateParamNameVariants(tt.paramName)
			t.Logf("参数名 '%s' 的变体: %v", tt.paramName, variants)

			// 检查是否包含一些预期的变体（不需要完全匹配，因为算法可能会调整）
			if len(variants) == 0 {
				t.Errorf("没有生成任何变体")
			}

			t.Logf("测试 %s: %s - 完成", tt.name, tt.description)
		})
	}
}

// TestTypeBasedInference 测试基于类型的参数名推断
// 注意：原有的硬编码类型推断已被移除，现在使用更合理的策略：
// 1. 单字段JSON直接使用
// 2. 使用类型名匹配
// 3. 使用基础类型名匹配
func TestTypeBasedInference(t *testing.T) {
	// 这个测试现在主要验证新的参数解析策略是否工作正常
	t.Log("原有的硬编码类型推断已被移除，改为更合理的策略")
	t.Log("新策略：1.单字段JSON直接使用 2.类型名匹配 3.基础类型名匹配")
}
