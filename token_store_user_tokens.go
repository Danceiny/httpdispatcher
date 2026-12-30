package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Danceiny/httpdispatcher/tokenstore"
	red "github.com/redis/go-redis/v9"
)

const (
	userTokenSetAuditScanCount = 200
	userTokenSetAuditMaxKeys   = 10000
	userTokenSetAuditTimeout   = 5 * time.Second

	storeUserTokenScript = `
	local keyType = redis.call('TYPE', KEYS[1]).ok
	if keyType ~= 'none' and keyType ~= 'set' then
		redis.call('DEL', KEYS[1])
	end
	local count = redis.call('SCARD', KEYS[1])
	if count >= 100 then
		redis.call('SPOP', KEYS[1], count - 99)
	end
	redis.call('SADD', KEYS[1], ARGV[1])
	redis.call('EXPIRE', KEYS[1], ARGV[2])
	return 1
`

	healUserTokenSetTypeScript = `
	local keyType = redis.call('TYPE', KEYS[1]).ok
	if keyType ~= 'none' and keyType ~= 'set' then
		redis.call('DEL', KEYS[1])
		return keyType
	end
	return ''
`
)

func (s *RedisSessionStore[P, ID]) startUserTokenSetAudit() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), userTokenSetAuditTimeout)
		defer cancel()

		scanned, healed, err := s.auditAndHealUserTokenSets(ctx, userTokenSetAuditMaxKeys)
		if err != nil {
			lg.Warnc(ctx, "auth user token set audit failed: scanned=%d healed=%d err=%v", scanned, healed, err)
			return
		}
		if healed > 0 {
			lg.Warnc(ctx, "healed wrong-typed auth user token sets during startup audit: scanned=%d healed=%d", scanned, healed)
		}
	}()
}

func (s *RedisSessionStore[P, ID]) auditAndHealUserTokenSets(ctx context.Context, maxKeys int) (scanned int, healed int, err error) {
	if maxKeys <= 0 {
		return 0, 0, nil
	}

	var cursor uint64
	for {
		if ctx.Err() != nil {
			return scanned, healed, ctx.Err()
		}

		keys, nextCursor, err := s.cache.ScanCtx(ctx, cursor, UserTokensPrefix+"*", userTokenSetAuditScanCount)
		if err != nil {
			return scanned, healed, err
		}

		for _, key := range keys {
			if scanned >= maxKeys {
				return scanned, healed, nil
			}
			scanned++
			wasHealed, err := s.healUserTokenSetIfWrongType(ctx, key)
			if err != nil {
				return scanned, healed, err
			}
			if wasHealed {
				healed++
			}
		}

		cursor = nextCursor
		if cursor == 0 {
			return scanned, healed, nil
		}
	}
}

func (s *RedisSessionStore[P, ID]) healUserTokenSetIfWrongType(ctx context.Context, setKey string) (bool, error) {
	res, err := s.cache.EvalCtx(ctx, healUserTokenSetTypeScript, []string{setKey})
	if err != nil {
		return false, err
	}
	wrongType := redisStringResult(res)
	if wrongType == "" {
		return false, nil
	}
	lg.Warnc(ctx, "healed wrong-typed user token set: key=%s type=%s", setKey, wrongType)
	return true, nil
}

func redisStringResult(value interface{}) string {
	switch v := value.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return ""
	}
}

func (s *RedisSessionStore[P, ID]) rememberUserToken(ctx context.Context, setKey, tokenID string, ttl time.Duration) {
	// Keep this best-effort, matching the original token write contract.
	if _, err := s.cache.EvalCtx(ctx, storeUserTokenScript, []string{setKey}, tokenID, int(ttl.Seconds())); err != nil {
		lg.Warnc(ctx, "remember user token failed: setKey=%s tokenID=%s err=%v", setKey, tokenIDForLog(tokenID), err)
	}
}

