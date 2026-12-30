package dddtest_test

import (
	"context"
	"fmt"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/ddd/dddtest"
)

func Example() {
	var (
		txs = &dddtest.FakeTxManager{}
		now = dddtest.FixedClock{Time: time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)}
		ids = &dddtest.SequenceIDGenerator{Prefix: "order"}
	)

	// The code under test takes the interfaces of package ddd.
	var savedIn ddd.Transaction
	placeOrder := func(txs ddd.TxManager, clock ddd.Clock, ids ddd.IDGenerator) error {
		return txs.WithinTx(context.Background(), func(tx ddd.Transaction) error {
			savedIn = tx
			fmt.Println(ids.NewID(), clock.Now().Format(time.DateOnly))
			return nil
		})
	}

	fmt.Println(placeOrder(txs, now, ids))
	fmt.Println(savedIn == txs.LastTransaction)
	// Output:
	// order-1 2024-05-01
	// <nil>
	// true
}
