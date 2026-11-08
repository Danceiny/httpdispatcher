package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// 写后失效的分块删除（hotel-be#35207）
//
// 索引集合会涨到十几万键（lookout.Estimator 的响应键带会话粒度，UAT 实测 14.2 万），
// 旧实现把它们全部塞进一条 DEL：Dragonfly 对单条命令的 multibulk 参数个数有预算，
// 超限直接回 "invalid multibulk length"，失效从此永远失败，缓存键只增不减。
// 这几条测试用一个模拟 Dragonfly 的 fake（单条 DEL 超过 multibulkLimit 就拒绝）钉住：
//   - 大索引必须分块删除，每条 DEL 都在预算内，全部键都被删掉；
//   - 索引集合与 user_api 登记集合在删除后一并清掉；
//   - 小索引（不足一块）行为不变。

// batchRedis 是分块删除测试的 RedisClient：真实保存集合与字符串键，记录每次 DEL
// 的键数，单条 DEL 带超过 multibulkLimit 个键时按 Dragonfly 的行为拒绝。
type batchRedis struct {
	strings        map[string]string
	sets           map[string]map[string]bool
	multibulkLimit int
	oversizedCalls int
	lastOversized  int
}

var _ RedisClient = (*batchRedis)(nil)

func newBatchRedis(multibulkLimit int) *batchRedis {
	return &batchRedis{
		strings:        map[string]string{},
		sets:           map[string]map[string]bool{},
		multibulkLimit: multibulkLimit,
	}
}

func (r *batchRedis) GetCtx(_ context.Context, key string) (string, error) {
	return r.strings[key], nil
}

func (r *batchRedis) SetexCtx(_ context.Context, key, value string, _ int) error {
	r.strings[key] = value
	return nil
}

func (r *batchRedis) DelCtx(_ context.Context, keys ...string) (int, error) {
	if len(keys) > r.multibulkLimit {
		r.oversizedCalls++
		r.lastOversized = len(keys)
		return 0, errors.New("ERR Protocol error: invalid multibulk length")
	}
	deleted := 0
	for _, key := range keys {
		if _, ok := r.strings[key]; ok {
			delete(r.strings, key)
			deleted++
		} else if _, ok := r.sets[key]; ok {
			delete(r.sets, key)
			deleted++
		}
	}
	return deleted, nil
}

func (r *batchRedis) ExistsCtx(_ context.Context, key string) (bool, error) {
	_, isStr := r.strings[key]
	_, isSet := r.sets[key]
	return isStr || isSet, nil
}

func (r *batchRedis) ExpireCtx(_ context.Context, _ string, _ int) error { return nil }

func (r *batchRedis) SaddCtx(_ context.Context, key string, values ...any) (int, error) {
	set, ok := r.sets[key]
	if !ok {
		set = map[string]bool{}
		r.sets[key] = set
	}
	added := 0
	for _, v := range values {
		member := fmt.Sprint(v)
		if !set[member] {
			set[member] = true
			added++
		}
	}
	return added, nil
}

func (r *batchRedis) SmembersCtx(_ context.Context, key string) ([]string, error) {
	set, ok := r.sets[key]
	if !ok {
		return nil, nil
	}
	members := make([]string, 0, len(set))
	for member := range set {
		members = append(members, member)
	}
	return members, nil
}

func (r *batchRedis) ScanCtx(_ context.Context, cursor uint64, _ string, _ int64) ([]string, uint64, error) {
	return nil, cursor, nil
}

func (r *batchRedis) EvalCtx(_ context.Context, _ string, _ []string, _ ...any) (any, error) {
	return nil, nil
}

func (r *batchRedis) PipelinedCtx(_ context.Context, _ func(red.Pipeliner) error) error { return nil }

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
	batchTestTenant      = "tenant:demo"
	batchTestAPI         = "lookout.Estimator"
	batchTestIndexSize   = 1201
	batchTestBulkLimit   = 512
)

func setupBatchInvalidation(t *testing.T, indexSize int) (*ServiceDispatcher, *batchRedis, []string) {
	t.Helper()
	previous := SetHooks(Hooks{CacheScoper: tenantScoper{}})
	t.Cleanup(func() { SetHooks(previous) })

	fake := newBatchRedis(batchTestBulkLimit)
	for i := 0; i < indexSize; i++ {
		cacheKey := fmt.Sprintf("http:%s:%s:%d", batchTestTenant, batchTestAPI, i)
		require.NoError(t, fake.SetexCtx(context.Background(), cacheKey, "cached-body", 300))
		_, err := fake.SaddCtx(context.Background(), "http_keys:"+batchTestTenant+":"+batchTestAPI, cacheKey)
		require.NoError(t, err)
	}
	_, err := fake.SaddCtx(context.Background(), "user_api:"+batchTestTenant, batchTestAPI)
	require.NoError(t, err)

	dispatcher := &ServiceDispatcher{}
	dispatcher.WithCache(fake)
	return dispatcher, fake, nil
}

func TestInvalidationDeletesOversizedIndexInChunks(t *testing.T) {
	dispatcher, fake, _ := setupBatchInvalidation(t, batchTestIndexSize)

	dispatcher.invalidateUserApiCachesAsync(context.Background(), batchTestTenant, []string{batchTestTenant})

	require.Zero(t, fake.oversizedCalls, "单条 DEL 带了 %d 个键，超过 multibulk 预算会被 Dragonfly 拒绝", fake.lastOversized)
	indexKey := "http_keys:" + batchTestTenant + ":" + batchTestAPI
	for i := 0; i < batchTestIndexSize; i++ {
		cacheKey := fmt.Sprintf("http:%s:%s:%d", batchTestTenant, batchTestAPI, i)
		got, err := fake.GetCtx(context.Background(), cacheKey)
		require.NoError(t, err)
		require.Empty(t, got, "缓存键 %d 未被失效删除", i)
	}
	require.NotContains(t, fake.sets, indexKey, "索引集合未随失效清掉")
	require.NotContains(t, fake.sets, "user_api:"+batchTestTenant, "user_api 登记集合未清掉")
}

func TestInvalidationSmallIndexStillCleared(t *testing.T) {
	dispatcher, fake, _ := setupBatchInvalidation(t, 3)

	dispatcher.invalidateUserApiCachesAsync(context.Background(), batchTestTenant, []string{batchTestTenant})

	require.Zero(t, fake.oversizedCalls)
	require.NotContains(t, fake.sets, "http_keys:"+batchTestTenant+":"+batchTestAPI)
	for i := 0; i < 3; i++ {
		got, err := fake.GetCtx(context.Background(), fmt.Sprintf("http:%s:%s:%d", batchTestTenant, batchTestAPI, i))
		require.NoError(t, err)
		require.Empty(t, got)
	}
}
