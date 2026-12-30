package httpdispatcher

import (
	"context"
	"reflect"
	"testing"
)

func TestGenerateRequestHash(t *testing.T) {
	// 创建 ServiceDispatcher 实例用于测试
	dispatcher := &ServiceDispatcher{}

	// 测试用例1: 相同的请求应该生成相同的哈希
	req1 := &MockHotelListReq{
		MockPageReq: MockPageReq{
			PageNum:  1,
			PageSize: 10,
			Filter:   "hotel",
		},
		CityId:   "beijing",
		CheckIn:  "2024-01-01",
		CheckOut: "2024-01-02",
	}

	req2 := &MockHotelListReq{
		MockPageReq: MockPageReq{
			PageNum:  1,
			PageSize: 10,
			Filter:   "hotel",
		},
		CityId:   "beijing",
		CheckIn:  "2024-01-01",
		CheckOut: "2024-01-02",
	}

	hash1, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req1))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}

	hash2, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req2))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}

	if hash1 != hash2 {
		t.Errorf("Expected same hash for same request, but got different hashes: %s vs %s", hash1, hash2)
	}

	t.Logf("Hash for identical request 1: %s", hash1)
	t.Logf("Hash for identical request 2: %s", hash2)

	// 测试用例2: 不同的 pageNum 应该生成不同的哈希
	req3 := &MockHotelListReq{
		MockPageReq: MockPageReq{
			PageNum:  2, // 不同的页码
			PageSize: 10,
			Filter:   "hotel",
		},
		CityId:   "beijing",
		CheckIn:  "2024-01-01",
		CheckOut: "2024-01-02",
	}

	hash3, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req3))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}

	if hash1 == hash3 {
		t.Errorf("Expected different hashes for different pageNum, but got the same hash: %s", hash1)
	}

	t.Logf("Hash for pageNum=1: %s", hash1)
	t.Logf("Hash for pageNum=2: %s", hash3)

	// 测试用例3: 不同的 pageSize 应该生成不同的哈希
	req4 := &MockHotelListReq{
		MockPageReq: MockPageReq{
			PageNum:  1,
			PageSize: 20, // 不同的页面大小
			Filter:   "hotel",
		},
		CityId:   "beijing",
		CheckIn:  "2024-01-01",
		CheckOut: "2024-01-02",
	}

	hash4, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req4))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}

	if hash1 == hash4 {
		t.Errorf("Expected different hashes for different pageSize, but got the same hash: %s", hash1)
	}

	t.Logf("Hash for pageSize=10: %s", hash1)
	t.Logf("Hash for pageSize=20: %s", hash4)

	// 测试用例4: 不同的过滤器应该生成不同的哈希
	req5 := &MockHotelListReq{
		MockPageReq: MockPageReq{
			PageNum:  1,
			PageSize: 10,
			Filter:   "resort", // 不同的过滤器
		},
		CityId:   "beijing",
		CheckIn:  "2024-01-01",
		CheckOut: "2024-01-02",
	}

	hash5, err := dispatcher.generateRequestHash(context.Background(), reflect.ValueOf(req5))
	if err != nil {
		t.Fatalf("generateRequestHash failed: %v", err)
	}

	if hash1 == hash5 {
		t.Errorf("Expected different hashes for different filter, but got the same hash: %s", hash1)
	}

	t.Logf("Hash for filter='hotel': %s", hash1)
	t.Logf("Hash for filter='resort': %s", hash5)
}
