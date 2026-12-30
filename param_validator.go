package httpdispatcher

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ParamValidationError 参数验证错误
type ParamValidationError struct {
	ParamName string
	ParamType string
	Value     string
	Message   string
}

func (e *ParamValidationError) Error() string {
	return fmt.Sprintf("参数验证失败 - 参数名: %s, 类型: %s, 值: %s, 错误: %s",
		e.ParamName, e.ParamType, e.Value, e.Message)
}

// ParamValidator 参数验证器
type ParamValidator struct {
	// 可以添加配置选项
}

// NewParamValidator 创建参数验证器
func NewParamValidator() *ParamValidator {
	return &ParamValidator{}
}

// ValidateParam 验证参数值是否符合类型要求
func (v *ParamValidator) ValidateParam(paramName string, paramValue string, paramType reflect.Type) error {
	if paramValue == "" {
		// 空值检查
		if v.isRequiredType(paramType) {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "必需参数不能为空",
			}
		}
		return nil // 可选参数允许为空
	}

	// 根据类型进行验证
	switch paramType.Kind() {
	case reflect.String:
		return v.validateString(paramName, paramValue, paramType)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.validateInt(paramName, paramValue, paramType)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.validateUint(paramName, paramValue, paramType)
	case reflect.Float32, reflect.Float64:
		return v.validateFloat(paramName, paramValue, paramType)
	case reflect.Bool:
		return v.validateBool(paramName, paramValue, paramType)
	case reflect.Pointer:
		// 指针类型，验证底层类型
		return v.ValidateParam(paramName, paramValue, paramType.Elem())
	default:
		// 其他类型暂不验证
		return nil
	}
}

// isRequiredType 判断类型是否为必需类型
func (v *ParamValidator) isRequiredType(paramType reflect.Type) bool {
	// 指针类型通常是可选的
	if paramType.Kind() == reflect.Pointer {
		return false
	}

	// 基础类型的零值通常是有意义的，所以不强制要求
	switch paramType.Kind() {
	case reflect.String, reflect.Int, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.Bool:
		return false
	default:
		// 结构体等复杂类型可能需要明确的值
		return true
	}
}

// validateString 验证字符串参数
func (v *ParamValidator) validateString(paramName string, paramValue string, paramType reflect.Type) error {
	// 字符串长度检查
	if len(paramValue) > 10000 { // 防止过长的字符串
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue[:100] + "...", // 截断显示
			Message:   "字符串长度超过限制(10000字符)",
		}
	}

	// 路径遍历检查
	if strings.Contains(paramValue, "../") || strings.Contains(paramValue, "..\\") {
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue,
			Message:   "参数不能包含路径遍历字符",
		}
	}

	// 特殊字符检查（针对ID类参数）
	if strings.Contains(strings.ToLower(paramName), "id") {
		if strings.ContainsAny(paramValue, "<>\"'&;") {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "ID参数不能包含特殊字符",
			}
		}
	}

	return nil
}

// validateInt 验证整数参数
func (v *ParamValidator) validateInt(paramName string, paramValue string, paramType reflect.Type) error {
	value, err := strconv.ParseInt(paramValue, 10, 64)
	if err != nil {
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue,
			Message:   "无法解析为整数: " + err.Error(),
		}
	}

	// 范围检查
	switch paramType.Kind() {
	case reflect.Int8:
		if value < -128 || value > 127 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "int8值超出范围(-128到127)",
			}
		}
	case reflect.Int16:
		if value < -32768 || value > 32767 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "int16值超出范围(-32768到32767)",
			}
		}
	case reflect.Int32:
		if value < -2147483648 || value > 2147483647 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "int32值超出范围",
			}
		}
	}

	// 业务逻辑检查
	if strings.Contains(strings.ToLower(paramName), "id") && value <= 0 {
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue,
			Message:   "ID参数必须大于0",
		}
	}

	return nil
}

// validateUint 验证无符号整数参数
func (v *ParamValidator) validateUint(paramName string, paramValue string, paramType reflect.Type) error {
	value, err := strconv.ParseUint(paramValue, 10, 64)
	if err != nil {
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue,
			Message:   "无法解析为无符号整数: " + err.Error(),
		}
	}

	// 范围检查
	switch paramType.Kind() {
	case reflect.Uint8:
		if value > 255 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "uint8值超出范围(0到255)",
			}
		}
	case reflect.Uint16:
		if value > 65535 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "uint16值超出范围(0到65535)",
			}
		}
	case reflect.Uint32:
		if value > 4294967295 {
			return &ParamValidationError{
				ParamName: paramName,
				ParamType: paramType.String(),
				Value:     paramValue,
				Message:   "uint32值超出范围",
			}
		}
	}

	return nil
}

// validateFloat 验证浮点数参数
func (v *ParamValidator) validateFloat(paramName string, paramValue string, paramType reflect.Type) error {
	bitSize := 64
	if paramType.Kind() == reflect.Float32 {
		bitSize = 32
	}

	_, err := strconv.ParseFloat(paramValue, bitSize)
	if err != nil {
		return &ParamValidationError{
			ParamName: paramName,
			ParamType: paramType.String(),
			Value:     paramValue,
			Message:   "无法解析为浮点数: " + err.Error(),
		}
	}

	return nil
}

// validateBool 验证布尔参数
func (v *ParamValidator) validateBool(paramName string, paramValue string, paramType reflect.Type) error {
	// 支持多种布尔值表示
	lowerValue := strings.ToLower(paramValue)
	validBoolValues := []string{"true", "false", "1", "0", "yes", "no", "on", "off"}

	for _, validValue := range validBoolValues {
		if lowerValue == validValue {
			return nil
		}
	}

	return &ParamValidationError{
		ParamName: paramName,
		ParamType: paramType.String(),
		Value:     paramValue,
		Message:   "无效的布尔值，支持的值: true/false, 1/0, yes/no, on/off",
	}
}

// GetValidationErrorResponse 获取验证错误的标准响应
func (v *ParamValidator) GetValidationErrorResponse(err error) map[string]interface{} {
	if validationErr, ok := err.(*ParamValidationError); ok {
		return map[string]interface{}{
			"code":    400,
			"message": "参数验证失败",
			"details": map[string]interface{}{
				"param_name": validationErr.ParamName,
				"param_type": validationErr.ParamType,
				"value":      validationErr.Value,
				"error":      validationErr.Message,
			},
		}
	}

	return map[string]interface{}{
		"code":    400,
		"message": "参数错误",
		"details": err.Error(),
	}
}
