package services

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quill-im/quill/desktop/storage"
	"github.com/quill-im/quill/pkg/protocol"
)

type mockSender struct {
	sent   []sentMessage
	err    error
	called bool
}

type sentMessage struct {
	pubkey protocol.Pubkey
	data   []byte
}

func (m *mockSender) Send(pubkey protocol.Pubkey, data []byte) error {
	m.called = true
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentMessage{pubkey: pubkey, data: data})
	return nil
}

func setupMessagesService(t *testing.T) (*MessagesService, *storage.ContactsStore, *mockSender) {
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

	messages := storage.NewMessagesStore(db)
	contacts := storage.NewContactsStore(db)
	sender := &mockSender{}

	return NewMessagesService(messages, contacts, sender), contacts, sender
}

func testHexPubkey32(n byte) string {
	pk := make([]byte, 32)
	pk[0] = n
	return hex.EncodeToString(pk)
}

func TestMessagesService_ListChats(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	// Create contacts.
	pk1, _ := hex.DecodeString(testHexPubkey32(1))
	pk2, _ := hex.DecodeString(testHexPubkey32(2))
	if err := contacts.Add(ctx, pk1, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}
	if err := contacts.Add(ctx, pk2, "Bob"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// List chats (even without messages).
	chats, err := svc.ListChats(ctx)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}

	if len(chats) != 2 {
		t.Fatalf("len = %d, want 2", len(chats))
	}
}

func TestMessagesService_Send(t *testing.T) {
	svc, contacts, sender := setupMessagesService(t)
	ctx := context.Background()

	// Create contact.
	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Send message.
	msg, err := svc.Send(ctx, chatID, "Hello Alice")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if msg.Content != "Hello Alice" {
		t.Errorf("Content = %q, want Hello Alice", msg.Content)
	}
	if msg.Direction != "sent" {
		t.Errorf("Direction = %q, want sent", msg.Direction)
	}
	if msg.Status != "sent" {
		t.Errorf("Status = %q, want sent", msg.Status)
	}

	// Verify sender was called.
	if !sender.called {
		t.Error("sender.Send was not called")
	}
	if len(sender.sent) != 1 {
		t.Errorf("sender.sent len = %d, want 1", len(sender.sent))
	}
}

func TestMessagesService_Send_ContactNotFound(t *testing.T) {
	svc, _, _ := setupMessagesService(t)
	ctx := context.Background()

	_, err := svc.Send(ctx, testHexPubkey32(99), "Hello")
	if err == nil {
		t.Error("Send to non-existent contact should fail")
	}
	if !strings.Contains(err.Error(), "contact not found") {
		t.Errorf("error = %v, want 'contact not found'", err)
	}
}

func TestMessagesService_Send_EmptyContent(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	_, err := svc.Send(ctx, chatID, "")
	if err == nil {
		t.Error("Send empty content should fail")
	}
}

func TestMessagesService_Send_SenderError(t *testing.T) {
	svc, contacts, sender := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Make sender return error.
	sender.err = errors.New("network error")

	_, err := svc.Send(ctx, chatID, "Hello")
	if err == nil {
		t.Error("Send with sender error should fail")
	}
	if !strings.Contains(err.Error(), "network error") {
		t.Errorf("error = %v, want 'network error'", err)
	}
}

func TestMessagesService_GetMessages(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Send messages.
	for i := range 5 {
		_, err := svc.Send(ctx, chatID, "Message "+string(rune('A'+i)))
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
	}

	// Get messages.
	messages, err := svc.GetMessages(ctx, chatID, 10, "")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}

	if len(messages) != 5 {
		t.Fatalf("len = %d, want 5", len(messages))
	}
}

