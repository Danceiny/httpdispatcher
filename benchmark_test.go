package httpdispatcher

import (
	"reflect"
	"testing"
)

// 原始的反射实现 - 用于性能对比
func filterSensitiveFieldsOld(data interface{}, fields []string) {
	v := reflect.ValueOf(data)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	for _, f := range fields {
		field := v.FieldByName(f)
		if field.IsValid() && field.CanSet() {
			field.Set(reflect.Zero(field.Type()))
		}
	}
}

func filterPrivateFieldsOld(data interface{}) {
	v := reflect.ValueOf(data)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		tag := v.Type().Field(i).Tag.Get("apidoc")
		if tag == "HotelCode" {
			field.Set(reflect.Zero(field.Type()))
		}
	}
}

// 简单的测试结构体
type SimpleTestStruct struct {
	ID          int64  `json:"id"`
	Username    string `json:"username" sensitive:"true"`
	Password    string `json:"password"`
	Email       string `json:"email"`
	HotelCode   string `json:"hotel_code" apidoc:"HotelCode"`
	PhoneNumber string `json:"phone_number" sensitive:"1"`
	IsActive    bool   `json:"is_active"`
}

func createSimpleTestData() *SimpleTestStruct {
	return &SimpleTestStruct{
		ID:          123,
		Username:    "testuser",
		Password:    "test-only-secret123",
		Email:       "test@example.com",
		HotelCode:   "HOTEL001",
		PhoneNumber: "13800138000",
		IsActive:    true,
	}
}

// 基准测试：敏感字段过滤性能对比
func BenchmarkFilterSensitiveFieldsComparison(b *testing.B) {
	b.Run("OldImplementation", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterSensitiveFieldsOld(data, []string{"Username", "PhoneNumber"})
		}
	})

	b.Run("NewOptimizedImplementation", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterSensitiveFields(data)
		}
	})
}

// 基准测试：私有字段过滤性能对比
func BenchmarkFilterPrivateFieldsComparison(b *testing.B) {
	b.Run("OldImplementation", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterPrivateFieldsOld(data)
		}
	})

	b.Run("NewOptimizedImplementation", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterPrivateFields(data)
		}
	})
}

// 基准测试：缓存性能
func BenchmarkFieldFilterCache(b *testing.B) {
	// 预热缓存
	data := createSimpleTestData()
	filterSensitiveFields(data)

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		data := createSimpleTestData()
		filterSensitiveFields(data)
	}
}

// 基准测试：内存分配对比
func BenchmarkMemoryAllocationComparison(b *testing.B) {
	b.Run("OldImplementation_Memory", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterSensitiveFieldsOld(data, []string{"Username", "PhoneNumber"})
			filterPrivateFieldsOld(data)
		}
	})

	b.Run("NewOptimizedImplementation_Memory", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			data := createSimpleTestData()
			filterSensitiveFields(data)
			filterPrivateFields(data)
		}
	})
}

// 基准测试：并发场景
func BenchmarkConcurrentFilterComparison(b *testing.B) {
	b.Run("OldImplementation_Concurrent", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				data := createSimpleTestData()
				filterSensitiveFieldsOld(data, []string{"Username", "PhoneNumber"})
			}
		})
	})

	b.Run("NewOptimizedImplementation_Concurrent", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				data := createSimpleTestData()
				filterSensitiveFields(data)
			}
		})
	})
}
