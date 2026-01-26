package services

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/quill-im/quill/client"
)

// SettingsService provides settings management for the frontend.
type SettingsService struct {
	db               *sql.DB
	accessController *client.AccessController
}

// Settings is the frontend-facing settings model.
type Settings struct {
	// Access control settings.
	AccessMode string `json:"accessMode"` // "open", "whitelist_only", "do_not_disturb"

	// UI settings.
	Notifications bool   `json:"notifications"`
	Sound         bool   `json:"sound"`
	Theme         string `json:"theme"` // "system", "light", "dark"
}

// NewSettingsService creates a new SettingsService.
func NewSettingsService(db *sql.DB, accessController *client.AccessController) *SettingsService {
	return &SettingsService{
		db:               db,
		accessController: accessController,
	}
}

// Get returns all settings.
func (s *SettingsService) Get(ctx context.Context) (*Settings, error) {
	// Get access mode from controller.
	accessMode := s.accessController.Mode().String()

	// Get UI settings from database.
	var notifications, sound int
	var theme string
	err := s.db.QueryRowContext(ctx,
		"SELECT notifications, sound, theme FROM ui_settings WHERE id = 1",
	).Scan(&notifications, &sound, &theme)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Return defaults if no row exists.
			return &Settings{
				AccessMode:    accessMode,
				Notifications: true,
				Sound:         true,
				Theme:         "system",
			}, nil
		}
		return nil, fmt.Errorf("query ui_settings: %w", err)
	}

	return &Settings{
		AccessMode:    accessMode,
		Notifications: notifications != 0,
		Sound:         sound != 0,
		Theme:         theme,
	}, nil
}

// SetAccessMode sets the access control mode.
// mode should be one of: "open", "whitelist_only", "do_not_disturb".
func (s *SettingsService) SetAccessMode(ctx context.Context, mode string) error {
	var accessMode client.AccessMode
	switch mode {
	case "open":
		accessMode = client.AccessModeOpen
	case "whitelist_only":
		accessMode = client.AccessModeWhitelistOnly
	case "do_not_disturb":
		accessMode = client.AccessModeDoNotDisturb
	default:
		return fmt.Errorf("invalid access mode: %s", mode)
	}

	if err := s.accessController.SetMode(ctx, accessMode); err != nil {
		return fmt.Errorf("set access mode: %w", err)
	}

	return nil
}

// SetNotifications enables or disables notifications.
func (s *SettingsService) SetNotifications(ctx context.Context, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}

	result, err := s.db.ExecContext(ctx,
		"UPDATE ui_settings SET notifications = ? WHERE id = 1",
		value,
	)
	if err != nil {
		return fmt.Errorf("update notifications: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rows affected: %w", err)
	}
	if rows == 0 {
		// Insert if no row exists.
		_, err = s.db.ExecContext(ctx,
			"INSERT INTO ui_settings (id, notifications, sound, theme) VALUES (1, ?, 1, 'system')",
			value,
		)
		if err != nil {
			return fmt.Errorf("insert ui_settings: %w", err)
		}
	}

	return nil
}

// SetSound enables or disables sound.
func (s *SettingsService) SetSound(ctx context.Context, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}

	result, err := s.db.ExecContext(ctx,
		"UPDATE ui_settings SET sound = ? WHERE id = 1",
		value,
	)
	if err != nil {
		return fmt.Errorf("update sound: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rows affected: %w", err)
	}
	if rows == 0 {
		// Insert if no row exists.
		_, err = s.db.ExecContext(ctx,
			"INSERT INTO ui_settings (id, notifications, sound, theme) VALUES (1, 1, ?, 'system')",
			value,
		)
		if err != nil {
			return fmt.Errorf("insert ui_settings: %w", err)
		}
	}

	return nil
}

// SetTheme sets the theme.
// theme should be one of: "system", "light", "dark".
func (s *SettingsService) SetTheme(ctx context.Context, theme string) error {
	if theme != "system" && theme != "light" && theme != "dark" {
		return fmt.Errorf("invalid theme: %s", theme)
	}

	result, err := s.db.ExecContext(ctx,
		"UPDATE ui_settings SET theme = ? WHERE id = 1",
		theme,
	)
	if err != nil {
		return fmt.Errorf("update theme: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rows affected: %w", err)
	}
	if rows == 0 {
		// Insert if no row exists.
		_, err = s.db.ExecContext(ctx,
			"INSERT INTO ui_settings (id, notifications, sound, theme) VALUES (1, 1, 1, ?)",
			theme,
		)
		if err != nil {
			return fmt.Errorf("insert ui_settings: %w", err)
		}
	}

	return nil
}

