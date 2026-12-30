package httpdispatcher

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// IPRateLimitConfig IP 限流配置
type IPRateLimitConfig struct {
	// Enabled 是否启用 IP 限流
	Enabled bool `json:",default=false"`
	// Window 限流窗口时间，如 "1m" 表示每分钟，"1s" 表示每秒
	Window string `json:",default=1m"`
	// MaxRequests 窗口内最大请求数
	MaxRequests int `json:",default=1000"`
	// WhitelistIPs IP 白名单（这些 IP 不受限流限制）
	WhitelistIPs []string `json:",optional"`
	// WhitelistCIDRs CIDR 白名单（如 10.0.0.0/8）
	WhitelistCIDRs []string `json:",optional"`
	// TrustProxy 是否信任代理头（X-Forwarded-For, X-Real-IP）
	TrustProxy bool `json:",default=true"`
	// TrustedProxyCIDRs 已知可信代理网段（hotel-be#21504 问题 3）。
	// 配置后 getClientIP 仅当 RemoteAddr 命中某可信代理 CIDR 时才解析 XFF/X-Real-IP，
	// 且采用「最右侧不可信跳」算法（与 nginx set_real_ip_from 一致），避免伪造 XFF 首段绕过限流。
	// 为空时退回旧行为（TrustProxy 直接取 XFF 首段）以保持兼容，但建议生产显式配置。
	TrustedProxyCIDRs []string `json:",optional"`
	// LoadTestTrustedCIDRs 允许用 X-Load-Test 旁路限流/Sentinel 的可信来源 CIDR（如内网压测网段）。
	// 为空时 X-Load-Test 旁路完全不生效（最安全），避免攻击者用单个 header 绕过两层流量防护。
	LoadTestTrustedCIDRs []string `json:",optional"`
	// InternalTrustedCIDRs 允许访问 /internal/* 路由组的可信来源 CIDR（hotel-be#21504 问题 4）。
	// 配置后 DispatchInternal 会在链首校验 RemoteAddr 命中其一；为空时回退到 InternalSharedSecret
	// （若配置）。两者都为空则 internalGuard=nil，DispatchInternal fail-closed
	// （HARDEN-007 Phase D1 / #31042）——必须显式配置其一。
	InternalTrustedCIDRs []string `json:",optional"`
	// InternalSharedSecret /internal/* 路由组要求的共享密钥头（hotel-be#21504 问题 4）。
	// 请求需带 X-Internal-Secret: <该值> 才放行；为空时不校验密钥（依赖 CIDR）。
	InternalSharedSecret string `json:",optional"`
	// KeyPrefix Redis 键前缀
	KeyPrefix string `json:",default=ip_ratelimit"`
}

// IPRateLimiter IP 限流器
type IPRateLimiter struct {
	config         IPRateLimitConfig
	limiter        *windowLimiter
	memoryLimiter  *memoryRateLimiter // 内存降级限流器
	whitelistMap   map[string]bool
	loadTestBypass *LoadTestBypassSource // X-Load-Test 旁路可信来源（见 hotel-be#21504 问题 1）
	proxyResolver  *TrustedProxyResolver // 安全的客户端 IP 解析（见 hotel-be#21504 问题 3）
	internalGuard  *internalSourceGuard  // /internal/* 来源校验（见 hotel-be#21504 问题 4）
	mu             sync.RWMutex
	window         time.Duration
}

// InternalSourceGuard 返回由 NewIPRateLimiter 从 IPRateLimitConfig 构建的 /internal/* 来源校验器，
// 供 ServiceDispatcher 在注册 /internal/* 路由时挂载（hotel-be#21504 问题 4）。可能为 nil
// （nil 时 DispatchInternal fail-closed；HARDEN-007 Phase D1 / #31042）。
// 接收者为 nil 时返回 nil，避免 routes 在未初始化 limiter 时解引用 panic。
func (l *IPRateLimiter) InternalSourceGuard() *internalSourceGuard {
	if l == nil {
		return nil
	}
	return l.internalGuard
}

