package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetClientIP(t *testing.T) {
	tests := []struct {
		name       string
		trustProxy bool
		headers    map[string]string
		remoteAddr string
		expectedIP string
	}{
		{
			name:       "trust proxy - X-Forwarded-For single IP",
			trustProxy: true,
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.195",
			},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "203.0.113.195",
		},
		{
			name:       "trust proxy - X-Forwarded-For multiple IPs",
			trustProxy: true,
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.195, 70.41.3.18, 150.172.238.178",
			},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "203.0.113.195",
		},
		{
			name:       "trust proxy - X-Real-IP",
			trustProxy: true,
			headers: map[string]string{
				"X-Real-IP": "198.51.100.178",
			},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "198.51.100.178",
		},
		{
			name:       "trust proxy - X-Forwarded-For takes precedence over X-Real-IP",
			trustProxy: true,
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.195",
				"X-Real-IP":       "198.51.100.178",
			},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "203.0.113.195",
		},
		{
			name:       "trust proxy - fallback to RemoteAddr",
			trustProxy: true,
			headers:    map[string]string{},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "192.168.1.1",
		},
		{
			name:       "not trust proxy - ignore headers",
			trustProxy: false,
			headers: map[string]string{
				"X-Forwarded-For": "203.0.113.195",
				"X-Real-IP":       "198.51.100.178",
			},
			remoteAddr: "192.168.1.1:12345",
			expectedIP: "192.168.1.1",
		},
		{
			name:       "IPv6 address",
			trustProxy: true,
			headers:    map[string]string{},
			remoteAddr: "[::1]:12345",
			expectedIP: "::1",
		},
		{
			name:       "IPv6 address with X-Forwarded-For",
			trustProxy: true,
			headers: map[string]string{
				"X-Forwarded-For": "2001:db8::1",
			},
			remoteAddr: "[::1]:12345",
			expectedIP: "2001:db8::1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := &IPRateLimiter{
				config: IPRateLimitConfig{
					TrustProxy: tt.trustProxy,
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			req.RemoteAddr = tt.remoteAddr
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}

			ip := limiter.getClientIP(req)
			assert.Equal(t, tt.expectedIP, ip)
		})
	}
}

func TestIsPrivateOrLocalIP(t *testing.T) {
	tests := []struct {
		ip       string
		expected bool
	}{
		// Local IPs
		{"127.0.0.1", true},
		{"::1", true},
		{"localhost", true},

		// Private Class A (10.0.0.0/8)
		{"10.0.0.1", true},
		{"10.255.255.255", true},

		// Private Class B (172.16.0.0/12)
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"172.15.0.1", false}, // Not in range
		{"172.32.0.1", false}, // Not in range

		// Private Class C (192.168.0.0/16)
		{"192.168.0.1", true},
		{"192.168.255.255", true},

		// Public IPs
		{"8.8.8.8", false},
		{"203.0.113.1", false},
		{"198.51.100.1", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			result := isPrivateOrLocalIP(tt.ip)
			assert.Equal(t, tt.expected, result, "IP: %s", tt.ip)
		})
	}
}

func TestMatchCIDR(t *testing.T) {
	tests := []struct {
		ip       string
		cidr     string
		expected bool
	}{
		// /8 CIDR
		{"10.0.0.1", "10.0.0.0/8", true},
		{"10.255.255.255", "10.0.0.0/8", true},
		{"11.0.0.1", "10.0.0.0/8", false},

		// /16 CIDR
		{"192.168.0.1", "192.168.0.0/16", true},
		{"192.168.255.255", "192.168.0.0/16", true},
		{"192.169.0.1", "192.168.0.0/16", false},

		// /24 CIDR
		{"192.168.1.1", "192.168.1.0/24", true},
		{"192.168.1.255", "192.168.1.0/24", true},
		{"192.168.2.1", "192.168.1.0/24", false},

		// Invalid CIDR
		{"10.0.0.1", "10.0.0.0", false},
		{"10.0.0.1", "invalid", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip+"_"+tt.cidr, func(t *testing.T) {
			result := matchCIDR(tt.ip, tt.cidr)
			assert.Equal(t, tt.expected, result, "IP: %s, CIDR: %s", tt.ip, tt.cidr)
		})
	}
}

