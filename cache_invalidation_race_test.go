package httpdispatcher

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// 失效和读请求同时进行（hotel-be#36849）。
//
// 一次失效要走好几次 Redis：读名字、读索引、删响应并去掉名字。原来最后一步把整份名字和整个索引
// 删掉，这中间写进来的响应就没有名字或没有索引，下一次写操作清不到它，旧值最长留到响应自己过期
// （默认 5 分钟）。读请求那边原来分几步存响应、记索引、记名字，失效插在中间也会漏。
// 下面的测试把另一方的动作依次插进每两次 Redis 调用之间。

// steppedRedis 在第 step 次 Redis 调用之前（从 0 数起）跑一次 interleave，
// 第 failCall 次调用（从 1 数起，0 是都不出错）回错误；replyLost 时那条命令其实执行了，只是回包丢了。
type steppedRedis struct {
	RedisClient
	step, calls int
	interleave  func()
	failCall    int
	replyLost   bool
}

func stepped[T any](r *steppedRedis, run func() (T, error)) (T, error) {
	if r.calls == r.step && r.interleave != nil {
		r.interleave()
	}
	r.calls++
	if r.calls != r.failCall {
		return run()
	}
	if r.replyLost {
		_, _ = run()
	}
	var none T
	return none, errRedisDown
}

func (r *steppedRedis) SmembersCtx(ctx context.Context, key string) ([]string, error) {
	return stepped(r, func() ([]string, error) { return r.RedisClient.SmembersCtx(ctx, key) })
}

func (r *steppedRedis) ZrangeCtx(ctx context.Context, key string, start, stop int64) ([]string, error) {
	return stepped(r, func() ([]string, error) { return r.RedisClient.ZrangeCtx(ctx, key, start, stop) })
}

func (r *steppedRedis) EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error) {
	return stepped(r, func() (any, error) { return r.RedisClient.EvalCtx(ctx, script, keys, args...) })
}

type raceWorld struct {
	t      *testing.T
	mr     *miniredis.Miniredis
	cache  RedisClient
	ttl    int    // 响应的有效期，秒
	reader string // 读请求的调用方
}

// 同一个用户的读和写，算出来的调用方后缀不一样：接口名登记在读的那个后缀下，响应索引在租户名下。
const (
	raceReader = batchTestTenant + ":user:42"
	raceWriter = batchTestTenant + ":api:false"
)

// raceScoper 从 Ext 里认调用方。写操作要翻两份登记，它自己后缀下的那份一直是空的。
type raceScoper struct{ tenantScoper }

func (raceScoper) UserContext(ctx *Context, _ bool) string {
	caller, _ := ctx.Ext.(string)
	return caller
}

func (raceScoper) TenantBase(scope string) string {
	if !strings.HasPrefix(scope, "tenant:") {
		return ""
	}
	return strings.Join(strings.SplitN(scope, ":", 3)[:2], ":")
}

func (raceScoper) KeyedRequest(req reflect.Value) any { return req.Interface() }

func (raceScoper) UserContextVariants(_ *Context, userContext string) []string {
	return []string{userContext, raceReader}
}

// missingRedis 读缓存总是没有命中：请求开始的时候，它要的响应还没有存进来。
type missingRedis struct{ RedisClient }

func (missingRedis) GetCtx(context.Context, string) (string, error) { return "", red.Nil }

func newRaceWorld(t *testing.T) *raceWorld {
	t.Helper()
	previous := SetHooks(Hooks{CacheScoper: raceScoper{}})
	t.Cleanup(func() { SetHooks(previous) })
	mr := miniredis.RunT(t)
	client := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &raceWorld{t: t, mr: mr, cache: missingRedis{&sessionRedis{c: client}}, ttl: 300, reader: raceReader}
}

// raceQuery 是读接口的参数，要的响应不同，缓存键就不同。
type raceQuery struct {
	Answer string `json:"answer"`
}

// read 走完一次没有命中缓存的读请求：从真正的处理器进去，到响应写进缓存。
func (w *raceWorld) read(cache RedisClient, answer string) {
	w.t.Helper()
	w.readAPI(cache, "test", answer)
}

func (w *raceWorld) readAPI(cache RedisClient, service, answer string) {
	w.t.Helper()
	w.serve(cache, service, answer, func(*Context) {})
}

