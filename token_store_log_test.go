package httpdispatcher

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Danceiny/httpdispatcher/tokenstore"
	"github.com/alicebob/miniredis/v2"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// 会话令牌不得落盘（hotel-be#34978）
//
// 短 token 的正文就是 tokenID：客户端手里是 ST:<tokenID>，Redis 里的键是
// auth:token:<tokenID>。日志里只要出现完整的 tokenID，能读日志的人就能直接拼出一个
// 有效会话——它是凭据，不是普通标识符。会话存储曾在四处调试日志和五处失败路径的告警
// 里把它原样写出来，其中三处调试日志还连同用户登录邮箱一起打；内存降级的存储则把
// 完整的键藏在它打出来的错误文本里。
//
// 这几条测试走真实的存储路径（Redis 是 miniredis，Lua 脚本真的在跑；内存降级是真的
// FailoverStore，接线与生产一致），把引擎与 tokenstore 两个日志入口写出的每一行都收
// 下来，断言两件事同时成立：
//   - 完整的 tokenID、ST:<tokenID> 与 auth:token:<完整ID> 都不在日志里，也没有任何一个
//     40 位以上的长串（防止换个路径又打出一个没登记过的令牌）；
//   - 排障要用的东西还在：前 6 位...后 4 位的指纹、用户 ID、TTL。
//
// 调用方（宿主按栈帧取）不在这里断言，这里只守日志实参，不守 lg.* 有没有被包一层。
// 那件事由引擎 AGENTS.md 的 "Install host functions unwrapped" 一条、评审，以及 hotel-be
// 的 TestLoggerKeepsCallerAtTheEngineCallSite（盯 unified_auth.go 与 service_dispatcher.go
// 两个调用点）和 TestTokenStoreLoggerIsInstalledUnwrapped（盯 tokenstore/failover.go）
// 守着；token_store.go 这几处调试日志的调用点目前没有测试钉住。
//
// 用户登录名在生命周期的 INFO/WARN 行里仍然保留（与仓库里其他日志同口径），这里只
// 守每请求都会打的调试行：它们不再带登录名，改带数字用户 ID。

// longTokenRun 是长得像令牌的串：tokenID 是 32 字节随机数的 base64url，43 个字符。
var longTokenRun = regexp.MustCompile(`[A-Za-z0-9_-]{40,}`)

var errRedisDown = errors.New("redis down")

// sessionRedis 是会话存储用到的 RedisClient：go-redis 接在 miniredis 上，登记用户令牌
// 集合的 Lua 脚本是真的在跑。failEval / failSadd / failDel 让测试只让一类调用失败，
// 别的照常——失败路径的日志，正是令牌最容易漏出去的地方。
type sessionRedis struct {
	c        *red.Client
	failEval bool
	failSadd bool
	failDel  bool
}

var _ RedisClient = (*sessionRedis)(nil)

// GetCtx 与 go-zero 一致：键不存在是空串加 nil 错误。
func (r *sessionRedis) GetCtx(ctx context.Context, key string) (string, error) {
	val, err := r.c.Get(ctx, key).Result()
	if errors.Is(err, red.Nil) {
		return "", nil
	}
	return val, err
}

func (r *sessionRedis) SetexCtx(ctx context.Context, key, value string, seconds int) error {
	return r.c.Set(ctx, key, value, time.Duration(seconds)*time.Second).Err()
}

func (r *sessionRedis) DelCtx(ctx context.Context, keys ...string) (int, error) {
	if r.failDel {
		return 0, errRedisDown
	}
	n, err := r.c.Del(ctx, keys...).Result()
	return int(n), err
}

func (r *sessionRedis) ExistsCtx(ctx context.Context, key string) (bool, error) {
	n, err := r.c.Exists(ctx, key).Result()
	return n > 0, err
}

func (r *sessionRedis) ExpireCtx(ctx context.Context, key string, seconds int) error {
	return r.c.Expire(ctx, key, time.Duration(seconds)*time.Second).Err()
}

func (r *sessionRedis) SaddCtx(ctx context.Context, key string, values ...any) (int, error) {
	if r.failSadd {
		return 0, errRedisDown
	}
	n, err := r.c.SAdd(ctx, key, values...).Result()
	return int(n), err
}

func (r *sessionRedis) SmembersCtx(ctx context.Context, key string) ([]string, error) {
	return r.c.SMembers(ctx, key).Result()
}

func (r *sessionRedis) ZrangeCtx(ctx context.Context, key string, start, stop int64) ([]string, error) {
	return r.c.ZRange(ctx, key, start, stop).Result()
}

