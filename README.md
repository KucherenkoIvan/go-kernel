# go-kernel

[![Go Reference](https://pkg.go.dev/badge/github.com/KucherenkoIvan/go-kernel.svg)](https://pkg.go.dev/github.com/KucherenkoIvan/go-kernel)

Building blocks for services in Go, and docs of the architecture they are made for. That architecture is domain-driven design with ports and adapters: the business rules import no database, no HTTP and no message broker, and small adapters connect them to those.

It is for somebody who writes a Go service and wants database transactions, events, HTTP and gRPC servers, configuration, health checks and a clean shutdown that fit together. Take the whole structure or import a single package.

## How far it is

Version 0, early and little used. A minor version may change the API, so pin the one you use. Nobody from outside has reviewed its security.

You write `main` yourself and put the parts together there. There are no metrics, no tracing and no code generator.

## What it runs on

Go 1.26 or later. It builds for Linux, macOS and Windows. PostgreSQL is needed for `postgres` and `outbox`, Kafka for `kafka`, and Redis only for the Redis stores of `cache` and `ratelimit`.

## Try it

A program that stops cleanly on Ctrl+C and answers whether it is healthy. In an empty folder, save this as `main.go`:

```go
package main

import (
	"context"
	"log"

	"github.com/KucherenkoIvan/go-kernel/app"
	"github.com/KucherenkoIvan/go-kernel/health"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"
)

func main() {
	router := httpapi.NewRouter()
	router.GET("/healthz", gin.WrapH(health.NewChecker().Handler()))

	err := app.Run(context.Background(), app.Adapter{
		Name: "http",
		Run: func(ctx context.Context) error {
			return httpapi.Run(ctx, router, "127.0.0.1:8080")
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

Then:

```sh
go mod init example.net/hello
go get github.com/KucherenkoIvan/go-kernel@latest
go mod tidy
go run .        # and open http://127.0.0.1:8080/healthz
```

[Service runtime](docs/guides/service-runtime.md) goes on from here to a whole service.

## How it is put together

One Go module with a package for each part. The business code of a service doesn't know which of these setups it runs in, and they can be mixed:

| | Several services | One program |
|---|---|---|
| Database | `postgres` (pgx) | `sqlite` (embedded, no cgo) |
| Cache | `cache.Redis` | `cache.InMemory` |
| Events | `outbox` to `kafka` (at least once, between services) | `events.ChannelPublisher` (within the process, after the commit) |
| APIs | `grpckit` and `httpapi` | `httpapi`, and `grpckit` if wanted |

`archcheck`, a linter that says where code leaves the architecture docs, is a module of its own.

[thinkpol-vpn](https://github.com/KucherenkoIvan/thinkpol-vpn), a private network for your own people, and its [admin app](https://github.com/KucherenkoIvan/thinkpol-admin) are built with it. You need neither to use it.

## Docs

### Architecture

1. [Service structure](docs/architecture/1-service-structure.md): the `cmd`, `features` and `shared` folders, and who may import whom
2. [Domain layer](docs/architecture/2-domain-layer.md): aggregates, entities, value objects, events, domain errors
3. [Application layer](docs/architecture/3-application-layer.md): ports, and use-cases (commands, queries, policies, projectors)
4. [Infrastructure layer](docs/architecture/4-infrastructure-layer.md): adapters, and where everything is put together

### Package guides

- [ddd](docs/guides/ddd.md): what domain code is made of. Aggregates that record events, typed events, the transaction port, domain errors, a clock and id source that tests can replace. It imports the standard library alone.
- [service runtime](docs/guides/service-runtime.md): how a service's `main` is put together from the next four
  - [app](docs/guides/app.md): runs the servers and workers together, and stops them in order on a signal or the first failure
  - [config](docs/guides/config.md): settings from the environment, `.env` files and flags into a struct, with defaults and required fields
  - [observability](docs/guides/observability.md): the logger, on `log/slog`
  - [health](docs/guides/health.md): `/healthz` with the state of each dependency, `/livez`, and the same over gRPC
- [postgres](docs/guides/postgres.md): transactions, hooks after the commit, and migrations on pgx
- [sqlite](docs/guides/sqlite.md): the same for an embedded database, without cgo
- [cache](docs/guides/cache.md): one cache port, in Redis or in memory
- [ratelimit](docs/guides/ratelimit.md): token-bucket limits per key, in memory or in Redis, with HTTP middleware
- [events](docs/guides/events.md): events delivered inside the process once the transaction is committed
- [kafka](docs/guides/kafka.md): typed messages on franz-go, delivered at least once, with an optional dead-letter topic
- [outbox](docs/guides/outbox.md): messages written in the same transaction as the data, then relayed to the broker
- [grpc](docs/guides/grpc.md): gRPC servers and clients with a standard set of interceptors
- [http](docs/guides/http.md): JSON over HTTP on Gin, with one form of error for all routes
- [web UI](docs/guides/webui.md): HTML pages rendered on the server, with htmx
- [middleware and auth](docs/guides/middleware-auth.md): who is calling, over HTTP and gRPC alike
- [requestid](docs/guides/requestid.md): one request id from HTTP through gRPC to Kafka
- [archcheck](docs/guides/archcheck.md): a lint step that says where a service's code leaves the architecture docs

The reference of every package is on [pkg.go.dev](https://pkg.go.dev/github.com/KucherenkoIvan/go-kernel).

## Problems

Something doesn't work: [open an issue](https://github.com/KucherenkoIvan/go-kernel/issues). A security hole: [report it privately](SECURITY.md). To change something: [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

[0BSD](LICENSE). Use it for anything, without conditions or attribution. There is no warranty.
