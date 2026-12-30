package httpdispatcher

import "testing"

// TestInternalSourceGuard_UntrustedSourceBlocked 验证 /internal/* 来源校验：
// 未配置 CIDR/密钥时 fail-closed；配置后拒绝不可信来源（hotel-be#21504 问题 4 /
// HARDEN-007 Phase D1 / #31042）。
func TestInternalSourceGuard_UntrustedSourceBlocked(t *testing.T) {
	t.Parallel()

	// 未配置 → nil guard → 拒绝（fail-closed）
	var none *internalSourceGuard
	if none.allow("203.0.113.9:1234", "") {
		t.Fatal("nil guard must deny (fail-closed; HARDEN-007 Phase D1)")
	}

	// 仅 CIDR：可信来源放行，公网拒绝
	g := newInternalSourceGuard([]string{"10.0.0.0/8"}, "")
	if !g.allow("10.1.2.3:5555", "") {
		t.Fatal("trusted CIDR should be allowed")
	}
	if g.allow("203.0.113.9:1234", "") {
		t.Fatal("untrusted public IP should be blocked")
	}

	// 仅密钥：正确密钥放行（常量时间比较），错误/缺失拒绝
	g2 := newInternalSourceGuard(nil, "s3cret")
	if !g2.allow("203.0.113.9:1234", "s3cret") {
		t.Fatal("correct shared secret should be allowed")
	}
	if g2.allow("203.0.113.9:1234", "wrong") {
		t.Fatal("wrong secret should be blocked")
	}
	if g2.allow("203.0.113.9:1234", "") {
		t.Fatal("missing secret should be blocked")
	}

	// 二者都配：任一满足即放行
	g3 := newInternalSourceGuard([]string{"10.0.0.0/8"}, "s3cret")
	if !g3.allow("10.1.2.3:5555", "") { // CIDR 命中
		t.Fatal("CIDR path should allow")
	}
	if !g3.allow("203.0.113.9:1234", "s3cret") { // 密钥命中
		t.Fatal("secret path should allow")
	}
	if g3.allow("203.0.113.9:1234", "nope") { // 都不命中
		t.Fatal("neither CIDR nor secret should block")
	}
}

func TestIPRateLimiter_InternalSourceGuard_NilReceiver(t *testing.T) {
	t.Parallel()
	var lim *IPRateLimiter
	if lim.InternalSourceGuard() != nil {
		t.Fatal("nil IPRateLimiter.InternalSourceGuard must return nil")
	}
}

func TestNewIPRateLimiter_InstallsInternalGuardWhenDisabled(t *testing.T) {
	t.Parallel()

	lim, err := NewIPRateLimiter(nil, IPRateLimitConfig{
		Enabled:              false,
		InternalTrustedCIDRs: []string{"10.0.0.0/8"},
	})
	if err != nil {
		t.Fatalf("NewIPRateLimiter: %v", err)
	}
	if lim.InternalSourceGuard() == nil {
		t.Fatal("InternalTrustedCIDRs must install guard even when Enabled=false")
	}
	if !lim.InternalSourceGuard().allow("10.9.8.7:1", "") {
		t.Fatal("installed guard must allow trusted CIDR")
	}
}
