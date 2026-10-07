# `staging/httpdispatcher` delta

A Go module of its own (`github.com/Danceiny/httpdispatcher`) that lives in the
monorepo. The monorepo is its source of truth: the root `go.mod` requires it
through `replace github.com/Danceiny/httpdispatcher => ./staging/httpdispatcher`,
and nothing is published from here. Today it holds the token stores
(`tokenstore/`) and the route metadata (`apimeta/`); the rest of the
dispatcher engine moves in package by package.

- **No hotel imports, ever.** No file here may import `hotel/...` and `go.mod`
  may not require, replace or exclude `hotel`. What the module needs from its host
  (logging, a Redis client) it gets through plain function values and small
  interfaces the host installs at start-up (`tokenstore.SetLogger`,
  `tokenstore.Client`); hotel installs them from `common/httpdispatcher/hotel_infra.go`.
  `module_test.go` pins this. The root build does not: from the repository root a
  nested package that imports hotel still compiles, so only the module's own
  build (`go -C staging/httpdispatcher ...`) and that test catch it.
- **Install host functions unwrapped.** `hotel/common/log` names a line's caller
  by walking a fixed number of stack frames and alert rules key on the result, so
  a wrapper around an installed log or metric function moves every line to the
  wrapper's file.
- **Dependencies stay small.** Production code may use the standard library,
  go-redis and spf13/cast. Tests may use testify and miniredis. go-zero and mockey are not
  dependencies of this module; a test that has to patch a method belongs in the
  hotel package that owns the type.
- **Do not work around a failing standalone build** with `go.work`,
  `GOFLAGS=-mod=mod` or a `require hotel`; the build is telling you a seam is
  missing.

## Proving commands

- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./... -count=1`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher vet ./...`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher mod tidy -diff`
- `python3 build/scripts/verify/go_slot.py -- go build ./...` from the repository
  root, to see that every hotel importer still compiles.

## Code Review Rules

- Flag a `hotel/...` import, a `hotel` line in `go.mod`, or a go-zero or mockey
  import in this module.
- Flag a wrapper around a function the host installs (log, metrics, error
  reporting), and a new seam whose default is not the safe answer for a host that
  installs nothing.
- Flag a dependency added to `go.mod` without a reason in the commit.
