package httpdispatcher

import (
	"reflect"
	"testing"
)

// TestGetOrBuildFieldCacheConcurrency 测试并发构建缓存
// 验证：多个 goroutine 同时构建不同类型的缓存不会出问题
func TestGetOrBuildFieldCacheConcurrency(t *testing.T) {
	// 1. 清空缓存
	clearFieldFilterCache()

	// 2. 定义多个不同的类型
	types := []reflect.Type{
		reflect.TypeOf(struct {
			Field1 string `json:"field1" apidoc:"HotelCode"`
		}{}),
		reflect.TypeOf(struct {
			Field2 string `json:"field2" apidoc:"HotelCode"`
		}{}),
		reflect.TypeOf(struct {
			Field3 string `json:"field3" apidoc:"HotelCode"`
		}{}),
	}

	// 3. 并发调用 getOrBuildFieldCache
	done := make(chan bool, len(types))
	for _, typ := range types {
		go func(t reflect.Type) {
			_ = getOrBuildFieldCache(t)
			done <- true
		}(typ)
	}

	// 4. 等待所有 goroutine 完成
	for i := 0; i < len(types); i++ {
		<-done
	}

	// 5. 验证所有类型的缓存都已构建
	stats := getFieldFilterCacheStats()
	cacheSize := stats["cache_size"].(int)
	if cacheSize != len(types) {
		t.Errorf("Expected cache size %d, got %d", len(types), cacheSize)
	}
}
