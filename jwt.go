package httpdispatcher

import (
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type JWTConfig struct {
	Secret        string        `json:"secret" yaml:"secret"`                       // 签名密钥
	ExpiresIn     time.Duration `json:"expiresIn" yaml:"expiresIn" default:"7200s"` // 令牌有效期
	SigningMethod string        `json:"signingMethod" yaml:"signingMethod"`         // 签名算法
	Issuer        string        `json:"issuer" yaml:"issuer"`                       // 签发者
	Audience      string        `json:"audience" yaml:"audience"`                   // 接收方

	// Cookie 配置：留空表示 host-only（仅响应该请求的 API 主机），避免 UAT/PROD 共用父域导致 hotel_auth_token 互相覆盖
	CookieDomain string `json:"cookieDomain,optional" yaml:"cookieDomain"`
	CookieSecure bool   `json:"cookieSecure,optional" yaml:"cookieSecure"` // Cookie Secure 属性，HTTPS 环境应设为 true
}

func (c *JWTConfig) GetExpireIn() time.Duration {
	return c.ExpiresIn
}

// SessionPlugin issues and parses session tokens for principals of type P that are
// identified by ID: a signed JWT, or a short token that points at claims kept in a
// SessionStore. What a principal is, is the host's: it arrives as SessionOps.
type SessionPlugin[P any, ID comparable] struct {
	config        *JWTConfig
	signingMethod jwt.SigningMethod
	tokenStore    SessionStore[P, ID] // 短token存储（可选）
	ops           SessionOps[P, ID]
}

func NewSessionPlugin[P any, ID comparable](config *JWTConfig, ops SessionOps[P, ID]) (*SessionPlugin[P, ID], error) {
	if err := ops.validate(); err != nil {
		return nil, err
	}
	// 初始化签名方法
	method := jwt.GetSigningMethod(config.SigningMethod)
	if method == nil {
		return nil, fmt.Errorf("不支持的签名方法: %s", config.SigningMethod)
	}

	return &SessionPlugin[P, ID]{
		config:        config,
		signingMethod: method,
		ops:           ops,
	}, nil
}

// WithTokenStore 设置短token存储（启用短token模式）
func (p *SessionPlugin[P, ID]) WithTokenStore(store SessionStore[P, ID]) *SessionPlugin[P, ID] {
	p.tokenStore = store
	return p
}

// HasTokenStore 检查是否启用了短token模式
func (p *SessionPlugin[P, ID]) HasTokenStore() bool {
	return p.tokenStore != nil
}

// GetTokenStore 获取token存储
func (p *SessionPlugin[P, ID]) GetTokenStore() SessionStore[P, ID] {
	return p.tokenStore
}

// Generate 生成Token（如果启用了tokenStore则返回短token，否则返回传统JWT）
func (p *SessionPlugin[P, ID]) Generate(ctx context.Context, user P, ttl int64) (string, error) {
	claims := p.GenerateClaims(ctx, user, ttl)

	// 如果启用了短token模式，使用Redis存储
	if p.tokenStore != nil {
		return p.GenerateShortToken(ctx, claims)
	}

	// 否则返回传统JWT
	token := jwt.NewWithClaims(p.signingMethod, claims)
	return token.SignedString([]byte(p.config.Secret))
}

// GenerateWithSessionCap 同 Generate，但按 entity 会话超时策略缩短非 API 用户的有效期
// （sessionCap>0 且小于全局配置时生效）。短 token 模式下 Redis TTL 随 claims 过期时间缩短。
func (p *SessionPlugin[P, ID]) GenerateWithSessionCap(ctx context.Context, user P, ttl int64, sessionCap time.Duration) (string, error) {
	claims := p.GenerateClaimsWithSessionCap(ctx, user, ttl, sessionCap)

	if p.tokenStore != nil {
		return p.GenerateShortToken(ctx, claims)
	}

	token := jwt.NewWithClaims(p.signingMethod, claims)
	return token.SignedString([]byte(p.config.Secret))
}

func (p *SessionPlugin[P, ID]) GenerateClaims(ctx context.Context, user P, ttl int64) *SessionClaims[P, ID] {
	return p.generateClaims(ctx, user, ttl, 0)
}

// GenerateClaimsWithSessionCap 同 GenerateClaims，但对非 API 用户的 token 有效期
// 追加一个上限（sessionCap>0 时生效）。来源：entity SecurityConfig.SessionTimeoutMins
// （settings/security 页配置的会话超时策略）。API 用户不受影响（保持 365 天+滑动窗口）。
func (p *SessionPlugin[P, ID]) GenerateClaimsWithSessionCap(ctx context.Context, user P, ttl int64, sessionCap time.Duration) *SessionClaims[P, ID] {
	return p.generateClaims(ctx, user, ttl, sessionCap)
}

func (p *SessionPlugin[P, ID]) generateClaims(ctx context.Context, user P, ttl int64, sessionCap time.Duration) *SessionClaims[P, ID] {
	user = p.ops.Redact(user)
	now := time.Now()
	var expireAt time.Time
	// 对于 API 用户，在 token中使用较长的最大生命周期（365天），实际过期基于滑动窗口
	if p.ops.IsAPI(user) {
		expireAt = now.Add(365 * 24 * time.Hour) // 365天最大生命周期
	} else {
		expireAt = now.Add(p.config.GetExpireIn()) // 从配置获取有效期
		if sessionCap > 0 && sessionCap < p.config.GetExpireIn() {
			expireAt = now.Add(sessionCap) // entity 会话超时策略：取更短的有效期
		}
	}

	lg.Infoc(ctx, "generate token, ttl=%d, expireAt=%s", ttl, expireAt.Format(time.RFC3339))
	return &SessionClaims[P, ID]{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    p.config.Issuer,                     // 签发者
			Subject:   "user-auth",                         // 主题
			Audience:  jwt.ClaimStrings{p.config.Audience}, // 接收方
			ExpiresAt: jwt.NewNumericDate(expireAt),        // 过期时间
			NotBefore: jwt.NewNumericDate(now),             // 生效时间（可选）
			IssuedAt:  jwt.NewNumericDate(now),             // 签发时间
			ID:        p.ops.FormatID(p.ops.ID(user)),      // 唯一标识（可选）
		},
		LoginUser:  p.ops.ForClaims(user), // 注入用户信息
		TTL:        ttl,                   // 保存用户指定的 TTL
		UpdateTime: now,                   // 初始化更新时间
	}
}

