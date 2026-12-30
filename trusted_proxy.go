package httpdispatcher

import (
	"net"
	"strings"
)

// TrustedProxyResolver 安全地解析客户端真实 IP（hotel-be#21504 问题 3）。
//
// 历史实现无条件信任 X-Forwarded-For 首段，攻击者伪造随机 XFF 即可绕过按 IP 的固定窗口限流。
// 本解析器只在 RemoteAddr 命中已配置可信代理 CIDR 时才解析代理头，并采用「最右侧不可信跳」
// 算法（与 nginx set_real_ip_from / envoy 语义一致）：从 XFF 最右往左，跳过落在可信 CIDR 内的跳，
// 第一个落在可信 CIDR 之外的 IP 即客户端真实 IP；全可信时取最左侧（最初的客户端）。
type TrustedProxyResolver struct {
	trustedNets []*net.IPNet
}

// NewTrustedProxyResolver 按 CIDR 字符串构造可信代理解析器；无法解析的 CIDR 被忽略。
// 返回 nil 表示未配置可信代理，调用方应回退到 RemoteAddr。
func NewTrustedProxyResolver(cidrs []string) *TrustedProxyResolver {
	var nets []*net.IPNet
	for _, raw := range cidrs {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(c)
		if err != nil {
			continue
		}
		nets = append(nets, ipNet)
	}
	if len(nets) == 0 {
		return nil
	}
	return &TrustedProxyResolver{trustedNets: nets}
}

// trustedNetsContain 报告 remoteAddr（可含 :port，取 host 部分）是否落在任一 CIDR 内。
func trustedNetsContain(trustedNets []*net.IPNet, remoteAddr string) bool {
	if len(trustedNets) == 0 {
		return false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range trustedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// isTrustedAddr 报告 host（RemoteAddr 的 host 部分）是否落在可信代理 CIDR 内。
func (r *TrustedProxyResolver) isTrustedAddr(remoteAddr string) bool {
	if r == nil {
		return false
	}
	return trustedNetsContain(r.trustedNets, remoteAddr)
}

// resolveClientIP 返回客户端真实 IP。
// resolver 为 nil 或 RemoteAddr 非可信代理时，直接用 RemoteAddr 的 host（不信任任何代理头）。
// 否则按「最右侧不可信跳」算法解析 XFF；无 XFF 时退回 X-Real-IP。
func (r *TrustedProxyResolver) resolveClientIP(remoteAddr, xff, xRealIP string) string {
	if r == nil || !r.isTrustedAddr(remoteAddr) {
		return hostFromRemoteAddr(remoteAddr)
	}
	if xff != "" {
		parts := strings.Split(xff, ",")
		// 从最右往左跳过可信代理跳，第一个不可信的即客户端
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			if candidate == "" {
				continue
			}
			ip := net.ParseIP(candidate)
			if ip == nil {
				continue
			}
			trusted := false
			for _, n := range r.trustedNets {
				if n.Contains(ip) {
					trusted = true
					break
				}
			}
			if !trusted {
				return candidate
			}
		}
		// 全部都是可信代理（罕见），取最初的客户端（最左侧非空）
		for _, p := range parts {
			if c := strings.TrimSpace(p); c != "" {
				return c
			}
		}
	}
	if xRealIP != "" {
		if c := strings.TrimSpace(xRealIP); c != "" {
			return c
		}
	}
	return hostFromRemoteAddr(remoteAddr)
}

// hostFromRemoteAddr 从 "host:port" 形式的 RemoteAddr 取出 host。
func hostFromRemoteAddr(remoteAddr string) string {
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return h
	}
	return remoteAddr
}
