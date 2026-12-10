package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"time"
)

// migrateLockWait is how long a migrator waits for the write lock while
// another process runs a migration.
const migrateLockWait = time.Minute

// Migrate applies all *.sql files from fsys in lexicographic order, once
// each, recording applied versions in schema_migrations — the postgres
// runner's twin. Each file runs in its own write transaction, and the
// transaction checks the version again before running the script, so
// processes that start at the same time apply each file once: the write
// lock does the job of the postgres runner's advisory lock. Up-only by
// design.
//
//	//go:embed migrations/*.sql
//	var migrationsFS embed.FS
//
//	sub, _ := fs.Sub(migrationsFS, "migrations")
//	err := db.Migrate(ctx, sub)
func (c *Client) Migrate(ctx context.Context, fsys fs.FS) error {
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return fmt.Errorf("sqlite: listing migrations: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("sqlite: no *.sql migrations found — wrong fs.Sub path?")
	}
	sort.Strings(files)

	if err := retryBusy(ctx, migrateLockWait, func() error {
		_, err := c.db.ExecContext(ctx,
			`CREATE TABLE IF NOT EXISTS schema_migrations (
				version    text PRIMARY KEY,
				applied_at text NOT NULL DEFAULT (datetime('now'))
			)`)
		return err
	}); err != nil {
		return fmt.Errorf("sqlite: creating schema_migrations: %w", err)
	}

	applied := map[string]bool{}
	rows, err := c.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("sqlite: reading applied migrations: %w", err)
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return fmt.Errorf("sqlite: reading applied migrations: %w", err)
		}
		applied[v] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: reading applied migrations: %w", err)
	}

	for _, name := range files {
		if applied[name] {
			continue
		}
		script, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("sqlite: reading migration %s: %w", name, err)
		}

		if err := c.applyMigration(ctx, name, string(script)); err != nil {
			return err
		}
	}
	return nil
}

// applyMigration runs one file and records its version in one write
// transaction. Another process may have applied the file since the applied
// set was read, so the version is checked again under the write lock.
func (c *Client) applyMigration(ctx context.Context, name, script string) error {
	var tx *sql.Tx
	if err := retryBusy(ctx, migrateLockWait, func() (err error) {
		tx, err = c.db.BeginTx(ctx, nil)
		return err
	}); err != nil {
		return fmt.Errorf("sqlite: migration %s: begin: %w", name, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	var recorded int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM schema_migrations WHERE version = $1`, name).Scan(&recorded); err != nil {
		return fmt.Errorf("sqlite: migration %s: checking version: %w", name, err)
	}
	if recorded > 0 {
		return nil
	}

	if _, err := tx.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("sqlite: migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, name); err != nil {
		return fmt.Errorf("sqlite: migration %s: recording version: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: migration %s: commit: %w", name, err)
	}
	return nil
}
