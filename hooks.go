package httpdispatcher

import (
	"context"
	"reflect"

	"github.com/Danceiny/httpdispatcher/apimeta"
)

// Hooks are the places a host plugs its own policy into the dispatcher: what
// the engine cannot decide because the answer depends on the host's own model of
// tenants, customers and permissions. As with Host, they are set once at start-up
// (SetHooks) and every later access only reads them. The zero Hooks is the safe
// answer for a host that installs nothing: no response is cached, no private
// response field is visible to any caller, and no extra check runs. hotel installs its own from hotel_infra.go.
type Hooks struct {
	// CacheScoper isolates cached responses between callers. Without one the
	// dispatcher caches nothing, because without it two callers could share an
	// entry.
	CacheScoper CacheScoper
	// FieldPolicy decides which private response fields a caller may see. Without
	// one no private field is visible to any caller.
	FieldPolicy FieldPolicy
	// Principal is how the dispatcher's core learns about the caller (see
	// PrincipalOps). Without one every caller is anonymous.
	Principal PrincipalOps
	// SensitiveField says that a field of that name (lower-cased, without '_' and
	// '-') must be kept out of the dispatcher's request and response logs, on top of
	// the credential-shaped names the dispatcher always redacts (hotel: its own
	// list of product-sensitive names, and the shared credential authority).
	SensitiveField func(name string) bool
	// ResponseBody rewrites a JSON response body after it is marshaled and before
	// it is recorded, written and cached, and a cached body before it is replayed
	// (hotel: shows its write-only secrets as a mask). It works on bytes, so
	// the response values themselves, which may be shared with caches, are never
	// touched. It must not modify body, and returns body itself when it changes
	// nothing. Without it the body is sent as marshaled.
	ResponseBody func(body []byte) []byte
	// Metadata finds the annotations of a service method (see MetadataProvider).
	// Without one the dispatcher reads them from the Go source (SourceMetadata) and
	// does not register a method whose source it cannot read.
	Metadata MetadataProvider
	// Header is the struct a request's headers are read into (see HeaderSpec).
	// Without one the dispatcher uses StandardHeader.
	Header HeaderSpec
	// NewRecorder makes the audit record of a request (see Recorder). Without it
	// nothing is recorded.
	NewRecorder func(ctx context.Context) Recorder
	// Errors is how the dispatcher raises and reads failures (see ErrorKit): the
	// host's codes, messages and languages. Without it the dispatcher uses its own
	// small model, in which a failure's business code is its HTTP status.
	Errors ErrorKit
	// PostAuthenticate runs once a request has been authenticated and its session
	// is known to be live, before the session's access record is updated. An
	// error rejects the request. The step order around it is pinned by
	// auth_step_order_contract_test.go.
	PostAuthenticate func(s *ServiceDispatcher, c *Context) error
	// SessionEstablished runs when authentication has bound a session to the request,
	// after the access record is updated and before the request's context and audit
	// record are built, so what it notes is what they read (hotel: the tenant group,
	// brand and customer the login user belongs to). It cannot reject the request.
	SessionEstablished func(c *Context)
	// SessionGuard runs, for a request that carries a session, after authentication
	// and before authorization. An error rejects the request (hotel: refuses what an
	// impersonating session may not do, see mock_guard.go).
	SessionGuard func(s *ServiceDispatcher, c *Context) error
	// PreAuthorize runs for an authenticated caller on an endpoint that requires
	// authentication or permissions, before the permission check. An error
	// rejects the request.
	PreAuthorize func(s *ServiceDispatcher, c *Context, meta *apimeta.MethodMeta) error
}

// hk is the installed Hooks.
var hk Hooks

// SetHooks installs h, replacing whatever was installed before, and returns what
// was installed before; SetHooks(Hooks{}) restores the defaults. Call it once
// during process start-up, before the first request. The return value is for a
// caller that changes the hooks for a while and puts them back.
func SetHooks(h Hooks) (previous Hooks) {
	previous, hk = hk, h
	return previous
}

