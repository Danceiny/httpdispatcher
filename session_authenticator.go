package httpdispatcher

import (
	"context"
	"errors"

	"golang.org/x/sync/singleflight"
)

// ErrNoSessionPlugin is what an operation that needs the token plugin answers when none
// was installed.
var ErrNoSessionPlugin = errors.New("jwt parser not configured")

// Authenticator establishes who a request is from, out of the credential it carries.
// Authenticate binds the session the credential proves to c (Context.Session and
// Context.AuthenticatedToken) and returns nil, or returns the failure and leaves no
// session on c. A dispatcher that was given no Authenticator lets every request through
// as anonymous.
//
// What a session holds is the Authenticator's own: the dispatcher only asks whether
// there is one (Context.Session is not nil) and leaves everything else to the hooks the
// host installed (Hooks.Principal, Hooks.SessionEstablished, Hooks.SessionGuard).
type Authenticator interface {
	Authenticate(s *ServiceDispatcher, c *Context, token string) error
}

// WithAuthenticator installs the dispatcher's Authenticator, replacing the one it had.
func (s *ServiceDispatcher) WithAuthenticator(a Authenticator) *ServiceDispatcher {
	s.authn = a
	return s
}

// InstalledAuthenticator is the dispatcher's Authenticator, nil when it has none. A
// host whose builder options configure the Authenticator it installed reads it back
// here.
func (s *ServiceDispatcher) InstalledAuthenticator() Authenticator {
	return s.authn
}

// authenticatorInstalled and sessionCookies are what the dispatcher asks of an
// Authenticator that offers them, so that an Authenticator of another kind needs to
// implement neither.
type (
	// authenticatorInstalled says what the Authenticator was given: the token plugin
	// and the loader of users. SecurityInstallReceipt reports it.
	authenticatorInstalled interface {
		HasPlugin() bool
		HasUserLoader() bool
	}
	// sessionCookies gives the attributes of the cookies the Authenticator's sessions
	// travel in, for the one the dispatcher has to clear when it turns a stale one down.
	sessionCookies interface {
		CookieSettings() (domain string, secure bool, ok bool)
	}
)

// SessionAuthenticator is the Authenticator for the token sessions of this package. It
// parses the credential with a SessionPlugin, follows an impersonation to the user it
// stands for, keeps the principal fresh against the host's store of users, applies the
// sliding idle window and keeps the access record. P is the host's principal and ID what
// identifies one (hotel: *domain.User and types.ID, see session_hotel.go); ops is how
// the layer reads them.
//
// Without a plugin it authenticates nobody and accepts everything, which is what a test
// dispatcher wants; a production wiring installs one.
type SessionAuthenticator[P any, ID comparable] struct {
	ops           SessionOps[P, ID]
	plugin        *SessionPlugin[P, ID]
	loadUser      func(ctx context.Context, id ID) (P, error)
	loadUserByKey func(ctx context.Context, key string) (P, error)
	// refreshLoader, when set, serves refreshUserIfNeeded alone. Consuming the
	// NeedRefresh flag writes the loaded principal back into the session, so a
	// snapshot a still-in-flight cross-node invalidation has not reached yet
	// would survive in the token past the invalidation itself (hotel-be#35282);
	// the host wires a read that bypasses its local caches here.
	refreshLoader func(ctx context.Context, id ID) (P, error)
	// sf makes concurrent requests of one user share one refresh of that user.
	sf singleflight.Group
}

// NewSessionAuthenticator builds an Authenticator over ops, which must be complete (see
// SessionOps). Give it the plugin that issues the tokens it parses with WithPlugin.
func NewSessionAuthenticator[P any, ID comparable](ops SessionOps[P, ID]) *SessionAuthenticator[P, ID] {
	ops.mustValidate()
	return &SessionAuthenticator[P, ID]{ops: ops}
}

// WithPlugin sets the plugin that parses the credentials.
func (a *SessionAuthenticator[P, ID]) WithPlugin(p *SessionPlugin[P, ID]) *SessionAuthenticator[P, ID] {
	a.plugin = p
	return a
}

// WithUserLoader sets how a principal is loaded by its identity: to follow an
// impersonation, and to refresh a session's principal.
func (a *SessionAuthenticator[P, ID]) WithUserLoader(load func(ctx context.Context, id ID) (P, error)) *SessionAuthenticator[P, ID] {
	a.loadUser = load
	return a
}

// WithUserByKeyLoader sets how a principal is loaded by its login name, for the
// development mode in which the login name is the credential. It is never read outside
// that mode (Host.DevMode).
func (a *SessionAuthenticator[P, ID]) WithUserByKeyLoader(load func(ctx context.Context, key string) (P, error)) *SessionAuthenticator[P, ID] {
	a.loadUserByKey = load
	return a
}

// WithUserRefreshLoader sets how refreshUserIfNeeded loads the principal it writes
// back into the session. When unset it falls back to the user loader. The refresh
// path consumes the NeedRefresh flag, so it must read the principal's current state
// and not a local snapshot a pending cross-node invalidation has not reached yet.
func (a *SessionAuthenticator[P, ID]) WithUserRefreshLoader(load func(ctx context.Context, id ID) (P, error)) *SessionAuthenticator[P, ID] {
	a.refreshLoader = load
	return a
}

// Plugin is the plugin the authenticator parses with, or nil.
func (a *SessionAuthenticator[P, ID]) Plugin() *SessionPlugin[P, ID] { return a.plugin }

// UserLoader is the loader of principals by identity, or nil.
func (a *SessionAuthenticator[P, ID]) UserLoader() func(ctx context.Context, id ID) (P, error) {
	return a.loadUser
}

// HasPlugin and HasUserLoader report what the authenticator was given.
func (a *SessionAuthenticator[P, ID]) HasPlugin() bool     { return a.plugin != nil }
func (a *SessionAuthenticator[P, ID]) HasUserLoader() bool { return a.loadUser != nil }

// CookieSettings are the domain and the Secure attribute of the session cookies, from
// the plugin's configuration; ok is false without a plugin.
func (a *SessionAuthenticator[P, ID]) CookieSettings() (domain string, secure bool, ok bool) {
	if a.plugin == nil {
		return "", false, false
	}
	cfg := a.plugin.GetConfig()
	return cfg.CookieDomain, cfg.CookieSecure, true
}

// MarkUserTokensNeedRefresh marks every session of the principal so that the next
// request reloads it. Without a plugin there is nothing to mark, and that is an error.
func (a *SessionAuthenticator[P, ID]) MarkUserTokensNeedRefresh(ctx context.Context, id ID) error {
	if a.plugin == nil {
		return ErrNoSessionPlugin
	}
	return a.plugin.MarkUserTokensNeedRefresh(ctx, id)
}
