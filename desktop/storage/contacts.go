package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Contact storage errors.
var (
	ErrContactNotFound        = errors.New("contact not found")
	ErrContactAlreadyExists   = errors.New("contact already exists")
	ErrRequestNotFound        = errors.New("contact request not found")
	ErrRequestAlreadyExists   = errors.New("contact request already exists")
	ErrInvalidRequestStatus   = errors.New("invalid request status")
)

// Contact represents a stored contact.
type Contact struct {
	Pubkey    []byte
	Alias     string
	LastSeen  *int64 // nil if never seen
	CreatedAt int64
	UpdatedAt int64
}

// ContactRequest represents a contact request.
type ContactRequest struct {
	Pubkey    []byte
	Direction string // "incoming" or "outgoing"
	Status    string // "pending", "accepted", "rejected"
	CreatedAt int64
	UpdatedAt int64
}

// ContactsStore provides contact storage operations.
type ContactsStore struct {
	db *sql.DB
}

// NewContactsStore creates a new ContactsStore.
func NewContactsStore(db *sql.DB) *ContactsStore {
	return &ContactsStore{db: db}
}

// List returns all contacts ordered by alias.
func (s *ContactsStore) List(ctx context.Context) ([]Contact, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT pubkey, alias, last_seen, created_at, updated_at FROM contacts ORDER BY alias")
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close contacts rows", slog.String("error", err.Error()))
		}
	}()

	var contacts []Contact
	for rows.Next() {
		var c Contact
		var lastSeen sql.NullInt64
		if err := rows.Scan(&c.Pubkey, &c.Alias, &lastSeen, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		if lastSeen.Valid {
			c.LastSeen = &lastSeen.Int64
		}
		contacts = append(contacts, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}

	return contacts, nil
}

// Get returns a contact by pubkey.
func (s *ContactsStore) Get(ctx context.Context, pubkey []byte) (*Contact, error) {
	var c Contact
	var lastSeen sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		"SELECT pubkey, alias, last_seen, created_at, updated_at FROM contacts WHERE pubkey = ?",
		pubkey).Scan(&c.Pubkey, &c.Alias, &lastSeen, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrContactNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query contact: %w", err)
	}
	if lastSeen.Valid {
		c.LastSeen = &lastSeen.Int64
	}
	return &c, nil
}

// Add creates a new contact.
func (s *ContactsStore) Add(ctx context.Context, pubkey []byte, alias string) error {
	now := time.Now().UnixMicro()
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO contacts (pubkey, alias, created_at, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT (pubkey) DO NOTHING",
		pubkey, alias, now, now)
	if err != nil {
		return fmt.Errorf("insert contact: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrContactAlreadyExists
	}
	return nil
}

// UpdateAlias updates a contact's alias.
func (s *ContactsStore) UpdateAlias(ctx context.Context, pubkey []byte, alias string) error {
	now := time.Now().UnixMicro()
	result, err := s.db.ExecContext(ctx,
		"UPDATE contacts SET alias = ?, updated_at = ? WHERE pubkey = ?",
		alias, now, pubkey)
	if err != nil {
		return fmt.Errorf("update contact: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrContactNotFound
	}
	return nil
}

// UpdateLastSeen updates a contact's last seen timestamp.
func (s *ContactsStore) UpdateLastSeen(ctx context.Context, pubkey []byte, lastSeen int64) error {
	now := time.Now().UnixMicro()
	result, err := s.db.ExecContext(ctx,
		"UPDATE contacts SET last_seen = ?, updated_at = ? WHERE pubkey = ?",
		lastSeen, now, pubkey)
	if err != nil {
		return fmt.Errorf("update last_seen: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrContactNotFound
	}
	return nil
}

// Delete removes a contact.
func (s *ContactsStore) Delete(ctx context.Context, pubkey []byte) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM contacts WHERE pubkey = ?", pubkey)
	if err != nil {
		return fmt.Errorf("delete contact: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrContactNotFound
	}
	return nil
}

// Exists checks if a contact exists.
func (s *ContactsStore) Exists(ctx context.Context, pubkey []byte) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM contacts WHERE pubkey = ?", pubkey).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query contact: %w", err)
	}
	return true, nil
}

// --- Contact Requests ---

// ListPendingRequests returns all pending contact requests.
func (s *ContactsStore) ListPendingRequests(ctx context.Context) ([]ContactRequest, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT pubkey, direction, status, created_at, updated_at FROM contact_requests WHERE status = 'pending' ORDER BY created_at DESC")
	if err != nil {
		return nil, fmt.Errorf("query requests: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close requests rows", slog.String("error", err.Error()))
		}
	}()

	var requests []ContactRequest
	for rows.Next() {
		var r ContactRequest
		if err := rows.Scan(&r.Pubkey, &r.Direction, &r.Status, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan request: %w", err)
		}
		requests = append(requests, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate requests: %w", err)
	}

	return requests, nil
}

// GetRequest returns a contact request by pubkey.
func (s *ContactsStore) GetRequest(ctx context.Context, pubkey []byte) (*ContactRequest, error) {
	var r ContactRequest
	err := s.db.QueryRowContext(ctx,
		"SELECT pubkey, direction, status, created_at, updated_at FROM contact_requests WHERE pubkey = ?",
		pubkey).Scan(&r.Pubkey, &r.Direction, &r.Status, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRequestNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query request: %w", err)
	}
	return &r, nil
}

// AddRequest creates a new contact request.
func (s *ContactsStore) AddRequest(ctx context.Context, pubkey []byte, direction string) error {
	if direction != "incoming" && direction != "outgoing" {
		return fmt.Errorf("%w: direction must be 'incoming' or 'outgoing'", ErrInvalidRequestStatus)
	}

	now := time.Now().UnixMicro()
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO contact_requests (pubkey, direction, status, created_at, updated_at) VALUES (?, ?, 'pending', ?, ?) ON CONFLICT (pubkey) DO NOTHING",
		pubkey, direction, now, now)
	if err != nil {
		return fmt.Errorf("insert request: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrRequestAlreadyExists
	}
	return nil
}

// UpdateRequestStatus updates a request's status.
func (s *ContactsStore) UpdateRequestStatus(ctx context.Context, pubkey []byte, status string) error {
	if status != "pending" && status != "accepted" && status != "rejected" {
		return fmt.Errorf("%w: status must be 'pending', 'accepted', or 'rejected'", ErrInvalidRequestStatus)
	}

	now := time.Now().UnixMicro()
	result, err := s.db.ExecContext(ctx,
		"UPDATE contact_requests SET status = ?, updated_at = ? WHERE pubkey = ?",
		status, now, pubkey)
	if err != nil {
		return fmt.Errorf("update request: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrRequestNotFound
	}
	return nil
}

// DeleteRequest removes a contact request.
func (s *ContactsStore) DeleteRequest(ctx context.Context, pubkey []byte) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM contact_requests WHERE pubkey = ?", pubkey)
	if err != nil {
		return fmt.Errorf("delete request: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrRequestNotFound
	}
	return nil
}
