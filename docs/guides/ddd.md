# ddd: Building Blocks

How to use the [`ddd`](../../ddd/README.md) package — the concrete API behind the [domain layer](../architecture/2-domain-layer.md) and [application layer](../architecture/3-application-layer.md) architecture docs. Package readme: [`ddd/README.md`](../../ddd/README.md).

## An aggregate, end to end

```go
package domain

type CouponID string

type couponState struct {
	id         CouponID
	code       string
	usageLimit int
	usedCount  int
}

type Coupon struct {
	ddd.EventRecorder[CouponEvent] // the event queue: PushEvent / PopEvents
	state couponState
}

func NewCoupon(id CouponID, code string, usageLimit int) *Coupon {
	c := &Coupon{state: couponState{id: id, code: code, usageLimit: usageLimit}}
	c.PushEvent(NewCouponCreatedEvent(CouponCreatedData{CouponID: id, Code: code}))
	return c
}

func (c *Coupon) ID() CouponID { return c.state.id }

func (c *Coupon) Use() error {
	if c.state.usedCount >= c.state.usageLimit {
		return &CouponExhaustedError{}
	}
	c.state.usedCount++
	c.PushEvent(NewCouponUsedEvent(CouponUsedData{CouponID: c.state.id, Code: c.state.code}))
	return nil
}
```

State is unexported; only aggregate methods mutate it. Persistence goes through explicit snapshots (`Snapshot()` / `RestoreCoupon()` — plain structs you write, no reflection).

## Events

```go
type CouponUsedData struct {
	CouponID CouponID
	Code     string
}

type CouponUsedEvent = ddd.Event[CouponUsedData] // ID (UUIDv7), Name, OccurredAt, Data

func NewCouponUsedEvent(data CouponUsedData) CouponUsedEvent {
	return ddd.NewEvent("CouponUsedEvent", data)
}

// deterministic variant for tests / replay:
event := ddd.NewEventAt("CouponUsedEvent", data, knownID, knownTime)
```

For a heterogeneous queue, `CouponEvent` is the `ddd.DomainEvent` envelope interface (or a narrower one); handlers type-assert back to the concrete event.

## Transactions

The application layer sees three things — the port, the token, and the sentinel:

```go
err := txManager.WithinTx(ctx, func(tx ddd.Transaction) error { // port
	coupon, err := repo.GetByID(ctx, tx, id)                     // token passed down
	if err != nil {
		return err
	}
	if err := coupon.Use(); err != nil {
		return err // rollback
	}
	if err := repo.Save(ctx, tx, coupon); err != nil {
		return err
	}
	return producer.Publish(ctx, tx, coupon.PopEvents())
})

model, err := reader.GetByID(ctx, ddd.NoTransaction, id) // sentinel: consciously no tx
```

`ddd.AfterCommit(ctx, tx, fn)` schedules work for after a successful commit (dropped on rollback; immediate with `NoTransaction`) — the mechanism behind commit-gated [event delivery](./events.md). Production implementations: [`postgres`](./postgres.md), [`sqlite`](./sqlite.md).

## Determinism ports

Domain code never calls `time.Now()` or generates UUIDs inline:

```go
type CreateCouponCommand struct {
	ids   ddd.IDGenerator // production: ddd.UUIDv7Generator{}
	clock ddd.Clock       // production: ddd.SystemClock{}
	// ...
}

func (c *CreateCouponCommand) Execute(ctx context.Context, code string) (domain.CouponID, error) {
	id := domain.CouponID(c.ids.NewID())
	coupon := domain.NewCoupon(id, code, 100)
	// ...
}
```

`ddd.NewEntityID()` is the package-level UUIDv7 generator. Ids made by one process are strictly increasing, also within one millisecond, so in a single-process service `ORDER BY id` is creation order. Ids made by different processes sort by their clocks, and within a few milliseconds that order means nothing. Where several processes write one table and order matters, sort by a column the database assigns, as the outbox does with its `seq`.

## Domain errors

```go
type CouponExhaustedError struct{ ddd.DomainError } // embed the marker

func (e *CouponExhaustedError) Error() string { return "coupon_exhausted" }
```

`ddd.IsDomainError(err)` walks the chain and answers "expected business variant or failure?" — transports map domain errors to 4xx/rich statuses and mask everything else as 500/Internal. The code (`Error()`) travels across service boundaries intact (see [gRPC](./grpc.md)). `ddd.DomainErrorCode(err)` returns that code for a domain error anywhere in the chain. Transports send it, so a domain error wrapped with `fmt.Errorf("loading coupon: %w", err)` reaches the client as its code alone, with its status mapping intact. Full decision tree: [domain layer](../architecture/2-domain-layer.md#domain-errors).

A domain error can say more than its code. Give it an `ErrorDetails` method and the transports send the map next to the code:

```go
type QuotaExceededError struct {
	ddd.DomainError
	Limit int
}

func (e *QuotaExceededError) Error() string { return "quota_exceeded" }

func (e *QuotaExceededError) ErrorDetails() map[string]string {
	return map[string]string{"limit": strconv.Itoa(e.Limit)}
}
```

`ddd.DomainErrorDetails(err)` returns a copy of that map, or nil. It reads the same error in the chain that `DomainErrorCode` reads, so details never travel under another error's code.

- **Details are part of the contract.** The client reads them, so a key that is renamed or dropped breaks clients like a renamed code does.
- **Put there only what the client may see.** Details are sent as they are. Nothing masks them.
- **Keep them small and machine-readable.** A step name, a limit, an id. Text for people is the client's job, by code. gRPC leaves out details that are not valid UTF-8 or that push the status over 4 KiB (see [gRPC](./grpc.md#error-details)).
- **The method is found by its exact signature.** `ErrorDetails() map[string]string`, on the value that is returned as the error. A named map type as the result, or a pointer receiver on an error returned by value, is not found and nothing is sent.
- **Details go one hop.** A domain error received from another service (`grpckit.RemoteDomainError`) passes its code on to your clients and keeps its details to you.

## Testing with dddtest

`ddd/dddtest` makes commands testable without a database:

```go
func TestUseCoupon(t *testing.T) {
	txm := &dddtest.FakeTxManager{}          // no real tx; honors AfterCommit on success
	clock := dddtest.FixedClock{Time: knownTime}
	ids := &dddtest.SequenceIDGenerator{}    // "id-1", "id-2", ...
	repo := &fakeCouponRepo{coupon: domain.RestoreCoupon(snap)}

	cmd := usecoupon.NewUseCouponCommand(txm, repo, producer, permission)
	if err := cmd.Execute(ctx, userID, couponID); err != nil {
		t.Fatal(err)
	}

	if repo.savedWith != txm.LastTransaction {
		t.Fatal("Save must run inside the transaction")
	}
}
```

## Anti-patterns

| Anti-pattern | The right way |
|---|---|
| A detail glued to the code (`quota_exceeded:10`) | `ErrorDetails()` returning `{"limit": "10"}`; the code stays one value to branch on |
| A message for people, a stack trace or an internal address in the details | A few short facts the client may see; the rest goes to the log |

The domain and application layer tables apply verbatim: [domain](../architecture/2-domain-layer.md#anti-patterns), [application](../architecture/3-application-layer.md). The short version: no infra imports in domain, no invariant checks outside aggregate methods, no `time.Now()`/inline UUIDs in domain, business errors always carry the `ddd.DomainError` marker.
