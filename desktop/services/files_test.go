package services

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quill-im/quill/desktop/events"
	"github.com/quill-im/quill/desktop/storage"
	"github.com/quill-im/quill/pkg/protocol"
)

// mockFileSender implements FileSender for testing.
type mockFileSender struct {
	sent     [][]byte
	failNext bool
}

var errMockSendFailed = errors.New("mock send failed")

func (m *mockFileSender) Send(remotePubkey protocol.Pubkey, data []byte) error {
	if m.failNext {
		m.failNext = false
		return errMockSendFailed
	}
	m.sent = append(m.sent, data)
	return nil
}

// mockEmitter implements events.Emitter for testing.
type mockEmitter struct {
	events []mockEvent
}

type mockEvent struct {
	name string
	data any
}

func (m *mockEmitter) Emit(eventName string, data any) {
	m.events = append(m.events, mockEvent{name: eventName, data: data})
}

type filesTestEnv struct {
	svc      *FilesService
	contacts *storage.ContactsStore
	dir      string
}

func setupFilesService(t *testing.T) *filesTestEnv {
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

	downloadDir := filepath.Join(dir, "downloads")
	messagesStore := storage.NewMessagesStore(db)
	contactsStore := storage.NewContactsStore(db)

	emitter := &mockEmitter{}
	dispatcher := events.NewDispatcher(emitter)
	dispatcher.Start()

	svc, err := NewFilesService(FilesServiceConfig{
		Store:       messagesStore,
		Contacts:    contactsStore,
		Sender:      &mockFileSender{},
		Dispatcher:  dispatcher,
		DownloadDir: downloadDir,
	})
	if err != nil {
		t.Fatalf("NewFilesService: %v", err)
	}

	return &filesTestEnv{
		svc:      svc,
		contacts: contactsStore,
		dir:      dir,
	}
}

func testFilesHexPubkey(n byte) string {
	pk := make([]byte, 32)
	pk[0] = n
	return hex.EncodeToString(pk)
}

func TestFilesService_DownloadDir(t *testing.T) {
	env := setupFilesService(t)

	expected := filepath.Join(env.dir, "downloads")
	if env.svc.DownloadDir() != expected {
		t.Errorf("DownloadDir() = %q, want %q", env.svc.DownloadDir(), expected)
	}

	// Verify directory was created.
	info, err := os.Stat(expected)
	if err != nil {
		t.Fatalf("download dir not created: %v", err)
	}
	if !info.IsDir() {
		t.Error("download path is not a directory")
	}
}

func TestFilesService_SaveReceivedFile(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	// Add contact first (foreign key constraint).
	if err := env.contacts.Add(ctx, pubkeyBytes, "Test"); err != nil {
		t.Fatalf("add contact: %v", err)
	}

	data := []byte("test file content")
	transfer, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, "test.txt", data)
	if err != nil {
		t.Fatalf("SaveReceivedFile: %v", err)
	}

	// Verify transfer.
	if transfer.FileName != "test.txt" {
		t.Errorf("FileName = %q, want test.txt", transfer.FileName)
	}
	if transfer.FileSize != int64(len(data)) {
		t.Errorf("FileSize = %d, want %d", transfer.FileSize, len(data))
	}
	if transfer.Status != TransferStatusCompleted {
		t.Errorf("Status = %q, want %q", transfer.Status, TransferStatusCompleted)
	}
	if transfer.Direction != "received" {
		t.Errorf("Direction = %q, want received", transfer.Direction)
	}

	// Verify file was written.
	savedData, err := os.ReadFile(transfer.FilePath)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	if string(savedData) != string(data) {
		t.Errorf("saved data = %q, want %q", savedData, data)
	}
}

func TestFilesService_SaveReceivedFile_UniqueNames(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	// Add contact first (foreign key constraint).
	if err := env.contacts.Add(ctx, pubkeyBytes, "Test"); err != nil {
		t.Fatalf("add contact: %v", err)
	}

	// Save same filename multiple times.
	for i := range 3 {
		_, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, "file.txt", []byte("content"))
		if err != nil {
			t.Fatalf("SaveReceivedFile %d: %v", i, err)
		}
	}

	// Verify unique files.
	files, err := os.ReadDir(env.svc.DownloadDir())
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	if len(files) != 3 {
		t.Errorf("len(files) = %d, want 3", len(files))
	}

	// Should have file.txt, file (1).txt, file (2).txt
	names := make(map[string]bool)
	for _, f := range files {
		names[f.Name()] = true
	}

	expected := []string{"file.txt", "file (1).txt", "file (2).txt"}
	for _, name := range expected {
		if !names[name] {
			t.Errorf("expected file %q not found", name)
		}
	}
}

func TestFilesService_SaveReceivedFile_PathTraversal(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	// Add contact first (foreign key constraint).
	if err := env.contacts.Add(ctx, pubkeyBytes, "Test"); err != nil {
		t.Fatalf("add contact: %v", err)
	}

	// Try path traversal attacks.
	maliciousNames := []string{
		"../evil.txt",
		"../../evil.txt",
		"/etc/passwd",
		"subdir/../evil.txt",
		".\\.\\evil.txt",
	}

	for _, name := range maliciousNames {
		transfer, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, name, []byte("malicious"))
		if err != nil {
			// Some might fail validation, which is fine.
			continue
		}

		// If it succeeded, the file should be in the download directory.
		if !strings.HasPrefix(transfer.FilePath, env.svc.DownloadDir()) {
			t.Errorf("file saved outside download dir: %q", transfer.FilePath)
		}

		// Verify the file name is sanitized (only base name, possibly with uniqueness suffix).
		savedName := filepath.Base(transfer.FilePath)
		expectedBase := filepath.Base(name)

		// The saved name should start with the sanitized base name (possibly with " (N)" suffix).
		if !strings.HasPrefix(savedName, strings.TrimSuffix(expectedBase, filepath.Ext(expectedBase))) {
			t.Errorf("saved name %q doesn't match expected base %q for input %q", savedName, expectedBase, name)
		}
	}
}

