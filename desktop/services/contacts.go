// Package services provides Wails bindings for the desktop application.
package services

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/quill-im/quill/desktop/storage"
)

// ContactsService provides contact management for the frontend.
type ContactsService struct {
	store  *storage.ContactsStore
	pubkey []byte // own pubkey for QR generation
}

// Contact is the frontend-facing contact model.
type Contact struct {
	Pubkey    string `json:"pubkey"`    // hex-encoded
	Alias     string `json:"alias"`
	LastSeen  *int64 `json:"lastSeen"`  // Unix timestamp microseconds, nil if never seen
	CreatedAt int64  `json:"createdAt"` // Unix timestamp microseconds
}

// ContactRequest is the frontend-facing contact request model.
type ContactRequest struct {
	Pubkey    string `json:"pubkey"`    // hex-encoded
	Direction string `json:"direction"` // "incoming" or "outgoing"
	Status    string `json:"status"`    // "pending", "accepted", "rejected"
	CreatedAt int64  `json:"createdAt"` // Unix timestamp microseconds
}

// NewContactsService creates a new ContactsService.
func NewContactsService(store *storage.ContactsStore, ownPubkey []byte) *ContactsService {
	return &ContactsService{
		store:  store,
		pubkey: ownPubkey,
	}
}

// List returns all contacts.
func (s *ContactsService) List(ctx context.Context) ([]Contact, error) {
	contacts, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}

	result := make([]Contact, len(contacts))
	for i, c := range contacts {
		result[i] = Contact{
			Pubkey:    hex.EncodeToString(c.Pubkey),
			Alias:     c.Alias,
			LastSeen:  c.LastSeen,
			CreatedAt: c.CreatedAt,
		}
	}
	return result, nil
}

// Add creates a new contact.
// pubkey should be hex-encoded.
func (s *ContactsService) Add(ctx context.Context, pubkey, alias string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if len(pubkeyBytes) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}

	if err := s.store.Add(ctx, pubkeyBytes, alias); err != nil {
		if errors.Is(err, storage.ErrContactAlreadyExists) {
			return storage.ErrContactAlreadyExists
		}
		return fmt.Errorf("add contact: %w", err)
	}

	return nil
}

// UpdateAlias updates a contact's alias.
func (s *ContactsService) UpdateAlias(ctx context.Context, pubkey, alias string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if err := s.store.UpdateAlias(ctx, pubkeyBytes, alias); err != nil {
		if errors.Is(err, storage.ErrContactNotFound) {
			return storage.ErrContactNotFound
		}
		return fmt.Errorf("update alias: %w", err)
	}

	return nil
}

// Delete removes a contact.
func (s *ContactsService) Delete(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if err := s.store.Delete(ctx, pubkeyBytes); err != nil {
		if errors.Is(err, storage.ErrContactNotFound) {
			return storage.ErrContactNotFound
		}
		return fmt.Errorf("delete contact: %w", err)
	}

	return nil
}

// GetPendingRequests returns all pending contact requests.
func (s *ContactsService) GetPendingRequests(ctx context.Context) ([]ContactRequest, error) {
	requests, err := s.store.ListPendingRequests(ctx)
	if err != nil {
		return nil, fmt.Errorf("list pending requests: %w", err)
	}

	result := make([]ContactRequest, len(requests))
	for i, r := range requests {
		result[i] = ContactRequest{
			Pubkey:    hex.EncodeToString(r.Pubkey),
			Direction: r.Direction,
			Status:    r.Status,
			CreatedAt: r.CreatedAt,
		}
	}
	return result, nil
}

// AcceptRequest accepts an incoming contact request and creates a contact.
func (s *ContactsService) AcceptRequest(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	// Get the request to verify it exists and is pending.
	request, err := s.store.GetRequest(ctx, pubkeyBytes)
	if err != nil {
		if errors.Is(err, storage.ErrRequestNotFound) {
			return storage.ErrRequestNotFound
		}
		return fmt.Errorf("get request: %w", err)
	}

	if request.Status != "pending" {
		return storage.ErrInvalidRequestStatus
	}

	// Update request status.
	if err := s.store.UpdateRequestStatus(ctx, pubkeyBytes, "accepted"); err != nil {
		return fmt.Errorf("update request status: %w", err)
	}

	// Create contact with empty alias.
	if err := s.store.Add(ctx, pubkeyBytes, ""); err != nil {
		// Ignore if contact already exists.
		if !errors.Is(err, storage.ErrContactAlreadyExists) {
			return fmt.Errorf("add contact: %w", err)
		}
	}

	return nil
}

// RejectRequest rejects an incoming contact request.
func (s *ContactsService) RejectRequest(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	// Get the request to verify it exists and is pending.
	request, err := s.store.GetRequest(ctx, pubkeyBytes)
	if err != nil {
		if errors.Is(err, storage.ErrRequestNotFound) {
			return storage.ErrRequestNotFound
		}
		return fmt.Errorf("get request: %w", err)
	}

	if request.Status != "pending" {
		return storage.ErrInvalidRequestStatus
	}

	// Update request status.
	if err := s.store.UpdateRequestStatus(ctx, pubkeyBytes, "rejected"); err != nil {
		return fmt.Errorf("update request status: %w", err)
	}

	return nil
}

// GenerateQRData generates QR code data for sharing own pubkey.
// Returns base64-encoded data that can be rendered as QR code.
func (s *ContactsService) GenerateQRData() (string, error) {
	if len(s.pubkey) == 0 {
		return "", errors.New("pubkey not set")
	}

	// QR format: quill:<base64-pubkey>
	// Using base64 for shorter QR codes vs hex.
	data := "quill:" + base64.StdEncoding.EncodeToString(s.pubkey)
	return data, nil
}

// ParseQRData parses QR code data and returns the pubkey.
// Returns hex-encoded pubkey.
func (s *ContactsService) ParseQRData(data string) (string, error) {
	const prefix = "quill:"
	if len(data) < len(prefix) || data[:len(prefix)] != prefix {
		return "", errors.New("invalid QR format: missing quill: prefix")
	}

	encoded := data[len(prefix):]
	pubkey, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("invalid QR format: %w", err)
	}

	if len(pubkey) != 32 {
		return "", errors.New("invalid QR format: pubkey must be 32 bytes")
	}

	return hex.EncodeToString(pubkey), nil
}

// Get returns a contact by pubkey.
func (s *ContactsService) Get(ctx context.Context, pubkey string) (*Contact, error) {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return nil, fmt.Errorf("invalid pubkey format: %w", err)
	}

	c, err := s.store.Get(ctx, pubkeyBytes)
	if err != nil {
		if errors.Is(err, storage.ErrContactNotFound) {
			return nil, storage.ErrContactNotFound
		}
		return nil, fmt.Errorf("get contact: %w", err)
	}

	return &Contact{
		Pubkey:    hex.EncodeToString(c.Pubkey),
		Alias:     c.Alias,
		LastSeen:  c.LastSeen,
		CreatedAt: c.CreatedAt,
	}, nil
}

// Exists checks if a contact exists.
func (s *ContactsService) Exists(ctx context.Context, pubkey string) (bool, error) {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return false, fmt.Errorf("invalid pubkey format: %w", err)
	}

	return s.store.Exists(ctx, pubkeyBytes)
}

// AddRequest adds a contact request.
// direction should be "incoming" or "outgoing".
func (s *ContactsService) AddRequest(ctx context.Context, pubkey []byte, direction string) error {
	if len(pubkey) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}
	return s.store.AddRequest(ctx, pubkey, direction)
}
