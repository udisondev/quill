// Package storage provides database setup and management for the desktop application.
package storage

import (
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // SQLite driver (pure Go, no CGO)
)

//go:embed migrations/*.sql
var migrations embed.FS

// Config contains database configuration options.
type Config struct {
	// Path to the SQLite database file.
	// If empty, DefaultPath() is used.
	Path string
}

// DefaultPath returns the default database path (~/.quill/quill.db).
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home directory: %w", err)
	}
	return filepath.Join(home, ".quill", "quill.db"), nil
}

// Open opens the SQLite database with desktop-optimized settings.
// It creates the database file and parent directories if they don't exist.
// Runs migrations automatically.
func Open(cfg Config) (*sql.DB, error) {
	path := cfg.Path
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}

	// Ensure parent directory exists with restrictive permissions.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	// Build DSN with WAL mode and other optimizations.
	// WAL mode provides better concurrency and crash recovery.
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", path)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// SQLite single connection is recommended for modernc.org/sqlite
	// to avoid "database is locked" errors.
	db.SetMaxOpenConns(1)

	// Verify connection.
	if err := db.Ping(); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("ping failed: %w (close error: %v)", err, closeErr)
		}
		return nil, fmt.Errorf("ping database: %w", err)
	}

	// Set file permissions to 0600 (owner read/write only).
	// This must happen after the file is created by Open.
	if err := os.Chmod(path, 0600); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("chmod failed: %w (close error: %v)", err, closeErr)
		}
		return nil, fmt.Errorf("set database permissions: %w", err)
	}

	// Run migrations.
	if err := runMigrations(db); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, fmt.Errorf("migrations failed: %w (close error: %v)", err, closeErr)
		}
		return nil, err
	}

	return db, nil
}

// runMigrations applies all pending migrations using embedded SQL files.
func runMigrations(db *sql.DB) error {
	goose.SetBaseFS(migrations)

	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}

	if err := goose.Up(db, "migrations"); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	return nil
}

// Close closes the database connection.
// This is a convenience wrapper that can be extended later.
func Close(db *sql.DB) error {
	if db == nil {
		return nil
	}
	return db.Close()
}
