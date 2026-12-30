package httpdispatcher

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

func (s *ServiceDispatcher) storeAPIAccessRecord(
	ctx context.Context,
	userKey string,
	cacheKey string,
	record APIAccessRecord,
	ttlSeconds int64,
	lastUseTTL time.Duration,
) error {
	ttl := time.Duration(ttlSeconds) * time.Second
	recordJSON := jsonString(record)
	// 与 loadAPIAccessRecord 的 nil-cache 降级语义对齐：无 cache 时跳过
	// 访问记录持久化（滑动过期退化为 JWT 过期判断），不阻断认证。
	if s.cache == nil {
		return nil
	}
	return s.cache.PipelinedCtx(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, cacheKey, recordJSON, ttl)
		pipe.Set(ctx, accessRecordLastAccessKey(userKey), record.LastAccessTime, lastUseTTL)
		pipe.Incr(ctx, accessRecordAccessCountKey(userKey))
		pipe.Expire(ctx, accessRecordAccessCountKey(userKey), ttl)
		return nil
	})
}

// The key layout of API access records. user/service reads the same keys through
// hotel/common/accessrecord (team member activity), so the two must agree;
// jsonx_contract_test.go compares them.
const (
	accessRecordDetailPrefix      = "access_record:"
	accessRecordLastAccessPrefix  = "access_record_summary:last_access:"
	accessRecordAccessCountPrefix = "access_record_summary:access_count:"
)

func accessRecordDetailKey(userKey, clientIP string) string {
	return accessRecordDetailPrefix + userKey + ":" + clientIP
}

func accessRecordLastAccessKey(userKey string) string {
	return accessRecordLastAccessPrefix + userKey
}

func accessRecordAccessCountKey(userKey string) string {
	return accessRecordAccessCountPrefix + userKey
}
