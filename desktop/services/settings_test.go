package services

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quill-im/quill/client"
	"github.com/quill-im/quill/desktop/storage"
)

// mockAccessStore implements client.AccessStore for testing.
type mockAccessStore struct {
	mode      client.AccessMode
	blacklist map[client.Pubkey]bool
	whitelist map[client.Pubkey]bool
}

func newMockAccessStore() *mockAccessStore {
	return &mockAccessStore{
		mode:      client.AccessModeOpen,
		blacklist: make(map[client.Pubkey]bool),
		whitelist: make(map[client.Pubkey]bool),
	}
}

func (m *mockAccessStore) GetMode(ctx context.Context) (client.AccessMode, error) {
	return m.mode, nil
}

func (m *mockAccessStore) SetMode(ctx context.Context, mode client.AccessMode) error {
	m.mode = mode
	return nil
}

func (m *mockAccessStore) IsBlacklisted(ctx context.Context, pubkey client.Pubkey) (bool, error) {
	return m.blacklist[pubkey], nil
}

func (m *mockAccessStore) AddBlacklist(ctx context.Context, pubkey client.Pubkey) error {
	if m.blacklist[pubkey] {
		return client.ErrAlreadyInBlacklist
	}
	m.blacklist[pubkey] = true
	return nil
}

func (m *mockAccessStore) RemoveBlacklist(ctx context.Context, pubkey client.Pubkey) error {
	if !m.blacklist[pubkey] {
		return client.ErrNotInBlacklist
	}
	delete(m.blacklist, pubkey)
	return nil
}

func (m *mockAccessStore) ListBlacklist(ctx context.Context) ([]client.Pubkey, error) {
	var result []client.Pubkey
	for pk := range m.blacklist {
		result = append(result, pk)
	}
	return result, nil
}

func (m *mockAccessStore) IsWhitelisted(ctx context.Context, pubkey client.Pubkey) (bool, error) {
	return m.whitelist[pubkey], nil
}

func (m *mockAccessStore) AddWhitelist(ctx context.Context, pubkey client.Pubkey) error {
	if m.whitelist[pubkey] {
		return client.ErrAlreadyInWhitelist
	}
	m.whitelist[pubkey] = true
	return nil
}

func (m *mockAccessStore) RemoveWhitelist(ctx context.Context, pubkey client.Pubkey) error {
	if !m.whitelist[pubkey] {
		return client.ErrNotInWhitelist
	}
	delete(m.whitelist, pubkey)
	return nil
}

func (m *mockAccessStore) ListWhitelist(ctx context.Context) ([]client.Pubkey, error) {
	var result []client.Pubkey
	for pk := range m.whitelist {
		result = append(result, pk)
	}
	return result, nil
}

func setupSettingsService(t *testing.T) (*SettingsService, *mockAccessStore) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(storage.Config{Path: filepath.Join(dir, "test.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	store := newMockAccessStore()
	ac, err := client.NewAccessController(store)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	return NewSettingsService(db, ac), store
}

func testSettingsHexPubkey(n byte) string {
	pk := make([]byte, 32)
	pk[0] = n
	return hex.EncodeToString(pk)
}

func TestSettingsService_Get_Defaults(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	settings, err := svc.Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if settings.AccessMode != "open" {
		t.Errorf("AccessMode = %q, want open", settings.AccessMode)
	}
	if !settings.Notifications {
		t.Error("Notifications should be true by default")
	}
	if !settings.Sound {
		t.Error("Sound should be true by default")
	}
	if settings.Theme != "system" {
		t.Errorf("Theme = %q, want system", settings.Theme)
	}
}

func TestSettingsService_SetAccessMode(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	tests := []struct {
		mode     string
		expected string
	}{
		{"open", "open"},
		{"whitelist_only", "whitelist_only"},
		{"do_not_disturb", "do_not_disturb"},
		{"open", "open"}, // back to open
	}

	for _, tt := range tests {
		if err := svc.SetAccessMode(ctx, tt.mode); err != nil {
			t.Fatalf("SetAccessMode(%q): %v", tt.mode, err)
		}

		settings, err := svc.Get(ctx)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}

		if settings.AccessMode != tt.expected {
			t.Errorf("AccessMode = %q, want %q", settings.AccessMode, tt.expected)
		}
	}
}

func TestSettingsService_SetAccessMode_Invalid(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	err := svc.SetAccessMode(ctx, "invalid_mode")
	if err == nil {
		t.Error("SetAccessMode with invalid mode should fail")
	}
	if !strings.Contains(err.Error(), "invalid access mode") {
		t.Errorf("error = %v, want 'invalid access mode'", err)
	}
}

func TestSettingsService_SetNotifications(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	// Disable.
	if err := svc.SetNotifications(ctx, false); err != nil {
		t.Fatalf("SetNotifications(false): %v", err)
	}

	settings, err := svc.Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if settings.Notifications {
		t.Error("Notifications should be false")
	}

	// Enable.
	if err := svc.SetNotifications(ctx, true); err != nil {
		t.Fatalf("SetNotifications(true): %v", err)
	}

	settings, err = svc.Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !settings.Notifications {
		t.Error("Notifications should be true")
	}
}

func TestSettingsService_SetSound(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	// Disable.
	if err := svc.SetSound(ctx, false); err != nil {
		t.Fatalf("SetSound(false): %v", err)
	}

	settings, err := svc.Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if settings.Sound {
		t.Error("Sound should be false")
	}

	// Enable.
	if err := svc.SetSound(ctx, true); err != nil {
		t.Fatalf("SetSound(true): %v", err)
	}

	settings, err = svc.Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !settings.Sound {
		t.Error("Sound should be true")
	}
}

func TestSettingsService_SetTheme(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	themes := []string{"light", "dark", "system"}
	for _, theme := range themes {
		if err := svc.SetTheme(ctx, theme); err != nil {
			t.Fatalf("SetTheme(%q): %v", theme, err)
		}

		settings, err := svc.Get(ctx)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}

		if settings.Theme != theme {
			t.Errorf("Theme = %q, want %q", settings.Theme, theme)
		}
	}
}

