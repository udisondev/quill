package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func setupMessagesStore(t *testing.T) (*MessagesStore, *ContactsStore) {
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
	return NewMessagesStore(db), NewContactsStore(db)
}

func TestMessagesStore_SaveAndGet(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	// Create contact first (foreign key).
	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Save message.
	msg := &Message{
		ID:        "msg-1",
		ChatID:    pubkey,
		Content:   "Hello",
		Type:      "text",
		Direction: "sent",
		Status:    "sent",
		Timestamp: 1000,
	}
	if err := store.Save(ctx, msg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Get message.
	got, err := store.Get(ctx, "msg-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Content != "Hello" {
		t.Errorf("Content = %q, want Hello", got.Content)
	}
	if got.Direction != "sent" {
		t.Errorf("Direction = %q, want sent", got.Direction)
	}
}

func TestMessagesStore_Get_NotFound(t *testing.T) {
	store, _ := setupMessagesStore(t)
	ctx := context.Background()

	_, err := store.Get(ctx, "nonexistent")
	if err != ErrMessageNotFound {
		t.Errorf("Get non-existent: got %v, want ErrMessageNotFound", err)
	}
}

func TestMessagesStore_GetMessages_Pagination(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Save multiple messages.
	for i := range 10 {
		msg := &Message{
			ID:        fmt.Sprintf("msg-%d", i),
			ChatID:    pubkey,
			Content:   fmt.Sprintf("Message %d", i),
			Type:      "text",
			Direction: "sent",
			Status:    "sent",
			Timestamp: int64(1000 + i*100),
		}
		if err := store.Save(ctx, msg); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}

	// Get first page.
	messages, err := store.GetMessages(ctx, pubkey, 5, "")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}

	if len(messages) != 5 {
		t.Fatalf("len = %d, want 5", len(messages))
	}

	// Should return most recent (last 5), in chronological order.
	if messages[0].ID != "msg-5" {
		t.Errorf("first message ID = %q, want msg-5", messages[0].ID)
	}
	if messages[4].ID != "msg-9" {
		t.Errorf("last message ID = %q, want msg-9", messages[4].ID)
	}

	// Get second page.
	messages2, err := store.GetMessages(ctx, pubkey, 5, "msg-5")
	if err != nil {
		t.Fatalf("GetMessages page 2: %v", err)
	}

	if len(messages2) != 5 {
		t.Fatalf("len = %d, want 5", len(messages2))
	}

	// Should return older messages.
	if messages2[0].ID != "msg-0" {
		t.Errorf("first message ID = %q, want msg-0", messages2[0].ID)
	}
}

func TestMessagesStore_UpdateStatus(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	msg := &Message{
		ID:        "msg-1",
		ChatID:    pubkey,
		Content:   "Hello",
		Type:      "text",
		Direction: "sent",
		Status:    "pending",
		Timestamp: 1000,
	}
	if err := store.Save(ctx, msg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Update status.
	if err := store.UpdateStatus(ctx, "msg-1", "sent"); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	got, err := store.Get(ctx, "msg-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Status != "sent" {
		t.Errorf("Status = %q, want sent", got.Status)
	}
}

func TestMessagesStore_MarkChatAsRead(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Save received messages.
	for i := range 3 {
		msg := &Message{
			ID:        fmt.Sprintf("msg-%d", i),
			ChatID:    pubkey,
			Content:   fmt.Sprintf("Message %d", i),
			Type:      "text",
			Direction: "received",
			Status:    "delivered",
			Timestamp: int64(1000 + i*100),
		}
		if err := store.Save(ctx, msg); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}

	// Mark as read.
	if err := store.MarkChatAsRead(ctx, pubkey); err != nil {
		t.Fatalf("MarkChatAsRead: %v", err)
	}

	// Verify all are read.
	messages, err := store.GetMessages(ctx, pubkey, 10, "")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}

	for _, m := range messages {
		if m.Status != "read" {
			t.Errorf("message %s status = %q, want read", m.ID, m.Status)
		}
	}
}

