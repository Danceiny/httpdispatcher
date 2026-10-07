package httpdispatcher

import (
	"reflect"
	"testing"
)

// 测试结构体定义
type BaseStruct struct {
	ID       int64 `sensitive:"true"`
	Name     string
	Password string `apidoc:"HotelCode"`
}

type ExtendedStruct struct {
	BaseStruct // 匿名字段
	Email      string
	ID         int64 // 与外层ID冲突，应该优先使用外层字段
}

type DeepNestedStruct struct {
	ExtendedStruct // 匿名字段
	Phone          string
	Age            int64 `sensitive:"true"`
}

type ComplexStruct struct {
	BaseStruct
	ExtendedStruct // 多重匿名字段
	CustomField    string
}

func TestCollectFieldsWithAnonymous(t *testing.T) {
	tests := []struct {
		name     string
		dataType reflect.Type
		expected map[string]fieldInfo
	}{
		{
			name:     "BaseStruct",
			dataType: reflect.TypeOf(BaseStruct{}),
			expected: map[string]fieldInfo{
				"ID":       {index: 0, fieldType: reflect.TypeOf(int64(0)), permission: PermissionSensitive, accessPath: []int{0}},
				"Name":     {index: 1, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{1}},
				"Password": {index: 2, fieldType: reflect.TypeOf(""), permission: PermissionPrivate, accessPath: []int{2}},
			},
		},
		{
			name:     "ExtendedStruct",
			dataType: reflect.TypeOf(ExtendedStruct{}),
			expected: map[string]fieldInfo{
				"ID":       {index: 2, fieldType: reflect.TypeOf(int64(0)), permission: PermissionPublic, accessPath: []int{2}}, // 外层字段优先
				"Name":     {index: 0, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{0, 1}},    // 来自匿名字段
				"Password": {index: 0, fieldType: reflect.TypeOf(""), permission: PermissionPrivate, accessPath: []int{0, 2}},   // 来自匿名字段
				"Email":    {index: 1, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{1}},
			},
		},
		{
			name:     "DeepNestedStruct",
			dataType: reflect.TypeOf(DeepNestedStruct{}),
			expected: map[string]fieldInfo{
				"ID":       {index: 0, fieldType: reflect.TypeOf(int64(0)), permission: PermissionPublic, accessPath: []int{0, 2}}, // 来自中层匿名字段
				"Name":     {index: 0, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{0, 0, 1}},    // 来自深层匿名字段
				"Password": {index: 0, fieldType: reflect.TypeOf(""), permission: PermissionPrivate, accessPath: []int{0, 0, 2}},   // 来自深层匿名字段
				"Email":    {index: 0, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{0, 1}},       // 来自中层匿名字段
				"Phone":    {index: 1, fieldType: reflect.TypeOf(""), permission: PermissionPublic, accessPath: []int{1}},
				"Age":      {index: 2, fieldType: reflect.TypeOf(int64(0)), permission: PermissionSensitive, accessPath: []int{2}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields := collectFieldsWithAnonymous(tt.dataType)

			// 检查字段数量
			if len(fields) != len(tt.expected) {
				t.Errorf("Expected %d fields, got %d", len(tt.expected), len(fields))
			}

			// 检查每个字段
			for fieldName, expectedInfo := range tt.expected {
				actualInfo, exists := fields[fieldName]
				if !exists {
					t.Errorf("Field %s not found", fieldName)
					continue
				}

				if actualInfo.permission != expectedInfo.permission {
					t.Errorf("Field %s: expected permission %v, got %v", fieldName, expectedInfo.permission, actualInfo.permission)
				}

				if actualInfo.fieldType != expectedInfo.fieldType {
					t.Errorf("Field %s: expected type %v, got %v", fieldName, expectedInfo.fieldType, actualInfo.fieldType)
				}

				// 检查访问路径
				if len(actualInfo.accessPath) != len(expectedInfo.accessPath) {
					t.Errorf("Field %s: expected access path %v, got %v", fieldName, expectedInfo.accessPath, actualInfo.accessPath)
				} else {
					for i, expectedIndex := range expectedInfo.accessPath {
						if actualInfo.accessPath[i] != expectedIndex {
							t.Errorf("Field %s: expected access path %v, got %v", fieldName, expectedInfo.accessPath, actualInfo.accessPath)
							break
						}
					}
				}
			}
		})
	}
}

func TestGetFieldByPath(t *testing.T) {
	// 创建测试数据
	data := DeepNestedStruct{
		ExtendedStruct: ExtendedStruct{
			BaseStruct: BaseStruct{
				ID:       123,
				Name:     "test",
				Password: "secret",
			},
			Email: "test@example.com",
			ID:    456,
		},
		Phone: "1234567890",
		Age:   30,
	}

	v := reflect.ValueOf(data)

	tests := []struct {
		name     string
		path     []int
		expected interface{}
	}{
		{
			name:     "Direct field - Phone",
			path:     []int{1},
			expected: "1234567890",
		},
		{
			name:     "Direct field - Age",
			path:     []int{2},
			expected: int64(30),
		},
		{
			name:     "Anonymous field - Email",
			path:     []int{0, 1},
			expected: "test@example.com",
		},
		{
			name:     "Deep anonymous field - Name",
			path:     []int{0, 0, 1},
			expected: "test",
		},
		{
			name:     "Deep anonymous field - Password",
			path:     []int{0, 0, 2},
			expected: "secret",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field := getFieldByPath(v, tt.path)
			if !field.IsValid() {
				t.Errorf("Field is not valid for path %v", tt.path)
				return
			}

			actual := field.Interface()
			if actual != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, actual)
			}
		})
	}
}

