# health: Self-Diagnosing Checks

Every infra adapter registers a named check; the service reports per-dependency status with details — not just "the pod is reachable". Package readme: [`health/README.md`](../../health/README.md).

## Liveness vs readiness — the split that matters

| Endpoint | Question | Behavior |
|---|---|---|
| `/livez` — `health.Liveness()` | is the process up? | always 200, also during shutdown |
| `/healthz` — `checker.Handler()` | can it do useful work? | 200 / 503 + per-check details; 503 `shutting_down` after `Drain` |

They are deliberately separate: if the **liveness** probe ran the deep checks, a postgres outage would make the orchestrator restart your pods in a loop — fixing nothing and killing in-flight state. Only `/healthz` (readiness) should gate traffic.

## Wiring

```go
checker := health.NewChecker(
	health.Check{Name: "postgres",       Check: db.Ping},       // postgres.Client
	health.Check{Name: "kafka-producer", Check: producer.Ping}, // kafka.Producer
	health.Check{Name: "kafka-consumer", Check: consumer.Ping}, // kafka.Consumer
	health.Check{Name: "redis",          Check: store.Ping},    // cache.Redis
)

r.GET("/livez", gin.WrapH(health.Liveness()))
r.GET("/healthz", gin.WrapH(checker.Handler()))
checker.RegisterGRPC(srv) // standard gRPC health service — aggregate only
```

**Every kernel client exposes a compatible `Ping`** (`postgres`, `sqlite`, `kafka.Producer`, `kafka.Consumer`, `cache.Redis`) — registering them is one line each, and forgetting one is a silent blind spot. Custom dependencies fit the same shape: `health.Check{Name: "s3", Check: func(ctx context.Context) error { ... }}`.

A Run-adapter that *crashes* needs no check — `app.Run` shuts the service down, which the orchestrator sees. But a Run-adapter that *degrades without dying* does: the Kafka consumer deliberately survives broker outages (fetch errors are logged, not fatal), so only its `Ping` reveals "running but consuming nothing".

## The report

Checks run **in parallel** with a 5s per-check timeout. A healthy 200 still lists **every registered check** with its positive status — one curl shows the whole dependency picture:

```json
{"status":"ok","checks":{"postgres":{"status":"ok"},"kafka":{"status":"ok"},"redis":{"status":"ok"}}}
```

Degraded → 503, failing checks carry the error:

```json
{"status":"degraded","checks":{"postgres":{"status":"down","error":"connection refused"},"kafka":{"status":"ok"},"redis":{"status":"ok"}}}
```

The gRPC health protocol carries only `SERVING`/`NOT_SERVING` — the detailed report lives on HTTP; gRPC reflects the aggregate.

## Background checks

By default every probe request runs the checks. `checker.Watch` runs them on a timer, and the probes answer from the last round:

```go
app.Adapter{Name: "health", Run: func(ctx context.Context) error {
	return checker.Watch(ctx, health.WatchConfig{Interval: 10 * time.Second, Logger: logger})
}}
```

| | Checks on every probe (default) | `Watch` |
|---|---|---|
| Cost of a probe | One call to every dependency | A map read |
| A dependency that hangs | The probe waits up to the 5s check timeout | The probe answers at once with the last result |
| A burst of requests to `/healthz` | Reaches the dependencies | Does not |
| How old the answer is | Fresh | Up to `Interval` plus the check timeout |
| Logs | None | One line when a check goes down, one when it recovers |

Until the first round ends, and after `Watch` returns, the probes run the checks themselves, so a probe never sees an empty report. A check that ignores its context and never returns cannot freeze an old answer: a round that is not done after twice the check timeout turns the report degraded, with a `health-watch` entry that says so, until the round ends. Keep `Interval` below the probe period times its failure threshold, or the orchestrator reacts later than it is configured to.

## Readiness during shutdown

`httpapi.Run` and `grpckit.Run` close their listeners as soon as shutdown begins. A load balancer that has not noticed yet keeps sending requests, and they are refused. The fix is to fail readiness first and close the listeners a little later:

```go
err := app.RunWith(ctx, app.Options{
	OnShutdown:    checker.Drain,    // readiness answers 503 shutting_down from now on
	ShutdownDelay: 15 * time.Second, // the adapters keep serving meanwhile
}, adapters...)
```

1. SIGTERM arrives. `checker.Drain` turns readiness off: `/healthz` answers 503 with `"status":"shutting_down"`, gRPC health answers `NOT_SERVING`. `/livez` still answers 200, so nothing restarts the process.
2. For `ShutdownDelay` the servers keep accepting and serving requests. The load balancer sees the failing probe and takes the instance out.
3. The adapters are told to stop: listeners close, in-flight requests finish, `Close` runs.

Set `ShutdownDelay` a little above the readiness probe period times its failure threshold, and keep the sum of the delay, the 10s request drain and the 15s close budget below the orchestrator's termination grace period. A second signal during the delay kills the process, as at any other point of the shutdown. See [app](./app.md#shutdown-delay).

## Anti-patterns

| Anti-pattern | Why it is bad | The right way |
|-------------|-------------|---------------|
| Deep checks on the liveness probe | Restart loops that fix nothing | `/livez` dumb, `/healthz` deep |
| An infra adapter without a check | Silent blind spot on `/healthz` | One `health.Check` per dependency, always |
| Checks with side effects or writes | The probe becomes load | `Ping`-class reads only |
| A hand-made cache of check results | Nothing refreshes it on time, and nothing says how old the answer is | `checker.Watch`: a fixed interval, and a log line on every change |
| `Watch` with an interval longer than the probe's failure window | The orchestrator learns about a failure later than configured | `Interval` below probe period × failure threshold |
| Failing `/livez` during shutdown | The orchestrator kills a process that is draining | `checker.Drain` turns only readiness off |
| `Drain` without `ShutdownDelay` | The listeners close at the same moment, nobody sees the 503 | Set both in `app.Options` |
| Exposing `/healthz` publicly unauthenticated | Leaks infra details (error strings) | Internal port / ingress rule |