// Parse 解析验证Token（自动识别短token或传统JWT）
func (p *SessionPlugin[P, ID]) Parse(tokenString string) (*SessionClaims[P, ID], error) {
	// 检查是否为短token格式
	if IsShortToken(tokenString) {
		return p.ParseShortToken(context.Background(), tokenString)
	}

	// 传统JWT解析
	return p.ParseTraditionalJWT(tokenString)
}

// ParseWithContext 带context的解析方法（推荐用于短token）
func (p *SessionPlugin[P, ID]) ParseWithContext(ctx context.Context, tokenString string) (*SessionClaims[P, ID], error) {
	// 检查是否为短token格式
	if IsShortToken(tokenString) {
		return p.ParseShortToken(ctx, tokenString)
	}

	// 传统JWT解析
	return p.ParseTraditionalJWT(tokenString)
}

// GenerateWithClaims 使用自定义 Claims 生成 Token（内部方法，不对外暴露）
func (p *SessionPlugin[P, ID]) generateWithClaims(claims *SessionClaims[P, ID]) (string, error) {
	token := jwt.NewWithClaims(p.signingMethod, claims)
	return token.SignedString([]byte(p.config.Secret))
}

// GenerateWithImpersonation 生成包含模拟信息的 Token（公共方法，封装 Claims 构建逻辑）
func (p *SessionPlugin[P, ID]) GenerateWithImpersonation(ctx context.Context, user P, ttl int64, impersonation *MockClaims[P, ID]) (string, error) {
	if impersonation == nil || impersonation.ExpiresTime.IsZero() {
		return "", fmt.Errorf("impersonation expiry is required")
	}

	claims := p.GenerateClaims(ctx, user, ttl)
	// Mock sessions have a shorter lifetime than the normal login token. Make
	// the JWT itself expire at the mock deadline as a second line of defense;
	// authenticateUser also validates MockContext.ExpiresTime for short tokens
	// and legacy JWTs that were issued before this bound was applied.
	if claims.ExpiresAt == nil || impersonation.ExpiresTime.Before(claims.ExpiresAt.Time) {
		claims.ExpiresAt = jwt.NewNumericDate(impersonation.ExpiresTime)
	}
	claims.Mock = impersonation

	// 如果启用了短token模式，使用Redis存储
	if p.tokenStore != nil {
		return p.GenerateShortToken(ctx, claims)
	}

	return p.generateWithClaims(claims)
}

