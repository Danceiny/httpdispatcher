package apimeta

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsWriteOperation(t *testing.T) {
	tests := []struct {
		name       string
		methodName string
		expected   bool
	}{
		// Create operations
		{"Create method", "CreateUser", true},
		{"Add method", "AddHotel", true},
		{"Insert method", "InsertRecord", true},
		{"New method", "NewBooking", true},

		// Update operations
		{"Update method", "UpdateProfile", true},
		{"Modify method", "ModifySettings", true},
		{"Edit method", "EditContent", true},
		{"Change method", "ChangePassword", true},
		{"Set method", "SetPreference", true},

		// Delete operations
		{"Delete method", "DeleteUser", true},
		{"Remove method", "RemoveItem", true},
		{"Drop method", "DropTable", true},
		{"Clear method", "ClearCache", true},

		// Booking operations
		{"Book method", "BookHotel", true},
		{"Reserve method", "ReserveRoom", true},
		{"Confirm method", "ConfirmBooking", true},
		{"Cancel method", "CancelOrder", true},

		// Storage operations
		{"Save method", "SaveData", true},
		{"Store method", "StoreFile", true},
		{"Write method", "WriteLog", true},
		{"Put method", "PutObject", true},
		{"Post method", "PostMessage", true},

		// Process operations
		{"Send method", "SendEmail", true},
		{"Submit method", "SubmitForm", true},
		{"Process method", "ProcessPayment", true},
		{"Execute method", "ExecuteCommand", true},

		// Import/Export operations
		{"Import method", "ImportData", true},
		{"Export method", "ExportReport", true},
		{"Upload method", "UploadFile", true},
		{"Download method", "DownloadFile", true},

		// Auth operations
		{"Login method", "LoginUser", true},
		{"Logout method", "LogoutUser", true},
		{"Register method", "RegisterAccount", true},
		{"Activate method", "ActivateUser", true},

		// Control operations
		{"Lock method", "LockAccount", true},
		{"Unlock method", "UnlockAccount", true},
		{"Enable method", "EnableFeature", true},
		{"Disable method", "DisableService", true},

		// State operations
		{"Start method", "StartService", true},
		{"Stop method", "StopProcess", true},
		{"Pause method", "PauseJob", true},
		{"Resume method", "ResumeTask", true},

		// Approval operations
		{"Approve method", "ApproveRequest", true},
		{"Reject method", "RejectApplication", true},
		{"Accept method", "AcceptInvitation", true},
		{"Decline method", "DeclineOffer", true},

		// Read operations (should not be write operations)
		{"Get method", "GetUser", false},
		{"Find method", "FindHotel", false},
		{"Search method", "SearchRooms", false},
		{"List method", "ListBookings", false},
		{"Query method", "QueryData", false},
		{"Fetch method", "FetchResults", false},
		{"Load method", "LoadConfig", false},
		{"Read method", "ReadFile", false},
		{"View method", "ViewProfile", false},
		{"Show method", "ShowDetails", false},
		{"Display method", "DisplayInfo", false},
		{"Check method", "CheckAvailability", false},
		{"Validate method", "ValidateInput", false},
		{"Verify method", "VerifyToken", false},
		{"Calculate method", "CalculatePrice", false},
		{"Count method", "CountItems", false},

		// Edge cases
		{"Empty method name", "", false},
		{"Single character", "A", false},
		{"Lowercase create", "createUser", false}, // 方法名应该是大写开头
		{"Contains create but not prefix", "GetCreateTime", false},
		{"Create in middle", "UserCreateRequest", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsWriteOperation(tt.methodName)
			assert.Equal(t, tt.expected, result, "Method: %s", tt.methodName)
		})
	}
}

func TestWriteOperationPrefixes(t *testing.T) {
	// 确保所有预定义的前缀都被正确识别
	expectedPrefixes := []string{
		"Create", "Add", "Insert", "New",
		"Update", "Modify", "Edit", "Change", "Set",
		"Delete", "Remove", "Drop", "Clear",
		"Book", "Reserve", "Confirm", "Cancel",
		"Save", "Store", "Write", "Put", "Post",
		"Send", "Submit", "Process", "Execute",
		"Import", "Export", "Upload", "Download",
		"Login", "Logout", "Register", "Activate",
		"Lock", "Unlock", "Enable", "Disable",
		"Start", "Stop", "Pause", "Resume",
		"Approve", "Reject", "Accept", "Decline",
	}

	for _, prefix := range expectedPrefixes {
		t.Run("Prefix: "+prefix, func(t *testing.T) {
			// 测试前缀本身
			assert.True(t, IsWriteOperation(prefix), "Prefix %s should be recognized as write operation", prefix)

			// 测试前缀+后缀
			methodName := prefix + "Something"
			assert.True(t, IsWriteOperation(methodName), "Method %s should be recognized as write operation", methodName)
		})
	}
}

func TestWriteOperationCoverage(t *testing.T) {
	// 测试常见的业务场景
	businessScenarios := map[string]bool{
		// 用户管理
		"CreateUser": true,
		"UpdateUser": true,
		"DeleteUser": true,
		"GetUser":    false,
		"ListUsers":  false,

		// 酒店预订
		"BookHotel":     true,
		"CancelBooking": true,
		"SearchHotels":  false,
		"GetBooking":    false,

		// 支付处理
		"ProcessPayment": true,
		"RefundPayment":  false, // Refund 不在列表中，可能需要添加
		"GetPayment":     false,

		// 文件操作
		"UploadFile":   true,
		"DownloadFile": true,
		"GetFileInfo":  false,

		// 配置管理
		"SetConfig":  true,
		"GetConfig":  false,
		"LoadConfig": false,

		// 认证授权
		"LoginUser":   true,
		"LogoutUser":  true,
		"VerifyToken": false,
		"CheckAuth":   false,
	}

	for methodName, expected := range businessScenarios {
		t.Run("Business: "+methodName, func(t *testing.T) {
			result := IsWriteOperation(methodName)
			assert.Equal(t, expected, result, "Business method: %s", methodName)
		})
	}
}

func TestWriteOperationEdgeCases(t *testing.T) {
	edgeCases := map[string]bool{
		// 大小写敏感
		"create": false, // 小写不匹配
		"CREATE": false, // 全大写不匹配
		"Create": true,  // 正确的大小写

		// 空字符串和特殊字符
		"":            false,
		"123Create":   false, // 数字开头
		"_Create":     false, // 下划线开头
		"Create123":   true,  // 数字结尾
		"Create_User": true,  // 下划线分隔

		// 部分匹配
		"Creat":      false, // 不完整的前缀
		"Creates":    true,  // 以Create开头，应该被识别为写操作
		"CreateUser": true,  // 完整前缀匹配

		// 中文和特殊字符
		"Create用户":    true, // 包含中文
		"Create-User": true, // 包含连字符
	}

	for methodName, expected := range edgeCases {
		t.Run("Edge: "+methodName, func(t *testing.T) {
			result := IsWriteOperation(methodName)
			assert.Equal(t, expected, result, "Edge case method: %s", methodName)
		})
	}
}
