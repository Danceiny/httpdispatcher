package httpdispatcher

import (
	"sync"
	"sync/atomic"
	"time"
)

// This file is the in-memory fixed-window limiter IPRateLimiter falls back to
// when Redis is unavailable (see checkWithMemoryFallback in ip_ratelimit.go).

// ipCounter 内存计数器条目
type ipCounter struct {
	count       int64 // 当前窗口计数
	windowStart int64 // 窗口开始时间戳（秒）
}

// memoryRateLimiter 内存限流器（Redis 降级时使用）
type memoryRateLimiter struct {
	counters    sync.Map // map[string]*ipCounter
	window      time.Duration
	max         int
	cleanupMu   sync.Mutex
	lastCleanup int64
}

// newMemoryRateLimiter 创建内存限流器
func newMemoryRateLimiter(window time.Duration, max int) *memoryRateLimiter {
	return &memoryRateLimiter{
		window: window,
		max:    max,
	}
}

// check 检查并计数
// 返回 true 表示被限流，false 表示允许通过
func (m *memoryRateLimiter) check(ip string) bool {
	now := time.Now().Unix()
	windowSec := int64(m.window.Seconds())
	if windowSec <= 0 {
		windowSec = 60 // 默认 1 分钟
	}

	// 计算当前窗口开始时间
	currentWindowStart := (now / windowSec) * windowSec

	// 获取或创建计数器
	val, _ := m.counters.LoadOrStore(ip, &ipCounter{
		count:       0,
		windowStart: currentWindowStart,
	})
	counter := val.(*ipCounter)

	// 检查是否需要重置窗口
	oldWindowStart := atomic.LoadInt64(&counter.windowStart)
	if oldWindowStart != currentWindowStart {
		// 窗口已过期，尝试重置
		if atomic.CompareAndSwapInt64(&counter.windowStart, oldWindowStart, currentWindowStart) {
			atomic.StoreInt64(&counter.count, 1)
			m.maybeCleanup(now)
			return false
		}
		// CAS 失败，说明其他 goroutine 已重置，重新读取
		oldWindowStart = atomic.LoadInt64(&counter.windowStart)
	}

	// 增加计数
	newCount := atomic.AddInt64(&counter.count, 1)

	// 定期清理过期条目
	m.maybeCleanup(now)

	return newCount > int64(m.max)
}

// maybeCleanup 定期清理过期条目（每分钟最多一次）
func (m *memoryRateLimiter) maybeCleanup(now int64) {
	lastCleanup := atomic.LoadInt64(&m.lastCleanup)
	if now-lastCleanup < 60 {
		return
	}

	if !m.cleanupMu.TryLock() {
		return
	}
	defer m.cleanupMu.Unlock()

	// 再次检查，避免重复清理
	if now-atomic.LoadInt64(&m.lastCleanup) < 60 {
		return
	}

	windowSec := int64(m.window.Seconds())
	if windowSec <= 0 {
		windowSec = 60
	}
	currentWindowStart := (now / windowSec) * windowSec

	// 清理过期条目
	m.counters.Range(func(key, value interface{}) bool {
		counter := value.(*ipCounter)
		if atomic.LoadInt64(&counter.windowStart) < currentWindowStart {
			m.counters.Delete(key)
		}
		return true
	})

	atomic.StoreInt64(&m.lastCleanup, now)
}
