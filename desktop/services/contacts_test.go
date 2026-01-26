package services

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quill-im/quill/desktop/storage"
)

func setupContactsService(t *testing.T) *ContactsService {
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

	store := storage.NewContactsStore(db)
	ownPubkey := make([]byte, 32)
	ownPubkey[0] = 0xFF
	return NewContactsService(store, ownPubkey)
}

func testHexPubkey(n byte) string {
	pk := make([]byte, 32)
	pk[0] = n
	return hex.EncodeToString(pk)
}

func TestContactsService_AddAndList(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()

	// Add contacts.
	if err := svc.Add(ctx, testHexPubkey(1), "Alice"); err != nil {
		t.Fatalf("Add Alice: %v", err)
	}
	if err := svc.Add(ctx, testHexPubkey(2), "Bob"); err != nil {
		t.Fatalf("Add Bob: %v", err)
	}

	// List.
	contacts, err := svc.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(contacts) != 2 {
		t.Fatalf("len = %d, want 2", len(contacts))
	}

	// Sorted by alias.
	if contacts[0].Alias != "Alice" {
		t.Errorf("contacts[0].Alias = %q, want Alice", contacts[0].Alias)
	}
	if contacts[1].Alias != "Bob" {
		t.Errorf("contacts[1].Alias = %q, want Bob", contacts[1].Alias)
	}
}

func TestContactsService_Add_InvalidPubkey(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()

	// Invalid hex.
	err := svc.Add(ctx, "not-hex", "Test")
	if err == nil {
		t.Error("Add with invalid hex should fail")
	}

	// Wrong length.
	err = svc.Add(ctx, "0102030405", "Test")
	if err == nil {
		t.Error("Add with wrong length should fail")
	}
}

func TestContactsService_Add_Duplicate(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	if err := svc.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("first Add: %v", err)
	}

	err := svc.Add(ctx, pubkey, "Alice2")
	if err == nil {
		t.Error("second Add should fail")
	}
	if !errors.Is(err, storage.ErrContactAlreadyExists) {
		t.Errorf("error = %v, want ErrContactAlreadyExists", err)
	}
}

func TestContactsService_Get(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	if err := svc.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	c, err := svc.Get(ctx, pubkey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if c.Alias != "Alice" {
		t.Errorf("Alias = %q, want Alice", c.Alias)
	}
	if c.Pubkey != pubkey {
		t.Errorf("Pubkey = %q, want %q", c.Pubkey, pubkey)
	}
}

func TestContactsService_Get_NotFound(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()

	_, err := svc.Get(ctx, testHexPubkey(99))
	if err == nil {
		t.Error("Get non-existent should fail")
	}
	if !errors.Is(err, storage.ErrContactNotFound) {
		t.Errorf("error = %v, want ErrContactNotFound", err)
	}
}

func TestContactsService_UpdateAlias(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	if err := svc.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := svc.UpdateAlias(ctx, pubkey, "Alicia"); err != nil {
		t.Fatalf("UpdateAlias: %v", err)
	}

	c, err := svc.Get(ctx, pubkey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if c.Alias != "Alicia" {
		t.Errorf("Alias = %q, want Alicia", c.Alias)
	}
}

func TestContactsService_Delete(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	if err := svc.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := svc.Delete(ctx, pubkey); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	exists, err := svc.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if exists {
		t.Error("should not exist after delete")
	}
}

func TestContactsService_Exists(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	exists, err := svc.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if exists {
		t.Error("should not exist initially")
	}

	if err := svc.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	exists, err = svc.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if !exists {
		t.Error("should exist after Add")
	}
}

func TestContactsService_GenerateQRData(t *testing.T) {
	svc := setupContactsService(t)

	data, err := svc.GenerateQRData()
	if err != nil {
		t.Fatalf("GenerateQRData: %v", err)
	}

	if !strings.HasPrefix(data, "quill:") {
		t.Errorf("QR data should start with 'quill:', got %q", data)
	}
}

func TestContactsService_ParseQRData(t *testing.T) {
	svc := setupContactsService(t)

	// Generate QR data.
	data, err := svc.GenerateQRData()
	if err != nil {
		t.Fatalf("GenerateQRData: %v", err)
	}

	// Parse it back.
	pubkey, err := svc.ParseQRData(data)
	if err != nil {
		t.Fatalf("ParseQRData: %v", err)
	}

	// Should match the service's own pubkey (0xFF followed by zeros).
	expected := make([]byte, 32)
	expected[0] = 0xFF
	if pubkey != hex.EncodeToString(expected) {
		t.Errorf("parsed pubkey = %q, want %q", pubkey, hex.EncodeToString(expected))
	}
}

func TestContactsService_ParseQRData_Invalid(t *testing.T) {
	svc := setupContactsService(t)

	tests := []struct {
		name string
		data string
	}{
		{"no prefix", "abc123"},
		{"wrong prefix", "other:abc123"},
		{"invalid base64", "quill:not-valid-base64!!!"},
		{"wrong length", "quill:AQID"}, // 3 bytes
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.ParseQRData(tt.data)
			if err == nil {
				t.Errorf("ParseQRData(%q) should fail", tt.data)
			}
		})
	}
}

