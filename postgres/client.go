// Package postgres connects a service to PostgreSQL: a pool of connections
// (pgx), transactions that the business code can ask for without knowing the
// database, and migrations.
//
// [Client.WithinTx] runs a function in a transaction and gives it a token,
// a [ddd.Transaction]. The function passes the token on to whatever stores data,
// and there [Client.Resolve] turns it into something that runs SQL: the
// transaction of the token, or the pool for [ddd.NoTransaction]. So the code
// that decides what belongs in one transaction imports only package ddd.
//
// Use it for a service with its own database. It builds no queries and maps no
// rows: [Querier] fits sqlc and scany, which do. Package sqlite works
// the same way for a database in a file.
//
// A Client may be used from several goroutines, a transaction's token from one
// at a time. Make it with [Connect]; the zero Client doesn't work. Errors wrap
// those of pgx, so [errors.As] finds a *pgconn.PgError. WithinTx returns the
// function's own error unchanged.
//
// The module is at v0: a minor version may change this API.
package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Client wraps a pgx connection pool. It is the production implementation of
// ddd.TxManager — use it as one in main:
//
//	db := postgres.MustConnect(ctx, cfg.DatabaseURL)
//	var txManager ddd.TxManager = db
type Client struct {
	pool *pgxpool.Pool
}

// Connect parses the URL, creates a pool, and verifies the connection.
// Pool settings are passed as URL query parameters, e.g.
// postgres://user:pass@host:5432/db?pool_max_conns=10
func Connect(ctx context.Context, url string) (*Client, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("postgres: parsing config: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: creating pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}

	return &Client{pool: pool}, nil
}

// MustConnect is Connect that panics on error — for use in main().
func MustConnect(ctx context.Context, url string) *Client {
	client, err := Connect(ctx, url)
	if err != nil {
		panic(err)
	}
	return client
}

// Pool exposes the underlying pool for infra needs (migrations, health
// checks, LISTEN/NOTIFY). Repositories should use Resolve instead.
func (c *Client) Pool() *pgxpool.Pool { return c.pool }

// Ping verifies the connection — for health checks.
func (c *Client) Ping(ctx context.Context) error { return c.pool.Ping(ctx) }

// Close closes the pool, blocking until all acquired connections are
// released.
func (c *Client) Close() { c.pool.Close() }
