package httpdispatcher

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func toyRequest(ip string) *Context {
	req := httptest.NewRequest(http.MethodGet, "/api/toy", nil)
	req.RemoteAddr = ip + ":4000"
	req.Header.Set("User-Agent", "toy-agent")
	return &Context{Request: req, Response: httptest.NewRecorder()}
}

func toyClaims(c *Context) *SessionClaims[toyUser, string] {
	claims, _ := c.Session.(*SessionClaims[toyUser, string])
	return claims
}

// toyEvents records what the host's hooks were asked, in order.
type toyEvents struct {
	mu  sync.Mutex
	log []string
}

func (e *toyEvents) add(s string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.log = append(e.log, s)
}

func (e *toyEvents) list() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.log...)
}

func toyName(c *Context) string {
	if claims := toyClaims(c); claims != nil {
		return claims.LoginUser.Name
	}
	return "<none>"
}

// spyOnSessions replaces the two hooks that run inside the authenticator with ones that
// only record the call, and returns the record. vet is the verdict of PostAuthenticate.
func spyOnSessions(t *testing.T, vet error) *toyEvents {
	t.Helper()
	ev := &toyEvents{}
	withHook(t, func(h *Hooks) {
		h.SessionEstablished = func(c *Context) { ev.add("established:" + toyName(c)) }
		h.PostAuthenticate = func(_ *ServiceDispatcher, c *Context) error {
			ev.add("post-authenticate:" + toyName(c))
			return vet
		}
	})
	return ev
}

// ---- the dispatcher's seam -------------------------------------------------

// fakeAuthenticator is an Authenticator of no kind of this package: what the dispatcher
// does with it shows what the engine knows of authentication.
type fakeAuthenticator struct {
	s       *ServiceDispatcher
	c       *Context
	token   string
	err     error
	session any
}

func (f *fakeAuthenticator) Authenticate(s *ServiceDispatcher, c *Context, token string) error {
	f.s, f.c, f.token = s, c, token
	if f.err != nil {
		return f.err
	}
	c.Session = f.session
	c.AuthenticatedToken = token
	return nil
}
