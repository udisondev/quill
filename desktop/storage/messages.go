package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

// idCounter is used to generate unique message IDs.
var idCounter atomic.Uint64

// Message storage errors.
var (
	ErrMessageNotFound = errors.New("message not found")
)

// Message represents a stored message.
type Message struct {
	ID        string
	ChatID    []byte
	Content   string
	Type      string // "text", "file", "image"
	Direction string // "sent", "received"
	Status    string // "pending", "sent", "delivered", "read", "failed"
	Timestamp int64
	FileName  *string
	FileSize  *int64
	FilePath  *string
}

// Chat represents a chat with unread count and last message.
type Chat struct {
	Pubkey      []byte
	Alias       string
	LastMessage *Message
	UnreadCount int
	LastSeen    *int64
}

// MessagesStore provides message storage operations.
type MessagesStore struct {
	db *sql.DB
}

// NewMessagesStore creates a new MessagesStore.
func NewMessagesStore(db *sql.DB) *MessagesStore {
	return &MessagesStore{db: db}
}

// ListChats returns all chats with their last message and unread count.
func (s *MessagesStore) ListChats(ctx context.Context) ([]Chat, error) {
	// Get contacts with their last message using a subquery.
	query := `
		SELECT
			c.pubkey,
			c.alias,
			c.last_seen,
			m.id,
			m.content,
			m.type,
			m.direction,
			m.status,
			m.timestamp,
			(SELECT COUNT(*) FROM messages WHERE chat_id = c.pubkey AND direction = 'received' AND status != 'read') as unread_count
		FROM contacts c
		LEFT JOIN messages m ON m.chat_id = c.pubkey AND m.timestamp = (
			SELECT MAX(timestamp) FROM messages WHERE chat_id = c.pubkey
		)
		ORDER BY COALESCE(m.timestamp, c.created_at) DESC
	`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query chats: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close chats rows", slog.String("error", err.Error()))
		}
	}()

	var chats []Chat
	for rows.Next() {
		var chat Chat
		var lastSeen sql.NullInt64
		var msgID, msgContent, msgType, msgDirection, msgStatus sql.NullString
		var msgTimestamp sql.NullInt64

		err := rows.Scan(
			&chat.Pubkey,
			&chat.Alias,
			&lastSeen,
			&msgID,
			&msgContent,
			&msgType,
			&msgDirection,
			&msgStatus,
			&msgTimestamp,
			&chat.UnreadCount,
		)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}

		if lastSeen.Valid {
			chat.LastSeen = &lastSeen.Int64
		}

		if msgID.Valid {
			chat.LastMessage = &Message{
				ID:        msgID.String,
				ChatID:    chat.Pubkey,
				Content:   msgContent.String,
				Type:      msgType.String,
				Direction: msgDirection.String,
				Status:    msgStatus.String,
				Timestamp: msgTimestamp.Int64,
			}
		}

		chats = append(chats, chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chats: %w", err)
	}

	return chats, nil
}

// GetMessages returns messages for a chat with pagination.
// If beforeID is empty, returns the most recent messages.
// Limit 0 means default limit (50).
func (s *MessagesStore) GetMessages(ctx context.Context, chatID []byte, limit int, beforeID string) ([]Message, error) {
	if limit <= 0 {
		limit = 50
	}

	var rows *sql.Rows
	var err error

	if beforeID == "" {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, chat_id, content, type, direction, status, timestamp, file_name, file_size, file_path
			FROM messages WHERE chat_id = ? ORDER BY timestamp DESC LIMIT ?`,
			chatID, limit)
	} else {
		// Get timestamp of beforeID message for pagination.
		var beforeTimestamp int64
		if err = s.db.QueryRowContext(ctx,
			"SELECT timestamp FROM messages WHERE id = ?", beforeID).Scan(&beforeTimestamp); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrMessageNotFound
			}
			return nil, fmt.Errorf("get before timestamp: %w", err)
		}

		rows, err = s.db.QueryContext(ctx,
			`SELECT id, chat_id, content, type, direction, status, timestamp, file_name, file_size, file_path
			FROM messages WHERE chat_id = ? AND timestamp < ? ORDER BY timestamp DESC LIMIT ?`,
			chatID, beforeTimestamp, limit)
	}

	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close messages rows", slog.String("error", err.Error()))
		}
	}()

	var messages []Message
	for rows.Next() {
		var m Message
		var fileName, filePath sql.NullString
		var fileSize sql.NullInt64

		err := rows.Scan(&m.ID, &m.ChatID, &m.Content, &m.Type, &m.Direction, &m.Status, &m.Timestamp,
			&fileName, &fileSize, &filePath)
		if err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}

		if fileName.Valid {
			m.FileName = &fileName.String
		}
		if fileSize.Valid {
			m.FileSize = &fileSize.Int64
		}
		if filePath.Valid {
			m.FilePath = &filePath.String
		}

		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}

	// Reverse to get chronological order (oldest first).
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}

	return messages, nil
}

// Save saves a message.
func (s *MessagesStore) Save(ctx context.Context, m *Message) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO messages (id, chat_id, content, type, direction, status, timestamp, file_name, file_size, file_path)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ChatID, m.Content, m.Type, m.Direction, m.Status, m.Timestamp,
		m.FileName, m.FileSize, m.FilePath)
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return nil
}

// UpdateStatus updates a message's status.
func (s *MessagesStore) UpdateStatus(ctx context.Context, id, status string) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE messages SET status = ? WHERE id = ?", status, id)
	if err != nil {
		return fmt.Errorf("update status: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrMessageNotFound
	}
	return nil
}

// MarkChatAsRead marks all received messages in a chat as read.
func (s *MessagesStore) MarkChatAsRead(ctx context.Context, chatID []byte) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE messages SET status = 'read' WHERE chat_id = ? AND direction = 'received' AND status != 'read'",
		chatID)
	if err != nil {
		return fmt.Errorf("mark as read: %w", err)
	}
	return nil
}

// Get returns a message by ID.
func (s *MessagesStore) Get(ctx context.Context, id string) (*Message, error) {
	var m Message
	var fileName, filePath sql.NullString
	var fileSize sql.NullInt64

	err := s.db.QueryRowContext(ctx,
		`SELECT id, chat_id, content, type, direction, status, timestamp, file_name, file_size, file_path
		FROM messages WHERE id = ?`, id).Scan(
		&m.ID, &m.ChatID, &m.Content, &m.Type, &m.Direction, &m.Status, &m.Timestamp,
		&fileName, &fileSize, &filePath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMessageNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query message: %w", err)
	}

	if fileName.Valid {
		m.FileName = &fileName.String
	}
	if fileSize.Valid {
		m.FileSize = &fileSize.Int64
	}
	if filePath.Valid {
		m.FilePath = &filePath.String
	}

	return &m, nil
}

// Delete deletes a message.
func (s *MessagesStore) Delete(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM messages WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete message: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrMessageNotFound
	}
	return nil
}

// GenerateID generates a unique message ID.
// Format: timestamp-counter to ensure uniqueness even with rapid successive calls.
func GenerateID() string {
	return fmt.Sprintf("%d-%d", time.Now().UnixMicro(), idCounter.Add(1))
}
