package httpdispatcher

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unsafe"
)

// 统一的字段过滤系统 - 基于权限控制的简洁设计
// 敏感字段和私有字段本质上是同一个权限控制逻辑

// 字段权限类型
type FieldPermission int

const (
	PermissionPublic    FieldPermission = iota // 公开字段
	PermissionSensitive                        // 敏感字段
	PermissionPrivate                          // 私有字段（API用户不可见）
)

// 字段信息
type fieldInfo struct {
	index        int             // 字段索引
	fieldType    reflect.Type    // 字段类型
	permission   FieldPermission // 字段权限
	privateScope string          // 私有字段 scope
	accessPath   []int           // 字段访问路径，用于处理匿名字段
}

type fieldFilterPolicy struct {
	filterPrivate        bool
	allowedPrivateScopes map[string]bool
}

func legacyFieldFilterPolicy(filterPrivate bool) fieldFilterPolicy {
	return fieldFilterPolicy{filterPrivate: filterPrivate}
}

func contextFieldFilterPolicy(c *Context) fieldFilterPolicy {
	if c == nil {
		return legacyFieldFilterPolicy(false)
	}
	return fieldFilterPolicy{
		filterPrivate:        callerIsRestricted(c),
		allowedPrivateScopes: c.AllowedPrivateFieldScopes,
	}
}

func (p fieldFilterPolicy) shouldFilterPrivateScope(scope string) bool {
	if !p.filterPrivate {
		return false
	}
	return !p.allowedPrivateScopes[scope]
}

// 类型缓存
var (
	fieldCache = make(map[reflect.Type]map[string]fieldInfo)
	cacheMutex sync.RWMutex
)

// 统一的字段过滤函数 - 基于权限控制的简洁实现
func filterFieldsByPermission(data interface{}, policy fieldFilterPolicy, depth int) {
	const maxDepth = 10
	if data == nil || depth > maxDepth {
		return
	}

	v := reflect.ValueOf(data)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}

	switch v.Kind() {
	case reflect.Struct:
		filterStructFields(v, policy, depth)
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			elem := v.Index(i)
			if elem.IsValid() && elem.CanInterface() {
				if elem.Kind() == reflect.Struct && elem.CanAddr() {
					elemPtr := elem.Addr()
					filterFieldsByPermission(elemPtr.Interface(), policy, depth+1)
				} else {
					filterFieldsByPermission(elem.Interface(), policy, depth+1)
				}
			}
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elem := v.MapIndex(key)
			if elem.IsValid() && elem.CanInterface() {
				filterFieldsByPermission(elem.Interface(), policy, depth+1)
			}
		}
	default:
		//log.Info("Unsupported type for field filtering: %s", v.Kind().String())
	}
}

// 过滤结构体字段
func filterStructFields(v reflect.Value, policy fieldFilterPolicy, depth int) {
	dataType := v.Type()
	fields := getOrBuildFieldCache(dataType)

	// 处理每个字段
	for fieldName, info := range fields {
		// 使用访问路径来获取字段值
		field := getFieldByPath(v, info.accessPath)
		if !field.IsValid() {
			continue
		}

		shouldFilter := false
		// 检查私有字段（仅当需要过滤私有字段时）
		if info.permission == PermissionPrivate && policy.shouldFilterPrivateScope(info.privateScope) {
			shouldFilter = true
		}
		if info.permission == PermissionSensitive {
			shouldFilter = true
		}

		// 执行过滤
		if shouldFilter {
			mt.BusinessInfoCount(context.Background(), fmt.Sprintf("field_filter:%s@%s", fieldName, dataType.String()))
			// 对于嵌套结构中的字段，我们需要使用地址来设置值
			if field.CanSet() {
				// A denied private pointer must itself be cleared. Zeroing only its
				// pointee leaves a non-nil pointer, so encoding/json still emits the
				// private object even when the field is tagged omitempty.
				if field.Kind() == reflect.Pointer && !field.IsNil() && info.permission != PermissionPrivate {
					field.Elem().Set(reflect.Zero(info.fieldType.Elem()))
				} else {
					field.Set(reflect.Zero(info.fieldType))
				}
			} else if field.CanAddr() {
				// 对于不可设置的字段，尝试通过地址设置
				fieldPtr := field.Addr()
				if fieldPtr.Elem().CanSet() {
					fieldPtr.Elem().Set(reflect.Zero(info.fieldType))
				}
			}
			// 字段被过滤后，不需要递归处理其内部结构
			continue
		}

		// 只有字段没有被过滤时，才递归处理嵌套结构
		if field.IsValid() && field.CanInterface() {
			// 对于嵌套结构，我们需要传递指针以便能够修改字段
			if field.CanAddr() {
				filterFieldsByPermission(field.Addr().Interface(), policy, depth+1)
			} else {
				filterFieldsByPermission(field.Interface(), policy, depth+1)
			}
		}
	}
}

