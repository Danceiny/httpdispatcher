# httpdispatcher

`github.com/Danceiny/httpdispatcher` is the HotelByte HTTP dispatcher engine. It
lives in the `hotel-be` monorepo under `staging/httpdispatcher/` and is consumed
there through a `replace` directive. The monorepo is its source of truth; the only
thing that leaves it is the history of this directory, exported one way to a private
mirror (see `docs/sre/operations/httpdispatcher-mirror-runbook.md`). Nothing is
published: no tag, no module proxy, no public repository.

## What is here

| Package | Role |
|---|---|
| `httpdispatcher` (the root) | The engine. A reflection router over service values and its builder (`ServiceDispatcher`), the request `Context` and pipeline, authentication (the `Authenticator` boundary, and `SessionAuthenticator` with its JWT and short-token plugins), the permission check, parameter decoding, the response envelope, the response cache and its invalidation, field filtering, IP and Sentinel rate limits, `/internal` dispatch and recovery. Every decision that depends on the host's own tenant, customer or permission model is asked of the host through `Hooks`. |
| `apimeta` | What a service method's comment says about its route: `MethodMeta`, the `@auth` / `@permission` / `@cache` / `@apidoc` parser, cache and operation helpers, and the reader of method comments from source. Imports nothing but the standard library and `spf13/cast`; the host installs its warning hook. |
| `tokenstore` | Key/value stores for session tokens: memory, Redis, and a failover store that serves from memory while Redis is down. Takes a four-method `Client` and logs through an installed `Logger`. |

`hotel/common/httpdispatcher` is the hotel facade over the engine. It keeps its
import path, so the packages that import it do not change: the engine's names are
re-exported from there by a generated `engine_aliases.go`, and what is hotel's own
(RBAC, domain resolution, field visibility, the cache scoper, the audit recorder,
the error kit, the session payload) is written there against the engine's hooks.
`apimeta` is the exception: the packages that need it import it from here.

## The rule

The module does not import hotel. What it needs from its host is passed in as
plain function values and small interfaces, installed once at start-up, for
example:

```go
tokenstore.SetLogger(tokenstore.Logger{Infoc: log.Infoc, Warnc: log.Warnc})
store := tokenstore.NewRedisStore(redisClient) // anything with GetCtx, SetexCtx, DelCtx, EvalCtx
```

`module_test.go` checks that no file imports hotel and that `go.mod` does not
mention it. Building the module on its own is the stronger check, because from
the monorepo root a nested package that imports hotel still compiles.

## Working on it

```bash
python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./... -count=1
python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher vet ./...
make httpdispatcher-mirror-check   # the exported history builds, vets and tests on its own
```

Most of the dispatcher's tests live in the facade, where the hotel types are, so a
change here is also run there (the command is in `AGENTS.md`).

See `AGENTS.md` for the review rules, and
`docs/engineering/designs/httpdispatcher-module-split.md` for how the module came to
be and what its seams are.