func TestFieldFilteringWithAnonymous(t *testing.T) {
	// 创建测试数据
	// 注意：ExtendedStruct.ID 没有 sensitive 标签，但 BaseStruct.ID 有
	// 根据字段提升规则，外层字段优先，所以 ExtendedStruct.ID 不会被过滤
	data := &ExtendedStruct{
		BaseStruct: BaseStruct{
			ID:       123, // sensitive:"true"，但被外层 ID 覆盖
			Name:     "test",
			Password: "secret", // apidoc:"HotelCode"
		},
		Email: "test@example.com",
		ID:    456, // 外层字段，无敏感标签，不会被过滤
	}

	// 测试敏感字段过滤（基于 struct tag）
	filterSensitiveFields(data)

	// ExtendedStruct.ID 没有 sensitive 标签，所以不会被过滤
	// 外层字段优先覆盖了匿名字段的 BaseStruct.ID
	if data.ID != 456 {
		t.Errorf("Expected ID to be 456 (not filtered, no sensitive tag), got %d", data.ID)
	}

	// Name字段应该保持不变
	if data.Name != "test" {
		t.Errorf("Expected Name to be 'test', got '%s'", data.Name)
	}

	// Email字段应该保持不变
	if data.Email != "test@example.com" {
		t.Errorf("Expected Email to be 'test@example.com', got '%s'", data.Email)
	}
}

func TestPrivateFieldFilteringWithAnonymous(t *testing.T) {
	// 创建测试数据
	data := &ExtendedStruct{
		BaseStruct: BaseStruct{
			ID:       123,
			Name:     "test",
			Password: "secret",
		},
		Email: "test@example.com",
		ID:    456,
	}

	// 测试私有字段过滤
	filterPrivateFields(data)

	// Password字段应该被过滤（来自匿名字段）
	if data.Password != "" {
		t.Errorf("Expected Password to be filtered, got '%s'", data.Password)
	}

	// 其他字段应该保持不变
	if data.ID != 456 {
		t.Errorf("Expected ID to be 456, got %d", data.ID)
	}

	if data.Name != "test" {
		t.Errorf("Expected Name to be 'test', got '%s'", data.Name)
	}

	if data.Email != "test@example.com" {
		t.Errorf("Expected Email to be 'test@example.com', got '%s'", data.Email)
	}
}

func TestFieldCachePerformance(t *testing.T) {
	// 测试缓存性能
	dataType := reflect.TypeOf(DeepNestedStruct{})

	// 第一次调用
	fields1 := getOrBuildFieldCache(dataType)

	// 第二次调用应该使用缓存
	fields2 := getOrBuildFieldCache(dataType)

	// 两次调用应该返回相同的map
	if len(fields1) != len(fields2) {
		t.Errorf("Cached result differs from first call")
	}

	// 验证缓存统计
	stats := getFieldFilterCacheStats()
	if stats["cache_size"].(int) == 0 {
		t.Errorf("Expected cache to contain at least one entry")
	}

	// 清理缓存
	clearFieldFilterCache()

	// 验证缓存被清理
	stats = getFieldFilterCacheStats()
	if stats["cache_size"].(int) != 0 {
		t.Errorf("Expected cache to be empty after clearing")
	}
}

// 测试指针类型和非结构体类型的处理
func TestNonStructTypes(t *testing.T) {
	tests := []struct {
		name     string
		dataType reflect.Type
		expected int // 期望的字段数量
	}{
		{
			name:     "Pointer to struct",
			dataType: reflect.TypeOf(&BaseStruct{}),
			expected: 3, // ID, Name, Password
		},
		{
			name:     "Interface type",
			dataType: reflect.TypeOf((*interface{})(nil)).Elem(),
			expected: 0,
		},
		{
			name:     "Slice type",
			dataType: reflect.TypeOf([]string{}),
			expected: 0,
		},
		{
			name:     "Map type",
			dataType: reflect.TypeOf(map[string]int{}),
			expected: 0,
		},
		{
			name:     "Primitive type",
			dataType: reflect.TypeOf(""),
			expected: 0,
		},
		{
			name:     "Function type",
			dataType: reflect.TypeOf(func() {}),
			expected: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 这个调用不应该panic
			fields := collectFieldsWithAnonymous(tt.dataType)

			if len(fields) != tt.expected {
				t.Errorf("Expected %d fields, got %d", tt.expected, len(fields))
			}
		})
	}
}

// 测试指针类型字段过滤
func TestPointerTypeFieldFiltering(t *testing.T) {
	// 测试指针类型的字段过滤
	data := &BaseStruct{
		ID:       123, // sensitive:"true"
		Name:     "test",
		Password: "secret", // apidoc:"HotelCode"
	}

	// 测试敏感字段过滤（基于 struct tag）
	filterSensitiveFields(data)

	// ID字段有 sensitive:"true" 标签，应该被过滤
	if data.ID != 0 {
		t.Errorf("Expected ID to be filtered (sensitive:true), got %d", data.ID)
	}

	// Name字段应该保持不变（无敏感标签）
	if data.Name != "test" {
		t.Errorf("Expected Name to be 'test', got '%s'", data.Name)
	}

	// Password字段应该保持不变（apidoc:"HotelCode" 是私有标签，不是敏感标签）
	if data.Password != "secret" {
		t.Errorf("Expected Password to be 'secret', got '%s'", data.Password)
	}
}