// MarkUserTokensNeedRefresh 标记指定用户的所有活跃 token 需要刷新
func (s *RedisSessionStore[P, ID]) MarkUserTokensNeedRefresh(ctx context.Context, userID ID) error {
	if !s.ops.ValidID(userID) {
		return fmt.Errorf("invalid user ID")
	}

	setKey := s.userTokenSetKey(userID)
	tokenIDs, err := s.loadUserTokenIDs(ctx, setKey)
	var redisErr error
	if err != nil {
		redisErr = fmt.Errorf("%w: get user token set failed: %v", ErrTokenStoreUnavailable, err)
	} else if len(tokenIDs) > 0 {
		// 标记并收集有效 token
		var validIDs []interface{}
		marked := 0
		for _, tokenID := range tokenIDs {
			if s.markTokenNeedRefresh(ctx, tokenID) {
				marked++
			}
			// 检查 token 是否存在（用于后续清理）
			if exists, _ := s.cache.ExistsCtx(ctx, TokenIDPrefix+tokenID); exists {
				validIDs = append(validIDs, tokenID)
			}
		}

		// 清理已过期的 tokenID
		if len(validIDs) < len(tokenIDs) {
			s.rebuildUserTokenSet(ctx, setKey, validIDs)
		}

		lg.Infoc(ctx, "marked %d/%d tokens for refresh, user=%s", marked, len(tokenIDs), s.ops.FormatID(userID))
	}

	// 内存降级标记（Redis不可用时仍可标记内存 token）
	if s.fallback != nil {
		s.markUserTokensNeedRefreshInMemory(ctx, userID)
	}

	return redisErr
}

func (s *RedisSessionStore[P, ID]) loadUserTokenIDs(ctx context.Context, setKey string) ([]string, error) {
	tokenIDs, err := s.cache.SmembersCtx(ctx, setKey)
	if err == nil || errors.Is(err, red.Nil) {
		return tokenIDs, nil
	}
	if !isRedisWrongType(err) {
		return nil, err
	}

	_, _ = s.healUserTokenSetIfWrongType(ctx, setKey)
	return nil, nil
}

func isRedisWrongType(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToUpper(err.Error()), "WRONGTYPE")
}

// markTokenNeedRefresh 标记单个 token 需要刷新，返回是否成功
func (s *RedisSessionStore[P, ID]) markTokenNeedRefresh(ctx context.Context, tokenID string) bool {
	key := TokenIDPrefix + tokenID

	claimsJSON, err := s.cache.GetCtx(ctx, key)
	if err != nil || claimsJSON == "" {
		return false
	}

	claims, err := fromJSONString[SessionClaims[P, ID]](claimsJSON)
	if err != nil {
		return false
	}

	claims.NeedRefresh = true

	// 使用 Lua 脚本保证更新原子性，避免覆盖并发的 Refresh TTL
	script := `
		local ttl = redis.call('TTL', KEYS[1])
		if ttl == -1 then
			redis.call('SET', KEYS[1], ARGV[1])
			return 1
		elseif ttl == -2 then
			return 0
		end
		redis.call('SETEX', KEYS[1], ttl, ARGV[1])
		return 1
	`
	res, err := s.cache.EvalCtx(ctx, script, []string{key}, jsonString(claims))
	if err != nil {
		return false
	}

	if val, ok := res.(int64); ok && val == 1 {
		return true
	}
	return false
}

// rebuildUserTokenSet 重建用户 token 集合
func (s *RedisSessionStore[P, ID]) rebuildUserTokenSet(ctx context.Context, setKey string, validIDs []interface{}) {
	if _, err := s.cache.DelCtx(ctx, setKey); err != nil && !errors.Is(err, red.Nil) {
		lg.Warnc(ctx, "delete user token set before rebuild failed: setKey=%s err=%v", setKey, err)
	}
	if len(validIDs) == 0 {
		return
	}
	for _, id := range validIDs {
		if _, err := s.cache.SaddCtx(ctx, setKey, id); err != nil {
			lg.Warnc(ctx, "rebuild user token set add failed: setKey=%s id=%v err=%v", setKey, tokenIDForLog(fmt.Sprint(id)), err)
		}
	}
	if err := s.cache.ExpireCtx(ctx, setKey, 86400); err != nil {
		lg.Warnc(ctx, "rebuild user token set expire failed: setKey=%s err=%v", setKey, err)
	}
}

