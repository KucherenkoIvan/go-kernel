// Package sqlite gives a service a SQLite database in a file or in memory, with
// transactions that the business code can ask for without knowing the database,
// and migrations. SQLite is compiled in (modernc.org/sqlite), without cgo, so
// there is no server to run.
//
// [Client.WithinTx] runs a function in a transaction and gives it a token,
// a [ddd.Transaction]. The function passes the token on to whatever stores data,
// and there [Client.Resolve] turns it into something that runs SQL: the
// transaction of the token, or the database for [ddd.NoTransaction]. So the code
// that decides what belongs in one transaction imports only package ddd. Package
// postgres works the same way for a PostgreSQL server.
//
// Use it for a program on one machine, and for tests. SQLite has one writer at a
// time, so a service with many writes at once, or on several machines, needs a
// server. Package outbox works with PostgreSQL only; here package events
// delivers inside the process.
//
// A Client may be used from several goroutines, a transaction's token from one
// at a time. Make it with [Open]; the zero Client doesn't work. Errors wrap those
// of the driver, so [errors.As] finds a *sqlite.Error of modernc.org/sqlite.
// WithinTx returns the function's own error unchanged.
//
// The module is at v0: a minor version may change this API.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	msqlite "modernc.org/sqlite" // also registers the "sqlite" database/sql driver
	sqlite3 "modernc.org/sqlite/lib"
)

// Client wraps the embedded database. It is the production implementation
// of ddd.TxManager for sqlite-backed services:
//
//	db := sqlite.MustOpen("data/app.db")
//	var txManager ddd.TxManager = db
type Client struct {
	db *sql.DB
}

// busyTimeout is how long a connection waits for another connection's lock
// (the busy_timeout pragma), and how long Open retries a busy database.
const busyTimeout = 5 * time.Second

// busyRetryInterval is the pause between attempts in retryBusy.
const busyRetryInterval = 20 * time.Millisecond

type pragma struct{ name, value string }

type openConfig struct {
	pragmas      []pragma
	maxOpenConns int
}

// Option customizes OpenWith.
type Option func(*openConfig)

// WithPragma sets a pragma on every pooled connection, e.g.
//
//	sqlite.WithPragma("cache_size", "-20000")
//
// A pragma run through DB().Exec after opening reaches one connection only;
// the others keep SQLite's default. Naming one of the service defaults
// (busy_timeout, journal_mode, foreign_keys) replaces its value.
//
// The driver runs busy_timeout first and the rest in alphabetical order, so
// a pragma that must precede journal_mode (page_size on a new file) has no
// effect here.
func WithPragma(name, value string) Option {
	return func(c *openConfig) {
		for i, p := range c.pragmas {
			if strings.EqualFold(p.name, name) {
				c.pragmas[i].value = value
				return
			}
		}
		c.pragmas = append(c.pragmas, pragma{name: name, value: value})
	}
}

// WithMaxOpenConns caps the connection pool of a file database; the default
// is database/sql's unbounded pool. In-memory databases always use exactly
// one connection. With a cap of 1, a ddd.NoTransaction query made inside
// WithinTx waits for the connection the transaction holds until its context
// ends.
func WithMaxOpenConns(n int) Option {
	return func(c *openConfig) { c.maxOpenConns = n }
}

// Open opens (creating if missing) the database file and applies the
// service defaults: WAL journaling (readers don't block the writer),
// busy_timeout 5s (writers wait instead of failing with SQLITE_BUSY),
// enforced foreign keys, and immediate transactions — WithinTx is always
// a write transaction, and BEGIN IMMEDIATE takes the
// write lock up front, so the deferred read→write upgrade race (the one
// SQLITE_BUSY that ignores busy_timeout) cannot happen. Together these make
// same-machine multi-process access safe. Use ":memory:" for tests.
//
// path is a file name, not a URI: "?", "#" and "%" in it are literal.
func Open(path string) (*Client, error) {
	return OpenWith(path)
}

// OpenWith is Open with extra per-connection pragmas and a pool size.
func OpenWith(path string, opts ...Option) (*Client, error) {
	cfg := openConfig{pragmas: []pragma{
		{"busy_timeout", fmt.Sprint(busyTimeout.Milliseconds())},
		{"journal_mode", "WAL"},
		{"foreign_keys", "1"},
	}}
	for _, opt := range opts {
		opt(&cfg)
	}

	db, err := sql.Open("sqlite", dsn(path, cfg.pragmas))
	if err != nil {
		return nil, fmt.Errorf("sqlite: opening %s: %w", path, err)
	}

	switch {
	case strings.Contains(path, ":memory:"):
		// each pooled connection would get its own private memory database —
		// pin the pool to a single connection
		db.SetMaxOpenConns(1)
	case cfg.maxOpenConns > 0:
		db.SetMaxOpenConns(cfg.maxOpenConns)
	}

	// Two processes opening a new file at once collide on the switch to WAL,
	// which fails with SQLITE_BUSY without waiting for busy_timeout.
	if err := retryBusy(context.Background(), busyTimeout, db.Ping); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: opening %s: %w", path, err)
	}
	return &Client{db: db}, nil
}

// dsn builds the driver's data source name. The driver and SQLite both read
// it as a URI, so the characters that are URI syntax are escaped in path.
func dsn(path string, pragmas []pragma) string {
	escaped := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
	query := "_txlock=immediate"
	for _, p := range pragmas {
		query += "&_pragma=" + url.QueryEscape(p.name+"("+p.value+")")
	}
	return "file:" + escaped + "?" + query
}

// retryBusy calls fn until it stops failing with SQLITE_BUSY, wait has
// passed, or ctx ends, and returns fn's last error.
func retryBusy(ctx context.Context, wait time.Duration, fn func() error) error {
	deadline := time.Now().Add(wait)
	for {
		err := fn()
		if err == nil || !isBusy(err) || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(busyRetryInterval):
		}
	}
}

func isBusy(err error) bool {
	var sqliteErr *msqlite.Error
	// extended result codes (SQLITE_BUSY_SNAPSHOT, ...) keep the primary
	// code in the low byte
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

// MustOpen is Open that panics on error — for use in main().
func MustOpen(path string) *Client {
	return MustOpenWith(path)
}

// MustOpenWith is OpenWith that panics on error — for use in main().
func MustOpenWith(path string, opts ...Option) *Client {
	client, err := OpenWith(path, opts...)
	if err != nil {
		panic(err)
	}
	return client
}

// DB exposes the underlying pool for infra needs. Repositories should use
// Resolve instead.
func (c *Client) DB() *sql.DB { return c.db }

// Ping verifies the database is usable — for health checks.
func (c *Client) Ping(ctx context.Context) error { return c.db.PingContext(ctx) }

// Close closes the database.
func (c *Client) Close() error { return c.db.Close() }