// GenerateWithRAMContext generates a token with RAM sub-account context.
func (p *SessionPlugin[P, ID]) GenerateWithRAMContext(ctx context.Context, user P, ttl int64, ramCtx *RAMClaims[ID]) (string, error) {
	return p.GenerateWithRAMContextAndSessionCap(ctx, user, ttl, ramCtx, 0)
}

// GenerateWithRAMContextAndSessionCap 同 GenerateWithRAMContext，附加会话时长上限。
func (p *SessionPlugin[P, ID]) GenerateWithRAMContextAndSessionCap(ctx context.Context, user P, ttl int64, ramCtx *RAMClaims[ID], sessionCap time.Duration) (string, error) {
	claims := p.GenerateClaimsWithSessionCap(ctx, user, ttl, sessionCap)
	claims.RAM = ramCtx

	if p.tokenStore != nil {
		return p.GenerateShortToken(ctx, claims)
	}

	return p.generateWithClaims(claims)
}

func (p *SessionPlugin[P, ID]) GetConfig() *JWTConfig {
	return p.config
}

// MarkUserTokensNeedRefresh 标记用户的所有 token 需要刷新
func (p *SessionPlugin[P, ID]) MarkUserTokensNeedRefresh(ctx context.Context, userID ID) error {
	if p.tokenStore == nil {
		return fmt.Errorf("token store not configured")
	}
	return p.tokenStore.MarkUserTokensNeedRefresh(ctx, userID)
}

// DeleteAllUserTokens 删除用户的所有 token（用于单设备登录策略）
func (p *SessionPlugin[P, ID]) DeleteAllUserTokens(ctx context.Context, userID ID) (int, error) {
	if p.tokenStore == nil {
		return 0, fmt.Errorf("token store not configured")
	}
	return p.tokenStore.DeleteAllUserTokens(ctx, userID)
}

// SessionClaims is the payload of a session token: the registered JWT claims, the
// principal, and the state of the session. It is the JSON that a signed JWT carries
// and that sits in Redis behind a short token. Names, tags and order are the wire
// format that browsers and other pods hold, and they do not change.
type SessionClaims[P any, ID comparable] struct {
	jwt.RegisteredClaims
	LoginUser P     `json:"loginUser"`
	TTL       int64 `json:"ttl,omitempty"` // 用户指定的 TTL（秒），用于滑动过期

	// 🆕 模拟上下文(仅模拟时存在)
	Mock *MockClaims[P, ID] `json:"mock,omitempty"`

	// RAM context for RAM sub-account sessions
	RAM *RAMClaims[ID] `json:"ram,omitempty"`

	// 🆕 记录 claims 更新时间，用于定期同步数据库数据
	UpdateTime time.Time `json:"updateTime,omitempty"`

	// 🆕 标记是否需要刷新用户信息（当用户数据更新时设置为 true）
	NeedRefresh bool `json:"needRefresh,omitempty"`
}

// RAMClaims carries RAM sub-account identity context in JWT claims.
type RAMClaims[ID comparable] struct {
	ParentUserID   ID     `json:"parentUserId"`
	ParentUserKey  string `json:"parentUserKey"`
	ParentUsername string `json:"parentUsername"`
}

// MockClaims 模拟会话上下文
type MockClaims[P any, ID comparable] struct {
	OriginalUserID   ID        `json:"originalUserId"`   // 真实操作者ID
	OriginalUserKey  string    `json:"originalUserKey"`  // 真实操作者标识(邮箱/appkey)
	OriginalUserType uint64    `json:"originalUserType"` // the operator's primary entity type, one bit of the host's entity-type enum (hotel: platform 1, tenant 2, ...)
	TargetUserID     ID        `json:"targetUserId"`     // 被模拟用户ID
	SessionID        string    `json:"sessionId"`        // 会话ID(用于审计追踪)
	MockedTime       time.Time `json:"mockedTime"`       // 模拟开始时间
	ExpiresTime      time.Time `json:"expiresTime"`      // 会话过期时间
	OriginalUser     P         `json:"originalUserInfo"` // 原始用户信息快照(用于订单审计)
	// Source 标识触发 mock 的入口 (NAV-BE-061)："customer_detail"（推荐，Customers
	// 详情入口）或 "online_portal"（已 deprecated 的 /customer-portal-access 页）。
	// 供 FE mock banner 展示来源文案；空值表示未知。
	Source string `json:"source,omitempty"`
}
