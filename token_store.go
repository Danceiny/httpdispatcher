package httpdispatcher

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/Danceiny/httpdispatcher/tokenstore"
)

const (
	// authKeyspace Redis key namespace the two prefixes below share
	authKeyspace = "auth:"
	// TokenIDPrefix Redis key prefix for token storage
	TokenIDPrefix = authKeyspace + "token:"
	// UserTokensPrefix Redis key prefix for user token set
	UserTokensPrefix = authKeyspace + "user_tokens:"
	// TokenIDLength 生成的token ID长度（base64编码后约43字符）
	TokenIDLength = 32
	// ShortTokenPrefix 短token的前缀，用于区分短token和传统JWT
	ShortTokenPrefix = "ST:"
)

var (
	// ErrTokenNotFound token不存在
	ErrTokenNotFound = tokenstore.ErrNotFound
	// ErrTokenExpired token已过期
	ErrTokenExpired = tokenstore.ErrExpired
	// ErrTokenStoreUnavailable token存储不可用（例如Redis不可用）
	ErrTokenStoreUnavailable = tokenstore.ErrUnavailable
)

// IsTokenNotFound 判断是否为token不存在错误
func IsTokenNotFound(err error) bool {
	return tokenstore.IsNotFound(err)
}

// IsTokenExpired 判断是否为token已过期错误
func IsTokenExpired(err error) bool {
	return tokenstore.IsExpired(err)
}

// IsTokenMissing 判断是否为token不存在或过期错误
func IsTokenMissing(err error) bool {
	return tokenstore.IsMissing(err)
}

// IsTokenStoreUnavailable 判断是否为token存储不可用错误
func IsTokenStoreUnavailable(err error) bool {
	return tokenstore.IsUnavailable(err)
}

// SessionStore 定义token存储接口
type SessionStore[P any, ID comparable] interface {
	// Store 存储JWT claims，返回短token ID
	Store(ctx context.Context, claims *SessionClaims[P, ID], ttl time.Duration) (string, error)
	// Load 根据短token ID加载JWT claims
	Load(ctx context.Context, tokenID string) (*SessionClaims[P, ID], error)
	// Delete 删除指定的token
	Delete(ctx context.Context, tokenID string) error
	// Refresh 刷新token的TTL
	Refresh(ctx context.Context, tokenID string, ttl time.Duration) error
	// Update 更新已存在的 token claims
	Update(ctx context.Context, tokenID string, claims *SessionClaims[P, ID]) error
	// MarkUserTokensNeedRefresh 标记指定用户的所有活跃 token 需要刷新
	MarkUserTokensNeedRefresh(ctx context.Context, userID ID) error
	// DeleteAllUserTokens 删除指定用户的所有 token（用于单设备登录策略），返回删除的数量
	DeleteAllUserTokens(ctx context.Context, userID ID) (int, error)
}

// RedisSessionStore 基于Redis的token存储实现
type RedisSessionStore[P any, ID comparable] struct {
	cache    RedisClient
	kv       tokenstore.Store
	fallback *tokenstore.MemoryStore
	ops      SessionOps[P, ID]
}

// NewRedisSessionStore 创建Redis token存储。ops 缺任何一个函数都是接线错误，
// 构造时 panic，不留到第一个请求再暴露。
func NewRedisSessionStore[P any, ID comparable](cache RedisClient, ops SessionOps[P, ID]) *RedisSessionStore[P, ID] {
	ops.mustValidate()
	return &RedisSessionStore[P, ID]{
		cache: cache,
		kv:    tokenstore.NewRedisStore(cache),
		ops:   ops,
	}
}

// NewRedisSessionStoreWithMemoryFallback 创建带本地内存降级的Redis token存储
func NewRedisSessionStoreWithMemoryFallback[P any, ID comparable](cache RedisClient, ops SessionOps[P, ID]) *RedisSessionStore[P, ID] {
	ops.mustValidate()
	fallback := tokenstore.NewMemoryStore()
	kv := tokenstore.NewFailoverStore(tokenstore.NewRedisStore(cache), fallback, ttlFromClaimsJSON[P, ID])
	store := &RedisSessionStore[P, ID]{
		cache:    cache,
		kv:       kv,
		fallback: fallback,
		ops:      ops,
	}
	store.startUserTokenSetAudit()
	return store
}

func ttlFromClaimsJSON[P any, ID comparable](value []byte) time.Duration {
	claims, err := fromJSONBytes[SessionClaims[P, ID]](value)
	if err != nil {
		return DefaultIdleTimeout
	}
	if claims.TTL > 0 {
		return time.Duration(claims.TTL) * time.Second
	}
	if claims.ExpiresAt != nil {
		ttl := time.Until(claims.ExpiresAt.Time)
		if ttl > 0 {
			return ttl
		}
	}
	return DefaultIdleTimeout
}

