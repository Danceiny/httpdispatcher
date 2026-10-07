package httpdispatcher

import (
	"reflect"
	"testing"
)

// BenchmarkCollectPrivatePathsFromType 性能测试 - 递归收集类型路径
func BenchmarkCollectPrivatePathsFromType(b *testing.B) {
	type DeepNested struct {
		DeepPrivate string `json:"deepPrivate" apidoc:"HotelCode"`
	}

	type NestedStruct struct {
		PrivateField string       `json:"privateField" apidoc:"HotelCode"`
		DeepNested   *DeepNested  `json:"deepNested" apidoc:"HotelCode"`
		NestedArray  []DeepNested `json:"nestedArray" apidoc:"HotelCode"`
	}

	type TestStruct struct {
		MasterSupplier int            `json:"masterSupplier" apidoc:"HotelCode"`
		Nested         *NestedStruct  `json:"nested" apidoc:"HotelCode"`
		NestedArray    []NestedStruct `json:"nestedArray" apidoc:"HotelCode"`
	}

	typ := reflect.TypeOf(TestStruct{})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = collectPrivatePathsFromType(typ, "$")
	}
}

// BenchmarkGetJSONTag 性能测试 - JSON tag 获取
func BenchmarkGetJSONTag(b *testing.B) {
	type TestStruct struct {
		SimpleField   string `json:"simple"`
		WithOmitEmpty string `json:"withOmitEmpty,omitempty"`
		NoTag         string
		Hyphenated    string `json:"-"`
		CustomName    string `json:"customName,omitempty"`
	}

	typ := reflect.TypeOf(TestStruct{})
	fieldNames := []string{"SimpleField", "WithOmitEmpty", "NoTag", "Hyphenated", "CustomName"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, fieldName := range fieldNames {
			_ = getJSONTag(typ, fieldName)
		}
	}
}

// BenchmarkIsStructOrSliceOfStruct 性能测试 - 类型检查
func BenchmarkIsStructOrSliceOfStruct(b *testing.B) {
	type TestStruct struct{}

	types := []reflect.Type{
		reflect.TypeOf(TestStruct{}),
		reflect.TypeOf(&TestStruct{}),
		reflect.TypeOf([]TestStruct{}),
		reflect.TypeOf([]*TestStruct{}),
		reflect.TypeOf([]string{}),
		reflect.TypeOf("string"),
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, typ := range types {
			_ = isStructOrSliceOfStruct(typ)
		}
	}
}

// BenchmarkGetOrBuildFieldCache 性能测试 - 字段缓存
func BenchmarkGetOrBuildFieldCache(b *testing.B) {
	type TestStruct struct {
		PrivateField string `json:"privateField" apidoc:"HotelCode"`
		PublicField  string `json:"publicField"`
	}

	typ := reflect.TypeOf(TestStruct{})

	// 预热缓存
	_ = getOrBuildFieldCache(typ)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = getOrBuildFieldCache(typ)
	}
}

// BenchmarkGetOrBuildFieldCache_MissingCache 性能测试 - 缓存未命中
func BenchmarkGetOrBuildFieldCache_MissingCache(b *testing.B) {
	type TestStruct struct {
		PrivateField string `json:"privateField" apidoc:"HotelCode"`
		PublicField  string `json:"publicField"`
	}

	typ := reflect.TypeOf(TestStruct{})

	// 每次迭代前清除缓存
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clearFieldFilterCache()
		_ = getOrBuildFieldCache(typ)
	}
}
