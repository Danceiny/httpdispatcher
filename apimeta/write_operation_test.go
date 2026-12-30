package apimeta

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsWriteOperation(t *testing.T) {
	for name, want := range map[string]bool{
		"GetUser": false, "ListBookings": false, "QueryData": false,
		"SearchRooms": false, "FindHotel": false, "CountItems": false,
		"GetCreateTime": false,
		"":              false,

		"CreateUser": true, "UpdateProfile": true, "DeleteUser": true, "BookHotel": true,
		"CancelOrder": true, "ExportReport": true, "LoginUser": true, "ApproveRequest": true,

		// 名字认不出来的都当写操作：这些接口真的改过数据，却被缓存过（hotel-be#36849）。
		"RetryTenantPayout": true, "ReSendInvitation": true, "RefundPayment": true,
		"VerifyOTP": true, "BatchAddHotels": true, "ConvertQuoteToBooking": true,
	} {
		assert.Equal(t, want, IsWriteOperation(name), name)
	}
}

// 分发器先看注解再看方法名，两处用它的结果：要不要缓存响应，执行后要不要清调用方读过的缓存。
func TestOperationTypeAndCache(t *testing.T) {
	for _, tc := range []struct {
		name     string
		method   string
		comments []string
		wantOp   string
		cached   bool
	}{
		{"read by name", "GetUser", nil, "read", true},
		{"write by name", "CreateUser", nil, "write", false},
		{"unknown name", "ReSendInvitation", nil, "write", false},
		{"unknown name declared a read", "DetailOrder", []string{"// @operation: read"}, "read", true},
		{"unknown name that says how to cache", "OrderHomeFunction", []string{"// @cache: ttl=60,userLevel"}, "read", true},
		{"unknown name that switches the cache off", "Amend", []string{"// @cache: disabled"}, "write", false},
		{"declared write needs no second line", "BatchAddHotels", []string{"// @operation: write"}, "write", false},
		{"declared write under a read name", "GetOrCreateRun", []string{"// @operation: write"}, "write", false},
		{"read that must be live", "GetBulkCancelBatch", []string{"// @cache: disabled"}, "read", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := ParseMethodComment(tc.comments)
			meta.MethodName = tc.method
			ConfigureCacheForMethod(meta, tc.comments)
			assert.Equal(t, tc.wantOp, GetOperationType(meta))
			assert.Equal(t, tc.cached, !meta.CacheConfig.Disabled)
		})
	}
}
