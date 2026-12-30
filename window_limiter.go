package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// errWindowExceeded is what windowLimiter.Check returns when a scope has used up
// its quota for the current window. Any other error means Redis could not answer.
var errWindowExceeded = errors.New("httpdispatcher: window quota exceeded")

// windowLimiter is hotel/common/redis.FixedWindowLimiter as the IP rate limiter
// uses it, without the bizerr error kinds: a fixed window aligned to the window
// length, one atomic INCR+EXPIRE per check, key <prefix>:<scope>:<bucket>. The
// Redis keys and the Lua script are copied exactly, because old and new pods
// count into the same buckets; window_limiter_contract_test.go runs both
// implementations against the same Redis and compares.
type windowLimiter struct {
	cli       RedisClient
	keyPrefix string
	window    time.Duration
	max       int
}

func newWindowLimiter(cli RedisClient, keyPrefix string, window time.Duration, max int) *windowLimiter {
	return &windowLimiter{cli: cli, keyPrefix: keyPrefix, window: window, max: max}
}

// windowLimiterScript increments the bucket and sets its expiry on the first hit.
const windowLimiterScript = `
local key = ARGV[1]
local ttl = tonumber(ARGV[2])
local cnt = redis.call('INCR', key)
if cnt == 1 then
  redis.call('EXPIRE', key, ttl)
end
return cnt
`

// Check counts one hit for scope. It returns errWindowExceeded when the count
// passes the quota, and a descriptive error when Redis cannot be used.
func (l *windowLimiter) Check(ctx context.Context, scope string) error {
	if l.cli == nil {
		return fmt.Errorf("redis nil: prefix=%s scope=%s", l.keyPrefix, scope)
	}
	if l.window <= 0 || l.max <= 0 {
		return fmt.Errorf("invalid limiter config: window=%s max=%d prefix=%s scope=%s", l.window, l.max, l.keyPrefix, scope)
	}

	now := time.Now().In(time.UTC)
	bucketStart := now.Truncate(l.window)
	format := "200601021504" // minute buckets
	if l.window >= time.Hour {
		format = "2006010215" // hour buckets
	}
	key := fmt.Sprintf("%s:%s:%s", l.keyPrefix, scope, bucketStart.Format(format))

	ttl := int(bucketStart.Add(l.window).Sub(now).Seconds())
	if ttl <= 0 {
		ttl = 1
	}

	res, err := l.cli.EvalCtx(ctx, windowLimiterScript, nil, key, ttl)
	if err != nil {
		return fmt.Errorf("redis eval failed: prefix=%s scope=%s key=%s ttl=%d window=%s err=%v", l.keyPrefix, scope, key, ttl, l.window, err)
	}

	var count int64
	switch v := res.(type) {
	case int64:
		count = v
	case int:
		count = int64(v)
	case string:
		parsed, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil {
			return fmt.Errorf("redis eval result parse error(string): prefix=%s scope=%s key=%s res=%v parse_err=%v", l.keyPrefix, scope, key, res, perr)
		}
		count = parsed
	case []byte:
		parsed, perr := strconv.ParseInt(string(v), 10, 64)
		if perr != nil {
			return fmt.Errorf("redis eval result parse error(bytes): prefix=%s scope=%s key=%s res=%v parse_err=%v", l.keyPrefix, scope, key, res, perr)
		}
		count = parsed
	default:
		return fmt.Errorf("redis eval unexpected result type: prefix=%s scope=%s key=%s type=%T", l.keyPrefix, scope, key, res)
	}

	if count > int64(l.max) {
		return errWindowExceeded
	}
	return nil
}
