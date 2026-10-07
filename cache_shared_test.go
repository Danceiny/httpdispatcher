package httpdispatcher

// MockPageReq 用于测试分页请求
type MockPageReq struct {
	PageNum  int64  `json:"pageNum"`
	PageSize int64  `json:"pageSize"`
	Filter   string `json:"filter"`
}

// MockHotelListReq 模拟酒店列表请求
type MockHotelListReq struct {
	MockPageReq
	CityId   string `json:"cityId"`
	CheckIn  string `json:"checkIn"`
	CheckOut string `json:"checkOut"`
}
