package httpdispatcher

import (
	"reflect"
	"testing"
)

// TestCollectPrivatePathsFromType 测试递归收集类型中的 private 字段
func TestCollectPrivatePathsFromType(t *testing.T) {
	type NestedStruct struct {
		SupplierHotelId string `json:"supplierHotelId" apidoc:"HotelCode"`
		Name            string `json:"name"`
	}

	type TestStruct struct {
		MasterSupplier  int            `json:"masterSupplier" apidoc:"HotelCode"`
		SupplierRef     *NestedStruct  `json:"supplierRef" apidoc:"HotelCode"`
		SupplierRefList []NestedStruct `json:"supplierRefList"`
		PublicField     string         `json:"publicField"`
	}

	type PointerStruct struct {
		Field *NestedStruct `json:"field" apidoc:"HotelCode"`
	}

	tests := []struct {
		name          string
		typ           reflect.Type
		prefix        string
		expectedPaths []string
	}{
		{
			name:   "Simple struct with private fields",
			typ:    reflect.TypeOf(TestStruct{}),
			prefix: "$",
			expectedPaths: []string{
				"$.masterSupplier",
				"$.supplierRef",
				"$.supplierRef.supplierHotelId",
			},
		},
		{
			name:   "Pointer to struct",
			typ:    reflect.TypeOf(&TestStruct{}),
			prefix: "$",
			expectedPaths: []string{
				"$.masterSupplier",
				"$.supplierRef",
				"$.supplierRef.supplierHotelId",
			},
		},
		{
			name:          "Non-struct type should return empty",
			typ:           reflect.TypeOf("string"),
			prefix:        "$",
			expectedPaths: []string{},
		},
		{
			name:   "Pointer to nested struct",
			typ:    reflect.TypeOf(PointerStruct{}),
			prefix: "$",
			expectedPaths: []string{
				"$.field",
				"$.field.supplierHotelId",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := collectPrivatePathsFromType(tt.typ, tt.prefix)

			if len(paths) != len(tt.expectedPaths) {
				t.Errorf("Expected %d paths, got %d: %v",
					len(tt.expectedPaths), len(paths), paths)
			}

			for _, expected := range tt.expectedPaths {
				found := false
				for _, p := range paths {
					if p == expected {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Expected path %s not found in %v", expected, paths)
				}
			}
		})
	}
}

// TestCollectNestedPaths 测试处理嵌套结构（结构体和数组）
func TestCollectNestedPaths(t *testing.T) {
	type DeepNested struct {
		DeepSecret string `json:"deepSecret" apidoc:"HotelCode"`
	}

	type Nested struct {
		Secret string      `json:"secret" apidoc:"HotelCode"`
		Deep   *DeepNested `json:"deep" apidoc:"HotelCode"`
	}

	type ArrayStruct struct {
		Field string `json:"field"`
	}

	tests := []struct {
		name          string
		fieldType     reflect.Type
		currentPath   string
		expectedPaths []string
	}{
		{
			name:        "Array of structs",
			fieldType:   reflect.TypeOf([]Nested{}),
			currentPath: "$.items",
			expectedPaths: []string{
				"$.items[*].secret",
				"$.items[*].deep",
				"$.items[*].deep.deepSecret",
			},
		},
		{
			name:        "Nested struct pointer",
			fieldType:   reflect.TypeOf(&Nested{}),
			currentPath: "$.nested",
			expectedPaths: []string{
				"$.nested.secret",
				"$.nested.deep",
				"$.nested.deep.deepSecret",
			},
		},
		{
			name:        "Array of pointers",
			fieldType:   reflect.TypeOf([]*Nested{}),
			currentPath: "$.items",
			expectedPaths: []string{
				"$.items[*].secret",
				"$.items[*].deep",
				"$.items[*].deep.deepSecret",
			},
		},
		{
			name:          "Primitive type should return empty",
			fieldType:     reflect.TypeOf("string"),
			currentPath:   "$.field",
			expectedPaths: []string{},
		},
		{
			name:          "Array of primitives",
			fieldType:     reflect.TypeOf([]string{}),
			currentPath:   "$.tags",
			expectedPaths: []string{},
		},
		{
			name:          "Array of structs without private fields",
			fieldType:     reflect.TypeOf([]ArrayStruct{}),
			currentPath:   "$.items",
			expectedPaths: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := collectNestedPaths(tt.fieldType, tt.currentPath)

			if len(paths) != len(tt.expectedPaths) {
				t.Errorf("Expected %d paths, got %d: %v",
					len(tt.expectedPaths), len(paths), paths)
			}

			for _, expected := range tt.expectedPaths {
				found := false
				for _, p := range paths {
					if p == expected {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Expected path %s not found in %v", expected, paths)
				}
			}
		})
	}
}

// TestGetJSONTag 测试获取字段的 json tag
func TestGetJSONTag(t *testing.T) {
	type TestStruct struct {
		SimpleField   string `json:"simple"`
		WithOmitEmpty string `json:"withOmitEmpty,omitempty"`
		NoTag         string
		Hyphenated    string `json:"-"`
		CustomName    string `json:"customName,omitempty"`
		PrivateField  string `json:"privateField,omitempty"`
	}

	tests := []struct {
		name        string
		fieldName   string
		expectedTag string
	}{
		{"Simple field", "SimpleField", "simple"},
		{"With omitempty", "WithOmitEmpty", "withOmitEmpty"},
		{"No tag", "NoTag", ""},
		{"Hyphenated tag", "Hyphenated", ""},
		{"Custom with omitempty", "CustomName", "customName"},
		{"Private field", "PrivateField", "privateField"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag := getJSONTag(reflect.TypeOf(TestStruct{}), tt.fieldName)
			if tag != tt.expectedTag {
				t.Errorf("Expected tag %s, got %s", tt.expectedTag, tag)
			}
		})
	}
}

// TestIsStructOrSliceOfStruct 测试判断是否是结构体或结构体切片
func TestIsStructOrSliceOfStruct(t *testing.T) {
	type TestStruct struct{}

	tests := []struct {
		name     string
		typ      reflect.Type
		expected bool
	}{
		{"Struct", reflect.TypeOf(TestStruct{}), true},
		{"Pointer to struct", reflect.TypeOf(&TestStruct{}), true}, // Changed: should return true
		{"Slice of structs", reflect.TypeOf([]TestStruct{}), true},
		{"Slice of pointers", reflect.TypeOf([]*TestStruct{}), true},
		{"Slice of primitives", reflect.TypeOf([]string{}), false},
		{"Array of structs", reflect.TypeOf([5]TestStruct{}), true},
		{"Map", reflect.TypeOf(map[string]int{}), false},
		{"Primitive", reflect.TypeOf("string"), false},
		{"Int", reflect.TypeOf(42), false},
		{"Bool", reflect.TypeOf(true), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isStructOrSliceOfStruct(tt.typ)
			if result != tt.expected {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}