func (r *sessionRedis) ScanCtx(ctx context.Context, cursor uint64, match string, count int64) ([]string, uint64, error) {
	return r.c.Scan(ctx, cursor, match, count).Result()
}

func (r *sessionRedis) EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error) {
	if r.failEval {
		return nil, errRedisDown
	}
	return r.c.Eval(ctx, script, keys, args...).Result()
}

func (r *sessionRedis) PipelinedCtx(ctx context.Context, fn func(red.Pipeliner) error) error {
	_, err := r.c.Pipelined(ctx, fn)
	return err
}

// sessionProbe 是一个带内存降级的会话存储，并收下引擎与 tokenstore 两个日志入口写出
// 的所有行。ids 是它签发过的 tokenID，断言时逐个去日志里找。
type sessionProbe struct {
	store *RedisSessionStore[toyUser, string]
	cache *sessionRedis
	mr    *miniredis.Miniredis
	logs  *logRecorder
	ids   []string
}

func newSessionProbe(t *testing.T) *sessionProbe {
	t.Helper()
	rec := &logRecorder{}
	rec.install(t)
	// 内存降级的存储把它的提示写进 tokenstore 自己的日志入口，两个入口都要收。
	tokenstore.SetLogger(tokenstore.Logger{
		Infoc: func(_ context.Context, format string, args ...any) { rec.record(format, args...) },
		Warnc: func(_ context.Context, format string, args ...any) { rec.record(format, args...) },
	})
	t.Cleanup(func() { tokenstore.SetLogger(tokenstore.Logger{}) })

	mr := miniredis.RunT(t)
	client := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := &sessionRedis{c: client}

	// 接线与 NewRedisSessionStoreWithMemoryFallback 相同，只是不起启动时的审计协程：
	// 它在后台写日志，会和测试里的失败注入、日志收集抢跑。
	fallback := tokenstore.NewMemoryStore()
	store := &RedisSessionStore[toyUser, string]{
		cache:    cache,
		kv:       tokenstore.NewFailoverStore(tokenstore.NewRedisStore(cache), fallback, ttlFromClaimsJSON[toyUser, string]),
		fallback: fallback,
		ops:      toyOps,
	}
	return &sessionProbe{store: store, cache: cache, mr: mr, logs: rec}
}

// issue 签发一个会话，记下它的 tokenID。
func (p *sessionProbe) issue(t *testing.T, name string) (short, id string) {
	t.Helper()
	short, err := p.store.Store(context.Background(), &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: name}}, time.Hour)
	require.NoError(t, err)
	id = extractTokenID(short)
	p.ids = append(p.ids, id)
	return short, id
}

// track 记下一个不是 issue 签发的 tokenID（例如一个查无此人的令牌）。
func (p *sessionProbe) track(t *testing.T) string {
	t.Helper()
	id, err := generateTokenID()
	require.NoError(t, err)
	p.ids = append(p.ids, id)
	return id
}

// fingerprint 是约定的短指纹：前 6 位...后 4 位。测试自己算，不借被测的 helper——
// 约定变了，测试就该红。
func fingerprint(id string) string { return id[:6] + "..." + id[len(id)-4:] }

// mask 把 tokenID 与任何长串换成占位符：失败信息本身不能再把令牌写进 CI 日志。
func (p *sessionProbe) mask(text string) string {
	for i, id := range p.ids {
		text = strings.ReplaceAll(text, id, fmt.Sprintf("<tokenID#%d>", i))
	}
	return longTokenRun.ReplaceAllString(text, "<40+ chars>")
}

// line 返回以 prefix 开头的那一行日志，必须恰好一条：没走到那个日志点，后面"日志里
// 没有令牌"的断言就是空的。
func (p *sessionProbe) line(t *testing.T, prefix string) string {
	t.Helper()
	var found []string
	for _, l := range p.logs.lines {
		if strings.HasPrefix(l, prefix) {
			found = append(found, l)
		}
	}
	require.Lenf(t, found, 1, "日志里应当恰有一行以 %q 开头，实际 %d 行。收到的日志：\n%s",
		prefix, len(found), p.mask(p.logs.joined()))
	return found[0]
}

// requireLine 断言以 prefix 开头的那一行恰好是 want。
func (p *sessionProbe) requireLine(t *testing.T, prefix, want string) {
	t.Helper()
	got := p.line(t, prefix)
	require.Truef(t, got == want, "日志行不是预期的形态\n预期：%s\n实际：%s", p.mask(want), p.mask(got))
}

