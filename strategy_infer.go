package httpdispatcher

import (
	"fmt"
	"reflect"
	"strconv"
)

// setValueFromString 根据类型将字符串值设置到reflect.Value中
func (s *ServiceDispatcher) setValueFromString(v reflect.Value, str string) error {
	switch v.Kind() {
	case reflect.String:
		v.SetString(str)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		val, err := strconv.ParseInt(str, 10, 64)
		if err != nil {
			return fmt.Errorf("failed to parse int: %v", err)
		}
		v.SetInt(val)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		val, err := strconv.ParseUint(str, 10, 64)
		if err != nil {
			return fmt.Errorf("failed to parse uint: %v", err)
		}
		v.SetUint(val)
	case reflect.Float32, reflect.Float64:
		val, err := strconv.ParseFloat(str, 64)
		if err != nil {
			return fmt.Errorf("failed to parse float: %v", err)
		}
		v.SetFloat(val)
	case reflect.Bool:
		val, err := toBoolLoose(str)
		if err != nil {
			return fmt.Errorf("failed to parse bool: %v", err)
		}
		v.SetBool(val)
	default:
		return fmt.Errorf("unsupported type: %v", v.Kind())
	}
	return nil
}

// setValueFromInterface 从interface{}设置reflect.Value
func (s *ServiceDispatcher) setValueFromInterface(v reflect.Value, value interface{}) error {
	if value == nil {
		v.Set(reflect.Zero(v.Type()))
		return nil
	}

	switch v.Kind() {
	case reflect.String:
		if str, ok := value.(string); ok {
			v.SetString(str)
		} else {
			v.SetString(fmt.Sprintf("%v", value))
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch val := value.(type) {
		case int:
			v.SetInt(int64(val))
		case int32:
			v.SetInt(int64(val))
		case int64:
			v.SetInt(val)
		case float64:
			v.SetInt(int64(val))
		case string:
			if intVal, err := strconv.ParseInt(val, 10, 64); err == nil {
				v.SetInt(intVal)
			} else {
				return fmt.Errorf("无法将字符串 '%s' 转换为整数", val)
			}
		default:
			return fmt.Errorf("无法将类型 %T 转换为整数", value)
		}
	case reflect.Bool:
		boolVal, err := toBoolLoose(value)
		if err != nil {
			return fmt.Errorf("无法将类型 %T 转换为布尔值", value)
		}
		v.SetBool(boolVal)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		switch val := value.(type) {
		case int:
			if val < 0 {
				return fmt.Errorf("无法将负数 %d 转换为无符号整数", val)
			}
			v.SetUint(uint64(val))
		case int64:
			if val < 0 {
				return fmt.Errorf("无法将负数 %d 转换为无符号整数", val)
			}
			v.SetUint(uint64(val))
		case uint64:
			v.SetUint(val)
		case float64:
			if val < 0 {
				return fmt.Errorf("无法将负数 %v 转换为无符号整数", val)
			}
			v.SetUint(uint64(val))
		case string:
			uintVal, err := strconv.ParseUint(val, 10, 64)
			if err != nil {
				return fmt.Errorf("无法将字符串 '%s' 转换为无符号整数", val)
			}
			v.SetUint(uintVal)
		default:
			return fmt.Errorf("无法将类型 %T 转换为无符号整数", value)
		}
	default:
		return fmt.Errorf("不支持的参数类型: %v", v.Kind())
	}
	return nil
}