// 获取或构建字段缓存 - 支持匿名字段的完整实现
func getOrBuildFieldCache(dataType reflect.Type) map[string]fieldInfo {
	cacheMutex.RLock()
	if fields, exists := fieldCache[dataType]; exists {
		cacheMutex.RUnlock()
		return fields
	}
	cacheMutex.RUnlock()

	// 构建缓存
	cacheMutex.Lock()
	defer cacheMutex.Unlock()

	// 双重检查
	if fields, exists := fieldCache[dataType]; exists {
		return fields
	}

	// 使用新的字段收集逻辑
	fields := collectFieldsWithAnonymous(dataType)

	fieldCache[dataType] = fields
	return fields
}

// 收集字段信息，正确处理匿名字段
func collectFieldsWithAnonymous(dataType reflect.Type) map[string]fieldInfo {
	fields := make(map[string]fieldInfo)

	// 使用深度优先遍历收集所有字段（包括匿名字段）
	collectFieldsRecursive(dataType, fields, []int{}, "")

	return fields
}

// 递归收集字段信息 - 正确处理Go的字段提升语义
func collectFieldsRecursive(dataType reflect.Type, fields map[string]fieldInfo, path []int, prefix string) {
	// 处理指针类型：解引用指针
	if dataType.Kind() == reflect.Pointer {
		dataType = dataType.Elem()
	}

	// 验证类型是否为结构体
	if dataType.Kind() != reflect.Struct {
		// 非结构体类型不处理
		return
	}

	// 按照Go的字段提升规则处理：
	// 1. 先处理匿名字段（其字段会被提升）
	// 2. 再处理非匿名字段（外层字段优先）

	// 第一遍：处理匿名字段，其字段会被提升到当前层级
	for i := 0; i < dataType.NumField(); i++ {
		field := dataType.Field(i)
		if !field.IsExported() {
			continue
		}

		if field.Anonymous {
			// 构建匿名字段的访问路径
			anonymousPath := make([]int, len(path)+1)
			copy(anonymousPath, path)
			anonymousPath[len(path)] = i

			// 递归处理匿名字段，其字段会被提升到当前层级
			collectFieldsRecursive(field.Type, fields, anonymousPath, prefix)
		}
	}

	// 第二遍：处理非匿名字段，外层字段优先
	for i := 0; i < dataType.NumField(); i++ {
		field := dataType.Field(i)
		if !field.IsExported() || field.Anonymous {
			continue
		}

		// 构建字段名
		fieldName := field.Name
		if prefix != "" {
			fieldName = prefix + "." + fieldName
		}

		// 构建字段访问路径
		fieldPath := make([]int, len(path)+1)
		copy(fieldPath, path)
		fieldPath[len(path)] = i

		// 获取字段权限
		permission := getFieldPermission(field)

		// 外层字段优先：直接覆盖匿名字段中的同名字段
		fields[fieldName] = fieldInfo{
			index:        i,
			fieldType:    field.Type,
			permission:   permission,
			privateScope: getPrivateFieldScope(field, permission),
			accessPath:   fieldPath,
		}
	}
}

// 通过访问路径获取字段值 - 支持匿名字段
func getFieldByPath(v reflect.Value, path []int) reflect.Value {
	current := v
	for _, index := range path {
		if current.Kind() == reflect.Pointer {
			if current.IsNil() {
				return reflect.Value{}
			}
			current = current.Elem()
		}

		if current.Kind() != reflect.Struct {
			return reflect.Value{}
		}

		if index >= current.NumField() {
			return reflect.Value{}
		}

		current = current.Field(index)
		if !current.IsValid() {
			return reflect.Value{}
		}
	}
	return current
}

// 获取字段权限信息
func getFieldPermission(field reflect.StructField) FieldPermission {
	// 检查敏感字段标记
	sensitiveTag := field.Tag.Get("sensitive")
	if sensitiveTag == "true" || sensitiveTag == "1" {
		return PermissionSensitive
	}

	// 检查私有字段标记
	apidocTag := field.Tag.Get("apidoc")
	if apidocTag == "HotelCode" {
		return PermissionPrivate
	}

	return PermissionPublic
}

// privateFieldScopeInternal 是没有（或写了未知）fieldscope 的私有字段所属的 scope：
// 任何 API / 客户调用方都看不到。
const privateFieldScopeInternal = "internal"

func normalizePrivateFieldScope(scope string) string {
	return strings.ToLower(strings.TrimSpace(scope))
}

// isSupportedPrivateFieldScope 报告 scope 是否是宿主的 FieldPolicy 声明的私有字段
// scope。没有安装 FieldPolicy 时没有任何 scope，所有私有字段都是 internal。
func isSupportedPrivateFieldScope(scope string) bool {
	if hk.FieldPolicy == nil {
		return false
	}
	scope = normalizePrivateFieldScope(scope)
	for _, known := range hk.FieldPolicy.Scopes() {
		if scope == known {
			return true
		}
	}
	return false
}

