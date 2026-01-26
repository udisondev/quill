package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/quill-im/quill/desktop/events"
	"github.com/quill-im/quill/desktop/storage"
	"github.com/quill-im/quill/pkg/protocol"
)

const (
	// DefaultDownloadDir is the default directory for downloaded files.
	DefaultDownloadDir = "Downloads/Quill"

	// TransferStatusPending indicates the transfer is waiting to start.
	TransferStatusPending = "pending"
	// TransferStatusTransferring indicates the transfer is in progress.
	TransferStatusTransferring = "transferring"
	// TransferStatusCompleted indicates the transfer completed successfully.
	TransferStatusCompleted = "completed"
	// TransferStatusFailed indicates the transfer failed.
	TransferStatusFailed = "failed"
)

// FileSender is the interface for sending files to peers.
type FileSender interface {
	Send(remotePubkey protocol.Pubkey, data []byte) error
}

// FilesService provides file transfer management for the frontend.
type FilesService struct {
	store       *storage.MessagesStore
	contacts    *storage.ContactsStore
	sender      FileSender
	dispatcher  *events.Dispatcher
	downloadDir string

	mu        sync.RWMutex
	transfers map[string]*FileTransfer
}

// FileTransfer represents an active file transfer.
type FileTransfer struct {
	ID        string  `json:"id"`
	ChatID    string  `json:"chatId"`    // hex-encoded pubkey
	FileName  string  `json:"fileName"`
	FileSize  int64   `json:"fileSize"`
	Progress  float64 `json:"progress"`  // 0.0 to 1.0
	Status    string  `json:"status"`    // "pending", "transferring", "completed", "failed"
	Direction string  `json:"direction"` // "sent", "received"
	FilePath  string  `json:"filePath,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// FilesServiceConfig configures the FilesService.
type FilesServiceConfig struct {
	Store       *storage.MessagesStore
	Contacts    *storage.ContactsStore
	Sender      FileSender
	Dispatcher  *events.Dispatcher
	DownloadDir string // If empty, uses ~/Downloads/Quill
}

// NewFilesService creates a new FilesService.
func NewFilesService(cfg FilesServiceConfig) (*FilesService, error) {
	downloadDir := cfg.DownloadDir
	if downloadDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("get home directory: %w", err)
		}
		downloadDir = filepath.Join(home, DefaultDownloadDir)
	}

	// Ensure download directory exists.
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return nil, fmt.Errorf("create download directory: %w", err)
	}

	return &FilesService{
		store:       cfg.Store,
		contacts:    cfg.Contacts,
		sender:      cfg.Sender,
		dispatcher:  cfg.Dispatcher,
		downloadDir: downloadDir,
		transfers:   make(map[string]*FileTransfer),
	}, nil
}

// Send initiates a file transfer to a chat.
// Returns the FileTransfer representing this transfer.
func (s *FilesService) Send(ctx context.Context, chatID, filePath string) (*FileTransfer, error) {
	chatIDBytes, err := hex.DecodeString(chatID)
	if err != nil {
		return nil, fmt.Errorf("invalid chat ID format: %w", err)
	}

	if len(chatIDBytes) != 32 {
		return nil, errors.New("chat ID must be 32 bytes")
	}

	// Verify contact exists.
	exists, err := s.contacts.Exists(ctx, chatIDBytes)
	if err != nil {
		return nil, fmt.Errorf("check contact: %w", err)
	}
	if !exists {
		return nil, errors.New("contact not found")
	}

	// Get file info.
	info, err := os.Stat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New("file not found")
		}
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("cannot send directory")
	}

	// Create transfer.
	transfer := &FileTransfer{
		ID:        storage.GenerateID(),
		ChatID:    chatID,
		FileName:  filepath.Base(filePath),
		FileSize:  info.Size(),
		Progress:  0,
		Status:    TransferStatusPending,
		Direction: "sent",
		FilePath:  filePath,
	}

	s.mu.Lock()
	s.transfers[transfer.ID] = transfer
	s.mu.Unlock()

	// Create message record.
	msg := &storage.Message{
		ID:        transfer.ID,
		ChatID:    chatIDBytes,
		Content:   transfer.FileName,
		Type:      s.fileType(transfer.FileName),
		Direction: "sent",
		Status:    "pending",
		Timestamp: time.Now().UnixMicro(),
		FileName:  &transfer.FileName,
		FileSize:  &transfer.FileSize,
		FilePath:  &filePath,
	}

	if err := s.store.Save(ctx, msg); err != nil {
		s.mu.Lock()
		delete(s.transfers, transfer.ID)
		s.mu.Unlock()
		return nil, fmt.Errorf("save message: %w", err)
	}

	// Start transfer in background.
	go s.doSend(ctx, transfer, filePath, chatIDBytes)

	return transfer, nil
}

// doSend performs the actual file transfer.
func (s *FilesService) doSend(ctx context.Context, transfer *FileTransfer, filePath string, chatID []byte) {
	s.updateTransferStatus(transfer.ID, TransferStatusTransferring, 0, nil)

	// Open file.
	f, err := os.Open(filePath)
	if err != nil {
		s.updateTransferStatus(transfer.ID, TransferStatusFailed, 0, err)
		if updateErr := s.store.UpdateStatus(ctx, transfer.ID, "failed"); updateErr != nil {
			s.logError("update message status", updateErr)
		}
		return
	}
	defer func() {
		if err := f.Close(); err != nil {
			s.logError("close file", err)
		}
	}()

	// Read file content.
	data, err := io.ReadAll(f)
	if err != nil {
		s.updateTransferStatus(transfer.ID, TransferStatusFailed, 0, err)
		if updateErr := s.store.UpdateStatus(ctx, transfer.ID, "failed"); updateErr != nil {
			s.logError("update message status", updateErr)
		}
		return
	}

	// Send via client if available.
	if s.sender != nil {
		var pubkey protocol.Pubkey
		copy(pubkey[:], chatID)

		// TODO: Implement proper file transfer protocol (chunking, metadata).
		// For now, we send the raw file data.
		if err := s.sender.Send(pubkey, data); err != nil {
			s.updateTransferStatus(transfer.ID, TransferStatusFailed, 0, err)
			if updateErr := s.store.UpdateStatus(ctx, transfer.ID, "failed"); updateErr != nil {
				s.logError("update message status", updateErr)
			}
			return
		}
	}

	// Update status to completed.
	s.updateTransferStatus(transfer.ID, TransferStatusCompleted, 1.0, nil)
	if err := s.store.UpdateStatus(ctx, transfer.ID, "sent"); err != nil {
		s.logError("update message status", err)
	}
}

// SaveReceivedFile saves a received file to the download directory.
// Uses os.OpenRoot for path traversal protection.
// Returns the saved file path.
func (s *FilesService) SaveReceivedFile(ctx context.Context, fromPubkey []byte, fileName string, data []byte) (*FileTransfer, error) {
	if len(fromPubkey) != 32 {
		return nil, errors.New("fromPubkey must be 32 bytes")
	}

	// Sanitize filename using filepath.Base to prevent path traversal.
	safeName := filepath.Base(fileName)
	if safeName == "." || safeName == ".." || safeName == "/" {
		return nil, errors.New("invalid file name")
	}

	// Use os.OpenRoot for secure file creation within download directory.
	root, err := os.OpenRoot(s.downloadDir)
	if err != nil {
		return nil, fmt.Errorf("open download directory: %w", err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			s.logError("close root", err)
		}
	}()

	// Generate unique filename if exists.
	finalName := safeName
	for i := 1; ; i++ {
		if _, err := root.Stat(finalName); os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("stat file: %w", err)
		}
		ext := filepath.Ext(safeName)
		base := safeName[:len(safeName)-len(ext)]
		finalName = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}

	// Create file safely within the root directory.
	f, err := root.Create(finalName)
	if err != nil {
		return nil, fmt.Errorf("create file: %w", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			s.logError("close file", err)
		}
	}()

	// Write data.
	if _, err := f.Write(data); err != nil {
		return nil, fmt.Errorf("write file: %w", err)
	}

	// Create transfer record.
	savedPath := filepath.Join(s.downloadDir, finalName)
	fileSize := int64(len(data))
	transfer := &FileTransfer{
		ID:        storage.GenerateID(),
		ChatID:    hex.EncodeToString(fromPubkey),
		FileName:  finalName,
		FileSize:  fileSize,
		Progress:  1.0,
		Status:    TransferStatusCompleted,
		Direction: "received",
		FilePath:  savedPath,
	}

	s.mu.Lock()
	s.transfers[transfer.ID] = transfer
	s.mu.Unlock()

	// Save message record.
	msg := &storage.Message{
		ID:        transfer.ID,
		ChatID:    fromPubkey,
		Content:   finalName,
		Type:      s.fileType(finalName),
		Direction: "received",
		Status:    "delivered",
		Timestamp: time.Now().UnixMicro(),
		FileName:  &finalName,
		FileSize:  &fileSize,
		FilePath:  &savedPath,
	}

	if err := s.store.Save(ctx, msg); err != nil {
		return nil, fmt.Errorf("save message: %w", err)
	}

	// Emit event.
	if s.dispatcher != nil {
		s.dispatcher.EmitFileProgress(transfer.ID, finalName, 1.0, TransferStatusCompleted, nil)
	}

	return transfer, nil
}

// GetTransfer returns a file transfer by ID.
func (s *FilesService) GetTransfer(id string) (*FileTransfer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.transfers[id]
	if !ok {
		return nil, false
	}
	// Return a copy.
	cp := *t
	return &cp, true
}

// ListActiveTransfers returns all active transfers.
func (s *FilesService) ListActiveTransfers() []FileTransfer {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var active []FileTransfer
	for _, t := range s.transfers {
		if t.Status == TransferStatusPending || t.Status == TransferStatusTransferring {
			active = append(active, *t)
		}
	}
	return active
}

// DownloadDir returns the download directory path.
func (s *FilesService) DownloadDir() string {
	return s.downloadDir
}

// updateTransferStatus updates a transfer's status and emits an event.
func (s *FilesService) updateTransferStatus(id, status string, progress float64, err error) {
	s.mu.Lock()
	t, ok := s.transfers[id]
	if ok {
		t.Status = status
		t.Progress = progress
		if err != nil {
			t.Error = err.Error()
		}
	}
	s.mu.Unlock()

	if !ok {
		return
	}

	// Emit event.
	if s.dispatcher != nil {
		s.dispatcher.EmitFileProgress(id, t.FileName, progress, status, err)
	}
}

// fileType determines the message type based on file extension.
func (s *FilesService) fileType(filename string) string {
	ext := filepath.Ext(filename)
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg":
		return "image"
	default:
		return "file"
	}
}

// logError logs an error (helper to avoid cluttering main logic).
func (s *FilesService) logError(msg string, err error) {
	slog.Error(msg, slog.String("error", err.Error()))
}
