package httpdispatcher

import (
	"fmt"
	"reflect"
	"strings"
)

// getParamNameVariants 获取参数名的所有可能变体
func (s *ServiceDispatcher) getParamNameVariants(paramType reflect.Type, paramIndex int, paramName string) []string {
	var names []string

	// 1. 使用原始参数名（最高优先级）
	if paramName != "" {
		names = append(names, paramName)
		// 生成驼峰和下划线变体
		names = append(names, toSnakeCase(paramName))     // logID -> log_id
		names = append(names, toCamelCase(paramName))     // log_id -> logId
		names = append(names, strings.ToLower(paramName)) // logID -> logid
	}

	// 2. 使用类型名（小写）
	typeName := strings.ToLower(paramType.Name())
	if typeName != "" && typeName != strings.ToLower(paramName) {
		names = append(names, typeName)
	}

	// 3. 使用基本类型名
	basicTypeName := strings.ToLower(paramType.Kind().String())
	if basicTypeName != "" && basicTypeName != typeName {
		names = append(names, basicTypeName)
	}

	// 4. 使用参数索引
	names = append(names, fmt.Sprintf("param%d", paramIndex))

	return names
}

// toSnakeCase 将驼峰命名转换为下划线命名
// logID -> log_id, userID -> user_id
func toSnakeCase(s string) string {
	if s == "" {
		return s
	}

	var result strings.Builder
	runes := []rune(s)

	for i := 0; i < len(runes); i++ {
		r := runes[i]

		// 如果是大写字母
		if r >= 'A' && r <= 'Z' {
			// 在大写字母前加下划线（除了开头）
			if i > 0 {
				// 检查是否是连续大写字母的最后一个（如 ID 中的 D）
				// 如果下一个字符是小写，这是缩写词的最后一个字母，前面要加下划线
				isLastOfAcronym := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
				// 如果前一个不是大写字母，这是新单词的开始，前面要加下划线
				isPrevLower := i > 0 && runes[i-1] >= 'a' && runes[i-1] <= 'z'

				if isPrevLower || isLastOfAcronym {
					result.WriteRune('_')
				}
			}
			// 转换为小写
			result.WriteRune(r + 32)
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

// toCamelCase 将下划线命名转换为驼峰命名（首字母小写）
// log_id -> logId, user_id -> userId
func toCamelCase(s string) string {
	parts := strings.Split(s, "_")
	if len(parts) <= 1 {
		return s
	}

	var result strings.Builder
	// 第一部分保持小写
	result.WriteString(strings.ToLower(parts[0]))

	// 后续部分首字母大写
	for i := 1; i < len(parts); i++ {
		if len(parts[i]) > 0 {
			// 首字母大写
			result.WriteString(strings.ToUpper(string(parts[i][0])))
			if len(parts[i]) > 1 {
				result.WriteString(strings.ToLower(parts[i][1:]))
			}
		}
	}
	return result.String()
}

// generateParamNameVariants 生成参数名的各种变体
func (s *ServiceDispatcher) generateParamNameVariants(paramName string) []string {
	var variants []string

	// 添加原始参数名
	variants = append(variants, paramName)

	// 驼峰转下划线
	underscoreVersion := s.camelToUnderscore(paramName)
	if underscoreVersion != paramName {
		variants = append(variants, underscoreVersion)
	}

	// 下划线转驼峰
	camelVersion := s.underscoreToCamel(paramName)
	if camelVersion != paramName {
		variants = append(variants, camelVersion)
	}

	// 全小写版本
	lowerVersion := strings.ToLower(paramName)
	if lowerVersion != paramName {
		variants = append(variants, lowerVersion)
	}

	// 移除ID后缀的版本
	if strings.HasSuffix(paramName, "ID") {
		baseVersion := strings.TrimSuffix(paramName, "ID")
		variants = append(variants, baseVersion)
		variants = append(variants, strings.ToLower(baseVersion))
	}

	// 移除Id后缀的版本
	if strings.HasSuffix(paramName, "PlatformReferenceNo") {
		baseVersion := strings.TrimSuffix(paramName, "PlatformReferenceNo")
		variants = append(variants, baseVersion)
		variants = append(variants, strings.ToLower(baseVersion))
	}

	return variants
}

// camelToUnderscore 将驼峰命名转换为下划线命名
func (s *ServiceDispatcher) camelToUnderscore(str string) string {
	var result strings.Builder
	for i, r := range str {
		if i > 0 && r >= 'A' && r <= 'Z' {
			result.WriteRune('_')
		}
		result.WriteRune(r)
	}
	return strings.ToLower(result.String())
}

// underscoreToCamel 将下划线命名转换为驼峰命名
func (s *ServiceDispatcher) underscoreToCamel(str string) string {
	parts := strings.Split(str, "_")
	if len(parts) <= 1 {
		return str
	}

	var result strings.Builder
	result.WriteString(parts[0])

	for i := 1; i < len(parts); i++ {
		if len(parts[i]) > 0 {
			result.WriteString(strings.ToUpper(parts[i][:1]))
			if len(parts[i]) > 1 {
				result.WriteString(parts[i][1:])
			}
		}
	}

	return result.String()
}

// 框架自动填充字段默认值，取default tag的值; 注意使用缓存提升性能
func FillDefaultValues(obj interface{}) {
	if obj == nil {
		return
	}

	root := reflect.ValueOf(obj)
	if root.Kind() != reflect.Ptr || root.IsNil() {
		return
	}

	root = root.Elem()
	if root.Kind() != reflect.Struct {
		return
	}

	// 使用提取的递归函数处理默认值
	fillDefaultsRecursive(root)
}