// callerIsRestricted asks the FieldPolicy whether the caller's view of the private
// fields is limited. Without a policy it is: no private field is visible to any
// caller.
func callerIsRestricted(c *Context) bool {
	if hk.FieldPolicy == nil {
		return true
	}
	return hk.FieldPolicy.Restricted(c)
}

// resolvePrivateFieldVisibility 在鉴权与参数解析之后、handler 之前决定本次请求
// 允许看到哪些私有字段 scope。具体策略属于 FieldPolicy；没有安装时请求了什么都
// 不会被授予，API / 客户调用方看不到任何私有字段。
func (c *Context) resolvePrivateFieldVisibility() error {
	if hk.FieldPolicy == nil {
		c.RequestedPrivateFieldScopes = map[string]bool{}
		c.AllowedPrivateFieldScopes = map[string]bool{}
		return nil
	}
	return hk.FieldPolicy.Resolve(c)
}

func (c *Context) privateFieldVisibilityCacheContext() string {
	if c == nil || !callerIsRestricted(c) {
		return "private:internal"
	}
	if len(c.AllowedPrivateFieldScopes) == 0 {
		return "private:none"
	}
	scopes := make([]string, 0, len(c.AllowedPrivateFieldScopes))
	for scope, allowed := range c.AllowedPrivateFieldScopes {
		if allowed {
			scopes = append(scopes, scope)
		}
	}
	sort.Strings(scopes)
	if len(scopes) == 0 {
		return "private:none"
	}
	return "private:" + strings.Join(scopes, ",")
}

func getPrivateFieldScope(field reflect.StructField, permission FieldPermission) string {
	if permission != PermissionPrivate {
		return ""
	}
	scope := normalizePrivateFieldScope(field.Tag.Get("fieldscope"))
	if isSupportedPrivateFieldScope(scope) {
		return scope
	}
	return privateFieldScopeInternal
}

// 统一的字段过滤入口函数
func filterFields(data interface{}, filterPrivate bool) {
	filterFieldsByPermission(data, legacyFieldFilterPolicy(filterPrivate), 0)
}

func filterFieldsWithPolicy(data interface{}, policy fieldFilterPolicy) {
	filterFieldsByPermission(data, policy, 0)
}

// filterSensitiveFields 过滤敏感字段（基于 sensitive:"true" struct tag）
func filterSensitiveFields(data interface{}) {
	filterFields(data, false)
}

// 兼容性函数 - 私有字段过滤
func filterPrivateFields(data interface{}) {
	filterFields(data, true)
}

func clearFieldFilterCache() {
	cacheMutex.Lock()
	defer cacheMutex.Unlock()

	for k := range fieldCache {
		delete(fieldCache, k)
	}

	runtime.GC()
}

func getFieldFilterCacheStats() map[string]interface{} {
	cacheMutex.RLock()
	defer cacheMutex.RUnlock()

	return map[string]interface{}{
		"cache_size":   len(fieldCache),
		"memory_usage": unsafe.Sizeof(fieldCache),
	}
}

func (c *Context) outputFieldControl() {
	// 统一的字段过滤 - 基于权限控制的简洁实现
	if c.Metadata == nil {
		return // 路由不存在或未匹配时跳过字段过滤
	}
	filterFieldsWithPolicy(c.Output, contextFieldFilterPolicy(c))
}

// FilterOutputFieldsForContext 在非 httpdispatcher.Context 场景下复用输出字段过滤逻辑（如 SSE）
func FilterOutputFieldsForContext(ctx context.Context, data interface{}) {
	httpCtx := GetContextFromContext(ctx)
	if httpCtx == nil || httpCtx.Metadata == nil {
		return
	}
	filterFieldsWithPolicy(data, contextFieldFilterPolicy(httpCtx))
}

// FilterFieldsForTest 导出函数供 benchmark 测试使用
// 用于测试日志脱敏性能
func FilterFieldsForTest(data interface{}, filterPrivate bool) {
	filterFields(data, filterPrivate)
}

// ============ Private 字段路径收集 ============

// CollectAllPrivateFieldPaths 从 httpdispatcher 收集所有 private 字段的 JSONPath
// 遍历所有已注册 API 的 OutputType，收集标记为 apidoc:"HotelCode" 的字段
// 返回 JSONPath 格式的字符串数组，如 ["$.masterSupplier", "$.hotelSupplierRef[*].supplierHotelId"]
//
// 优化说明：完全复用 fieldCache，不进行额外的递归遍历
// fieldCache 已经由 httpdispatcher 在运行时构建，包含所有字段的完整信息
// 这里只需要查询缓存并构建路径即可
