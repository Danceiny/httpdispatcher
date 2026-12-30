package tokenstore

import (
	"context"
	"time"
)

// Store 通用KV存储接口
// key 由上层生成并保证唯一性
// value 为序列化后的数据
// ttl 为存活时间
//
// 约定：
// - 数据不存在时返回 ErrNotFound
// - 数据已过期时返回 ErrExpired
// - 存储不可用时返回 ErrUnavailable
// - 其他错误返回原始 error
//
// 实现需确保 Update 不改变 TTL
// Refresh 仅在 ttl 延长时更新
//
// NOTE: 该接口仅描述数据层行为，不包含业务语义。
type Store interface {
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	Refresh(ctx context.Context, key string, ttl time.Duration) error
	Update(ctx context.Context, key string, value []byte) error
}