func TestIPRateLimiter_IsWhitelisted(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			WhitelistIPs:   []string{"1.2.3.4", "5.6.7.8"},
			WhitelistCIDRs: []string{"10.0.0.0/8"},
		},
		whitelistMap: map[string]bool{
			"1.2.3.4": true,
			"5.6.7.8": true,
		},
	}

	tests := []struct {
		ip       string
		expected bool
	}{
		{"1.2.3.4", true},
		{"5.6.7.8", true},
		{"9.9.9.9", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			result := limiter.isWhitelisted(tt.ip)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIPRateLimiter_IsWhitelistedCIDR(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			WhitelistCIDRs: []string{"10.0.0.0/8", "192.168.0.0/16"},
		},
	}

	tests := []struct {
		ip       string
		expected bool
	}{
		// Private IPs (auto-whitelisted)
		{"127.0.0.1", true},
		{"10.0.0.1", true},
		{"192.168.1.1", true},

		// CIDR matched
		{"10.255.255.255", true},
		{"192.168.255.255", true},

		// Public IPs (not whitelisted)
		{"8.8.8.8", false},
		{"203.0.113.1", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			result := limiter.isWhitelistedCIDR(tt.ip)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIPRateLimiter_UpdateWhitelist(t *testing.T) {
	limiter := &IPRateLimiter{
		whitelistMap: map[string]bool{
			"1.2.3.4": true,
		},
	}

	// Initial state
	assert.True(t, limiter.isWhitelisted("1.2.3.4"))
	assert.False(t, limiter.isWhitelisted("5.6.7.8"))

	// Update whitelist
	limiter.UpdateWhitelist([]string{"5.6.7.8", "9.9.9.9"})

	// Check updated state
	assert.False(t, limiter.isWhitelisted("1.2.3.4"))
	assert.True(t, limiter.isWhitelisted("5.6.7.8"))
	assert.True(t, limiter.isWhitelisted("9.9.9.9"))
}

func TestNewIPRateLimiter_DisabledMode(t *testing.T) {
	config := IPRateLimitConfig{
		Enabled: false,
	}

	limiter, err := NewIPRateLimiter(nil, config)
	require.NoError(t, err)
	require.NotNil(t, limiter)

	// Disabled limiter should always pass
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.RemoteAddr = "8.8.8.8:12345"

	err = limiter.Check(req)
	assert.NoError(t, err)
}

func TestNewIPRateLimiter_InvalidWindow(t *testing.T) {
	config := IPRateLimitConfig{
		Enabled: true,
		Window:  "invalid",
	}

	limiter, err := NewIPRateLimiter(nil, config)
	assert.Error(t, err)
	assert.Nil(t, limiter)
}

func TestIPRateLimiterConfig_Defaults(t *testing.T) {
	// Test that default values are set correctly
	config := IPRateLimitConfig{}

	assert.False(t, config.Enabled)
	assert.Empty(t, config.Window)
	assert.Zero(t, config.MaxRequests)
	assert.False(t, config.TrustProxy)
}

func TestIPRateLimiter_GetConfig(t *testing.T) {
	config := IPRateLimitConfig{
		Enabled:     true,
		Window:      "1m",
		MaxRequests: 100,
		TrustProxy:  true,
	}

	limiter := &IPRateLimiter{
		config: config,
	}

	gotConfig := limiter.GetConfig()
	assert.Equal(t, config.Enabled, gotConfig.Enabled)
	assert.Equal(t, config.Window, gotConfig.Window)
	assert.Equal(t, config.MaxRequests, gotConfig.MaxRequests)
	assert.Equal(t, config.TrustProxy, gotConfig.TrustProxy)
}

func TestIPRateLimiter_Check_WhitelistPasses(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:      true,
			TrustProxy:   true,
			WhitelistIPs: []string{"1.2.3.4"},
		},
		whitelistMap: map[string]bool{
			"1.2.3.4": true,
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.RemoteAddr = "192.168.1.1:12345"

	// Whitelisted IP should always pass
	err := limiter.Check(req)
	assert.NoError(t, err)
}

func TestIPRateLimiter_Check_PrivateIPPasses(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:        true,
			TrustProxy:     true,
			WhitelistCIDRs: []string{"10.0.0.0/8"},
		},
		whitelistMap: map[string]bool{},
	}

	// Test with private IP from X-Forwarded-For
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	req.RemoteAddr = "192.168.1.1:12345"

	err := limiter.Check(req)
	assert.NoError(t, err)
}

func TestIPRateLimiter_Check_EmptyIPAllowed(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:    true,
			TrustProxy: false,
		},
		whitelistMap: map[string]bool{},
	}

	// Request with no RemoteAddr (edge case)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.RemoteAddr = ""

	// Empty IP should be allowed (degradation strategy)
	err := limiter.Check(req)
	assert.NoError(t, err)
}