// serve 走完一次没有命中缓存的读请求，business 是业务方法里做的事。
func (w *raceWorld) serve(cache RedisClient, service, answer string, business func(*Context)) {
	w.t.Helper()
	d := &ServiceDispatcher{cache: cache}
	var ctx *Context
	ctx = &Context{
		Request: httptest.NewRequest(http.MethodGet, "/?answer="+answer, nil), Response: httptest.NewRecorder(),
		RouteInfo: RouteInfo{Service: service, Method: "Read"}, Ext: w.reader,
		Metadata: &apimeta.MethodMeta{ServiceName: service, MethodName: "Read", OperationType: "read",
			MethodValue: reflect.ValueOf(func(context.Context, *raceQuery) (any, error) {
				business(ctx)
				return map[string]bool{"ok": true}, nil
			}),
			CacheConfig: apimeta.APICacheConfig{TTL: w.ttl}},
	}
	require.NoError(w.t, d.coreHandler(func(ctx *Context) error { return ctx.OkJson() })(ctx))
}

// invalidate 走完一次写操作成功以后的清理，从最外层进去。
func (w *raceWorld) invalidate(cache RedisClient) {
	(&ServiceDispatcher{cache: cache, async: immediateAsync{}}).invalidateUserApiCaches(&Context{
		Request: httptest.NewRequest(http.MethodPost, "/", nil), Session: struct{}{}, Ext: raceWriter,
		Metadata: &apimeta.MethodMeta{OperationType: "write"},
	})
}

// pass 让时间过去 d。
func (w *raceWorld) pass(d time.Duration) {
	w.mr.SetTime(time.Now().Add(d))
	w.mr.FastForward(d)
}

// responses 列出还在缓存里的响应。
func (w *raceWorld) responses() []string {
	var keys []string
	for _, key := range w.mr.Keys() {
		if strings.HasPrefix(key, "http:") {
			keys = append(keys, key)
		}
	}
	return keys
}

func TestNextWriteClearsWhatInterleavedRequestsLeft(t *testing.T) {
	running := map[string]struct {
		run   func(*raceWorld, RedisClient)
		calls int
	}{
		"一次失效正在跑":  {func(w *raceWorld, c RedisClient) { w.invalidate(c) }, 4},
		"一次读请求正在跑": {func(w *raceWorld, c RedisClient) { w.read(c, "same") }, 1},
	}
	others := map[string]func(*raceWorld){
		"同一个响应再读一次": func(w *raceWorld) { w.read(w.cache, "same") },
		"读另一个响应":    func(w *raceWorld) { w.read(w.cache, "another") },
		"读另一个接口":    func(w *raceWorld) { w.readAPI(w.cache, "other", "same") },
		"两个读请求":     func(w *raceWorld) { w.read(w.cache, "same"); w.read(w.cache, "another") },
		"又一次失效":     func(w *raceWorld) { w.invalidate(w.cache) },
		"读完又失效":     func(w *raceWorld) { w.read(w.cache, "another"); w.invalidate(w.cache) },
		"失效完又读":     func(w *raceWorld) { w.invalidate(w.cache); w.read(w.cache, "another") },
	}
	for name, first := range running {
		for other, second := range others {
			t.Run(name+"/"+other, func(t *testing.T) {
				for step := 0; ; step++ {
					w := newRaceWorld(t)
					w.read(w.cache, "same")
					require.Len(t, w.responses(), 1)

					stepped := &steppedRedis{RedisClient: w.cache, step: step, interleave: func() { second(w) }}
					first.run(w, stepped)
					finished := stepped.calls <= step
					if finished {
						second(w)
					}

					w.invalidate(w.cache)
					require.Empty(t, w.responses(), "插在第 %d 次调用之前：留下的响应没有被下一次写操作清掉", step)
					if finished {
						require.Equal(t, first.calls, step, "每两次 Redis 调用之间都要插过一次")
						break
					}
				}
			})
		}
	}
}

// 失效开始时已经存下的响应，这一次就要清掉，不能等下一次写操作：否则它带着旧值一直用到自己过期。
func TestInvalidationClearsEveryStoredResponse(t *testing.T) {
	for step := 0; ; step++ {
		w := newRaceWorld(t)
		w.read(w.cache, "earlier") // 接口名早就登记过，失效会去翻它的索引
		stored := false
		write := func() {
			stored = len(w.responses()) == 2
			w.invalidate(w.cache)
		}
		reading := &steppedRedis{RedisClient: w.cache, step: step, interleave: write}
		w.read(reading, "same")
		finished := reading.calls <= step
		if finished {
			write()
			require.True(t, stored)
		}
		if stored {
			require.Empty(t, w.responses(), "失效插在读请求的第 %d 次调用之前，响应那时已经存下", step)
		}
		if finished {
			break
		}
	}
}

