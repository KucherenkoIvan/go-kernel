package sqlite_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/KucherenkoIvan/go-kernel/sqlite"
)

func TestOpen_ConcurrentOnNewFile(t *testing.T) {
	for round := 0; round < 30; round++ {
		path := filepath.Join(t.TempDir(), "app.db")
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := sqlite.Open(path)
				if err == nil {
					err = c.Close()
				}
				errs[i] = err
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
}

func TestOpen_PathIsAFileNameNotAURI(t *testing.T) {
	for _, name := range []string{"a#b.db", "a?b.db", "a%41b.db", "with space.db"} {
		dir := t.TempDir()
		c, err := sqlite.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if _, err := c.DB().Exec(`CREATE TABLE t (x)`); err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		_ = c.Close()
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%q: the database file must carry the exact name: %v", name, err)
		}
	}
}

func TestOpenWith_PragmaReachesEveryConnection(t *testing.T) {
	ctx := context.Background()
	c, err := sqlite.OpenWith(filepath.Join(t.TempDir(), "app.db"),
		sqlite.WithPragma("cache_size", "-1234"),
		sqlite.WithPragma("busy_timeout", "250"), // replaces the default
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	// two connections held at once, so the pool must open a second one
	for i := 0; i < 2; i++ {
		conn, err := c.DB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })

		for pragma, want := range map[string]int{"cache_size": -1234, "busy_timeout": 250, "foreign_keys": 1} {
			var got int
			if err := conn.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("connection %d: %s = %d, want %d", i, pragma, got, want)
			}
		}
	}
}

func TestOpenWith_MaxOpenConns(t *testing.T) {
	file, err := sqlite.OpenWith(filepath.Join(t.TempDir(), "app.db"), sqlite.WithMaxOpenConns(3))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if got := file.DB().Stats().MaxOpenConnections; got != 3 {
		t.Fatalf("file database: MaxOpenConnections = %d, want 3", got)
	}

	mem, err := sqlite.OpenWith(":memory:", sqlite.WithMaxOpenConns(3))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mem.Close() })
	if got := mem.DB().Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("in-memory database: MaxOpenConnections = %d, want 1", got)
	}
}

// Two processes that start a new binary at the same moment both see the new
// migration as pending.
func TestMigrate_ConcurrentMigratorsApplyEachFileOnce(t *testing.T) {
	ctx := context.Background()
	v1 := fstest.MapFS{"0001_init.sql": {Data: []byte(`CREATE TABLE things (id text PRIMARY KEY);`)}}
	v2 := fstest.MapFS{
		"0001_init.sql": v1["0001_init.sql"],
		"0002_more.sql": {Data: []byte(`CREATE TABLE more (id text PRIMARY KEY);`)},
	}

	for round := 0; round < 20; round++ {
		path := filepath.Join(t.TempDir(), "app.db")
		seed, err := sqlite.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := seed.Migrate(ctx, v1); err != nil {
			t.Fatal(err)
		}
		_ = seed.Close()

		clients := make([]*sqlite.Client, 3)
		for i := range clients {
			if clients[i], err = sqlite.Open(path); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = clients[i].Close() })
		}

		var wg sync.WaitGroup
		errs := make([]error, len(clients))
		for i, c := range clients {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = c.Migrate(ctx, v2)
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}

		var versions int
		if err := clients[0].DB().QueryRowContext(ctx,
			`SELECT count(*) FROM schema_migrations`).Scan(&versions); err != nil {
			t.Fatal(err)
		}
		if versions != 2 {
			t.Fatalf("round %d: %d recorded versions, want 2", round, versions)
		}
	}
}
