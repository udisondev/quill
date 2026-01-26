package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/quill-im/quill/desktop/storage"
	"github.com/quill-im/quill/pkg/protocol"
)

// MessageSender is the interface for sending messages to peers.
type MessageSender interface {
	Send(remotePubkey protocol.Pubkey, data []byte) error
}

// MessagesService provides message management for the frontend.
type MessagesService struct {
	store    *storage.MessagesStore
	contacts *storage.ContactsStore
	sender   MessageSender
}

// Chat is the frontend-facing chat model.
type Chat struct {
	Pubkey      string   `json:"pubkey"`      // hex-encoded
	Alias       string   `json:"alias"`
	LastMessage *Message `json:"lastMessage"` // nil if no messages
	UnreadCount int      `json:"unreadCount"`
	LastSeen    *int64   `json:"lastSeen"` // Unix timestamp microseconds
}

// Message is the frontend-facing message model.
type Message struct {
	ID        string  `json:"id"`
	ChatID    string  `json:"chatId"`    // hex-encoded pubkey
	Content   string  `json:"content"`
	Type      string  `json:"type"`      // "text", "file", "image"
	Direction string  `json:"direction"` // "sent", "received"
	Status    string  `json:"status"`    // "pending", "sent", "delivered", "read", "failed"
	Timestamp int64   `json:"timestamp"` // Unix timestamp microseconds
	FileName  *string `json:"fileName,omitempty"`
	FileSize  *int64  `json:"fileSize,omitempty"`
}

// NewMessagesService creates a new MessagesService.
func NewMessagesService(store *storage.MessagesStore, contacts *storage.ContactsStore, sender MessageSender) *MessagesService {
	return &MessagesService{
		store:    store,
		contacts: contacts,
		sender:   sender,
	}
}

// ListChats returns all chats with their last message and unread count.
func (s *MessagesService) ListChats(ctx context.Context) ([]Chat, error) {
	chats, err := s.store.ListChats(ctx)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}

	result := make([]Chat, len(chats))
	for i, c := range chats {
		result[i] = Chat{
			Pubkey:      hex.EncodeToString(c.Pubkey),
			Alias:       c.Alias,
			UnreadCount: c.UnreadCount,
			LastSeen:    c.LastSeen,
		}
		if c.LastMessage != nil {
			result[i].LastMessage = &Message{
				ID:        c.LastMessage.ID,
				ChatID:    hex.EncodeToString(c.LastMessage.ChatID),
				Content:   c.LastMessage.Content,
				Type:      c.LastMessage.Type,
				Direction: c.LastMessage.Direction,
				Status:    c.LastMessage.Status,
				Timestamp: c.LastMessage.Timestamp,
				FileName:  c.LastMessage.FileName,
				FileSize:  c.LastMessage.FileSize,
			}
		}
	}
	return result, nil
}

// GetMessages returns messages for a chat with pagination.
// If beforeID is empty, returns the most recent messages.
func (s *MessagesService) GetMessages(ctx context.Context, chatID string, limit int, beforeID string) ([]Message, error) {
	chatIDBytes, err := hex.DecodeString(chatID)
	if err != nil {
		return nil, fmt.Errorf("invalid chat ID format: %w", err)
	}

	messages, err := s.store.GetMessages(ctx, chatIDBytes, limit, beforeID)
	if err != nil {
		if errors.Is(err, storage.ErrMessageNotFound) {
			return nil, storage.ErrMessageNotFound
		}
		return nil, fmt.Errorf("get messages: %w", err)
	}

	result := make([]Message, len(messages))
	for i, m := range messages {
		result[i] = Message{
			ID:        m.ID,
			ChatID:    hex.EncodeToString(m.ChatID),
			Content:   m.Content,
			Type:      m.Type,
			Direction: m.Direction,
			Status:    m.Status,
			Timestamp: m.Timestamp,
			FileName:  m.FileName,
			FileSize:  m.FileSize,
		}
	}
	return result, nil
}

