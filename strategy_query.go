package httpdispatcher

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
)

// parseParamFromQueryByName 根据参数名从query参数解析
func (s *ServiceDispatcher) parseParamFromQueryByName(r *http.Request, paramValue reflect.Value, paramName string) error {
	queryParams, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return err
	}

	// 检查参数是否存在（区分不存在和空值）
	values, exists := queryParams[paramName]
	if !exists {
		return fmt.Errorf("parameter %s not found in query", paramName)
	}

	// 获取第一个值
	valueStr := ""
	if len(values) > 0 {
		valueStr = values[0]
	}

	// 根据参数类型转换值
	// 注意：这里会传播解析错误（如无效的布尔值）
	return s.setValueFromString(paramValue, valueStr)
}

// parseParamFromQuery 从query参数解析单个参数
func (s *ServiceDispatcher) parseParamFromQuery(r *http.Request, paramValue reflect.Value, paramIndex int) error {
	queryParams, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return err
	}

	// 生成参数名（基于索引）
	paramName := fmt.Sprintf("param%d", paramIndex)

	// 尝试从query中获取值
	valueStr := queryParams.Get(paramName)
	if valueStr == "" {
		return fmt.Errorf("parameter %s not found in query", paramName)
	}

	// 根据参数类型转换值
	return s.setValueFromString(paramValue, valueStr)
}

// parseParamFromQueryByType 根据类型名从query参数解析
func (s *ServiceDispatcher) parseParamFromQueryByType(r *http.Request, paramValue reflect.Value, paramType reflect.Type) error {
	queryParams, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return err
	}

	// 使用类型名作为key
	typeName := strings.ToLower(paramType.Name())
	if typeName == "" {
		// 如果是基本类型，使用类型名
		typeName = strings.ToLower(paramType.Kind().String())
	}

	// 尝试从query中获取值
	valueStr := queryParams.Get(typeName)
	if valueStr == "" {
		return fmt.Errorf("parameter %s not found in query", typeName)
	}

	// 根据参数类型转换值
	return s.setValueFromString(paramValue, valueStr)
}

func ParseQueryURLString(u string, obj interface{}) error {
	// 从query params中解析对象
	queryParams, err := url.ParseQuery(u)
	if err != nil {
		return err
	}
	return ParseQueryParams(queryParams, obj)
}

// ParseQueryParams 通用函数，将查询参数解析到结构体中
func ParseQueryParams(query url.Values, obj interface{}) error {
	if obj == nil {
		return fmt.Errorf("目标对象不能为nil")
	}

	root := reflect.ValueOf(obj)
	if root.Kind() != reflect.Ptr {
		return fmt.Errorf("必须传入结构体指针，传入类型: %s", root.Kind())
	}

	// 处理多级指针并自动创建实例
	current := root
	for current.Kind() == reflect.Ptr {
		if current.IsNil() {
			// 自动创建指针指向的新实例
			current.Set(reflect.New(current.Type().Elem()))
		}
		current = current.Elem()
	}

	if current.Kind() != reflect.Struct {
		return fmt.Errorf("目标必须是结构体，当前类型: %s", current.Kind())
	}

	typ := current.Type()
	fields := getTypeCacheOrStore(typ, current, "json")

	loadStringValue(current, fields, func(k string) string {
		return query.Get(k)
	})
	return nil
}