// NewIPRateLimiter 创建 IP 限流器
func NewIPRateLimiter(redisClient RedisClient, config IPRateLimitConfig) (*IPRateLimiter, error) {
	// X-Load-Test 旁路来源校验器：从 config.LoadTestTrustedCIDRs 解析；为空则旁路不生效。
	loadTestBypass := NewLoadTestBypassSource(config.LoadTestTrustedCIDRs)
	// 安全客户端 IP 解析器：从 config.TrustedProxyCIDRs 解析；为空则回退旧行为。
	proxyResolver := NewTrustedProxyResolver(config.TrustedProxyCIDRs)
	// /internal/* 来源校验器：从 config.InternalTrustedCIDRs + InternalSharedSecret 解析。
	internalGuard := newInternalSourceGuard(config.InternalTrustedCIDRs, config.InternalSharedSecret)

	if !config.Enabled {
		return &IPRateLimiter{config: config, loadTestBypass: loadTestBypass, proxyResolver: proxyResolver, internalGuard: internalGuard}, nil
	}

	// 解析窗口时间
	window, err := time.ParseDuration(config.Window)
	if err != nil {
		return nil, raisef(KindParam, "invalid IP rate limit window: %s, err: %v", config.Window, err)
	}

	// 创建固定窗口限流器
	limiter := newWindowLimiter(
		clientOrNil(redisClient),
		config.KeyPrefix,
		window,
		config.MaxRequests,
	)

	// 创建内存降级限流器
	memoryLimiter := newMemoryRateLimiter(window, config.MaxRequests)

	// 构建白名单 map
	whitelistMap := make(map[string]bool)
	for _, ip := range config.WhitelistIPs {
		whitelistMap[strings.TrimSpace(ip)] = true
	}

	return &IPRateLimiter{
		config:         config,
		limiter:        limiter,
		memoryLimiter:  memoryLimiter,
		whitelistMap:   whitelistMap,
		loadTestBypass: loadTestBypass,
		proxyResolver:  proxyResolver,
		internalGuard:  internalGuard, window: window,
	}, nil
}

// Check 检查 IP 是否被限流
// 返回 nil 表示允许通过，返回 error 表示被限流或出错
func (l *IPRateLimiter) Check(r *http.Request) error {
	if !l.config.Enabled || l.limiter == nil {
		return nil
	}

	// X-Load-Test 旁路必须来源可信（见 hotel-be#21504 问题 1）；NewIPRateLimiter
	// 构造时把 config.LoadTestTrustedCIDRs 解析成 loadTestBypass，缺配置则不旁路。
	if r != nil && l.loadTestBypass.allowLoadTestBypass(r.Header.Get("X-Load-Test"), r.RemoteAddr) {
		return nil
	}

	// 获取客户端 IP
	clientIP := l.getClientIP(r)
	if clientIP == "" {
		// 无法获取 IP，允许通过（降级策略）
		lg.Warnc(r.Context(), "IP rate limit: cannot get client IP, allowing request")
		return nil
	}

	// 检查白名单
	if l.isWhitelisted(clientIP) {
		return nil
	}

	// 检查 CIDR 白名单
	if l.isWhitelistedCIDR(clientIP) {
		return nil
	}

	// 执行限流检查
	err := l.limiter.Check(r.Context(), clientIP)
	if err != nil {
		if errors.Is(err, errWindowExceeded) {
			lg.Warnc(r.Context(), "IP rate limit: blocked ip=%s path=%s", clientIP, r.URL.Path)
			return raisef(KindRateLimit, "IP rate limit exceeded: ip=%s", clientIP)
		}
		// Redis 错误，降级到内存计数
		return l.checkWithMemoryFallback(r.Context(), clientIP, r.URL.Path, err)
	}

	return nil
}

// checkWithMemoryFallback Redis 故障时使用内存计数器进行限流
func (l *IPRateLimiter) checkWithMemoryFallback(ctx context.Context, clientIP, path string, redisErr error) error {
	if l.memoryLimiter == nil {
		// 内存限流器未初始化，允许通过
		lg.Warnc(ctx, "IP rate limit: redis error and no memory fallback, allowing request, ip=%s, err=%v", clientIP, redisErr)
		return nil
	}

	// 使用内存计数器检查
	if l.memoryLimiter.check(clientIP) {
		lg.Warnc(ctx, "IP rate limit: blocked (memory fallback) ip=%s path=%s redis_err=%v", clientIP, path, redisErr)
		return raisef(KindRateLimit, "IP rate limit exceeded: ip=%s", clientIP)
	}

	lg.Warnc(ctx, "IP rate limit: redis error, using memory fallback, ip=%s, err=%v", clientIP, redisErr)
	return nil
}

// getClientIP 获取客户端真实 IP。
//
// 安全语义（hotel-be#21504 问题 3）：
//   - 配置了 TrustedProxyCIDRs 时，仅当 RemoteAddr 命中可信代理才解析 XFF/X-Real-IP，
//     且采用「最右侧不可信跳」算法，避免伪造 XFF 首段绕过按 IP 的固定窗口限流。
//   - 未配置 TrustedProxyCIDRs 时回退到旧行为（TrustProxy 直接取 XFF 首段），保持兼容；
//     生产建议显式配置 TrustedProxyCIDRs 以收紧。
func (l *IPRateLimiter) getClientIP(r *http.Request) string {
	if l.proxyResolver != nil {
		return l.proxyResolver.resolveClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-IP"))
	}
	if l.config.TrustProxy {
		// 检查 X-Forwarded-For 头
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// X-Forwarded-For 可能包含多个 IP，取第一个（最原始的客户端 IP）
			ips := strings.Split(xff, ",")
			if len(ips) > 0 {
				return strings.TrimSpace(ips[0])
			}
		}

		// 检查 X-Real-IP 头
		if xri := r.Header.Get("X-Real-IP"); xri != "" {
			return strings.TrimSpace(xri)
		}
	}

	// 使用 RemoteAddr
	ip := r.RemoteAddr
	// 移除端口号
	if colonIndex := strings.LastIndex(ip, ":"); colonIndex != -1 {
		// 处理 IPv6 地址格式 [::1]:port
		if bracketIndex := strings.LastIndex(ip, "]"); bracketIndex != -1 && bracketIndex < colonIndex {
			ip = ip[:colonIndex]
		} else if !strings.Contains(ip[:colonIndex], ":") {
			// IPv4 地址
			ip = ip[:colonIndex]
		}
	}

	// 移除 IPv6 地址的方括号
	ip = strings.TrimPrefix(ip, "[")
	ip = strings.TrimSuffix(ip, "]")

	return ip
}

