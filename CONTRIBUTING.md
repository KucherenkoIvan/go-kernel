# Contributing

This is a personal project, kept up in spare time. Small fixes are welcome as they are. Before a big change, open an issue and say what you plan: it may not fit, and an answer may take a while.

## Build and test

You need Git, `make` and [Go](https://go.dev/dl/) 1.26 or later.

```sh
make tools        # once: linters and the protobuf tools, into Go's bin folder
make test         # unit tests
make lint         # format, linters, known vulnerabilities; needs the network
make integration  # everything, against real PostgreSQL, Kafka and Redis in Docker
make proto        # after a change under contracts/proto
```

Integration tests use the servers that `TEST_POSTGRES_URL`, `TEST_KAFKA_BROKERS` and `TEST_REDIS_URL` name, else containers with `INTEGRATION=1`, else they skip.

There is no CI. Run the tests and the linter yourself before you open a pull request.

## What a change needs

- A test that fails without it. Tests use real parts rather than mocks.
- The package's `README.md` and its guide in `docs/guides`, corrected in the same change.
- As little code as does the job, and no new dependency without a reason. `ddd` imports the standard library alone.
- No change to an exported name without saying so. It breaks somebody's build.

## Commits

[Conventional commits](https://www.conventionalcommits.org) in English: `fix(outbox): relay a message once after a restart`. Name a branch after what it does. One change for each pull request.

Nothing private goes into code, tests, docs or commit messages: no keys, no passwords, no names or addresses of real people, servers and networks. Use `192.0.2.1`, `2001:db8::1` and `example.net`.

[AGENTS.md](AGENTS.md) has the rules and conventions in short, for people and for coding agents.

What you send is under the repository's [licence](LICENSE).