func TestMessagesService_MarkAsRead(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Save received message.
	_, err := svc.SaveReceivedMessage(ctx, pk, "Hello", "text")
	if err != nil {
		t.Fatalf("SaveReceivedMessage: %v", err)
	}

	// Verify unread count.
	chats, err := svc.ListChats(ctx)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if chats[0].UnreadCount != 1 {
		t.Errorf("UnreadCount = %d, want 1", chats[0].UnreadCount)
	}

	// Mark as read.
	if err := svc.MarkAsRead(ctx, chatID); err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}

	// Verify unread count is 0.
	chats, err = svc.ListChats(ctx)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if chats[0].UnreadCount != 0 {
		t.Errorf("UnreadCount after read = %d, want 0", chats[0].UnreadCount)
	}
}

func TestMessagesService_SaveReceivedMessage(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	msg, err := svc.SaveReceivedMessage(ctx, pk, "Hello from Alice", "text")
	if err != nil {
		t.Fatalf("SaveReceivedMessage: %v", err)
	}

	if msg.Content != "Hello from Alice" {
		t.Errorf("Content = %q, want Hello from Alice", msg.Content)
	}
	if msg.Direction != "received" {
		t.Errorf("Direction = %q, want received", msg.Direction)
	}
	if msg.Status != "delivered" {
		t.Errorf("Status = %q, want delivered", msg.Status)
	}
}

func TestMessagesService_SaveReceivedMessage_InvalidPubkey(t *testing.T) {
	svc, _, _ := setupMessagesService(t)
	ctx := context.Background()

	// Wrong length pubkey.
	shortPubkey := []byte{1, 2, 3}
	_, err := svc.SaveReceivedMessage(ctx, shortPubkey, "Hello", "text")
	if err == nil {
		t.Error("SaveReceivedMessage with wrong length should fail")
	}
	if !strings.Contains(err.Error(), "32 bytes") {
		t.Errorf("error = %v, want '32 bytes'", err)
	}
}

func TestMessagesService_Get(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	sent, err := svc.Send(ctx, chatID, "Test")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	got, err := svc.Get(ctx, sent.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.ID != sent.ID {
		t.Errorf("ID = %q, want %q", got.ID, sent.ID)
	}
}

func TestMessagesService_Get_NotFound(t *testing.T) {
	svc, _, _ := setupMessagesService(t)
	ctx := context.Background()

	_, err := svc.Get(ctx, "nonexistent")
	if err == nil {
		t.Error("Get non-existent should fail")
	}
	if !errors.Is(err, storage.ErrMessageNotFound) {
		t.Errorf("error = %v, want ErrMessageNotFound", err)
	}
}

func TestMessagesService_Delete(t *testing.T) {
	svc, contacts, _ := setupMessagesService(t)
	ctx := context.Background()

	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	sent, err := svc.Send(ctx, chatID, "Test")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if err := svc.Delete(ctx, sent.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err = svc.Get(ctx, sent.ID)
	if err == nil {
		t.Error("Get after delete should fail")
	}
}

func TestMessagesService_InvalidChatID(t *testing.T) {
	svc, _, _ := setupMessagesService(t)
	ctx := context.Background()

	// Invalid hex.
	_, err := svc.GetMessages(ctx, "not-hex", 10, "")
	if err == nil {
		t.Error("GetMessages with invalid hex should fail")
	}

	// Wrong length.
	_, err = svc.Send(ctx, "0102030405", "Hello")
	if err == nil {
		t.Error("Send with wrong length should fail")
	}
}

func TestMessagesService_NoSender(t *testing.T) {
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

	messages := storage.NewMessagesStore(db)
	contacts := storage.NewContactsStore(db)

	// Service without sender (offline mode).
	svc := NewMessagesService(messages, contacts, nil)

	ctx := context.Background()
	chatID := testHexPubkey32(1)
	pk, _ := hex.DecodeString(chatID)
	if err := contacts.Add(ctx, pk, "Alice"); err != nil {
		t.Fatalf("Add contact: %v", err)
	}

	// Send should succeed but with pending status.
	msg, err := svc.Send(ctx, chatID, "Hello")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if msg.Status != "pending" {
		t.Errorf("Status = %q, want pending (offline mode)", msg.Status)
	}
}
