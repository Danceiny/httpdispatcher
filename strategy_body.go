package httpdispatcher

import (
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/bytedance/sonic/decoder"
)

// parseStructFromBody 从body解析结构体参数
func (s *ServiceDispatcher) parseStructFromBody(r *http.Request, paramValue reflect.Value) error {
	// 直接解析到结构体
	err := decoder.NewStreamDecoder(r.Body).Decode(paramValue.Addr().Interface())
	if err != nil {
		return err
	}
	return nil
}

// parseSingleValueFromBody 从body解析单个值参数

// 支持两种格式：
// 1. 直接值：`"test123"`
// 2. JSON对象：`{"logID":"test123"}` 或 `{"paramName":"value"}`
func (s *ServiceDispatcher) parseSingleValueFromBody(r *http.Request, paramValue reflect.Value) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return fmt.Errorf("failed to read request body: %v", err)
	}

	// 重置body以便后续读取
	r.Body = io.NopCloser(strings.NewReader(string(body)))

	if len(body) == 0 {
		return fmt.Errorf("empty request body")
	}

	// 首先尝试直接解析为目标类型（支持 "test123" 格式）
	if err := decoder.NewStreamDecoder(r.Body).Decode(paramValue.Addr().Interface()); err == nil {
		return nil
	}

	// 重置body
	r.Body = io.NopCloser(strings.NewReader(string(body)))

	// 如果直接解析失败，尝试解析为JSON对象
	var jsonObj map[string]interface{}
	if err := decoder.NewStreamDecoder(r.Body).Decode(&jsonObj); err != nil {
		return fmt.Errorf("failed to parse body as JSON: %v", err)
	}

	// 策略1: 如果只有一个字段，直接使用它（最常见的情况）
	if len(jsonObj) == 1 {
		for _, value := range jsonObj {
			return s.setValueFromInterface(paramValue, value)
		}
	}

	// 策略2: 尝试使用类型名作为字段名
	typeName := paramValue.Type().Name()
	if typeName != "" {
		// 尝试原始类型名
		if value, exists := jsonObj[typeName]; exists {
			return s.setValueFromInterface(paramValue, value)
		}
		// 尝试小写类型名
		if value, exists := jsonObj[strings.ToLower(typeName)]; exists {
			return s.setValueFromInterface(paramValue, value)
		}
	}

	// 策略3: 尝试使用基础类型名
	kindName := strings.ToLower(paramValue.Type().Kind().String())
	if value, exists := jsonObj[kindName]; exists {
		return s.setValueFromInterface(paramValue, value)
	}

	// 如果都失败了，返回详细的错误信息
	availableKeys := make([]string, 0, len(jsonObj))
	for key := range jsonObj {
		availableKeys = append(availableKeys, key)
	}
	return fmt.Errorf("cannot match parameter of type %s to any JSON field. Available fields: %v",
		paramValue.Type().String(), availableKeys)
}
