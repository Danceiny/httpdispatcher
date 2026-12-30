# httpdispatcher

This public module is developed here. Work from the module root. Follow
[CONTRIBUTING.md](CONTRIBUTING.md) for checks and release boundaries.
A downstream dependency update is a separate change in the consuming repository.

- **No hotel imports, ever.** No file here may import `hotel/...` and `go.mod`
  may not require, replace or exclude `hotel`. What the module needs from its host
  (logging, a Redis client) it gets through plain function values and small
  interfaces the host installs at start-up (`tokenstore.SetLogger`,
  `tokenstore.Client`); hotel installs them from `common/httpdispatcher/hotel_infra.go`.
  `module_test.go` pins this. The root build does not: from the repository root a
  nested package that imports hotel still compiles, so only the module's own
  build (the module's own `go build ./...`) and that test catch it.
- **Install host functions unwrapped.** `hotel/common/log` names a line's caller
  by walking a fixed number of stack frames and alert rules key on the result, so
  a wrapper around an installed log or metric function moves every line to the
  wrapper's file.
- **Dependencies stay small.** Production code uses the standard library plus
  go-redis, sonic, golang-jwt, klauspost/compress, sentinel-golang, x/sync and
  spf13/cast; tests add testify and miniredis. go-zero and mockey are not
  dependencies; a test that has to patch a function belongs in the facade.
- Keep the generated compatibility bridge isolated. No engine or example may
  call a ForTest API. Keep behavior tests here, including shared test cases.
  Downstream maintainers own their integration checks and any regeneration.

## Code Review Rules

- Flag a `hotel/...` import, a `hotel` line in `go.mod`, or a go-zero or mockey
  import in this module.
- Flag a wrapper around a function the host installs (log, metrics, error
  reporting), and a new seam whose default is not the safe answer for a host that
  installs nothing.
- Flag a dependency added to `go.mod` without a reason in the commit.
