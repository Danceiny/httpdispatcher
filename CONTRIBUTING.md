# Contributing to httpdispatcher

Use this repository for changes to the engine. A Go toolchain and public
module dependencies are sufficient. Run from the checkout root:

```sh
export GOWORK=off
go mod tidy -diff
go test -mod=readonly -count=1 ./...
go test -mod=readonly -tags=httpdispatcher_no_testbridge ./...
go vet ./...
golangci-lint run
```

Use golangci-lint v2.15.0 to match CI. Include a small failing case for fixes
and a runnable example for new public behavior. Explain changes to route names,
response envelopes, authentication defaults and cache behavior in the PR.

## Reporting problems

For a [public issue](https://github.com/Danceiny/httpdispatcher/issues/new),
include the Go and module versions, a minimal synthetic request, and expected
and actual results. Remove tokens, customer data and internal endpoints.
For sensitive reports, contact the maintainer privately through the
[maintainer profile](https://github.com/Danceiny) before sharing details.

## Compatibility and releases

During v0 development, review the release notes before upgrading. Names ending
in `ForTest` and generated `bridge_*_fortest.go` files exist for legacy tests
and carry no compatibility promise. Keep new tests in this module. Contributors
do not need access to downstream repositories.

Maintainers run the checks above on the exact main commit, verify a clean
consumer build, and tag that commit with a semantic version. Publish migration
notes for breaking changes. Never move an existing tag. Consumers update their
own version pins and run integration tests separately.
