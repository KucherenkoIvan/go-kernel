package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"testing/fstest"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/sqlite"
)

func Example() {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:") // or the path of a file
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	// In a program the files are in an embed.FS.
	migrations := fstest.MapFS{"001_stock.sql": {Data: []byte(`
		CREATE TABLE stock (item TEXT PRIMARY KEY, n INTEGER NOT NULL);
		INSERT INTO stock VALUES ('cup', 5);`)}}
	if err := db.Migrate(ctx, migrations); err != nil {
		log.Fatal(err)
	}

	// What stores data takes the token, and doesn't know who began the
	// transaction, or whether there is one.
	take := func(ctx context.Context, tx ddd.Transaction, item string) error {
		_, err := db.Resolve(tx).ExecContext(ctx, "UPDATE stock SET n = n - 1 WHERE item = ?", item)
		return err
	}
	left := func() (n int) {
		if err := db.Resolve(ddd.NoTransaction).QueryRowContext(ctx, "SELECT n FROM stock").Scan(&n); err != nil {
			log.Fatal(err)
		}
		return n
	}

	err = db.WithinTx(ctx, func(tx ddd.Transaction) error { return take(ctx, tx, "cup") })
	fmt.Println(err, left())

	// An error rolls back.
	err = db.WithinTx(ctx, func(tx ddd.Transaction) error {
		if err := take(ctx, tx, "cup"); err != nil {
			return err
		}
		return errors.New("card refused")
	})
	fmt.Println(err, left())
	// Output:
	// <nil> 4
	// card refused 4
}
