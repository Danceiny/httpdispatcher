package httpdispatcher

// 测试用的结构体
type TestStruct struct {
	ID          int64  `json:"id"`
	Username    string `json:"username" sensitive:"true"`
	Password    string `json:"password"`
	Email       string `json:"email"`
	HotelCode   string `json:"hotel_code" apidoc:"HotelCode"`
	PhoneNumber string `json:"phone_number" sensitive:"1"`
	IsActive    bool   `json:"is_active"`
	Data        Data   `json:"data"`
}

type Data struct {
	HotelCode string `json:"hotel_code" apidoc:"HotelCode"`
}

type TestStructPtr struct {
	ID       *int64  `json:"id"`
	Username *string `json:"username" sensitive:"true"`
	Password *string `json:"password"`
}

type TestStructNested struct {
	User      TestStruct `json:"user"`
	Timestamp int64      `json:"timestamp"`
	Secret    string     `json:"secret" sensitive:"true"`
}

// 基准测试用的辅助函数
func createTestData() *TestStruct {
	return &TestStruct{
		ID:          123,
		Username:    "testuser",
		Password:    "test-only-secret123",
		Email:       "test@example.com",
		HotelCode:   "HOTEL001",
		PhoneNumber: "13800138000",
		IsActive:    true,
	}
}
