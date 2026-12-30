package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// 写后失效的分块删除（hotel-be#35207）
//
// 索引集合会涨到十几万键（lookout.Estimator 的响应键带会话粒度，UAT 实测 14.2 万），
// 旧实现把它们全部塞进一条 DEL：Dragonfly 对单条命令的 multibulk 参数个数有预算，
// 超限直接回 "invalid multibulk length"，失效从此永远失败，缓存键只增不减。
// 这里用一个按 Dragonfly 的预算拒绝超长命令的 Redis 钉住：
//   - 大索引必须分块删除，每条命令都在预算内，全部键都被删掉；
//   - 索引集合与 user_api 登记集合在删除后一并清掉；
//   - 小索引（不足一块）行为不变。

// batchRedis 是分块删除测试的 RedisClient：命令和脚本都真的跑在 miniredis 上，只在一条
// 命令的参数超过 multibulkLimit 时按 Dragonfly 的行为拒绝。
type batchRedis struct {
	*sessionRedis
	mr             *miniredis.Miniredis
	multibulkLimit int
	oversizedCalls int
	lastOversized  int
}

var _ RedisClient = (*batchRedis)(nil)

func newBatchRedis(t *testing.T, multibulkLimit int) *batchRedis {
	t.Helper()
	mr := miniredis.RunT(t)
	client := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &batchRedis{sessionRedis: &sessionRedis{c: client}, mr: mr, multibulkLimit: multibulkLimit}
}

func (r *batchRedis) within(args int) error {
	if args <= r.multibulkLimit {
		return nil
	}
	r.oversizedCalls++
	r.lastOversized = args
	return errors.New("ERR Protocol error: invalid multibulk length")
}

func (r *batchRedis) DelCtx(ctx context.Context, keys ...string) (int, error) {
	if err := r.within(1 + len(keys)); err != nil {
		return 0, err
	}
	return r.sessionRedis.DelCtx(ctx, keys...)
}

func (r *batchRedis) EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error) {
	if err := r.within(3 + len(keys) + len(args)); err != nil {
		return nil, err
	}
	return r.sessionRedis.EvalCtx(ctx, script, keys, args...)
}

// tenantScoper 是测试用的 CacheScoper：userContext 与 tenantBase 同形，无变体。
type tenantScoper struct{}

func (tenantScoper) UserContext(_ *Context, _ bool) string { return batchTestTenant }
func (tenantScoper) TenantBase(scope string) string        { return scope }
func (tenantScoper) UserContextVariants(_ *Context, userContext string) []string {
	return []string{userContext}
}
func (tenantScoper) HeaderContext(_ Header) string { return "" }
func (tenantScoper) KeyedRequest(_ reflect.Value) any {
	return nil
}
func (tenantScoper) SkipRead(_ Header) bool  { return false }
func (tenantScoper) SkipWrite(_ Header) bool { return false }

const (
	batchTestTenant    = "tenant:demo"
	batchTestAPI       = "lookout.Estimator"
	batchTestIndexSize = 1201
	batchTestBulkLimit = 512
)

func setupBatchInvalidation(t *testing.T, indexSize int) (*ServiceDispatcher, *batchRedis) {
	t.Helper()
	previous := SetHooks(Hooks{CacheScoper: tenantScoper{}})
	t.Cleanup(func() { SetHooks(previous) })

	cache := newBatchRedis(t, batchTestBulkLimit)
	ctx, expiry := context.Background(), float64(time.Now().Add(5*time.Minute).UnixMilli())
	for i := 0; i < indexSize; i++ {
		require.NoError(t, cache.SetexCtx(ctx, batchTestKey(i), "cached-body", 300))
		require.NoError(t, cache.c.ZAdd(ctx, httpKeysIndexName(batchTestTenant, batchTestAPI), red.Z{Score: expiry, Member: batchTestKey(i)}).Err())
	}
	_, err := cache.SaddCtx(ctx, "user_api:"+batchTestTenant, batchTestAPI)
	require.NoError(t, err)

	dispatcher := &ServiceDispatcher{}
	dispatcher.WithCache(cache)
	return dispatcher, cache
}

func batchTestKey(i int) string {
	return fmt.Sprintf("http:%s:%s:%d", batchTestTenant, batchTestAPI, i)
}

func TestInvalidationDeletesIndexInChunks(t *testing.T) {
	for _, indexSize := range []int{0, 3, batchTestIndexSize} {
		t.Run(fmt.Sprint(indexSize), func(t *testing.T) {
			dispatcher, cache := setupBatchInvalidation(t, indexSize)

			dispatcher.invalidateUserApiCachesAsync(context.Background(), batchTestTenant, []string{batchTestTenant})

			require.Zero(t, cache.oversizedCalls, "单条命令带了 %d 个参数，超过 multibulk 预算会被 Dragonfly 拒绝", cache.lastOversized)
			require.Empty(t, cache.mr.Keys(), "响应、索引和 user_api 登记都要清掉")
		})
	}
}
