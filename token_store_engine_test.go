package httpdispatcher

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGenerateTokenID 测试tokenID生成
func TestGenerateTokenID(t *testing.T) {
	// 生成多个tokenID，确保唯一性
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id, err := generateTokenID()
		require.NoError(t, err)
		require.NotEmpty(t, id)

		// 检查唯一性
		assert.False(t, ids[id], "生成的tokenID应该是唯一的")
		ids[id] = true

		// 检查长度合理（base64编码的32字节应该约43字符）
		assert.GreaterOrEqual(t, len(id), 40)
		assert.LessOrEqual(t, len(id), 50)
	}
}
