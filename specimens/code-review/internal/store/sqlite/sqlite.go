// Package sqlite provides the single-file durable authority for PR review runs, hunk digests,
// review threads, and append-only audit events.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	// Register the pure-Go SQLite database/sql driver.
	_ "modernc.org/sqlite"
)

const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

var schema = []string{
	`CREATE TABLE IF NOT EXISTS review_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		scope_key TEXT NOT NULL,
		repo TEXT NOT NULL,
		pr_number INTEGER NOT NULL,
		base_sha TEXT NOT NULL,
		head_sha TEXT NOT NULL,
		status TEXT NOT NULL,
		gate TEXT NOT NULL,
		gate_reason TEXT NOT NULL,
		report_json TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_review_runs_repo_pr ON review_runs (repo, pr_number, id DESC)`,
	`CREATE TABLE IF NOT EXISTS reviewed_hunks (
		scope_key TEXT NOT NULL,
		repo TEXT NOT NULL,
		pr_number INTEGER NOT NULL,
		path TEXT NOT NULL,
		digest TEXT NOT NULL,
		head_sha TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (scope_key, repo, pr_number, path, digest)
	)`,
	`CREATE TABLE IF NOT EXISTS review_threads (
		thread_id TEXT PRIMARY KEY,
		scope_key TEXT NOT NULL,
		repo TEXT NOT NULL,
		pr_number INTEGER NOT NULL,
		path TEXT NOT NULL,
		line INTEGER NOT NULL,
		side TEXT NOT NULL,
		rule_key TEXT NOT NULL,
		title TEXT NOT NULL,
		severity TEXT NOT NULL,
		category TEXT NOT NULL,
		status TEXT NOT NULL,
		opened_by_sha TEXT NOT NULL,
		resolved_by_sha TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		resolved_at TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_review_threads_scope ON review_threads (scope_key, repo, pr_number, status)`,
	`CREATE TABLE IF NOT EXISTS audit_events (
		sequence INTEGER PRIMARY KEY AUTOINCREMENT,
		kind TEXT NOT NULL,
		actor TEXT NOT NULL,
		repo TEXT NOT NULL,
		pr_number INTEGER NOT NULL,
		head_sha TEXT NOT NULL,
		detail TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
}

// Store persists code-review state and audit events in SQLite.
type Store struct {
	db *sql.DB
}

// Open prepares a SQLite authority at path with WAL mode and schema migrations.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("sqlite path is required")
	}
	if err := secureDatabaseFile(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open review sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.prepare(context.Background()); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return store, nil
}

func secureDatabaseFile(path string) error {
	// #nosec G304 -- database path comes from operator process configuration.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("create review sqlite file: %w", err)
	}
	modeErr := file.Chmod(0o600)
	closeErr := file.Close()
	if err := errors.Join(modeErr, closeErr); err != nil {
		return fmt.Errorf("secure review sqlite file: %w", err)
	}
	return nil
}

// Close releases the SQLite database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) prepare(ctx context.Context) error {
	pragmas := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = FULL`,
		`PRAGMA busy_timeout = 5000`,
	}
	for _, stmt := range pragmas {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply sqlite pragma: %w", err)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	defer tx.Rollback()
	for _, stmt := range schema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply review schema: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit review schema: %w", err)
	}
	return nil
}
