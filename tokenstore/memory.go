package tokenstore

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const memoryCleanupInterval = 5 * time.Minute

type memoryEntry struct {
	value         []byte
	expiresAt     time.Time
	primaryStored bool
}

// MemoryStore 本地内存存储（用于降级）
type MemoryStore struct {
	mu          sync.RWMutex
	data        map[string]memoryEntry
	lastCleanup time.Time
}

// NewMemoryStore 创建本地内存存储
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		data: make(map[string]memoryEntry),
	}
}

// Set 存储数据到内存
func (m *MemoryStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return m.SetWithOrigin(ctx, key, value, ttl, false)
}

// SetWithOrigin 存储数据到内存，并标记是否来自主存储
func (m *MemoryStore) SetWithOrigin(ctx context.Context, key string, value []byte, ttl time.Duration, primaryStored bool) error {
	entry := memoryEntry{
		value:         append([]byte(nil), value...),
		expiresAt:     time.Now().Add(ttl),
		primaryStored: primaryStored,
	}

	m.mu.Lock()
	m.data[key] = entry
	m.maybeCleanupLocked(time.Now())
	m.mu.Unlock()
	return nil
}

// Get 从内存加载数据
func (m *MemoryStore) Get(ctx context.Context, key string) ([]byte, error) {
	value, _, err := m.GetWithMeta(ctx, key)
	return value, err
}

// GetWithMeta 从内存加载数据，并返回是否来自主存储
func (m *MemoryStore) GetWithMeta(ctx context.Context, key string) ([]byte, bool, error) {
	now := time.Now()

	m.mu.RLock()
	entry, ok := m.data[key]
	m.mu.RUnlock()
	if !ok {
		return nil, false, fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}
	if now.After(entry.expiresAt) {
		m.mu.Lock()
		delete(m.data, key)
		m.maybeCleanupLocked(now)
		m.mu.Unlock()
		return nil, false, fmt.Errorf("%w: %s", ErrExpired, logSafeKey(key))
	}

	return append([]byte(nil), entry.value...), entry.primaryStored, nil
}

// Delete 删除指定的key
func (m *MemoryStore) Delete(ctx context.Context, key string) error {
	m.mu.Lock()
	delete(m.data, key)
	m.mu.Unlock()
	return nil
}

// Refresh 刷新TTL
func (m *MemoryStore) Refresh(ctx context.Context, key string, ttl time.Duration) error {
	now := time.Now()

	m.mu.Lock()
	entry, ok := m.data[key]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}
	if now.After(entry.expiresAt) {
		delete(m.data, key)
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrExpired, logSafeKey(key))
	}

	currentTTL := entry.expiresAt.Sub(now)
	if currentTTL > ttl {
		m.mu.Unlock()
		return nil
	}
	entry.expiresAt = now.Add(ttl)
	m.data[key] = entry
	m.maybeCleanupLocked(now)
	m.mu.Unlock()
	return nil
}

// Update 更新数据（不改变TTL）
func (m *MemoryStore) Update(ctx context.Context, key string, value []byte) error {
	now := time.Now()

	m.mu.Lock()
	entry, ok := m.data[key]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNotFound, logSafeKey(key))
	}
	if now.After(entry.expiresAt) {
		delete(m.data, key)
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrExpired, logSafeKey(key))
	}
	entry.value = append([]byte(nil), value...)
	m.data[key] = entry
	m.maybeCleanupLocked(now)
	m.mu.Unlock()
	return nil
}

// IsMemoryOnly 判断是否为仅存在于内存中的数据
func (m *MemoryStore) IsMemoryOnly(key string) bool {
	_, primaryStored, err := m.GetWithMeta(context.Background(), key)
	if err != nil {
		return false
	}
	return !primaryStored
}

// Range 遍历内存数据
// 返回 false 可提前停止遍历
func (m *MemoryStore) Range(fn func(key string, value []byte, primaryStored bool) bool) {
	now := time.Now()
	m.mu.Lock()
	m.maybeCleanupLocked(now)
	entries := make([]struct {
		key           string
		value         []byte
		primaryStored bool
	}, 0, len(m.data))
	for k, v := range m.data {
		entries = append(entries, struct {
			key           string
			value         []byte
			primaryStored bool
		}{
			key:           k,
			value:         append([]byte(nil), v.value...),
			primaryStored: v.primaryStored,
		})
	}
	m.mu.Unlock()

	for _, entry := range entries {
		if !fn(entry.key, entry.value, entry.primaryStored) {
			break
		}
	}
}

func (m *MemoryStore) maybeCleanupLocked(now time.Time) {
	if now.Sub(m.lastCleanup) < memoryCleanupInterval {
		return
	}
	m.lastCleanup = now
	for key, entry := range m.data {
		if now.After(entry.expiresAt) {
			delete(m.data, key)
		}
	}
}

var _ Store = (*MemoryStore)(nil)
