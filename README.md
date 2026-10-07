# httpdispatcher

`github.com/Danceiny/httpdispatcher` is the module the HotelByte HTTP dispatcher
engine is being moved into. It lives in the `hotel-be` monorepo under
`staging/httpdispatcher/` and is consumed there through a `replace` directive;
nothing is published from it.

## What is here

| Package | Role |
|---|---|
| `apimeta` | What a service method's comment says about its route: `MethodMeta`, the `@auth` / `@permission` / `@cache` / `@apidoc` parser, cache and operation helpers, and the reader of method comments from source. Imports nothing but the standard library and `spf13/cast`; the host installs its warning hook. |
| `tokenstore` | Key/value stores for session tokens: memory, Redis, and a failover store that serves from memory while Redis is down. Takes a four-method `Client` and logs through an installed `Logger`. |

The rest of the dispatcher (routing, authentication, response cache, field
filtering) is still in `hotel/common/httpdispatcher` and moves here in later
steps. `hotel/common/httpdispatcher` keeps its import path; the code that moves is
re-exported from there, so the packages that import it do not change.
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
```

See `AGENTS.md` for the review rules.
