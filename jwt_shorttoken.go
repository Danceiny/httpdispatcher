package httpdispatcher

import (
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// GenerateShortToken 生成短token（存储claims到Redis，返回tokenID）
func (p *SessionPlugin[P, ID]) GenerateShortToken(ctx context.Context, claims *SessionClaims[P, ID]) (string, error) {
	if p.tokenStore == nil {
		return "", fmt.Errorf("token store not configured")
	}

	// 计算TTL：使用claims中的过期时间
	var tokenTTL time.Duration
	if claims.ExpiresAt != nil {
		tokenTTL = time.Until(claims.ExpiresAt.Time)
		if tokenTTL <= 0 {
			tokenTTL = p.config.GetExpireIn()
		}
	} else {
		tokenTTL = p.config.GetExpireIn()
	}
	if claims.Mock == nil {
		tokenTTL += time.Hour // 普通 token 缓冲时间，防止临界点失效
	}

	// 存储到Redis并获取短token
	shortToken, err := p.tokenStore.Store(ctx, claims, tokenTTL)
	if err != nil {
		return "", fmt.Errorf("store token failed: %w", err)
	}

	lg.Infoc(ctx, "generated short token for user=%s, ttl=%v", p.ops.Key(claims.LoginUser), tokenTTL)
	return shortToken, nil
}

// GenerateTraditionalJWT 强制生成传统JWT（不使用短token，用于特殊场景）
func (p *SessionPlugin[P, ID]) GenerateTraditionalJWT(ctx context.Context, user P, ttl int64) (string, error) {
	claims := p.GenerateClaims(ctx, user, ttl)
	token := jwt.NewWithClaims(p.signingMethod, claims)
	return token.SignedString([]byte(p.config.Secret))
}

// ParseShortToken 解析短token（从Redis获取claims）
func (p *SessionPlugin[P, ID]) ParseShortToken(ctx context.Context, shortToken string) (*SessionClaims[P, ID], error) {
	if p.tokenStore == nil {
		return nil, raise(KindAuthentication, "short token not supported: token store not configured")
	}

	claims, err := p.tokenStore.Load(ctx, shortToken)
	if err != nil {
		if IsTokenStoreUnavailable(err) {
			return nil, err
		}
		if IsTokenExpired(err) {
			return nil, raise(KindAuthentication, "token expired")
		}
		if IsTokenNotFound(err) {
			return nil, raise(KindAuthentication, "token not found")
		}
		return nil, raisef(KindAuthentication, "load short token failed: %v", err)
	}

	// 验证过期时间
	if claims.ExpiresAt != nil && time.Now().After(claims.ExpiresAt.Time) {
		return nil, raise(KindAuthentication, "token expired")
	}

	return claims, nil
}

// ParseTraditionalJWT 解析传统JWT token
func (p *SessionPlugin[P, ID]) ParseTraditionalJWT(tokenString string) (*SessionClaims[P, ID], error) {
	token, err := jwt.ParseWithClaims(tokenString, &SessionClaims[P, ID]{}, func(token *jwt.Token) (interface{}, error) {
		// 验证签名方法
		if token.Method.Alg() != p.signingMethod.Alg() {
			return nil, raisef(KindAuthentication, "unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(p.config.Secret), nil
	}, jwt.WithAudience(p.config.Audience), jwt.WithIssuer(p.config.Issuer))

	if err != nil {
		return nil, raisef(KindAuthentication, "parse token err=%+v", err)
	}

	if claims, ok := token.Claims.(*SessionClaims[P, ID]); ok && token.Valid {
		return claims, nil
	}

	return nil, raisef(KindAuthentication, "invalid token, valid=%t", token.Valid)
}