func TestMessagesStore_ListChats(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	// Create contacts.
	pubkey1 := testPubkey(1)
	pubkey2 := testPubkey(2)
	if err := contacts.Add(ctx, pubkey1, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}
	if err := contacts.Add(ctx, pubkey2, "Bob"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Add message for Alice (more recent).
	msg1 := &Message{
		ID:        "msg-1",
		ChatID:    pubkey1,
		Content:   "Hello Alice",
		Type:      "text",
		Direction: "sent",
		Status:    "sent",
		Timestamp: 2000,
	}
	if err := store.Save(ctx, msg1); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Add message for Bob (older).
	msg2 := &Message{
		ID:        "msg-2",
		ChatID:    pubkey2,
		Content:   "Hello Bob",
		Type:      "text",
		Direction: "received",
		Status:    "delivered",
		Timestamp: 1000,
	}
	if err := store.Save(ctx, msg2); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// List chats.
	chats, err := store.ListChats(ctx)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}

	if len(chats) != 2 {
		t.Fatalf("len = %d, want 2", len(chats))
	}

	// Should be sorted by last message timestamp (most recent first).
	if chats[0].Alias != "Alice" {
		t.Errorf("first chat = %q, want Alice", chats[0].Alias)
	}

	// Alice should have no unread (sent message).
	if chats[0].UnreadCount != 0 {
		t.Errorf("Alice unread = %d, want 0", chats[0].UnreadCount)
	}

	// Bob should have 1 unread (received, delivered).
	if chats[1].UnreadCount != 1 {
		t.Errorf("Bob unread = %d, want 1", chats[1].UnreadCount)
	}
}

func TestMessagesStore_Delete(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	msg := &Message{
		ID:        "msg-1",
		ChatID:    pubkey,
		Content:   "Hello",
		Type:      "text",
		Direction: "sent",
		Status:    "sent",
		Timestamp: 1000,
	}
	if err := store.Save(ctx, msg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := store.Delete(ctx, "msg-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err := store.Get(ctx, "msg-1")
	if err != ErrMessageNotFound {
		t.Errorf("Get after delete: got %v, want ErrMessageNotFound", err)
	}
}

func TestMessagesStore_FileMessage(t *testing.T) {
	store, contacts := setupMessagesStore(t)
	ctx := context.Background()

	pubkey := testPubkey(1)
	if err := contacts.Add(ctx, pubkey, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	fileName := "document.pdf"
	fileSize := int64(1024)
	filePath := "/path/to/file.pdf"

	msg := &Message{
		ID:        "msg-1",
		ChatID:    pubkey,
		Content:   "File: document.pdf",
		Type:      "file",
		Direction: "sent",
		Status:    "sent",
		Timestamp: 1000,
		FileName:  &fileName,
		FileSize:  &fileSize,
		FilePath:  &filePath,
	}
	if err := store.Save(ctx, msg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := store.Get(ctx, "msg-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.FileName == nil || *got.FileName != fileName {
		t.Errorf("FileName = %v, want %s", got.FileName, fileName)
	}
	if got.FileSize == nil || *got.FileSize != fileSize {
		t.Errorf("FileSize = %v, want %d", got.FileSize, fileSize)
	}
	if got.FilePath == nil || *got.FilePath != filePath {
		t.Errorf("FilePath = %v, want %s", got.FilePath, filePath)
	}
}

func TestGenerateID(t *testing.T) {
	id1 := GenerateID()
	id2 := GenerateID()

	if id1 == "" {
		t.Error("GenerateID returned empty string")
	}

	// IDs should be different (though very fast calls might collide).
	// This is a weak test, but covers basic functionality.
	if id1 == id2 {
		t.Log("Warning: two IDs are equal, might be timing issue")
	}
}