// Send sends a text message to a chat.
// Returns the created message.
func (s *MessagesService) Send(ctx context.Context, chatID, content string) (*Message, error) {
	chatIDBytes, err := hex.DecodeString(chatID)
	if err != nil {
		return nil, fmt.Errorf("invalid chat ID format: %w", err)
	}

	if len(chatIDBytes) != 32 {
		return nil, errors.New("chat ID must be 32 bytes")
	}

	if content == "" {
		return nil, errors.New("content cannot be empty")
	}

	// Verify contact exists.
	exists, err := s.contacts.Exists(ctx, chatIDBytes)
	if err != nil {
		return nil, fmt.Errorf("check contact: %w", err)
	}
	if !exists {
		return nil, errors.New("contact not found")
	}

	// Create message.
	msg := &storage.Message{
		ID:        storage.GenerateID(),
		ChatID:    chatIDBytes,
		Content:   content,
		Type:      "text",
		Direction: "sent",
		Status:    "pending",
		Timestamp: time.Now().UnixMicro(),
	}

	// Save to storage first.
	if err := s.store.Save(ctx, msg); err != nil {
		return nil, fmt.Errorf("save message: %w", err)
	}

	// Try to send via client.
	if s.sender != nil {
		var pubkey protocol.Pubkey
		copy(pubkey[:], chatIDBytes)

		// TODO: Proper message encoding (protobuf).
		if err := s.sender.Send(pubkey, []byte(content)); err != nil {
			// Update status to failed.
			if updateErr := s.store.UpdateStatus(ctx, msg.ID, "failed"); updateErr != nil {
				// Log but don't return error since message is saved.
				slog.Error("update message status to failed",
					slog.String("message_id", msg.ID),
					slog.String("error", updateErr.Error()),
				)
			}
			return nil, fmt.Errorf("send message: %w", err)
		}

		// Update status to sent.
		if err := s.store.UpdateStatus(ctx, msg.ID, "sent"); err != nil {
			// Log but don't fail.
			slog.Error("update message status to sent",
				slog.String("message_id", msg.ID),
				slog.String("error", err.Error()),
			)
		}
		msg.Status = "sent"
	} else {
		// No sender configured (offline mode).
		msg.Status = "pending"
	}

	return &Message{
		ID:        msg.ID,
		ChatID:    chatID,
		Content:   msg.Content,
		Type:      msg.Type,
		Direction: msg.Direction,
		Status:    msg.Status,
		Timestamp: msg.Timestamp,
	}, nil
}

// MarkAsRead marks all messages in a chat as read.
func (s *MessagesService) MarkAsRead(ctx context.Context, chatID string) error {
	chatIDBytes, err := hex.DecodeString(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat ID format: %w", err)
	}

	if err := s.store.MarkChatAsRead(ctx, chatIDBytes); err != nil {
		return fmt.Errorf("mark as read: %w", err)
	}

	return nil
}

// SaveReceivedMessage saves a message received from a peer.
// This is called by the event handler when a message is received.
func (s *MessagesService) SaveReceivedMessage(ctx context.Context, fromPubkey []byte, content string, msgType string) (*Message, error) {
	if len(fromPubkey) != 32 {
		return nil, errors.New("fromPubkey must be 32 bytes")
	}

	msg := &storage.Message{
		ID:        storage.GenerateID(),
		ChatID:    fromPubkey,
		Content:   content,
		Type:      msgType,
		Direction: "received",
		Status:    "delivered",
		Timestamp: time.Now().UnixMicro(),
	}

	if err := s.store.Save(ctx, msg); err != nil {
		return nil, fmt.Errorf("save message: %w", err)
	}

	return &Message{
		ID:        msg.ID,
		ChatID:    hex.EncodeToString(fromPubkey),
		Content:   msg.Content,
		Type:      msg.Type,
		Direction: msg.Direction,
		Status:    msg.Status,
		Timestamp: msg.Timestamp,
	}, nil
}

// Get returns a message by ID.
func (s *MessagesService) Get(ctx context.Context, id string) (*Message, error) {
	msg, err := s.store.Get(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrMessageNotFound) {
			return nil, storage.ErrMessageNotFound
		}
		return nil, fmt.Errorf("get message: %w", err)
	}

	return &Message{
		ID:        msg.ID,
		ChatID:    hex.EncodeToString(msg.ChatID),
		Content:   msg.Content,
		Type:      msg.Type,
		Direction: msg.Direction,
		Status:    msg.Status,
		Timestamp: msg.Timestamp,
		FileName:  msg.FileName,
		FileSize:  msg.FileSize,
	}, nil
}

// Delete deletes a message.
func (s *MessagesService) Delete(ctx context.Context, id string) error {
	if err := s.store.Delete(ctx, id); err != nil {
		if errors.Is(err, storage.ErrMessageNotFound) {
			return storage.ErrMessageNotFound
		}
		return fmt.Errorf("delete message: %w", err)
	}
	return nil
}
