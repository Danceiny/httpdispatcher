package httpdispatcher

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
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
	if root.Kind() != reflect.Pointer {
		return fmt.Errorf("必须传入结构体指针，传入类型: %s", root.Kind())
	}

	// 处理多级指针并自动创建实例
	current := root
	for current.Kind() == reflect.Pointer {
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
