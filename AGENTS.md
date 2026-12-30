# Agent instructions

go-kernel is one Go module of building blocks (ddd, postgres/sqlite, grpckit/httpapi, kafka/outbox, events, cache, runtime) plus the docs describing the architecture they implement, and `archcheck`, which holds code to those docs. A rule of it quotes its sentence word for word: change both together. Start with [README.md](README.md) for the full doc tree; [docs/architecture/](docs/architecture/1-service-structure.md) is the source of truth for design decisions — don't contradict it in code without flagging the conflict.

## Hard rules

1. **Privacy.** The repository is public. Nothing from anybody's private or working life goes into code, docs, comments, tests, examples or commit messages: no people, employers, private projects or packages, servers, hosts, real addresses, providers or accounts, no absolute local paths or machine specs, nothing copied from closed code. Use documentation addresses (`192.0.2.0/24`, `2001:db8::/32`) and `example.net`. Read the staged changes for such things before every commit. When unsure, leave it out.
2. **`ddd` stays zero-dependency** — stdlib and itself only (depguard-enforced). It is the one package domain code imports; a dependency there infects every project.
3. **`contracts/gen/` is generated** — never hand-edit. Change protos under `contracts/proto/`, then `make proto`.
4. **There is no CI — you are the CI.** `make lint` and `make test` must pass before every commit. Run `make integration` when touching anything with an integration surface (postgres, sqlite, kafka, outbox, cache, grpckit) — it needs docker; containers self-provision via testcontainers.
5. **Docs completeness contract.** Every package has a `README.md` and a guide in `docs/guides/` (code examples + an anti-patterns table); the guide links the package README; the main README links every guide; architecture docs chain via next-links. A change isn't done until the docs match it.
6. **Versioning.** Conventional commits. Tag releases `v0.MINOR.PATCH`: new API → minor bump, fixes/docs/tooling → patch. `archcheck` is a module of its own, with its own tags: `archcheck/v0.MINOR.PATCH`.

## Conventions

- English everywhere. Transparent naming — call things what they are (`ChannelPublisher`, not `Bus`); the mechanism should be readable from the name.
- Expected business failures are `ddd.DomainError` values; transports map them and mask everything else. Never leak internals to clients.
- Tests assert behavior, not call sequences; integration infra comes from `internal/testinfra` (`TEST_*_URL` env > `INTEGRATION=1` testcontainers > skip). Prefer real components over mocks (`:memory:` sqlite, `cache.InMemory`, `dddtest`, `grpckittest`).
- Comments state non-obvious constraints only; match the existing density.
- Keep the `go.mod` floor as low as dependencies allow — it is imposed on every consumer; never bump it for taste.

## Workflow

```sh
make help          # list targets
make test          # unit tests (integration self-skips)
make lint          # gofmt + go vet + golangci-lint + archcheck on itself + govulncheck — required before commit
make integration   # full suite against real infra (docker)
make proto         # regenerate contracts after proto changes
make tools         # one-time dev tooling install
```