func TestSettingsService_SetTheme_Invalid(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	err := svc.SetTheme(ctx, "rainbow")
	if err == nil {
		t.Error("SetTheme with invalid theme should fail")
	}
	if !strings.Contains(err.Error(), "invalid theme") {
		t.Errorf("error = %v, want 'invalid theme'", err)
	}
}

func TestSettingsService_Blacklist(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(1)

	// Initially empty.
	list, err := svc.GetBlacklist(ctx)
	if err != nil {
		t.Fatalf("GetBlacklist: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("len = %d, want 0", len(list))
	}

	// Add.
	if err := svc.AddToBlacklist(ctx, pubkey); err != nil {
		t.Fatalf("AddToBlacklist: %v", err)
	}

	list, err = svc.GetBlacklist(ctx)
	if err != nil {
		t.Fatalf("GetBlacklist: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}
	if list[0] != pubkey {
		t.Errorf("blacklist[0] = %q, want %q", list[0], pubkey)
	}

	// Remove.
	if err := svc.RemoveFromBlacklist(ctx, pubkey); err != nil {
		t.Fatalf("RemoveFromBlacklist: %v", err)
	}

	list, err = svc.GetBlacklist(ctx)
	if err != nil {
		t.Fatalf("GetBlacklist: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("len = %d, want 0", len(list))
	}
}

func TestSettingsService_Blacklist_Duplicate(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(1)

	if err := svc.AddToBlacklist(ctx, pubkey); err != nil {
		t.Fatalf("first AddToBlacklist: %v", err)
	}

	err := svc.AddToBlacklist(ctx, pubkey)
	if err == nil {
		t.Error("second AddToBlacklist should fail")
	}
	if !errors.Is(err, client.ErrAlreadyInBlacklist) {
		t.Errorf("error = %v, want ErrAlreadyInBlacklist", err)
	}
}

func TestSettingsService_Blacklist_NotFound(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(99)

	err := svc.RemoveFromBlacklist(ctx, pubkey)
	if err == nil {
		t.Error("RemoveFromBlacklist non-existent should fail")
	}
	if !errors.Is(err, client.ErrNotInBlacklist) {
		t.Errorf("error = %v, want ErrNotInBlacklist", err)
	}
}

func TestSettingsService_Blacklist_InvalidPubkey(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	// Invalid hex.
	err := svc.AddToBlacklist(ctx, "not-hex")
	if err == nil {
		t.Error("AddToBlacklist with invalid hex should fail")
	}

	// Wrong length.
	err = svc.AddToBlacklist(ctx, "0102030405")
	if err == nil {
		t.Error("AddToBlacklist with wrong length should fail")
	}
}

func TestSettingsService_Whitelist(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(1)

	// Initially empty.
	list, err := svc.GetWhitelist(ctx)
	if err != nil {
		t.Fatalf("GetWhitelist: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("len = %d, want 0", len(list))
	}

	// Add.
	if err := svc.AddToWhitelist(ctx, pubkey); err != nil {
		t.Fatalf("AddToWhitelist: %v", err)
	}

	list, err = svc.GetWhitelist(ctx)
	if err != nil {
		t.Fatalf("GetWhitelist: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}
	if list[0] != pubkey {
		t.Errorf("whitelist[0] = %q, want %q", list[0], pubkey)
	}

	// Remove.
	if err := svc.RemoveFromWhitelist(ctx, pubkey); err != nil {
		t.Fatalf("RemoveFromWhitelist: %v", err)
	}

	list, err = svc.GetWhitelist(ctx)
	if err != nil {
		t.Fatalf("GetWhitelist: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("len = %d, want 0", len(list))
	}
}

func TestSettingsService_Whitelist_Duplicate(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(1)

	if err := svc.AddToWhitelist(ctx, pubkey); err != nil {
		t.Fatalf("first AddToWhitelist: %v", err)
	}

	err := svc.AddToWhitelist(ctx, pubkey)
	if err == nil {
		t.Error("second AddToWhitelist should fail")
	}
	if !errors.Is(err, client.ErrAlreadyInWhitelist) {
		t.Errorf("error = %v, want ErrAlreadyInWhitelist", err)
	}
}

func TestSettingsService_Whitelist_NotFound(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()
	pubkey := testSettingsHexPubkey(99)

	err := svc.RemoveFromWhitelist(ctx, pubkey)
	if err == nil {
		t.Error("RemoveFromWhitelist non-existent should fail")
	}
	if !errors.Is(err, client.ErrNotInWhitelist) {
		t.Errorf("error = %v, want ErrNotInWhitelist", err)
	}
}

func TestSettingsService_Whitelist_InvalidPubkey(t *testing.T) {
	svc, _ := setupSettingsService(t)
	ctx := context.Background()

	// Invalid hex.
	err := svc.AddToWhitelist(ctx, "not-hex")
	if err == nil {
		t.Error("AddToWhitelist with invalid hex should fail")
	}

	// Wrong length.
	err = svc.AddToWhitelist(ctx, "0102030405")
	if err == nil {
		t.Error("AddToWhitelist with wrong length should fail")
	}
}