// generateTokenID 生成随机的token ID
func generateTokenID() (string, error) {
	bytes := make([]byte, TokenIDLength)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate random bytes failed: %w", err)
	}
	// 使用URL安全的base64编码，避免特殊字符
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// Store 存储JWT claims到Redis，返回短token ID
func (s *RedisSessionStore[P, ID]) Store(ctx context.Context, claims *SessionClaims[P, ID], ttl time.Duration) (string, error) {
	tokenID, err := generateTokenID()
	if err != nil {
		return "", err
	}

	key := TokenIDPrefix + tokenID
	if err = s.kv.Set(ctx, key, []byte(jsonString(claims)), ttl); err != nil {
		return "", fmt.Errorf("store token failed: %w", err)
	}

	// 维护用户 token 集合（用于批量标记刷新）
	if s.ops.Present(claims.LoginUser) {
		if userID := s.ops.ID(claims.LoginUser); s.ops.ValidID(userID) {
			setKey := s.userTokenSetKey(userID)
			s.rememberUserToken(ctx, setKey, tokenID, ttl)
		}
	}

	lg.Debugc(ctx, "stored token: id=%s, userId=%s, ttl=%v", tokenIDForLog(tokenID), s.ops.userIDForLog(claims.LoginUser), ttl)
	return ShortTokenPrefix + tokenID, nil
}

// Load 从Redis加载JWT claims
func (s *RedisSessionStore[P, ID]) Load(ctx context.Context, shortToken string) (*SessionClaims[P, ID], error) {
	tokenID := extractTokenID(shortToken)
	key := TokenIDPrefix + tokenID

	claimsBytes, err := s.kv.Get(ctx, key)
	if err != nil {
		return nil, err
	}

	claims, err := fromJSONBytes[SessionClaims[P, ID]](claimsBytes)
	if err != nil {
		return nil, fmt.Errorf("unmarshal token claims failed: %w", err)
	}

	lg.Debugc(ctx, "loaded token: id=%s, userId=%s", tokenIDForLog(tokenID), s.ops.userIDForLog(claims.LoginUser))
	return &claims, nil
}

// Delete 从Redis删除token
// 注意：不主动清理用户token集合，延迟到 MarkUserTokensNeedRefresh 时自动清理过期条目
func (s *RedisSessionStore[P, ID]) Delete(ctx context.Context, shortToken string) error {
	tokenID := extractTokenID(shortToken)
	key := TokenIDPrefix + tokenID

	if err := s.kv.Delete(ctx, key); err != nil {
		return err
	}

	lg.Debugc(ctx, "deleted token: id=%s", tokenIDForLog(tokenID))
	return nil
}

// Refresh 刷新token的TTL
func (s *RedisSessionStore[P, ID]) Refresh(ctx context.Context, shortToken string, ttl time.Duration) error {
	tokenID := extractTokenID(shortToken)
	key := TokenIDPrefix + tokenID

	return s.kv.Refresh(ctx, key, ttl)
}

// Update 更新 Redis 中的 token claims，不改变 TTL
func (s *RedisSessionStore[P, ID]) Update(ctx context.Context, shortToken string, claims *SessionClaims[P, ID]) error {
	tokenID := extractTokenID(shortToken)
	key := TokenIDPrefix + tokenID

	if err := s.kv.Update(ctx, key, []byte(jsonString(claims))); err != nil {
		return err
	}

	lg.Debugc(ctx, "updated token claims: id=%s, userId=%s", tokenIDForLog(tokenID), s.ops.userIDForLog(claims.LoginUser))
	return nil
}

// IsShortToken 判断是否为短token格式（不区分大小写）
func IsShortToken(token string) bool {
	if len(token) <= len(ShortTokenPrefix) {
		return false
	}
	// 不区分大小写比较前缀
	prefix := token[:len(ShortTokenPrefix)]
	return strings.EqualFold(prefix, ShortTokenPrefix)
}

// extractTokenID 从短token中提取tokenID
func extractTokenID(shortToken string) string {
	if IsShortToken(shortToken) {
		return shortToken[len(ShortTokenPrefix):]
	}
	return shortToken
}

// tokenIDForLog 把 tokenID 缩成日志里用的短指纹：前 6 位...后 4 位。tokenID 就是短 token 的
// 正文（客户端持有 ST:<tokenID>，Redis 键是 auth:token:<tokenID>），完整地写进日志，读日志的人
// 就能拼出一个有效会话。指纹的位数够对上客户端报的 ID，拼不回去。形态与 tokenstore 的
// logSafeKey 相同，同一个令牌在这里和内存降级的日志行里读起来一致。12 位及以下原样返回：
// 它不可能是签发出去的令牌。
func tokenIDForLog(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:6] + "..." + id[len(id)-4:]
}

// tokenKeyForLog 是 tokenIDForLog 对 auth:token:<tokenID> 键的版本：前缀保持可读，ID 缩成指纹。
// 这个存储里的键都带这个前缀。
func tokenKeyForLog(key string) string {
	return TokenIDPrefix + tokenIDForLog(strings.TrimPrefix(key, TokenIDPrefix))
}

// userTokenSetKey 生成用户token集合的Redis key
func (s *RedisSessionStore[P, ID]) userTokenSetKey(userID ID) string {
	return UserTokensPrefix + s.ops.FormatID(userID)
}