func TestFilesService_SaveReceivedFile_InvalidNames(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	invalidNames := []string{
		".",
		"..",
		"/",
	}

	for _, name := range invalidNames {
		_, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, name, []byte("content"))
		if err == nil {
			t.Errorf("SaveReceivedFile(%q) should fail", name)
		}
	}
}

func TestFilesService_GetTransfer(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	// Add contact first (foreign key constraint).
	if err := env.contacts.Add(ctx, pubkeyBytes, "Test"); err != nil {
		t.Fatalf("add contact: %v", err)
	}

	transfer, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, "test.txt", []byte("content"))
	if err != nil {
		t.Fatalf("SaveReceivedFile: %v", err)
	}

	// Get by ID.
	got, ok := env.svc.GetTransfer(transfer.ID)
	if !ok {
		t.Fatal("transfer not found")
	}
	if got.ID != transfer.ID {
		t.Errorf("ID = %q, want %q", got.ID, transfer.ID)
	}

	// Get non-existent.
	_, ok = env.svc.GetTransfer("non-existent")
	if ok {
		t.Error("should not find non-existent transfer")
	}
}

func TestFilesService_ListActiveTransfers(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()
	pubkeyBytes, _ := hex.DecodeString(testFilesHexPubkey(1))

	// Add contact first (foreign key constraint).
	if err := env.contacts.Add(ctx, pubkeyBytes, "Test"); err != nil {
		t.Fatalf("add contact: %v", err)
	}

	// Initially empty.
	active := env.svc.ListActiveTransfers()
	if len(active) != 0 {
		t.Errorf("initial active = %d, want 0", len(active))
	}

	// Completed transfers shouldn't be in active list.
	_, err := env.svc.SaveReceivedFile(ctx, pubkeyBytes, "received.txt", []byte("content"))
	if err != nil {
		t.Fatalf("SaveReceivedFile: %v", err)
	}

	active = env.svc.ListActiveTransfers()
	if len(active) != 0 {
		t.Errorf("active after completed = %d, want 0", len(active))
	}
}

func TestFilesService_FileType(t *testing.T) {
	env := setupFilesService(t)

	tests := []struct {
		filename string
		expected string
	}{
		{"photo.jpg", "image"},
		{"photo.jpeg", "image"},
		{"image.png", "image"},
		{"anim.gif", "image"},
		{"picture.webp", "image"},
		{"bitmap.bmp", "image"},
		{"vector.svg", "image"},
		{"document.pdf", "file"},
		{"archive.zip", "file"},
		{"program.exe", "file"},
		{"noextension", "file"},
	}

	for _, tt := range tests {
		got := env.svc.fileType(tt.filename)
		if got != tt.expected {
			t.Errorf("fileType(%q) = %q, want %q", tt.filename, got, tt.expected)
		}
	}
}

func TestFilesService_Send_ContactNotFound(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()

	testFile := filepath.Join(env.dir, "test.txt")
	if err := os.WriteFile(testFile, []byte("content"), 0644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	_, err := env.svc.Send(ctx, testFilesHexPubkey(99), testFile)
	if err == nil {
		t.Error("Send to non-existent contact should fail")
	}
	if !strings.Contains(err.Error(), "contact not found") {
		t.Errorf("error = %v, want 'contact not found'", err)
	}
}

func TestFilesService_Send_InvalidChatID(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()

	testFile := filepath.Join(env.dir, "test.txt")
	if err := os.WriteFile(testFile, []byte("content"), 0644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	// Invalid hex.
	_, err := env.svc.Send(ctx, "not-hex", testFile)
	if err == nil {
		t.Error("Send with invalid hex should fail")
	}

	// Wrong length.
	_, err = env.svc.Send(ctx, "0102030405", testFile)
	if err == nil {
		t.Error("Send with wrong length should fail")
	}
}

func TestFilesService_SaveReceivedFile_InvalidPubkey(t *testing.T) {
	env := setupFilesService(t)
	ctx := context.Background()

	// Wrong length pubkey.
	shortPubkey := []byte{1, 2, 3}
	_, err := env.svc.SaveReceivedFile(ctx, shortPubkey, "file.txt", []byte("content"))
	if err == nil {
		t.Error("SaveReceivedFile with wrong length should fail")
	}
	if !strings.Contains(err.Error(), "32 bytes") {
		t.Errorf("error = %v, want '32 bytes'", err)
	}
}

func TestFilesService_DefaultDownloadDir(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(storage.Config{Path: filepath.Join(dir, "test.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	// Create with empty download dir - should use default.
	svc, err := NewFilesService(FilesServiceConfig{
		Store:       storage.NewMessagesStore(db),
		Contacts:    storage.NewContactsStore(db),
		DownloadDir: "", // empty = use default
	})
	if err != nil {
		t.Fatalf("NewFilesService: %v", err)
	}

	home, _ := os.UserHomeDir()
	expected := filepath.Join(home, DefaultDownloadDir)
	if svc.DownloadDir() != expected {
		t.Errorf("DownloadDir() = %q, want %q", svc.DownloadDir(), expected)
	}
}