// TestIPRateLimiter_Check_BypassLoadTestHeader 验证 X-Load-Test 旁路在来源可信时生效（hotel-be#21504）。
func TestIPRateLimiter_Check_BypassLoadTestHeader(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:              true,
			TrustProxy:           true,
			LoadTestTrustedCIDRs: []string{"10.0.0.0/8"},
		},
		limiter:        &windowLimiter{},
		whitelistMap:   map[string]bool{},
		loadTestBypass: NewLoadTestBypassSource([]string{"10.0.0.0/8"}),
	}

	req := httptest.NewRequest(http.MethodGet, "/api/search/hotelList", nil)
	req.RemoteAddr = "10.1.2.3:12345" // 可信内网来源
	req.Header.Set("X-Load-Test", "1")

	err := limiter.Check(req)
	assert.NoError(t, err)
}

// TestIPRateLimiter_Check_LoadTestBypassFailClosed 验证缺可信来源时 X-Load-Test 不再旁路（hotel-be#21504 问题 1）。
func TestIPRateLimiter_Check_LoadTestBypassFailClosed(t *testing.T) {
	// 无 LoadTestTrustedCIDRs → loadTestBypass 为 nil → 旁路不生效
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:    true,
			TrustProxy: true,
		},
		limiter:        &windowLimiter{},
		whitelistMap:   map[string]bool{},
		loadTestBypass: NewLoadTestBypassSource(nil),
	}

	req := httptest.NewRequest(http.MethodGet, "/api/search/hotelList", nil)
	req.RemoteAddr = "61.141.241.103:12345" // 公网来源
	req.Header.Set("X-Load-Test", "1")

	// 不应被旁路；此处 limiter 内部 redis limiter 为零值，Check 会走到限流判定路径，
	// 关键断言是 header 不再无条件放行（即不返回 nil on the bypass branch）。
	// 由于零值 limiter 的具体行为不保证，这里只断言 loadTestBypass 判定为 false。
	assert.False(t, limiter.loadTestBypass.allowLoadTestBypass("1", req.RemoteAddr))
	// 配了可信 CIDR 但来源不在其中，也应判 false
	trusted := NewLoadTestBypassSource([]string{"10.0.0.0/8"})
	assert.False(t, trusted.allowLoadTestBypass("1", "61.141.241.103:12345"))
	assert.True(t, trusted.allowLoadTestBypass("1", "10.9.9.9:5555"))
}

func TestIPRateLimitMiddleware_BypassLoadTestHeader(t *testing.T) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:              true,
			TrustProxy:           true,
			LoadTestTrustedCIDRs: []string{"10.0.0.0/8"},
		},
		limiter:        &windowLimiter{},
		whitelistMap:   map[string]bool{},
		loadTestBypass: NewLoadTestBypassSource([]string{"10.0.0.0/8"}),
	}
	dispatcher := &ServiceDispatcher{loadTestBypass: NewLoadTestBypassSource([]string{"10.0.0.0/8"})}
	middleware := dispatcher.ipRateLimitMiddleware(limiter)

	called := false
	next := middleware(func(c *Context) error {
		called = true
		return nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/search/hotelList", nil)
	req.RemoteAddr = "10.1.2.3:12345" // 可信内网来源
	req.Header.Set("X-Load-Test", "1")
	rec := httptest.NewRecorder()
	ctx := &Context{Request: req, Response: rec}

	err := next(ctx)
	assert.NoError(t, err)
	assert.True(t, called)
}

// Test memory rate limiter (fallback)
func TestMemoryRateLimiter_Basic(t *testing.T) {
	limiter := newMemoryRateLimiter(time.Minute, 5)

	ip := "203.0.113.1"

	// First 5 requests should pass
	for i := 0; i < 5; i++ {
		blocked := limiter.check(ip)
		assert.False(t, blocked, "Request %d should not be blocked", i+1)
	}

	// 6th request should be blocked
	blocked := limiter.check(ip)
	assert.True(t, blocked, "6th request should be blocked")
}

func TestMemoryRateLimiter_DifferentIPs(t *testing.T) {
	limiter := newMemoryRateLimiter(time.Minute, 3)

	ip1 := "203.0.113.1"
	ip2 := "203.0.113.2"

	// Each IP should have independent counters
	for i := 0; i < 3; i++ {
		assert.False(t, limiter.check(ip1), "IP1 request %d should pass", i+1)
		assert.False(t, limiter.check(ip2), "IP2 request %d should pass", i+1)
	}

	// Both should be blocked now
	assert.True(t, limiter.check(ip1), "IP1 4th request should be blocked")
	assert.True(t, limiter.check(ip2), "IP2 4th request should be blocked")
}

func TestMemoryRateLimiter_WindowReset(t *testing.T) {
	// Use 1 second window for testing (minimum reliable window)
	limiter := newMemoryRateLimiter(time.Second, 2)

	ip := "203.0.113.1"

	// First 2 requests should pass
	assert.False(t, limiter.check(ip))
	assert.False(t, limiter.check(ip))

	// 3rd request should be blocked
	assert.True(t, limiter.check(ip))

	// Wait for window to reset (wait a bit longer to ensure window boundary)
	time.Sleep(1100 * time.Millisecond)

	// Should be able to make requests again
	assert.False(t, limiter.check(ip), "After window reset, request should pass")
}

func TestMemoryRateLimiter_ConcurrentAccess(t *testing.T) {
	limiter := newMemoryRateLimiter(time.Minute, 100)

	ip := "203.0.113.1"
	var wg sync.WaitGroup
	blockedCount := int32(0)

	// Concurrent requests
	for i := 0; i < 150; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if limiter.check(ip) {
				atomic.AddInt32(&blockedCount, 1)
			}
		}()
	}

	wg.Wait()

	// Should have blocked at least 50 requests (150 - 100)
	assert.GreaterOrEqual(t, blockedCount, int32(50), "Should block at least 50 requests")
}

