# `staging/httpdispatcher` delta

The dispatcher engine: the Go module `github.com/Danceiny/httpdispatcher` and the private
repository `Danceiny/httpdispatcher`, which is its source of truth. `hotel-be` checks it out
as a git submodule at `staging/httpdispatcher` and builds against it through
`replace github.com/Danceiny/httpdispatcher => ./staging/httpdispatcher` in the root
`go.mod`. `common/httpdispatcher` is the hotel facade over it, re-exporting its names from
the generated `engine_aliases.go`. Nothing is published: no tag, no module proxy, no public
repository.

- **A change here is two commits in two repositories.** Commit it in this checkout and push
  it to this repository's `main` first, then bump the gitlink in the `hotel-be` pull request
  that needs it (`git add staging/httpdispatcher`), together with whatever the bump
  regenerates in the facade (`engine_aliases.go`, `engine_bridge_aliases_test.go`,
  `testdata/boundary-bridge.txt`). A pin that is not on `main` here cannot be fetched by
  anyone else. After `git submodule update` this checkout is on a detached HEAD: `git switch
  main` before committing, or the commit is lost on the next update.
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
- **`bridge_*_fortest.go` are generated** by `hdbridge generate`, which lives in `hotel-be`
  and writes them here from the facade's manifest: never edit one by hand. They give the
  facade's tests a way to this package's unexported names. No engine file, test or not, may
  name a `...ForTest` identifier, so that a release of the engine can leave the bridge out
  without touching an engine file.
- **`*_shared_test.go` exist twice**, here and in the facade, byte for byte: change
  both.
- **There is no CI on this repository.** GitHub Actions are not used; the commands below,
  run from a `hotel-be` checkout, are the gate, and `make verify` in `hotel-be` runs them
  again whenever the pin moves.
- **Do not work around a failing standalone build** with `go.work`,
  `GOFLAGS=-mod=mod` or a `require hotel`; the build is telling you a seam is
  missing.

## Proving commands

Run from the `hotel-be` root, with this repository checked out at `staging/httpdispatcher`:

- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./... -count=1`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher vet ./...`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher mod tidy -diff`
- `(cd staging/httpdispatcher && golangci-lint run --timeout=10m)`: golangci-lint v2 with this
  module's `.golangci.yml`.
- `GO_TEST_REQUIRE_GCFLAGS=0 python3 build/scripts/verify/go_slot.py -- go test -count=1 -gcflags="all=-N -l" ./common/httpdispatcher/`:
  the facade's tests (mockey, no `-race`) carry most of the coverage.
- `python3 build/scripts/verify/go_slot.py -- go build ./...` from the repository
  root, to see that every hotel importer still compiles.

## Code Review Rules

- Flag a `hotel/...` import, a `hotel` line in `go.mod`, or a go-zero or mockey
  import in this module.
- Flag a wrapper around a function the host installs (log, metrics, error
  reporting), and a new seam whose default is not the safe answer for a host that
  installs nothing.
- Flag a dependency added to `go.mod` without a reason in the commit.
