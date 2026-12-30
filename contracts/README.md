# contracts

Shared contracts (contract-first), organized by kind:

```
proto/
  grpc/<domain>/v1/     # gRPC service contracts    (package grpc.<domain>.v1)
  events/<domain>/v1/   # Kafka event contracts     (package events.<domain>.v1)
gen/                    # committed generated Go code, mirrors proto/
kafkacontracts/         # topic ↔ message-type pairings for the events
```

Consumers import the generated code directly from the module and never run codegen themselves:

```go
import examplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/grpc/example/v1"
import eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
```

Two of them are examples: `example`, for gRPC and for events, and `changeme`, a placeholder for the contract of a new service. `recall` is the contract of a store of short texts.

## Adding or changing a contract

One-time tooling setup (buf executes these as local plugins — no protoc needed):

```sh
go install github.com/bufbuild/buf/cmd/buf@latest
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
```

```sh
cd contracts
buf lint                # style/naming rules (STANDARD)
buf breaking --against '.git#subdir=contracts'   # no breaking changes vs committed state
```

Then `make proto` in the root of the module lints the contracts and regenerates `gen/`. Not `buf generate` alone: the last step of `make proto` turns the comment above a contract's `package` line into the documentation of the generated package. Commit `proto/` and `gen/` together.

## Rules

- One directory per bounded context under its kind, versioned from day one: `proto/grpc/<domain>/v1/`, `proto/events/<domain>/v1/`.
- Breaking changes require a new version directory (`v2`), not edits to `v1`.
- `gen/` is never edited by hand.
