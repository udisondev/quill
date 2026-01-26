package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func setupContactsStore(t *testing.T) *ContactsStore {
	t.Helper()
	dir := t.TempDir()
	db, err := Open(Config{Path: filepath.Join(dir, "test.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return NewContactsStore(db)
}

func testPubkey(n byte) []byte {
	pk := make([]byte, 32)
	pk[0] = n
	return pk
}

func TestContactsStore_AddAndGet(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	// Add contact.
	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Get contact.
	c, err := store.Get(ctx, pubkey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if c.Alias != "Alice" {
		t.Errorf("Alias = %q, want Alice", c.Alias)
	}
	if c.LastSeen != nil {
		t.Error("LastSeen should be nil for new contact")
	}
}

func TestContactsStore_Add_Duplicate(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("first Add: %v", err)
	}

	err := store.Add(ctx, pubkey, "Alice2")
	if err != ErrContactAlreadyExists {
		t.Errorf("second Add: got %v, want ErrContactAlreadyExists", err)
	}
}

func TestContactsStore_Get_NotFound(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	_, err := store.Get(ctx, testPubkey(99))
	if err != ErrContactNotFound {
		t.Errorf("Get non-existent: got %v, want ErrContactNotFound", err)
	}
}

func TestContactsStore_List(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	// Add contacts in reverse order.
	if err := store.Add(ctx, testPubkey(1), "Zoe"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := store.Add(ctx, testPubkey(2), "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := store.Add(ctx, testPubkey(3), "Bob"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	contacts, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(contacts) != 3 {
		t.Fatalf("len = %d, want 3", len(contacts))
	}

	// Should be sorted by alias.
	expected := []string{"Alice", "Bob", "Zoe"}
	for i, c := range contacts {
		if c.Alias != expected[i] {
			t.Errorf("contacts[%d].Alias = %q, want %q", i, c.Alias, expected[i])
		}
	}
}

func TestContactsStore_UpdateAlias(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := store.UpdateAlias(ctx, pubkey, "Alicia"); err != nil {
		t.Fatalf("UpdateAlias: %v", err)
	}

	c, err := store.Get(ctx, pubkey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if c.Alias != "Alicia" {
		t.Errorf("Alias = %q, want Alicia", c.Alias)
	}
}

func TestContactsStore_UpdateAlias_NotFound(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	err := store.UpdateAlias(ctx, testPubkey(99), "Name")
	if err != ErrContactNotFound {
		t.Errorf("UpdateAlias non-existent: got %v, want ErrContactNotFound", err)
	}
}

func TestContactsStore_UpdateLastSeen(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	lastSeen := int64(1234567890)
	if err := store.UpdateLastSeen(ctx, pubkey, lastSeen); err != nil {
		t.Fatalf("UpdateLastSeen: %v", err)
	}

	c, err := store.Get(ctx, pubkey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if c.LastSeen == nil || *c.LastSeen != lastSeen {
		t.Errorf("LastSeen = %v, want %d", c.LastSeen, lastSeen)
	}
}

func TestContactsStore_Delete(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := store.Delete(ctx, pubkey); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err := store.Get(ctx, pubkey)
	if err != ErrContactNotFound {
		t.Errorf("Get after delete: got %v, want ErrContactNotFound", err)
	}
}

func TestContactsStore_Delete_NotFound(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	err := store.Delete(ctx, testPubkey(99))
	if err != ErrContactNotFound {
		t.Errorf("Delete non-existent: got %v, want ErrContactNotFound", err)
	}
}

func TestContactsStore_Exists(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	exists, err := store.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if exists {
		t.Error("should not exist before Add")
	}

	if err := store.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	exists, err = store.Exists(ctx, pubkey)
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if !exists {
		t.Error("should exist after Add")
	}
}

// --- Contact Requests ---

func TestContactsStore_AddAndGetRequest(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.AddRequest(ctx, pubkey, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	r, err := store.GetRequest(ctx, pubkey)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}

	if r.Direction != "incoming" {
		t.Errorf("Direction = %q, want incoming", r.Direction)
	}
	if r.Status != "pending" {
		t.Errorf("Status = %q, want pending", r.Status)
	}
}

func TestContactsStore_AddRequest_InvalidDirection(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	err := store.AddRequest(ctx, testPubkey(1), "invalid")
	if err == nil {
		t.Error("AddRequest with invalid direction should fail")
	}
}

func TestContactsStore_AddRequest_Duplicate(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.AddRequest(ctx, pubkey, "incoming"); err != nil {
		t.Fatalf("first AddRequest: %v", err)
	}

	err := store.AddRequest(ctx, pubkey, "outgoing")
	if err != ErrRequestAlreadyExists {
		t.Errorf("second AddRequest: got %v, want ErrRequestAlreadyExists", err)
	}
}

func TestContactsStore_ListPendingRequests(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()

	// Add requests.
	if err := store.AddRequest(ctx, testPubkey(1), "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}
	if err := store.AddRequest(ctx, testPubkey(2), "outgoing"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	requests, err := store.ListPendingRequests(ctx)
	if err != nil {
		t.Fatalf("ListPendingRequests: %v", err)
	}

	if len(requests) != 2 {
		t.Fatalf("len = %d, want 2", len(requests))
	}
}

func TestContactsStore_UpdateRequestStatus(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.AddRequest(ctx, pubkey, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	if err := store.UpdateRequestStatus(ctx, pubkey, "accepted"); err != nil {
		t.Fatalf("UpdateRequestStatus: %v", err)
	}

	r, err := store.GetRequest(ctx, pubkey)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}

	if r.Status != "accepted" {
		t.Errorf("Status = %q, want accepted", r.Status)
	}

	// After accepting, it should not be in pending list.
	pending, err := store.ListPendingRequests(ctx)
	if err != nil {
		t.Fatalf("ListPendingRequests: %v", err)
	}
	if len(pending) != 0 {
		t.Errorf("pending count = %d, want 0", len(pending))
	}
}

func TestContactsStore_UpdateRequestStatus_Invalid(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.AddRequest(ctx, pubkey, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	err := store.UpdateRequestStatus(ctx, pubkey, "invalid")
	if err == nil {
		t.Error("UpdateRequestStatus with invalid status should fail")
	}
}

func TestContactsStore_DeleteRequest(t *testing.T) {
	store := setupContactsStore(t)
	ctx := context.Background()
	pubkey := testPubkey(1)

	if err := store.AddRequest(ctx, pubkey, "incoming"); err != nil {
		t.Fatalf("AddRequest: %v", err)
	}

	if err := store.DeleteRequest(ctx, pubkey); err != nil {
		t.Fatalf("DeleteRequest: %v", err)
	}

	_, err := store.GetRequest(ctx, pubkey)
	if err != ErrRequestNotFound {
		t.Errorf("GetRequest after delete: got %v, want ErrRequestNotFound", err)
	}
}
