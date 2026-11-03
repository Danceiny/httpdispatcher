package tokenstore

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// FailoverStore 主存储 + 内存降级存储
// 主存储不可用时自动回退到内存
// 对于主存储不可用期间写入的key，在主存储恢复后仍可在本机继续读写
// 但不会绕过主存储中已失效的key
//
// NOTE: 该实现仅保证单实例内的连续性，不保证跨实例一致性。
type FailoverStore struct {
	primary      Store
	fallback     *MemoryStore
	ttlFromValue func(value []byte) time.Duration
}

// NewFailoverStore 创建FailoverStore
// ttlFromValue 可选，用于在主存储 Get 命中时回填内存的 TTL 计算
func NewFailoverStore(primary Store, fallback *MemoryStore, ttlFromValue func(value []byte) time.Duration) *FailoverStore {
	return &FailoverStore{
		primary:      primary,
		fallback:     fallback,
		ttlFromValue: ttlFromValue,
	}
}

// Set 存储数据，优先主存储，失败降级内存
func (s *FailoverStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	primaryErr := s.primary.Set(ctx, key, value, ttl)
	if primaryErr == nil {
		if s.fallback != nil {
			if err := s.fallback.SetWithOrigin(ctx, key, value, ttl, true); err != nil {
				lg.Warnc(ctx, "token store fallback cache failed: %v", err)
			}
		}
		return nil
	}

	if s.fallback == nil {
		return primaryErr
	}

	lg.Warnc(ctx, "token store primary failed, using memory fallback: %v", primaryErr)
	if err := s.fallback.SetWithOrigin(ctx, key, value, ttl, false); err != nil {
		return fmt.Errorf("set failed: primary=%v fallback=%v", primaryErr, err)
	}
	return nil
}

// Get 加载数据，主存储失败时回退内存
func (s *FailoverStore) Get(ctx context.Context, key string) ([]byte, error) {
	value, err := s.primary.Get(ctx, key)
	if err == nil {
		if s.fallback != nil {
			if s.ttlFromValue != nil {
				ttl := s.ttlFromValue(value)
				if ttl > 0 {
					if err := s.fallback.SetWithOrigin(ctx, key, value, ttl, true); err != nil {
						lg.Warnc(ctx, "token store fallback cache failed: %v", err)
					}
				}
			}
		}
		return value, nil
	}

	if s.fallback == nil {
		return nil, err
	}

	if IsUnavailable(err) {
		memValue, _, memErr := s.fallback.GetWithMeta(ctx, key)
		if memErr == nil {
			lg.Warnc(ctx, "token store unavailable, using memory fallback, err=%v", err)
			return memValue, nil
		}
		return nil, ErrUnavailable
	}

	if IsMissing(err) {
		memValue, primaryStored, memErr := s.fallback.GetWithMeta(ctx, key)
		if memErr != nil {
			lg.Infoc(ctx, "token store: no entry in primary or memory for key=%s (authoritative miss, primary missing): %v", logSafeKey(key), memErr)
		} else if !primaryStored {
			return memValue, nil
		}
		if IsExpired(err) {
			return nil, ErrExpired
		}
		return nil, ErrNotFound
	}

	return nil, err
}

// Delete 删除数据
func (s *FailoverStore) Delete(ctx context.Context, key string) error {
	err := s.primary.Delete(ctx, key)
	if err == nil {
		if s.fallback != nil {
			if fallbackErr := s.fallback.Delete(ctx, key); fallbackErr != nil {
				lg.Warnc(ctx, "token store fallback delete failed for key=%s: %v", logSafeKey(key), fallbackErr)
			}
		}
		return nil
	}

	if s.fallback == nil {
		return err
	}

	if IsUnavailable(err) {
		if fallbackErr := s.fallback.Delete(ctx, key); fallbackErr != nil {
			lg.Warnc(ctx, "token store fallback delete failed while primary unavailable for key=%s: %v", logSafeKey(key), fallbackErr)
		}
		return ErrUnavailable
	}
	if IsMissing(err) {
		if s.fallback.IsMemoryOnly(key) {
			return s.fallback.Delete(ctx, key)
		}
		if IsExpired(err) {
			return ErrExpired
		}
		return ErrNotFound
	}
	return err
}

// Refresh 刷新TTL
func (s *FailoverStore) Refresh(ctx context.Context, key string, ttl time.Duration) error {
	err := s.primary.Refresh(ctx, key, ttl)
	if err == nil {
		if s.fallback != nil {
			if fallbackErr := s.fallback.Refresh(ctx, key, ttl); fallbackErr != nil {
				lg.Warnc(ctx, "token store fallback refresh failed for key=%s: %v", logSafeKey(key), fallbackErr)
			}
		}
		return nil
	}

	if s.fallback == nil {
		return err
	}

	if IsUnavailable(err) {
		if err := s.fallback.Refresh(ctx, key, ttl); err == nil {
			return nil
		}
		return ErrUnavailable
	}
	if IsMissing(err) {
		if s.fallback.IsMemoryOnly(key) {
			return s.fallback.Refresh(ctx, key, ttl)
		}
		if IsExpired(err) {
			return ErrExpired
		}
		return ErrNotFound
	}
	return err
}

// Update 更新数据（不改变TTL）
func (s *FailoverStore) Update(ctx context.Context, key string, value []byte) error {
	err := s.primary.Update(ctx, key, value)
	if err == nil {
		if s.fallback != nil {
			if fallbackErr := s.fallback.Update(ctx, key, value); fallbackErr != nil {
				lg.Warnc(ctx, "token store fallback update failed for key=%s: %v", logSafeKey(key), fallbackErr)
			}
		}
		return nil
	}

	if s.fallback == nil {
		return err
	}

	if IsUnavailable(err) {
		if err := s.fallback.Update(ctx, key, value); err == nil {
			return nil
		}
		return ErrUnavailable
	}
	if IsMissing(err) {
		if s.fallback.IsMemoryOnly(key) {
			return s.fallback.Update(ctx, key, value)
		}
		if IsExpired(err) {
			return ErrExpired
		}
		return ErrNotFound
	}
	return err
}

var _ Store = (*FailoverStore)(nil)

// logSafeKey renders a store key for logs without exposing credential material.
//
// Keys are caller-defined and the session store's keys embed the bearer token
// itself (auth:token:<tokenID>, where the client presents ST:<tokenID>), so
// logging the raw key persists a usable credential in the log stream. UAT/PROD
// evidence: 90 WARN lines for a single stale token in one day's shard. Keep the
// key family and a correlatable head/tail — the same convention the rest of the
// repo uses for opaque identifiers.
//
// The errors the stores return name their key through it as well (memory.go,
// redis.go): callers log those errors verbatim, so a raw key in the error text
// would put the credential back on the very line that masks it.
func logSafeKey(key string) string {
	if key == "" {
		return ""
	}
	colon := strings.LastIndexByte(key, ':')
	if colon < 0 || colon == len(key)-1 {
		return key
	}
	prefix, id := key[:colon+1], key[colon+1:]
	if len(id) <= 12 {
		return key
	}
	return prefix + id[:6] + "..." + id[len(id)-4:]
}
