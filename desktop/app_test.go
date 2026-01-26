package desktop

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestNewApp(t *testing.T) {
	app := NewApp(DefaultConfig())
	if app == nil {
		t.Fatal("NewApp returned nil")
	}
}

func TestApp_OnStartup_OnShutdown(t *testing.T) {
	dir := t.TempDir()

	config := Config{
		KeyPath: filepath.Join(dir, "identity.key"),
		DBPath:  filepath.Join(dir, "quill.db"),
		Nodes:   nil, // offline mode
	}

	app := NewApp(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start.
	if err := app.OnStartup(ctx); err != nil {
		t.Fatalf("OnStartup: %v", err)
	}

	if !app.IsStarted() {
		t.Error("expected IsStarted() = true after OnStartup")
	}

	// Verify DB is accessible.
	if app.DB() == nil {
		t.Error("DB() should not be nil after startup")
	}

	// Verify pubkey is available.
	pubkey, err := app.Pubkey()
	if err != nil {
		t.Errorf("Pubkey: %v", err)
	}
	if len(pubkey) == 0 {
		t.Error("pubkey should not be empty")
	}

	// In offline mode, client should be nil.
	if app.Client() != nil {
		t.Error("Client() should be nil in offline mode")
	}

	// Shutdown.
	if err := app.OnShutdown(ctx); err != nil {
		t.Errorf("OnShutdown: %v", err)
	}

	if app.IsStarted() {
		t.Error("expected IsStarted() = false after OnShutdown")
	}
}

func TestApp_OnStartup_Idempotent(t *testing.T) {
	dir := t.TempDir()

	config := Config{
		KeyPath: filepath.Join(dir, "identity.key"),
		DBPath:  filepath.Join(dir, "quill.db"),
		Nodes:   nil,
	}

	app := NewApp(config)

	ctx := context.Background()

	// First startup.
	if err := app.OnStartup(ctx); err != nil {
		t.Fatalf("first OnStartup: %v", err)
	}
	defer func() {
		if err := app.OnShutdown(ctx); err != nil {
			t.Errorf("OnShutdown: %v", err)
		}
	}()

	// Second startup should fail.
	if err := app.OnStartup(ctx); err == nil {
		t.Error("second OnStartup should fail")
	}
}

func TestApp_OnShutdown_BeforeStartup(t *testing.T) {
	app := NewApp(DefaultConfig())

	// Shutdown before startup should be no-op.
	if err := app.OnShutdown(context.Background()); err != nil {
		t.Errorf("OnShutdown before startup: %v", err)
	}
}

func TestApp_Pubkey_BeforeStartup(t *testing.T) {
	app := NewApp(DefaultConfig())

	_, err := app.Pubkey()
	if err == nil {
		t.Error("Pubkey() should fail before startup")
	}
}

func TestApp_PersistentKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "identity.key")
	dbPath := filepath.Join(dir, "quill.db")

	config := Config{
		KeyPath: keyPath,
		DBPath:  dbPath,
		Nodes:   nil,
	}

	ctx := context.Background()

	// First run.
	app1 := NewApp(config)
	if err := app1.OnStartup(ctx); err != nil {
		t.Fatalf("first OnStartup: %v", err)
	}

	pubkey1, err := app1.Pubkey()
	if err != nil {
		t.Fatalf("first Pubkey: %v", err)
	}

	if err := app1.OnShutdown(ctx); err != nil {
		t.Fatalf("first OnShutdown: %v", err)
	}

	// Second run — should load same key.
	app2 := NewApp(config)
	if err := app2.OnStartup(ctx); err != nil {
		t.Fatalf("second OnStartup: %v", err)
	}
	defer func() {
		if err := app2.OnShutdown(ctx); err != nil {
			t.Errorf("OnShutdown: %v", err)
		}
	}()

	pubkey2, err := app2.Pubkey()
	if err != nil {
		t.Fatalf("second Pubkey: %v", err)
	}

	if !pubkey1.Equal(pubkey2) {
		t.Error("pubkey should persist across restarts")
	}
}

func TestApp_EncryptedKey(t *testing.T) {
	dir := t.TempDir()

	config := Config{
		KeyPath:       filepath.Join(dir, "identity.key"),
		KeyPassphrase: "test-passphrase",
		DBPath:        filepath.Join(dir, "quill.db"),
		Nodes:         nil,
	}

	app := NewApp(config)
	ctx := context.Background()

	if err := app.OnStartup(ctx); err != nil {
		t.Fatalf("OnStartup: %v", err)
	}
	defer func() {
		if err := app.OnShutdown(ctx); err != nil {
			t.Errorf("OnShutdown: %v", err)
		}
	}()

	if !app.IsStarted() {
		t.Error("app should be started")
	}

	// Verify pubkey works.
	pubkey, err := app.Pubkey()
	if err != nil {
		t.Errorf("Pubkey: %v", err)
	}
	if len(pubkey) == 0 {
		t.Error("pubkey should not be empty")
	}
}

func TestApp_WrongPassphrase(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "identity.key")
	dbPath := filepath.Join(dir, "quill.db")

	ctx := context.Background()

	// Create key with passphrase.
	config1 := Config{
		KeyPath:       keyPath,
		KeyPassphrase: "correct-passphrase",
		DBPath:        dbPath,
		Nodes:         nil,
	}

	app1 := NewApp(config1)
	if err := app1.OnStartup(ctx); err != nil {
		t.Fatalf("OnStartup with correct passphrase: %v", err)
	}
	if err := app1.OnShutdown(ctx); err != nil {
		t.Fatalf("OnShutdown: %v", err)
	}

	// Try to load with wrong passphrase.
	config2 := Config{
		KeyPath:       keyPath,
		KeyPassphrase: "wrong-passphrase",
		DBPath:        dbPath,
		Nodes:         nil,
	}

	app2 := NewApp(config2)
	if err := app2.OnStartup(ctx); err == nil {
		t.Error("OnStartup with wrong passphrase should fail")
		if shutdownErr := app2.OnShutdown(ctx); shutdownErr != nil {
			t.Errorf("OnShutdown: %v", shutdownErr)
		}
	}
}
