package postgres_test

import (
	"context"
	"fmt"
	"log"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/postgres"
)

// It needs a server, so it isn't run as a test.
func Example() {
	ctx := context.Background()
	db, err := postgres.Connect(ctx, "postgres://shop:secret@localhost:5432/shop?pool_max_conns=10")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// What stores data takes the token, and doesn't know who began the
	// transaction, or whether there is one.
	take := func(ctx context.Context, tx ddd.Transaction, item string) error {
		_, err := db.Resolve(tx).Exec(ctx, "UPDATE stock SET n = n - 1 WHERE item = $1", item)
		return err
	}

	// Both or neither.
	err = db.WithinTx(ctx, func(tx ddd.Transaction) error {
		if err := take(ctx, tx, "cup"); err != nil {
			return err
		}
		return take(ctx, tx, "saucer")
	})
	if err != nil {
		log.Fatal(err)
	}

	var left int
	if err := db.Resolve(ddd.NoTransaction).QueryRow(ctx, "SELECT sum(n) FROM stock").Scan(&left); err != nil {
		log.Fatal(err)
	}
	fmt.Println(left)
}
