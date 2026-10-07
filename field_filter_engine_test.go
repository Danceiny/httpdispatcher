package httpdispatcher

import "testing"

// 基准测试：敏感字段过滤性能
func BenchmarkFilterSensitiveFields(b *testing.B) {
	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		data := createTestData()
		filterSensitiveFields(data)
	}
}

// 基准测试：私有字段过滤性能
func BenchmarkFilterPrivateFields(b *testing.B) {
	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		data := createTestData()
		filterPrivateFields(data)
	}
}

// 基准测试：多类型混合性能
func BenchmarkMultiTypeFilter(b *testing.B) {
	types := []interface{}{
		&TestStruct{Username: "user1"},
		&TestStructPtr{Username: stringPtr("user2")},
		&TestStructNested{User: TestStruct{Username: "user3"}},
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		data := types[i%len(types)]
		filterSensitiveFields(data)
	}
}

// 辅助函数
func stringPtr(s string) *string {
	return &s
}
