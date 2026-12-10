# SQLite (single-binary deployments)

The embedded-database client for the smallest deployments. The kernel side lives in [`sqlite`](../../sqlite/README.md) — the [postgres client's](./postgres.md) twin on [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite).

## Why (and when)

SQLite is not a server — it is a library. With modernc's pure-Go build the entire engine is **compiled into your binary**: no cgo, no C toolchain, no container, trivial cross-compilation. The deployment story becomes *one static executable and one file next to it*.

| Choose | When |
|---|---|
| `sqlite` | one process, one box: personal tools, small services, prototypes that should survive |
| [`postgres`](./postgres.md) | multiple replicas, multiple services on one DB, outbox, heavy concurrent writes |

The architecture makes this a swap, not a rewrite: domain, application, and ports are untouched — a feature gets a sqlite twin of its pg adapter and the composition root picks one.

## Usage

Identical shape to postgres — token, `Resolve`, `AfterCommit`, migrations:

```go
db := sqlite.MustOpen("data/app.db") // ":memory:" for tests
defer db.Close()

migrations, _ := fs.Sub(migrationsFS, "migrations")
if err := db.Migrate(ctx, migrations); err != nil { ... }

var txManager ddd.TxManager = db
```

```go
// a repository — same pattern, database/sql surface
func (r *CouponRepository) GetByID(ctx context.Context, tx ddd.Transaction, id domain.CouponID) (*domain.Coupon, error) {
	row := r.db.Resolve(tx).QueryRowContext(ctx,
		`SELECT id, code, usage_limit, used_count FROM coupons WHERE id = $1`, string(id))
	// ...
}
```

`Open` applies service defaults: WAL journaling (readers don't block the writer), `busy_timeout` 5s (concurrent writers wait instead of failing with SQLITE_BUSY), enforced foreign keys, and **immediate write transactions** — `WithinTx` takes the write lock up front (`BEGIN IMMEDIATE`), which eliminates the deferred read→write upgrade race. That race is nastier than an error: without it, concurrent read-then-write transactions silently lose updates (test-pinned in `concurrency_test.go`).

## Options

`Open(path)` is `OpenWith(path)` with no options. Pragmas and the pool size go through `OpenWith`:

```go
db := sqlite.MustOpenWith("data/app.db",
	sqlite.WithPragma("cache_size", "-20000"), // every pooled connection
	sqlite.WithPragma("synchronous", "NORMAL"),
	sqlite.WithMaxOpenConns(4),
)
```

Most pragmas are per connection, and a file database runs on a pool. `db.DB().Exec("PRAGMA cache_size = ...")` reaches whichever connection the pool hands out and leaves the rest on SQLite's default. `WithPragma` puts the pragma in the DSN, so every connection runs it when it opens. `path` is a file name, not a URI, so `?`, `#` and `%` in it are literal.

## Multi-process access (same machine)

WAL exists precisely so multiple *local* processes can share one file — readers never block, writers queue on `busy_timeout`, and immediate transactions remove the upgrade race. So a long-running process and CLI one-shots on the same database are **safe**, given the defaults `Open` sets and short write transactions. That covers startup too. `Open` retries while another process is creating the file, and `Migrate` checks each version again under the write lock, so processes that start a new binary at the same moment apply every migration once. What remains unsafe is sharing across *machines or replicas*: WAL coordinates through shared memory (the `-shm` file), which does not work over NFS or between pods — that's postgres territory.

Two limits to plan for:

- **A context deadline does not shorten the lock wait.** The driver's busy wait ignores cancellation: a `WithinTx` behind another process's write transaction blocks for up to `busy_timeout` (5s), then returns. Keep work that must answer fast off the write path and queue it to one background writer.
- **`WithinTx` always takes the write lock**, even when `fn` only reads. Reads go through `ddd.NoTransaction` and never wait.

Wiring is the standard set:

```go
health.Check{Name: "sqlite", Check: db.Ping}
app.Adapter{Name: "sqlite", Close: func(context.Context) error { return db.Close() }}
```

## What carries over from postgres — and what doesn't

**Carries over unchanged:**
- `ddd.TxManager` / token / `Resolve` — use-cases don't know which database they run on.
- `AfterCommit` hooks — `events.ChannelPublisher` delivers commit-gated events exactly as on postgres. A single-process deployment is the channel publisher's home turf.
- The migration runner (`db.Migrate`, same lexicographic `*.sql` + `schema_migrations` contract; the write lock stands in for the advisory lock).

**Doesn't carry over:**
- **The outbox** — it needs advisory locks and `SKIP LOCKED`. By design: if the deployment is small enough for SQLite, cross-service durable events aren't its problem; the channel publisher covers same-process reactions.
- **Repositories verbatim** — `sqlite.Querier` is `database/sql`-shaped (`ExecContext`/`QueryContext`), not pgx-shaped, and dialects differ at the edges. `$1` placeholders work in both, but there is no `jsonb`, `timestamptz` is text/integer, and `ON CONFLICT` support is narrower. A text timestamp sorts as a string, so write one fixed-width UTC layout such as `2006-01-02T15:04:05.000000Z`. `time.RFC3339Nano` drops trailing zeros, and `.1611Z` then sorts after `.161198Z`. Adapter-rewrite territory — cheap by design.

## Testing

The best part: `sqlite.Open(":memory:")` gives every test a real database with zero setup — no containers, no env gating, no skips. For repository tests this is often *better* than fakes: real SQL runs against a real engine in microseconds. (In-memory databases pin the pool to one connection under the hood — each pooled connection would otherwise get its own private database.) One connection also means a `ddd.NoTransaction` query made inside `WithinTx` waits for the connection the transaction holds until the context ends, so pass the token down.

## Anti-patterns

| Anti-pattern | The right way |
|-------------|---------------|
| Sharing a SQLite file across machines/replicas (NFS, pods) | That is postgres's job — WAL coordination is same-machine only |
| Long write transactions with concurrent local processes | Short transactions; compute before, write inside |
| Porting pg repositories by find-and-replace | Write the sqlite adapter twin consciously; dialects differ at the edges |
| Skipping WAL/busy_timeout pragmas with a hand-rolled DSN | Use `sqlite.Open` — the defaults are the fix for SQLITE_BUSY |
| `db.DB().Exec("PRAGMA ...")` after opening a file database | `sqlite.OpenWith(path, sqlite.WithPragma(...))`, which reaches every pooled connection |
| Relying on a context deadline to bound a write | The busy wait ignores it. Keep write transactions short and move latency-sensitive writes to a background writer |
| Storing `time.RFC3339Nano` text and sorting by it | A fixed-width layout. Variable-width fractions sort wrong |
| Reaching for the outbox on sqlite | `events.ChannelPublisher` — same port, right guarantee for one process |
