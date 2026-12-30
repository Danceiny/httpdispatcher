package tokenstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	red "github.com/redis/go-redis/v9"
)

// Client is the part of a Redis client RedisStore uses. go-zero's *redis.Redis
// satisfies it as it is, and so would any client that offers these four calls.
// GetCtx reports a missing key either the way go-zero does (an empty string and
// a nil error) or as an error for which errors.Is(err, red.Nil) holds; Get
// treats both as "not found".
type Client interface {
	GetCtx(ctx context.Context, key string) (string, error)
	SetexCtx(ctx context.Context, key, value string, seconds int) error
	DelCtx(ctx context.Context, keys ...string) (int, error)
	EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error)
}

// RedisStore 基于Redis的存储实现
// key 为完整的Redis key
// value 为序列化后的数据
// ttl 为过期时间
//
// NOTE: 仅处理KV存储，不负责业务扩展数据结构。
type RedisStore struct {
	cache Client
}

// NewRedisStore 创建Redis存储
func NewRedisStore(cache Client) *RedisStore {
	return &RedisStore{cache: cache}
}

// Set 存储数据
func (s *RedisStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := s.cache.SetexCtx(ctx, key, string(value), int(ttl.Seconds())); err != nil {
		return fmt.Errorf("%w: set failed: %v", ErrUnavailable, err)
	}
	return nil
}

// Get 加载数据
func (s *RedisStore) Get(ctx context.Context, key string) ([]byte, error) {
	val, err := s.cache.GetCtx(ctx, key)
	if err != nil {
		if errors.Is(err, red.Nil) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
		}
		return nil, fmt.Errorf("%w: get failed: %v", ErrUnavailable, err)
	}
	if val == "" {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}
	return []byte(val), nil
}

// Delete 删除数据
func (s *RedisStore) Delete(ctx context.Context, key string) error {
	if _, err := s.cache.DelCtx(ctx, key); err != nil {
		return fmt.Errorf("%w: delete failed: %v", ErrUnavailable, err)
	}
	return nil
}

// Refresh 刷新TTL
func (s *RedisStore) Refresh(ctx context.Context, key string, ttl time.Duration) error {
	requestedTTLSeconds := int(ttl.Seconds())
	script := `
		local currentTTL = redis.call('TTL', KEYS[1])
		if currentTTL <= 0 then
			return -1
		end

		local requestedTTL = tonumber(ARGV[1])
		if currentTTL > requestedTTL then
			return 0
		end

		redis.call('EXPIRE', KEYS[1], requestedTTL)
		return 1
	`

	res, err := s.cache.EvalCtx(ctx, script, []string{key}, requestedTTLSeconds)
	if err != nil {
		return fmt.Errorf("%w: refresh failed: %v", ErrUnavailable, err)
	}

	if val, ok := res.(int64); ok && val == -1 {
		return fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}

	return nil
}

// Update 更新数据（不改变TTL）
func (s *RedisStore) Update(ctx context.Context, key string, value []byte) error {
	// 使用 Lua 脚本保证读取 TTL 和更新操作的原子性
	// 避免并发 Refresh 导致的 TTL 被覆盖问题
	script := `
		local ttl = redis.call('TTL', KEYS[1])
		if ttl == -1 then
			redis.call('SET', KEYS[1], ARGV[1])
			return 1
		elseif ttl == -2 then
			return -1
		end
		redis.call('SETEX', KEYS[1], ttl, ARGV[1])
		return 1
	`
	res, err := s.cache.EvalCtx(ctx, script, []string{key}, string(value))
	if err != nil {
		return fmt.Errorf("%w: update failed: %v", ErrUnavailable, err)
	}

	// 根据 Lua 脚本返回值判断结果
	if val, ok := res.(int64); ok && val == -1 {
		return fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}

	return nil
}

var _ Store = (*RedisStore)(nil)
