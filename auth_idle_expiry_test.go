package httpdispatcher

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// 每个 IP 的访问记录闲置到期就从 Redis 消失，过去「没有记录」一律当第一次来放行，
// 所以票据闲置多久都能接着用，而接口文档写的是闲置超时返回 401（hotel-be#36849）。
func TestIdleAPITicketStopsWorking(t *testing.T) {
	const ip, otherIP, ttl = "10.1.2.3", "10.9.9.9", int64(3600)

	type step func(t *testing.T, mr *miniredis.Miniredis, call func(name, ip string, ttl int64, issued time.Duration) bool)
	pause := func(mr *miniredis.Miniredis, d time.Duration) {
		// miniredis 不看真实时钟：把 TTL 往前拨，并把记下的最近一次调用往回挪同样久。
		mr.FastForward(d)
		for _, key := range mr.Keys() {
			if !strings.HasPrefix(key, accessRecordLastAccessPrefix) {
				continue
			}
			value, err := mr.Get(key)
			require.NoError(t, err)
			seconds, err := strconv.ParseInt(value, 10, 64)
			require.NoError(t, err)
			left := mr.TTL(key)
			require.NoError(t, mr.Set(key, strconv.FormatInt(seconds-int64(d.Seconds()), 10)))
			mr.SetTTL(key, left)
		}
	}

	for name, run := range map[string]step{
		"a ticket nobody used yet works": func(t *testing.T, _ *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("shop", ip, ttl, 48*time.Hour), "there is no sign that it was idle")
		},
		"a ticket in use keeps working from every address": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("shop", ip, ttl, 0))
			pause(mr, 50*time.Minute)
			require.True(t, call("shop", otherIP, ttl, 50*time.Minute))
			pause(mr, 50*time.Minute)
			require.True(t, call("shop", ip, ttl, 100*time.Minute), "used from the other address in between")
		},
		"a ticket left idle is refused, a new one works": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("shop", ip, ttl, 0))
			pause(mr, 2*time.Hour)
			require.False(t, call("shop", ip, ttl, 2*time.Hour))
			require.False(t, call("shop", otherIP, ttl, 2*time.Hour), "a refused call must not count as a use")
			require.True(t, call("shop", ip, ttl, 0))
		},
		"the default limit is a day": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("shop", ip, 0, 0))
			pause(mr, 23*time.Hour)
			require.True(t, call("shop", otherIP, 0, 23*time.Hour))
			pause(mr, 25*time.Hour)
			require.False(t, call("shop", ip, 0, 48*time.Hour))
		},
		"a portal login is not an API ticket": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("clerk", ip, ttl, 0))
			pause(mr, 2*time.Hour)
			require.True(t, call("clerk", ip, ttl, 2*time.Hour))
		},
		"a portal login from a new address is let in, whatever its own limit": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("clerk", ip, 24*3600, 0))
			pause(mr, 2*time.Hour)
			require.True(t, call("clerk", otherIP, ttl, 3*time.Hour))
		},
		"without Redis nobody is refused": func(t *testing.T, mr *miniredis.Miniredis, call func(string, string, int64, time.Duration) bool) {
			require.True(t, call("shop", ip, ttl, 0))
			pause(mr, 2*time.Hour)
			mr.SetError("ERR down")
			require.True(t, call("shop", ip, ttl, 2*time.Hour))
		},
	} {
		t.Run(name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			client := red.NewClient(&red.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			s := (&ServiceDispatcher{}).WithCache(&sessionRedis{c: client})
			a := NewSessionAuthenticator(toyOps)

			run(t, mr, func(user, ip string, ttl int64, issued time.Duration) bool {
				claims := &SessionClaims[toyUser, string]{LoginUser: toyUser{Name: user, Machine: user != "clerk"}, TTL: ttl}
				claims.IssuedAt = jwt.NewNumericDate(time.Now().Add(-issued))
				claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(MaxAPITokenTTL - issued))
				ctx := toyRequest(ip)
				record := a.loadAPIAccessRecord(s, ctx, claims)
				if a.isSlidingExpiredWithAccessRecord(ctx, claims, record) {
					return false
				}
				a.updateAPITokenAccessTimeWithAccessRecord(s, ctx, claims, "ticket", claims.TTL, record, false)
				return true
			})
		})
	}
}