func TestContactsService_RequestFlow(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	// Add a request (normally done by event handler).
	pubkeyBytes, _ := hex.DecodeString(pubkey)
	if err := svc.AddRequest(ctx, pubkeyBytes, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	// List pending requests.
	requests, err := svc.GetPendingRequests(ctx)
	if err != nil {
		t.Fatalf("GetPendingRequests: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("len = %d, want 1", len(requests))
	}
	if requests[0].Pubkey != pubkey {
		t.Errorf("request pubkey = %q, want %q", requests[0].Pubkey, pubkey)
	}

	// Accept request.
	if err := svc.AcceptRequest(ctx, pubkey); err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}

	// Should create contact.
	exists, err := svc.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if !exists {
		t.Error("contact should exist after accepting request")
	}

	// Pending list should be empty.
	requests, err = svc.GetPendingRequests(ctx)
	if err != nil {
		t.Fatalf("GetPendingRequests: %v", err)
	}
	if len(requests) != 0 {
		t.Errorf("pending count = %d, want 0", len(requests))
	}
}

func TestContactsService_RejectRequest(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	// Add a request.
	pubkeyBytes, _ := hex.DecodeString(pubkey)
	if err := svc.AddRequest(ctx, pubkeyBytes, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	// Reject request.
	if err := svc.RejectRequest(ctx, pubkey); err != nil {
		t.Fatalf("RejectRequest: %v", err)
	}

	// Should NOT create contact.
	exists, err := svc.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if exists {
		t.Error("contact should not exist after rejecting request")
	}

	// Pending list should be empty.
	requests, err := svc.GetPendingRequests(ctx)
	if err != nil {
		t.Fatalf("GetPendingRequests: %v", err)
	}
	if len(requests) != 0 {
		t.Errorf("pending count = %d, want 0", len(requests))
	}
}

func TestContactsService_AcceptRequest_NotPending(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()
	pubkey := testHexPubkey(1)

	// Add and accept request first.
	pubkeyBytes, _ := hex.DecodeString(pubkey)
	if err := svc.AddRequest(ctx, pubkeyBytes, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}
	if err := svc.AcceptRequest(ctx, pubkey); err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}

	// Try to accept again.
	err := svc.AcceptRequest(ctx, pubkey)
	if err == nil {
		t.Error("AcceptRequest on already accepted should fail")
	}
	if !errors.Is(err, storage.ErrInvalidRequestStatus) {
		t.Errorf("error = %v, want ErrInvalidRequestStatus", err)
	}
}

func TestContactsService_NoPubkey(t *testing.T) {
	svc := NewContactsService(nil, nil)

	_, err := svc.GenerateQRData()
	if err == nil {
		t.Error("GenerateQRData without pubkey should fail")
	}
}

func TestContactsService_AddRequest_InvalidPubkey(t *testing.T) {
	svc := setupContactsService(t)
	ctx := context.Background()

	// Wrong length pubkey.
	shortPubkey := []byte{1, 2, 3}
	err := svc.AddRequest(ctx, shortPubkey, "incoming")
	if err == nil {
		t.Error("AddRequest with wrong length should fail")
	}
	if !strings.Contains(err.Error(), "32 bytes") {
		t.Errorf("error = %v, want '32 bytes'", err)
	}
}
