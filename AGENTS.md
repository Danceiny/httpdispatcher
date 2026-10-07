# `staging/httpdispatcher` delta

A Go module of its own (`github.com/Danceiny/httpdispatcher`) that lives in the
monorepo. The monorepo is its source of truth: the root `go.mod` requires it
through `replace github.com/Danceiny/httpdispatcher => ./staging/httpdispatcher`.
The one thing that leaves is the history of this directory, exported one way to a
private mirror (`build/tools/hdmirror`; runbook
`docs/sre/operations/httpdispatcher-mirror-runbook.md`). It is the dispatcher engine
itself; `common/httpdispatcher` is the hotel facade over it, re-exporting its names
from the generated `engine_aliases.go`.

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
- **Dependencies stay small.** Production code uses the standard library plus
  go-redis, sonic, golang-jwt, klauspost/compress, sentinel-golang, x/sync and
  spf13/cast; tests add testify and miniredis. go-zero and mockey are not
  dependencies; a test that has to patch a function belongs in the facade.
- **`bridge_*_fortest.go` are generated** (`hdbridge generate`) for the facade's
  tests and left out of the mirror, so no engine file, test or not, may name a
  `...ForTest` identifier.
- **`*_shared_test.go` exist twice**, here and in the facade, byte for byte: change
  both.
- **The mirror is only added to.** Nobody edits it, so every change, `.github/workflows/ci.yml`
  here (the mirror's CI, which runs nowhere in the monorepo) included, is made in this
  directory and exported. A mirror problem is fixed here and exported again.
- **Do not work around a failing standalone build** with `go.work`,
  `GOFLAGS=-mod=mod` or a `require hotel`; the build is telling you a seam is
  missing.

## Proving commands

- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./... -count=1`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher vet ./...`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher mod tidy -diff`
- `GO_TEST_REQUIRE_GCFLAGS=0 python3 build/scripts/verify/go_slot.py -- go test -count=1 -gcflags="all=-N -l" ./common/httpdispatcher/`:
  the facade's tests (mockey, no `-race`) carry most of the coverage.
- `python3 build/scripts/verify/go_slot.py -- go build ./...` from the repository
  root, to see that every hotel importer still compiles.
- `make httpdispatcher-mirror-check` (`REF=<commit>`, default `origin/master`): the export of
  that history builds, vets and tests on its own in a clean checkout; about 45 s, read-only.

## Code Review Rules

- Flag a `hotel/...` import, a `hotel` line in `go.mod`, or a go-zero or mockey
  import in this module.
- Flag a wrapper around a function the host installs (log, metrics, error
  reporting), and a new seam whose default is not the safe answer for a host that
  installs nothing.
- Flag a dependency added to `go.mod` without a reason in the commit.