func (s *RedisSessionStore[P, ID]) markUserTokensNeedRefreshInMemory(ctx context.Context, userID ID) {
	if s.fallback == nil {
		return
	}
	s.fallback.Range(func(key string, value []byte, primaryStored bool) bool {
		claims, err := fromJSONBytes[SessionClaims[P, ID]](value)
		if err != nil {
			return true
		}
		if s.ops.Present(claims.LoginUser) && s.ops.ID(claims.LoginUser) == userID {
			claims.NeedRefresh = true
			if err := s.fallback.Update(ctx, key, []byte(jsonString(claims))); err != nil {
				lg.Warnc(ctx, "mark fallback user token need refresh failed: key=%s user=%s err=%v", tokenKeyForLog(key), s.ops.FormatID(userID), err)
			}
		}
		return true
	})
}

// DeleteAllUserTokens 删除指定用户的所有 token，返回删除的数量。
// 用于单设备登录策略：新登录时清除所有旧 token，使其他设备会话失效。
func (s *RedisSessionStore[P, ID]) DeleteAllUserTokens(ctx context.Context, userID ID) (int, error) {
	if !s.ops.ValidID(userID) {
		return 0, fmt.Errorf("invalid user ID")
	}

	setKey := s.userTokenSetKey(userID)
	tokenIDs, err := s.loadUserTokenIDs(ctx, setKey)
	var redisErr error
	if err != nil {
		redisErr = fmt.Errorf("%w: get user token set failed: %v", ErrTokenStoreUnavailable, err)
	} else if len(tokenIDs) > 0 {
		deleted := 0
		for _, tokenID := range tokenIDs {
			key := TokenIDPrefix + tokenID
			if err := s.kv.Delete(ctx, key); err != nil && !tokenstore.IsNotFound(err) {
				lg.Warnc(ctx, "failed to delete token %s during bulk cleanup: %v", tokenIDForLog(tokenID), err)
				continue
			}
			deleted++
		}

		// 清空用户 token 集合
		if _, err := s.cache.DelCtx(ctx, setKey); err != nil && !errors.Is(err, red.Nil) {
			lg.Warnc(ctx, "delete user token set after bulk cleanup failed: setKey=%s err=%v", setKey, err)
		}

		if deleted > 0 {
			lg.Infoc(ctx, "deleted %d/%d tokens for user=%s (single-device enforcement)", deleted, len(tokenIDs), s.ops.FormatID(userID))
		}
	}

	// 内存降级清理
	if s.fallback != nil {
		s.deleteAllUserTokensInMemory(ctx, userID)
	}

	return 0, redisErr
}

func (s *RedisSessionStore[P, ID]) deleteAllUserTokensInMemory(ctx context.Context, userID ID) {
	if s.fallback == nil {
		return
	}
	var keysToDelete []string
	s.fallback.Range(func(key string, value []byte, primaryStored bool) bool {
		claims, err := fromJSONBytes[SessionClaims[P, ID]](value)
		if err != nil {
			return true
		}
		if s.ops.Present(claims.LoginUser) && s.ops.ID(claims.LoginUser) == userID {
			keysToDelete = append(keysToDelete, key)
		}
		return true
	})
	for _, key := range keysToDelete {
		if err := s.fallback.Delete(ctx, key); err != nil {
			lg.Warnc(ctx, "delete fallback user token failed: key=%s user=%s err=%v", tokenKeyForLog(key), s.ops.FormatID(userID), err)
		}
	}
}