// GetBlacklist returns all pubkeys in the blacklist.
// Returns hex-encoded pubkeys.
func (s *SettingsService) GetBlacklist(ctx context.Context) ([]string, error) {
	pubkeys, err := s.accessController.ListBlacklist(ctx)
	if err != nil {
		return nil, fmt.Errorf("list blacklist: %w", err)
	}

	result := make([]string, len(pubkeys))
	for i, pk := range pubkeys {
		result[i] = hex.EncodeToString(pk[:])
	}
	return result, nil
}

// AddToBlacklist adds a pubkey to the blacklist.
// pubkey should be hex-encoded.
func (s *SettingsService) AddToBlacklist(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if len(pubkeyBytes) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}

	pk, err := client.PubkeyFromBytes(pubkeyBytes)
	if err != nil {
		return fmt.Errorf("create pubkey: %w", err)
	}

	if err := s.accessController.AddToBlacklist(ctx, pk); err != nil {
		if errors.Is(err, client.ErrAlreadyInBlacklist) {
			return client.ErrAlreadyInBlacklist
		}
		return fmt.Errorf("add to blacklist: %w", err)
	}

	return nil
}

// RemoveFromBlacklist removes a pubkey from the blacklist.
// pubkey should be hex-encoded.
func (s *SettingsService) RemoveFromBlacklist(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if len(pubkeyBytes) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}

	pk, err := client.PubkeyFromBytes(pubkeyBytes)
	if err != nil {
		return fmt.Errorf("create pubkey: %w", err)
	}

	if err := s.accessController.RemoveFromBlacklist(ctx, pk); err != nil {
		if errors.Is(err, client.ErrNotInBlacklist) {
			return client.ErrNotInBlacklist
		}
		return fmt.Errorf("remove from blacklist: %w", err)
	}

	return nil
}

// GetWhitelist returns all pubkeys in the whitelist.
// Returns hex-encoded pubkeys.
func (s *SettingsService) GetWhitelist(ctx context.Context) ([]string, error) {
	pubkeys, err := s.accessController.ListWhitelist(ctx)
	if err != nil {
		return nil, fmt.Errorf("list whitelist: %w", err)
	}

	result := make([]string, len(pubkeys))
	for i, pk := range pubkeys {
		result[i] = hex.EncodeToString(pk[:])
	}
	return result, nil
}

// AddToWhitelist adds a pubkey to the whitelist.
// pubkey should be hex-encoded.
func (s *SettingsService) AddToWhitelist(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if len(pubkeyBytes) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}

	pk, err := client.PubkeyFromBytes(pubkeyBytes)
	if err != nil {
		return fmt.Errorf("create pubkey: %w", err)
	}

	if err := s.accessController.AddToWhitelist(ctx, pk); err != nil {
		if errors.Is(err, client.ErrAlreadyInWhitelist) {
			return client.ErrAlreadyInWhitelist
		}
		return fmt.Errorf("add to whitelist: %w", err)
	}

	return nil
}

// RemoveFromWhitelist removes a pubkey from the whitelist.
// pubkey should be hex-encoded.
func (s *SettingsService) RemoveFromWhitelist(ctx context.Context, pubkey string) error {
	pubkeyBytes, err := hex.DecodeString(pubkey)
	if err != nil {
		return fmt.Errorf("invalid pubkey format: %w", err)
	}

	if len(pubkeyBytes) != 32 {
		return errors.New("pubkey must be 32 bytes")
	}

	pk, err := client.PubkeyFromBytes(pubkeyBytes)
	if err != nil {
		return fmt.Errorf("create pubkey: %w", err)
	}

	if err := s.accessController.RemoveFromWhitelist(ctx, pk); err != nil {
		if errors.Is(err, client.ErrNotInWhitelist) {
			return client.ErrNotInWhitelist
		}
		return fmt.Errorf("remove from whitelist: %w", err)
	}

	return nil
}
