package httpdispatcher

import (
	"context"
	"reflect"

	red "github.com/redis/go-redis/v9"
)

// RedisClient is the slice of a Redis client the dispatcher uses: response
// caching and its invalidation index, the rate-limit window counters, and the
// token and access-record scripts. hotel's *redis.Redis from go-zero satisfies it
// as it is, and so would any client that offers these calls. ZrangeCtx uses
// go-zero's exact signature, without its package-specific scored Pair type.
type RedisClient interface {
	GetCtx(ctx context.Context, key string) (string, error)
	SetexCtx(ctx context.Context, key, value string, seconds int) error
	DelCtx(ctx context.Context, keys ...string) (int, error)
	ExistsCtx(ctx context.Context, key string) (bool, error)
	ExpireCtx(ctx context.Context, key string, seconds int) error
	SaddCtx(ctx context.Context, key string, values ...any) (int, error)
	SmembersCtx(ctx context.Context, key string) ([]string, error)
	ZrangeCtx(ctx context.Context, key string, start, stop int64) ([]string, error)
	ScanCtx(ctx context.Context, cursor uint64, match string, count int64) ([]string, uint64, error)
	EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error)
	PipelinedCtx(ctx context.Context, fn func(red.Pipeliner) error) error
}

// clientOrNil turns a nil pointer wrapped in an interface back into a nil
// interface. The dispatcher treats "no cache" as an absent client and degrades
// (sliding expiry falls back to the token's own expiry, response caching is off),
// and callers that hold a nil *redis.Redis variable would otherwise hand it a
// client that panics on first use.
func clientOrNil(c RedisClient) RedisClient {
	if c == nil {
		return nil
	}
	if v := reflect.ValueOf(c); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	return c
}
