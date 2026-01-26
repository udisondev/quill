package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Check file permissions.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("file permissions = %o, want 0600", perm)
	}
}

func TestOpen_WALMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify WAL mode is enabled.
	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	// Verify foreign_keys is enabled.
	var foreignKeys int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}
}

func TestOpen_CreatesDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "test.db")

	// Directory doesn't exist.
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Fatal("directory should not exist yet")
	}

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify file exists.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database file should exist: %v", err)
	}
}

func TestOpen_MigrationsApplied(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify tables exist.
	tables := []string{"contacts", "contact_requests", "messages", "profile", "ui_settings"}
	for _, table := range tables {
		var name string
		err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name)
		if err != nil {
			t.Errorf("table %q should exist: %v", table, err)
		}
	}
}

func TestOpen_DefaultProfileAndSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify profile default exists.
	var displayName string
	err = db.QueryRow("SELECT display_name FROM profile WHERE id = 1").Scan(&displayName)
	if err != nil {
		t.Errorf("default profile should exist: %v", err)
	}

	// Verify ui_settings default exists.
	var theme string
	err = db.QueryRow("SELECT theme FROM ui_settings WHERE id = 1").Scan(&theme)
	if err != nil {
		t.Errorf("default ui_settings should exist: %v", err)
	}
	if theme != "system" {
		t.Errorf("default theme = %q, want system", theme)
	}
}

func TestOpen_IndexExists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify index exists.
	var name string
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='index' AND name=?",
		"idx_messages_chat_timestamp").Scan(&name)
	if err != nil {
		t.Errorf("index idx_messages_chat_timestamp should exist: %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath: %v", err)
	}

	if path == "" {
		t.Error("DefaultPath returned empty string")
	}

	if !filepath.IsAbs(path) {
		t.Errorf("DefaultPath should return absolute path, got %s", path)
	}

	if filepath.Base(path) != "quill.db" {
		t.Errorf("expected quill.db, got %s", filepath.Base(path))
	}
}

func TestClose_NilDB(t *testing.T) {
	// Should not panic or error.
	if err := Close(nil); err != nil {
		t.Errorf("Close(nil) = %v, want nil", err)
	}
}

func TestContactsTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Insert a contact.
	pubkey := []byte("test-pubkey-32-bytes-long-here!")
	_, err = db.Exec("INSERT INTO contacts (pubkey, alias, created_at, updated_at) VALUES (?, ?, ?, ?)",
		pubkey, "Alice", 1000, 1000)
	if err != nil {
		t.Fatalf("insert contact: %v", err)
	}

	// Read it back.
	var alias string
	err = db.QueryRow("SELECT alias FROM contacts WHERE pubkey = ?", pubkey).Scan(&alias)
	if err != nil {
		t.Fatalf("select contact: %v", err)
	}
	if alias != "Alice" {
		t.Errorf("alias = %q, want Alice", alias)
	}
}

func TestMessagesTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// First create a contact (foreign key).
	pubkey := []byte("test-pubkey-32-bytes-long-here!")
	_, err = db.Exec("INSERT INTO contacts (pubkey, alias, created_at, updated_at) VALUES (?, ?, ?, ?)",
		pubkey, "Alice", 1000, 1000)
	if err != nil {
		t.Fatalf("insert contact: %v", err)
	}

	// Insert a message.
	_, err = db.Exec(`INSERT INTO messages (id, chat_id, content, direction, timestamp)
		VALUES (?, ?, ?, ?, ?)`,
		"msg-1", pubkey, "Hello", "sent", 2000)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}

	// Read it back.
	var content string
	err = db.QueryRow("SELECT content FROM messages WHERE id = ?", "msg-1").Scan(&content)
	if err != nil {
		t.Fatalf("select message: %v", err)
	}
	if content != "Hello" {
		t.Errorf("content = %q, want Hello", content)
	}
}

func TestMessagesTable_ForeignKeyConstraint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Try to insert message without contact (should fail).
	pubkey := []byte("nonexistent-pubkey-32-bytes-xx!")
	_, err = db.Exec(`INSERT INTO messages (id, chat_id, content, direction, timestamp)
		VALUES (?, ?, ?, ?, ?)`,
		"msg-1", pubkey, "Hello", "sent", 2000)
	if err == nil {
		t.Error("expected foreign key constraint error")
	}
}

func TestMessagesTable_CascadeDelete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Create contact.
	pubkey := []byte("test-pubkey-32-bytes-long-here!")
	_, err = db.Exec("INSERT INTO contacts (pubkey, alias, created_at, updated_at) VALUES (?, ?, ?, ?)",
		pubkey, "Alice", 1000, 1000)
	if err != nil {
		t.Fatalf("insert contact: %v", err)
	}

	// Insert message.
	_, err = db.Exec(`INSERT INTO messages (id, chat_id, content, direction, timestamp)
		VALUES (?, ?, ?, ?, ?)`,
		"msg-1", pubkey, "Hello", "sent", 2000)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}

	// Delete contact.
	_, err = db.Exec("DELETE FROM contacts WHERE pubkey = ?", pubkey)
	if err != nil {
		t.Fatalf("delete contact: %v", err)
	}

	// Message should be deleted (CASCADE).
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM messages WHERE id = ?", "msg-1").Scan(&count)
	if err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if count != 0 {
		t.Error("message should be deleted with contact (CASCADE)")
	}
}

func TestContactRequestsTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Insert incoming request.
	pubkey := []byte("test-pubkey-32-bytes-long-here!")
	_, err = db.Exec(`INSERT INTO contact_requests (pubkey, direction, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`,
		pubkey, "incoming", "pending", 1000, 1000)
	if err != nil {
		t.Fatalf("insert request: %v", err)
	}

	// Verify constraint on direction.
	_, err = db.Exec(`INSERT INTO contact_requests (pubkey, direction, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`,
		[]byte("another-pubkey-32-bytes-long-x!"), "invalid", "pending", 1000, 1000)
	if err == nil {
		t.Error("expected check constraint error for invalid direction")
	}
}

func TestUISettingsTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Update settings.
	_, err = db.Exec("UPDATE ui_settings SET theme = ? WHERE id = 1", "dark")
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}

	// Verify constraint on theme.
	_, err = db.Exec("UPDATE ui_settings SET theme = ? WHERE id = 1", "invalid")
	if err == nil {
		t.Error("expected check constraint error for invalid theme")
	}
}

func TestOpen_Idempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	// Open first time.
	db1, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Open second time (should work without errors).
	db2, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer func() {
		if err := db2.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Verify data persists.
	var theme string
	err = db2.QueryRow("SELECT theme FROM ui_settings WHERE id = 1").Scan(&theme)
	if err != nil {
		t.Errorf("select after reopen: %v", err)
	}
}

func TestOpen_MaxOpenConns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	db, err := Open(Config{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	stats := db.Stats()
	if stats.MaxOpenConnections != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", stats.MaxOpenConnections)
	}
}

