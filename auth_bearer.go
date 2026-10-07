package httpdispatcher

import (
	"net/http"
)

// AuthenticateBearer authenticates an out-of-band Bearer request that does not
// ride the /api dispatch chain (first consumer: the /mcp AI gateway mounted in
// api/mcp_gateway.go), through the exact dispatcher authentication path:
// JWT/short-token parse, sliding expiry, entity IP allowlist, API access-time
// recording, and request-context binding (trace id, normalized headers, HBLog,
// ctx user).
//
// The returned Context's Request carries the bound context — pass dctx.Request
// onwards (e.g. next.ServeHTTP(w, dctx.Request)); tool handlers downstream of
// that request see CtxGetUser/CtxGetHeader exactly like a dispatched /api
// call. The caller owns the HTTP response; nothing here writes to it.
func (s *ServiceDispatcher) AuthenticateBearer(r *http.Request) (*Context, error) {
	tokenStr, err := extractBearerToken(r)
	if err != nil {
		return nil, raise(KindAuthentication, CodeAuthFailed)
	}
	dctx := &Context{Request: r}
	if err := s.authenticateUser(dctx, tokenStr); err != nil {
		return nil, err
	}
	// authenticateUser 已绑定 header/user；这里补齐审计记录，对齐 parseArgs 的
	// ensureRequestContextAndRecorder 语义，使 /mcp 调用进入与 /api 相同的 BI
	// 日志/指标面（APIIn.Path 为 /mcp）。
	dctx.ensureRequestContextAndRecorder()
	return dctx, nil
}
