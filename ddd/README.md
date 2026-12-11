# ddd

Base building blocks for the domain and application layers. Zero dependencies — this is the only package the domain layer may import.

- `EventRecorder[E]` — embeddable event queue for aggregates (`PushEvent` / `PopEvents`)
- `Event[T]` + `NewEvent` / `NewEventAt` — domain events with a UUIDv7 id and typed payload
- `TxManager` / `Transaction` / `NoTransaction` — the transaction port and token
- `AfterCommit` — post-commit hooks on the token (what makes commit-gated event delivery possible)
- `Clock`, `IDGenerator`, `NewEntityID` (UUIDv7, strictly increasing within a process) — determinism ports for time and ids
- `DomainError` + `IsDomainError` / `DomainErrorCode` — the marker separating expected business errors from failures, and the code transports send for one
- `DomainErrorDetails` — what a domain error with an `ErrorDetails() map[string]string` method says besides its code; transports send it next to the code

```go
type Coupon struct {
	ddd.EventRecorder[CouponEvent]
	state couponState
}

func (c *Coupon) Use() error {
	if c.state.usedCount >= c.state.usageLimit {
		return &CouponExhaustedError{} // embeds ddd.DomainError
	}
	c.state.usedCount++
	c.PushEvent(NewCouponUsedEvent(CouponUsedData{CouponID: c.state.id}))
	return nil
}
```

Test fakes live in [`dddtest`](dddtest/): `FakeTxManager` (records the token, honors `AfterCommit`), `FixedClock`, `SequenceIDGenerator`.

Guide: [docs/guides/ddd.md](../docs/guides/ddd.md) · Concepts: [domain layer](../docs/architecture/2-domain-layer.md), [application layer](../docs/architecture/3-application-layer.md)