// 名字的登记留一天，每存一条响应都续满：快到期的登记不能比刚存的响应先没，
// 否则写操作找不到这个接口。
func TestStoringResponseRenewsNameRegister(t *testing.T) {
	w := newRaceWorld(t)
	register := readRegisterKey(raceReader)
	w.read(w.cache, "earlier")
	w.mr.SetTTL(register, time.Second)

	w.read(w.cache, "same")
	require.Equal(t, readRegisterTTL*time.Second, w.mr.TTL(register))
	w.mr.FastForward(2 * time.Second)
	w.invalidate(w.cache)
	require.Empty(t, w.responses())
}

// 同一个响应换成更长的有效期再存：它的索引条目要跟着延长，不然索引先到期，写操作就找不到它。
func TestResponseStoredAgainForLongerIsStillCleared(t *testing.T) {
	w := newRaceWorld(t)
	w.ttl = 1
	w.read(w.cache, "same")
	w.ttl = 300
	w.read(w.cache, "same")

	w.pass(2 * time.Second)
	require.Len(t, w.responses(), 1)
	w.invalidate(w.cache)
	require.Empty(t, w.responses())
}

// 存响应时 Redis 回错：可能什么都没做，可能全做完了、只是回包丢了，也可能脚本跑到一半出错。
// 哪一种都不能留下一条写操作清不到的响应。
func TestFailedStoreLeavesNothingUnregistered(t *testing.T) {
	for name, tc := range map[string]struct {
		index   string // 索引键上已经放着的东西
		failing steppedRedis
		stored  int
	}{
		"没执行":      {failing: steppedRedis{failCall: 1}},
		"执行了，回包丢了": {failing: steppedRedis{failCall: 1, replyLost: true}, stored: 1},
		"跑到一半出错":   {index: "不是有序集合，记索引那句会出错"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRaceWorld(t)
			if tc.index != "" {
				require.NoError(t, w.mr.Set(httpKeysIndexName(batchTestTenant, "test.Read"), tc.index))
			}
			tc.failing.RedisClient = w.cache
			w.read(&tc.failing, "same")
			require.Equal(t, 1, tc.failing.calls)
			require.Len(t, w.responses(), tc.stored)

			w.invalidate(w.cache)
			require.Empty(t, w.responses())
		})
	}
}

// 删完一块以后出错：没删到的响应还留着索引和名字，下一次写操作接着清。
func TestFailedInvalidationIsFinishedByTheNextWrite(t *testing.T) {
	w := newRaceWorld(t)
	const left = 3
	for i := range 2*httpKeysIndexDeleteBatch + left {
		w.read(w.cache, fmt.Sprint(i))
	}

	// 前三次调用读两份登记和一份索引，第四次删掉第一块，第五次出错。
	failing := &steppedRedis{RedisClient: w.cache, failCall: 5}
	w.invalidate(failing)
	require.Equal(t, 5, failing.calls)
	require.Len(t, w.responses(), httpKeysIndexDeleteBatch+left)

	w.invalidate(w.cache)
	require.Empty(t, w.mr.Keys())
}

