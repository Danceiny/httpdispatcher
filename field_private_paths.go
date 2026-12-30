package httpdispatcher

import (
	"reflect"
	"strings"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

func CollectAllPrivateFieldPaths(apis map[string]*apimeta.MethodMeta) []string {
	var paths []string

	for _, meta := range apis {
		if meta.OutputType == nil || meta.OutputType.Kind() == reflect.Invalid {
			continue
		}

		// 从 fieldCache 中收集该类型的 private 字段路径
		// 使用 visited 避免重复处理同一类型
		typePaths := collectPrivatePathsFromType(meta.OutputType, "$")
		paths = append(paths, typePaths...)
	}

	return dedupe(paths)
}

// GetAllPrivateFieldPaths 导出函数，供外部调用（bi/service 使用）
func GetAllPrivateFieldPaths(apis map[string]*apimeta.MethodMeta) []string {
	return CollectAllPrivateFieldPaths(apis)
}

// collectPrivatePathsFromType 递归收集类型中的 private 字段路径
// 优化：使用 visited map 避免重复处理同一类型，提高缓存复用率
func collectPrivatePathsFromType(typ reflect.Type, prefix string) []string {
	return collectNestedPaths(typ, prefix)
}

// collectPrivatePathsFromCache 从 fieldCache 中收集 private 字段路径
// 完全基于缓存，不进行额外的类型遍历，复用 httpdispatcher 已构建的缓存
//
// 关键优化：fieldCache 已经包含了该类型及其所有匿名字段的字段信息（已提升）
// 对于嵌套的非匿名字段，需要递归查询其类型的缓存
func collectPrivatePathsFromCache(typ reflect.Type, prefix string, visited map[reflect.Type]bool) []string {
	var paths []string

	// 处理指针
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return paths
	}

	// 检查是否已访问过（避免循环引用和重复处理同一类型）
	if visited[typ] {
		return paths
	}
	visited[typ] = true

	// 从缓存中获取字段信息（httpdispatcher 已经构建好了）
	// fieldCache 包含了该类型的所有字段（包括提升的匿名字段）
	fields := getOrBuildFieldCache(typ)

	for fieldName, info := range fields {
		// 只收集 private 字段
		if info.permission != PermissionPrivate {
			continue
		}

		// 构建 JSONPath（使用 json tag）
		jsonTag := getJSONTag(typ, fieldName)
		if jsonTag == "" {
			jsonTag = fieldName
		}
		fieldPath := prefix + "." + jsonTag

		paths = append(paths, fieldPath)

		// 对于嵌套的非匿名字段，需要递归查询其类型的缓存
		// 注意：匿名字段的字段已经被提升到当前层级，不需要额外处理
		if isStructOrSliceOfStruct(info.fieldType) {
			nestedPaths := collectNestedPathsWithVisited(info.fieldType, fieldPath, visited)
			paths = append(paths, nestedPaths...)
		}
	}

	return paths
}

// collectPrivatePathsFromTypeWithVisited 向后兼容的包装函数
func collectPrivatePathsFromTypeWithVisited(typ reflect.Type, prefix string, visited map[reflect.Type]bool) []string {
	return collectPrivatePathsFromCache(typ, prefix, visited)
}

// collectNestedPaths 处理嵌套结构（结构体和数组）
// 保留此函数以保持向后兼容，内部调用优化版本
func collectNestedPaths(fieldType reflect.Type, currentPath string) []string {
	visited := make(map[reflect.Type]bool)
	return collectNestedPathsWithVisited(fieldType, currentPath, visited)
}

// collectNestedPathsWithVisited 处理嵌套结构（带类型去重）
// 优化：传递 visited map 避免重复处理同一类型
func collectNestedPathsWithVisited(fieldType reflect.Type, currentPath string, visited map[reflect.Type]bool) []string {
	var paths []string

	// 处理指针类型：解引用后递归
	if fieldType.Kind() == reflect.Pointer {
		elemType := fieldType.Elem()
		if elemType.Kind() == reflect.Struct {
			return collectPrivatePathsFromTypeWithVisited(elemType, currentPath, visited)
		}
		return paths
	}

	// 处理切片/数组
	if fieldType.Kind() == reflect.Slice || fieldType.Kind() == reflect.Array {
		elemType := fieldType.Elem()
		if elemType.Kind() == reflect.Pointer {
			elemType = elemType.Elem()
		}

		if elemType.Kind() == reflect.Struct {
			// 添加 [*] 通配符，递归处理数组元素
			arrayPath := currentPath + "[*]"
			return collectPrivatePathsFromTypeWithVisited(elemType, arrayPath, visited)
		}
		return paths
	}

	// 处理嵌套结构体
	if fieldType.Kind() == reflect.Struct {
		return collectPrivatePathsFromTypeWithVisited(fieldType, currentPath, visited)
	}

	return paths
}

// getJSONTag 获取字段的 json tag
func getJSONTag(typ reflect.Type, fieldName string) string {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return ""
	}

	field, found := typ.FieldByName(fieldName)
	if !found {
		return ""
	}

	tag := field.Tag.Get("json")
	if tag == "" || tag == "-" {
		return ""
	}

	// 解析 json tag（可能包含 omitempty 等选项）
	parts := strings.Split(tag, ",")
	return parts[0]
}

// isStructOrSliceOfStruct 判断是否是结构体或结构体切片
func isStructOrSliceOfStruct(t reflect.Type) bool {
	// 处理指针类型
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if t.Kind() == reflect.Struct {
		return true
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		elemType := t.Elem()
		if elemType.Kind() == reflect.Pointer {
			elemType = elemType.Elem()
		}
		return elemType.Kind() == reflect.Struct
	}
	return false
}