func TestIPRateLimiter_MemoryFallback(t *testing.T) {
	// Create limiter with memory fallback
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			Enabled:     true,
			Window:      "1m",
			MaxRequests: 5,
			TrustProxy:  true,
		},
		memoryLimiter: newMemoryRateLimiter(time.Minute, 5),
		whitelistMap:  map[string]bool{},
	}

	// Simulate Redis error scenario by calling checkWithMemoryFallback directly
	ip := "203.0.113.1"
	redisErr := errors.New("redis connection failed")

	// First 5 requests should pass
	for i := 0; i < 5; i++ {
		err := limiter.checkWithMemoryFallback(context.Background(), ip, "/test", redisErr)
		assert.NoError(t, err, "Request %d should pass", i+1)
	}

	// 6th request should be blocked
	err := limiter.checkWithMemoryFallback(context.Background(), ip, "/test", redisErr)
	assert.Error(t, err, "6th request should be blocked")
}

// Benchmark tests
func BenchmarkMemoryRateLimiter(b *testing.B) {
	limiter := newMemoryRateLimiter(time.Minute, 10000)
	ips := []string{"1.1.1.1", "2.2.2.2", "3.3.3.3", "4.4.4.4", "5.5.5.5"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		limiter.check(ips[i%len(ips)])
	}
}

func BenchmarkMemoryRateLimiter_Concurrent(b *testing.B) {
	limiter := newMemoryRateLimiter(time.Minute, 100000)
	ips := []string{"1.1.1.1", "2.2.2.2", "3.3.3.3", "4.4.4.4", "5.5.5.5"}

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			limiter.check(ips[i%len(ips)])
			i++
		}
	})
}

func BenchmarkGetClientIP_WithProxy(b *testing.B) {
	limiter := &IPRateLimiter{
		config: IPRateLimitConfig{
			TrustProxy: true,
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.195, 70.41.3.18, 150.172.238.178")
	req.RemoteAddr = "192.168.1.1:12345"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		limiter.getClientIP(req)
	}
}

func BenchmarkIsPrivateOrLocalIP(b *testing.B) {
	ips := []string{"10.0.0.1", "192.168.1.1", "8.8.8.8", "127.0.0.1", "172.16.0.1"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		isPrivateOrLocalIP(ips[i%len(ips)])
	}
}

func BenchmarkMatchCIDR(b *testing.B) {
	ip := "10.0.0.1"
	cidr := "10.0.0.0/8"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		matchCIDR(ip, cidr)
	}
}

func BenchmarkIsWhitelisted(b *testing.B) {
	limiter := &IPRateLimiter{
		whitelistMap: map[string]bool{
			"1.2.3.4": true,
			"5.6.7.8": true,
			"9.9.9.9": true,
			"1.1.1.1": true,
			"8.8.8.8": true,
		},
	}

	ips := []string{"1.2.3.4", "5.6.7.8", "10.10.10.10", "192.168.1.1", "8.8.8.8"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		limiter.isWhitelisted(ips[i%len(ips)])
	}
}
