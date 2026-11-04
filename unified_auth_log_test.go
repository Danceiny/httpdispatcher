package httpdispatcher

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Danceiny/httpdispatcher/apimeta"
	"github.com/stretchr/testify/require"
)

// 取不出 Bearer 令牌时，请求头不得落盘（hotel-be#34978）
//
// 认证中间件在 Authorization 头取不出 Bearer 令牌时打一行告警，这一行原来把整份请求头
// （silentJSON(ctx.Request.Header)）写进日志。Authorization 的值只要不是严格的
// "Bearer <token>"——没写 scheme 的裸令牌、两个空格、令牌后多一个空格——就会被原样写出，
// 能读日志的人拼得出一个有效会话；同一份请求头里的 Cookie、X-Api-Key 也是凭据。这一行
// 还会被宿主格式化后送进 BI 采集器，不止落在应用日志里。
//
// 这几条测试走真实的认证中间件（jwt 与可选认证两个入口），把告警收下来，断言两件事
// 同时成立：
//   - 令牌、Cookie、X-Api-Key 的值都不在日志里，也没有任何一个 40 位以上的长串；
//   - 排障要用的东西还在：到了哪些头（只有名字）、Authorization 的 scheme 与长度。
//
// 这里只守这一行的内容。它经 Metrics.BusinessErrWarnCount 写出，宿主用一个闭包接它（所以
// 它的调用方是宿主的适配文件而不是 unified_auth.go，是已接受的偏差），调用方不在这里断言。

const (
	canaryCookie = "CANARY-COOKIE-34978"
	canaryAPIKey = "CANARY-APIKEY-34978"
	canaryBasic  = "CANARY-BASIC-34978"
)

// bearerFailure 是一次取 Bearer 失败的结果：中间件对请求做了什么，以及它写出的每一行。
type bearerFailure struct {
	err        error
	nextCalled bool
	logs       *logRecorder
}