// 脚本中途出错，前面做过的不会撤回。不管错在哪一步，留下来的响应都要清得到。
func TestFailedStepInsideScriptLosesNoResponse(t *testing.T) {
	deny := func(w *raceWorld, denied string) {
		w.mr.Server().SetPreHook(func(c *server.Peer, cmd string, _ ...string) bool {
			if cmd == denied {
				c.WriteError("ERR denied")
			}
			return cmd == denied
		})
	}
	for _, denied := range []string{"DEL", "ZREM", "EXISTS", "SREM"} {
		t.Run("清理/"+denied, func(t *testing.T) {
			w := newRaceWorld(t)
			w.read(w.cache, "same")
			deny(w, denied)
			w.invalidate(w.cache)
			deny(w, "")
			w.invalidate(w.cache)
			require.Empty(t, w.responses())
		})
	}
	// 存响应：这一次之前存过的响应还能用多久，这一次要存多久，接口名登记还剩多久。
	for name, tc := range map[string]struct{ before, ttl, register int }{
		"第一次存":     {ttl: 300},
		"改用更短的有效期": {before: 300, ttl: 1, register: readRegisterTTL},
		"改用更长的有效期": {before: 1, ttl: 300, register: readRegisterTTL},
		"接口名快到期":   {before: 1, ttl: 300, register: 1},
	} {
		for _, denied := range []string{"SADD", "EXPIRE", "ZADD", "ZREMRANGEBYSCORE", "ZREVRANGE", "PEXPIREAT", "SETEX"} {
			t.Run(name+"/"+denied, func(t *testing.T) {
				w := newRaceWorld(t)
				if tc.before > 0 {
					w.ttl = tc.before
					w.read(w.cache, "same")
					w.mr.SetTTL(readRegisterKey(raceReader), time.Duration(tc.register)*time.Second)
				}
				deny(w, denied)
				w.ttl = tc.ttl
				w.read(w.cache, "same")
				deny(w, "")
				w.pass(2 * time.Second)
				w.invalidate(w.cache)
				require.Empty(t, w.responses())
			})
		}
	}
}

// 业务方法可以改写请求里的身份，例如以客户身份查看。登记照调用之前的身份，和缓存键一致，
// 同一个调用方的写操作才清得到。
func TestReadIsRegisteredUnderTheCallerThatAsked(t *testing.T) {
	w := newRaceWorld(t)
	w.serve(w.cache, "test", "same", func(ctx *Context) { ctx.Ext = "tenant:other:user:7" })
	require.Len(t, w.responses(), 1)
	w.invalidate(w.cache)
	require.Empty(t, w.mr.Keys())
}

// 认不出租户的读请求照样进缓存，只是不登记：没有哪次写操作会来清它，等它自己到期。
func TestReadWithoutTenantIsCachedUnregistered(t *testing.T) {
	w := newRaceWorld(t)
	w.reader = "-"
	w.read(w.cache, "same")
	require.Len(t, w.responses(), 1)
	require.Len(t, w.mr.Keys(), 1)
}

// 响应没有进缓存的读请求不登记名字：没有东西要清，写操作不必去翻它的索引。
func TestReadWithoutCachedAnswerIsNotNamed(t *testing.T) {
	w := newRaceWorld(t)
	d := &ServiceDispatcher{cache: w.cache}
	ctx := &Context{
		Request: httptest.NewRequest(http.MethodGet, "/", nil), Response: httptest.NewRecorder(),
		RouteInfo: RouteInfo{Service: "test", Method: "Read"}, Ext: raceReader,
		Metadata: &apimeta.MethodMeta{OperationType: "read", CacheConfig: apimeta.APICacheConfig{Disabled: true},
			MethodValue: reflect.ValueOf(func(context.Context, *raceQuery) (any, error) { return map[string]bool{"ok": true}, nil })},
	}
	require.NoError(t, d.coreHandler(func(ctx *Context) error { return ctx.OkJson() })(ctx))
	require.Empty(t, w.mr.Keys())
}

// scopeOf 是一个认得出租户、或认不出租户的调用方。
type scopeOf struct {
	tenantScoper
	userContext, tenantBase string
}

func (s scopeOf) UserContext(*Context, bool) string { return s.userContext }
func (s scopeOf) TenantBase(string) string          { return s.tenantBase }

// 只登记写操作会来清的响应：读操作，而且认得出租户。
func TestOnlyTenantReadsAreRegistered(t *testing.T) {
	previous := SetHooks(Hooks{})
	t.Cleanup(func() { SetHooks(previous) })
	for name, tc := range map[string]struct {
		operation string
		caller    CacheScoper
		want      string
	}{
		"读":       {"read", scopeOf{userContext: "tenant:1:user:2", tenantBase: "tenant:1"}, "tenant:1:user:2"},
		"写":       {"write", scopeOf{userContext: "tenant:1:user:2", tenantBase: "tenant:1"}, ""},
		"认不出租户":   {"read", scopeOf{userContext: "-"}, ""},
		"没装作用域规则": {"read", nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			SetHooks(Hooks{CacheScoper: tc.caller})
			ctx := &Context{Metadata: &apimeta.MethodMeta{OperationType: tc.operation}}
			require.Equal(t, tc.want, (&ServiceDispatcher{}).readScope(ctx))
		})
	}
}
