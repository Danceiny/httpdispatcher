package httpdispatcher

import "testing"

// TestTrustedProxyResolver_UntrustedRemoteAddrUsesRemoteAddr 验证 RemoteAddr 不在可信代理
// 网段时直接用 RemoteAddr，忽略伪造的 XFF（hotel-be#21504 问题 3）。
func TestTrustedProxyResolver_UntrustedRemoteAddrUsesRemoteAddr(t *testing.T) {
	r := NewTrustedProxyResolver([]string{"10.0.0.0/8"})

	// 攻击者直达 Go 进程（公网 RemoteAddr），伪造 XFF 应被忽略
	got := r.resolveClientIP("203.0.113.9:5123", "1.2.3.4, 5.6.7.8", "9.9.9.9")
	if got != "203.0.113.9" {
		t.Fatalf("expected remote addr host, got %q (XFF spoofing not mitigated)", got)
	}
}

// TestTrustedProxyResolver_TrustedProxyPicksRightmostUntrustedHop 验证从可信代理进来的请求
// 按「最右侧不可信跳」取真实客户端 IP。
func TestTrustedProxyResolver_TrustedProxyPicksRightmostUntrustedHop(t *testing.T) {
	r := NewTrustedProxyResolver([]string{"10.0.0.0/8"})

	// 请求经可信代理 10.0.0.1 进来，XFF = "client, hop1(可信), hop2(可信)"
	got := r.resolveClientIP("10.0.0.1:443", "198.51.100.20, 10.0.0.2, 10.0.0.3", "")
	if got != "198.51.100.20" {
		t.Fatalf("expected rightmost untrusted client, got %q", got)
	}

	// 攻击者伪造一个公网 IP 在最右，但请求仍经可信代理：最右不可信跳被采信（真实语义）
	got = r.resolveClientIP("10.0.0.1:443", "198.51.100.20, 203.0.113.55", "")
	if got != "203.0.113.55" {
		t.Fatalf("expected rightmost untrusted hop, got %q", got)
	}
}

// TestTrustedProxyResolver_AllTrustedFallsToLeftmost 验证 XFF 全可信时回退到最初的客户端。
func TestTrustedProxyResolver_AllTrustedFallsToLeftmost(t *testing.T) {
	r := NewTrustedProxyResolver([]string{"10.0.0.0/8"})
	got := r.resolveClientIP("10.0.0.1:443", "10.0.0.2, 10.0.0.3", "")
	if got != "10.0.0.2" {
		t.Fatalf("expected leftmost when all trusted, got %q", got)
	}
}

// TestTrustedProxyResolver_NilResolverUsesRemoteAddr 验证未配置可信代理时回退 RemoteAddr。
func TestTrustedProxyResolver_NilResolverUsesRemoteAddr(t *testing.T) {
	var r *TrustedProxyResolver
	got := r.resolveClientIP("203.0.113.9:5123", "1.2.3.4", "")
	if got != "203.0.113.9" {
		t.Fatalf("expected remote addr when resolver nil, got %q", got)
	}
}
