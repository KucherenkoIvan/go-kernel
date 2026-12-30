package ddd_test

import (
	"context"
	"fmt"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/ddd/dddtest"
)

// Coupon is an aggregate: it may be used a limited number of times.
type Coupon struct {
	ddd.EventRecorder[ddd.DomainEvent]
	id   string
	left int
}

type CouponUsed struct{ CouponID string }

type CouponExhaustedError struct{ ddd.DomainError }

func (*CouponExhaustedError) Error() string { return "coupon_exhausted" }

func (c *Coupon) Use() error {
	if c.left == 0 {
		return &CouponExhaustedError{}
	}
	c.left--
	c.PushEvent(ddd.NewEvent("CouponUsed", CouponUsed{CouponID: c.id}))
	return nil
}

func Example() {
	var txs ddd.TxManager = &dddtest.FakeTxManager{} // postgres.Client in the service
	coupon := &Coupon{id: "c-1", left: 1}

	// The use case. Saving and publishing get the transaction's token.
	use := func(ctx context.Context) error {
		return txs.WithinTx(ctx, func(tx ddd.Transaction) error {
			if err := coupon.Use(); err != nil {
				return err
			}
			for _, event := range coupon.PopEvents() {
				ddd.AfterCommit(ctx, tx, func(context.Context) {
					fmt.Println("committed:", event.EventName())
				})
			}
			return nil
		})
	}
	fmt.Println(use(context.Background()))

	err := use(context.Background())
	code, expected := ddd.DomainErrorCode(err)
	fmt.Println(code, expected)
	// Output:
	// committed: CouponUsed
	// <nil>
	// coupon_exhausted true
}