// isWhitelisted 检查 IP 是否在白名单中
func (l *IPRateLimiter) isWhitelisted(ip string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.whitelistMap[ip]
}

// isWhitelistedCIDR 检查 IP 是否在 CIDR 白名单中
func (l *IPRateLimiter) isWhitelistedCIDR(ip string) bool {
	if len(l.config.WhitelistCIDRs) == 0 {
		return false
	}

	// 检查是否为私有 IP 或本地 IP
	if isPrivateOrLocalIP(ip) {
		return true
	}

	// 简化的 CIDR 检查（支持常见的私有网段）
	for _, cidr := range l.config.WhitelistCIDRs {
		if matchCIDR(ip, cidr) {
			return true
		}
	}

	return false
}

// isPrivateOrLocalIP 检查是否为私有或本地 IP
func isPrivateOrLocalIP(ip string) bool {
	// 本地回环地址
	if ip == "127.0.0.1" || ip == "::1" || ip == "localhost" {
		return true
	}

	// 私有网段检查（简化版）
	if strings.HasPrefix(ip, "10.") ||
		strings.HasPrefix(ip, "192.168.") ||
		strings.HasPrefix(ip, "172.16.") ||
		strings.HasPrefix(ip, "172.17.") ||
		strings.HasPrefix(ip, "172.18.") ||
		strings.HasPrefix(ip, "172.19.") ||
		strings.HasPrefix(ip, "172.20.") ||
		strings.HasPrefix(ip, "172.21.") ||
		strings.HasPrefix(ip, "172.22.") ||
		strings.HasPrefix(ip, "172.23.") ||
		strings.HasPrefix(ip, "172.24.") ||
		strings.HasPrefix(ip, "172.25.") ||
		strings.HasPrefix(ip, "172.26.") ||
		strings.HasPrefix(ip, "172.27.") ||
		strings.HasPrefix(ip, "172.28.") ||
		strings.HasPrefix(ip, "172.29.") ||
		strings.HasPrefix(ip, "172.30.") ||
		strings.HasPrefix(ip, "172.31.") {
		return true
	}

	return false
}

// matchCIDR 简单的 CIDR 匹配（仅支持常见格式）
func matchCIDR(ip, cidr string) bool {
	// 支持常见的 CIDR 格式
	// 10.0.0.0/8 -> 10.*
	// 192.168.0.0/16 -> 192.168.*
	// 172.16.0.0/12 -> 172.16.* - 172.31.*

	parts := strings.Split(cidr, "/")
	if len(parts) != 2 {
		return false
	}

	network := parts[0]
	networkParts := strings.Split(network, ".")
	ipParts := strings.Split(ip, ".")

	if len(networkParts) != 4 || len(ipParts) != 4 {
		return false
	}

	// 简单前缀匹配
	switch parts[1] {
	case "8":
		return ipParts[0] == networkParts[0]
	case "16":
		return ipParts[0] == networkParts[0] && ipParts[1] == networkParts[1]
	case "24":
		return ipParts[0] == networkParts[0] && ipParts[1] == networkParts[1] && ipParts[2] == networkParts[2]
	default:
		return false
	}
}

// UpdateWhitelist 动态更新白名单
func (l *IPRateLimiter) UpdateWhitelist(ips []string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	newMap := make(map[string]bool)
	for _, ip := range ips {
		newMap[strings.TrimSpace(ip)] = true
	}
	l.whitelistMap = newMap
}

// GetConfig 获取当前配置（用于监控和调试）
func (l *IPRateLimiter) GetConfig() IPRateLimitConfig {
	return l.config
}

// ipRateLimitMiddleware IP 限流中间件
func (s *ServiceDispatcher) ipRateLimitMiddleware(limiter *IPRateLimiter) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			if s.loadTestBypass.allowLoadTestBypass(c.Request.Header.Get("X-Load-Test"), c.Request.RemoteAddr) {
				return next(c)
			}

			if limiter == nil {
				return next(c)
			}

			// 检查 IP 限流
			if err := limiter.Check(c.Request); err != nil {
				return err
			}

			return next(c)
		}
	}
}