// runBearerFailure 让一个不带认证 cookie 的请求走一遍真实的认证中间件。告警是经 Metrics
// 的 BusinessErrWarnCount 写出的（宿主把它格式化后交给日志与 BI 采集器），所以它和 lg
// 的每一行一起收下。
func runBearerFailure(t *testing.T, authMethod, authorization string) bearerFailure {
	t.Helper()
	rec := &logRecorder{}
	rec.install(t)
	previous := mt
	t.Cleanup(func() { mt = previous })
	SetMetrics(Metrics{
		BusinessErrWarnCount: func(_ context.Context, _ error, _, format string, args ...any) {
			rec.record(format, args...)
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	// 这个 cookie 不是认证 cookie，所以中间件还是会走到取 Bearer 那一步。
	req.Header.Set("Cookie", "tracking="+canaryCookie)
	req.Header.Set("X-Api-Key", canaryAPIKey)
	ctx := &Context{Request: req, Response: httptest.NewRecorder(), Metadata: &apimeta.MethodMeta{AuthMethod: authMethod}}

	out := bearerFailure{logs: rec}
	out.err = (&ServiceDispatcher{}).authenticateMiddleware(func(*Context) error {
		out.nextCalled = true
		return nil
	})(ctx)
	return out
}

// authSchemeForLog 只在第一段是引擎认识的 scheme 时才把它说出来，打出来的是登记表里的
// 写法，不是调用方的写法；没有空格的值没有 scheme，其余一律 other——空格前面那一段可能
// 就是令牌本身。
func TestAuthSchemeForLogNamesOnlyKnownSchemes(t *testing.T) {
	cases := []struct{ value, want string }{
		{"", "none"},
		{"Bearer", "Bearer"},
		{"Bearer abc", "Bearer"},
		{"BEARER abc def", "Bearer"},
		{"bearer  abc", "Bearer"},
		{"Basic abc", "Basic"},
		{"Digest abc", "Digest"},
		{"Token abc", "Token"},
		{"jwt abc", "JWT"},
		{"ST:0123456789abcdef", "none"},
		{"ST:0123456789abcdef ", "other"},
		{"ST:0123456789abcdef abc", "other"},
		{"Negotiate abc", "other"},
		{" Bearer abc", "other"},
	}
	for _, c := range cases {
		require.Equalf(t, c.want, authSchemeForLog(c.value), "value %q", c.value)
	}
}

func TestBearerExtractionFailureLogsNoHeaderValue(t *testing.T) {
	id, err := generateTokenID()
	require.NoError(t, err)
	token := ShortTokenPrefix + id
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:"+canaryBasic))
	secrets := []string{token, id, canaryCookie, canaryAPIKey, canaryBasic, strings.TrimPrefix(basic, "Basic ")}

	// mask 把已知的秘密与任何长串换成占位符：失败信息本身不能再把它们写进测试日志。
	mask := func(text string) string {
		for i, s := range secrets {
			text = strings.ReplaceAll(text, s, fmt.Sprintf("<secret#%d>", i))
		}
		return longTokenRun.ReplaceAllString(text, "<40+ chars>")
	}

	const (
		missing = "authorization header missing"
		invalid = "invalid authorization format"
	)
	cases := []struct {
		name          string
		authorization string
		wantReason    string
		wantScheme    string
	}{
		// 没写 scheme 的裸令牌：没有空格，所以没有 scheme，更不能把"空格前面那一段"当 scheme 打出来。
		{"a raw token with no scheme", token, invalid, "none"},
		{"two spaces after the scheme", "Bearer  " + token, invalid, "Bearer"},
		{"a space after the token", "Bearer " + token + " ", invalid, "Bearer"},
		{"a scheme in lower case is named as the scheme", "bearer " + token + " extra", invalid, "Bearer"},
		// 裸令牌后面多一个空格：空格前面那一段就是令牌本身，不能当 scheme 打出来。
		{"a raw token followed by a space", token + " ", invalid, "other"},
		{"another scheme", basic, invalid, "Basic"},
		{"no Authorization header at all", "", missing, "none"},
	}
	endpoints := []struct {
		name       string
		authMethod string
	}{
		{"a jwt endpoint", "jwt"},
		{"an optional-auth endpoint", ""},
	}
	for _, ep := range endpoints {
		for _, c := range cases {
			if ep.authMethod == "" && c.authorization == "" {
				continue // 可选认证只在带了 Authorization 时才去取 Bearer，没带就不会走到这一行
			}
			t.Run(ep.name+"/"+c.name, func(t *testing.T) {
				got := runBearerFailure(t, ep.authMethod, c.authorization)

				// 行为不变：jwt 入口拒绝请求，可选入口放行；这次改动只动日志。
				if ep.authMethod == "jwt" {
					require.Error(t, got.err)
					require.False(t, got.nextCalled)
				} else {
					require.NoError(t, got.err)
					require.True(t, got.nextCalled)
				}

				var warnings []string
				for _, l := range got.logs.lines {
					if strings.HasPrefix(l, "extractBearerToken failed") {
						warnings = append(warnings, l)
					}
				}
				all := got.logs.joined()
				require.Lenf(t, warnings, 1, "应当恰有一行取 Bearer 失败的告警，实际 %d 行。收到的日志：\n%s", len(warnings), mask(all))

				for i, s := range secrets {
					require.Falsef(t, strings.Contains(all, s), "请求头里的秘密#%d 出现在日志里：\n%s", i, mask(all))
				}
				require.Falsef(t, longTokenRun.MatchString(all), "日志里有 40 位以上的长串，长得像一个令牌：\n%s", mask(all))

				// 排障抓手：头名（排序）、Authorization 的 scheme 与长度。
				wantKeys := "Authorization,Cookie,X-Api-Key"
				if c.authorization == "" {
					wantKeys = "Cookie,X-Api-Key"
				}
				want := fmt.Sprintf("extractBearerToken failed: %s, headerKeys:%s, authScheme:%s, authLen:%d",
					c.wantReason, wantKeys, c.wantScheme, len(c.authorization))
				require.Truef(t, warnings[0] == want, "告警不是预期的形态\n预期：%s\n实际：%s", mask(want), mask(warnings[0]))
			})
		}
	}
}