// CacheScoper decides what makes one cached response different from another's:
// who the caller is, and which of the request's own values count. The first three
// methods share one grammar for the scope string, which is why they are one
// interface: a scope the first builds is parsed by the second and widened by the
// third, and the invalidation index is keyed by what the second returns. The
// bytes of every fragment are part of the cache keys that old and new pods share
// while a deploy rolls.
type CacheScoper interface {
	// UserContext is the part of a response cache key that separates one caller's
	// entries from another's, or "-" for a caller without an identity.
	// userLevel says the endpoint caches per user rather than per tenant.
	UserContext(c *Context, userLevel bool) string
	// TenantBase extracts, from a user context or a whole cache key, the coarse
	// scope that a write by any caller of the same tenant invalidates. It returns
	// "" when there is none, which skips registration and invalidation.
	TenantBase(scope string) string
	// UserContextVariants lists every user context under which the same caller's
	// reads may have been recorded, userContext first. A write computes only one
	// of them and must clear all.
	UserContextVariants(c *Context, userContext string) []string
	// HeaderContext is the part of a cache key that separates requests by their
	// own headers (hotel: language, currency, test flags and session).
	HeaderContext(h Header) string
	// KeyedRequest is the request's typed parameters (a pointer to the struct the
	// handler takes) as the cache key hashes them. A host takes out what changes
	// on every call (trace ids, client timestamps), so that it does not defeat the
	// cache.
	KeyedRequest(req reflect.Value) any
	// SkipRead says a request must not be answered from the cache, SkipWrite that
	// its response must not be stored (hotel: the Test header's httpCache=disabled
	// and writeCache=false).
	SkipRead(h Header) bool
	SkipWrite(h Header) bool
}

// FieldPolicy decides which private response fields a caller may see. A field
// is private when its struct tag marks it so; the policy names the scopes that
// exist and, per request, which of them this caller is allowed.
type FieldPolicy interface {
	// Scopes lists the private field scopes that exist. A field tagged with any
	// other scope is internal: no restricted caller sees it.
	Scopes() []string
	// Restricted says whether this caller's view of the private fields is limited
	// at all (hotel: every caller but platform and tenant staff, a request with
	// nobody logged in included). A caller that is not restricted sees every
	// field, internal ones included; one that is sees only the scopes Resolve
	// allows it. It is asked on /internal/* calls too (Context.Internal), where
	// Resolve does not run. Without a FieldPolicy every caller is restricted.
	Restricted(c *Context) bool
	// Resolve fills c.RequestedPrivateFieldScopes and c.AllowedPrivateFieldScopes
	// for this request, or rejects it. It runs after authentication and parameter
	// parsing, before the handler.
	Resolve(c *Context) error
}

// StagePoint is a position in the request pipeline where a host can add a step.
type StagePoint int

const (
	// StageBeforeRouting runs after IP rate limiting and before the sentinel
	// gateway and routing, so before the endpoint is known.
	StageBeforeRouting StagePoint = iota + 1
)

// Stage is a step a host adds to one dispatcher's request pipeline. State is the
// host's own configuration of the stage, which the engine never reads; a host
// that configures a stage through several builder calls keeps it there.
type Stage struct {
	Name  string
	Point StagePoint
	Run   Middleware
	State any
}

// AddStage adds st to the dispatcher. Stages at the same point run in the order
// they were added.
func (s *ServiceDispatcher) AddStage(st *Stage) *ServiceDispatcher {
	s.stages = append(s.stages, st)
	return s
}

// StageNamed returns the stage added under name, or nil.
func (s *ServiceDispatcher) StageNamed(name string) *Stage {
	for _, st := range s.stages {
		if st.Name == name {
			return st
		}
	}
	return nil
}

// stageMiddlewares returns the timed middlewares of the stages at point.
func (s *ServiceDispatcher) stageMiddlewares(point StagePoint) []Middleware {
	var out []Middleware
	for _, st := range s.stages {
		if st.Point == point {
			out = append(out, s.timingMiddleware(st.Name, st.Run))
		}
	}
	return out
}
