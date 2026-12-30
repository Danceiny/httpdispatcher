# httpdispatcher

[![Go checks](https://github.com/Danceiny/httpdispatcher/actions/workflows/ci.yml/badge.svg)](https://github.com/Danceiny/httpdispatcher/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/Danceiny/httpdispatcher.svg)](https://pkg.go.dev/github.com/Danceiny/httpdispatcher)

Register Go service methods as HTTP routes. The dispatcher binds request parameters,
invokes the method and writes a JSON envelope. Applications supply their own identity,
authorization and tenant policy through the host interfaces.

## Try it

Use Go 1.26.1 or newer. In your Go module, run:

```sh
go get github.com/Danceiny/httpdispatcher@latest
```

To run the [complete HTTP example](example_test.go) from source:

```sh
git clone https://github.com/Danceiny/httpdispatcher.git
cd httpdispatcher
go test -v -run '^ExampleServiceDispatcher_Dispatch$' .
```

The example registers a service named `greeting` and sends an in-memory
`GET /api/greeting/hello` request. Its response is:

```json
{"code":0,"msg":"","data":{"message":"hello"}}
```

The example explicitly marks this one greeting route public before validation.
With the default configuration the same unauthenticated request returns HTTP 401.
Install your application's authenticator and authorizer before serving protected routes.
After registering services and checking `Validate()`, use
`http.HandlerFunc(dispatcher.Dispatch)` with your HTTP server.

## Packages

| Import | Purpose |
| --- | --- |
| [httpdispatcher](https://pkg.go.dev/github.com/Danceiny/httpdispatcher) | Service registration, middleware, request decoding, response filtering, caching and rate limits |
| [apimeta](./apimeta) | Route metadata and [cache annotations](apimeta/CACHE_ANNOTATION.md) |
| [tokenstore](./tokenstore) | Memory, Redis and failover stores for session tokens |

## Building without legacy test helpers

For applications that use only the supported API, build with
`go build -tags=httpdispatcher_no_testbridge ./...` to omit the generated
test helpers. The default build retains them for existing integration tests.
Both variants run the same dispatcher tests in CI.

## Development

Open issues and pull requests here. See [contributing](CONTRIBUTING.md) for
local checks, reporting guidelines and the compatibility policy.

Licensed under [Apache-2.0](LICENSE).
