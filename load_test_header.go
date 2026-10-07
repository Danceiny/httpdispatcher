package httpdispatcher

import (
	"net"
	"strings"
)

// LoadTestBypassSource 表示一次 X-Load-Test 旁路判定的来源校验结果。
//
// 安全说明：X-Load-Test 是为压测预留的全局旁路头，历史上无任何来源校验，
// 任何能直达 Go 进程端口的请求都能用它同时旁路 IP 限流与 Sentinel 流控
// （见 hotel-be#21504 问题 1）。现在旁路必须同时满足：
//  1. header 值是 truthy（isLoadTestBypassHeaderValue）；
//  2. 请求来源 RemoteAddr 落在配置的可信 CIDR 内（isLoadTestTrustedSource）。
//
// 缺少可信 CIDR 配置时，旁路完全不生效（fail-closed），这是最安全的行为。
type LoadTestBypassSource struct {
	trustedNets []*net.IPNet
}

// NewLoadTestBypassSource 按 CIDR 字符串构造可信来源校验器；无法解析的 CIDR 被忽略，
// 无任何有效 CIDR 时返回 nil，调用方据此 fail-closed。
func NewLoadTestBypassSource(cidrs []string) *LoadTestBypassSource {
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
	return &LoadTestBypassSource{trustedNets: nets}
}

// isLoadTestBypassHeaderValue 报告 header 值是否表示旁路模式。
// 它接受常见 truthy 值并容忍多级代理链拼出的逗号分隔值。
func isLoadTestBypassHeaderValue(v string) bool {
	if v == "" {
		return false
	}
	for _, part := range strings.Split(v, ",") {
		token := strings.ToLower(strings.TrimSpace(part))
		switch token {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

// isLoadTestTrustedSource 报告 RemoteAddr 是否落在可信 CIDR 内。
// host:port 形式的 RemoteAddr 会被拆出 host 再判断。
func (s *LoadTestBypassSource) isLoadTestTrustedSource(remoteAddr string) bool {
	if s == nil {
		return false
	}
	return trustedNetsContain(s.trustedNets, remoteAddr)
}

// allowLoadTestBypass 是统一的旁路判定：header truthy 且来源可信时才放行。
// 任一条件不满足即返回 false（fail-closed）。
func (s *LoadTestBypassSource) allowLoadTestBypass(headerValue, remoteAddr string) bool {
	if s == nil {
		return false
	}
	return isLoadTestBypassHeaderValue(headerValue) && s.isLoadTestTrustedSource(remoteAddr)
}