// requireHas 断言某一行带着 want（排障要用的东西还在）。
func (p *sessionProbe) requireHas(t *testing.T, line, want string) {
	t.Helper()
	require.Truef(t, strings.Contains(line, want), "这一行里应当有 %q：\n%s", want, p.mask(line))
}

// requireNoSessionMaterial 断言整段日志里没有会话材料。
func (p *sessionProbe) requireNoSessionMaterial(t *testing.T) {
	t.Helper()
	text := p.logs.joined()
	for i, id := range p.ids {
		require.Falsef(t, strings.Contains(text, id), "完整的 tokenID#%d 出现在日志里：\n%s", i, p.mask(text))
		require.Falsef(t, strings.Contains(text, ShortTokenPrefix+id[:6]), "ST:<tokenID#%d> 形态出现在日志里：\n%s", i, p.mask(text))
		require.Falsef(t, strings.Contains(text, TokenIDPrefix+id), "auth:token:<完整ID#%d> 形态的键出现在日志里：\n%s", i, p.mask(text))
	}
	require.Falsef(t, longTokenRun.MatchString(text), "日志里有 40 位以上的长串，长得像一个令牌：\n%s", p.mask(text))
}

func TestSessionStoreLogsNeverCarryTheSessionToken(t *testing.T) {
	ctx := context.Background()
	alice := &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: "alice"}}

	t.Run("store, load, update and delete log a fingerprint and the user id", func(t *testing.T) {
		p := newSessionProbe(t)
		short, id := p.issue(t, "alice")
		fp := fingerprint(id)

		_, err := p.store.Load(ctx, short)
		require.NoError(t, err)
		require.NoError(t, p.store.Update(ctx, short, alice))
		require.NoError(t, p.store.Refresh(ctx, short, 2*time.Hour))
		require.NoError(t, p.store.Delete(ctx, short))

		// 指纹、用户 ID、TTL 都在；用户登录名（toyOps 的 Key 带 @toy）不在这几行里。
		p.requireLine(t, "stored token:", "stored token: id="+fp+", userId=u:alice, ttl=1h0m0s")
		p.requireLine(t, "loaded token:", "loaded token: id="+fp+", userId=u:alice")
		p.requireLine(t, "updated token claims:", "updated token claims: id="+fp+", userId=u:alice")
		p.requireLine(t, "deleted token:", "deleted token: id="+fp)
		p.requireNoSessionMaterial(t)
	})

	t.Run("a short id is already harmless and an absent principal prints a dash", func(t *testing.T) {
		p := newSessionProbe(t)

		// 12 位及以下原样保留（它不可能是签发出去的令牌），13 位起截成指纹。
		require.NoError(t, p.store.Delete(ctx, ShortTokenPrefix+"0123456789ab"))
		p.requireLine(t, "deleted token:", "deleted token: id=0123456789ab")
		p.logs.lines = nil
		require.NoError(t, p.store.Delete(ctx, ShortTokenPrefix+"0123456789abc"))
		p.requireLine(t, "deleted token:", "deleted token: id=012345...9abc")
		p.logs.lines = nil

		// 会话里没有主体时，ID 取不出来，写一个 "-"，而不是让日志参数求值时解引用空指针。
		short, err := p.store.Store(ctx, &SessionClaims[toyUser, string]{}, time.Hour)
		require.NoError(t, err)
		p.ids = append(p.ids, extractTokenID(short))
		_, err = p.store.Load(ctx, short)
		require.NoError(t, err)
		p.requireLine(t, "stored token:", "stored token: id="+fingerprint(p.ids[0])+", userId=-, ttl=1h0m0s")
		p.requireLine(t, "loaded token:", "loaded token: id="+fingerprint(p.ids[0])+", userId=-")
		p.requireNoSessionMaterial(t)
	})

	t.Run("an unknown token is reported by its fingerprint", func(t *testing.T) {
		p := newSessionProbe(t)
		id := p.track(t)

		_, err := p.store.Load(ctx, ShortTokenPrefix+id)
		require.True(t, IsTokenNotFound(err))

		// tokenstore 的"主存储与内存都没有"那一行：键用指纹，错误文本里不再有完整的键。
		line := p.line(t, "token store: no entry in primary or memory")
		p.requireHas(t, line, "key=auth:token:"+fingerprint(id))
		p.requireNoSessionMaterial(t)
	})

	t.Run("a node whose memory lacks the entry warns without the token", func(t *testing.T) {
		p := newSessionProbe(t)
		short, id := p.issue(t, "alice")
		// Redis 里有这个会话，这个节点的内存里没有（别的节点签发的，或内存条目已被清理）。
		require.NoError(t, p.store.fallback.Delete(ctx, TokenIDPrefix+id))

		require.NoError(t, p.store.Update(ctx, short, alice))
		require.NoError(t, p.store.Refresh(ctx, short, 2*time.Hour))

		for _, prefix := range []string{"token store fallback update failed", "token store fallback refresh failed"} {
			p.requireHas(t, p.line(t, prefix), "key=auth:token:"+fingerprint(id))
		}
		p.requireNoSessionMaterial(t)
	})

	t.Run("a failed user token set write names the set and the fingerprint", func(t *testing.T) {
		p := newSessionProbe(t)
		p.cache.failEval = true
		_, id := p.issue(t, "alice")
		p.cache.failEval = false

		line := p.line(t, "remember user token failed")
		p.requireHas(t, line, "setKey=auth:user_tokens:u:alice tokenID="+fingerprint(id)+" ")
		p.requireNoSessionMaterial(t)
	})

	t.Run("a failed rebuild of the user token set names the fingerprint", func(t *testing.T) {
		p := newSessionProbe(t)
		_, idA := p.issue(t, "carol")
		_, idB := p.issue(t, "carol")
		members, err := p.mr.Members(UserTokensPrefix + "u:carol")
		require.NoError(t, err)
		require.Len(t, members, 2, "登记用户令牌集合的 Lua 脚本应当真的跑了")
		// 其中一个会话在 Redis 里过期了：下次标记刷新时集合要重建，重建的写入失败。
		require.True(t, p.mr.Del(TokenIDPrefix+idB))
		p.cache.failSadd = true

		require.NoError(t, p.store.MarkUserTokensNeedRefresh(ctx, "carol"))

		line := p.line(t, "rebuild user token set add failed")
		p.requireHas(t, line, "setKey=auth:user_tokens:u:carol id="+fingerprint(idA)+" ")
		p.requireNoSessionMaterial(t)
	})

	t.Run("a failed in-memory refresh mark names the fingerprint and the user id", func(t *testing.T) {
		p := newSessionProbe(t)
		// 先签发一个，让内存存储刚清扫过（每 5 分钟一次）：下面那个已过期的条目才不会被
		// 清掉，Range 才看得到它，Update 才会报"已过期"。
		p.issue(t, "pat")
		id := p.track(t)
		expired := []byte(jsonString(&SessionClaims[toyUser, string]{LoginUser: toyUser{Name: "dave"}}))
		require.NoError(t, p.store.fallback.SetWithOrigin(ctx, TokenIDPrefix+id, expired, -time.Minute, false))

		require.NoError(t, p.store.MarkUserTokensNeedRefresh(ctx, "dave"))

		// key= 是这一行自己打的键，err= 里还有存储报错时带的键：两处都得是指纹，所以单独钉住 key=。
		line := p.line(t, "mark fallback user token need refresh failed")
		p.requireHas(t, line, ": key=auth:token:"+fingerprint(id)+" user=u:dave ")
		p.requireNoSessionMaterial(t)
	})

	t.Run("a failed bulk delete names the fingerprint", func(t *testing.T) {
		p := newSessionProbe(t)
		_, id := p.issue(t, "erin")
		p.cache.failDel = true

		_, err := p.store.DeleteAllUserTokens(ctx, "erin")
		require.NoError(t, err)

		p.requireHas(t, p.line(t, "failed to delete token"), "failed to delete token "+fingerprint(id)+" during bulk cleanup")
		p.requireNoSessionMaterial(t)
	})
}

// 每请求的访问记录调试行以前打用户的登录名（邮箱），现在打数字用户 ID。
func TestAccessRecordDebugLineNamesTheUserByID(t *testing.T) {
	rec := &logRecorder{}
	rec.install(t)
	mr := miniredis.RunT(t)
	client := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	s := (&ServiceDispatcher{}).WithCache(&sessionRedis{c: client})
	a := NewSessionAuthenticator(toyOps)
	claims := &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: "alice"}}
	loaded := apiAccessRecordLoadResult{
		clientIP: "10.1.2.3",
		cacheKey: accessRecordDetailKey(toyOps.Key(claims.LoginUser), "10.1.2.3"),
	}

	a.updateAPITokenAccessTimeWithAccessRecord(s, toyRequest("10.1.2.3"), claims, "plain-credential", 3600, loaded, false)

	var found []string
	for _, l := range rec.lines {
		if strings.HasPrefix(l, "API token access updated") {
			found = append(found, l)
		}
	}
	require.Equal(t, []string{"API token access updated for userId=u:alice, IP=10.1.2.3, count=1, ttl=3600s"}, found)
}
